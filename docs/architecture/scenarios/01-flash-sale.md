# 场景 1：高并发秒杀与库存扣减（Flash Sale & Inventory）

> **核心挑战**：在极短时间窗口（1–5 秒）内承受 100 倍于平时的突发热点写，用多级漏斗挡掉 99% 无效流量，在 Redis 内存层完成不超卖的原子预扣，并通过 MQ 削峰与幂等延迟回补保证最终库存与订单真源一致。

---

## 1.1 业务目标、量级与 SLA

以一场头部单品限量秒杀（如 1,000 件热门 SKU，10 万并发用户整点开抢）为基准建模：

| 维度 | 目标指标 | 架构含义与约束 |
|---|---|---|
| **瞬时读峰值（详情/倒计时）** | 100,000 QPS | 静态资源必须全部卸载到 CDN + 边缘缓存；动态元数据走本地缓存 + Redis，严禁穿透 DB |
| **瞬时写峰值（点击抢购）** | 30,000 QPS（单热门 SKU） | 远超单行 MySQL InnoDB 锁吞吐（约 500–2,000 TPS），扣减必须前移至 Redis 内存层 |
| **有效库存与成单量** | 1,000 件（每人限购 1 件） | 96%+ 的抢购请求注定失败；架构第一优先级是**低成本快速拒绝**而非排队等待 |
| **抢购接口 P99 延迟** | <= 100ms（受理返回） | 同步链路只返回“抢购排队中/已售罄”，真实落库与支付单生成异步化 |
| **一致性底线** | **严格不超卖**，尽量不少卖 | 宁可短暂少卖（等待超时回补或人工兜底），绝不允许已确认订单数超过物理库存 |
| **可用性与隔离** | 99.95%，独立部署隔离 | 秒杀服务与普通交易池隔离（独立 Pod / Redis / DB 实例），故障不得拖垮大盘交易 |

> **关键认知**：秒杀的本质不是“让数据库扛住 3 万并发写”，而是**用多层漏斗把 30,000 QPS 裁剪成 1,000 条有效落库写**（参见 [第 2 章](../02-evolution.md) 与 [第 5 章](../05-resilience.md)）。

---

## 1.2 架构全景与服务拆分

```mermaid
flowchart TB
    Client["App / Web 客户端 (按钮防重 + 随机退避)"]
    CDN["CDN / 对象存储 (静态活动页与倒计时资源)"]
    GW["API Gateway (WAF / 黑名单 / IP与UID限流)"]
    BFF["Seckill BFF (Hertz / go-zero rest + 令牌校验 + 本地 soldOut 标记)"]
    InvSvc["Seckill-Inventory 服务 (Kitex / zRPC)"]
    Redis[("Redis Cluster (Lua 原子预扣 / 分段库存 / 防重)")]
    MQ[["Kafka / RocketMQ (削峰队列 + 延迟队列)"]]
    OrdWorker["Order-Consumer Worker (固定并发池 + 背压)"]
    MySQL[("MySQL 主从 (订单表 + 库存表 + Outbox)")]
    Recon["对账与超时扫描 Job (延迟关单 + Redis 真源校准)"]

    Client -- "静态页 100k QPS" --> CDN
    Client -- "抢购写 30k QPS" --> GW
    GW -- "放行 ~15k QPS" --> BFF
    BFF -- "未售罄且令牌合法" --> InvSvc
    InvSvc -- "Lua 预扣 / 分段探测" --> Redis
    InvSvc -- "仅放行 1,000 条预扣成功消息" --> MQ
    MQ -- "按 DB 承载力匀速消费" --> OrdWorker
    OrdWorker -- "唯一索引防重落库" --> MySQL
    MQ -. "15min 延迟消息" .-> Recon
    Recon -- "CAS 关单 + 幂等回补" --> MySQL
    Recon -. "幂等回补 Redis / 清除 soldOut" .-> Redis
```

### 服务边界与拆分理由

1. **Seckill BFF（接入与拦截层）**：承担鉴权、动态抢购令牌（Token）校验、风控黑名单拦截与**进程内 `soldOut` 内存标记**。一旦售罄，请求在 BFF 内存直接返回，零 RPC、零 Redis 开销。
2. **Seckill-Inventory 服务（预扣执行层）**：封装 Redis Lua 预扣、分段库存探测、以及预扣成功后的 MQ 投递。与普通商品库存服务物理隔离，避免大促热点打满常规商品库连接池。
3. **Order-Consumer Worker（异步建单层）**：以**固定大小 Worker 池**消费 MQ，按 MySQL 可承受速率（如 1,000 TPS）批量/匀速创建未支付订单，彻底消除 DB 写入尖峰（参见 [第 8 章 坑 7](../08-pitfalls.md)）。
4. **对账与超时关单 Job（收敛兜底层）**：独立处理 15 分钟未支付自动关单、DB 与 Redis 幂等库存回补，以及 Redis 异常主从切换后的真源库存校准。

---

## 1.3 核心链路全景走查

### 路径一：高并发抢购与 Redis 原子预扣（同步主链路）

```mermaid
sequenceDiagram
    autonumber
    actor C as Client
    participant GW as API Gateway
    participant BFF as Seckill BFF
    participant Inv as Inventory Svc
    participant R as Redis Cluster
    participant MQ as Kafka / RocketMQ

    C->>GW: POST /seckill/orders (token, activity_id, sku_id)
    GW->>GW: 校验风控黑名单 + 令牌桶限流 (按 UID/IP)
    GW->>BFF: 转发合法请求 (注入 trace_id, deadline=80ms)
    BFF->>BFF: 检查进程内 soldOut[act:sku] 标记 + 验签动态 Token
    alt 本地已标记售罄
        BFF-->>C: 200 {code: SOLD_OUT} (耗时 < 1ms, 拦截 99% 无效流量)
    else 仍有余量
        BFF->>Inv: RPC PreDeduct(act_id, sku_id, uid, qty=1)
        rect rgba(59, 130, 246, 0.12)
            Note over Inv,R: Redis 内存原子预扣 (单 Slot Lua 或 分段库存探测)
            Inv->>R: EVAL pre_deduct.lua (防重 + 库存 >= 1 则 DECRBY)
            R-->>Inv: 返回 OK(order_token, shard_id) / DUP / SOLD_OUT
        end
        alt 返回 SOLD_OUT
            Inv-->>BFF: SOLD_OUT
            BFF->>BFF: 置本地 soldOut[act:sku]=true (TTL 2s 或等回补广播清除)
            BFF-->>C: 200 {code: SOLD_OUT}
        else 返回 OK
            Inv->>MQ: SyncProduce(topic=seckill.order.create, key=uid)
            Note over Inv,MQ: 发送失败则同步执行 Redis 补偿回滚 Lua，避免少卖
            Inv-->>BFF: QUEUED (order_no)
            BFF-->>C: 202 Accepted {order_no, status: QUEUING}
        end
    end
```

### 路径二：异步建单与 15 分钟未支付幂等回补

```mermaid
sequenceDiagram
    autonumber
    participant MQ as Kafka / RocketMQ
    participant W as Order Worker
    participant DB as MySQL
    participant Delay as 延迟队列 / 扫表 Job
    participant R as Redis Cluster

    MQ->>W: 投递 seckill.order.create (order_no, act_id, uid, sku_id, shard_id)
    rect rgba(34, 197, 94, 0.12)
        Note over W,DB: 单个本地 ACID 事务 (防重 + 扣 DB 库存 + 写超时事件)
        W->>DB: 1. INSERT INTO seckill_orders (act_id, uid, sku_id, status=UNPAID) [唯一键防重]
        W->>DB: 2. UPDATE seckill_stock SET available=available-1, locked=locked+1 WHERE ... AND available>=1
        W->>DB: 3. INSERT INTO outbox_events (type=ORDER_TIMEOUT_CHECK, deliver_at=now+15m)
        DB-->>W: COMMIT 成功 (唯一键冲突视为已消费, 直接 ACK)
    end
    W-->>MQ: ACK 确认

    Note over Delay,DB: 15 分钟后触发超时关单检查
    Delay->>DB: BEGIN: UPDATE seckill_orders SET status=CLOSED WHERE order_no=? AND status=UNPAID
    alt RowsAffected == 0 (用户已支付或已被其他任务关闭)
        Delay->>DB: ROLLBACK / 直接结束 (不回补库存!)
    else RowsAffected == 1 (本次 CAS 抢到关单权)
        Delay->>DB: UPDATE seckill_stock SET available=available+1, locked=locked-1 WHERE ...
        Delay->>DB: INSERT INTO stock_rollback_log (order_no, shard_id, qty, status=PENDING) + COMMIT
        Delay->>R: EVAL rollback_stock.lua (SADD 已回补集合去重 + INCRBY shard_id)
        R-->>Delay: 回补成功 (仅首次生效)
        Delay->>DB: UPDATE stock_rollback_log SET status=DONE WHERE order_no=?
        Note over Delay,R: 通过 Redis Pub/Sub 或配置推送清除各 BFF 实例的本地 soldOut 标记
    end
```

### 链路关键不变量

1. **客户端拿到 `202 Accepted` 不代表已扣款**：前端随后以 1–2 秒间隔轮询订单状态（或接收推送），直到 Worker 落库成功进入 `UNPAID` 再拉起收银台。
2. **预扣成功但发 MQ 失败必须回滚**：若 `SyncProduce` 超时或报错，Inventory 服务立即调用回补 Lua 脚本释放 Redis 预扣库存与用户防重标记；极端情况下进程崩溃导致漏回滚，由后台对账任务补偿（宁可短暂少卖，绝不超卖）。
3. **回补资格唯一由 DB CAS 决定**：只有 `UPDATE seckill_orders SET status=CLOSED WHERE order_no=? AND status=UNPAID` 返回 `RowsAffected == 1` 的那一次执行，才允许回补 DB 和 Redis 库存。

---

## 1.4 数据模型与存储设计

### 1. MySQL 核心表结构（真源存储）

```sql
-- 1. 秒杀活动库存真源表
CREATE TABLE seckill_stock (
    id           BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
    activity_id  BIGINT UNSIGNED NOT NULL,
    sku_id       BIGINT UNSIGNED NOT NULL,
    total_stock  INT NOT NULL COMMENT '活动总配额',
    available    INT NOT NULL COMMENT '当前可售库存',
    locked       INT NOT NULL DEFAULT 0 COMMENT '已下单未支付锁定数',
    sold         INT NOT NULL DEFAULT 0 COMMENT '已支付核销数',
    shard_count  SMALLINT NOT NULL DEFAULT 1 COMMENT 'Redis 分段数',
    version      BIGINT NOT NULL DEFAULT 0,
    updated_at   DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
    PRIMARY KEY (id),
    UNIQUE KEY uk_act_sku (activity_id, sku_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- 2. 秒杀订单表（唯一索引兜底一人一单，绝不超卖）
CREATE TABLE seckill_orders (
    id           BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
    order_no     VARCHAR(64) NOT NULL,
    activity_id  BIGINT UNSIGNED NOT NULL,
    user_id      BIGINT UNSIGNED NOT NULL,
    sku_id       BIGINT UNSIGNED NOT NULL,
    shard_id     SMALLINT NOT NULL DEFAULT 0 COMMENT '预扣命中的 Redis 分片号，回补时原路归还',
    qty          INT NOT NULL DEFAULT 1,
    status       TINYINT NOT NULL COMMENT '0=UNPAID, 1=PAID, 2=CLOSED',
    expire_at    DATETIME(3) NOT NULL COMMENT '支付截止时间 (created_at + 15min)',
    created_at   DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
    updated_at   DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
    PRIMARY KEY (id),
    UNIQUE KEY uk_order_no (order_no),
    UNIQUE KEY uk_act_user_sku (activity_id, user_id, sku_id),
    KEY idx_status_expire (status, expire_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- 3. 库存回补流水表（确保 Redis 回补最多执行一次）
CREATE TABLE stock_rollback_log (
    id           BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
    order_no     VARCHAR(64) NOT NULL,
    activity_id  BIGINT UNSIGNED NOT NULL,
    sku_id       BIGINT UNSIGNED NOT NULL,
    shard_id     SMALLINT NOT NULL,
    qty          INT NOT NULL,
    status       TINYINT NOT NULL DEFAULT 0 COMMENT '0=PENDING, 1=DONE',
    created_at   DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
    PRIMARY KEY (id),
    UNIQUE KEY uk_order_no (order_no),
    KEY idx_status_created (status, created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
```

### 2. Redis Key 设计与 TTL 规划

| Key 模板 | 数据结构 | 说明 | TTL 策略 |
|---|---|---|---|
| `seckill:meta:{act}:{sku}` | Hash / String (JSON) | 活动起止时间、状态、限购数、分片数 | 活动结束后 + 1h（加 `rand(0, 120s)` 防雪崩） |
| `seckill:stock:{act:sku}` | String (Int) | 单 Slot 模式的剩余库存（活动前由运营系统预热） | 活动结束后 + 24h |
| `seckill:bought:{act:sku}` | Set (`uid`) | 单 Slot 模式已抢购用户集合（与库存共享 `{act:sku}` Hash Tag） | 活动结束后 + 24h |
| `seckill:stock:{act:sku:s}` | String (Int) | 分段模式第 `s` 号分片库存（`s` 取 `0..M-1`，散列至不同 Slot） | 活动结束后 + 24h |
| `seckill:u:{act}:{sku}:{uid}` | String (`req_id`) | 分段模式按 `uid` 散列的用户防重门禁（无热点，兼容 Redis Cluster） | 活动结束后 + 24h |
| `seckill:rb:{act:sku:s}` | Set (`order_no`) | 已完成 Redis 回补的 `order_no` 集合（保证回补脚本幂等） | 活动结束后 + 48h |

> **说明**：这里全部使用 Key 级 `EXPIRE`，兼容所有 Redis 版本（若需对 Hash 单字段设过期时间，Redis `HEXPIRE` 要求 Redis >= 7.4，旧版本不可依赖）。

### 3. MQ Topic 与 Partition Key 设计

| Topic | 用途 | Partition Key | 消费并发与背压策略 |
|---|---|---|---|
| `seckill.order.create` | 预扣成功后异步建单 | `user_id`（同一用户有序，分布均匀） | 固定 Worker 池（如 32 协程/实例）+ 下游 DB 耗时自适应限速；失败重试 3 次（共 4 次尝试）后进 DLQ |
| `seckill.order.timeout` | 15 分钟未支付自动关单 | `order_no` | RocketMQ 原生延迟消息（或 Kafka + 扫表 Job 兜底 `idx_status_expire`） |
| `seckill.stock.soldout` | 售罄/回补状态广播 | 无（Pub/Sub 广播） | Redis Pub/Sub 通知所有 BFF 实例即时刷新本地 `soldOut` 标志 |

---

## 1.5 核心难点工程拆解

### 难点 1：五层漏斗削峰与内存 `soldOut` 标记

秒杀流量必须逐层衰减，越靠近用户侧成本越低：

1. **CDN 静态化**：活动页 HTML/JS/CSS/商品大图全部静态化推送到 CDN，100k QPS 读流量几乎不进源站；动态活动元数据（如倒计时纠偏、活动状态）用进程内本地缓存 + `Singleflight` 回源（回源须 `context.WithoutCancel` + 独立超时，且 DB 报错绝不写空占位缓存，参见 [第 4 章](../04-request-walkthrough.md)）。
2. **客户端防重 + 随机退避**：按钮点击后置灰并携带 `Idempotency-Key`；开抢前客户端本地随机延迟 `0–500ms` 放行或拉取动态抢购 Token（防止脚本提前猜 URL）。
3. **API Gateway 粗粒度限流**：WAF 拦截黄牛特征/黑名单 IP，按 `UID`（如 2 req/s）和 `IP` 做令牌桶限流，直接丢弃恶意刷子。
4. **BFF 动态 Token 校验 + 本地 `soldOut` 标记**：
   - 每个 BFF 实例维护 `sync.Map` 记录 `soldOut[act:sku]`（带 2–3 秒短过期时间，或由回补事件通过 Redis Pub/Sub 主动清除）。
   - 一旦 Redis 返回库存为 0，BFF 置 `soldOut = true`，后续 99% 无效请求在 BFF 内存中直接返回 `SOLD_OUT`，延迟 < 1ms，彻底保护后端 RPC 与 Redis。
5. **Redis 原子预扣 + MQ 削峰**：只有真正扣到库存的 1,000 条请求才会进入 MQ，最终平稳落入 MySQL。

### 难点 2：为什么 MySQL 行锁扛不住 + Redis Lua 原子预扣

直接对 MySQL 执行 `UPDATE seckill_stock SET available = available - 1 WHERE sku_id = ? AND available >= 1` 会在高并发下瞬间雪崩：
- InnoDB 更新同一条记录会争抢**同一把行排他锁（X Lock）**，大量事务在锁等待队列中串行阻塞，连接池（如 200 连接）数毫秒内耗尽，引发锁等待超时与死锁检测 CPU 飙升（单行热更新上限通常在 500–2,000 TPS）。

将预扣前移到 Redis，用单段 Lua 脚本在单线程内原子完成“防重 + 扣库存”（适用于单 SKU 峰值 <= 50k QPS，两 Key 用 `{act:sku}` Hash Tag 落入同一 Slot）：

```lua
-- KEYS[1] = seckill:stock:{act:sku}
-- KEYS[2] = seckill:bought:{act:sku}
-- ARGV[1] = user_id, ARGV[2] = qty (通常为 1)
-- 返回值: 1=预扣成功, 0=库存不足, -1=重复抢购, -2=库存未预热
if redis.call("SISMEMBER", KEYS[2], ARGV[1]) == 1 then
    return -1
end
local stock = tonumber(redis.call("GET", KEYS[1]))
if not stock then
    return -2
end
local qty = tonumber(ARGV[2])
if stock < qty then
    return 0
end
redis.call("DECRBY", KEYS[1], qty)
redis.call("SADD", KEYS[2], ARGV[1])
return 1
```

### 难点 3：分段库存（Inventory Sharding）与 Redis Cluster `CROSSSLOT` 陷阱

当超级爆品单 SKU 写请求突破单 Redis 分片瓶颈（> 50k–80k ops/s）时，需要把 1,000 件库存拆分为 `M = 10` 个分片 Key：`seckill:stock:{act:sku:0}` .. `seckill:stock:{act:sku:9}`（每片初始 100 件），通过不同 Hash Tag 散列到 Redis Cluster 的不同 Master 节点。

**工程踩坑点**：Redis Cluster 禁止单条 Lua 脚本跨 Slot 访问 Key。若把库存分到 10 个 Slot，就**不能**在同一段 Lua 中同时操作全局 `bought` Set 和分片 `stock` Key（否则报 `CROSSSLOT`）。标准拆法为两步：

1. **按 `uid` 散列防重门禁**：`SET seckill:u:{act}:{sku}:{uid} <req_id> NX EX <ttl>`。每个用户的 Key 散落在整个集群，零热点；返回失败直接判重复抢购。
2. **分片库存探测扣减**：Go 服务内维护一个轻量本地位图/缓存记录“已知为空的分片”，优先随机选一个非空分片执行单 Key 扣减 Lua（`tonumber(GET) >= qty` 则 `DECRBY`）。若该分片返回 `0`，标记本地该分片为空（短 TTL 2s）并顺序探测下一个分片（最多探测 3 次或遍历完非空片）。
3. **全片售罄释放门禁**：若探测后确认无余量，用 Lua 比对 `req_id` 删除用户门禁 Key（仅删自己的 `req_id`），避免用户因短暂售罄被锁死而错过后续回补库存。

```go
// 分段库存探测伪代码（简化）
func (s *InventorySvc) preDeductSharded(ctx context.Context, actID, skuID, uid int64, reqID string) (int, error) {
    ok, err := s.redis.SetNX(ctx, userGateKey(actID, skuID, uid), reqID, s.activityTTL).Result()
    if err != nil {
        return -1, err
    }
    if !ok {
        return -1, ErrDuplicatePurchase
    }
    start := rand.Intn(s.shardCount)
    for i := 0; i < s.shardCount; i++ {
        shard := (start + i) % s.shardCount
        if s.localEmpty.IsEmpty(actID, skuID, shard) {
            continue
        }
        res, err := s.deductShardLua.Run(ctx, s.redis, []string{stockShardKey(actID, skuID, shard)}, 1).Int()
        if err == nil && res == 1 {
            return shard, nil
        }
        if err == nil && res == 0 {
            s.localEmpty.MarkEmpty(actID, skuID, shard, 2*time.Second)
        }
    }
    // 未抢到则释放门禁（Lua 校验 reqID 防误删）
    _ = s.releaseGateLua.Run(ctx, s.redis, []string{userGateKey(actID, skuID, uid)}, reqID).Err()
    return -1, ErrSoldOut
}
```

### 难点 4：超时关单的幂等回补与 Redis 故障对账重建

**陷阱：重复回补导致超卖**。如果超时延迟消息重复投递，或扫表补偿与延迟队列并发触发，对同一笔订单执行了两次 Redis `INCRBY`，就会凭空多出 1 件库存并引发超卖。

- **双重幂等护栏**：
  1. **MySQL 侧 CAS**：`UPDATE seckill_orders SET status = 2 WHERE order_no = ? AND status = 0`，只有 `RowsAffected == 1` 才在同事务内回补 `seckill_stock` 并插入 `stock_rollback_log(order_no)`。
  2. **Redis 侧回补去重 Lua**：将 `seckill:stock:{act:sku:s}` 与 `seckill:rb:{act:sku:s}` 放在同一 Slot，Lua 内先 `SADD seckill:rb:{act:sku:s} order_no`，**只有返回 1（首次回补）时才执行 `INCRBY`**。即使回补 Worker 崩溃重试 10 次，Redis 库存也严格只加 1 次。

- **Redis 宕机 / 主从切换丢数据后的真源对账**：
  Redis 主从复制是异步的，Master 宕机发生 Failover 时，可能丢失最后几十毫秒的 `DECRBY` 记录（表现为新 Master 库存比实际剩余多，存在超卖风险）。兜底策略分三步：
  1. **即时止损**：监控捕获 Redis 主从切换或 Cluster Slot 变更事件，BFF/Inventory 立刻将受影响 SKU 切入**限流降级模式**（停止放量或切 DB 悲观锁低速兜底）。
  2. **排空在途队列**：等待 `seckill.order.create` 中该 SKU 的积压消息消费完毕（或统计 MQ 未消费条数 `inflight`）。
  3. **以 MySQL 为真源重建库存**：从 MySQL 计算 `real_available = total_stock - COUNT(status IN (UNPAID, PAID)) - inflight`，重新刷写 Redis 各分片库存与已购集合，最后解除限流恢复放量。

---

## 1.6 故障演练与稳定性兜底

| 故障场景 | 直接影响 | 架构兜底与自愈策略 |
|---|---|---|
| **Redis 单分片不可用 / 主从切换** | 部分分片扣减报错，或异步复制丢扣减导致库存偏大 | 切换瞬间触发告警并自动收紧该 SKU 入口限流；故障分片跳过探测（短期宁可少卖）；排空 MQ 后以 MySQL 订单表真源重算 `real_available` 刷回 Redis |
| **Kafka / RocketMQ 短暂不可用** | 预扣成功但无法发建单消息，直接丢弃会造成少卖 | 生产者同步发送超时（如 30ms）立即执行 Redis 回补 Lua 归还库存与门禁；连续失败触发熔断器打开，快速拒绝新请求 |
| **MySQL 主库抖动或慢查询** | Order Worker 消费积压，用户轮询“排队中”时间拉长 | Worker 采用固定并发池 + 限速背压（绝不无限起协程），MQ 充当蓄水池；前端展示“排队人数过多，请稍后在订单页查看”，保住 DB 不崩 |
| **本地 `soldOut` 缓存未及时失效** | 15 分钟后大批未支付订单回补库存，但 BFF 仍拦截导致少卖 | `soldOut` 本地缓存必须设短 TTL（如 2–3 秒），同时回补成功后发 Redis Pub/Sub 主动清除；即使 Pub/Sub 丢消息，2 秒后自动放行试探 |
| **黄牛脚本绕过前端并发刷接口** | 正常用户抢不到，网关与 Redis 压力剧增 | 开抢前动态下发带签名的短时效秒杀 Token（绑定 `uid + sku_id + expire`）；网关层按设备指纹/IP/UID 令牌桶限流 + 风控黑名单拦截 |
| **预扣服务突发流量超预期（如 5 倍）** | CPU 打满、GC 停顿、P99 飙升拖垮整机 | BFF 开启自适应降载（如 go-zero BBR）；同步链路严格设总 Deadline（<= 100ms）且**关闭写接口框架重试**，防止重试放大风暴 |

---

## 1.7 CloudWeGo / go-zero 落地要点与思考题

组件生态细节可对照 [`../../go-ecosystem.md`](../../go-ecosystem.md) 与 [第 6 章](../06-cloudwego-vs-gozero.md)。

| 工程能力 | CloudWeGo（Hertz + Kitex）落地方式 | go-zero（rest + zRPC）落地方式 |
|---|---|---|
| **HTTP 入口与限流** | Hertz 路由层挂载自定义令牌桶中间件 + 本地 `soldOut` 内存拦截；借助 `Netpoll` 压低高并发短请求内存分配 | `rest` 原生开启 `core/load` **BBR 自适应降载**（CPU 高负载自动丢弃超出请求）+ `core/limit`（`TokenLimiter` / `PeriodLimit`）做 UID/IP 限流 |
| **RPC 超时与防重试风暴** | Kitex 非流式 TTHeader 默认不传递超时且 `RPCTimeout` 默认为 0，**必须显式配置** `client.WithRPCTimeout(50*time.Millisecond)` 与 `WithFailureRetry` **关闭写接口重试**（注意重试 N 次 = N + 1 次总尝试） | `zRPC` 底层 gRPC 默认传递 `grpc-timeout`，通过 `Timeout` 配置限定下游预算，配合内置 Google SRE 熔断器防止级联雪崩 |
| **服务发现（K8s 环境）** | 使用 K8s Headless Service + Endpoints/EndpointSlices 插件（或 etcd），避免普通 ClusterIP L4 转发导致 Kitex 长连接热点不均 | `zRPC` 原生支持 `k8s://` Endpoints 发现或 etcd 发现，长连接直连 Pod IP 均衡分发 |
| **缓存与元数据防击穿** | 自配 `go-redis` + `golang.org/x/sync/singleflight`（回源用 `context.WithoutCancel` 隔离首个调用方取消，错误不写缓存） | 使用 `core/stores/redis` + `core/syncx.SingleFlight`（同样需脱离调用方取消信号并过滤 DB 错误） |
| **观测与定位** | 接入 OpenTelemetry + Prometheus，重点盯 4 个指标：漏斗各层拒绝率、Redis 分片耗时/P99、MQ Lag、MySQL 唯一键冲突率 | 同左，复用内置 Prometheus 指标采集与 OTel Trace 透传，秒级定位是网关限流、Redis 分片热点还是 DB 消费积压 |

### 思考题

1. 在分段库存模式（1,000 库存拆 10 片）下，如果前 9 个分片已卖空、只剩第 10 片还有 5 件，最后阶段会出现大量“随机选片空转”——你会如何结合本地空片缓存与库存再均衡来降低无效探测，同时又不会因为缓存过期前有回补库存而永久漏掉某分片？
2. 为什么说在秒杀写路径上，**即使业务代码已经做了 Redis 扣减和 MQ 异步化，依然绝不能去掉 MySQL 订单表上的 `(activity_id, user_id, sku_id)` 唯一索引和 `available >= 1` 条件更新**？
3. 假设 Redis Master 刚刚完成了 50 笔预扣且客户端已收到 `202 Accepted`，但 10 毫秒后 Master 掉电且这 50 条指令尚未同步给 Replica，也不巧这 50 条 MQ 消息有 30 条已发进 Kafka、20 条没发出去——请按上文对账流程推演这 50 个用户各自的最终结果是什么，是否会发生超卖？

---
[← 返回教程正文：第 8 章](../08-pitfalls.md) | [场景目录](./README.md) | [下一场景：订单支付与资金对账 →](./02-order-payment.md)
