# 场景 4：即时通讯与音视频通话（IM + LiveKit RTC）

> **核心挑战**：在 100 万有状态长连接与 50k msg/s 峰值写入下，通过“接入 / 控制 / 媒体”三平面分离，实现文本消息不丢不重不乱序、群推不放大成风暴，以及 1v1 / 小群通话的强一致信令与低延迟媒体传输。

本场景展开自 [第 7 章 7.1 节](../07-architecture-variants.md)，直接打破常规微服务的两条假设：**长连接有状态**（Socket 绑定在单台网关内存中）且**音视频走 UDP 超低延迟旁路**（绝不经过业务网关或 Kafka）。

---

## 4.1 业务目标、量级与 SLA

以单聊、<= 500 人中小群、1v1 及 <= 16 人小群音视频通话为目标模型：

| 指标维度 | 目标量级 / SLA | 容量推算与工程约束 |
|---|---|---|
| **在线长连接** | 100 万同时在线设备（多端） | 单机 8C16G `access-gw` 稳扛 4 万–5 万连接（每连接约 6 KB），需 25–30 节点（含 30% 冗余） |
| **消息写入峰值** | 50,000 msg/s（单聊 70% / 群 30%） | 日增 ~15 亿条、~750 GB；按 `conversation_id` 哈希分库分表（如 16 库 x 64 表 = 1024 片） |
| **下行推送峰值** | ~180,000 deliver/s | 500 人群按 40% 在线折算约 200 设备；按 `gw_addr` 聚合后每条群消息仅需 <= 30 次 `BatchPush` RPC |
| **消息送达延迟** | 文本送达 P99 < 200ms（ACK < 50ms） | 先落库回 `ACK`，在线推送与离线厂商通知异步化，不阻塞发送主路径 |
| **音视频通话** | 1v1 / <= 16 人群，并发 5,000 房间 | 媒体端到端延迟 < 250ms；单路 720p 约 1.2–1.5 Mbps，LiveKit 按带宽水平扩展 |
| **一致性等级** | 文本不丢不重且会话内有序；呼叫强一致 | 文本靠 `client_msg_id` 去重 + 会话 `seq` + 推拉结合；呼叫抢占靠 DB 状态机 CAS |

---

## 4.2 架构全景与服务拆分

按状态特征、发版频率与网络协议，拆分为三个彻底解耦的物理平面：

```mermaid
flowchart TB
    Client["Client (iOS / Android / Web)"]

    subgraph P3["平面 3：实时媒体面 (UDP / WebRTC, 彻底旁路)"]
        SFU["LiveKit SFU 集群 (含内置 TURN/TLS 443 兜底)"]
    end

    subgraph P2["平面 2：长连接接入与信令面 (有状态, 零业务, 低频升级)"]
        GW["access-gw (Netpoll / gnet)"]
        Route["在线路由表 (Redis Cluster)"]
        GW -.->|"心跳续期 / 断连清理"| Route
    end

    subgraph P1["平面 1：业务控制面 (无状态, 高频发版)"]
        direction LR
        API["api-gw (Hertz / rest)"]
        IM["im-svc (Kitex / zRPC)"]
        Call["call-svc (Kitex / zRPC)"]
        Push["push-worker (异步群扇出 / 离线推送)"]
    end

    subgraph Data["持久化与事件底座"]
        direction LR
        DB["MySQL / TiDB (分片消息库 + 通话库)"]
        MQ["Kafka (扇出 / 离线通知 / 话单)"]
    end

    Client <-->|"RTP 媒体流 (UDP / TURN 443)"| SFU
    Client <-->|"TCP / WS 长连接 (私有帧)"| GW
    Client -->|"登录 / 历史 Sync / 会话列表 (HTTPS)"| API

    GW -->|"上行信令 RPC"| IM
    GW -->|"上行呼叫 RPC"| Call
    API --> IM
    API --> Call
    IM --> DB
    IM --> MQ
    IM -->|"单聊定向 WithHostPort"| GW
    MQ --> Push
    Push -->|"按 gw_addr 聚合 BatchPush"| GW
    Call --> DB
    Call -->|"下发振铃 / STOP_RING"| GW
    Call <-->|"CreateRoom / Webhook"| SFU
```

**拆分边界与原因**：
- **`access-gw` 零业务逻辑**：仅做编解码、心跳、票据鉴权与 RPC 透传，严禁直连 DB。业务日更数次，百万长连接按月维护。
- **`im-svc` 与 `push-worker` 解耦**：`im-svc` 只做去重、取 `seq`、写库、回 `ACK`；群成员查询、路由聚合与 APNs/FCM 离线推送交由 Kafka + `push-worker` 异步消费，避免热群拖垮发送 P99（见 [第 8 章坑 3](../08-pitfalls.md)）。
- **`call-svc` 与 LiveKit 各管一摊**：LiveKit 只管 WebRTC 媒体房生命周期与 RTP 转发；振铃、30s 超时、占线、多端抢接由无状态 `call-svc` 管理，通过短 TTL JWT 与 Webhook 联动。

---

## 4.3 核心链路全景走查

### 链路 A：可靠 IM 收发与推拉结合（Push-Pull Hybrid）

```mermaid
sequenceDiagram
    autonumber
    participant S as 发送端 Client
    participant GW1 as access-gw A
    participant IM as im-svc
    participant R as Redis (Seq/路由)
    participant DB as 分片消息库
    participant GW2 as access-gw B
    participant T as 接收端 Client

    rect rgba(59, 130, 246, 0.12)
        Note over S,DB: 阶段 1：写入确认 (Write-First)
        S->>GW1: SendMsg(conv_id, client_msg_id, payload)
        GW1->>IM: RPC SendMessage(ctx, req)
        IM->>R: SETNX dedup:msg:uid:cid (快速幂等)
        IM->>R: INCR seq:conv:conv_id (缺失则回源 DB 恢复)
        IM->>DB: INSERT im_message (唯一索引防重)
        DB-->>IM: OK (seq=105)
        IM-->>GW1: Ack(client_msg_id, seq=105)
        GW1-->>S: SendAck(seq=105)
    end

    rect rgba(34, 197, 94, 0.12)
        Note over IM,T: 阶段 2：尽力推送 + 空洞补拉 (Push-Pull)
        IM->>R: HGETALL route:target_uid
        R-->>IM: dev_1 = gwB:9001|hb_ts
        IM->>GW2: RPC BatchPush(WithHostPort("gwB:9001"), seq=105)
        GW2-->>T: PushMsg(conv_id, seq=105)
        Note over T: local_seq=103，发现 105 > 103 + 1
        T->>IM: HTTPS Sync(conv_id, after_seq=103, limit=100)
        IM->>DB: SELECT ... WHERE conv_id=? AND seq > 103 ORDER BY seq LIMIT 100
        DB-->>T: 返回 seq=104, 105 (补洞并推进 local_seq=105)
    end
```

**两条核心不变量**：① 先落库后回 `ACK`，推送失败不回滚；② Push 仅作为“低延迟通知”，中间丢包由 `push.seq > local_seq + 1` 立即 `Sync` 补齐，尾部丢包（Tail Loss）由断线重连、切前台及周期性会话 `max_seq` 校验兜底拉齐。

### 链路 B：呼叫信令状态机与 LiveKit 入房闭环

```mermaid
sequenceDiagram
    autonumber
    participant A as 主叫端 A
    participant Call as call-svc
    participant DB as 通话状态库
    participant GW as access-gw
    participant B1 as 被叫手机 B1
    participant B2 as 被叫平板 B2
    participant LK as LiveKit SFU

    rect rgba(59, 130, 246, 0.12)
        Note over A,B2: 阶段 1：发起呼叫与多端振铃
        A->>Call: CreateCall(callee=B, client_call_id)
        Call->>DB: INSERT rtc_call_session (status=RINGING, version=1)
        Call->>LK: CreateRoom(room_name=call_id, empty_timeout=60s)
        Call-->>A: 返回 call_id + 短 TTL JWT (5min)
        Call->>GW: 定向 Push RING 到 B1, B2
        GW-->>B1: 振铃弹窗
        GW-->>B2: 振铃弹窗
    end

    rect rgba(34, 197, 94, 0.12)
        Note over B1,LK: 阶段 2：多端抢接、直连媒体面与 Webhook 对账
        B1->>Call: AcceptCall(call_id, device_id=B1)
        Call->>DB: CAS UPDATE status=CONNECTED WHERE call_id=? AND status=RINGING
        Call-->>B1: 返回 LiveKit JWT (5min)
        Call->>GW: 定向 Push STOP_RING 到 B2
        A->>LK: WebRTC Join (UDP / TURN 443 直连推拉 RTP)
        B1->>LK: WebRTC Join (建立音视频流)
        LK-->>Call: POST Webhook (JWT 验签, participant_joined / room_finished)
        Call->>DB: event_id 幂等去重 + 单调状态机回写话单
    end
```

---

## 4.4 数据模型与存储设计

### 1. 核心表结构（MySQL / TiDB）

单聊 `conv_id = "c2c:" + min(u1,u2) + ":" + max(u1,u2)`，群聊 `conv_id = "grp:" + group_id`，以 `conversation_id` 作为分片键，保证单会话写入与 `Sync` 扫描落在单分片：

```sql
-- 消息表（按 conversation_id 哈希分 1024 片）
CREATE TABLE im_message (
    id              BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
    conversation_id VARCHAR(64)     NOT NULL,
    seq             BIGINT UNSIGNED NOT NULL COMMENT '会话内严格单调递增序号',
    sender_id       BIGINT UNSIGNED NOT NULL,
    client_msg_id   VARCHAR(64)     NOT NULL,
    msg_type        TINYINT         NOT NULL,
    payload         VARBINARY(4096) NOT NULL,
    payload_hash    CHAR(16)        NOT NULL COMMENT '防复用 client_msg_id 篡改载荷',
    created_at      BIGINT          NOT NULL,
    PRIMARY KEY (id),
    UNIQUE KEY uk_conv_seq (conversation_id, seq),
    UNIQUE KEY uk_sender_client_msg (sender_id, client_msg_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
-- 会话元信息与 Seq 恢复锚点表
CREATE TABLE im_conversation_meta (
    conversation_id VARCHAR(64)     NOT NULL,
    conv_type       TINYINT         NOT NULL COMMENT '1单聊 2普通群 3超大群',
    max_seq         BIGINT UNSIGNED NOT NULL DEFAULT 0,
    updated_at      BIGINT          NOT NULL,
    PRIMARY KEY (conversation_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
-- 呼叫状态机表
CREATE TABLE rtc_call_session (
    call_id         VARCHAR(64)     NOT NULL,
    caller_id       BIGINT UNSIGNED NOT NULL,
    client_call_id  VARCHAR(64)     NOT NULL,
    room_name       VARCHAR(64)     NOT NULL,
    status          TINYINT         NOT NULL COMMENT '1 RINGING 2 CONNECTED 3 ENDED',
    end_reason      TINYINT         NOT NULL DEFAULT 0 COMMENT '1挂断 2超时 3拒接 4占线 5异常',
    accepted_device VARCHAR(64)     NOT NULL DEFAULT '',
    version         INT UNSIGNED    NOT NULL DEFAULT 1,
    started_at      BIGINT          NOT NULL DEFAULT 0,
    ended_at        BIGINT          NOT NULL DEFAULT 0,
    PRIMARY KEY (call_id),
    UNIQUE KEY uk_caller_idem (caller_id, client_call_id),
    KEY idx_room_name (room_name)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
-- LiveKit Webhook 幂等与事件记录表
CREATE TABLE rtc_webhook_event (
    event_id       VARCHAR(64) NOT NULL,
    room_name      VARCHAR(64) NOT NULL,
    event_type     VARCHAR(32) NOT NULL,
    participant_id VARCHAR(64) NOT NULL DEFAULT '',
    event_ts       BIGINT      NOT NULL COMMENT 'LiveKit 事件产生秒级时间戳',
    PRIMARY KEY (event_id),
    KEY idx_room_ts (room_name, event_ts)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
```

### 2. Redis Key 与 Kafka Topic 设计

| Redis Key | 类型 | Value / 语义 | TTL 与注意事项 |
|---|---|---|---|
| `route:{uid}` | Hash | `field=device_id`, `val="gw_ip:port\|hb_ts"` | Redis >= 7.4 支持单字段 `HEXPIRE 90`；**Redis < 7.4 无 Hash 字段 TTL**，需在值中内嵌 `hb_ts` 读时过滤 + 异步 `HDEL`，或改用独立 Key `route:{uid}:{device_id}`（TTL 90s）+ `user_devs:{uid}` Set |
| `seq:conv:{cid}` | String | 会话当前 `seq` | 7 天；缺失时用 `singleflight` + DB `MAX(seq)`/号段恢复，严禁归零 |
| `dedup:msg:{uid}:{cid}` | String | `seq\|payload_hash` | 10 分钟（快速幂等拦截，DB 唯一索引 `uk_sender_client_msg` 长窗兜底） |
| `grp:members:{gid}` | Set | 群成员 `uid` 集合 | 30 分钟 + 成员变更时主动 DEL 失效 |
| `call:ring_timeout` | ZSet | `member=call_id`, `score=expire_ts` | 每秒扫描 `score <= now` 触发 30s 无人接听超时关单 |

| Kafka Topic | Partition Key | 消费者与设计目的 |
|---|---|---|
| `im.msg.push` | `conversation_id` | `push-worker` 顺序消费同会话群扇出，降低客户端乱序补洞概率 |
| `im.offline.notify` | `target_uid` | 厂商推送（APNs/FCM），按用户分区支持短窗消息折叠与角标聚合 |
| `rtc.cdr.audit` | `call_id` | 异步通话计费、质检与写入 ClickHouse 分析大盘 |

---

## 4.5 核心难点工程拆解

### 1. 百万长连接与滚动升级防重连惊群

`access-gw` 使用 **Netpoll / gnet** 事件驱动模型替代 1-conn-1-goroutine 阻塞读，单连接空闲内存压至 < 2 KB，同时调优内核 `fs.file-max`、`net.core.somaxconn` 与文件描述符上限。

滚动升级时若直接 `kill` 握有 5 万连接的 Pod，全量瞬时重连会制造登录鉴权与 `Sync` 惊群。标准做法是**分批抖动迁移（Make-Before-Break）**：
1. 收到 `SIGTERM` 立即摘掉 K8s Readiness，停止接新连接；
2. 每批选取 5% 连接下发 `CMD_RECONNECT{jitter_ms: rand(0, 30000)}`；
3. 客户端在随机延迟后先与新网关建连鉴权，成功后再断旧连接；
4. 45s 宽限期后强关剩余连接并清理其 Redis 路由，进程退出。

### 2. Seq 恢复、幂等防重与大小群扩散模型

- **Seq 故障恢复**：`seq:conv:{cid}` 缓存丢失时，单机先经 `singleflight` 合并回源请求（使用 `context.WithoutCancel` + 短超时避免单调用方取消波及同行者，且**绝不把 DB 报错缓存为空占位**）；跨实例以 DB `im_conversation_meta` 行锁推进号段上界（Redis 分布式锁在异步主从切换下可能丢锁，强一致位点以 DB 为准）。
- **发送幂等**：客户端弱网重试 2 次（共 3 次总尝试）复用同一 `client_msg_id`。服务端校验 `(sender_id, client_msg_id)` 唯一索引并比对 `payload_hash`，重复请求直接返回原 `seq`。
- **小群 vs 超大群**：存储层统一按 `conversation_id` **读扩散**（只存 1 份，已读位点另存轻量 `im_user_conversation`）；推送层对 <= 500 人小群查成员路由表按 `gw_addr` 聚合批推；对 > 500 人超大群（万人直播间）改为**网关本地房间订阅**——连接在本地注册 `room_id -> conn_set`，Redis 只存活跃网关集合 `room_gws:{room_id}`，每条消息仅向几十台网关各发一次广播。

### 3. 路由表幽灵清理与 Kitex 定向批量推送

```go
// push-worker 按 gw_addr 聚合群成员并定向 BatchPush（Kitex 多路复用直连）
func (w *PushWorker) FanoutGroupMsg(ctx context.Context, uids []int64, msg *pb.PushPayload) {
    now, gwTargets := time.Now().Unix(), make(map[string][]string)
    var stale []staleRoute
    for _, uid := range uids {
        for devID, raw := range w.batchFetchRoute(ctx, uid) {
            gwAddr, hbTS := parseRouteVal(raw)
            if now-hbTS > 90 { // Redis < 7.4 无字段 TTL，读时惰性过滤幽灵路由
                stale = append(stale, staleRoute{uid, devID})
                continue
            }
            gwTargets[gwAddr] = append(gwTargets[gwAddr], devID)
        }
    }
    w.asyncCleanStaleRoutes(stale)
    var wg sync.WaitGroup
    for gwAddr, devs := range gwTargets {
        wg.Add(1)
        go func(addr string, ids []string) {
            defer wg.Done()
            pCtx, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
            defer cancel()
            // 绕过随机 LB，直连持有 Socket 的目标网关
            resp, err := w.gwCli.BatchPush(pCtx, &pb.BatchPushReq{DeviceIds: ids, Payload: msg}, callopt.WithHostPort(addr))
            if err == nil && len(resp.NotFoundDeviceIds) > 0 {
                w.asyncCleanDeviceRoutes(resp.NotFoundDeviceIds)
            }
        }(gwAddr, devs)
    }
    wg.Wait()
}
```

### 4. 呼叫状态机 CAS 与 LiveKit Webhook 防乱序

- **状态流转与多端抢接**：`IDLE -> RINGING(1) -> CONNECTED(2) -> ENDED(3)`。多端并发接听通过 DB 乐观锁裁决：`UPDATE rtc_call_session SET status=2, accepted_device=?, started_at=?, version=version+1 WHERE call_id=? AND status=1 AND version=?`。仅 `RowsAffected == 1` 的设备拿到 5 分钟 TTL 的 LiveKit JWT（含 `room`、`identity` 及最小 `grants`），同时向其余端推 `STOP_RING`；30s 超时任务执行 `WHERE call_id=? AND status=1` 条件关单，不覆盖已接通通话。
- **Webhook 三道防线**：① 校验 `Authorization` JWT 签名与 Body SHA-256，防伪造；② 以 `event_id` 写入 `rtc_webhook_event` 主键防重投；③ **防乱序**：会话主状态只允许单调递增（已 `ENDED` 忽略迟到的 `participant_joined`），参与者进出按 `event_ts` 合并更新 `joined_at`/`left_at`，避免 `participant_left` 先到导致房间假活或漏计费。

---

## 4.6 故障演练与稳定性兜底

| 故障场景 | 直接影响 | 架构兜底与自愈策略 |
|---|---|---|
| **单台 `access-gw` 宕机** | 约 4%–5% 在线设备瞬时断连 | 客户端指数退避 + 1–15s 随机抖动重连健康节点，建连后带 `local_seq` 调 HTTP `Sync` 补齐漏消息 |
| **Redis 路由集群主从切换** | 在线推送丢失路由或短暂失败 | `im-svc` 写库主路径不受影响；推送降级为客户端定时 `Sync` + 离线厂商 Push；30s 心跳周期内路由自动重建 |
| **500 人热群瞬间刷屏** | `push-worker` 积压、网关出带宽打满 | 固定 Worker 池背压控速；同 `conv_id` 在 200ms 内合并消息帧；极端过载时降级为“仅推 `max_seq` 提示”，由客户端按需拉取 |
| **企业防火墙拦截 UDP** | WebRTC 直连媒体失败 | LiveKit 内置 **TURN/TLS（443 端口）** 自动接管中继；弱网侧自动降级纯音频保连通 |
| **单台 LiveKit SFU 故障** | 该节点房间媒体中断 | LiveKit 集群借助 Redis 协调重选节点，客户端重新拿 Token 恢复；4 小时最长通话兜底定时器防止僵尸单 |
| **LiveKit Webhook 丢失/乱序** | 通话结束但 DB 滞留 `CONNECTED` | 乱序由单调状态机与 `event_ts` 吸收；丢失靠定时巡检主动调用 LiveKit `ListParticipants` 对账关单 |

---

## 4.7 CloudWeGo / go-zero 落地要点与思考题

- **CloudWeGo（推荐主力栈）**：`access-gw` 直接用 **Netpoll**；`im-svc`/`push-worker` 调网关用 **Kitex** + `client.WithMuxConnection` + `callopt.WithHostPort(gwAddr)`；HTTP `Sync`/鉴权用 **Hertz**。注意 **Kitex 非流式 TTHeader 默认不传递超时（`RPCTimeout` 默认为 0）**，必须在跨服务调用链显式配置超时与透传（见 [第 5 章](../05-resilience.md)）；定向 Push 失败不建议多轮重试（重试 1 次即 2 次总尝试），直接交给客户端 `Sync` 兜底更省资源。
- **go-zero 落地**：`api-gw`（`rest`）与 `im-svc`/`call-svc`（`zRPC`）自带 BBR 降载、SRE 熔断与 `syncx.SingleFlight`，且底层 gRPC 默认自动传递 `grpc-timeout`。K8s 部署长连接 RPC（gRPC/Kitex）必须用 **Headless Service + Endpoints/EndpointSlices**（见 [第 6 章](../06-cloudwego-vs-gozero.md)）。定向推网关可池化 `zrpc.Client`（`DirectTarget`），若团队小、不想自研长连接网关，可用 [`../../go-ecosystem.md`](../../go-ecosystem.md) 中的 **Centrifugo** 承担 WebSocket 推送面，Kafka/NATS、Redis、ClickHouse、Prometheus、OpenTelemetry 等底座组件亦可直接查阅该清单选型。

**思考题**：
1. 如果会话里**最后一条消息的 Push 恰好丢包**，且接下来 10 分钟无人再发新消息，客户端收不到后续 `push.seq` 来触发空洞检测——你的架构怎样在可接受延迟内把这条“尾包”拉回来？
2. 当用户手机在弱网下 TCP 半开（旧网关尚未超时）但 Wi-Fi 已重连到新网关时，新网关写路由与旧网关超时删路由并发竞争，如何用 Redis Lua CAS（比对 `gw_addr` + `conn_epoch`）避免旧网关误删新路由？
3. 主叫 A 点击“取消呼叫”与被叫 B 点击“接听”在同一毫秒落到 `call-svc` 不同 Pod，结合 `rtc_call_session` 的 `status` 与 `version`，最终谁胜出？落败端如何收尾？

---
[← 上一场景：社交 Feed 流与计数系统](./03-social-feed.md) | [场景目录](./README.md) | [下一场景：高吞吐短链与分布式发号器 →](./05-short-url-idgen.md)
