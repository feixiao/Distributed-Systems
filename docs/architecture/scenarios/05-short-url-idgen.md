# 场景 5：高吞吐短链服务与分布式发号器

> **核心挑战**：在极高读写比（50:1）下提供 `<= 20ms` P99 的 302 跳转体验，同时保证亿级 6–7 位短码全局唯一且不可预测、抗住随机短码恶意穿透，并将 100k QPS 的点击统计彻底旁路出在线数据库。

---

## 5.1 业务目标、量级与 SLA

短链系统表面只有两个接口（`POST /v1/urls` 创建、`GET /{code}` 跳转），却是检验**分布式 ID 生成、极端读优化、防穿透缓存设计、OLAP 旁路管道**的绝佳试金石。

| 维度 | 目标量级 / 指标 | 工程含义与约束 |
|---|---|---|
| **跳转读 QPS** | 日常 20k QPS，峰值 **100k QPS** | 营销短信/大促 Push 瞬间触发单条短链 30k+ QPS 极端热点 |
| **创建写 QPS** | 日常 300 QPS，峰值 **2k QPS** | 读写比约 50:1；存在营销活动批量导入突发写 |
| **存量数据规模** | 活跃 **10 亿条**（单行约 200B，含索引约 200–300GB） | 无法靠单表或全量塞进 Redis 扛住，需按短码分片 + 冷热分层 |
| **短码空间** | **6–7 位 Base62**（`0-9a-zA-Z`） | 62^6 ≈ 568 亿、62^7 ≈ 3.52 万亿；须可逆混淆防顺序遍历 |
| **延迟 SLA** | 跳转 **P99 <= 20ms**；创建 **P99 <= 50ms** | 本地 LRU 命中 `< 2ms`，Redis 命中 `< 8ms`，DB 回源 `< 30ms` |
| **一致性与可用性** | 短码**全局强唯一**；跳转可用性 **>= 99.99%** | 同一短码绝不可碰撞覆盖；点击分析最终一致（秒级可见，过载可丢弃） |

---

## 5.2 架构全景与服务拆分

按照 [第 1 章](../01-theory-to-engineering.md)“无状态计算 + 有状态托管”与 [第 7.3 节](../07-architecture-variants.md)“OLTP 与 OLAP 隔离”的原则，系统拆分为 3 个职责边界极清晰的服务与 1 条异步分析管道：

```mermaid
flowchart TB
    User["终端用户 / 浏览器"]
    Admin["业务方 / 营销系统"]

    subgraph Edge["极薄读数据面 (高频跳转, 独立扩缩)"]
        RGW["redirect-gw (Hertz / rest)\n本地 LRU + Singleflight + 有界 RingBuffer"]
    end

    subgraph Control["写控制面与基础发号面 (Kitex / zRPC)"]
        API["api-gw (鉴权 / 限流 / 幂等头)"]
        ShortSvc["shorturl-svc\n创建 / 封禁 / URL 安全校验"]
        IdGen["idgen-svc\nLeaf-Segment 双 Buffer + Snowflake"]
    end

    subgraph Storage["在线缓存与持久化层"]
        Redis["Redis Cluster\n热短链 KV + 64 分片布隆过滤器"]
        MySQL["MySQL 分片集群\n64 分片 short_url_map + 16 分片幂等表"]
        IdDB["发号专用 MySQL (高可用主从)"]
        Etcd["etcd (Snowflake WorkerID 租约)"]
    end

    subgraph OLAP["异步点击分析管道 (彻底旁路)"]
        Kafka["Kafka (shorturl.click.events)"]
        ETL["Redpanda Connect / Flink\nIP 地域 + UA 解析 + 机器人过滤"]
        CH["ClickHouse\n实时 PV/UV 与租户报表"]
    end

    User -->|"GET /{code} -> 302"| RGW
    RGW -->|"1. 本地 Miss 查 BF & KV"| Redis
    RGW -->|"2. 极少数回源"| MySQL
    RGW -.->|"3. 非阻塞批量上报"| Kafka

    Admin -->|"POST /v1/urls"| API
    API --> ShortSvc
    ShortSvc -->|"NextID(short_url)"| IdGen
    IdGen --> IdDB
    IdGen -.-> Etcd
    ShortSvc --> MySQL
    ShortSvc -->|"预热 KV / 写 BF / 广播失效"| Redis

    Kafka --> ETL --> CH
```

### 为什么这样拆？

1. **`redirect-gw` 与 `shorturl-svc` 物理隔离**：跳转链路每秒 10 万次，只做“解析 code -> 查多级缓存 -> 返回 302 -> 内存投递埋点”四步，**不经过额外 RPC 跳转**，把 CPU 和 GC 压到最低；创建/批量导入/恶意网址检测属于重逻辑写面，隔离部署避免写突发拖垮跳转 SLA。
2. **`idgen-svc` 独立成通用发号底座**：同一套服务用 `biz_tag` 区分业务，同时对内提供 **Leaf-Segment（短链 6–7 位紧凑号段）** 与 **Snowflake（订单/日志 64-bit 趋势递增 ID）**，避免各业务线各自维护容易撞号的发号逻辑。
3. **点击统计彻底旁路**：100k QPS 的点击如果直接 `UPDATE short_url_map SET clicks = clicks + 1`，单条热点短链的行锁争用会瞬间把 MySQL 打死；改走本地 Ring Buffer 批量进 Kafka，再经 ETL 落 ClickHouse，在线库完全零分析压力。

---

## 5.3 核心链路全景走查

### 路径一：创建短链与发号链路（写路径）

```mermaid
sequenceDiagram
    autonumber
    actor C as 业务调用方
    participant GW as api-gw
    participant Svc as shorturl-svc
    participant ID as idgen-svc
    participant IdDB as 发号 MySQL
    participant DB as MySQL 分片集群
    participant R as Redis Cluster

    C->>GW: POST /v1/urls (Idempotency-Key=k1, long_url, expire_at)
    GW->>Svc: RPC CreateShortURL(tenant_id, k1, long_url)
    Svc->>Svc: URL 规范化 + 黑名单/SSRF 校验 + 计算 req_hash
    Svc->>DB: 查 short_url_idem (tenant_id, k1)
    alt 幂等命中
        DB-->>Svc: 返回已有 short_code (校验 req_hash 一致，否则 409)
        Svc-->>GW: 返回原短链
        GW-->>C: 200 OK
    else 新建请求
        Svc->>ID: RPC NextID(biz_tag="short_url")
        rect rgba(59, 130, 246, 0.12)
            Note over ID,IdDB: 内存双 Buffer 原子自增 (< 0.1ms)
            ID->>ID: curBuf.atomicAdd(1)
            opt 消耗达 10% 且 nextBuf 未就绪
                ID-->>IdDB: 异步事务 UPDATE id_leaf_alloc SET max_id = max_id + step
            end
        end
        ID-->>Svc: 返回紧凑 ID (如 10048291)
        Svc->>Svc: 42-bit Feistel 可逆混淆 + Base62 编码 -> 7 位 short_code
        Svc->>DB: 1. INSERT short_url_idem_{shard(tenant)} (PENDING, 唯一键抢占)
        Svc->>DB: 2. INSERT short_url_map_{shard(code)} (PK short_code 兜底)
        Svc->>DB: 3. UPDATE short_url_idem SET state=DONE
        Svc->>R: BF.ADD 对应分片布隆过滤器 + SET su:u:{code} (TTL 24h+rand)
        Svc-->>GW: 返回 https://s.example.com/{code}
        GW-->>C: 200 OK
    end
```

### 路径二：极速 302 跳转与异步埋点链路（读路径）

```mermaid
sequenceDiagram
    autonumber
    actor U as 用户浏览器
    participant RGW as redirect-gw
    participant LRU as 进程内 LRU
    participant R as Redis Cluster
    participant SF as Singleflight
    participant DB as MySQL 分片集群
    participant K as Kafka / ClickHouse

    U->>RGW: GET /7xK9m2Q
    RGW->>RGW: 合法性校验 (仅允许 6-7 位 Base62，否则直接 404)
    RGW->>LRU: Get("7xK9m2Q")
    alt 本地 LRU 命中 (极热短链 < 2ms)
        LRU-->>RGW: TargetURL (校验未过期/未封禁)
    else 本地未命中
        RGW->>R: Pipeline: BF.EXISTS(shard) + GET su:u:7xK9m2Q
        alt Redis KV 命中
            R-->>RGW: TargetURL 或空值占位符 ("")
        else BF 判定不存在
            R-->>RGW: BF=false -> 直接拦截返回 404 (不穿库)
        else KV Miss 且 BF=true (回源)
            RGW->>SF: Do("7xK9m2Q") 合并同进程并发回源
            Note over SF: context.WithoutCancel + 500ms 独立超时
            SF->>DB: SELECT long_url, status, redirect_type, expire_at FROM short_url_map_{shard}
            DB-->>SF: Row 或 sql.ErrNoRows
            SF->>R: 命中写 TTL 24h+rand；ErrNoRows 写空值 30s+rand；DB 报错绝不写缓存
            SF-->>RGW: 广播结果 (热点阈值达标时回填本地 LRU)
        end
    end
    RGW-->>U: HTTP 302 Found (Location: long_url, Cache-Control: private, no-store)
    rect rgba(34, 197, 94, 0.12)
        Note over RGW,K: 完全非阻塞异步旁路
        RGW->>RGW: 非阻塞入队有界 ringCh (满则 drop++ 告警)
        RGW-->>K: 后台协程按批 (500条/200ms) LZ4 压缩写入 Kafka
    end
```

### 两条链路必须守住的 4 个不变量

1. **短码单射唯一**：号段发号器产出全局单调唯一整数，经双射可逆混淆后编码为 Base62，数学上不存在碰撞；数据库 `PRIMARY KEY (short_code)` 作为最后一道硬防线。
2. **跨分片幂等不产生重复短链**：由于映射表按 `short_code` 分片而幂等表按 `tenant_id` 分片，创建时先以 `state=PENDING` 抢占 `short_url_idem(tenant_id, idem_key)` 唯一约束（记录 `req_hash` 与预分配好的 `short_code`），再写 `short_url_map_{shard(code)}` 并回填幂等表为 `DONE`；并发重试时同一 `idem_key` 只会收敛到同一个 `short_code`，摘要不一致直接返回 409。
3. **回源严格防穿透与防级联取消**：先做格式正则拦截与布隆过滤器过滤；Singleflight 回源必须剥离首个客户端的 cancel 信号（防慢客户端断开拖死所有共享协程），且 DB 超时/报错绝对不能写入空值占位。
4. **统计永不阻塞跳转**：哪怕 Kafka 整集群不可用，302 跳转延迟和成功率也必须纹丝不动，靠有界通道丢弃保主链路。

---

## 5.4 数据模型与存储设计

### 核心 SQL DDL（MySQL 8.0 + ClickHouse）

```sql
-- 1. 短链映射表：按 crc32(short_code) % 64 拆 8 库 x 8 表（单表约 1,560 万行，约 4GB）
CREATE TABLE short_url_map_00 (
  short_code    VARCHAR(10)      NOT NULL COMMENT '6-7位 Base62 短码（主键即聚簇索引）',
  seq_id        BIGINT UNSIGNED  NOT NULL COMMENT '原始号段 ID，便于审计与反查',
  tenant_id     BIGINT UNSIGNED  NOT NULL COMMENT '租户/业务方 ID',
  long_url      VARCHAR(2048)    NOT NULL COMMENT '目标长链接',
  status        TINYINT          NOT NULL DEFAULT 1 COMMENT '1=正常 2=风控封禁 3=已过期归档',
  redirect_type SMALLINT         NOT NULL DEFAULT 302 COMMENT '302(默认) / 301',
  expire_at     BIGINT           NOT NULL DEFAULT 0 COMMENT '过期 Unix 秒，0 表示永久',
  created_at    TIMESTAMP        NOT NULL DEFAULT CURRENT_TIMESTAMP,
  updated_at    TIMESTAMP        NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  PRIMARY KEY (short_code),
  KEY idx_expire_status (expire_at, status)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
-- 注意：必须使用 utf8mb4_bin 区分大小写，否则 'aB3x9K' 与 'ab3x9k' 会冲突！

-- 2. 租户创建幂等表：按 tenant_id % 16 分表，隔离作用域防跨租户冲突
CREATE TABLE short_url_idem_00 (
  tenant_id     BIGINT UNSIGNED  NOT NULL,
  idem_key      VARCHAR(64)      NOT NULL,
  req_hash      CHAR(64)         NOT NULL COMMENT 'SHA-256(long_url|redirect_type|expire_at)',
  short_code    VARCHAR(10)      NOT NULL COMMENT '预分配的唯一短码',
  state         TINYINT          NOT NULL DEFAULT 0 COMMENT '0=PENDING 1=DONE',
  created_at    TIMESTAMP        NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (tenant_id, idem_key),
  KEY idx_created_at (created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- 3. 分布式号段表（独立高可用发号库，半同步复制）
CREATE TABLE id_leaf_alloc (
  biz_tag       VARCHAR(64)      NOT NULL COMMENT '业务标识，如 short_url',
  max_id        BIGINT UNSIGNED  NOT NULL DEFAULT 100000 COMMENT '当前已分配最大号',
  step          INT UNSIGNED     NOT NULL DEFAULT 10000 COMMENT '单次拉取步长',
  updated_at    TIMESTAMP        NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  PRIMARY KEY (biz_tag)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- 4. ClickHouse 点击明细表（OLAP 分析库，TTL 自动保留 180 天）
CREATE TABLE short_url_clicks (
  event_time    DateTime,
  short_code    LowCardinality(String),
  tenant_id     UInt64,
  ip_country    LowCardinality(String),
  ip_province   LowCardinality(String),
  device_type   LowCardinality(String),
  referer_host  String,
  visitor_hash  UInt64 COMMENT 'UA+IP 脱敏哈希，用于估算 UV (uniqHLL12)'
) ENGINE = MergeTree()
PARTITION BY toYYYYMM(event_time)
ORDER BY (tenant_id, short_code, event_time)
TTL event_time + INTERVAL 180 DAY;
```

> **高危细节**：MySQL 默认排序规则 `utf8mb4_0900_ai_ci` **不区分大小写**，Base62 短码如果忘了显式指定 `COLLATE utf8mb4_bin`，`Ab1234` 和 `ab1234` 会直接触发主键冲突甚至查错目标链接。

### Redis Key 与本地缓存设计

| Key / 结构 | 数据类型 | Value 格式 | TTL 策略 | 设计目的与内存估算 |
|---|---|---|---|---|
| `su:u:{code}` | String | 紧凑编码：`status\|type\|expire\|long_url` | `24h + rand(0, 2h)`；不存在空占位 `""` 为 `30s + rand(0, 10s)` | 仅缓存热数据（约 1 亿条活跃短链 ≈ 25GB）；随机抖动防雪崩 |
| `su:bf:{00..63}` | RedisBloom (`BF`) | 按 `crc32(code)%64` 分 64 个子过滤器 | 持久化 RDB/AOF，定期按冷归档重建 | 10 亿容量、1% 误判率共约 1.2GB，拆 64 片后单 Key 仅约 19MB，避开单分片热点与大 Key |
| `su:idem:{tid}:{k}` | String | `req_hash\|short_code` | `24h` | 幂等快路径缓存，真源仍在 `short_url_idem` 表 |
| 进程内 TinyLFU/LRU | Go 内存 | `short_code -> TargetEntry` | `30s–60s`（容量 20 万条 ≈ 40MB） | 扛住单条 30k+ QPS 营销爆款，彻底避免打爆 Redis Cluster 单槽位 |

### MQ Topic 设计

| Topic | Partition Key | 副本 / 保留 | 消费组与用途 |
|---|---|---|---|
| `shorturl.click.events` | 常规用 `short_code`；超高热短链加盐 `short_code#rand(0,7)` 防单分区倾斜 | 3 副本，保留 24h，`acks=1`，LZ4 压缩 | Redpanda Connect / Flink 消费清洗后批量写入 ClickHouse |
| `shorturl.invalidate.events` | `short_code` | 3 副本，保留 1h（或轻量 Redis Pub/Sub） | 每个 `redirect-gw` 实例独立消费，秒级驱逐本地 LRU 中被封禁/修改的短链 |

---

## 5.5 核心难点工程拆解

### 难点 1：分布式发号器选型（Snowflake vs Leaf-Segment vs Hash 重试）

短链系统的心脏是**全局唯一 ID 生成**。三种主流方案在工程上差异极大：

| 方案 | 输出长度（Base62） | 单节点吞吐 | 核心瓶颈 / 风险 | 适用场景 |
|---|---|---|---|---|
| **Snowflake (64-bit)** | **约 11 位**（偏长） | 409.6 万/秒 | 依赖物理时钟，**时钟回拨**可致重复 ID；需管理 10-bit WorkerID | 订单号、IM 消息 ID、TraceID（需趋势递增且不敏感长度） |
| **Leaf-Segment 双 Buffer** | **6–7 位**（极紧凑） | 百万级/秒（内存自增） | 连续递增暴露业务量（需加可逆混淆）；切槽依赖 DB 短暂可用 | **短链首选**、优惠券码、紧凑业务主键 |
| **MurmurHash + BF 重试** | 6 位（32-bit 上限 42.9 亿） | 受制于 DB 冲突校验 | 存量过亿后生日悖论碰撞激增；冲突拼盐重算放大 DB 读；不支持独立统计多租户同长链 | 千万级以下、强要求同长链永远映射同一短码的小型场景 |

#### A. Snowflake 落地细节：WorkerID 租约与时钟回拨分级

Snowflake 典型 64-bit 位布局：`1 bit 符号位(0) + 41 bit 毫秒时间戳(可用约 69 年) + 10 bit WorkerID(1024 节点) + 12 bit 毫秒内序列号(4096/ms)`。

- **WorkerID 分配**：绝不靠人工写配置文件或取 IP 后 10 位（容器网段极易撞号）。启动时通过 **etcd 租约（Lease，如 30s TTL + 自动 KeepAlive）** 在 `/idgen/workers/{0..1023}` 事务抢占空闲槽位（`CreateRevision == 0`），宕机后租约到期自动释放（呼应 [第 1 章](../01-theory-to-engineering.md) Lease 模型；强一致租约必须用 etcd，不可用异步复制的 Redis 锁替代）。
- **时钟回拨（NTP 步进 / 宿主机漂移）三级策略**：
  1. **微小回拨（`<= 5ms`）**：自旋等待物理时钟追平 `lastTimestamp` 后继续发号；
  2. **中度回拨（`5ms < delta <= 500ms`）**：切换到进程启动时在 etcd 预申请的**备用 WorkerID**（或保留最近数秒各毫秒的序列号水位继续递增），立刻触发告警；
  3. **严重回拨（`> 500ms`）**：拒绝发号、主动摘除自身服务注册并 P1 告警，绝不冒风险吐出重复 ID。

#### B. 短链主选：Leaf-Segment 双 Buffer + 可逆混淆

`idgen-svc` 每次通过单条原子 SQL 申请 `step = 10,000` 个号段放进内存；写峰值 2k QPS 下，DB 仅承受 `0.2 QPS`，几乎零压力。当当前 Buffer 消耗达到 10%（已用 1,000 个）时，后台 Goroutine 异步预加载下一个 Buffer：

```go
type Segment struct {
	min int64        // 当前号段起始值
	max int64        // 当前号段上界（不含）
	cur atomic.Int64 // 下一个待分配值（初始化为 min）
}

type SegmentBuffer struct {
	mu          sync.RWMutex
	segs        [2]*Segment
	curIdx      int
	nextReady   bool
	loading     atomic.Bool
	bizTag      string
	fetchFromDB func(ctx context.Context, tag string) (*Segment, error)
}

func (b *SegmentBuffer) NextID() (int64, error) {
	for {
		b.mu.RLock()
		seg := b.segs[b.curIdx]
		val := seg.cur.Add(1) - 1
		remain := seg.max - val
		needPrefetch := !b.nextReady && remain <= (seg.max-seg.min)*9/10
		b.mu.RUnlock()

		if needPrefetch && b.loading.CompareAndSwap(false, true) {
			go b.asyncLoadNext() // 后台异步事务 UPDATE max_id = max_id + step
		}
		if val < seg.max {
			return val, nil
		}
		if err := b.switchOrWait(); err != nil { // 当前槽耗尽，写锁切到 Next Buffer
			return 0, err
		}
	}
}
```

- **防猜测混淆（Bijective Obfuscation）**：直接把自增 ID（`100001`, `100002`）转 Base62 会暴露业务量且易被爬虫顺序扫全库。在编码前做一次**严格双射置换**（如 42-bit 4 轮 Feistel 网络，或模 `62^7` 的仿射映射 `y = (id * P + C) mod 62^7`，其中 `P` 与 `62^7` 互质），保证输入输出 **1-to-1 绝无碰撞**、输出恒定 7 位、外部完全看不出递增规律。

### 难点 2：301 vs 302 权衡与多级缓存防穿透/击穿

- **为什么业务默认 302 而不是 301？**
  - **301（永久重定向）**：浏览器和运营商代理会长期强缓存映射，二次点击不再经过 `redirect-gw`——虽然省了带宽，但**点击量统计完全失真**，更致命的是**一旦短链指向涉诈/钓鱼页需要紧急封禁，已缓存 301 的用户依然会直接跳转中招**。
  - **302（临时重定向）**：配合 `Cache-Control: private, no-store`，每次访问均经过 `redirect-gw`，可实时统计点击、按地域/设备动态路由、秒级封禁；100k QPS 读压力由“本地 LRU + Redis Cluster”消化，单机 Hertz/rest 可轻松支撑 30k+ QPS，硬件成本极低。仅对静态不变且无需统计的内部文件链接按需开放 301。
- **防穿透与击穿组合拳**：
  - 请求入口先拦截非 6–7 位 Base62 字符；再通过 Redis 64 分片布隆过滤器拦截 99% 不存在的随机短码（布隆过滤器不支持安全删除，冷归档清理过期短链后，每周在低峰通过离线任务构建新版本过滤器并灰度切换）。
  - 回源 MySQL 严格套用 [第 4.1 节](../04-request-walkthrough.md) 的 **Singleflight**：`context.WithoutCancel(ctx)` 剥离调用方取消信号并设置 `500ms` 独立 DB 超时；`sql.ErrNoRows` 写 `30s + rand(0,10s)` 空值占位；网络超时或 DB 报错绝不写缓存。

### 难点 3：302 主链路非阻塞埋点与有界背压

302 跳转必须在几毫秒内返回，点击事件绝不能同步等 Kafka Broker 落盘：

```go
// redirect-gw 进程内异步埋点上报器：有界队列 + 批量压缩 + 平滑排空
type ClickReporter struct {
	ch       chan ClickEvent // 固定容量，如 65536
	producer KafkaBatchProducer
	dropped  prometheus.Counter
}

func (r *ClickReporter) Emit(ev ClickEvent) {
	select {
	case r.ch <- ev:
	default:
		// 队列满时立刻丢弃并打点告警，绝不阻塞 302 跳转 Goroutine
		r.dropped.Inc()
	}
}
```

后台固定 4–8 个 Worker 协程攒批（每满 500 条或每 200ms 触发一次）LZ4 压缩发往 Kafka `shorturl.click.events`，消费端由 **Redpanda Connect（原 Benthos）** 或 Flink 完成 GeoIP/UA 解析，按 10,000 行/批写入 ClickHouse，避免 ClickHouse 产生过多小 Parts 导致 `Too many parts` 异常。

---

## 5.6 故障演练与稳定性兜底

| 故障场景 | 直接影响 | 架构兜底与自愈策略 |
|---|---|---|
| **恶意爬虫暴力遍历随机 7 位短码** | 大量不存在短码打穿 Redis，MySQL 读 QPS 飙升 | 入口正则 + 单 IP 限流；64 分片布隆过滤器拦截 99% 假码；1% 误判回源后写 `30s` 空值占位；极端攻击时动态开启“仅放行缓存/BF 命中，回源限流”降级开关 |
| **头部营销短链突发 50k QPS 单点热点** | Redis Cluster 单个 Hash Slot 网卡与 CPU 打满 | `redirect-gw` 进程内 TinyLFU/LRU 自动接管热点（命中率 > 99%）；写面不缓存热点统计，彻底消除单 Key 争用 |
| **Redis Cluster 某分片 Master 宕机** | 约 1/N 比例的短链缓存不可用，回源流量激增 | 本地 LRU 顶住最热短链；Singleflight 合并每进程对同一短码的并发回源；客户端熔断（SRE 熔断器）防止慢连接拖死协程；MySQL 只读从库承接短时回源 |
| **发号专用 MySQL 主从切换（抖动 30s）** | 新号段拉取短暂失败 | Leaf-Segment 双 Buffer 内存中已缓存 `step=10,000` 个号（峰值 2k QPS 可撑 5s，将 `step` 动态放大至 100,000 可撑 50s），DB 恢复前发号完全无感；超过阈值时告警并快速失败保护写入面 |
| **Snowflake 节点发生 NTP 时钟回拨** | 若继续按当前时间戳发号可能产生重复 ID | `<= 5ms` 等待追平；`5ms–500ms` 切换 etcd 预留的备用 WorkerID 并告警；`> 500ms` 拒发号并主动注销摘流 |
| **Kafka 抖动或 ClickHouse 写入积压** | 点击事件上报阻塞或延迟增大 | `redirect-gw` 有界 `RingBuffer` 满时自动降级丢弃（`dropped` 指标告警），跳转主链路 0 影响；Kafka 24h 磁盘缓冲兜底 ClickHouse 短时维护 |
| **涉诈短链紧急封禁，本地 LRU 仍命中** | 封禁后 30–60s 内仍有少量用户跳转至违规页 | 封禁写库并删 Redis 后，立即向 `shorturl.invalidate.events` 广播短码，所有 `redirect-gw` 实例监听并毫秒级驱逐本地 LRU |

---

## 5.7 CloudWeGo / go-zero 落地要点与思考题

### 框架落地要点对照

- **极薄跳转层（`redirect-gw`）**：
  - **CloudWeGo（Hertz）**：基于自研 `Netpoll` 网络库，处理 100k QPS 短报文 302 跳转时内存分配和上下文切换极低；直接复用 `[]byte` 写 `Location` 头，避开多余字符串拷贝。
  - **go-zero（`rest`）**：默认开启 **BBR 自适应降载**（[第 5.4 节](../05-resilience.md)），在遭遇突发爬虫洪峰时按 CPU 与飞行中请求数自动踩刹车，保住正常跳转的 P99 延迟；内置 `syncx.SingleFlight` 可直接用于回源合并。
- **内部 RPC 与超时传递**：
  - `shorturl-svc` 调 `idgen-svc` 时，**go-zero `zRPC`（gRPC）默认透传 `grpc-timeout`**；**Kitex 非流式 TTHeader 模式默认关闭超时透传且客户端 `RPCTimeout` 默认为 0**，必须显式配置 `WithRPCTimeout` + `TTHeader` MetaHandler 与服务端 `WithEnableContextTimeout(true)`，避免发号 DB 卡死拖垮创建链路。
  - **K8s 服务发现**：Kitex / zRPC 均为长连接 RPC，集群内发现必须走 **K8s Headless Service + Endpoints/EndpointSlices**（严禁 L4 ClusterIP 导致长连接流量全倾斜到单个发号 Pod）。
- **重试与对冲边界**：
  - 跳转回源读属于严格幂等读，Kitex 可配 `BackupRequest`（对冲请求）削减长尾毛刺，并把重试预算压在 `<= 10%`（重试 1 次即总计 2 次尝试）。
  - `idgen-svc` 的 `NextID` 超时后重试会浪费一个已发出但未收到的号（造成微小空洞，不影响唯一性），建议仅在建连失败时自动重试，避免放大发号消耗。
- **平滑下线与埋点排空**：按 [第 5.5 节](../05-resilience.md) 流程，Pod 收到 `preStop` 等待摘流生效，再由 `SIGTERM` 触发 `GracefulStop` 排空在途 302 请求，最后**关闭 `ClickReporter` 通道并将内存缓冲区剩余事件全部 Flush 进 Kafka** 后退出，避免发版丢统计。
- **生态组件查阅**：本文涉及的 etcd、Redis、Kafka、Redpanda Connect（原 Benthos）、ClickHouse、Kitex、go-zero、Prometheus、OpenTelemetry 详见 [`../../go-ecosystem.md`](../../go-ecosystem.md)。

### 思考题

1. 如果你的业务要求“同一个租户对同一个长链接多次创建时，必须返回完全相同的短码（而不是每次新发一个号）”，在现有按 `short_code` 分片的 `short_url_map` 表架构下，你会如何补充存储与缓存设计？如何应对长链接长达 2KB 无法直接建普通索引的问题？
2. Leaf-Segment 双 Buffer 模式下，如果某台 `idgen-svc` 实例刚从 MySQL 拉了 10,000 个号段到内存，只用了 3 个进程就 OOM 崩溃了，剩下的 9,997 个号怎么办？这会对短链业务造成什么影响？
3. 布隆过滤器不支持直接删除元素：当 10 亿存量短链中有 4 亿条已过期归档，布隆过滤器的误判率会如何变化？在不中断 100k QPS 跳转的前提下，应该怎样无损重建布隆过滤器？

---
[← 上一场景：IM 与音视频通话（LiveKit RTC）](./04-im-rtc.md) | [场景目录](./README.md) | [下一场景：长流程编排与 AI Agent 执行平台 →](./06-durable-workflow-ai-agent.md)
