## 6.824 Lab 4: 分片键值服务（Sharded Key/Value）

[原文地址](http://nil.lcs.mit.edu/6.824/2016/labs/lab-shard.html)（2016 春季版；Part A = src/shardmaster，Part B = src/shardkv）

### 简介

+ 本实验构建一个把键"分片"（shard）/分区到一组副本组（replica group）上的键值存储系统。
+ 一个 shard（分片）是键值对的一个子集；例如所有以 "a" 开头的键是一个分片，以 "b" 开头的键是另一个，等等。
+ 分片的原因是性能：每个副本组只处理少数几个分片的 put/get，各组并行工作，因此系统总吞吐量（单位时间的 put/get 数）随组数线性增长。
+ 你的分片键值存储有两个主要组件：
	+ 一组副本组。每个副本组负责一部分分片；一个副本组由若干使用 Raft 复制本组分片的服务器组成。
	+ "shard master"（分片主节点）：决定每个分片由哪个副本组服务，这个信息称为配置（configuration）。配置随时间变化。
		+ 客户端查询 shard master 以找到某个键对应的副本组；副本组查询 master 以了解应该服务哪些分片。
		+ 整个系统只有一个 shard master，用 Raft 实现为容错服务。
+ 分片存储系统必须能在副本组之间迁移分片。原因有二：
	+ 有些组可能变得比别的组更忙，需要移动分片来均衡负载。
	+ 副本组可能加入或离开系统：可以新增副本组扩容，也可能把现有副本组下线维修或退役。
+ 本实验的主要挑战是处理重新配置（reconfiguration）——分片到组的分配变化。
	+ 在单个副本组内，所有组成员必须就"重新配置相对于客户端 Put/Append/Get 请求发生在何时"达成一致。
		+ 例如：一个 Put 可能恰好和一个使本组不再负责该键所在分片的重新配置同时到达。组内所有副本必须就 Put 发生在重新配置之前还是之后达成一致：若在前，Put 应生效，且分片的新属主将看到其效果；若在后，Put 不生效，客户端必须向新属主重试。
		+ 推荐做法：让每个副本组用 Raft 记录的不只是 Put/Append/Get 序列，还有重新配置的序列。
	+ 任何时候最多只能有一个副本组在服务某个分片的请求。
+ 重新配置还需要副本组之间交互。例如：配置 10 中组 G1 负责分片 S1；配置 11 中组 G2 负责 S1。在 10 到 11 的重新配置期间，G1 和 G2 必须用 RPC 把 S1 的内容（键值对）从 G1 移到 G2。
+ 客户端与服务器、以及服务器之间只能使用 RPC 交互。例如不允许你的服务器不同实例共享 Go 变量或文件。
+ 本实验中的"configuration（配置）"指分片到副本组的分配，与 Raft 集群成员变化不是一回事。你不需要实现 Raft 集群成员变化。
+ 本实验的总体架构（一个配置服务 + 一组副本组）与 Flat Datacenter Storage、BigTable、Spanner、FAWN、Apache HBase、Rosebud、Spinnaker 等许多系统相同。但这些系统在很多细节上与本实验不同，通常也更复杂、功能更强。例如：本实验不会演化每个 Raft 组的成员集合；数据模型和查询模型非常简单；分片交接（handoff）很慢，且不允许客户端并发访问。
+ Lab 4 的分片服务器、Lab 4 的 shard master 和 Lab 3 的 kvraft 必须使用同一个 Raft 实现。评分 Lab 4 时我们会重新运行 Lab 2 和 Lab 3 的测试，旧测试的分数计入 Lab 4 总分。
+ 由于本实验在学期末截止，提交 Part B 时不能使用延期（late hours）。

### 协作政策（Collaboration Policy）

+ 6.824 提交的所有代码必须由你自己编写（作业中我们提供的除外）。
+ 不允许查看任何人的解决方案、以前年份的代码，或其他 Raft 实现。
+ 可以与其他学生讨论作业，但不可以查看或拷贝对方的代码。
+ 请勿公开你的代码或让未来的 6.824 学生看到——例如不要在公开 GitHub 上可见（应该在 MIT 的 GitHub 部署上创建私有仓库）。

### 开始之前（Getting Started）

+ 用 git pull 获取最新的实验软件。我们在 src/shardmaster 和 src/shardkv 中提供了骨架代码和测试。

```
$ setup ggo_v1.5
$ cd ~/6.824
$ git pull
...
$ cd src/shardmaster
$ GOPATH=~/6.824
$ export GOPATH
$ go test
--- FAIL: TestBasic (0.00s)
 test_test.go:11: wanted 1 groups, got 0
FAIL
exit status 1
FAIL shardmaster 0.008s
```

+ 完成后，你的实现应通过 src/shardmaster 目录的全部测试，以及 src/shardkv 的全部测试。

### Part A: Shard Master（分片主节点）

+ 先实现 shard master（shardmaster/server.go 和 client.go）。完成后应通过 shardmaster 目录的全部测试：

```
$ cd ~/6.824/src/shardmaster
$ go test
Test: Basic leave/join ...
 ... Passed
Test: Historical queries ...
 ... Passed
Test: Move ...
 ... Passed
Test: Concurrent leave/join ...
 ... Passed
Test: Minimal transfers after joins ...
 ... Passed
Test: Minimal transfers after leaves ...
 ... Passed
Test: Multi-group join/leave ...
 ... Passed
Test: Concurrent multi leave/join ...
 ... Passed
Test: Minimal transfers after multijoins ...
 ... Passed
Test: Minimal transfers after multileaves ...
 ... Passed
PASS
ok shardmaster 13.127s
```

+ shardmaster 管理一个带编号的配置序列。每个配置描述一组副本组，以及分片到副本组的分配。
	+ 每当分配需要变化，shard master 就创建一个带有新分配的新配置。
	+ 键值客户端和服务器想了解当前（或历史）配置时联系 shardmaster。
+ 你的实现必须支持 shardmaster/common.go 中描述的 RPC 接口：Join、Leave、Move 和 Query。
	+ Join RPC 用于把新组加入系统：参数是一组从唯一、非零副本组标识（GID）到服务器名列表的映射。shardmaster 应创建一个新的、包含新副本组的配置；新配置应尽可能均匀地划分分片，并尽可能少地移动分片来实现均衡。
	+ Leave RPC 的参数是先前已加入的组的 GID。shardmaster 应创建一个新的、不包含这些组的配置，并把这些组的分片分配给其余组；同样尽量均匀、尽量少的移动。
	+ Move RPC 的参数是一个分片号和一个 GID。shardmaster 应创建一个把该分片分配给该组的配置。Move 的用途是让我们可以测试你的软件。Move 之后的 Join 或 Leave 很可能撤销 Move（因为 Join 和 Leave 会重新均衡）。
	+ Query RPC 的参数是一个配置号。shardmaster 回复具有该号的配置。若该号是 -1，或大于已知最大配置号，则回复最新配置。Query(-1) 的结果应反映 shardmaster 在收到该 Query(-1) 之前已处理完的所有 Join、Leave 或 Move RPC。
+ 第一个配置编号为 0：不包含任何组，所有分片都分配给 GID 0（一个无效的 GID）。下一个配置（响应 Join RPC 创建）编号为 1，依此类推。
	+ 通常分片数远多于组数（即每组服务多个分片），以便负载能以较细的粒度转移。
+ 任务：在 shardmaster/ 目录的 client.go 和 server.go 中实现上述接口。你的 shardmaster 必须用你在 Lab 2/3 中的 Raft 库实现容错。
	+ 注意：评分 Lab 4 时我们会重跑 Lab 2 和 3 的测试，所以不要在你的 Raft 实现里引入 bug。
	+ 通过 shardmaster/ 的全部测试即完成本任务。

+ 提示：
	+ 从你的 kvraft 服务器的一个精简副本开始。
	+ 你应该为到 shard master 的 RPC 实现重复客户端请求检测（去重）。shardmaster 的测试不测这个，但后面的 shardkv 测试会在不可靠网络上使用你的 shardmaster；如果 shardmaster 不过滤重复 RPC，你可能难以通过 shardkv 测试。
	+ Go 的 map 是引用类型。把一个 map 类型的变量赋值给另一个变量，两个变量指向同一个 map。因此若要基于旧配置创建新 Config，需要创建新的 map 对象（用 make()），并逐个拷贝键值。
	+ Go 的竞态检测器（go test -race）可能帮你发现 bug。

### Part B: 分片键值服务器（shardkv）

+ 现在构建 shardkv——一个分片的容错键值存储系统。你将修改 shardkv/client.go、shardkv/common.go 和 shardkv/server.go。
+ 每个 shardkv 服务器是一个副本组的成员；每个副本组为键空间的部分分片服务 Get、Put 和 Append 操作。
	+ 用 client.go 中的 key2shard() 判断一个键属于哪个分片。
	+ 多个副本组协作服务完整的分片集合。
	+ 单个 shardmaster 服务实例把分片分配给副本组；分配变化时，副本组之间要交接分片，同时确保客户端不会看到不一致的响应。
+ 你的存储系统必须为使用其客户端接口的应用提供线性一致性（linearizability）接口。
	+ 即：对 shardkv/client.go 中 Clerk.Get()、Clerk.Put()、Clerk.Append() 已完成的应用调用，必须看起来按相同顺序作用于所有副本。
	+ Clerk.Get() 应该看到最近一次对同一键的 Put/Append 写入的值——即使 Get 和 Put 恰好与配置变化同时到达也必须如此。
+ 每个分片只在以下条件满足时需要前进：该分片 Raft 副本组的多数服务器存活且能互相通信，且能联系到 shardmaster 服务器的多数。
	+ 即使某些副本组的少数服务器死亡、暂时不可用或响应缓慢，你的实现也必须能工作（能服务请求、能按需重新配置）。
	+ 一个 shardkv 服务器只属于单个副本组；给定副本组的服务器集合永不变化。
+ 我们提供了 client.go 代码：把每个 RPC 发给负责该 RPC 键的副本组；若副本组说自己不负责该键，客户端代码会向 shard master 查询最新配置再重试。
	+ 类似 kvraft 实验，你将修改 client.go 以支持处理重复客户端 RPC。
+ 完成后，你的代码应通过 shardkv 全部测试（挑战测试除外）：

```
$ cd ~/6.824/src/shardkv
$ go test
Test: static shards ...
 ... Passed
Test: join then leave ...
 ... Passed
Test: snapshots, join, and leave ...
 ... Passed
Test: servers miss configuration changes...
 ... Passed
Test: concurrent puts and configuration changes...
 ... Passed
Test: more concurrent puts and configuration changes...
 ... Passed
Test: unreliable 1...
 ... Passed
Test: unreliable 2...
 ... Passed
Test: shard deletion (challenge 1) ...
 ... Passed
Test: concurrent configuration change and restart (challenge 1)...
 ... Passed
Test: unaffected shard access (challenge 2) ...
 ... Passed
Test: partial migration shard access (challenge 2) ...
 ... Passed
PASS
ok shardkv 206.132s
```

+ 你的服务器不应调用 shard master 的 Join() handler；测试程序会在合适时机调用 Join()。
+ 第一个任务：通过 shardkv 的第一个测试。该测试只有唯一的分片分配，所以代码应与你的 Lab 3 服务器非常相似。
	+ 最大的改动是：让服务器检测到配置变化，开始接受键属于其现在拥有的分片的请求。
+ 静态分片可用后，着手处理配置变化问题：
	+ 让服务器监视配置变化，检测到后启动分片迁移过程。
	+ 副本组失去一个分片时，必须立即停止服务该分片键的请求，并开始把该分片数据迁移给接管归属权的新副本组。
	+ 副本组获得一个分片时，必须等旧属主把旧分片数据发过来之后，才开始接受该分片的请求。
	+ 实现配置变化期间的分片迁移，确保副本组内所有服务器同时执行迁移，使它们对并发客户端请求一致地接受或拒绝。
	+ 先专注于通过第二个测试（"join then leave"），再做后面的测试。通过到（不含）TestDelete 为止的全部测试即完成本任务。
+ 你的服务器需要定期轮询 shardmaster 了解新配置。测试期望你的代码大约每 100 毫秒轮询一次；更频繁可以，但太稀疏可能出问题。
+ 配置变化期间，服务器之间要互发 RPC 来转移分片。shardmaster 的 Config 结构体包含服务器名，但发 RPC 需要 labrpc.ClientEnd。
	+ 应使用传给 StartServer() 的 make_end() 函数把服务器名转成 ClientEnd（shardkv/client.go 中有这样的代码）。

+ 提示：
	+ 在 server.go 中添加代码，定期从 shardmaster 获取最新配置；并添加代码：若接收组不负责客户端键所在的分片，则拒绝客户端请求。添加后仍应通过第一个测试。
	+ 对服务器不负责（即该键的分片未分配给本组）的客户端 RPC，服务器应回复 ErrWrongGroup 错误。确保 Get、Put、Append handler 在并发重新配置的情况下能正确做出该判断。
	+ 一次只处理一个重新配置，按顺序处理。
	+ 测试失败时检查 gob 错误（例如 "gob: type not registered for interface ..."）。Go 不认为 gob 错误是致命的，但对实验来说它们是致命的。
	+ 实现客户端请求的"至多一次"语义（重复检测）要小心。组迁移分片时，除键值数据外还要迁移一部分重复检测状态。思考分片接收方应如何更新自己的重复检测状态：接收方用收到的状态完全替换自己的状态，正确吗？
	+ 思考 shardkv 客户端和服务器应如何处理 ErrWrongGroup：客户端收到 ErrWrongGroup 时应改变序列号吗？服务器执行 Get/Put 请求返回 ErrWrongGroup 时，应更新客户端状态吗？
	+ 服务器切换到新配置后，继续保存它不再拥有的分片是可接受的（虽然真实系统里这很糟糕）。这可以简化你的服务器实现。
	+ 配置变化中组 G1 需要从 G2 获得一个分片时，G2 在处理日志项过程的哪个时点把分片发给 G1 重要吗？
	+ 你可以在 RPC 请求或回复中发送整个 map，这可能让分片转移的代码更简单。
	+ 如果某个 RPC handler 的回复中包含服务器状态的一部分（例如键值 map），可能因竞态出 bug：RPC 系统要读该 map 才能发给调用方，但它没有持有覆盖该 map 的锁；而你的服务器可能同时修改同一个 map。解决办法是 handler 在回复中包含该 map 的拷贝。
	+ 如果你把一个 map 或 slice 放进 Raft 日志项，然后键值服务器从 applyCh 看到该条目并把 map/slice 的引用存进服务器状态，可能有竞态。拷贝该 map/slice，把拷贝存入服务器状态。竞态发生在：键值服务器修改 map/slice，与 Raft 持久化日志时读取它之间。
	+ 配置变化期间，一对组可能需要双向互移分片。若你看到死锁，这是一个可能的来源。

### 挑战练习（Challenge exercises）

+ 本实验有两个挑战练习，都比较复杂，但若要在生产环境构建这样的系统，二者都是必需的。

#### 挑战 1: 状态垃圾回收

+ 副本组失去一个分片的属主权时，应该把自己数据库中失去的那些键删除。
	+ 保留不再拥有、也不再服务的值是浪费的，但这给迁移带来问题。
		+ 假设有两组 G1 和 G2，新配置 C 把分片 S 从 G1 移到 G2。如果 G1 切换到 C 时从数据库删除 S 的全部键，G2 在尝试切换到 C 时如何获得 S 的数据？
+ 修改你的方案，使每个副本组只在绝对必要时才保留旧分片。
	+ 注意：方案必须在这种情况下也能工作——上面 G1 那样的副本组的所有服务器崩溃后又被拉起来。
	+ 通过 TestChallenge1Delete 和 TestChallenge1Concurrent 即完成本挑战。

+ 提示：gob.Decode 会合并（merge）进你给它的对象。也就是说，若你把一个快照 decode 进一个 map，map 中有但快照中没有的键不会被删除。

#### 挑战 2: 配置变化期间的客户端请求

+ 处理配置变化最简单的方式是：在切换完成之前禁止所有客户端操作。
	+ 概念上简单，但生产级系统不可行：每次机器加入或下线都会让所有客户端经历长时间停顿。
	+ 更好的方案：系统继续服务那些不受当前配置变化影响的分片。
+ 修改你的方案：若某分片 S 不受 C 到 C' 的配置变化影响，那么在副本组切换到 C' 的过程中，对 S 的客户端操作仍应继续成功。通过 TestChallenge2Unaffected 即完成本部分。
+ 上述优化已不错，但可以更好：
	+ 设副本组 G3 切换到 C 时需要从 G1 获得分片 S1、从 G2 获得 S2。我们希望 G3 一收到某个分片所需的状态就立即开始服务该分片，即使还在等其他分片。
		+ 例如：G1 宕机时，G3 收到 G2 的 S2 数据后就应开始服务 S2，尽管到 C 的切换尚未完成。
+ 修改你的方案：副本组一旦能够服务某个分片就立即开始，即使配置切换仍在进行。通过 TestChallenge2Partial 即完成本挑战。

### 提交方式（Handin procedure）

+ 提交前请最后完整运行一次全部测试。确保代码能工作是你的责任。
+ 另外：Lab 4 分片服务器、Lab 4 shard master、Lab 3 kvraft 必须使用同一个 Raft 实现。评分 Lab 4 时我们会重跑 Lab 2 和 Lab 3 的测试。
+ 提交前请确认你的方案与以下命令配合工作：

```
$ go test raft/...
$ go test kvraft/...
$ go test shardmaster/...
$ go test shardkv/...
```

+ 通过课程提交网站提交代码：https://6824.scripts.mit.edu:444/submit/handin.py/
+ 可以用 MIT 证书登录，或发邮件申请 API key。首次登录后显示你的 API key（XXX），用它从命令行上传：

Part A：

```
$ cd "$GOPATH"
$ echo "XXX" > api.key
$ make lab4a
```

Part B：

```
$ cd "$GOPATH"
$ echo "XXX" > api.key
$ make lab4b
```

+ 到提交网站确认你提交的实验能工作！
+ 可以多次提交。计算延期天数以最后一次提交的时间戳为准。成绩以我们在测试机上运行测试程序、你的方案稳定取得的分数为准。
+ 请在 Piazza 上提问。
