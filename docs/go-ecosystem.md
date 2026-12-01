# Go 生态常见分布式系统与消息队列

本文总结 Go 生态中常见的分布式系统组件与消息队列，按类别组织，每条目给出定位、常用客户端库与适用场景。

## 共识与 KV 存储

### etcd
etcd 是 Go 编写的强一致分布式 KV 存储，内置 Raft 共识（`go.etcd.io/raft`），是 Kubernetes 的默认元数据存储，也是服务发现、配置管理、分布式锁的主流选择。

## 消息队列

### NATS
NATS 是用 Go 编写的高性能轻量级消息系统，客户端为 `nats.go`，核心是低延迟发布/订阅，JetStream 提供持久化流与消费组，适合微服务内通信与事件溯源。

## RPC 与微服务

### gRPC
gRPC 是 Google 开源的 RPC 框架，Go 客户端为 `grpc-go`，基于 HTTP/2 与 Protocol Buffers，支持流式调用、拦截器与双向流，是 Go 微服务间通信的事实标准。
