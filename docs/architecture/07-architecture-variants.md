# 第 7 章：常规架构的边界与进阶变体

> **本章核心问题**：是不是所有分布式系统都能套前 6 章的“无状态微服务 + DB + MQ”模板？哪些场景会打破常规假设，架构必须怎么变形？

前 6 章讲的架构建立在三个隐含假设之上：
1. 请求是**短平快的同步请求-响应**（几十到几百毫秒结束）；
2. 业务进程全部**无状态**，流量可以随便负载均衡到任意实例；
3. 传输数据以**中小文本/结构化报文**为主，容忍几十毫秒 TCP 重传。

一旦业务打破这三条假设，就不能硬套普通微服务，必须做架构变形。下面是最常见的三种变体。

---

## 7.1 变体一：实时通信与音视频（IM + RTC）

**它打破了哪条假设？**
- 打破假设 2：**客户端长连接是有状态的**（`user_10086` 的 TCP/WebSocket Socket 只握在某一台具体机器的内存里，随机负载均衡找不到它）。
- 打破假设 3：**音视频媒体流要求超低延迟（<150–300ms）且走 UDP**，绝对不能经过业务 HTTP/RPC 网关或 Kafka。

### 架构变形：三平面彻底分离

以 **CloudWeGo + LiveKit（开源 Go/Pion WebRTC SFU）** 搭建小群 IM + 音视频通话为例，架构必须拆成三个特征完全不同的平面：

```mermaid
flowchart TB
    Client["Client (App / Web)"]

    subgraph P3["平面 3：实时媒体面 (UDP / WebRTC, 彻底旁路)"]
        SFU["LiveKit SFU 集群 (含内置 TURN/TLS 443 兜底)"]
    end

    subgraph P2["平面 2：长连接接入与信令面 (有状态, 零业务, 极少重启)"]
        GW["Access Gateway (Netpoll / gnet)"]
        Route["在线路由表 (Redis Hash: route:{uid} / field=device_id -> gw_addr+ts)"]
        GW -.-> Route
    end

    subgraph P1["平面 1：业务控制面 (无状态, CloudWeGo / go-zero 主战场)"]
        direction LR
        API["api-gw (Hertz)"]
        IM["im-svc (Kitex: Seq/落库/群批推)"]
        Call["call-svc (Kitex: 呼叫状态机/签发Token)"]
    end

    Client <-->|"音视频 RTP 流 (直连)"| SFU
    Client <-->|"TCP/WS 长连接 (IM + 呼叫信令)"| GW
    Client -->|"登录 / 历史Sync / 拿Token"| API

    GW -->|"上行 RPC"| IM
    GW -->|"上行 RPC"| Call
    IM -->|"查路由 + 定向 WithHostPort 批推"| GW
    Call -->|"下发振铃 / 多端停振"| GW
    Call <-->|"CreateRoom / Webhook 回调"| SFU
```

这个变体里最核心的 4 个设计要点（也是普通微服务里学不到的）：

1. **接入网关必须独立且零业务逻辑**：长连接维护（`access-gw`）与业务（`im-svc`/`call-svc`）分离。业务每天发版，百万长连接不断线；网关升级时分批下发带随机抖动的 `Reconnect` 指令，防止断线重连惊群打穿登录鉴权。
2. **定向 RPC 推送而非随机负载均衡**：给某用户推消息时，先查在线路由表拿到目标 `gw_addr`（注意 Redis 7.4 之前 Hash 单字段无独立 `HEXPIRE` TTL，值内需带心跳时间戳并定期清理，或改用单设备独立 Key），用 Kitex `callopt.WithHostPort(gwAddr)`（配连接多路复用）直连那台网关；群消息按 `gw_addr` 分组聚合，每台网关只发一次 `BatchPush`。
3. **消息可靠不靠 Push，靠“Seq + 推拉结合”**：每个会话单调递增 `seq`，消息落库成功即确认；Push 丢了没关系，客户端检测到 `push.seq > local_seq + 1` 时主动走 HTTP `Sync` 拉空洞补齐（类似 6.824 的状态机同步）。
4. **控制信令与媒体房各管一摊**：LiveKit 只负责 WebRTC 媒体房生命周期，不管“呼叫振铃、30s 无人接听超时、多端抢接停振”；这些业务状态机由 `call-svc` 管理，通过签发短 TTL LiveKit JWT 放行入房，再消费 LiveKit Webhook（验签 + 幂等 + 防乱序）完成对账与话单回写。

> **完整工程蓝图**（含百万长连接平滑迁移、Redis 路由表清理、单聊/群聊表结构、`call-svc` 状态机与 LiveKit Webhook 防乱序）：见 [场景 4：即时通讯与音视频通话](./scenarios/04-im-rtc.md)。

---

## 7.2 变体二：跨天长流程编排（Durable Execution）

**它打破了哪条假设？**
- 打破假设 1：请求不是 200ms 结束，而是一个持续几小时甚至几十天的业务流程（例如：支付清结算、多级审批、退款重试、AI Agent 多步长任务，中途可能遇到服务重启或外部接口宕机 3 小时）。

**架构变形**：
- 不要用“定时任务扫 MySQL 状态表 + 写满 `if status == 3`”硬扛复杂长流程。
- 引入持久化工作流引擎（如 Go 编写的 **Temporal**，见 [`../go-ecosystem.md`](../go-ecosystem.md)）：用普通 Go 代码写流程逻辑，引擎通过确定性事件溯源把每一步结果持久化，进程崩了重启后自动从断点续跑，原生接管长定时器、退避重试与 Saga 补偿。

> **完整工程蓝图**（含 SSE 流式控制面 + Temporal 执行面分离、确定性约束、幂等 Tool Activity、人工审批 Signal 与 TPM 限流）：见 [场景 6：长流程编排与 AI Agent 执行平台](./scenarios/06-durable-workflow-ai-agent.md)。

---

## 7.3 变体三：高吞吐数据分析与实时计算

**它打破了哪条假设？**
- 打破假设 3：不是单行点查/点写，而是每秒数十万条埋点/日志写入与亿级数据聚合分析（报表、实时风控大盘、推荐特征）。

**架构变形**：
- 业务在线库（MySQL/PG）绝不直接扛分析型大查询（OLAP）。
- 走独立数据管道：`业务服务/Binlog -> Kafka -> 流计算 / ETL 管道（有状态聚合用 Flink，轻量无状态清洗路由用 Redpanda Connect，原 Benthos） -> 列式分析库（ClickHouse / Doris）`，读写和存储引擎彻底隔离。

---

## 四类架构对比速查

| 架构形态 | 打破的常规假设 | 核心特殊组件 | CloudWeGo / go-zero 的位置 |
|---|---|---|---|
| **常规微服务** | 无 | RPC + Redis + DB + MQ | 全程主角 |
| **IM + RTC 实时通信** | 无状态接入、全走 TCP/RPC | 有状态长连接网关 + LiveKit SFU/TURN | 业务控制面 + 定向 Push RPC |
| **长周期工作流** | 短请求生命周期 | Temporal / DTM | 触发入口 + Worker 执行原子步骤 |
| **实时/离线数仓** | 单行事务点查 | Kafka + Flink + ClickHouse | 仅负责产生源事件或查聚合结果 |

## 本章小结与自测

- 没有任何一种架构通吃所有问题。识别出业务**打破了哪条默认假设**，就知道该把哪块拆出去用专用方案，而不是拿一个框架死磕到底。

**思考题**：
1. 在 IM 系统中，如果把长连接直接挂在普通业务微服务里（不拆独立 `access-gw`），每次业务改一行文案重新发布，线上会发生什么？
2. 为什么说“LiveKit Webhook 必须做幂等和防乱序处理”？如果 `participant_left` 比 `participant_joined` 先到达 `call-svc` 会导致什么 Bug？

---
[← 上一章：CloudWeGo vs go-zero 选型与工程骨架](./06-cloudwego-vs-gozero.md) | [目录](./README.md) | [下一章：新手最常踩的 8 个架构坑 →](./08-pitfalls.md)
