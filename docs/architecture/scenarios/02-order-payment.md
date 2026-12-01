# 场景 2：高可靠订单支付与资金对账（Order, Payment & Reconciliation）

> **核心挑战**：在跨服务（订单、优惠券、库存、支付、账务）与不可靠外部渠道协同下，保障 5,000–10,000 TPS 峰值时 P99 <= 300ms、资金零错账，终结重复扣款、丢回调与“回调撞上超时关单”的并发竞态。

支付架构的第一性原理是**状态机严密 + 幂等闭环 + 账务有界可对账**：宁可安全拒单，也绝不允许出现一分钱的无头账。

---

## 2.1 业务目标、量级与 SLA

| 维度 | 目标指标 | 架构约束 |
|---|---|---|
| **写入峰值** | 下单 8,000 TPS；支付下单与回调合计 5,000–10,000 TPS | 禁用跨库 2PC；单笔支付写路径 <= 2 次本地短事务 |
| **延迟 SLA** | 建单 P99 <= 250ms；拉起支付 P99 <= 300ms（不含渠道 RTT） | 主链路仅保留强依赖；积分、短信、通知全走 MQ 异步 |
| **数据规模** | 日均 3,000 万单（约 50 GB/天）；账务 3 年在线（百亿行） | 订单按 `user_id` 基因分片；账务按月分区 + 冷热归档 |
| **一致性** | **资金零错账**：同库强一致，跨服务最终一致 <= 5s，T+1 平账 | 金额一律 `BIGINT`（分）；账务只追加不改；异步全带兜底 |
| **可用性/安全** | 核心链路 >= 99.99%；防重放、防篡改、防串单 | 回调强验签 + 核对金额；入口强校验 `(user_id, idem_key)` + `req_hash` |

---

## 2.2 架构全景与服务拆分

```mermaid
flowchart TB
    C["Client (App / Web)"] --> BFF["trade-bff (Hertz / go-zero rest)"]
    Ch["第三方支付渠道 (微信 / 支付宝 / Stripe)"] -->|"Webhook 回调"| PGW["pay-gateway (外网验签接入层)"]

    subgraph SyncCore["同步核心面 (短事务 / 强状态机)"]
        BFF --> Order["order-svc (订单状态机 / TCC 编排)"]
        Order -->|"DTM TCC"| Inv["inventory-svc / coupon-svc"]
        BFF --> Pay["pay-svc (支付单状态机 / 路由)"]
        PGW --> Pay
        Pay -->|"Outbound"| Ch
    end

    subgraph Storage["独立存储 (Database-per-Service)"]
        OrderDB[("order_db")]
        PayDB[("pay_db + outbox_events")]
        LedgerDB[("ledger_db (Append-only)")]
        Redis[("Redis (幂等加速 / 公钥缓存)")]
    end

    Order --> OrderDB
    Pay --> PayDB
    Pay -.-> Redis

    subgraph AsyncLoop["异步履约、查单兜底与 T+1 对账"]
        PayDB --> Relay["Outbox Relay / CDC"] --> MQ["RocketMQ / Kafka"]
        MQ -->|"支付成功"| Order
        MQ -->|"入账"| Ledger["ledger-svc (复式记账)"] --> LedgerDB
        MQ -->|"延迟 15m"| Closer["timeout-closer (超时关单)"]
        Poller["pay-poller (阶梯主动查单)"] -->|"QueryTrade"| Ch
        Poller --> Pay
        Recon["reconcile-job (T+1 对账)"] -->|"账单归档 MinIO"| Ch
        Recon --> PayDB
        Recon --> LedgerDB
    end
```

### 服务拆分原则

1. **`order-svc` 与 `pay-svc` 分离**：一笔业务订单可能发起多次支付尝试（换渠道、重付），订单管履约，支付单（`pay_no`）管单次渠道资金交互，按 `order_no` 关联。
2. **`pay-gateway` 独立暴露外网**：收口渠道白名单、验签与报文协议转换，内部统一 RPC 调 `pay-svc`，隔离渠道差异。
3. **`ledger-svc` 独立记账**：账本严格遵循复式借贷（Append-only），禁止业务服务直接 `UPDATE` 余额。
4. **兜底与对账旁路化**：关单、查单、日终对账独立部署，异常不波及在线收银台。

---

## 2.3 核心链路全景走查

### 链路一：下单预占 + 渠道回调 + Outbox 履约

```mermaid
sequenceDiagram
    autonumber
    actor C as Client
    participant Order as order-svc
    participant DTM as DTM (TCC)
    participant Inv as inv / coupon
    participant Pay as pay-svc
    participant DB as pay_db
    participant Ch as 第三方渠道
    participant MQ as RocketMQ / Kafka

    C->>Order: CreateOrder(uid, idem_key=k1, req_hash)
    Order->>DTM: 开启全局 TCC 事务 (gid)
    DTM->>Inv: Try 冻结库存 / 锁定优惠券 (含 DTM 屏障)
    Order->>Order: 落库 orders(status=INIT, uk_user_idem)
    DTM-->>Order: Try 全部成功 -> 异步 Confirm
    Order-->>C: 返回 order_no

    C->>Pay: CreatePayment(order_no, ch, k2) -> 落库 PAYING + 渠道 Prepay
    Ch->>Pay: Webhook(pay_no, ch_trade_no, amount, sig)
    Pay->>Pay: 验签 + 核对商户号与金额
    rect rgba(59, 130, 246, 0.12)
        Note over Pay,DB: 单本地事务 (CAS + Outbox)
        Pay->>DB: UPDATE pay_orders SET status='PAID', version=version+1 WHERE pay_no=? AND status='PAYING'
        Pay->>DB: INSERT outbox_events(topic='pay.succeeded.v1', payload)
        DB-->>Pay: COMMIT (rows_affected = 1)
    end
    Pay-->>Ch: 200 SUCCESS
    DB-->>MQ: Relay 投递 pay.succeeded.v1 (At-least-once)
    MQ->>Order: consumed_events 去重 -> 推进订单 PAID (并行触发记账/积分/履约)
```

### 链路二：支付回调与超时关单并发竞态闭环

```mermaid
sequenceDiagram
    autonumber
    participant Closer as timeout-closer (15m 到期)
    participant DB as pay_db (InnoDB 行锁)
    participant Pay as pay-svc (Webhook)
    participant MQ as RocketMQ / Kafka
    participant Refund as refund-worker

    par 并发修改同一 pay_no
        Closer->>DB: UPDATE pay_orders SET status='CLOSED', version=version+1 WHERE pay_no=? AND status='PAYING'
    and
        Pay->>DB: UPDATE pay_orders SET status='PAID', version=version+1 WHERE pay_no=? AND status='PAYING'
    end
    Note over DB: 行锁串行化，有且仅有一条 rows_affected = 1

    alt Closer 先胜出 (status = CLOSED)
        DB-->>Closer: affected=1 -> 通知释放库存/券
        DB-->>Pay: affected=0 -> 回查确认已 CLOSED
        rect rgba(34, 197, 94, 0.12)
            Note over Pay,DB: 关单后到账 -> 原子登记原路退款单 + Outbox
            Pay->>DB: INSERT pay_refunds(reason='PAID_AFTER_CLOSE') + outbox_events
        end
        Pay-->>MQ: pay.refund.auto.v1
        MQ->>Refund: 原路全额退款 + 红字冲正分录 + 通知用户
    else Pay 先胜出 (status = PAID)
        DB-->>Pay: affected=1 -> 正常履约
        DB-->>Closer: affected=0 -> 回查已 PAID，直接 ACK 忽略
    end
```

**核心不变量**：绝不先 `SELECT` 再 `UPDATE`（TOCTOU 竞态）；必须由 SQL `WHERE status='PAYING'` 原子行锁裁决胜负，且“关单后到账”必须闭环自动原路退款。

---

## 2.4 数据模型与存储设计

### 核心 SQL DDL

```sql
CREATE TABLE pay_orders (
    id                BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
    pay_no            VARCHAR(32)     NOT NULL,
    order_no          VARCHAR(32)     NOT NULL,
    user_id           BIGINT UNSIGNED NOT NULL,
    idem_key          VARCHAR(64)     NOT NULL,
    req_hash          CHAR(64)        NOT NULL,
    channel           VARCHAR(16)     NOT NULL,
    channel_trade_no  VARCHAR(64)     NULL,
    amount_cents      BIGINT          NOT NULL COMMENT '单位:分, 严禁浮点',
    status            VARCHAR(16)     NOT NULL COMMENT 'INIT/PAYING/PAID/CLOSED/REFUNDING/REFUNDED',
    version           INT UNSIGNED    NOT NULL DEFAULT 0,
    expire_at         DATETIME(3)     NOT NULL,
    paid_at           DATETIME(3)     NULL,
    created_at        DATETIME(3)     NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
    PRIMARY KEY (id),
    UNIQUE KEY uk_pay_no (pay_no),
    UNIQUE KEY uk_user_idem (user_id, idem_key),
    UNIQUE KEY uk_channel_trade (channel, channel_trade_no),
    KEY idx_order_no (order_no),
    KEY idx_status_expire (status, expire_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE outbox_events (
    id                BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
    event_id          VARCHAR(36)     NOT NULL,
    topic             VARCHAR(64)     NOT NULL,
    partition_key     VARCHAR(64)     NOT NULL,
    payload           JSON            NOT NULL,
    status            TINYINT         NOT NULL DEFAULT 0 COMMENT '0=PENDING 1=SENT 2=DEAD',
    retry_count       INT             NOT NULL DEFAULT 0,
    next_retry_at     DATETIME(3)     NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
    PRIMARY KEY (id),
    UNIQUE KEY uk_event_id (event_id),
    KEY idx_status_retry (status, next_retry_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- Append-only 复式记账分录 (严禁 UPDATE/DELETE，按 created_at 按月分区)
CREATE TABLE ledger_entries (
    id                BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
    tx_id             VARCHAR(36)     NOT NULL,
    biz_no            VARCHAR(32)     NOT NULL,
    account_id        VARCHAR(32)     NOT NULL COMMENT 'CH:WECHAT / MER:1001 / FEE:PLAT',
    direction         ENUM('DEBIT','CREDIT') NOT NULL,
    amount_cents      BIGINT          NOT NULL,
    created_at        DATETIME(3)     NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
    PRIMARY KEY (id, created_at),
    UNIQUE KEY uk_tx_acct_dir (tx_id, account_id, direction, created_at),
    KEY idx_biz_no (biz_no)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
```

### Redis Key 与 MQ Topic 设计

> **红线**：Redis 仅做读加速与轻量防抖，非资金真源；Redis 锁在异步主从切换下可能丢锁，强一致互斥必须落在 DB 唯一索引/CAS（或 etcd）。

| Redis Key | 类型 | TTL | 用途 |
|---|---|---|---|
| `pay:idem:{uid}:{idem_key}` | String (JSON) | 24h + rand(0,300s) | 缓存已受理 `pay_no` 与 `req_hash`，拦截高频双击；Miss 回源 `uk_user_idem` |
| `pay:ch:pubkey:{ch}:{sn}` | String (PEM) | 6h + rand(0,600s) | 缓存渠道验签公钥，避免回调高频读库或拉远端 |
| `pay:lock:recon:{date}:{ch}` | String (`SET NX EX`) | 10m | 对账任务多实例防重轻量互斥（任务本身按日期幂等可重跑） |

| MQ Topic | Partition Key | 消费者 | 语义与重试策略 |
|---|---|---|---|
| `order.timeout.delay` | `order_no` | `timeout-closer` | 15m 延迟消息；CAS 关单，失败重试 3 次（共 4 次尝试）后告警 |
| `pay.succeeded.v1` | `order_no` | 订单 / 账务 / 积分 | Outbox 投递；按 `order_no` 保序；消费端 `consumed_events(event_id)` 去重 |
| `pay.refund.auto.v1` | `pay_no` | `refund-worker` | 关单后到账自动退款；指数退避重试 5 次（共 6 次尝试）入 DLQ + P1 告警 |
| `pay.poll.delay` | `pay_no` | `pay-poller` | 阶梯延迟查单（`5s/15s/45s/2m/10m`），终态后停止续投 |

---

## 2.5 核心难点工程拆解

### 1. 为什么禁用 2PC/XA？Outbox vs DTM Saga / TCC 边界

MySQL XA 在 `PREPARE` 到 `COMMIT` 期间全程占锁，跨服务抖动会锁死热点行且外部渠道不支持 XA。选型依据是**下游是否会因业务条件拒绝并要求上游回滚**（详见 [第 4 章](../04-request-walkthrough.md)）：

| 阶段 | 模式 | 选型理由 |
|---|---|---|
| **下单预占**（扣券 + 冻库存） | **DTM TCC**（或 Saga） | 券失效/无货需**同步拒单**并反向解冻；`Try` 预占、`Confirm` 实扣、`Cancel` 释放 |
| **支付后履约**（记账/积分/通知） | **Outbox + MQ** | 扣款已是不可逆事实，只能向前重试至最终一致，绝不因发短信失败回滚已付款 |

DTM 落地必开**子事务屏障**（`dtm-labs/client` 的 `barrier.CallWithDB`，见 [`../../go-ecosystem.md`](../../go-ecosystem.md)），利用本地 `dtm_barrier` 唯一表自动拦截**空回滚**（Try 丢包 Cancel 先到）、**悬挂**（Cancel 后迟到的 Try 再次冻库存）和**重复调用**。

### 2. 状态机 CAS 与并发冲突处理

合法迁移：`INIT -> PAYING -> PAID -> REFUNDING -> REFUNDED` 或 `PAYING -> CLOSED`（`CLOSED` 收到延迟支付时不改回 `PAID`，而是派生退款单）：

```go
func (s *PayService) OnChannelPaid(ctx context.Context, n PaidNotice) error {
    return s.withTx(ctx, func(tx *sql.Tx) error {
        res, err := tx.ExecContext(ctx, `
            UPDATE pay_orders
            SET status='PAID', channel_trade_no=?, paid_at=?, version=version+1
            WHERE pay_no=? AND status='PAYING' AND amount_cents=?`,
            n.ChannelTradeNo, n.PaidAt, n.PayNo, n.AmountCents,
        )
        if err != nil {
            return err
        }
        if rows, _ := res.RowsAffected(); rows == 1 {
            return s.insertOutbox(ctx, tx, "pay.succeeded.v1", n.OrderNo, n)
        }
        cur, err := s.getPayOrderForUpdate(ctx, tx, n.PayNo)
        if err != nil {
            return err
        }
        if cur.AmountCents != n.AmountCents {
            return ErrAmountMismatch // 触发 P0 安全告警
        }
        switch cur.Status {
        case "PAID", "REFUNDING", "REFUNDED":
            if cur.ChannelTradeNo == n.ChannelTradeNo {
                return nil // 同一流水重复回调，幂等成功
            }
            return s.insertAutoRefundOutbox(ctx, tx, cur, n, "DUPLICATE_PAY")
        case "CLOSED":
            return s.insertAutoRefundOutbox(ctx, tx, cur, n, "PAID_AFTER_CLOSE")
        default:
            return fmt.Errorf("unexpected status %s for %s", cur.Status, n.PayNo)
        }
    })
}
```

### 3. 双层幂等与“Webhook + 主动查单”双保险

- **客户端层**：`uk_user_idem(user_id, idem_key)` 拦截并发重试；比对 `req_hash`（`order_no + channel + amount_cents` 的 SHA-256），一致则返回原凭证，不一致直接返回 `409 Conflict` 防串单。
- **渠道层**：验签 + 核对商户号/金额 + `uk_channel_trade(channel, channel_trade_no)` 防重复入账；下单落 `PAYING` 时同步投递阶梯延迟消息，`pay-poller` 主动调 `QueryTrade` 兜底丢回调，查到终态直接复用 `OnChannelPaid`。

### 4. 复式记账与 T+1 资金对账

- **复式记账**：单笔 100.00 元成交（手续费 0.60 元）在同一 `tx_id` 下追加三条不可变分录，恒满足 `SUM(DEBIT) == SUM(CREDIT)`：`DEBIT CH:WECHAT 10000`、`CREDIT MER:1001 9940`、`CREDIT FEE:PLAT 60`。退款写反向红字分录，严禁改写历史。
- **T+1 对账**：每日拉取渠道账单归档 MinIO（见 [`../../go-ecosystem.md`](../../go-ecosystem.md)），按 `(channel, channel_trade_no)` 与本地 `pay_orders` / `ledger_entries` 双向比对：
  - **长款**（渠道有、本地无/已关单）：核验后自动补单或原路退款；
  - **短款**（本地 `PAID`、渠道无）：经 T-1/T 双日缓冲排除 23:59:59 切日漂移，仍缺失则 P0 告警并冻结商户结算；
  - **金额不一致**：落 `reconcile_diffs` 差错表触发人工工单调账。

---

## 2.6 故障演练与稳定性兜底

| 故障场景 | 直接影响 | 架构兜底与自愈策略 |
|---|---|---|
| **渠道 Webhook 丢包 30 分钟** | 扣款后订单停留待支付 | `pay-poller` 阶梯查单 5–45s 拉回终态，复用状态机自动履约 |
| **某渠道网关慢响应（RTT 10s）** | 协程与连接池占满拖垮收银台 | 按渠道做仓壁隔离（独立池 + 熔断）与严格 3s 超时；单渠道熔断后引导切备用渠道 |
| **支付成功瞬间 MQ / Relay 宕机** | 订单与账务延迟更新 | `outbox_events` 已与状态同事务落盘；恢复后按 `idx_status_retry` 续传，积压 > 30s 告警 |
| **超时关单与回调同毫秒并发** | 关单吞钱或误发货风险 | SQL CAS 原子裁决；关单胜出则回调自动派发 `PAID_AFTER_CLOSE` 原路退款 |
| **DTM Server 短时不可用** | 无法开启新下单 TCC 事务 | 多副本部署 + 下单快速失败重试；已进入 `Try` 的分支由恢复后的 DTM 按屏障补偿 |
| **切日边界（23:59:59 跨日）** | T+1 对账误报短款/长款 | 双日缓冲池吸收跨日漂移，连续 2 日未核销才升级真差错工单 |

---

## 2.7 CloudWeGo / go-zero 落地要点与思考题

| 能力 | CloudWeGo（Hertz + Kitex） | go-zero（rest + zRPC） | 避坑要点 |
|---|---|---|---|
| **超时与重试** | Kitex 非流式 TTHeader 默认不传超时（`RPCTimeout` 默认 0），需配 `WithRPCTimeout` + `TTHeader` MetaHandler + 服务端 `WithEnableContextTimeout(true)` | `zRPC` 基于 gRPC，默认透传 `grpc-timeout` | 写接口禁止盲目自动重试；仅幂等请求允许有限重试且配 <= 10% 重试预算（[第 5 章](../05-resilience.md)） |
| **发现与发布** | K8s 长连接走 Headless Service + Endpoints/EndpointSlices（勿用 L4 ClusterIP） | 原生 `k8s://` Endpoints 或 etcd 发现 | 平滑下线配 `preStop` 等待 + `SIGTERM` `GracefulStop`，防在途回调被腰斩（[第 8 章](../08-pitfalls.md)） |
| **DTM 集成** | `dtmcli`/`dtmgrpc` 对接参与方接口并启用 Barrier | `dtmgrpc` 官方适配 `go-zero` 注册中心寻址 | 外部支付渠道绝不塞入 TCC 分支，走回调 + 主动查单 + 退款补偿 |
| **可观测性** | 接入 OpenTelemetry，Span 附带 `order_no`/`pay_no` | 内置 OTel Trace + Prometheus（[第 6 章](../06-cloudwego-vs-gozero.md)） | 日志严禁打印密钥/卡号明文；金额不一致与对账差错直连 P0 告警 |

### 思考题

1. 如果 `timeout-closer` 在更新本地 `pay_orders` 为 `CLOSED` 前，先调外部渠道 `CloseTrade`，能彻底杜绝“关单后收到支付成功回调”吗？为什么？
2. 为什么 `outbox_events` 必须与 `pay_orders` 放在同一数据库实例，而不能拆到独立库“给主库减压”？
3. 若入口只校验 `uk_user_idem(user_id, idem_key)` 而不比对 `req_hash`，客户端因 Bug 在两笔不同金额订单复用了同一个 Key 时会引发什么后果？

---
[← 上一场景：高并发秒杀与库存扣减](./01-flash-sale.md) | [场景目录](./README.md) | [下一场景：社交 Feed 流与计数系统 →](./03-social-feed.md)
