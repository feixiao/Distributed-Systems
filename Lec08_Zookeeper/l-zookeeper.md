## 6.824 2016 Lecture 8: ZooKeeper 案例研究

[原文地址](https://pdos.csail.mit.edu/6.824/notes/l-zookeeper.txt)

+ 阅读材料："ZooKeeper: wait-free coordination for internet-scale systems"（ZooKeeper：互联网规模系统的无等待协调），Patrick Hunt, Mahadev Konar, Flavio P. Junqueira, Benjamin Reed. 2010 年 USENIX 会议（USENIX annual technical conference）论文集

##### 我们为什么要读这篇论文？
+ 一个使用广泛的复制状态机服务
	+ Yahoo! 内部和外部都在使用
+ 在已有 Paxos/ZAP/Raft 库的情况下构建复制服务的案例研究
	+ 相似的问题在 lab 3 中也会出现
+ API 支持广泛的应用场景
	+ 需要容错"master"的应用不需要自己造轮子
	+ Zookeeper 足够通用，它们应该都能使用 zookeeper
+ 高性能
	+ 与 lab 3 的复制 key/value 服务不同

##### Apache Zookeeper
+ 在 Yahoo! 开发，供内部使用
	+ 受 Chubby（Google 的全局锁服务）启发
	+ 被 Yahoo! 的 YMB 和 Crawler 使用
+ 开源
	+ 作为 Hadoop（MapReduce）的一部分
	+ 现在它有自己的 Apache 项目
+ 被众多公司广泛使用
+ 我们经常在读的论文中提到它

##### 动机：许多应用需要一个"master"服务
+ 例子：GFS
	+ master 保存每个 chunk 的 chunk server 列表
	+ master 决定哪个 chunk server 是 primary
	+ 等等。
	+ 注意：HDFS 只在有限的方式上使用 zookeeper
		+ HDFS 早于 Zookeeper
+ 其他例子：YMB、Crawler 等。
	+ YMB 需要 master 来对 topic 分片
	+ Crawler 需要一个指挥抓取页面的 master
		（例如，有点像 mapreduce 中的 master）
+ Master 服务通常用于"协调" (coordination)

##### 一种方案：为每个应用开发自己的 master
+ 如果编写 master 不复杂，那可以
+ 但是，master 通常需要：
	+ 容错
		+ 每个应用都去想办法用 Raft？
	+ 高性能
		+ 每个应用都去想办法让"读"操作变快？
+ 有些应用满足于单点故障
	+ 例如 GFS 和 MapReduce
	+ 不那么理想

##### Zookeeper：一个通用的"master"服务
+ 设计挑战：
	+ 什么 API？
	+ 如何让 master 容错？
	+ 如何获得好的性能？
+ 挑战之间相互影响
	+ 好的性能可能影响 API
	+ 例如，客户端可以有大量未完成 (outstanding) 的请求
	+ lab 3 只允许*一个*客户端一个请求
		+ 为了简化重复检测
		+ 但不能流水线化 (pipeline) 客户端操作

##### Zookeeper API 概述
+ 复制状态机
	+ 多台服务器实现该服务
	+ 操作按全局顺序执行
		+ 有些例外，如果一致性不那么重要
+ 被复制的对象是：znode
	+ znode 的层级结构
		+ 用路径名 (pathname) 命名
	+ znode 包含*元数据* (metadata)
		+ 配置信息
			+ 参与该应用的机器
			+ 哪台机器是 primary
		+ 时间戳
		+ 版本号
	+ znode 的类型：
		+ 普通 (regular)
		+ 临时 (ephemeral)（原文拼写 empheral）
		+ 顺序 (sequential)：名字 + 序号
			+ seqno(p) >= max(children)
+ 会话 (sessions)
	+ 客户端向 zookeeper 签到 (sign in)
	+ 会话允许客户端故障转移到另一个 zookeeper 服务
		+ 客户端知道最后一个已完成操作的 term 和 index
		+ 在每个请求中发送它
			+ 服务只在赶上客户端已看到的内容后才执行该操作
	+ 会话可以超时
		+ 客户端必须持续刷新会话
			+ 向服务器发送心跳（类似 lease）
		+ 如果 zookeeper 听不到客户端的消息，认为客户端"死亡"
		+ 客户端可能继续做它的事（例如网络分区）
			+ 但不能在该会话中执行其他 zookeeper 操作

##### 对 znode 的操作
+ create(path, data, flags)
+ delete(path, version)
	+ 如果 znode.version = version，则删除
+ exists(path, watch)
+ getData(path, watch)
+ setData(path, data, version)
	+ 如果 znode.version = version，则更新
+ getChildren(path, watch)
+ sync()
+ 以上操作都是异步的
+ 所有操作按每个客户端 FIFO 顺序
+ sync 等待直到之前的所有操作都已被"传播" (propagated)

##### 顺序保证 (Ordering guarantees)
+ 所有写操作是完全有序的 (totally ordered)
	+ 如果一个写被 zookeeper 执行了，之后其他客户端的写会看到它
	+ 例如，两个客户端创建同一个 znode，zookeeper 以某个顺序执行它们
	+ 例如，两个 set(path, data, "100")：先到的赢，后到的输
+ 所有操作按每个客户端 FIFO 顺序
+ 推论：
	+ 一个读会观察到同一客户端较早的写的结果
	+ 一个读会观察到写的某个前缀，也许不包括最新的写
		+ -> 读可能返回过期数据
	+ 如果一个读观察到写的某个前缀，之后的读也会观察到那个前缀

##### 示例：ready znode
+ 一个故障发生了
+ 一个 primary 向 Zookeeper 发送一连串写
	+ W1...Wn C(ready)
+ 最后一个写更新 ready znode
	+ -> 之前的所有写都可见
+ 最后一个写导致 watch 在 backup 上触发
	+ backup 发出 R(ready) R1...Rn
	+ 然而，它会观察到所有写，因为 zookeeper 会延迟读，直到
		+ 该节点已经看到 watch 观察到的所有事务
+ 假设故障发生在 R1 .. Rn 期间，比如说在返回 Rj 给客户端之后
	+ primary 删除 ready 文件 -> watch 触发
	+ watch 警报发送给客户端
	+ 客户端知道忽略所有 Rj+1 的结果
	+ 发出新的 R(ready) R1 ...Rn
+ 好的属性：高性能
	+ 对写和读做流水线
	+ 可以从*任何* zookeeper 节点读

##### 使用例子 1：慢锁 (slow lock)
+ 获取锁 (acquire lock)：
	+ retry:
	+ r = create("app/lock", "", empheral)
	+ if r:
	+ return
	+ else:
	+ getData("app/lock", watch=True)
	+ watch_event:
	+ goto retry
+ 释放锁 (release lock)：（自愿释放或会话超时）
	+ delete("app/lock")

##### 使用例子 2："ticket"（票）锁
+ 获取锁 (acquire lock)：
	+ n = create("app/lock/request-", "", empheral|sequential)
+ retry:
	+ requests = getChildren(l, false)
	+ if n is lowest znode in requests:
	+ return
	+ p = "request-%d" % n - 1
	+ if exists(p, watch = True)
	+ goto retry
+ watch_event:
	+ goto retry
+ Q: watch_event 会不会在还没轮到该客户端时就触发？
+ A: 会
	+ lock/request-10 <- 当前持锁者
	+ lock/request-11 <- 下一个
	+ lock/request-12 <- 我的请求
	+ 如果与 request-11 关联的客户端在拿到锁之前死了，
	+ watch 事件会触发，但还没轮到我。

##### 使用锁 (Using locks)
+ 不是直截了当的：故障可能导致你的锁被收回
	+ 客户端 1 获取锁
		+ 开始做它的事
		+ 网络分区
		+ zookeeper 宣布客户端 1 死亡（但它并没有）
	+ 客户端 2 获取锁
+ 在某些情况下，锁是性能优化
	+ 例如，客户端 1 持有抓取某些 url 的锁
	+ 客户端 2 现在也会做，但这没问题
+ 在其他情况下，锁是构建块
	+ 例如，应用用它来构建事务
	+ 事务都是全有或全无 (all-or-nothing) 的
	+ 我们会在 Frangipani 的论文中看到一个例子

##### Zookeeper 简化了构建应用，但不是端到端的解决方案
+ 还有很多难题留给应用去处理
+ 考虑在 GFS 中使用 Zookeeper
	+ 也就是说，用 Zookeeper 替换 master
+ 应用/GFS 仍然需要 GFS 的所有其他部分
	+ chunk 的主/备份计划
	+ chunk 上的版本号
	+ 处理主故障切换的协议
	+ 等等。
+ 有了 Zookeeper，至少 master 是容错的
	+ 而且，不会遇到 split-brain 问题
	+ 尽管它有复制的服务器

##### 实现概述 (Implementation overview)
+ 与 lab 3 类似（见 Robert 上一讲）
+ 两层：
	+ zookeeper services（K/V 服务）
	+ ZAB 层（Raft 层）
+ Start() 把操作插入底层
+ 一段时间之后操作从底层每个副本中"弹出"
	+ 这些操作按它们弹出的顺序被 commit
	+ 在 lab 3 中是 apply channel
	+ 在 ZAB 中是 abdeliver() upcall

##### 挑战：重复的客户端请求 (Duplicates client requests)
+ 场景
	+ 主收到客户端请求，故障
	+ 客户端向新主重新发送请求
+ Lab 3：
	+ 一张检测重复的表
	+ 限制：每个客户端一个未完成操作
	+ 问题：不能流水线化客户端请求
+ Zookeeper：
	+ 有些操作本身就是幂等的 (idempotent)
	+ 有些操作容易变成幂等的
		+ 先测试版本然后执行操作 (test-version-and-then-do-op)
	+ 有些操作由客户端负责检测重复
		+ 考虑锁的例子。
		+ 创建一个文件名包含其会话 ID
			+ "app/lock/request-sessionID-seqno"
			+ zookeeper 在切换到新主时通知客户端
		+ 客户端运行 getChildren()
			+ 如果有新的请求，一切就绪
			+ 如果没有，重新发出 create

##### 挑战：读操作 (Read operations)
+ 许多操作是读操作
	+ 它们不修改被复制的状态
+ 它们必须经过 ZAB/Raft 吗？
+ 任何副本都能执行读操作吗？
+ 如果读操作经过 Raft，性能会很慢
	+ 增加了：每个副本 1 次 RPC 加 1 次写——疼！
+ 问题：如果只有 master 执行读，读可能返回过期数据
	+ 主可能不知道自己已经不是主了
		+ 网络分区使另一个节点成为主
		+ 那个分区可能已经处理了写操作
+ 如果旧主服务读操作，它没有看到那些写操作
	+ => 读返回过期数据

##### Zookeeper 的解决方案：默认不承诺非过期数据
+ 读被允许返回过期数据
	+ 读可以由任何副本执行
	+ 读吞吐量随服务器数量增加而增加
	+ 读返回它看到的最后一个 xid
		+ 这样新主可以在服务读之前追上该 xid
+ 只有 sync-read() 保证数据不过期
	+ sync-read() 经过 ZAB 层

##### sync 优化：在常见情况下避开 ZAB 层
+ leader 在它与副本之间的队列中放入 sync
	+ 如果队列中在它之前的操作被 commit，则 leader 必然是 leader
	+ 否则，发出一个空事务 (null transaction)
		+ 让新 leader 能知道最后一个已 commit 的事务是什么
+ 与 Raft 论文中的读优化同一个精神
	+ 见 raft 论文最后一部分第 8 节

##### 性能 (Performance)（见表 1）
+ 读很便宜
	+ Q: 为什么服务器越多读越多？
+ 写很贵
	+ Q: 为什么服务器越多越慢？
+ 快速的故障恢复（图 8）
	+ 即使故障发生时也有不错的吞吐量

##### 参考文献 (References)：
+ ZAB: http://dl.acm.org/citation.cfm?id=2056409
+ https://zookeeper.apache.org/
