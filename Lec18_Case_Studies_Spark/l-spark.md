##6.824 2014 Lecture 4: Spark 案例研究

[原文地址](https://pdos.csail.mit.edu/6.824/notes/l-spark.txt)

##### 论文
+ Resilient Distributed Datasets: A Fault-Tolerant Abstraction for In-Memory Cluster Computing
+ Zaharia, Chowdhury, Das, Dave, Ma, McCauley, Franklin, Shenker, Stoica
+ NSDI 2012

+ 1996 年起就有了 TreadMarks，而分布式共享内存（Distributed Shared Memory）是一个非常通用的抽象。为什么用 MapReduce？甚至为什么用 TreadMarks？
+ 比方说浏览一个日志，为什么不用普通的抽象（sockets、files 等等）来实现？
	+ 能省很多工作：
		+ 节点之间的通信
		+ 分发代码
		+ 调度工作
		+ 处理故障

+ MapReduce 论文对大数据分析影响很大：简单而强大。
+ 但有点过于死板。其他系统提出了修补方案：

+ Dryad（Microsoft 2007）：任意有向无环图，边是通信通道，可以走磁盘或走 TCP。
	+ 可以实现多次迭代
	+ 可以通过 RAM 流水线化，不必落到磁盘
	+ 非常底层：
		+ 不处理数据分区，想要 100,000 个 mappers？就加 100,000 个节点
		+ 如果 RAM 用完了怎么办？（简略提到把 TCP 通道"降级"为磁盘文件）
	+ 不在运行中途做 checkpoint/复制（所以失败可能代价很高）

+ * Pig latin（Yahoo 2008）：编译到 MapReduce 的编程语言。增加了"数据库风格"的算子，主要是 Join
+ Join：dataset 1 (k1,v1)，dataset 2 (k1, v2)。==> (k1, v1, v2)，取笛卡尔积（相同 k1 的 v1、v2 的所有组合元组）
+ 例子：dataset 1：网站上对所有商品的点击；dataset 2：人口统计（用户年龄）；想要每个商品的顾客平均年龄。
	+ 允许多次迭代
	+ 能表达更多
	+ 仍然有来自 MR 的死板性（map 之后写磁盘，reduce 之后写副本存储，RAM）

##### Spark

+ 一个大规模分布式计算框架。
	+ 富有表现力的编程模型（可以表达迭代和 joins）
	+ 让用户控制故障容忍与性能之间的权衡
		+ 如果用户频繁地 persist（使用 REPLICATE），恢复快，但执行慢
		+ 如果不频繁，执行快但恢复慢

+ 发布相对较晚，但已被（部分列表）IBM、Groupon、Yahoo、Baidu.. 使用
+ 当数据集（或其大部分）可以放进内存时，可以获得可观的性能收益，因此预计会获得更多采用。
+ MapReduce 是简单的

+ 弹性分布式数据集（Resilient Distributed Datasets）的抽象：一个 RDD 是一组记录分片（partitions）的集合。
+ RDD 上的两种操作：
	+ Transformations（转换）：从已有 RDD 计算出新 RDD（flatMap、reduceByKey）
		+ 这只是指定一个计划；运行时是惰性的——不必物化（计算），因此它不会。
	+ Actions（动作）：请求某种效果的地方：把结果存起来、获取某个具体的值等。
		+ 促使 RDD 物化。

##### 逻辑回归（来自论文）：

```
val points = spark.textFile(...)
		.map(parsePoint).persist()
var w = // random initial vector
for (i <- 1 to ITERATIONS) {
    val gradient = points.map{ p =>
	p.x * (1/(1+exp(-p.y*(w dot p.x)))-1)*p.y
    }.reduce((a,b) => a+b)
    w -= gradient
}
```

* w 随闭包一起发送到各个节点
* 每个循环迭代都会物化出一个新的 RDD

##### PageRank（来自论文）：

```
val links = spark.textFile(...).map(...).persist() // (URL, outlinks)
var ranks = // RDD of (URL, rank) pairs
for (i <- 1 to ITERATIONS) {
  // Build an RDD of (targetURL, float) pairs
  // with the contributions sent by each page
  val contribs = links.join(ranks).flatMap {
     (url, (links, rank)) =>
    links.map(dest => (dest, rank/links.size))
}
// Sum contributions by URL and get new ranks
  ranks = contribs.reduceByKey((x,y) => x+y)
     .mapValues(sum => a/N + (1-a)*sum)
}
```

##### 什么是 RDD（表 3、第 4 节）
+ 分片（partitions）的列表
+ (父 RDD，宽/窄依赖) 的列表
+ 用于计算的函数
+ 分区（partitioning）方案
+ 计算放置提示
+ 每个转换接收一个（或多个）RDD，输出转换后的 RDD。

+ Q：为什么 RDD 要携带关于其分片的元数据？
+ A：这样依赖多个 RDD 的转换就能知道是否需要洗牌（shuffle）数据（宽依赖）还是不需要（窄依赖）
+ 让用户能够控制局部性，并减少洗牌。

+ Q：为什么要区分窄依赖和宽依赖？
+ A：为了应对故障。
	+ 窄依赖只依赖少数需要重新计算的分区。
	+ 宽依赖可能需要整个 RDD

##### 处理故障。
+ 当 Spark 计算时，默认它只生成一份结果副本，不做复制。没有复制的话，不管放在 RAM 还是磁盘，如果节点永久性失败，数据就没了。
+ 当某个分区丢失需要重新计算时，调度器需要找到一种方法来重新计算它。（故障可以通过心跳检测）
	+ 需要计算它所依赖的所有分区，直到一个在 RAM/磁盘上、或副本存储中的分区。
	+ 如果是宽依赖，需要该依赖的所有分区来重新计算；如果是窄依赖，只需要该 RDD 的一个

+ 因此两个机制使得故障恢复成为可能：lineage（血缘），以及把哪些分区持久化（放到一个节点或做复制）的策略
+ 我们之前讲过 lineage（Transformations）

+ 用户可以对一个 RDD 调用 persist。
	+ 带 RELIABLE 标志，会保留多份副本（如果可能放 RAM，RAM 满了放磁盘）
	+ 带 REPLICATE 标志，会写到稳定存储（HDFS）
	+ 不带标志，会尝试保留在 RAM（RAM 满了会溢出到磁盘）

+ Q：persist 是转换还是动作？
+ A：都不是。它不创建新的 RDD，也不引起物化。它是给调度器的一个指令。

+ Q：调用不带标志的 persist，是否能保证故障发生时该 RDD 不必重新计算？
+ A：不能。没有复制，所以持有某个分区的节点可能失败。
+ 复制（无论是 RAM 中还是稳定存储中）是必要的

+ 目前只有通过对 persist 的调用进行手动 checkpoint。
+ Q：为什么要实现 checkpoint？（它很昂贵）
+ A：长的 lineage 可能导致很大的恢复时间。或者当存在宽依赖时，单个失败可能要求重新计算很多分区。

+ Checkpointing 就像买保险：付出写入稳定存储的代价，以便在故障时能更快恢复。
+ 取决于故障的频率和更慢恢复的代价
+ 自动 checkpointing 会把这些考虑在内，连同数据大小（写入需要多长时间）和计算时间。

+ 因此可以通过重新计算 lineage 来应对节点故障，直到那些能从 RAM/磁盘/副本存储读到的分区。
+ Q：Spark 能处理网络分区（network partition）吗？
+ A：无法与调度器通信的节点会显得像死了一样。从调度器可达的那部分网络可以继续
	+ 计算，只要它有足够的数据来开始 lineage（如果所需分区的副本全都不可达，集群
	+ 就无法前进）

##### 内存不够时怎么办？
+ - 对分片使用 LRU（最近最少使用）
	+ - 先对未持久化的
	+ - 然后对已持久化的（但它们会可用在磁盘上。确保用户不能超额预订 RAM）
+ - 用户可以通过"persistence priority"（持久化优先级）控制逐出的顺序
+ - 没有理由不丢弃未持久化的分片（如果它们已经被使用过）

+ 不应该丢弃那些仍然需要但尚未使用过的 RAM 中的分区。

##### 退化为"几乎" MapReduce 的行为
+ 在图 7 中，k-means 在 100 个 Hadoop 节点上耗时 76-80 秒
+ 在图 12 中，k-means 在 25 个 Spark 节点上（不允许任何分区驻留内存）耗时 68.8
+ 差别可能是因为 MapReduce 在 reduce 之后会使用副本存储，而 Spark 默认只是溢出到本地磁盘，没有网络时延，也没有副本上的 I/O 负载。
+ 没有任何架构上的理由说 Spark 会比 MR 慢

+ Spark 假定它运行在一个隔离的内存空间（多个调度器不能很好地共享内存池）。
+ 可以用"统一内存管理器"（unified memory manager）来解决
+ 注意，当 RDD 在作业之间被复用时，它们本来就需要运行在同一个调度器上才能获益。

##### （来自 [P09]）
+ 为什么不用并行数据库？商业上可用的有："Teradata、Aster Data、Netezza、DATAl-legro（因此很快还有 Project Madison 的 Microsoft SQL Server）、Dataupia、Vertica、ParAccel、Neoview、Greenplum、DB2（通过 Database Partitioning Feature）和 Oracle（通过 Exadata）"

+ 当时，并行 DBMS 是：
	+ 有些昂贵，且很难设置正确
	+ SQL 是声明式的（vs 过程式）
	+ 需要 schema、索引等（在某些情况下是优点）
	+ "不是这里做的"

+ Piccolo [P10] 使用一个分布式 key-value 存储的快照来处理容错。
- 计算由控制函数（control functions）和内核函数（kernel functions）组成。
- 控制函数负责设置表（以及局部性）、启动内核、同步（等待所有内核完成的 barriers），以及开始 checkpoints
- 内核使用 key-value 存储。有一个函数来合并冲突的写。
- 使用 Chandy-Lamport 做 checkpoints
* 所有数据都必须能放进 RAM
* 要恢复，所有节点都需要回滚（代价高）
* 没有办法缓解 stragglers（掉队者），不能仅仅重跑一个内核而不回滚到快照

+ [P09] "A Comparison of Approaches to Large-Scale Data Analysis"，Pavlo 等，SIGMOD'09
+ [P10] Piccolo: Building Fast, Distributed Programs with Partitioned Tables，Power 和 Li，OSDI'10
