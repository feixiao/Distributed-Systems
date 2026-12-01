# 第 4 章：两条抽象请求全景走查

> **本章核心问题**：抛开具体行业业务，一次真实的“高并发读请求”和一次“跨服务写请求”在分布式系统里每一跳到底干了什么？

看懂这两条抽象路径，你就能看懂 80% 互联网后端系统的核心骨架。

---

## 4.1 路径一：高并发读路径（Cache-Aside + 防护三件套）

假设客户端要查询某条资源 `GET /items/{id}`，这个接口平时 QPS 1,000，突发热点时可能冲到 50,000。

```mermaid
sequenceDiagram
    autonumber
    actor C as Client
    participant BFF as BFF (Hertz / rest)
    participant Svc as 领域服务 (Kitex / zRPC)
    participant SF as Singleflight (进程内合并)
    participant R as Redis
    participant DB as MySQL / PG

    C->>BFF: GET /items/42 (Header: JWT)
    BFF->>BFF: 验签 JWT + 入口限流 + 注入 trace_id & deadline
    BFF->>Svc: RPC GetItem(id=42, ctx_deadline=500ms)
    Svc->>R: GET item:42
    alt 缓存命中
        R-->>Svc: 返回序列化数据 (或空值占位符)
        Svc-->>BFF: ItemResp
    else 缓存未命中 (Cache Miss)
        Svc->>SF: Do("item:42") 合并同进程并发回源
        SF->>DB: SELECT * FROM items WHERE id=42
        DB-->>SF: 返回行数据 (或 NotFound)
        SF->>R: SET item:42 val EX (300 + rand(0,60))
        Note over SF,R: NotFound 写短 TTL 空值占位 (如 30s)；DB 报错绝不写缓存
        SF-->>Svc: 同一份结果广播给所有等待的 Goroutine
        Svc-->>BFF: ItemResp
    end
    BFF-->>C: 200 JSON
```

### 读路径必须同时防住的三个经典故障

| 故障名 | 触发场景 | 为什么致命 | 标准解法 |
|---|---|---|---|
| **缓存穿透** | 恶意请求大量根本不存在的 `id=-1` | Redis 永远 Miss，请求直穿 DB | 把“不存在”也缓存短 TTL 空值占位，或前置布隆过滤器 |
| **缓存击穿** | 某个超级热点 Key 恰好过期瞬间，1 万个请求同时 Miss | 1 万条相同 SQL 瞬间砸向 DB | 进程内用 **Singleflight**（go-zero `syncx.SingleFlight` / `golang.org/x/sync/singleflight`）让 1 个协程回源、其余共享结果（回源需脱离首个调用方的取消信号，如 `context.WithoutCancel` + 独立超时，避免单客户端断开拖死所有等待者；且 DB 报错不可缓存空值）；极端热点用本地内存缓存 + 异步续期 |
| **缓存雪崩** | 大批 Key 设置了相同 TTL 同时过期，或 Redis 集群宕机 | DB 瞬间承接全站读流量崩盘 | 给所有 TTL 加随机抖动（`base + rand`）；Redis 高可用 + 熔断降级兜底 |

### 写数据时缓存怎么更新？

- **标准做法（Cache-Aside）**：**先更新数据库，再删除缓存**（不是更新缓存，避免并发写导致旧值覆盖新值）。
- **为什么不先删缓存再更 DB？** 如果 A 删完缓存还没提交 DB，B 此时读到旧 DB 值写回缓存，脏数据会一直留到 TTL 过期。
- **更高一致要求**：如果连“DB 提交成功但 `DEL` Redis 恰好网络超时”都不能忍，改用 **CDC（Canal / Debezium）订阅数据库 Binlog 异步删缓存并自动重试**，彻底摆脱业务代码双写。

---

## 4.2 路径二：跨服务可靠写路径（幂等 + Outbox + 异步消费）

假设一次写操作需要：**服务 A 落库保存状态**，同时必须保证**服务 B 最终也完成对应的下游动作**（且 A 和 B 各自拥有独立数据库，不用 2PC）。

```mermaid
sequenceDiagram
    autonumber
    actor C as Client
    participant BFF as BFF (Hertz / rest)
    participant A as 领域服务 A (Kitex / zRPC)
    participant DBA as Service A DB
    participant Relay as Outbox Relay / CDC
    participant MQ as Kafka / RocketMQ
    participant B as 领域服务 B (Worker)
    participant DBB as Service B DB

    C->>BFF: POST /actions (Header: Idempotency-Key=k1)
    BFF->>A: RPC CreateAction(key=k1, payload)

    rect rgba(59, 130, 246, 0.12)
        Note over A,DBA: 单个本地 ACID 事务
        A->>DBA: 1. INSERT INTO actions (tenant_id, idem_key=k1, req_hash, ...) [联合唯一索引防重]
        A->>DBA: 2. INSERT INTO outbox_events (event_id=e1, topic, payload, status=PENDING)
        DBA-->>A: COMMIT 成功
    end

    A-->>BFF: 200 OK (受理成功)
    BFF-->>C: 200 OK

    Relay->>DBA: 拉取 PENDING 事件 (或读取 Binlog)
    Relay->>MQ: Publish(event_id=e1, payload)
    Relay->>DBA: UPDATE outbox_events SET status=SENT

    MQ->>B: 投递事件 e1 (At-least-once, 可能重复)
    rect rgba(34, 197, 94, 0.12)
        Note over B,DBB: 下游本地事务 + 幂等去重
        B->>DBB: 1. INSERT INTO consumed_events (event_id=e1) [唯一键冲突则直接 ACK 跳过]
        B->>DBB: 2. 执行业务写操作
        DBB-->>B: COMMIT 成功
    end
    B-->>MQ: ACK 确认消费
```

### 拆解这条写路径的 4 个不变量

1. **入口幂等靠 DB 唯一索引，不靠前端防抖**：
   客户端超时重试带着相同的 `Idempotency-Key` 再次打过来时，`actions` 表上的联合唯一索引（按 `(user_id/tenant_id, idem_key)` 隔离作用域，防跨租户冲突）直接拦截重复写入；服务端校验请求参数摘要（`req_hash`）一致后返回第一次的结果（摘要不一致则报 409/422 冲突），不会产生两条脏记录。
2. **为什么必须写 `outbox_events` 表，而不是“写完 DB 顺手发一条 Kafka”？**
   如果“写 DB 成功 → 还没发 MQ 进程被 OOM Kill”，数据就永远丢了，服务 B 永远不知道这件事发生过；反过来先发 MQ 再写 DB，如果 DB 回滚了，服务 B 就会收到幽灵事件。把业务记录和待发事件写进**同一个本地数据库事务**，借 MySQL/PG 的 ACID 保证“要么都有，要么都没有”。
3. **Relay 投递允许重复，下游消费必须幂等**：
   如果 Relay 发完 Kafka 后更新 `status=SENT` 失败，下次轮询会再发一次 `e1`。没关系——分布式系统天然是 **At-least-once（至少一次）**，服务 B 用 `consumed_events(event_id)` 唯一约束做去重，合起来在业务效果上等价于 **Exactly-once（精确一次）**。
4. **消费失败怎么兜底？**
   下游遇到临时故障（如 DB 抖动）做指数退避重试；超过最大重试次数（如 5 次）打入 **死信队列（DLQ）** 并触发告警人工介入，绝不能因为一条坏消息无限重试把整个 Partition 堵死。

> **什么时候需要升级到 Saga / TCC（如 DTM）？**
> 当下游 B **可能因为业务条件不满足而拒绝执行**（比如库存不足、余额不够），且此时必须把上游 A 的状态**反向回滚/取消**时，单向 Outbox 不够用，需要引入补偿状态机（Saga）或预占-确认模式（TCC），在 Go 生态中常用 **DTM** 或 **Temporal** 编排。

---

## 本章小结与自测

- **读路径核心**：用缓存扛并发、用 Singleflight 防击穿、用随机 TTL 防雪崩、用空值占位防穿透、用先 DB 后删缓存（或 Binlog）保一致。
- **写路径核心**：用 `Idempotency-Key` 解决客户端重试、用 **Transactional Outbox** 解决 DB 与 MQ 双写一致、用消费端去重表把 At-least-once 变成业务 Exactly-once。

**思考题**：
1. 在读路径中，为什么 `Singleflight` 只能防止“单个进程内”的缓存击穿？如果你部署了 20 个服务实例，同一个热点 Key 失效瞬间 DB 最多会收到多少条回源 SQL？
2. 在 Outbox 模式中，如果服务 B 在“执行完业务写操作 → 还没来得及给 MQ 发 ACK”时崩溃重启了，MQ 重新投递同一条事件 `e1`，会发生什么？

---
[← 上一章：通用五层架构拆解](./03-five-layer-architecture.md) | [目录](./README.md) | [下一章：分布式稳定性四件套 →](./05-resilience.md)
