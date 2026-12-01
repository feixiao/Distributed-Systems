##6.824 2016 Lecture 11: FaRM

[原文地址](https://pdos.csail.mit.edu/6.824/notes/l-farm.txt)

##### 我们为什么读这篇论文？
+ 分布式事务传统上被认为很慢
+ 这篇论文表明事实未必如此 —— 性能非常惊人！
+ 他们是怎么做到的？

##### 大的性能图景
+ 每秒 9000 万*复制的**持久的**事务*（Figure 7）
	+ 每台机器每秒 100 万事务
	+ 每个事务只需几条消息，用于复制和提交
	+ 非常令人印象深刻
+ 一些其他系统也能达到每台机器每秒 100 万 ops，例如 memcached
	+ 但不是 事务 + 复制 + 持久（常常一个都不是！）
	+ 而且在许多情况下你真的希望三者都有
+ 对 9000 万的直观感受：
	+ 每秒 10,000 条 Tweets
	+ 每秒 2,000,000 封电子邮件

##### 他们怎么获得高性能？
+ 数据必须装进总 RAM（所以没有磁盘读）
+ 非易失 RAM（so no disk writes，所以没有磁盘写）
+ 快的网络
+ 高效的 CPU 使用，主要与网络相关
+ 一个元观点（meta-point）：你需要修复所有；只修一个只是让你受限于其他

##### FaRM 的写进 RAM 而不是磁盘 —— 消除了一个巨大瓶颈
+ 写 RAM 只需 200 ns，但写硬盘要 10 ms，SSD 要 100 us
	+ ns = 纳秒（nanosecond），ms = 毫秒（millisecond），us = 微秒（microsecond）
+ 但 RAM 在断电时丢失内容！它本身不持久。
+ 为什么不干脆写到 f 台机器的 RAM 上，以容忍 f 个故障？
	+ 如果故障总是相互独立的，也许就够了
	+ 但电源故障不是独立的 —— 可能打击 100% 的机器！
	+ 而且如果重启的机器仍保有崩溃前的数据，重新把它们纳入系统会更快。
+ 所以：
	+ 电池在主电源故障时为机器供电一段时间
	+ 软件（s/w）知道主电源何时故障
	+ 软件停止所有事务处理
	+ 软件把 FaRM 的 RAM 写入 SSD；可能需要几分钟
	+ 然后机器干净地关机
	+ 重启时，FaRM 从 SSD 读取保存的内存映像
	+ "非易失 RAM"（non-volatile RAM）
+ 如果崩溃阻止软件写 SSD 呢？
	+ 例如内核 bug，或 cpu/内存/硬件错误
	+ 希望这样的崩溃是相互独立的
	+ 这样我们 f+1 个副本中至多有 f 个死亡

##### 为什么网络是性能瓶颈？
+ 通常的设置：
	+ S1 上的应用想给 S2 上的应用发送数据
	+ write() 系统调用
	+ 拷贝到内核缓冲区
	+ 内核协议软件，例如 TCP
	+ 内核交给 NIC
	+ NIC 以数据包形式发送到 S2 的 NIC
	+ S2 的 NIC DMA 到内存
	+ 中断
	+ 内核 TCP 代码
	+ read() 系统调用
	+ 拷贝到用户内存
+ 这是个复杂又缓慢的过程！
	+ 很难构建出能每秒交付多于几万 RPC 的
		+ labrpc 每个 RPC 需要 20 微秒 —— 50,000 / 秒
		+ 而且它不用网络！
	+ 线的带宽（例如 10 gigabits/second）很少是短 RPC 的限制
	+ 这些每包的 CPU 开销是小消息的限制因素

##### FaRM 的网络设置
+ NIC 做"单边 RDMA"（one-sided RDMA）：内存读/写，不是包投递
+ 发送方说"把这份数据写到这个地址"，或者"读这个地址"
	+ NIC *硬件*在远端执行
	+ 返回一个"硬件确认"（hardware acknowledgement）
+ 远端没有中断、内核、拷贝、read() 等等
+ 单个服务器的吞吐量：10+ million/second（Figure 2）
+ 延迟：5 微秒（来自他们的 NSDI 2014 论文）
+ Q: 吞吐量怎么会 != 1/latency（延迟）？
+ FaRM 用 RDMA 的三种方式：
	+ 执行中的事务对对象做单边读（VALIDATE 也是）
	+ 单边写进 backup 的日志
	+ RPC 由对 primary 日志或消息队列的单边写组成
+ 单边 RDMA 快得让 FaRM 懒得在客户端缓存对象

##### 应用程序对 NIC 硬件的访问被简化了
+ 应用直接与 NIC 交互 —— 没有系统调用，没有内核
+ 发送方给 NIC 一个 RDMA 命令
+ 接收方轮询（polls）RDMA 将写入消息/日志条目的内存
+ 轮询 vs 中断
	+ 轮询需要仔细地交错代码
	+ 高负载下轮询更高效
	+ 低负载下中断更高效
+ 如果机器专用于 FaRM，这一切都有道理
	+ 但如果许多应用想共享一个 NIC，传统内核方案也许更好。

##### 理想化的 API —— 我们希望事务代码长这样：

```
begin()
o = get(oid)
o.f += 1
put(oid, o)
ok = commit()
```

##### 为什么 FaRM 看起来不太像这样
+ 必须并行运行许多事务才能保持系统繁忙
+ 对于上面的风格（阻塞式 get()）你需要线程 —— 很多线程
	+ 但线程切换很慢 —— 几微秒
+ RDMA 只要 5 微秒，所以 FaRM 需要
  以比这快得多的速度在事务之间切换

##### 实际的 API（来自 NSDI 2014 论文）

```
f1()
  tx = create()
  txRead(tx, oid, f2)
f2(tx, o)
  txWrite(tx, oid, o, o1)
  o1.f += 1
  txCommit(tx, f4)
f4(tx, ok)
  ...
```

+ "事件驱动"（"event-driven"）
+ 这些函数内部注册回调，然后轮询
  输入，然后调用注册好的回调来处理输入
+ 让一个事务运行只涉及一次函数调用，
  而不是一次线程切换 —— 快得多
+ 这是个别扭的模型
+ 也许更好的语言支持可以改善它
+ 但传统方便的抽象（线程、
  阻塞调用、内核、中断）并不总是与极高性能兼容。

##### 因此每个 core 交错执行多项活动，全部在用户层：

```
loop:
  poll incoming msg/log RDMA queues for input
  call appropriate transaction's callback
    transaction executes until next API call
    API call sends, remembers callback
  or do server processing on a new log entry
```

	+ 轮询传入的消息/日志 RDMA 队列以获取输入；
	  调用相应用户的回调 —— 事务执行到下一个 API 调用为止，
	  API 调用发送并记住回调；
	  或者对新日志条目做服务器端处理

##### oid 里有什么？
+ <region #, offset>
+ region #（区域编号）索引到 primary 服务器的映射
+ offset 是该服务器内存中的一个内存地址
+ 简单到发送方可以自己为 RDMA 计算地址
	+ 所以目标 CPU 不需要参与读

##### 服务器内存布局
+ regions（区域），每个是一个对象数组
+ 对象布局
	+ 带 version #（版本号）和 lock（锁）的 header（头）
	+ version # 在每条 cache line（缓存行）中重复
+ 对每个其他服务器
	+ （由 RDMA 写入，由轮询读取）
	+ 传入日志（incoming log）
	+ 传入消息队列（incoming message queue）
+ 所有这些都在非易失 RAM 中（即掉电时写入 SSD）

##### 每个 region 复制在一个 primary 和 f 个 backups 上 —— f+1 个副本
+ [几个 shard、primary/backup 的图]
+ 只有 primary 服务读
+ 如果有 <= f 个故障，复制提供可用性
+ 并且复制允许在故障存在的情况下完成 commit

##### 让我们谈谈 FaRM 的事务设计
+ 详细设计的很大一部分受使用单边 RDMA 的驱动
+ 最关键的：
	+ 使用 OCC 以允许单边的数据读
	+ 悲观锁需要服务器 CPU

##### txRead
+ 用单边 RDMA 直接从 primary 内存取对象 —— 快！
+ 如果 primary 正在中间更新对象呢？
	+ 每条 cache line 一个 version #
	+ 读者会看到两个 version # 的混合
	+ 读者重试 RDMA，直到所有 version # 相同
+ 读可能得到陈旧数据吗？
	+ 毕竟，读者不缓存
	+ 是的：在其他事务 commit 前一刻读了
	+ 那么到我们事务 commit 时，数据就陈旧了

##### txWrite
+ 必须以 txRead 为先
+ 无通信
+ 分配对象的本地副本来保存修改
+ 让 txCommit 知道写集合里有什么

客户端在 commit 期间充当自己的 TC（事务协调者）

##### 无故障的事务执行/提交协议 —— Figure 4 / Section 4
+ 让我们逐一考虑 Figure 4 中的步骤
+ 先思考并发控制
+ 与两阶段提交非常相似！

##### LOCK（提交协议中的第一条消息）
+ TC 发送给每个被写对象的 primary
+ TC 用 RDMA 追加到每个 primary 的日志
+ LOCK 记录包含 oid、我们读到的 version #、新值（还有其他东西）
+ primary 轮询日志，看到 LOCK 条目，验证，发送 "yes" 或 "no" 回复消息
+ TC 等待回复消息

##### primary CPU 在收到 LOCK 时做什么？
+ （对每个对象）
+ 如果对象被锁，或版本 != 事务读到的版本，回复 "no"；TC 会 abort
+ 否则设置锁标志并返回 "yes"
+ 注意：如果对象已被锁，*不*阻塞 —— 而是 TC abort

##### TC 等待所有 LOCK 回复消息
+ 如果有任何一个 "no"，abort（以 "no" 调用 txCommit 回调）

暂时先忽略 VALIDATE 和 COMMIT BACKUP

##### TC 向每个被写对象的 primary 发送 COMMIT-PRIMARY
+ 用 RDMA 追加到 primary 的日志
+ TC 只等待硬件 ack —— 不等待 primary 处理日志条目
+ TC 在第一个 ack 到达时就向应用说 "yes"（调用 txCommit 回调）
	+ （ack 规则：即使丢失 f 个 backup，也不会丢失 VALIDATEs 成功的迹象）

##### primary 处理其日志中的 COMMIT-PRIMARY 时做什么？
+ 把新值拷贝到对象内存之上
+ 递增对象的 version #
+ 清除对象的锁标志

##### 例子：
+ T1 和 T2 都想自增 x
+ 两者都写：

```
tmp = read(x)
tmp += 1
write(x)
```

+ 根据成功 commit 的有多少，x 最终应该是 0、1 或 2

##### 如果 T1 和 T2 完全齐步走呢？
+ T1: Rx0  Lx  Cx
+ T2: Rx0  Lx  Cx
+ 会发生什么？

+ 或者

```
T1:    Rx0 Lx Cx
T2: Rx0          Lx  Cx
```

+ 或者

```
T1: Rx0  Lx   Cx
T2:        Rx?   Lx  Cx
```

##### 为什么 FaRM 的锁和版本号实现了可串行化？
+ 似乎与 Thor 的时间戳和 VQ 非常不同
	+ FaRM 的验证根本不直接推理其他事务！

##### 排他锁对冲突的事务强制了一个顺序
+ 所以"早"和"晚"有了意义
+ 验证要么 abort，要么让后来的事务看到较早的写
+ 如果后来的事务重叠 —— 它会被 abort
+ 如果后来的事务不重叠 —— 它可以 commit
+ 假设 T1 先拿到锁
	+ 如果 T1 在 T2 的 Rx 之前 commit，T2 会看到该写
	+ 如果 T1 在 T2 的 Rx 之后 commit，T2 的 LOCK 会看到锁或更高的版本，T2 abort
	+ 如果 T1 与 T2 的 Rx 同时 commit，缓存一致性强制两者之一为序

##### 那写多个 primary 上对象的事务呢？
+ 顺序由事务成功拿到最后一把锁的时刻决定
+ 称为"串行化点"（serialization point）
+ 因为它为冲突的事务定义了等效的串行顺序

##### Figure 4 中的 VALIDATE 呢？
+ 它是对只是被事务读的对象的一种优化
+ 单边 RDMA 读以获取对象的当前 version # 和锁标志
+ 如果锁被设置，或 version # 自读取以来变化了，abort
+ 它不设置锁，因此比 LOCK 快

##### 为什么 VALIDATE 是正确的 —— 它不设置锁！
+ 所以它不直接强制顺序。
+ 激动人心的情况是两个事务在*多个*变量上冲突，
  存在读/写冲突但没有写/写冲突（写/写冲突才有顺序）。
  顺序决定必须对所有对象相同。

##### VALIDATE 的例子：
+ x 和 y 初始为零
+ T1:

```
if x == 0:
  y = 1
```

+ T2:

```
if y == 0:
  x = 1
```

+ （这是一个关于一致性的经典诊断例子，在 Russ Cox 的课上见过）
+ T1,T2 得到 y=1,x=0
+ T2,T1 得到 x=1,y=0
+ 但我们不能得到 x=1 且 y=1
+ 而这是一种存在两个读/写冲突的情况
  我们希望 VALIDATE 虽然不加锁，却以相同方式对两者排序
+ 假设全部同时发生：
	+ T1:  Rx  Ly  Vx  Cy
	+ T2:  Ry  Lx  Vy  Cx
	+ 两个 LOCK 都会成功
	+ 两个 VALIDATE 都会失败，因为两个锁位都被设置了
	+ 所以两者都 abort —— 这是 OK 的
+ 假设 T1 的 Vx 发生在 T2 的 Lx 之前
	+ 那么 T1 commit，T2 仍然 abort，因为 T2 的 Vy 看到了 T1 的锁
+ 但我们不可能让*两个* V 都在 L 之前
	+ 因为每个 TC 先发 L，然后发 V
+ 所以 VALIDATE 在这个例子中似乎是正确的 —— 而且比 LOCK 快

##### 那容错呢？
+ FaRM 复制数据，这样即使某些服务器宕机它也能继续。
+ FaRM 复制 LOCK/COMMIT 日志条目，这样即使某些
  服务器宕机（例如 TC 或 primary），恢复也能完成事务。
  （这是新的、有趣的性质）

##### 高层复制图
+ 一个 ZooKeeper 集群（几个副本）
	+ 只存储配置号、该配置中的服务器集合，以及 CM
+ 一个 Configuration Manager（CM，配置管理器）（不复制）
	+ 把 shard 分配给 primary/backup 集合
	+ 监控所有服务器的存活
+ 每个 shard 有一个 Primary 和一个或多个 Backups

##### primary 的*所有* backups 都必须看到每一次写！
+ 不只是多数
+ TC 会无限期等待 backup 响应，不过如果它
  死亡/不可达，CM 会注意到并开始一次重新配置

##### 假设出现了分区（这是最有趣的故障情况）
+ ZooKeeper 最多只能从一个分区访问到
	+ 因为 ZooKeeper 使用类 Raft 的多数派方案
+ 会有一个服务器赢得 ZooKeeper 的原子 compare-and-swap 成为新 CM
+ CM 能到达某些子集的服务器（primaries 和 backups）
+ 由于所有 backups 都看到所有写，CM 只需要每个 shard 的一个 backup
+ CM 收集所有服务器的日志以找出活动事务的集合
+ CM 使用日志信息判断每个事务是否可能已经 commit
	+ 不能询问 TC，因为它没有被复制

##### TC 看到所有 LOCKs 和 VALIDATEs 的 "yes" 之后
+ TC 向每个 backup 的日志追加 COMMIT-BACKUP
+ 在所有 ack 之后，向每个 primary 的日志追加 COMMIT-PRIMARY
+ 在收到一个 ack 之后，向应用报告 "commit"

让我们回顾 Figure 4 的提交协议，看看
为什么某个可能已经 commit 的事务即使有故障的服务器也会被看到。

##### 注意 TC 向 backups 复制；primaries 不复制
+ COMMIT-BACKUP 包含被写的值，足以更新 backup 的状态

##### 为什么 TC 只在*所有* COMMIT-BACKUPs 的 ack 之后才发 COMMIT-PRIMARY？
+ primary 一看到 COMMIT-PRIMARY 就可能立即执行
	+ 并把更新展示给其他事务
+ 所以到那个时点，每个对象的新值必须存在于 f+1 个日志中
	+ 这样 f 个故障不会丢失新值
+ 如果有任何一个 backup 没有 COMMIT-BACKUP
	+ 该对象的写只存在于 f 个日志中
	+ 所有 f 个都可能与 TC 一起故障
	+ 那么我们就已经对外展示了 commit，却可能永久丢失一次写！

##### 为什么 TC 要等待 COMMIT-PRIMARY 的 ack？
+ 使得存在一个完整的 f+1 shard 知道该 commit
+ 在那之前，每个 shard 只有 f 个 backup 知道（来自 COMMIT-BACKUPs）
+ 但我们假设每个 shard 最多 f 个会故障

##### 为什么恢复是可能的，基本推理如下：
+ 如果 TC 可能已经报告 "commit"，或某个 primary 可能已经展示了值，
+ 那么每个 shard 的 f+1 个副本的日志中都有 LOCK 或 COMMIT-BACKUP，
+ 所以任何/每个 shard 中 f 个故障都不会丢失写。
+ 如果恢复看到一条或多条 COMMIT-*，并且每个 shard 有 COMMIT-* 或 LOCK
	+ 它就 commit；否则 abort。
	+ 即 TC 决定 commit 的证据，加上每个对象的写。
	+ （Section 5.3, Step 7）

##### FaRM 非常令人印象深刻；它有不足之处吗？
+ 由于 OCC，在冲突少时表现最好。
+ 数据必须装进总 RAM。
+ 数据模型比较底层；例如还需要一个 SQL 库。
+ 由于回调，事务 API 有点别扭。

##### 总结
+ 分布式事务一直被认为太慢，不适合严肃使用
+ 也许 FaRM 证明了事实并非如此
