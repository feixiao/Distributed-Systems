# 第 5 章：分布式稳定性四件套

> **本章核心问题**：为什么单体时代很少出大事，拆成 10 个微服务后，一个边缘接口变慢就能把整个系统拖垮？框架里的超时、重试、熔断、降载分别防什么？

## 5.1 为什么微服务极易发生“级联雪崩”

先算两笔简单的账：

1. **可用性乘法衰减**：如果一次入口请求同步串联 5 个下游服务，每个服务可用性都是 99%，整条链路的可用性只有 0.99^5 ≈ 95.1%；串联 10 个服务就掉到 90.4%。
2. **慢比挂更致命**：如果下游 C 直接报错（1ms 返回），上游很快释放资源；但如果下游 C 变慢（比如某条慢 SQL 卡住 10 秒），上游 B 的 Goroutine、连接池和内存会被迅速占满，接着 B 也变慢，反过来把网关 A 拖死——这就是**级联雪崩（Cascading Failure）**。

防雪崩靠四件套：**超时传递、有限重试、熔断与自适应降载、平滑上下线**。

---

## 5.2 第一件：超时控制与 Deadline 传递

- **铁律**：分布式系统里**绝对不允许出现没有超时（Timeout）的网络调用**（包括 RPC、HTTP、DB 查询、Redis 命令）。
- **容易忽略的坑——不做 Deadline 传递**：
  假设入口网关 A 给这次请求总超时 `500ms`：
  - A 调 B 耗时 `300ms`；
  - B 调 C 时如果写死 `timeout=500ms`，其实到达 C 时，客户端 A 只剩 `200ms` 耐心了；
  - 200ms 后 A 已经超时返回给用户报错，但 C 浑然不知，还在花 300ms 跑重查询、消耗数据库 CPU。
- **正确做法（Deadline Propagation）**：
  - Go 的 `context.WithTimeout` 携带的是绝对截止时间戳（Deadline）。
  - **go-zero `zRPC`（gRPC）** 及 Kitex gRPC/Streaming 模式会自动把剩余超时通过 `grpc-timeout` 请求头传给下游；**Kitex 普通 Thrift/TTHeader 模式**默认关闭（且客户端 `RPCTimeout` 默认为 0 无限制），需显式配置 `WithRPCTimeout` + `TTHeader` MetaHandler 与服务端 `WithEnableContextTimeout(true)` 才能透传到下游 `ctx`。下游发现剩余时间 <= 0 立即中止，绝不为“已经超时的死请求”浪费算力。

---

## 5.3 第二件：重试预算与对冲请求（防重试风暴）

网络抖动时重试能提高成功率，但**无节制的重试是头号放大器**：

```mermaid
flowchart LR
    T["正常流量 1000 QPS"] -->|"A 失败重试 2 次 (共 3 次尝试)"| B["打到 B: 3000 QPS"]
    B -->|"B 超载失败重试 2 次 (共 3 次尝试)"| C["打到 C: 9000 QPS (彻底打死)"]
```

因此重试必须遵守三条硬规则：

1. **只对幂等请求重试**：读接口、或者明确在**建连前失败**（请求根本没发出去）的调用才能自动重试；非幂等写操作除非有 `Idempotency-Key` 保护，否则严禁盲目重试。
2. **只在一层重试**：不要 A 重试 2 次（共尝试 3 次）、B 也重试 2 次，导致指数放大（3 x 3 = 9 倍；若每层重试 3 次则是 4 x 4 = 16 倍）；通常只在最接近故障的客户端侧重试，或把重试收口在入口层。
3. **配置重试预算（Retry Budget / 重试熔断）**：
   - 限制全局重试请求占正常请求的比例不超过阈值（通常 **10%**）。如果下游整体挂了导致错误率飙升，重试熔断立刻关闭重试，防止火上浇油。
   - CloudWeGo **Kitex** 原生内置 `FailureRetry`（失败重试 + 重试比例熔断）和 `BackupRequest`（对冲请求：对幂等读超过 P95 延迟阈值向另一副本发备份请求，取先返回者，用来砍长尾毛刺）。

---

## 5.4 第三件：客户端熔断 + 服务端限流与降载

把客户端和服务端两头的保护分开看，概念就不会混：

| 保护方向 | 机制 | 触发条件 | 动作 | 框架典型实现 |
|---|---|---|---|---|
| **客户端保护下游** | **熔断（Circuit Breaker）** | 下游错误率/超时率持续超标 | 打开断路器，直接本地快速失败（或走降级兜底），不再发网络包；半开状态放少量探测流量恢复 | go-zero `core/breaker`（Google SRE 自适应熔断）；Kitex `circuitbreak` |
| **服务端保护自己** | **限流（Rate Limit）** | QPS 或并发数超过静态配额 | 超过令牌桶/滑动窗口的请求直接拒绝（返回 429 / 限流错误） | go-zero `core/limit`（单机/Redis 限流）；Kitex `limit`（并发/QPS 限流） |
| **服务端保护自己** | **自适应降载（Load Shedding）** | CPU 使用率飙高 + 队列延迟升高（BBR 思想） | 不依赖手写静态 QPS 阈值，动态按系统真实吞吐上限抛弃超额请求，保住已接收请求的延迟 | go-zero `core/load`（默认开启 BBR 自适应降载） |

**为什么自适应降载对小白特别友好？**
静态限流最头疼的是“阈值该填多少”（填 500 浪费机器，填 5000 机器早就炸了，而且发版改代码、加减配核数后阈值全失效）。基于 CPU 和飞行中请求数（In-flight）的自适应降载能在机器快过载时自动踩刹车。

---

## 5.5 第四件：平滑上下线（Graceful Shutdown）

很多新手把系统跑起来后，每次发版重启监控都会出现一波 502 / `connection reset by peer`，原因几乎都是**直接 `kill` 进程**。

正确的下线顺序必须是**四步闭环**：

```mermaid
sequenceDiagram
    participant K8s as K8s / 发布系统
    participant Reg as 注册中心 (Endpoints / etcd / Nacos)
    participant Svc as 即将下线的 Go 实例
    participant Caller as 上游调用方

    par 异步摘流与 preStop 并行
        K8s->>Reg: 1a. K8s Endpoints 摘除该 Pod (若用 etcd/Nacos 则由实例主动注销)
    and
        K8s->>Svc: 1b. 触发 preStop (如 sleep 5-15s)，继续处理在途与余量流量
    end
    Reg-->>Caller: 2. 推送新节点列表，上游停止向该实例发新请求
    K8s->>Svc: 3. preStop 结束后发送 SIGTERM
    Note over Svc: 4. 停止接收新请求，等待已进入的在途请求处理完毕 (GracefulStop)
    Svc->>Svc: 5. Flush 日志/Trace/MQ缓冲，关闭 DB/Redis 连接池后退出
```

**关键细节**：K8s 中 `preStop` **先于** `SIGTERM` 执行，且与 `Endpoints` 摘除是**异步并行**的。使用 K8s 原生服务发现时，Pod 自身不负责注销 Endpoints，必须靠 `preStop` 等待数秒让上游感知摘流，再由 `SIGTERM` 触发 `GracefulStop`；若使用 etcd/Nacos 自注册，则应在下线阶段先主动注销并等待摘流生效，再停止接收新请求。同时务必保证 `terminationGracePeriodSeconds` 大于 `preStop 等待时间 + GracefulStop 排空超时`，否则进程会被 K8s 发送 `SIGKILL` 强杀。

---

## 本章小结与自测

- 稳定性不是事后救火，而是架构自带的护栏：**有上限的等待（Deadline）+ 有节制的重试（Budget）+ 主动断尾求生（熔断/降载）+ 有秩序地退场（Graceful Shutdown）**。
- 记住优先级：**局部降级 > 局部快速失败 > 拖慢上游导致全站雪崩**。

**思考题**：
1. 如果一个上游服务配置了“超时 100ms、失败重试 2 次”，而下游某天因为 GC 抖动每次请求都要耗时 120ms，会发生什么连锁反应？
2. 为什么 K8s 部署 Go 服务时，经常会在 `lifecycle.preStop` 里加一个 `sleep 10`，同时 Go 代码里也要监听 `SIGTERM` 做 `GracefulStop`？只做其中一个行不行？

---
[← 上一章：两条抽象请求全景走查](./04-request-walkthrough.md) | [目录](./README.md) | [下一章：CloudWeGo vs go-zero 选型与工程骨架 →](./06-cloudwego-vs-gozero.md)
