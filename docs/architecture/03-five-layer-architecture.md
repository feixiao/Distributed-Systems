# 第 3 章：通用五层架构拆解

> **本章核心问题**：把一个完整的 Go 分布式系统切开，标准的五层分别承担什么职责？CloudWeGo 和 go-zero 的组件各自落在哪一层？

经过第 2 章的演进，绝大多数成熟的 Go 分布式后端最终都会收敛到下面这张**五层 + 横切控制面**的标准架构图：

```mermaid
flowchart TB
    Client["Client (Web / App / 小程序 / OpenAPI)"]

    subgraph L1["第 1 层：边缘网关与 BFF 层"]
        Edge["API Gateway (Envoy / APISIX / Nginx)"]
        BFF["BFF HTTP 服务 (Hertz / go-zero rest)"]
        Edge --> BFF
    end

    subgraph L2["第 2 层：无状态领域服务层 (RPC Mesh)"]
        direction LR
        S1["领域服务 A (Kitex / zRPC)"]
        S2["领域服务 B (Kitex / zRPC)"]
        S3["领域服务 C (Kitex / zRPC)"]
        S1 -->|"二进制 RPC"| S2
        S1 -->|"二进制 RPC"| S3
    end

    subgraph L3["第 3 层：异步事件与编排层"]
        direction LR
        MQ["消息队列 (Kafka / RocketMQ / NATS)"]
        Worker["异步消费 Worker"]
        Orch["长流程 / 分布式事务 (DTM / Temporal)"]
        MQ --> Worker
    end

    subgraph L4["第 4 层：数据与缓存底座 (有状态)"]
        direction LR
        Cache["Redis (缓存 / 限流 / 分布式锁)"]
        DB["关系库 / 分布式 SQL (MySQL / PG / TiDB)"]
        Search["搜索 / 对象存储 (ES / MinIO)"]
    end

    subgraph L5["第 5 层：横切控制面与可观测性"]
        direction LR
        Ctrl["注册与配置中心 (etcd / Nacos / Istio xDS)"]
        Obs["OpenTelemetry + Prometheus + Tempo + Loki"]
    end

    Client --> Edge
    BFF -->|"协议转换 / 聚合裁剪"| S1
    L2 --> MQ
    L2 -.-> Orch
    L2 --> L4
    Worker --> L4
    L5 -.->|"发现 / 配置 / 规则下发"| L1
    L5 -.->|"发现 / 配置 / 规则下发"| L2
    L1 -.->|"Trace / Metric / Log"| Obs
    L2 -.->|"Trace / Metric / Log"| Obs
```

下面逐层拆解每一层的**职责边界**和**绝对不能做的事**。

---

## 3.1 第 1 层：边缘网关与 BFF 层

这一层分成两段，职责不同：

- **API Gateway（L7 代理，如 APISIX / Envoy / Kong / Traefik）**：
  - 处理所有服务都一样的纯流量问题：HTTPS/TLS 卸载、全局 IP 限流、WAF 防攻击、按路径转发。
  - **不写业务逻辑**。
- **BFF（Backend For Frontend，Hertz / go-zero `rest`）**：
  - 面向前端/客户端形态定制接口：把 HTTP/JSON 转成内部 RPC 请求；并行调用多个领域服务并**聚合裁剪字段**（比如把用户信息 + 列表数据拼成一个响应返回给 App，减少移动端多次弱网 RTT）。
  - 负责登录态校验（解析 JWT 拿到 `user_id` 后放入 Context 传给下游）。
  - **不直接读写领域数据库**：BFF 只编排，不拥有核心业务状态。

---

## 3.2 第 2 层：无状态领域服务层（RPC Mesh）

这里是 **CloudWeGo Kitex** 和 **go-zero zRPC** 的主战场。

- **为什么内部不用 HTTP/JSON，而用 RPC（Protobuf / Thrift）？**
  1. **强契约（IDL 先行）**：先写 `.proto` 或 `.thrift` 定义接口和字段类型，自动生成服务端和客户端代码，调用方和被调方不会因为少传一个 JSON 字段上线才报错。
  2. **传输效率高**：二进制编码体积小、编解码 CPU 消耗远低于 JSON 反射；底层基于 HTTP/2 或自研多路复用协议（如 Kitex TTHeader + Netpoll），少量 TCP 长连接即可并发跑成千上万个请求。
  3. **内建治理挂点**：拦截器/中间件天然统一挂载超时、熔断、负载均衡、Trace 上下文透传。
- **拆分粒度红线**：
  - 按**业务领域和数据一致性边界**拆（比如账号域、核心交易域、通知域），而不是按数据库表拆。
  - 同步调用链深度尽量控制在 **3 跳以内**（`BFF -> Service A -> Service B`），超过 4 跳往往意味着拆分过碎。

---

## 3.3 第 3 层：异步事件与编排层

并非所有跨服务协作都要“同步等待结果”：

- **事件总线（Kafka / RocketMQ / NATS）**：
  - 用于解耦主流程与旁路动作（通知、统计、搜索同步、风控），以及突发写流量的削峰。
  - 记住一条分工：**能异步就别同步**，主链路越短，系统越稳。
- **异步 Worker**：
  - 独立的 Go 消费进程，与在线 RPC 进程隔离部署。即使某个消费任务积压或跑慢了，也绝不影响在线接口的延迟。
- **编排器（DTM / Temporal）**：
  - 当业务确实需要跨越多个服务且失败必须精确回滚（Saga 补偿 / TCC），或者流程持续几天（定时超时、人工审批、多次重试）时引入；普通场景优先用“本地事务 + MQ”，不要上来就上重型编排器。

---

## 3.4 第 4 层：数据与缓存底座（有状态）

这一层承接全部状态，核心原则是**按数据访问特征选型，不拿一种存储干所有事**：

| 数据特征 | 典型底座 | 关键架构约定 |
|---|---|---|
| 核心强一致关系数据 | MySQL / PostgreSQL / TiDB | 单服务独占库；热点写单库扛不住再考虑按分片键水平拆分或切分布式 SQL |
| 高频热点读 / 计数 / 短暂状态 | Redis | 永远把它当**可丢失的加速层**（除非明确接受 AOF/持久化约束）；所有 Key 必须设 TTL；分布式锁仅适合容忍主从切换偶发失效的轻量互斥，强一致锁应选 etcd 或数据库 |
| 全文检索 / 复杂多维过滤 | Elasticsearch / OpenSearch | 只作只读副索引，由主库 Binlog（CDC）或 MQ 异步同步，**不作唯一真源** |
| 图片 / 视频 / 大文件 | 对象存储（S3 / OSS / MinIO）+ CDN | 客户端拿签名 URL 直传对象存储，大文件流不要穿你的 Go 业务服务 |

---

## 3.5 第 5 层：横切控制面与可观测性

这一层不直接处理业务数据，但决定了系统能否在生产环境活下去：

- **服务发现与动态配置（etcd / Nacos / Consul / K8s Endpoints）**：
  - 实例启动时注册自己的 `IP:Port` 并定期续租，下线时主动摘除。
  - 动态配置用于在不重启进程的前提下调整开关（如限流阈值、降级开关、灰度比例）。
  - **关键铁律**：客户端必须有**本地内存缓存**，注册中心短暂故障时不能把正在运行的调用链全部打断。
- **可观测三支柱（OpenTelemetry 为标准接入层）**：
  - **Metrics（Prometheus）**：看全局健康——QPS、错误率、P50/P95/P99 延迟（四大黄金指标：延迟、流量、错误、饱和度）。
  - **Traces（Tempo / Jaeger）**：看单次请求——穿过 5 个服务到底哪一跳耗了 800ms。
  - **Logs（Loki / ELK）**：看具体现场——带上 `trace_id` 的结构化 JSON 日志，定位具体哪一行报错。

---

## 本章小结与自测

- 每一层都有清晰边界：**网关不管业务、BFF 不直连库、领域服务不跨库、MQ 负责削峰解耦、控制面不进数据面关键路径**。
- CloudWeGo 和 go-zero 的核心代码主要生活在第 1 层（BFF）和第 2 层（RPC），通过标准化插件与第 3、4、5 层协作。

**思考题**：
1. 如果一个产品需求需要把用户头像上传到服务器并保存，为什么不应该让客户端把 10MB 图片 POST 到你的 Hertz / go-zero 服务再转发给 S3？
2. 为什么说“在日志里强制打印 `trace_id`”是微服务可观测性性价比最高的一步？

---
[← 上一章：架构演进五步法](./02-evolution.md) | [目录](./README.md) | [下一章：两条抽象请求全景走查 →](./04-request-walkthrough.md)
