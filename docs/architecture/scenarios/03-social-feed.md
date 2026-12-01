# 场景 3：亿级社交动态 Feed 流与计数系统（Social Feed & Counter）

> **核心挑战**：读写比高达 50:1、500 万+ 粉丝大 V 引发的写扇出风暴、热点动态高并发点赞导致的数据库行锁争用，以及深分页与多实体并行补水下的 P99 <= 120ms 约束。

---

## 3.1 业务目标、量级与 SLA

社交信息流（微博 / 朋友圈 / X 时间线）呈极端幂律分布：不到 0.1% 的大 V 贡献约 30% 的曝光流量，热帖的点赞与浏览高度集中在发布后前 10 分钟。架构必须按账号粉丝量级与数据冷热分层治理。

| 维度 | 目标量级 / 指标 | 核心工程约束 |
|---|---|---|
| **用户规模** | 总用户 1 亿，DAU 1,000 万，7 日活跃 2,000 万 | 仅对活跃用户维护收件箱缓存，禁止为全量 1 亿用户预热 |
| **读 Feed QPS** | 日常 30k，峰值 100k（单页 20 条） | 全程内存索引 + 批量并行补水，禁止同步扫库 |
| **发帖写 QPS** | 峰值 2k，读写比约 50:1 | 写帖压力不在落库，而在写后向粉丝收件箱的扇出扩散 |
| **计数写 QPS** | 点赞/评论/浏览峰值 50k（单热帖可达 5k+） | 直接 `UPDATE` 行锁必打垮 MySQL，必须写缓冲合并刷库 |
| **关系规模** | 人均关注 150（上限 5,000），大 V 粉丝 500 万+ | 大 V 严禁写扩散，必须切读扩散并在读链路多路归并 |
| **SLA 与延迟** | 读 Feed P99 <= 120ms；发帖 P99 <= 150ms；点赞 P99 <= 50ms | BFF 并行补水受尾延迟拖累，需独立子超时与弱依赖降级 |
| **一致性模型** | 本人发帖/点赞强一致（Read-Your-Writes）；粉丝可见 <= 2s；全局计数最终一致（1–5s 刷库） | 用秒级最终一致换取 100k 级读吞吐与高可用 |

---

## 3.2 架构全景与服务拆分

基于 [第 3 章通用五层架构](../03-five-layer-architecture.md) 按读写特征与变更频率拆分 5 个领域服务，坚持 **Database-per-Service**：

```mermaid
flowchart LR
    Client["Client (App / Web)"] --> GW["API Gateway / 边缘限流"]
    GW --> BFF["Feed BFF (Hertz / go-zero rest)"]

    subgraph RPC["领域微服务层 (Kitex / zRPC)"]
        PostSvc["Post Service (发帖/正文/Outbox)"]
        RelSvc["Relation Service (关注关系/大V标记)"]
        FeedSvc["Feed Service (推拉归并/游标分页)"]
        CounterSvc["Counter Service (点赞明细/计数读)"]
        UserSvc["User Service (作者资料/头像)"]
    end

    BFF --> FeedSvc
    BFF --> PostSvc
    BFF --> CounterSvc
    BFF --> UserSvc

    subgraph Async["异步管道 (Kafka / RocketMQ)"]
        MQFanout["Topic: post.created"]
        MQCount["Topic: counter.delta"]
    end

    PostSvc -->|"Outbox Relay"| MQFanout
    CounterSvc -->|"增量事件"| MQCount

    MQFanout --> FanoutWorker["Fan-out Worker (推活跃粉丝 Inbox)"]
    MQCount --> CountWorker["Counter Aggregator (1-5s 聚合刷库)"]

    subgraph Store["存储与缓存层"]
        Redis["Redis Cluster (Inbox/Outbox/Counter/Cache)"]
        MySQL["MySQL 分库分表 (posts/follows/likes/counters)"]
    end

    FeedSvc --> Redis
    PostSvc --> MySQL
    PostSvc --> Redis
    RelSvc --> MySQL
    RelSvc --> Redis
    FanoutWorker --> RelSvc
    FanoutWorker --> Redis
    CounterSvc --> MySQL
    CounterSvc --> Redis
    CountWorker --> MySQL
```

**服务边界设计原则**：
- **索引流与内容体分离**：`Feed Service` 的收件箱/发件箱只存 `(created_at_ms, post_id)` 索引，不冗余帖子正文，大幅压缩内存，且改帖/删帖无需重写百万收件箱。
- **实体按热度独立拆分**：正文（写后近似不可变）、作者资料（低频改）、互动计数（高频变）缓存周期迥异，拆分为独立 RPC 便于各自做多级缓存与独立扩缩容。
- **异步重任务物理隔离**：`Fan-out Worker` 与 `Counter Aggregator` 独立部署并做并发背压，防止 MQ 积压回放抢占在线接口资源（参见 [第 8 章坑 7](../08-pitfalls.md)）。

---

## 3.3 核心链路全景走查

### 链路 A：发帖与推拉分流（写路径）

同步主链路仅完成“正文 + Outbox 事件同库落盘 + 写本人发件箱”，复用 [第 4 章可靠写路径](../04-request-walkthrough.md) 保证 DB 与 MQ 不丢不重：

```mermaid
sequenceDiagram
    autonumber
    actor Author as 博主客户端
    participant BFF as Feed BFF
    participant Post as Post Service
    participant DB as MySQL (posts + outbox)
    participant Redis as Redis Cluster
    participant MQ as Kafka (post.created)
    participant FW as Fan-out Worker
    participant Rel as Relation Service

    Author->>BFF: POST /v1/posts (Idempotency-Key=k1, content)
    BFF->>Post: RPC CreatePost(uid, k1, req_hash, content)

    rect rgba(59, 130, 246, 0.12)
        Note over Post,DB: 单个本地 ACID 事务 (防重 + 防丢事件)
        Post->>DB: INSERT posts (author_id, idem_key, req_hash, post_id, ...)
        Post->>DB: INSERT outbox_events (topic=post.created, post_id, author_id)
        DB-->>Post: COMMIT
    end

    Post->>Redis: ZADD feed:outbox:{uid} ts_ms post_id & SET post:meta:{post_id}
    Note over Post,Redis: 同步写发件箱与本人缓存，保障 Read-Your-Writes
    Post-->>BFF: 200 OK (post_id)
    BFF-->>Author: 200 OK

    DB->>MQ: Outbox Relay / Binlog CDC 投递 post.created
    MQ->>FW: 消费 post.created (At-least-once)
    FW->>Rel: GetFollowerProfile(author_id)
    alt 粉丝数 >= 5,000 (大 V 走读扩散)
        FW->>FW: 跳过写粉丝收件箱，直接 ACK (已写入 author Outbox)
    else 粉丝数 < 5,000 (普通用户走写扩散)
        FW->>Rel: 分页拉取粉丝 ID 列表
        FW->>Redis: Pipeline 查 active:u:{fid} 过滤活跃粉丝
        FW->>Redis: Pipeline ZADD feed:inbox:{fid} + ZREMRANGEBYRANK 裁剪至 500 条
    end
    FW-->>MQ: ACK
```

**写链路核心不变量**：
1. **入口幂等**：`posts` 表以 `(author_id, idem_key)` 建联合唯一索引；重试命中时校验 `req_hash`，一致返回原 `post_id`，载荷不同报 409。
2. **删帖不扫收件箱**：删帖只改 `posts.status=2` 并将 `post:meta:{post_id}` 置为 60s 删除墓碑，读链路补水时自然滤除。

### 链路 B：刷 Feed 合并拉取与并行补水（读路径）

```mermaid
sequenceDiagram
    autonumber
    actor U as 读者客户端
    participant BFF as Feed BFF
    participant Feed as Feed Service
    participant R as Redis Cluster
    participant Post as Post Service
    participant User as User Service
    participant Cnt as Counter Service

    U->>BFF: GET /v1/feed?cursor=xxx&limit=20
    BFF->>Feed: RPC GetTimeline(uid, cursor, limit=20)
    Feed->>R: Pipeline: ZREVRANGEBYSCORE feed:inbox:{uid} + SMEMBERS rel:celebs:{uid} + SET active:u:{uid} EX 604800

    rect rgba(34, 197, 94, 0.12)
        Note over Feed,R: 推拉结合：拉取关注大 V Outbox 并多路归并
        Feed->>R: Pipeline ZREVRANGEBYSCORE feed:outbox:{celeb_i} (截断近期活跃 Top 50 大 V)
        Feed->>Feed: K 路归并 + 按 post_id 去重 + 截断 20 条 + 生成 next_cursor
    end
    Feed-->>BFF: [post_id_1 .. post_id_20] + next_cursor

    rect rgba(59, 130, 246, 0.12)
        Note over BFF,Cnt: BFF 并行扇出补水 (errgroup / mr.Finish，独立子超时)
        par 并行批量装配
            BFF->>Post: MGetPosts(post_ids) [Local LRU -> Redis MGET -> Singleflight DB]
        and
            BFF->>User: MGetUsers(author_ids) [Redis MGET -> Singleflight DB]
        and
            BFF->>Cnt: MGetCounts & MCheckLiked(uid, post_ids) [Pipeline HMGET/SMISMEMBER]
        end
    end

    BFF->>BFF: 过滤已删帖 + 组装 FeedItem (弱依赖超时降级兜底)
    BFF-->>U: 200 JSON (items + next_cursor)
```

---

## 3.4 数据模型与存储设计

### 核心 MySQL DDL（按查询维度分片）

```sql
-- 1. 动态主表：按 post_id 分片；另维护个人主页时间线索引
CREATE TABLE posts (
    post_id       BIGINT UNSIGNED NOT NULL COMMENT 'Snowflake 全局唯一 ID',
    author_id     BIGINT UNSIGNED NOT NULL,
    idem_key      VARCHAR(64)     NOT NULL COMMENT '客户端幂等键',
    req_hash      CHAR(32)        NOT NULL COMMENT '请求体摘要，防同键异参',
    content       TEXT            NOT NULL,
    media_json    JSON            NULL,
    status        TINYINT         NOT NULL DEFAULT 1 COMMENT '1=正常 2=已删 3=屏蔽',
    created_at_ms BIGINT          NOT NULL COMMENT '毫秒发布时间，作为 ZSet Score',
    PRIMARY KEY (post_id),
    UNIQUE KEY uk_author_idem (author_id, idem_key),
    KEY idx_author_ctime (author_id, created_at_ms DESC, post_id DESC)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- 2. 关注关系表：双表冗余（user_followings 按 user_id 分片查关注；user_followers 按 target_id 分片查粉丝）
CREATE TABLE user_followings (
    user_id       BIGINT UNSIGNED NOT NULL,
    target_id     BIGINT UNSIGNED NOT NULL,
    target_celeb  TINYINT         NOT NULL DEFAULT 0 COMMENT '1=大V(粉丝>=5000)',
    created_at    TIMESTAMP       NOT NULL DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (user_id, target_id),
    KEY idx_user_celeb (user_id, target_celeb)
) ENGINE=InnoDB;

-- 3. 点赞明细表：严格按 user_id 哈希分片，把大 V 单帖写热点打散到全部分片
CREATE TABLE post_likes (
    user_id       BIGINT UNSIGNED NOT NULL,
    post_id       BIGINT UNSIGNED NOT NULL,
    status        TINYINT         NOT NULL DEFAULT 1 COMMENT '1=已赞 0=取消',
    updated_at    TIMESTAMP       NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
    PRIMARY KEY (user_id, post_id),
    KEY idx_post_updated (post_id, updated_at)
) ENGINE=InnoDB;

-- 4. 计数汇总表：按 post_id 分片，仅由 Counter Aggregator 批量低频更新
CREATE TABLE post_counters (
    post_id       BIGINT UNSIGNED NOT NULL,
    like_count    BIGINT          NOT NULL DEFAULT 0,
    comment_count BIGINT          NOT NULL DEFAULT 0,
    view_count    BIGINT          NOT NULL DEFAULT 0,
    updated_at    TIMESTAMP       NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
    PRIMARY KEY (post_id)
) ENGINE=InnoDB;
```

### Redis Key 与 MQ Topic 设计

| Redis Key 模式 | 结构 | Value / Score 设计 | TTL 策略 | 用途与容量控制 |
|---|---|---|---|---|
| `feed:inbox:{uid}` | ZSet | `score=created_at_ms`, `member=post_id` | 7 天（读时续期） | 活跃粉丝收件箱，写入后 `ZREMRANGEBYRANK 0 -501` 锁死上限 500 条 |
| `feed:outbox:{uid}` | ZSet | `score=created_at_ms`, `member=post_id` | 30 天（大 V 常驻） | 发件箱（大 V 读扩散源 + 个人主页），上限 1,000 条 |
| `rel:celebs:{uid}` | Set | `member=celeb_uid` | 24h + rand(0,300s) | 当前用户关注的大 V 集合 |
| `active:u:{uid}` | String | `"1"` | 7 天 | 活跃标记；无此 Key 的冷用户跳过写扩散 |
| `post:meta:{post_id}` | String | Protobuf 帖子正文与状态 | 1h + rand(0,300s) | 正文缓存；删帖写 60s 墓碑占位防穿透 |
| `cnt:post:{post_id}` | Hash | `like` / `comment` / `view` | 整 Key 7 天 + 抖动（Redis >= 7.4 可用 `HEXPIRE`） | 实时计数，写走 `HINCRBY`，读走 Pipeline `HMGET` |
| `like:u:{uid}` | Set | `member=post_id`（热窗口） | 24h + rand(0,300s) | 本人点赞态快查，冷数据回源按 `user_id` 分片的 `post_likes` |

| MQ Topic | Partition Key | 消费者组 | 核心语义 |
|---|---|---|---|
| `post.created` | `author_id` | `cg-feed-fanout` | 同作者发帖保序；Worker 限速批量 Pipeline 写收件箱 |
| `counter.delta` | `post_id` | `cg-counter-agg` | **关键**：同 `post_id` 路由到同一聚合 Worker 内存桶，最大化合并比 |
| `relation.changed` | `user_id` | `cg-rel-sync` | 维护 `rel:celebs:{uid}` 与大 V 身份切换时的索引迁移 |

---

## 3.5 核心难点工程拆解

### 难点 1：推拉结合（Hybrid Fan-out）算账与冷用户回填

- **纯写扩散不可行**：500 万粉丝大 V 发 1 帖触发 500 万次 `ZADD`，即便 Pipeline 每批 200 条也需 25,000 次 RTT，耗时数十秒并打满 Redis 写带宽。
- **纯读扩散不可行**：用户均关注 150 人，100k QPS 读 Feed 会放大为 1,500 万次 Redis 读操作，尾延迟崩盘。
- **阈值与内存精确算账**：
  - 设定大 V 阈值 `5,000` 粉丝；普通博主仅推**近 7 日活跃粉丝**（约占 20%–30%，即单帖最多扇出约 1,500 次 `ZADD`，< 20ms 完成）。
  - ZSet 每条约占 100 字节：全量 1 亿用户 x 1,000 条需约 10 TB Redis 内存；仅保留 **2,000 万活跃用户 x 500 条**，总内存压至约 **1 TB**（32 分片集群单分片 ~32 GB，节省 90% 成本）。
  - **冷用户回填**：7 天未登录的用户 Inbox 过期释放；重登发现 Inbox 为空时，Feed Service 同步拉取其关注列表中最近发过帖的 Top 100 博主 Outbox 归并首屏 20 条立刻返回，同时异步回填最近 200 条到 `feed:inbox:{uid}`。

### 难点 2：游标分页（避开 ZSet 53-bit 精度坑）与多层补水

- **为什么禁用 `LIMIT OFFSET`？** 深分页 `LIMIT 10000, 20` 扫描并丢弃前 10,000 行，延迟线性恶化；且头部持续插新帖会导致偏移量漂移，翻页出现重复帖或漏帖。
- **ZSet Score 53-bit 精度陷阱**：Redis ZSet `score` 是 IEEE 754 `float64`，仅能精确表示 53 bit 整数（约 `9 x 10^15`）。**严禁将 64-bit Snowflake `post_id` 直接作 score**，低 11 bit 会被舍入导致同毫秒内多帖冲突丢数据。正确做法是以 `created_at_ms`（41 bit）作 score，游标编码 `base64(last_ts_ms + ":" + last_post_id)`，查询 `ZREVRANGEBYSCORE key last_ts_ms -inf LIMIT 0 (limit + buffer)` 后在内存中按 `(ts_ms, post_id)` 严格小于游标过滤截断。
- **大 V 热帖防击穿（Local Cache + 脱离取消的 Singleflight）**：热帖在 Post Service 加一层进程内 LRU/TinyLFU 缓存（TTL 15–30s + 随机抖动），拦下 95% 以上热点读；Redis Miss 回源 MySQL 必须套 Singleflight，并脱离首个调用方 cancel 信号、严禁缓存 DB 报错：

```go
func (s *PostSvc) loadPostSingleflight(ctx context.Context, postID int64) (*Post, error) {
    v, err, _ := s.sf.Do(strconv.FormatInt(postID, 10), func() (any, error) {
        // 脱离首个调用方取消，避免单客户端断连拖死同进程所有等待协程
        dbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 300*time.Millisecond)
        defer cancel()

        post, err := s.dao.GetByID(dbCtx, postID)
        if errors.Is(err, ErrNotFound) {
            _ = s.rdb.Set(dbCtx, postMetaKey(postID), deletedTombstone, 60*time.Second).Err()
            return nil, ErrNotFound
        }
        if err != nil {
            return nil, err // DB 报错绝不写空值占位
        }
        ttl := time.Hour + time.Duration(rand.Intn(300))*time.Second
        _ = s.rdb.Set(dbCtx, postMetaKey(postID), marshalPost(post), ttl).Err()
        return post, nil
    })
    if err != nil {
        return nil, err
    }
    return v.(*Post), nil
}
```

### 难点 3：高并发计数（消除行锁争用 + MQ 窗口聚合）

直接 `UPDATE posts SET like_count = like_count + 1 WHERE post_id = ?` 会让单条热帖的所有并发事务串行抢夺同一行 InnoDB X 锁，瞬间打爆连接池。生产拆解为四步闭环：

1. **防重明细按 `user_id` 分片**：写入 `post_likes (user_id, post_id, status)`，单用户并发极低，天然把大 V 单帖热点打散到所有 MySQL 分片。仅当状态真实翻转（`0 -> 1` 产 `+1`，`1 -> 0` 产 `-1`，重复请求产 `0`）才继续触发计数变更。
2. **Redis `HINCRBY` 实时展示（防残缺脏计数）**：仅当 `cnt:post:{post_id}` 已存在时才原地增减，未预热则跳过并等下次读回源 DB 重建，避免造出仅含 `+1` 的假计数：

```lua
-- KEYS[1]=cnt:post:{post_id}, ARGV[1]="like", ARGV[2]=delta(1 or -1)
if redis.call("EXISTS", KEYS[1]) == 1 then
    return redis.call("HINCRBY", KEYS[1], ARGV[1], tonumber(ARGV[2]))
end
return -1
```

3. **MQ 聚合缓冲批量刷库**：发 `counter.delta`（按 `post_id` 分区）。`Counter Aggregator` 在内存按 `post_id` 累加增量，每 **2s** 或满 **500 条** 执行一次合并写：`INSERT INTO post_counters (post_id, like_count) VALUES ... ON DUPLICATE KEY UPDATE like_count = GREATEST(0, like_count + VALUES(like_count))`，将单帖 5,000 QPS 行锁写压成 2 秒 1 次批量写，落库成功后再 Commit Offset。
4. **定时校准**：离线任务按小时比对近期活跃 `post_id` 的 `post_likes` 聚合值与 `post_counters`，消除极端切换或崩溃带来的微小漂移。

---

## 3.6 故障演练与稳定性兜底

| 故障场景 | 直接影响 | 架构兜底与自愈策略 |
|---|---|---|
| **Redis Cluster 单分片宕机 / 热 Key 打满** | 对应分片 Inbox / PostCache / Counter 超时 | 1) Post Service 本地缓存抗住 95% 热帖读；2) 单个大 V Outbox 超时局部忽略，不整页报错；3) 计数读熔断降级隐藏或展示缓存旧值，保核心正文 |
| **大 V 爆款（10 万粉丝瞬时刷屏 + 点赞）** | 单 `post_id` 读写流量瞬间暴涨 100 倍 | 1) 读走进程内本地缓存 + 多副本热 Key（`post:meta:{id}:{0..N}` 随机读）；2) `post_likes` 按 `user_id` 分片无行锁；3) Counter Aggregator 内存窗口吸峰 |
| **Kafka `post.created` 消费积压** | 普通博主发帖后粉丝超过 2s 仍未看到 | 1) 同步写发件箱保本人立即可见；2) Fan-out Worker 设固定 Worker 池背压 + 弹性扩容，积压恢复时优先消费近 1 小时新帖 |
| **Counter / User 下游 RPC 尾延迟抖动** | BFF 补水链整体超时，突破 P99 <= 120ms | BFF 为弱依赖（计数/勋章/标签）设 30ms 独立子超时并允许部分失败降级，返回正文与基础作者信息（参见 [第 5 章](../05-resilience.md)） |
| **恶意遍历深分页或随机 `post_id` 穿透** | 大量回源打满 DB 连接池 | 1) 游标分页限制最大回溯深度（如近 7 天或 500 条）；2) 网关按 UID/IP 限流；3) 不存在的 `post_id` 写 60s 空值墓碑 |

---

## 3.7 CloudWeGo / go-zero 落地要点与思考题

| 能力点 | CloudWeGo（Hertz + Kitex）落地 | go-zero（rest + zRPC）落地 |
|---|---|---|
| **BFF 并行补水** | `golang.org/x/sync/errgroup` 并发调 `MGetPosts` / `MGetUsers` / `MGetCounts`；弱依赖分支捕获错误降级，不取消主 `errgroup` | `core/mr.Finish` 或 `mr.MapReduce` 并行编排；弱依赖在闭包内吞错并回填默认计数/头像 |
| **批量接口与热缓存** | Kitex 定义批量 RPC `MGetPosts(repeated int64 ids)`（单次限 50–100 个），借 FastPB/Frugal 压低序列化 CPU；叠加 Ristretto 本地缓存 | zRPC 批量接口 + `core/collection.Cache` 进程内热帖缓存 + `core/syncx.SingleFlight` 合并回源 |
| **超时与 Deadline 传递** | **注意**：Kitex 非流式 TTHeader 默认关闭超时传递且 `RPCTimeout` 默认为 0，必须显式配置 `client.WithRPCTimeout` 并开启 TTHeader timeout propagation | zRPC 基于标准 gRPC 默认透传 `grpc-timeout`，BFF 设总预算（120ms），弱依赖子调用显式用 `context.WithTimeout` 收紧 |
| **重试与服务发现** | 仅对幂等批量读开 Backup Request 或最多重试 1 次（共 2 次尝试）+ <= 10% 重试预算；K8s 内长连接 RPC 走 Headless Service + Endpoints/EndpointSlices（禁用 L4 ClusterIP），或用 [etcd](../../go-ecosystem.md) | 默认开启 BBR 自适应降载 + SRE 熔断；`k8s://` 指向 Headless Service 实现客户端负载均衡 |
| **可观测性** | 接入 [OpenTelemetry](../../go-ecosystem.md) + [Prometheus](../../go-ecosystem.md)，重点监控扇出耗时、归并大 V 数、各补水分支 P99 与本地缓存命中率 | 同左，额外观测 `Counter Aggregator` 批合并比率与 [Kafka](../../go-ecosystem.md) 消费组 Lag |

**自测思考题**：
1. 某博主粉丝数从 4,999 涨到 5,001 升级为大 V 时，粉丝侧如何无缝从“收件箱读取”切到“归并其发件箱”，做到既不漏帖也不重复展示？
2. 针对关注了 500 个大 V 的极端用户，读链路一次拉 500 个 Outbox 会拉爆 P99。除了硬截断 Top 50，还有哪些工程手段控制读扇出（提示：按大 V 近期发帖活跃度建热集、对极重度用户转异步小聚合）？
3. 用户刚点完赞，由于 `cnt:post:{post_id}` 恰好缓存未命中被 Lua 跳过、而 MQ 聚合 2 秒后才刷库，用户立即刷新看到“红心已亮但点赞数为 0”。如何在读补水层用极低成本消除这个体验违和？

---
[← 上一场景：订单支付与资金对账](./02-order-payment.md) | [场景目录](./README.md) | [下一场景：IM 与音视频通话（LiveKit RTC） →](./04-im-rtc.md)
