## 6.824 2016 Lecture 6: Raft (2)

[原文地址](https://pdos.csail.mit.edu/6.824/notes/l-raft2.txt)

*继续上一讲*

##### 提醒 (reminder)：
+ 新的 leader 强制 follower 的日志与 leader 的日志相同
+ 通过 AppendEntries 的 prevLogTerm 机制

###### 新的 leader 能否回滚掉*已执行的*、来自上一个 term 末尾的条目？
+ 也就是说，一个已执行的条目可能不在新 leader 的日志中吗？
+ 那将是灾难——违反了 State Machine Safety（状态机安全性）
+ 解决方案：Raft 不会选举一个可能缺少已执行条目的 leader

###### 我们能选择日志最长的作为 leader 吗？
+ 例子：
	+ S1: 5 6 7
	+ S2: 5 8
	+ S3: 5 8
+ 首先，这种情况可能发生吗？怎么发生的？
	+ S1 在 term 6 是 leader；crash+重启；在 term 7 成为 leader；然后 crash 并一直宕机
		+ 两次都是在只追加了自己的日志之后就 crash 了
	+ S2 在 term 8 成为 leader，此时只有 S2+S3 活着，然后 crash
+ 谁应该成为下一个 leader？
	+ S1 的日志最长，但条目 8 可能已经被执行了！！！
	+ 所以新 leader 只能是 S2 或 S3 之一
	+ 也就是说规则不能简单地是"日志最长"

###### 5.4.1 的结尾解释了"至少一样新" (at least as up to date) 投票规则
+ 比较最后一条日志条目——term 更高的获胜
+ 如果 term 相等，日志更长的获胜
+ 所以只有 S2 或 S3 能成为 leader，将迫使 S1 丢弃 6、7
	+ 好的，因为没有多数派 -> 未执行 -> 没有回复客户端

##### 关键点 (the point)：
+ "至少一样新"规则保证新 leader 的日志包含
	+ 所有可能已执行的条目
+ 所以新 leader 不会回滚任何已执行的操作

##### The Question（来自上一讲）
+ 图 7 中，最上面的服务器死了；a/d/f 中哪些能被选为 leader？
+ 也就是说，"不那么新"的服务器能投出多数票吗？

###### 图 7 中谁被选为 leader，不同的条目
+ 最终会被 commit 或被丢弃
+ c 的 6 和 d 的 7,7 可能被丢弃也可能被 commit
+ 一些条目总会保持 committed：111445566

##### 如何快速回滚 (how to roll back quickly)
+ 图 2 的设计每次 RPC 只回滚一个条目——慢！
+ lab 的 tester 大概要求更快的回滚
+ S1: 4 4 4 4
+ S2: 4 4 5 5 6 6
+ S3: 4 4 5 5
+ S3 刚被选为 term=7 的 leader（S2 不在它的选举多数派中）
+ 论文在 Section 5.3 末尾勾勒了一个方案：
	+ 如果 follower 拒绝，在回复中包含：
		+ 冲突条目的 term
		+ 该冲突 term 的第一条条目的序号
	+ 如果 leader 知道冲突的 term：
		+ 把 nextIndex[i] 回退到该冲突 term 的最后一条条目
	+ 否则：
		+ 把 nextIndex[i] 回退到 follower 的第一个索引

###### 为什么图 2 的 Rules for Servers 中有"log[N].term==currentTerm"？
+ 为什么我们不能执行任何存在于多数派上的条目？
	+ 这样的条目如何可能被丢弃？
+ 图 8 描述了一个例子
+ S1: 1 2     1 2 4
+ S2: 1 2     1 2
+ S3: 1   --> 1 2
+ S4: 1       1
+ S5: 1       1 3
+ S1 在 term 2 是 leader，发出了两个 2 的副本
+ S5 在 term 3 是 leader
+ S1 在 term 4，又发出了一个 2 的副本（因为 S3 拒绝了 op 4）
+ 如果 S5 现在成为 leader 怎么办？
	+ S5 能获得多数派（不需要 S1）
	+ S5 将回滚 2 并用 3 替换它
+ 所以"存在于多数派上" != "committed"

###### 忘记 2 可以吗？它有可能已被执行吗？
+ 在 S1 最初发出它时不可以，因为它最初不在多数派上
+ S1 在 term=4 重新当选后，能在 leaderCommit 中提到它吗？
+ 不行！图 2 的最末尾写着"log[N].term == currentTerm"
+ 而且 S1 发送第 3 个 2 副本时处于 term 4

###### 所以一个条目变成 committed 的条件是：
+ 1) 它在最初被发出的那个 term 中到达了多数派，或者
+ 2) 其后的一条日志条目被 commit。
	+ 第 2 条*本可以* commit，如果 S1 没有失去 term=4 的 leader 地位

###### 这是以下两点的一个推论：
+ 偏向更高 term 的"更新" (more up to date) 投票规则，以及
+ leader 把自己的日志强加给 follower

##### 话题：持久化与性能 (persistence and performance)

###### 如果一台服务器 crash 并重启，它必须记住什么？
+ 图 2 列出了"持久状态" (persistent state)：
	+ currentTerm、votedFor、log[]
+ Raft 服务器重启后只有这些状态完好才能重新加入
+ 因此它必须在修改之后把它们保存到非易失性存储
	+ 在发送任何 RPC 或 RPC 回复之前
+ 非易失性 = 磁盘、SSD 等
+ 为什么是 log[]？
	+ 如果重启的服务器曾在 commit 某条目的多数派中，
		+ 但随后忘记了，未来的服务器可能看不到这条日志条目
+ 为什么是 currentTerm/votedFor？
	+ 防止客户端先投给一个 candidate，然后重启，
		+ 再在相同（或更早！）的 term 中投票给另一个 candidate
		+ 这可能导致一个 term 出现两个 leader

###### 那么服务的状态呢——状态机状态？
+ 不需要保存，因为 Raft 持久化了整个日志
+ 重启之后，Raft 会把所有条目发给 service，
	+ 因为 lastApplied 在重启时会重置为零
+ 这次重放将重新生成完整的状态机状态
+ （但快照会稍微改变这个故事）

###### 持久化的需求常常是性能的瓶颈
+ 一次硬盘写入要 10 ms，SSD 写入要 0.1 ms
+ 一次 RPC 远小于 1 ms（在单个数据中心内）
+ 所以我们预期 100 到 10,000 ops/second

###### 如何获得更好的性能？
+ （注意许多服务并不需要高性能！）
+ 在每个 RPC 中批量处理许多并发的客户端操作
	+ 在每次磁盘写入中也如此
+ 使用更快的非易失性存储（例如带电池备份的 RAM）

###### 如何获得更高的吞吐量？
+ 不是通过往单个 Raft cluster 中添加服务器！
	+ 更多服务器 -> 容忍更多同时发生的服务器故障
	+ 更多服务器*降低*吞吐量：每次操作 leader 的工作更多
+ 要获得更多吞吐量，把数据"shard"（分片）或拆分到
	+ 许多独立的 Raft cluster 中，每个有 3 或 5 台服务器
	+ 不同的 cluster 可以并行工作，因为它们互不交互
	+ lab 4
+ 或者用 Raft 做容错 master，再加上某种
	+ 比 Raft 更高效地复制数据的东西，例如 GFS chunkservers

###### Raft 是牺牲性能来换取清晰性吗？
+ 大多数复制系统的常见情况性能类似：
	+ 每次达成一致需要一次 RPC 交换和一次磁盘写入。
+ Raft 的一些设计选择可能影响性能：
	+ Raft 的 follower 拒绝乱序到达的 AppendEntries RPC。
		+ 而不是先存起来等空洞补上后再使用。
		+ 如果网络大量重排包，这可能很重要。
	+ 一个慢的 leader 可能拖累 Raft，例如在地理复制中。
+ 实践中什么对性能重要？
	+ 你用它的用途（每次 put/get vs 偶尔的重新配置）。
	+ 批量到 RPC 和磁盘写入中。
	+ 只读请求的快速路径。
	+ 高效的 RPC 库。
	+ Raft 很可能与这类大多数技术兼容。
+ 关于性能的更多论文：
	+ Zookeeper/ZAB；Paxos Made Live；Harp

##### 话题：客户端行为、重复操作、读操作 (client behavior, duplicate operations, read operations)

###### lab 3 的 key/value 客户端应该如何工作？
+ 客户端向服务器发送 Put/Append/Get RPC
+ 如何找到 leader？
+ 如果 leader crash 了怎么办？

###### 客户端 RPC 循环 (client RPC loop)
+ 向某台服务器发送 RPC
+ RPC 的 call() 会返回——要么错误（超时），要么回复
+ 如果有回复，且服务器说它是 leader，返回
+ 如果没有回复，或服务器说它不是 leader，试另一台服务器
+ 客户端应该缓存最后已知的 leader

###### 问题：这会产生重复的客户端请求
+ 客户端发送给 leader S1，请求进入多数派的日志，
	+ S1 在回复客户端之前 crash
+ 客户端看到 RPC 错误，等待新 leader，重新发送给新 leader
+ 新 leader 把请求*再次*放入日志

###### 我们需要类似第 2 讲的 at-most-once（至多一次）机制
+ 每台服务器都应该记住已执行的客户端请求
+ [图：每台服务器在 service 模块中保留一张重复表]
+ 如果一个请求再次出现在日志中
	+ 不要执行它
	+ 用上次执行的结果回复客户端
+ 这是 service 做的事，不是 Raft
+ 第 2 讲解释了如何高效地检测重复
	+ 你在 lab 3 会需要它

###### 所有副本都需要维护一张重复检测表
+ 不只是 leader
+ 因为任何服务器都可能成为 leader，客户端可能会重新发送给它

###### 保存的返回值可能不再最新，这可以吗？
+ C1 发送 get(x)，服务器执行得到结果 1，leader 在回复之前 crash
+ C2 发送 put(x, 2)
+ C2 向新 leader 重新发送 get(x)，它从表中回复 1
+ 回答正确性问题的直觉：
	+ 应用能否从一台非复制的服务器上看到 1？
+ 能：
	+ C1 发送 get(x)，执行很快，但回复经过网络非常慢，
		+ 所以它在 C2 的 put(x,2) 之后才到达
+ 这种语义的正式名称是"linearizable"（线性一致）
	+ 每个操作看起来在某个时间点执行，
		+ 并且反映了之前所有已执行的操作
	+ 操作的时间点介于发送时间和接收时间之间

###### 一个重要的插曲：
+ leader 能本地执行只读操作吗？
	+ 而不在 AppendEntries 中发给 follower 并等待 commit？
	+ 非常有吸引力，因为 r/o 操作可能占主导，且不改变状态
+ 为什么这可能是个坏主意？
+ 我们如何让这个想法可行？

##### 话题：日志压缩与快照 (log compaction and Snapshots)

###### 问题：
+ 日志会变得巨大——比状态机状态大得多！
+ 会占用大量内存
+ 做以下事情会花很长时间：
	+ 重启后读取并重新执行
	+ 发送给新加入的副本

###### 什么约束着服务器可以丢弃日志的哪些旧部分？
+ 不能忘记未 commit 的操作
+ 如果 crash 并重启，需要重放
+ 可能还需要把其他服务器同步到最新

###### 解决方案：service 定期创建持久的"快照" (snapshot)
+ [图：有 state 的 service、磁盘上的 snapshot、raft log、raft 持久状态]
+ 通过某条特定日志条目对完整状态机状态的一份拷贝
	+ 例如 k/v 表、客户端重复状态
+ service 把快照写到持久存储（磁盘）
+ service 告诉 Raft 它已快照到某条条目
+ Raft 丢弃该条目之前的日志
+ 一台服务器可以在任何时刻创建快照并丢弃日志

###### 你会在 lab 3 中实现这个
+ 你的 Raft *不应*保存已被丢弃的日志条目
	+ 也就是说 Go 的垃圾回收器必须能释放那些内存
+ 所以你需要一个稍微巧妙一点的数据结构
	+ 不是，例如，用日志索引做下标的 slice
	+ 也许是一个零号元素是索引 X 的 slice

###### 快照与日志的关系
+ 快照只能包含已 commit 的日志条目
+ 所以服务器只丢弃日志中已 commit 的前缀
	+ 任何未知是否已 commit 的内容都会保留在日志中

###### 所以服务器磁盘上的状态由以下部分组成：
+ service 到某个日志条目为止的快照
+ Raft 的持久化日志，含随后的日志条目
+ 两者组合等价于完整的日志

###### crash+重启时发生什么？
+ service 从磁盘读快照
+ Raft 从磁盘读持久化日志
	+ 把已 commit 但不在快照中的条目发给 service

###### 如果 leader 丢弃了不在 follower i 日志中的日志条目怎么办？
+ nextIndex[i] 会回退到 leader 日志的开头
+ 所以 leader 不能用 AppendEntries RPC 修复那个 follower
+ （Q：为什么不让 leader 只丢弃*所有*服务器都有的条目？）

###### InstallSnapshot RPC 里有什么？图 12、13
+ term
+ lastIncludedIndex
+ lastIncludedTerm
+ 快照数据

###### follower 拿到 InstallSnapshot 做什么？
+ 如果 term 较旧（不是当前 leader），拒绝
+ 如果我们已经有了 lastIncludedIndex/term，或者我们已经执行到了 lastIncludedIndex，拒绝（忽略）
	+ 它是一个旧的/延迟的 RPC
+ 清空日志，用一个假的"prev"条目替换
+ 把 lastApplied 设为 lastIncludedIndex
+ 通过 applyCh 把快照发给 service
+ service *替换*它的 lastApplied、k/v 表、客户端重复表

###### The Question（思考题）：
+ 收到的一个 InstallSnapshot RPC 会不会导致状态机回到过去？也就是说，图 13 的第 8 步会不会导致状态机被重置，使它反映更少的已执行操作？如果是，解释这是如何发生的；如果不是，解释为什么不可能发生。

##### 话题：配置变更 (configuration change)

###### 配置变更（Section 6）
+ 配置 = 一组服务器
+ 时不时地你可能想要
	+ 转移到一组新的服务器，或者
	+ 增加/减少服务器的数量
+ 人来发起配置变更，Raft 来管理它
+ 我们希望 Raft 在跨越配置变更时依然正确执行

###### 为什么直接的方法不行？
+ 假设每台服务器持有当前配置中的服务器列表
+ 通过告诉每台服务器新列表来改变配置
	+ 使用 Raft 之外的某种机制
+ 问题：它们会在不同的时间学到新配置
+ 例子：想把 S3 替换为 S4
	+ S1: 1,2,3  1,2,4
	+ S2: 1,2,3  1,2,3
	+ S3: 1,2,3  1,2,3
	+ S4:        1,2,4
+ 糟糕！现在可能选出*两个* leader！
	+ S2 和 S3 可以选出 S2
	+ S1 和 S4 可以选出 S1

###### Raft 的配置变更
+ 想法：一个包含*新旧两个*配置的"联合共识" (joint consensus) 阶段
+ 旧组的 leader 记录一条切换到联合共识的条目
	+ Cold,new -- 包含新旧两个配置
+ 在联合共识期间，leader 在新旧两个配置中都获得 AppendEntries 多数派
+ 在 Cold,new commit 之后，leader 发出 Cnew
+ S1: 1,2,3  1,2,3+1,2,4
+ S2: 1,2,3
+ S3: 1,2,3
+ S4:        1,2,3+1,2,4
+ 在 Cold,new *在新旧两个配置中*都 commit 之前，没有 leader 会使用 Cnew。
	+ 所以不存在这样一个时刻：一个 leader 在用 Cold
	+ 而另一个在用 Cnew
+ 如果 crash 但新 leader 没见过 Cold,new
	+ 那么旧组会继续，不发生切换，但这没问题
+ 如果 crash 且新 leader 见过 Cold,new，
	+ 它将完成配置变更
