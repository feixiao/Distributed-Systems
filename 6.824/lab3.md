## 6.824 Lab 3: 容错的键值服务（Key/Value）

[原文地址](http://nil.lcs.mit.edu/6.824/2016/labs/lab-kvraft.html)（2016 春季版；该页即本仓库 src/kvraft 对应的实验，Part A/B 与代码一致）

### 简介

+ 本实验将使用你在 lab 2 中写的 Raft 库，构建一个容错的键值存储（key-value）服务。
+ 你的键值服务将作为一个复制状态机（replicated state machine）实现，由若干键值服务器组成，它们通过 Raft 日志协调活动。
+ 只要多数（majority）服务器存活且可以互相通信，你的键值服务就应该能继续处理客户端请求，即使其他节点发生故障或网络分区。

+ 系统由客户端和键值服务器组成，每个键值服务器同时也是一个 Raft 副本（peer）。
+ 客户端向键值服务器（称为 kvraft 服务器）发送 Put()、Append()、Get() RPC。
	+ kvraft 服务器把这些调用写入 Raft 日志，并按顺序执行。
+ 客户端可以向任意 kvraft 服务器发送 RPC；如果该服务器当前不是 Raft leader，或者发生故障，客户端应该换一台服务器重试。
+ 如果操作在 Raft 日志中提交（committed）（因而被应用到键值状态机），其结果会报告给客户端。
+ 如果操作未能提交（例如 leader 被替换），服务器报告错误，客户端向其他服务器重试。

+ 本实验分两部分：
	+ Part A：实现服务，但不必担心 Raft 日志会无限增长。
	+ Part B：实现快照（论文第 7 节），使 Raft 能够回收（垃圾收集）旧日志项。

+ 本实验不需要你写很多代码，但你很可能会花大量时间思考和盯着调试日志，弄清楚为什么你的实现不工作。调试比 Raft 实验更有挑战性，因为各组件之间是异步工作的。尽早开始。
+ 你应该重读 Raft 扩展论文，特别是第 7 节和第 8 节。为了更开阔的视角，可以看看 Chubby、Raft Made Live、Spanner、Zookeeper、Harp、Viewstamped Replication，以及 Bolosky 等人的论文。

### 协作政策（Collaboration Policy）

+ 6.824 提交的所有代码必须由你自己编写（作业中我们提供的除外）。
+ 不允许查看任何人的解决方案、以前年份的代码，或其他 Raft 实现。
+ 可以与其他学生讨论作业，但不可以查看或拷贝对方的代码。
+ 请勿公开你的代码或让未来的 6.824 学生看到——例如不要在公开 GitHub 上可见（应该在 MIT 的 GitHub 部署上创建私有仓库）。

### 开始之前（Getting Started）

+ 用 git pull 获取最新的实验软件。我们在 src/kvraft 中提供了新的骨架代码和新的测试。
+ 你需要修改 kvraft/client.go、kvraft/server.go，可能还有 kvraft/common.go。

```
$ setup ggo_v1.5
$ cd ~/6.824
$ git pull
...
$ cd src/kvraft
$ GOPATH=~/6.824
$ export GOPATH
$ go test
```

+ 完成后，你的实现应该通过 src/kvraft 目录里的全部测试：

```
$ go test
Test: One client ...
 ... Passed
Test: concurrent clients ...
 ... Passed
Test: unreliable ...
 ... Passed
...
PASS
ok kvraft 345.032s
```

### Part A: 不带日志压缩的键值服务

+ 服务支持三个 RPC：Put(key, value)、Append(key, arg) 和 Get(key)，维护一个简单的键值数据库。
	+ Put() 用新值替换某个键的值；Append(key, arg) 把 arg 追加到 key 的当前值后面；Get() 取回某个键的当前值。
	+ 对不存在的键做 Append 应当表现得和 Put 一样。
+ 你要把服务实现为若干 kvserver 组成的复制状态机。
	+ kvraft 客户端代码（src/kvraft/client.go 中的 Clerk）应不断尝试它知道的各个 kvserver，直到某一台正常响应。
	+ 只要客户端能联系到多数分区中的一个 Raft leader，其操作最终就会成功。
+ 你的第一个任务：实现一个在没有丢包、没有服务器故障时能工作的版本。
	+ 注意：你的服务必须为使用其客户端接口的应用程序提供顺序一致性（sequential consistency）。
		+ 即：对 kvraft/client.go 中 Clerk.Get()、Clerk.Put()、Clerk.Append() 方法已完成的应用调用，必须看起来按相同顺序作用于所有 kvserver，且具有"至多一次"（at-most-once）语义。
		+ Clerk.Get(key) 应该看到最近一次（全序意义下）Clerk.Put(key, …) 或 Clerk.Append(key, …) 写入的值。
+ 一个合理的做法：先在 server.go 中补全 Op 结构体，放入 kvraft 将用 Raft 达成一致所需的"value"信息（记住：Op 的字段名必须大写开头，因为要通过 RPC 发送），然后实现 server.go 中的 PutAppend() 和 Get() handler。
	+ handler 应该用 Start() 把一个 Op 写入 Raft 日志，并在那个日志项被提交时回复客户端。
	+ 注意：在操作于日志中提交之前（即到达 Raft applyCh 之前）你不能执行它。
+ 当你能稳定通过测试套件中第一个测试 "One client" 时，该任务即完成。视实现完善程度，你可能也能通过 "concurrent clients" 测试。
+ kvraft 服务器之间不应该直接通信，只能通过 Raft 日志交互。

+ 提示：
	+ 调用 Start() 之后，你的 kvraft 服务器需要等待 Raft 完成一致。已被同意的命令会到达 applyCh。仔细安排代码结构，使代码持续读取 applyCh，同时 PutAppend() 和 Get() handler 用 Start() 向 Raft 日志提交命令。kvserver 与其 Raft 库之间很容易死锁。
	+ 你的方案需要处理这种情况：leader 已为某个客户端 RPC 调用了 Start()，但在请求写入日志提交之前失去了领导权。此时应让客户端向其他服务器重发请求，直到找到新 leader。一种办法是服务器检测到自己失去领导权——例如注意到 Start() 返回的那个 index 上出现了不同的请求，或者 Raft.GetState() 报告的 term 变了。如果旧 leader 被网络分区孤立，它不知道新 leader；但同分区的客户端也联系不到新 leader，所以此时服务器和客户端无限等待、直到分区恢复，是可以接受的。
	+ 你可能需要修改客户端 Clerk，记住上一次 RPC 哪台服务器是 leader，下一次 RPC 优先发给它。这样避免每次 RPC 都花时间寻找 leader，可能帮你足够快地通过一些测试。
	+ 如果一个 kvraft 服务器不属于多数（majority），它不应完成 Get() RPC（以免提供过期数据）。简单方案：把每个 Get()（以及每个 Put() 和 Append()）都写入 Raft 日志。不必实现论文第 8 节描述的只读操作优化。
+ 面对不可靠连接和节点故障，客户端可能要多次发送 RPC，直到找到能正常回复的 kvraft 服务器。
	+ 一个后果：你必须确保对 Clerk.Put() 或 Clerk.Append() 的每次应用调用都按顺序恰好出现一次（即键值数据库只被写入一次）。
+ 添加代码处理重复的客户端请求，包括这种情况：客户端在某 term 向 leader 发送请求，等待回复超时，又在另一个 term 向新 leader 重发。客户端请求应该始终只执行一次。
	+ 要通过 Part A，你的服务应稳定通过直到 TestPersistPartitionUnreliable() 为止的全部测试。

+ 提示：
	+ 你需要唯一地标识客户端操作，以确保它们只执行一次。可以假设每个 clerk 至多只有一个未完成的 Put、Get 或 Append。
	+ 必须确保去重方案能及时释放服务器内存，例如让客户端告诉服务器它已收到哪些 RPC 的回复。可以把这个信息捎带（piggyback）在下一次客户端请求里。

### Part B: 带日志压缩的键值服务

+ 为了让 Raft 丢弃旧日志项、日志不会无限增长，你要实现 Raft 扩展论文第 7 节描述的快照（snapshot）。
	+ 第 7 节只给了提纲，细节需要你自行设计。
+ 花些时间设计 Raft 库与服务之间的接口，使 Raft 库能丢弃日志项。
	+ 想想 Raft 只保存日志尾部时如何工作，如何丢弃旧日志项。
	+ 丢弃方式要让底层内存真正释放（让 Go 垃圾回收器可以重用）。
+ kvraft 测试程序会把 maxraftstate 传给你的 StartKVServer()。
	+ maxraftstate 表示持久化 Raft 状态（含日志、不含快照）允许的最大字节数。
	+ 每当键值服务器发现 Raft 状态大小接近该阈值，就应该保存一个快照，并告知 Raft 库"已做快照"，这样 Raft 可以丢弃旧日志项。
+ 修改你的 Raft 库（src/raft/raft.go），使其能丢弃旧日志项，并且只靠日志尾部继续工作。
	+ 做完这些修改后，确保 Raft 的全部测试仍然通过。
+ 修改你的 kvraft 服务器，使其检测到持久化 Raft 状态过大时保存快照，并告诉 Raft 可以丢弃旧日志项。
	+ 每个快照用 persister.SaveSnapshot() 保存（不要用文件）。
+ 修改你的 Raft leader 代码：当 follower 需要的日志项已被 leader 丢弃时，leader 向该 follower 发送 InstallSnapshot RPC。
	+ follower 收到 InstallSnapshot RPC 时，你的 Raft 代码需要把其中的快照交给 kvraft 服务。可以用 applyCh 实现——见 UseSnapshot 字段。
	+ 当你能稳定通过其余全部测试时，本部分完成。
+ maxraftstate 限制针对的是你的 Raft 传给 persister.SaveRaftState() 的 GOB 编码字节数。

+ 提示：
	+ 思考 kvserver 何时应该保存快照、快照应包含什么。
		+ 每个快照必须用 SaveSnapshot() 存入 persister 对象，不要和其他 Raft 状态一起放在 SaveRaftState() 里。可以用 ReadSnapshot() 读取最近保存的快照。
	+ 记住：kvserver 必须能跨检查点（checkpoint）检测重复的客户端请求，所以用于检测的状态必须包含在快照中。
	+ 在继续做其他 Snapshot 测试之前，先确保通过 TestSnapshotRPC。

### 提交方式（Handin procedure）

+ 提交前请最后完整运行一次全部测试。确保代码能工作是你的责任。

```
$ go test
```

+ 通过课程提交网站提交代码：https://6824.scripts.mit.edu:444/submit/handin.py/
+ 可以用 MIT 证书登录，或发邮件申请 API key。首次登录后会显示你的 API key（XXX），可用它从命令行上传实验：

```
$ cd "$GOPATH"
$ echo "XXX" > api.key
$ make lab3
```

+ 到提交网站确认你提交的实验能工作！
+ 可以多次提交。计算延期天数以最后一次提交的时间戳为准。成绩以我们在测试机上运行测试程序、你的方案稳定取得的分数为准。
+ 请在 Piazza 上提问。
