##6.824 2016 Lecture 16: 广域发布/订阅（Wormhole）

[原文地址](https://pdos.csail.mit.edu/6.824/notes/l-wormhole.txt)

##### 论文
+ Wormhole: Reliable Pub-Sub to support Geo-replicated Internet Services，Sharma 等，2015

##### 我们为什么读这篇论文？
+ pub-sub（发布/订阅）是分布式系统的常见构建块
	+ YMB、FAB、Kafka
+ 案例研究：Facebook 的 Wormhole
	+ 由 memcached 所驱动

##### 随着负载增长，网站如何扩展？
+ 一个随时间演化的典型故事：
+ 1. 一台机器：web 服务器、应用、数据库
	+ 数据库把数据存储在磁盘上，提供崩溃恢复、事务、SQL
	+ 应用查询数据库，进行格式化，输出 HTML 等等
	+ 但负载在增长，你的 PHP 应用占用了太多 CPU 时间
+ 2. 多台 web 前端（FE），一个共享的 DB
	+ 这是一个容易的改动，因为 web 服务器 + 应用已经与存储分离
	+ FEs 是无状态的，所有共享（以及并发控制）都经由 DB
	+ 但负载在增长；添加更多 FEs；很快单个 DB 服务器就成了瓶颈
+ 3. 多台 web 前端，数据分片到一簇 DB 上
	+ 按 key 把数据划分到各个 DB 上
		+ 应用查看 key（例如 user），选择正确的 DB
	+ 如果没有超热门的数据，能获得良好的 DB 并行度
	+ 痛苦——跨分片的事务和查询大概行不通
		+ 很难把数据划分得过细
	+ 但 DB 很慢，即使对读操作；为什么不缓存读请求？
+ 4. 多台 web 前端，多个读缓存，多个写 DB
	+ 成本效益高，因为读多，而且 memcached 比 DB 快 10 倍
		+ memcached 只是一个内存哈希表，非常简单
	+ 复杂，因为 DB 和各 memcached 可能失去同步
	+ （下一个瓶颈将是 DB 写——难以解决）

##### Facebook 基础设施的全景图
+ 大量用户、好友列表、状态、帖子、点赞、照片
	+ 看起来新鲜/一致的数据并不关键
	+ 因为人类有容忍度？
+ 高负载：每秒数十亿次操作
	+ 那是一台 DB 服务器吞吐量的 10,000 倍
+ 多个数据中心（至少西海岸和东海岸）
+ 每个数据中心——"region"：
	+ "真正的"数据分片到 MySQL DBs 上
	+ memcached 层（mc）
	+ web 服务器（memcached 的客户端）
+ 每个数据中心的 DBs 包含一份完整副本
+ 西海岸是 master，其他区域通过 MySQL 异步日志复制成为 slave

##### Facebook 在 mc 中存什么？
+ 也许是 userID -> name；userID -> friend list；postID -> text；URL -> likes
+ 基本上是数据库中数据的副本

##### Facebook 的应用如何使用 mc？
+ 读：

```
  v = get(k)  (计算 hash(k) 选择 mc 服务器)
  if v is nil {
    v = fetch from local DB  (从本地 DB 获取)
    set(k, v)
  }
```

+ 写：

```
  v = new value  (新值)
  send k,v to master DB  # 可能在远端 region
```

##### 如何使不同区域的 DB 得到更新？
+ master DB 接收所有写（类似 PNUTS）
+ 把条目添加到事务日志
+ 把事务日志复制到 slaves

##### 如何使不同区域的 mc 获知写？
+ 需要在写之后使 mc 条目失效/更新
	+ eval 部分表明，避免陈旧数据很重要
+ 方案 1：远端 region 的 mc 轮询其本地 DB
	+ 增加了 DB 的读负载
	+ 轮询间隔是多少？
+ 方案 2：wormhole pub/sub

##### Pub/Sub
+ 是分布式系统中的一个常见构建块
+ Facebook 的使用场景
	+ subscriber 是 mc
	+ publisher 是 DB
+ subscribers 链接一个库
	+ 更新配置文件以表达对更新的兴趣
	+ 配置文件存储在 zookeeper 中
+ publishers 读取配置文件以找到 subscribers
	+ 与每个 subscriber 建立一条 flow
	+ 在每条 flow 上异步发送 wormhole 更新
		+ 一组 key-value 对
+ filters（过滤器）
	+ subscribers 把过滤器告诉 publishers
	+ 过滤器是对 wormhole 更新中 keys 的查询
	+ publishers 只发送通过过滤器的更新

##### 投递语义
+ 一条 flow 上的所有更新按顺序投递
+ publisher 为每个 subscriber 维护一个"data marker"（数据标记）
	+ 即该更新在事务日志中的序号
	+ 记录一个 subscriber 已收到了什么
+ publishers 周期性地向 subscriber 询问其已收到了什么
	+ 即 marker 是 subscriber 已收到内容的下界
+ 更新至少被投递一次
	+ publisher 持久化 marker
	+ 如果 publisher 失败，从最后的 marker 开始发送
	+ => subscriber 可能会收到同一个更新两次
+ Q：subscriber 如何处理被投递了多次的更新？
	+ A：对缓存来说没问题
	+ A：应用可以自己做去重过滤
+ Q：一个更新可能永远不会被投递吗？
	+ A：是的，因为事务日志可能已被截断
		+ 日志中的数据只保留 1-2 天

+ Q：为什么 subscriber 不自己跟踪 marker？
	+ A：FB 希望 subscribers 是无状态的

+ Q：为什么 markers 由 subscribers 周期性确认（ack）？
	+ A：对每个更新都 ack 太昂贵
	+ A：投递使用 TCP
		+ 它们不必担心丢包

##### Marker 存放在哪里？
+ SCRD：publisher 把它存在本地持久化存储中
	+ 如果存储不可用，无法切换（fail over）到新的 publisher
		+ 缓存将变得陈旧
	+ 如果存储失败，丢失 marker
	+ 机会：存储/日志通常是被复制的
+ MCRD：publishers 把 marker 存在 Zookeeper 中
	+ 如果 publisher 失败，另一个 publisher 可以接管
	+ 从 zookeeper 读取最后的 marker
	+ 实现挑战：marker 的格式
		+ 同一个日志的副本有不同的二进制格式
		+ 解决方案："逻辑"位置
+ Q：在 Zookeeper 中更新 marker 不是代价很高吗？
	+ A：是的，但只周期性地进行

##### 实现挑战：许多不同的 DB
+ 不想修改其中任何一个以支持 flows
+ 想法：publishers 读取 DB 的事务日志
	+ 用读取库来读取不同的日志格式
	+ 把更新转换成标准格式（Wormhole 更新）
	+ 其中一个 key 是分片标识符

##### 优化 1：caravan（车队）
+ 设计 1：每条 flow 一个 reader
	+ 给 DB 带来太多负载
	+ 在稳态下，所有 readers 读的是相同的更新
+ 设计 2：所有 flows 共用一个 reader
	+ 恢复时性能差
	+ 恢复时每条 flow 可能要从日志中的不同位置开始读
+ 解决方案：每簇 flows 一个 reader（"caravan"）
	+ 实际上，caravans 的数量很少（约 1）
	+ 那一个 caravan 被称为 "lead caravan"（领头车队）

##### 优化 2：flow 的负载均衡
+ 一个应用有若干 subscribers
	+ 应用的数据也是分片的
	+ N 个 DB 分片
	+ M 台应用机器
	+ -> 一台 MC 机器可能有不止 1 个 subscriber
		+ 例如，当它存储 2 个 DB 分片时
	+ Q：创建一条新的 flow 时，哪台应用机器是 subscriber？
+ 两个方案：
	+ 加权随机选择
	+ subscribers 使用 zookeeper

##### 优化 3：一条 TCP 连接
+ 对同一个 subscriber 的若干条 flow 做多路复用
+ subscriber 可能有若干分片
+ 每个分片一条 flow

##### 部署
+ 正在 FB 使用
+ 面向多种 DB 的 readers（MySQL、HDFS、...）
+ 每天 35 Gbyte/s 的更新量
+ # caravans = 1.06

##### 性能
+ Publisher 瓶颈：350 Mbyte/s
+ Subscriber 瓶颈：600,000 updates/s
+ 足以应付生产负载

##### 参考文献
+ Kafka (http://research.microsoft.com/en-us/um/people/srikanth/netdb11/netdb11papers/netdb11-final12.pdf)
