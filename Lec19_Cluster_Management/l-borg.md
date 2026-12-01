## 6.824 2016 Lecture 19: Borg 案例研究

[原文地址](https://pdos.csail.mit.edu/6.824/notes/l-borg.txt)

##### 阅读材料
+ 论文 "Large-scale cluster management at Google with Borg"（使用 Borg 在 Google 进行的大规模集群管理），
  作者 Abhishek Verma,
  Luis Pedrosa, Madhukar Korupolu, David Oppenheimer, Eric Tune, and John Wilkes。
+ 发表于 Proceedings of the 10th European Conference on Computer Systems (EuroSys 2015)。

##### 我们为什么要读这篇论文？
+ 一个复杂的、真实世界的分布式系统，综合运用了 6.824 的关键概念
	+ 依赖 Paxos（与 RAFT（lab 2）和 Zookeeper 类似）
+ 解释了你的分布式应用实际是如何运行的
	+ 例如：MapReduce（lab 1）、分布式 KV 存储（lab 4）
+ 随着应用越来越多地依赖在线后端，集群变得很常见
	+ 很多公司自己运行集群来提供或分析数据
	+ 有些问题必须要用它们（大数据、大规模机器学习）
+ 自动化集群管理器如今已经是"主流"
	+ 你很可能已经用过，或者将来会用
	+ 巧妙的系统技巧提高资源利用率 => 真的能省大钱！

##### Google Borg
+ Google 内部开发，用于大型共享集群
	+ 自动化大型集群上的应用部署和资源管理
	+ 支撑了几乎 Google 所有的工作负载，包括"云"业务、MapReduce
+ 启发了若干类似的开源系统
	+ Apache Mesos
	+ Google Kubernetes
	+ Docker Swarm
	+ Hashicorp Nomad
+ 目前是业界的热话题（"orchestration 编排"）

##### 动机：资源 sharing（"consolidation 合并"）以节省开支
+ 需要大量服务器来同时为成千上万/数百万用户提供服务
	+ 必须按峰值负载来配置
	+ 但大部分时间，负载 << 峰值
	+ 因此机器利用率很低（例如，夜间 CPU 负载只有 5%）
+ 但是：通常还有低优先级的负载
	+ 可以用它们来填充利用率低谷
	+ 因此总体上可以用更少的机器
+ [diagram: 两条资源使用随时间变化的曲线，标出闲置资源部分]
+ 在数千台机器的规模上，哪怕很小的效率提升也能省下 $MM（数百万美元）

##### 一个简单方案：把进程跑在一组时间共享的机器上
+ 开发者/系统管理员手工放置应用
	+ 要启动服务：安装并配置 init，让它在机器启动时启动
	+ 要启动批处理数据分析：登录机器，安装程序并启动
+ Q: 这种方式有什么问题？
	+ 安全性差
		+ 许多用户都有该机器的 ssh 登录权限
		+ ... 但又不能给每个人 root 权限（= 安装东西很痛苦）
		+ 文件系统、进程列表等是共享的 => 信息泄露
	+ 便利性差
		+ 共享的文件系统和库：版本/依赖一团乱
		+ 用户/开发者必须了解如何以及在哪里部署应用
	+ 效率差
		+ 需要人工配置，没有任何自动化
		+ 一旦服务/应用部署到某台机器上，它就是静态的

##### Borg：一个自动化集群管理器
+ 设计目标：
	+ 隐藏资源分配和故障处理的细节
	+ 非常高的可靠性和可用性
	+ 在 10,000+ 台机器上高效执行工作负载
	+ 支持*所有*类型的工作负载
		+ 存储服务器（GFS, BigTable, MegaStore, Spanner）
		+ 生产前端（GMail, Docs, 网络搜索）
		+ 批量分析与处理（地图瓦片、爬虫、索引更新）
		+ 机器学习（Brain/TensorFlow）
+ 挑战：
	+ 向用户暴露多少控制力和权限？
	+ 如何把任务高效地"打包"到机器上？
	+ 如何应对故障（机器故障或 Borg 自身故障）以及网络分区？
	+ 如何隔离不同用户的工作负载？

##### Borg 生命周期概览
+ [diagram: 生命周期示意，参见论文图 2]
+ 1. 用户（Google 工程师）提交一个 job，它由一个或多个 task 组成
+ 2. Borg 决定把各 task 放在哪里
+ 3. 任务开始运行，Borg 监控它们的健康状态
+ 4. 处理运行时事件
	+ 4a) 任务可能再次变回 "pending"（由于机器故障、抢占）
	+ 4b) Borg 收集监控信息
+ 5. 任务完成，或用户请求移除该 job
+ 6. Borg 清理状态、保存日志等。
+ （这里忽略了 allocs，可以把它们看作把其他 task 分组的更大的"task"。）

##### Borg 系统组件
+ 大部分可以推广到其他集群管理器
+ 参见论文图 1
+ [diagram: 图 1 的简化版]
+ BorgMaster
	+ 中央"大脑"：保存集群状态，为可靠性做复制（Paxos）
+ Borglet
	+ 每台机器上的 agent，监管本地任务并与 BorgMaster 交互
+ Scheduler
	+ 决定任务放在哪些机器上（后面细讲）
+ Front-ends
	+ CLI/BCL/API：以编程方式提交 job、描述配置
	+ Dashboards：监控服务 SLAs（例如，尾延迟）
	+ Sigma UI：内省查询（"为什么我的任务是 pending？"）

##### 可靠性
+ BorgMaster 内的复制状态
	+ 一个活动（可读写）主节点（通过 Paxos 选举产生）
	+ 四个备份（只读），跟随主节点
		+ 每个副本在内存和磁盘上都有状态（基于 Paxos 的存储）
	+ 主节点超时后，通过 Paxos/Chubby 进行领导者选举
		+ 耗时 10 秒到 1 分钟
		+ 故障恢复后，副本重新加入为备份并与其他副本同步
	+ 检查点（checkpoints）支持调试和快速恢复
		+ 不必从"太初"开始重放日志
+ Borglet：本机 agent
	+ 被 BorgMaster 定期联系，以检查健康状态并下发指令
		+ 采用轮询（poll-based），以免意外 DoS 掉 BorgMaster
	+ 必须处理与 BorgMaster 的断连（BM 故障、网络分区）
		+ 所有任务继续运行（以防范所有 BorgMaster 都失败的情况）
		+ 恢复连接后，杀掉已被调度到别处的重复任务
+ Q: 网络分区时会发生什么？有几种选项（论文中没有）
	+ -- 需要所有 BorgMaster 副本达成一致 => 视为全部失败
	+ -- 多数派分区选出 leader 继续运转；少数派分区
	   的行为如同所有 BorgMaster 都已失败

##### 集群（Clusters）
+ 一个物理数据中心（楼）容纳多个"集群（cluster）"
+ 每个集群细分为逻辑上的"cell（单元）"
+ Borg 管理一个 cell，用户必须自己选择使用哪个 cell
	+ cell 在地理上是分布的，因此 job 通常会被复制

##### 工作负载（Workload）
+ 长期运行的服务
	+ 常常响应用户（或其他 job）的请求：像守护进程一样
	+ 从不"完成"：只有失败或 job 被终止/升级时才会结束
	+ 通常（但不是总是）高优先级且对延迟敏感
	+ 要求严格的容错（跨故障域分布）
+ 批处理 job
	+ 朝有限目标工作，完成后终止
	+ 对短期性能波动的敏感度较低
+ 优先级的概念
	+ 生产（"monitoring" + "prod"）
		+ 保证运行 & 总能拿到资源
	+ 非生产（"batch" + "best effort"）
		+ 二等公民
+ 例子 [diagram / 矩阵]
	+ prod/Service: BigTable、GMail 前端服务器、模型服务
	+ prod/Batch: GFS 数据迁移
	+ batch/Service: --
	+ batch/Batch: 机器学习模型训练、数据转换
	+ best effort/Service: 新版本的测试部署
	+ best effort/Batch: 实习生的 MapReduce job、探索性 ML 模型训练

##### 准入控制（Admission control）
+ 必须拥有"配额（quota）"才能提交 job
+ 实际上是一个"人在环中"的公平性系统
+ 配额要花团队预算的钱，所以超额购买很昂贵
	+ 除了"低质量"资源
		+ 从硬件（HW）角度看并不差
		+ 但可能被抢占或限流（而且发生得会更频繁）
	+ 鼓励使用低优先级层级（"免费"）
+ 配额按时间段购买（例如，按月）
	+ "排日历（Calendaring）"
	+ 主要对 prod/Service job 有用
+ 与每任务资源请求不同！
	+ 配额是按用户/按团队的
	+ 配额用于中期容量规划

##### 调度（Scheduling）
+ 集群管理的关键部分：每个任务放在哪里？
	+ 影响容错性
	+ 影响机器负载
	+ 影响用户等待时间（直到找到可用位置）
+ 可行性检查：哪些机器是候选？
	+ 必须有足够的可用资源
		+ 在所有维度上：CPU、内存、磁盘空间、I/O 带宽
		+ "足够"的标准取决于任务优先级（prod 和非 prod 不同）
	+ 考虑放置约束
		+ 硬约束：必须满足（例如，"机器必须有公网 IP"、"GPGPU"）
		+ 软约束：偏好，不满足也可以（例如，"更快的处理器"）
		+ 硬约束用于保证容错
+ 打分：候选机器中哪些是最佳选择？
	+ 软约束影响得分
	+ 最小化扰动：减少被抢占任务的数量和优先级
	+ 分数越高 = 打包越好

##### 利用率/打包（Utilization/packing）
+ Q: 为什么这是个问题？资源很容易被浪费 + 人很不擅长估算
+ 浪费的原因
	+ 用户申请的比实际需要多
	+ 内存全部被预留，但大量 CPU 空闲
	+ 负载很均衡，但没有地方放一个大型任务
	+ 任务的需求随时间变化（例如，服务负载的昼夜波动）
+ 论文梳理了许多带来更好打包效果的设计选择
	+ 但用的是反证法评估：如果（NOT）没有做这些选择，效果会更差

##### 集群压缩度量（Cluster compaction metric）
+ 论文中很多图表用到它，但有点不寻常
+ 如何评估调度器做得好不好？
	+ 可以用利用率，但它对浪费说明不了什么
	+ 可以测量不可用的"空洞"，但空洞的可用性取决于任务
	+ 可以人为放大工作负载，但很难做得真实
+ 关键问题："集群最多能缩小多少？"
	+ ... 而不会耗尽容量（出现大量 pending 任务）
	+ 如果调度器打包更紧凑，更小的集群也能工作
	+ 如果调度器/配置比基线还差，答案可能 >100%
+ 图表是 15 个 cell 的 CDFs
	+ [diagram: 示例图]
	+ 在 100% 右侧 => 差，比现状（status-quo）的 Borg 更糟糕
	+ 在 100% 左侧 => 好，比经过压缩的现状 Borg 集群更好

##### 避免闲置资源的技巧
+ Q: 课前让大家列举一些。我们听听！
+ 抢占（Preemption）
	+ 需要资源时把低优先级负载踢出去
	+ 让资源被利用，而不是被搁置
	+ 但：必须准备好从抢占中恢复
+ 大型共享 cell
	+ 不给不同团队专属集群
	+ 所有机器在*所有人*之间共享
	+ 降低因低负载导致的碎片化，抑制囤积资源的行为
+ 细粒度资源请求
	+ 允许用户以小的单位独立调整请求（CPU/内存）
	+ 思路：准确的估算可以避免"分桶（bucketing）"浪费
	+ 不像例如 AWS EC2 的实例类型！
+ 资源估算
	+ 自动把预留收缩为实际用量周围的一个安全边界
	+ [diagram: 示例]
	+ 缓慢衰减可防止因尖峰导致的反复抢占
+ 超卖（Overcommit）
	+ 任务可以使用超出其限额的资源，但有被杀的风险

##### 扩展性：运行在 1 万+ 台机器上并不平凡（例如 Hadoop YARN：上限 5k）
+ BorgMaster 架构技巧
	+ 在 BorgMaster 副本间分片（sharded）
		+ 每个副本负责一些 Borglet（link shard）
		+ 参见 lab 4 中 key 区间的分片
	+ 为 Borglet 通信和只读 RPCs 使用独立线程
	+ 调度器的共享状态设计
		+ 运行在独立进程中
		+ 基于 BorgMaster 中的集群状态快照工作
		+ BorgMaster 会拒绝基于过期状态的更新
+ 调度器技巧
	+ 2011 年 Borg cell 轨迹：15 万+ 个任务
		+ 抢占甚至要求重新考虑正在运行的任务
	+ 遍历一切是不可行的
		+ 每个任务约需 2 万 CPU 周期（对比：接收一个网络包 = 1.6 万）
	+ 等价类（Equivalence classes）
		+ 对每个相似任务只做一次可行性检查与打分
	+ 分数缓存（Score caching）
		+ 如果状态没有变化，就不重新计算分数
	+ 放松的随机化（Relaxed randomization）
		+ 不遍历整个 cell
		+ 随机采样候选机器，直到找到足够的
		+ 对"挑剔"的任务仍然耗时更长

##### 任务隔离（Task isolation）
+ Linux 容器（chroot + cgroups）
	+ 内核命名空间（与 VMs 不同，内核仍然共享）
	+ 每个任务拥有自己的根文件系统
+ 包（Packages）
	+ 包含静态链接的任务二进制文件，外加所需的额外文件
	+ 类似 Docker 镜像
+ "Appclasses" 自定义机器对任务的处理方式
	+ 例如，内核调度器中的 CPU 时间片（quantum）
+ 性能隔离
	+ 目标：prod 优先级的任务总能拿到其申请的资源
	+ 可压缩资源：对低优先级任务限流
	+ 不可压缩资源：抢占低优先级任务以释放资源

##### 服务发现（Service discovery）
+ 自动化 => 用户在运行时不知道任务会在哪里！
	+ Lab 1: 如果不知道 MR master 的 IP/主机，如何找到它？
	+ Lab 4: 如何找到 shardmaster/副本组的成员？
+ Borg 使用 Chubby（类似 Zookeeper/第 8 讲）保存任务位置
	+ 那么 RPC 系统就可以去 Chubby 查询 job:task 组合
+ "Borg Name System"（BNS）
	+ 与集群 DNS 集成
	+ 50.jfoo.ubar.cc.borg.google.com = cell "cc" 中 job "foo" 的任务 50
+ 因此任何人只要知道 集群+job 名和任务 ID 就可以发起 RPC
+ 这个广泛的问题在业界被称为"服务发现"
	+ 许多解决方案：Zookeeper, Consul, SkyDNS, ...
	+ 都类似 BNS

##### 与其他系统的区别
+ YARN（Yahoo! / Microsoft）
	+ 主要面向批处理负载
	+ 基于槽（slot）的资源模型
	+ 应用 master 负责调度
+ Mesos（Twitter 搭配 Aurora，AirBnB 搭配 Marathon）
	+ Mesos 不实现调度（Borg 自己实现）
	+ Mesos 向应用专用框架发出资源 offer
		+ 例如，MapReduce/Spark 调度器
		+ 框架可以接受或拒绝 offer 并等待更好的
	+ 实践中的一些挑战（见 Omega 论文）
		+ 信息隐藏（打分变得困难）
		+ 资源囤积（慢调度器会成问题）
		+ 优先级抢占很难（需要成为 offer API 的一部分）
+ Bistro/Tupperware（Facebook）
	+ Bistro 使用资源森林（resource forest）模型
	+ 尝试在森林中找一条路径来预留资源
	+ 关于 Tupperware 公开的信息很少
+ Kubernetes
	+ 开源，面向较小规模（1k 节点）
	+ 在策略方面不如 Borg 完善

##### Borg 用户体验
+ 故障（尤其是抢占！）随时都在发生
	+ 在"best effort"上运行长时间 job 时，约 5% 的 MapReduce 任务被抢占
	+ 极端情况下可能被饿死，虽然罕见
+ 资源估算非常有用，实践中效果很好
	+ 预留 10 GB 内存不够 => 申请 20 GB，即使实际只需要 12 GB

##### 参考资料
+ 集群压缩度量：http://research.google.com/pubs/archive/43103.pdf
+ ACM Queue 上关于 Borg、Omega 和 Kubernetes 的文章：
	http://queue.acm.org/detail.cfm?id=2898444
+ 开源系统：
	+ https://mesos.apache.org
	+ https://kubernetes.io
