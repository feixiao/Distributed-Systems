# 第 6 章：CloudWeGo vs go-zero 选型与工程骨架

> **本章核心问题**：两个在 Go 社区最热门的微服务框架，底层设计哲学到底差在哪？真实项目的目录结构怎么摆？我该怎么选？

## 6.1 两种截然不同的设计哲学

- **go-zero：强约束的“精装全家桶”（Opinionated）**
  - 核心思想：**用工具约束人**。通过 `goctl` 从 `.api`、`.proto`、`.sql` 文件一键生成整套分层代码和缓存模板，同时把 BBR 降载、Google SRE 熔断、限流、etcd 发现、日志监控全部默认配齐。
  - 优点：团队里不管谁写，目录和风格高度一致，上手极快，内置稳定性护栏省心。
  - 代价：自由度较低，协议绑定 HTTP + gRPC，想深度魔改底层网络传输或序列化比较别扭。

- **CloudWeGo：高性能的“模块化拼装栈”（Modular）**
  - 核心思想：**极致性能 + 接口解耦**。HTTP 交给 **Hertz**，RPC 交给 **Kitex**，网络层用自研 **Netpoll**，Rust 侧有 **Volo**，注册中心/链路/配置/限流全通过 `kitex-contrib` 插件自由替换。
  - 优点：高并发低延迟下 CPU 和内存开销极低（FastPB/Frugal 编解码 + 多路复用），支持 Thrift/Protobuf/gRPC 多协议，原生支持 **Proxyless xDS** 对接 Istio，且自带 Backup Request、灵活路由、定向主机推送等高阶治理能力。
  - 代价：**不包办** ORM、缓存封装和业务层脚手架，团队需要自己定数据库/缓存/项目分层规范。

---

## 6.2 核心能力全景对照

| 维度 | go-zero | CloudWeGo（Hertz + Kitex） |
|---|---|---|
| **HTTP / BFF** | `rest`（基于标准 `net/http`） | `Hertz`（默认 `Netpoll`，可切标准库） |
| **内部 RPC** | `zRPC`（封装 `google.golang.org/grpc`） | `Kitex`（自研 `Netpoll` + TTHeader/gRPC） |
| **IDL 与代码生成** | `goctl`（`.api` + `.proto` + `.sql` 全链路生成） | `hz` + `kitex`（专注接口与极速编解码生成） |
| **数据与缓存层** | 内置 `core/stores/sqlx` + `core/stores/sqlc`（自带单行缓存旁路模板，注意非第三方 `sqlc.dev`） | 不绑定，自选 GORM / Ent / sqlx + `go-redis` |
| **内置稳定性** | BBR 自适应降载 + SRE 熔断 + Redis 限流（开箱默认开） | 并发/QPS 限流 + 熔断 + 重试预算 + Backup Request |
| **服务发现** | 内置 etcd / K8s Endpoints / 直连 | 插件化（etcd / Nacos / Consul / K8s / DNS） |
| **Service Mesh** | 走标准 gRPC + Envoy Sidecar（底层 gRPC 亦支持原生 Proxyless xDS） | 支持 Sidecar，也提供一等集成的 **Proxyless xDS**（免 Sidecar 两跳延迟） |
| **多语言互通** | 通过标准 gRPC / Protobuf 互通 | 原生覆盖 Thrift/Protobuf/gRPC，且与字节开源 Rust 框架 **Volo** 生态同源 |

---

## 6.3 典型工程目录骨架对比

新手最容易卡在“代码到底怎么分目录”。下面是最常见的 Monorepo（多服务同仓）骨架对比：

### A. go-zero 风格（按 API + RPC + Model 分层，高度标准化）

```text
my-project/
├── app/
│   ├── bff/                     # HTTP/BFF 层 (go-zero rest)
│   │   ├── bff.api              # API 契约定义 (goctl 生成)
│   │   └── internal/
│   │       ├── config/          # 配置结构体
│   │       ├── handler/         # 路由解析层 (薄，不写业务)
│   │       ├── logic/           # 编排调用各 RPC
│   │       └── svc/             # ServiceContext (装配 RPC 客户端/中间件)
│   └── item/                    # 领域微服务 (go-zero zRPC)
│       ├── item.proto           # Protobuf 契约
│       └── internal/
│           ├── logic/           # 领域业务逻辑
│           ├── server/          # RPC 入口适配
│           ├── svc/             # 装配 DB/Redis/MQ 客户端
│           └── model/           # goctl model 生成的 sqlc 带缓存数据层
└── deploy/                      # Dockerfile / K8s manifests / compose
```

### B. CloudWeGo 风格（IDL 集中管理 + Hertz/Kitex 清晰分离）

```text
my-project/
├── idl/                         # 全仓唯一契约源 (统一 Protobuf 或 Thrift)
│   ├── api/item.proto           # HTTP 接口注解 (Hertz)
│   └── rpc/item.proto           # 内部 RPC 接口 (Kitex)
├── kitex_gen/                   # kitex 工具生成的 RPC 代码 (禁止手改)
├── cmd/
│   ├── api/                     # BFF 入口 (Hertz)
│   │   ├── biz/handler/         # HTTP Handler
│   │   ├── biz/router/          # 路由注册
│   │   └── rpc/                 # 初始化各 Kitex Client (连接池/重试/熔断)
│   └── item/                    # 领域服务入口 (Kitex Server)
│       ├── handler.go           # RPC 接口实现 (只做参数校验与分发)
│       ├── service/             # 核心业务逻辑
│       ├── dal/                 # 数据访问层 (DB / Redis / Outbox)
│       └── mq/                  # 事件发布 / 消费逻辑
└── pkg/                         # 跨服务共享的轻量基础设施 (OTel、错误码、配置加载)
```

> **一条通用的代码洁癖规则**：无论是 go-zero 还是 CloudWeGo，**工具生成的目录（如 `kitex_gen/`、`pb/`）永远不要手改**；Handler 层只做协议解析与错误码映射，核心逻辑放 `logic/` 或 `service/`，这样才能单独写单元测试而不必启动整个网络框架。

---

## 6.4 治理基础设施的三阶段演进（别一步到位）

选完框架后，服务发现和治理建议按服务数量分阶段演进，不要在只有 3 个服务时就硬上 Istio：

1. **阶段 1（< 15 个服务）**：直接用 **K8s Headless Service + Endpoints/EndpointSlices** 做客户端发现（go-zero 原生支持 `k8s://` target；HTTP 短连接可用普通 ClusterIP Service，但 gRPC/Kitex 长连接必须走 Headless 避免 L4 负载不均），无需额外维护 etcd/Nacos 集群；日志和指标先跑起来。
2. **阶段 2（15–150 个服务）**：引入独立的 **etcd / Nacos / Consul** 管理服务发现与动态配置热更新；全量接入 **OpenTelemetry**；启用超时传递、熔断、限流与灰度泳道标签路由。
3. **阶段 3（> 150 个服务 / 多语言混栈）**：引入 **Istio** 统一控制面下发流量治理与 mTLS 加密规则；Go 侧对延迟敏感的核心链路在 CloudWeGo Kitex 上切 **Proxyless xDS**。

---

## 6.5 一句话选型指南

- **选 go-zero**：中小团队、快速验证业务、成员 Go 经验参差不齐，需要框架直接管住代码规范并提供开箱即用的限流/熔断/缓存模板。
- **选 CloudWeGo**：流量规模大、对 P99 延迟和序列化 CPU 敏感、需要自定义通信协议/长连接网关（复用 `Netpoll`）、或者未来会引入多语言（Rust/C++/Java）和 Service Mesh。

## 本章小结与自测

- go-zero 卖的是**约束与工程效率**，CloudWeGo 卖的是**性能与治理自由度**；两者解决的是同一套分层架构问题，没有绝对优劣，只有团队和流量约束是否匹配。

**思考题**：
1. 为什么在 Monorepo 里强烈建议把 `.proto` / `.thrift` 集中放在顶层 `idl/` 目录，而不是散落在各个服务自己维护副本？
2. 如果你的项目只有 4 个 Go 微服务，并且已经跑在 Kubernetes 上，额外再搭一套 3 节点 etcd 集群专门给微服务做注册中心，收益和成本分别是什么？

---
[← 上一章：分布式稳定性四件套](./05-resilience.md) | [目录](./README.md) | [下一章：常规架构的边界与进阶变体 →](./07-architecture-variants.md)
