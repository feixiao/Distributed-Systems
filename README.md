# Distributed-Systems

MIT课程[《Distributed Systems 》](http://nil.csail.mit.edu/6.824/2016/schedule.html)(6.824)学习和翻译。

## 仓库内容

+ **课程笔记**：每个 `Lec*` 目录包含课堂讲义（`l-*.txt`，英文原文）、中文翻译（`.md`）和原始论文（PDF）：
  - Lec01 课程介绍/MapReduce、Lec02 RPC与线程、Lec03 GFS、Lec04 主副本复制、Lec05/Lec06 Raft、
    Lec08 ZooKeeper、Lec09 分布式事务(2PC)、Lec10 乐观并发控制、Lec11 FaRM、
    Lec13 Bayou(离线操作)、Lec14 PNUTS(宽松一致性)、Lec15 Dynamo、Lec16 广域发布/订阅、
    Lec17 一致性度量、Lec18 Spark、Lec19 Borg、Lec20 DHT与BitTorrent、Lec21 Bitcoin
+ **实验说明**：`Lec01/lab1.md`、`Lec05/lab2_Raft.md`、`6.824/lab3.md`、`6.824/lab4.md`
+ **实验代码**：`6.824/src` 为五个实验的代码骨架（已去掉实现、注释全部翻译为中文）：
  - lab1 MapReduce：`mapreduce`、`labrpc`
  - lab2 Raft：`raft`
  - lab3 容错键值服务：`kvraft`、`kvpaxos`、`diskv`、`paxos`
  - lab4 分片键值服务：`shardmaster`、`shardkv`、`viewservice`、`paxos-shardkv`、`paxos-shardmaster`
  - lab5 主副本复制：`pbservice`、`lockservice`
  - `main/` 为各实验的客户端与服务端程序（wc、ii、diskvd、pbc、pbd、lockc、lockd、viewd）
+ **Go 工程延伸文档（`docs/`）**：
  - [Go 分布式系统架构入门教程（CloudWeGo / go-zero 视角）](./docs/architecture/README.md)：从 6.824 原理到生产微服务架构、稳定性治理、框架选型与 6 大典型应用场景实战
  - [Go 分布式组件与消息队列选型速查](./docs/go-ecosystem.md)：覆盖 Go 生态 90+ 分布式存储、协调、队列、RPC 与可观测组件

#### 资料推荐
+ [《大规模分布式存储系统》](https://book.douban.com/subject/25723658/)
+ [《分布式系统原理介绍》](http://pan.baidu.com/s/1geU1XAz)
+ [awesome-distributed-systems](https://github.com/kevinxhuang/awesome-distributed-systems)
+ [一名分布式存储工程师的技能树是怎样的？](https://www.zhihu.com/question/43687427/answer/96306564)
+ [袖珍分布式系统](http://www.jianshu.com/c/0cf64976a481)
