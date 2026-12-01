# Go 生态常见分布式系统与消息队列

本文总结 Go 生态中常见的分布式系统组件与消息队列，按类别组织：共识与 KV 存储、编排与服务发现、消息队列/流、RPC 与微服务、任务队列、可观测性。每条目给出定位、常用 Go 客户端/库与典型适用场景。

## 共识与 KV 存储

### etcd
etcd 是用 Go 编写的强一致分布式 KV 存储，内置 Raft 共识（`go.etcd.io/raft`），提供 watch 机制、租约与分布式锁（concurrency 包）。它是 Kubernetes 的默认元数据存储，也是服务发现、配置管理、选主的标杆实现，客户端 `go-client-v3` 官方维护。

### Consul
Consul（Go 编写）是服务发现 + KV 存储 + 健康检查一体方案，用 Raft 同步状态，内置多数据中心联邦（WAN gossip，`hashicorp/memberlist`）与自动 DNS 接口。客户端 `hashicorp/consul/api` 是官方 Go 库，适合多数据中心微服务发现与配置下发。

### ZooKeeper
ZooKeeper 是 Java 系的分布式协调服务（ZAB 协议），Go 侧常用客户端有 `go-zookeeper` 与基于 client 协议的 `zk` 库。广泛用于配置管理、分布式锁、领导者选举与 KRaft 之前的 Kafka 元数据，适合已有 Java 基础设施的混合栈。

### CockroachDB
CockroachDB 是 Go 编写的分布式 NewSQL 数据库，基于 Raft 分片复制，支持强一致、可水平扩展的 SQL（含地理分布多 Region 部署）。客户端直接用标准 `database/sql` + `pgx`/`lib/pq`（Postgres 协议），适合需要全局强一致 SQL 的事务型业务。

### TiDB
TiDB 是 PingCAP 的 Go 系分布式 HTAP 数据库：TiDB 服务器兼容 MySQL 协议，TiKV 存储层用 Raft + MVCC，Placement Rules 与 PD 调度器管理放置。Go 客户端即 `go-sql-driver/mysql`，适合 MySQL 平滑迁移 + 在线扩展的 OLTP 场景。

### FoundationDB
FoundationDB 是 Y 计划（YugaByte）系的分布式文档/键值数据库，事务层支持严格一致 MVCC，是 Rippled、Riot Games 等的高吞吐底座。Go 客户端 `foundationdb/fdb-go` 提供事务、Mutation 与异步回调 API，适合超高吞吐自定义存储引擎。

## 编排与服务发现

### Kubernetes
Kubernetes 是 Go 编写的容器编排系统，Go 生态围绕它形成了 `client-go`（REST 客户端、Informer/Lister、工作队列）与 `controller-runtime`（Controller 模式 + Reconcile + CRD 脚手架）两大事实标准，几乎所有 Go 中间件（etcd、NATS、Kafka Operator）都以 Operator 形式提供。

### Memberlist (gossip)
`hashicorp/memberlist` 是 Go 的 Gossip 成员管理库（Consul、Nomad 的底座），提供节点发现、心跳、失败探测与关键状态广播，O(1) 扩展、无中心。配合 `hashicorp/serf`（更高层）可直接用于自组集群的节点发现与故障感知。

## 消息队列 / 流

### NATS
NATS 是 Go 编写的高性能轻量消息系统，核心是低延迟（微秒级）发布/订阅与请求-响应，客户端 `nats.go` 由官方维护。适合微服务内部事件、服务网格旁路、高扇出场景；协议极简（非 HTTP），单集群延迟与吞吐在 Go 生态 MQ 中最佳。

### NATS JetStream
JetStream 是 NATS 的持久化流层（Kafka-like）：流（Stream）、消费组（Consumer）、恰好一次投递、消息保留策略。客户端仍用 `nats.go`（`js` 子包），比 Kafka 轻量得多，适合需要持久化但不想引入 Java 栈的团队与事件溯源。

### Kafka
Kafka 是 Java 编写的分布式日志/流平台，Go 客户端主流为 `segmentio/kafka-go`（纯 Go，无 CGO）与 `Shopify/sarama`（老牌，功能全，CGO 可选）。适合高吞吐事件管道、日志聚合、流处理（Flink/Spark 对接）；Go 侧常作生产/消费端接入。

### RabbitMQ
RabbitMQ 是 AMQP 0-9-1 协议的复杂路由队列（Exchange/Binding 模型），Go 客户端有 `rabbitmq/amqp091-go`（官方）与 `streadway/amqp`（golang-labs）。适合任务队列、复杂路由拓扑、可靠投递（confirm/tx）的传统企业场景。

### Apache Pulsar
Pulsar 是 Apache 的分布式流-队列统一平台（Broker + BookKeeper 分层，计算存储分离），Go 客户端 `apache/pulsar-client-go` 官方维护。原生支持多租户、跨地域复制、分层存储与低延迟队列语义，适合云原生多集群事件基础设施。

### Redis Streams
Redis 提供 `XADD/XREAD/XGROUP` 的轻量流（Redis Streams），Go 客户端 `go-redis/redis/v9` 原生支持消费组与待处理列表（XAUTOCLAIM）。适合中小规模任务队列、实时队列（队列语义 + 低延迟 + 缓存复用），不满足高吞吐长保留场景。

### MQTT
MQTT 是 IoT 专用发布/订阅协议（QoS 0/1/2、遗嘱消息、保留消息），Go 客户端 `eclipse/paho.mqtt.golang` 最常用。适合海量设备接入、传感器遥测、BDD 低带宽场景；EMQX（Go 编写）是常见的高性能 Broker。

### ZeroMQ
ZeroMQ（ØMQ）不是中间件而是"异步消息内核"库（inproc/ipc/tcp 绑定），Go 客户端为 `pebble/zmq4`。提供 pub/sub、push/pull、req/rep 等无 Broker 直接点对点拓扑，适合低延迟进程/节点间管道与自定义传输层。

### Amazon SQS
Amazon SQS 是 AWS 全托管队列（标准/FIFO 两种），Go 客户端为 `aws/aws-sdk-go-v2` 的 `service/sqs` 包。默认至少一次投递 + 可见性超时 + 延迟消息，适合云内解耦的微服务任务分发，免运维。

### Amazon Kinesis
Amazon Kinesis 是 AWS 全托管流平台（Shard 分区 + 消费者库/Streams 两种消费模式），Go 客户端同样是 `aws-sdk-go-v2` 的 `service/kinesis` + `kinesis/agent`（消费者库本地化）。适合云端日志/点击流/遥测的长时窗口消费与 KCL 风格并行消费。

## RPC 与微服务

### gRPC
gRPC 是 Google 的 RPC 框架，Go 官方客户端 `google.golang.org/grpc` 基于 HTTP/2 + Protobuf，支持四种流模式、拦截器、负载均衡与 xDS 集成，是 Go 微服务间同步通信的事实标准，通常配合 Envoy/Linkerd 做服务网格数据面。

### Dubbo-Go
`apache/dubbo-go` 是 Apache Dubbo（Java RPC + 服务治理）的 Go 实现，支持 Triple（gRPC 超集）与 Dubbo 2.x 协议、注册中心（Nacos/ZK）对接与服务治理。适合 Java/Go 混合栈团队复用已有 Dubbo 治理体系，纯新 Go 项目更多选 gRPC。

## 任务队列

### asynq
`hibiken/asynq` 是基于 Redis 的 Go 任务队列库：单库单进程即可运行，支持定时/周期任务、优先级、重试（指数退避）、多队列并发与 Web 管理面板（asynqmon）。适合中小项目用 Redis 替代 Celery 类方案的轻量异步任务。

### River
`riverqueue/river` 是构建在 Postgres 上的 Go 任务队列（CTE 原子认领、无额外依赖），支持重试、唯一性约束、并发控制与作业锁迁移。适合已重度使用 Postgres、不想再引入 Redis/中间件团队的可靠性任务队列。

## 可观测性

### Prometheus
Prometheus 是 CNCF 的 Go 编写时序监控（Pull 模型 + PromQL），Go 客户端 `prometheus/client_golang` 提供 Counter/Gauge/Histogram/Summary 与 `promhttp` 导出器，是 Go 服务指标埋点的默认选择，通常配 Grafana 展示。

### VictoriaMetrics
VictoriaMetrics 是 Go 编写的高性能时序数据库（Prometheus 兼容 API，压缩率与查询速度显著优于原生 TSDB），客户端可直接用 `prometheus/client_golang` 推送或 `victoriametrics/prometheusremotewrite` 远程写。适合大规模指标存储与长期保留。

### OpenTelemetry
OpenTelemetry（OTel）是 CNCF 的可观测性统一标准，Go SDK 为 `go.opentelemetry.io/otel`（Traces/Metrics/Logs + Resource 语义约定），导出器覆盖 OTLP/Prometheus/Zipkin。适合多语言统一 Trace 体系、跨服务链路追踪与标准化埋点，是 gRPC 微服务的标准配套。
