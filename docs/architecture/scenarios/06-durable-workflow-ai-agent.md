# 场景 6：长流程编排与 AI Agent 任务执行平台

> **核心挑战**：将持续数分钟到数天、包含多步 LLM 推理、外部副作用工具与人工审批的长任务从进程内存中剥离，兼顾万级 SSE 实时推流、**100% 崩溃断点续跑、写工具零重复执行与 Token 成本硬控**。

本场景展开 [第 7 章 7.2 节](../07-architecture-variants.md)，解决常规“短平快无状态微服务”无法承接长周期 AI Agent 编排的问题。

## 6.1 业务目标、量级与 SLA

| 维度 | 目标指标 | 架构约束 |
|---|---|---|
| 并发活跃任务 | 50,000（数千运行中 + 数万等审批/定时） | 挂起任务必须**零常驻 Goroutine / 内存占用** |
| 单任务周期 | 30 秒 – 7 天（多轮 LLM + Tool + 审批） | 必然跨服务滚动发版、Pod 驱逐与上游故障 |
| SSE 实时并发 | 10,000+ 连接，首字节 <= 200ms | 推流控制面与执行面解耦，支持断线续传 |
| 提交接口 P99 | <= 150ms（峰值 1,000 QPS） | 接入层只做鉴权、配额与异步派发 |
| 崩溃恢复保障 | 状态恢复率 100%，写工具不重复触发 | 事件溯源重放 + 端到端幂等键 |
| 单任务硬边界 | 最大 30 步、128K Token、审批超时 24h | 防 Agent 死循环烧穿账单 |

**为什么朴素方案必败？**
- **HTTP + `go runAgent()`**：发版/OOM 重启即丢内存上下文；LLM 60s 超时或 429 拖死网关 Goroutine（见 [第 5 章](../05-resilience.md)）；客户端重试会重发前几步已成功的写工具。
- **MySQL 状态表 + Cron 扫表**：分支、重试、审批与补偿让 `if status == 3` 迅速腐化；50,000 活跃任务高频扫表引发锁争用，延迟与吞吐不可兼得。

**破局思路**：**控制面（Go 微服务 + SSE）与持久化执行面（Temporal）分离**——常规框架扛接入与推流，Go 编写的 **Temporal**（见 [`../../go-ecosystem.md`](../../go-ecosystem.md)）接管持久化状态机、定时挂起与崩溃续跑。

## 6.2 架构全景与服务拆分

```mermaid
flowchart TB
    Client["Client (Web / SDK / 审批台)"]
    subgraph CP["平面 1：接入与流式控制面 (无状态)"]
        GW["agent-gw (Hertz / go-zero rest: 鉴权 / SSE / Signal)"]
        RunSvc["run-svc (Kitex / zRPC: 建单 / 配额 / 审批)"]
        MySQL[("MySQL 8.0 (任务 / 审批 / 审计)")]
        GW --> RunSvc --> MySQL
    end
    subgraph Bridge["平面 2：事件流桥接"]
        RStream["Redis Streams / NATS JetStream (sse:stream:{run_id})"]
        GW <-->|"XREAD BLOCK + Last-Event-ID"| RStream
    end
    subgraph EP["平面 3：持久化执行面 (Temporal)"]
        TS["Temporal Server + DB (Event History / Timer)"]
        WF["Workflow Worker (agent-wf-q, 无IO)"]
        LLMW["LLM Worker (agent-llm-q, 流式+心跳)"]
        ToolW["Tool Worker (agent-tool-q, API/沙箱)"]
        TS <--> WF
        TS <--> LLMW
        TS <--> ToolW
    end
    LLMGW["llm-gateway (RPM+TPM限流 / 多模型熔断)"] --> Providers["LLM Providers (主/备)"]
    Tools["外部业务 API / 沙箱 (校验幂等键)"]
    Kafka["Kafka (agent.usage.events)"] --> CH[("ClickHouse (成本账单)")]
    OTel["OpenTelemetry + Prometheus"]
    Client -->|"POST 提交 / 审批"| GW
    Client <-->|"SSE 长连接"| GW
    RunSvc -->|"Start / Signal"| TS
    LLMW --> LLMGW
    LLMW -->|"XADD 分片"| RStream
    ToolW -->|"带 workflow_id:activity_id"| Tools
    ToolW -->|"XADD 步骤事件"| RStream
    LLMW -.-> Kafka
    GW -.-> OTel
    WF -.-> OTel
    LLMW -.-> OTel
```

- **`agent-gw` / `run-svc`**：无状态接入与领域防腐层，不存执行状态；发版时客户端带 `Last-Event-ID` 重连其他 Pod，与执行面彻底解耦。
- **三队列隔离 Worker**：`agent-wf-q` 纯 CPU 重放无阻塞 IO；`agent-llm-q` 按上游配额独立控速；`agent-tool-q` 隔离慢工具与沙箱风险。

## 6.3 核心链路全景走查

### 链路一：任务提交、多步执行、SSE 续传与崩溃恢复

```mermaid
sequenceDiagram
    autonumber
    participant C as "Client"
    participant GW as "agent-gw"
    participant RS as "run-svc + MySQL"
    participant TS as "Temporal Server"
    participant W as "Workers"
    participant S as "Redis Streams"
    participant L as "llm-gateway / Tool"
    C->>GW: POST /v1/runs (Idempotency-Key)
    GW->>RS: CreateRun RPC
    RS->>RS: 配额校验 + INSERT (tenant_id, idem_key, payload_hash)
    RS->>TS: ExecuteWorkflow(WorkflowID=run_id)
    RS-->>GW: 202 {run_id}
    GW-->>C: 返回 run_id
    C->>GW: GET /v1/runs/{run_id}/events (Last-Event-ID)
    GW->>S: XREAD BLOCK 15000 sse:stream:{run_id}
    rect rgba(59, 130, 246, 0.12)
        Note over TS,L: Step 1：LLM 推理（分片聚合推流 + 心跳 + 落盘）
        TS->>W: 派发 CallLLMActivity (agent-llm-q)
        W->>L: Stream ChatCompletion (预扣 RPM+TPM)
        loop 每 80ms 聚合一批 Token
            L-->>W: token delta
            W->>S: XADD sse:stream:{run_id} MAXLEN ~ 2000
            S-->>GW: 唤醒 XREAD
            GW-->>C: SSE {id, type: delta, text}
            W->>TS: RecordActivityHeartbeat
        end
        W-->>TS: ActivityCompleted (写入 Event History)
    end
    rect rgba(34, 197, 94, 0.12)
        Note over TS,L: Step 2：写工具幂等执行 + Worker 崩溃续跑
        TS->>W: 派发 ExecToolActivity (idem_key = run_id:activity_id)
        W->>L: 外部写 API (携带 idem_key)
        L-->>W: 200 OK
        W-->>TS: ActivityCompleted
        Note over W: Workflow Worker Pod OOM 崩溃
        TS->>W: 调度至健康 Worker 重放 Event History（跳过 Step 1/2，不重调）
        TS->>W: 直接推进 Step 3
    end
```

### 链路二：Human-in-the-Loop（人工审批 Signal + 24h 超时）

```mermaid
sequenceDiagram
    autonumber
    participant WF as "Workflow Worker"
    participant TS as "Temporal Server"
    participant RS as "run-svc + MySQL"
    participant S as "Redis Streams"
    participant A as "审批人"
    WF->>RS: Activity 落库 agent_approvals (PENDING, +24h) + XADD 通知
    RS->>S: XADD approval_required
    WF->>TS: Selector 等待 Signal(human_approval) 与 Timer(24h)
    Note over WF,TS: 释放 Worker 内存，零常驻 Goroutine
    rect rgba(59, 130, 246, 0.12)
        Note over A,WF: 分支 A：人工批准
        A->>RS: POST /v1/approvals/{id}/decision (鉴权 + CAS)
        RS->>TS: SignalWorkflow(run_id, "human_approval", decision)
        TS->>WF: 唤醒重放并取消 Timer，继续执行高危工具
    end
    rect rgba(34, 197, 94, 0.12)
        Note over TS,WF: 分支 B：24h 超时未批
        TS->>WF: TimerFired 唤醒，执行超时取消/升级提醒并收口
    end
```

**核心不变量**：① `(tenant_id, idem_key)` 落库生成确定性 `run_id` 再以 `WorkflowID=run_id` 启动 Temporal，防止孤儿双任务；② 只有写入 Event History 的 Activity 结果是状态真源，SSE 分片可随时由快照重建；③ 审批单必须 DB CAS 成功后再发 Signal，防并发重复审批。

## 6.4 数据模型与存储设计

### 1. MySQL 8.0 控制面表结构（与 Temporal 内部库物理隔离）

```sql
CREATE TABLE agent_runs (
    run_id       VARCHAR(36) NOT NULL COMMENT '同时作为 Temporal WorkflowID',
    tenant_id    BIGINT      NOT NULL,
    idem_key     VARCHAR(64) NOT NULL,
    payload_hash CHAR(64)    NOT NULL COMMENT '防同 idem_key 异参复用',
    status       TINYINT     NOT NULL DEFAULT 1 COMMENT '1=RUNNING,2=WAIT_APPROVAL,3=OK,4=FAIL,5=CANCEL,6=TIMEOUT',
    step_count   INT         NOT NULL DEFAULT 0,
    max_steps    INT         NOT NULL DEFAULT 30,
    token_used   INT         NOT NULL DEFAULT 0,
    token_budget INT         NOT NULL DEFAULT 128000,
    created_at   DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
    PRIMARY KEY (run_id),
    UNIQUE KEY uk_tenant_idem (tenant_id, idem_key),
    KEY idx_tenant_status (tenant_id, status, created_at DESC)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE agent_approvals (
    approval_id VARCHAR(36) NOT NULL,
    run_id      VARCHAR(36) NOT NULL,
    tenant_id   BIGINT      NOT NULL,
    step_no     INT         NOT NULL,
    tool_name   VARCHAR(64) NOT NULL,
    status      TINYINT     NOT NULL DEFAULT 1 COMMENT '1=PENDING,2=APPROVED,3=REJECTED,4=EXPIRED',
    expire_at   DATETIME(3) NOT NULL,
    PRIMARY KEY (approval_id),
    UNIQUE KEY uk_run_step (run_id, step_no),
    KEY idx_tenant_pending (tenant_id, status, expire_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE agent_tool_executions (
    id          BIGINT      NOT NULL AUTO_INCREMENT,
    workflow_id VARCHAR(36) NOT NULL,
    activity_id VARCHAR(64) NOT NULL COMMENT '与 workflow_id 组成端到端幂等键',
    tenant_id   BIGINT      NOT NULL,
    tool_name   VARCHAR(64) NOT NULL,
    args_hash   CHAR(64)    NOT NULL,
    status      TINYINT     NOT NULL COMMENT '1=OK,2=RETRYABLE,3=FINAL_ERR',
    latency_ms  INT         NOT NULL DEFAULT 0,
    PRIMARY KEY (id),
    UNIQUE KEY uk_wf_activity (workflow_id, activity_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
```

### 2. Redis Key、Temporal 队列与 Kafka Topic 设计

| Key / 队列 / Topic | 类型 / 分区键 | TTL / 策略 | 用途与工程约束 |
|---|---|---|---|
| `sse:stream:{run_id}` | Redis Stream | 24h（完结缩至 2h） | `XADD MAXLEN ~ 2000`，支撑 `Last-Event-ID` 断点续传 |
| `rl:llm:rpm:{t}:{m}:{min}` | String (Lua) | 120s | 租户+模型分钟级 RPM 限流（不依赖 Redis 7.4+ `HEXPIRE`） |
| `rl:llm:tpm:{t}:{m}:{min}` | String (Lua) | 120s | TPM 预扣 + 真实用量差额回补 |
| `run:cancel:{run_id}` | String | 1h | 加速流式 Activity 早停，状态真源仍在 Temporal |
| `agent-wf-q` / `agent-llm-q` / `agent-tool-q` | Temporal Queue | Sticky + 独立并发 | 编排、慢 LLM、工具沙箱三池隔离 |
| Kafka `agent.usage.events` | Key: `tenant_id` | ClickHouse 消费 | 异步归档每步 Token 与成本，零侵入在线库（见 [第 7 章 7.3](../07-architecture-variants.md)） |

> Redis 分布式锁在主从异步切换时可能丢锁，仅适用于轻量互斥；审批抢占与任务终态流转必须靠 MySQL CAS 或 etcd。

## 6.5 核心难点工程拆解

### 1. Workflow 确定性约束、人工审批与在线演进
Temporal 通过**确定性重放（Replay）**恢复状态：Workflow 代码内严禁直接 `time.Now()`、`math/rand`、依赖 `map` 遍历顺序或发网络/DB 请求，必须用 `workflow.*` API 或封装为 Activity。

```go
func AgentRunWorkflow(ctx workflow.Context, req RunInput) (RunOutput, error) {
	state, approvalCh := req.CarryState, workflow.GetSignalChannel(ctx, "human_approval")
	for state.Step < req.MaxSteps && state.TokenUsed < req.TokenBudget {
		state.Step++
		llmCtx := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
			TaskQueue: "agent-llm-q", StartToCloseTimeout: 3 * time.Minute, HeartbeatTimeout: 15 * time.Second,
			RetryPolicy: &temporal.RetryPolicy{MaximumAttempts: 3, InitialInterval: 2 * time.Second},
		})
		var plan LLMPlan
		if err := workflow.ExecuteActivity(llmCtx, CallLLMActivity, req.RunID, state).Get(ctx, &plan); err != nil {
			return RunOutput{}, err
		}
		state.TokenUsed += plan.Usage.TotalTokens
		if plan.Done {
			return RunOutput{Answer: plan.FinalAnswer, TokenUsed: state.TokenUsed}, nil
		}
		if plan.Tool.RequiresApproval {
			approved, timerCtx, cancel := false, workflow.WithCancel(ctx)
			sel := workflow.NewSelector(ctx)
			sel.AddReceive(approvalCh, func(c workflow.ReceiveChannel, _ bool) {
				var sig ApprovalSignal; c.Receive(ctx, &sig); approved = sig.Approved; cancel()
			})
			sel.AddFuture(workflow.NewTimer(timerCtx, 24*time.Hour), func(workflow.Future) { approved = false })
			if sel.Select(ctx); !approved {
				return RunOutput{Status: "REJECTED_OR_EXPIRED"}, nil
			}
		}
		toolCtx := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
			TaskQueue: "agent-tool-q", StartToCloseTimeout: 60 * time.Second,
			RetryPolicy: &temporal.RetryPolicy{MaximumAttempts: 3, NonRetryableErrorTypes: []string{"ErrInvalidArgs"}},
		})
		var res ToolResult
		if err := workflow.ExecuteActivity(toolCtx, ExecToolActivity, plan.Tool).Get(ctx, &res); err != nil {
			return RunOutput{}, err
		}
		state.Append(res)
		if workflow.GetInfo(ctx).GetCurrentHistoryLength() > 2000 { // 截断 Event History 防膨胀
			req.CarryState = state
			return RunOutput{}, workflow.NewContinueAsNewError(ctx, AgentRunWorkflow, req)
		}
	}
	return RunOutput{Status: "BUDGET_OR_STEP_EXCEEDED", TokenUsed: state.TokenUsed}, nil
}
```

线上存在运行中任务时修改编排逻辑，必须通过 `workflow.GetVersion` 保护老版本重放分支，避免触发 `NonDeterministicError`。

### 2. 副作用工具端到端幂等与超时分级
当 `MaximumAttempts = 3`（重试 2 次，共 3 次尝试）遇到“下游已落库但回包超时”时：
- **标准写工具**：在 Activity 内拼装 `idemKey := info.WorkflowExecution.ID + ":" + info.ActivityID`（重试期间 `ActivityID` 不变）透传下游；下游用 `(tenant_id, idem_key)` 唯一索引 + `payload_hash` 返回原结果（见 [场景 2](./02-order-payment.md)）。
- **遗留非幂等接口**：设 `MaximumAttempts = 1` 禁盲目重试，超时后在 Workflow 中显式调只读反查 Activity 确认结果再决定补偿。
- **心跳与早停**：流式 Activity 周期调用 `RecordActivityHeartbeat`，收到取消信号立即断开上游流停止计费。

### 3. LLM 上游治理：RPM + TPM 双限流、熔断降级与防死循环
LLM 受请求数与 Token 吞吐双重约束，`llm-gateway` 请求前用 Redis Lua 原子预扣 RPM 与预估 TPM，响应返回真实 `total_tokens` 后对当前分钟桶 `DECRBY` 回补差额：

```lua
-- KEYS[1]=rpm_key, KEYS[2]=tpm_key; ARGV[1]=rpm_lim, ARGV[2]=tpm_lim, ARGV[3]=est_tok, ARGV[4]=ttl
local rpm = tonumber(redis.call("GET", KEYS[1]) or "0")
local tpm = tonumber(redis.call("GET", KEYS[2]) or "0")
if rpm + 1 > tonumber(ARGV[1]) then return -1 end
if tpm + tonumber(ARGV[3]) > tonumber(ARGV[2]) then return -2 end
redis.call("INCR", KEYS[1]); redis.call("INCRBY", KEYS[2], tonumber(ARGV[3]))
if rpm == 0 then redis.call("EXPIRE", KEYS[1], tonumber(ARGV[4])) end
if tpm == 0 then redis.call("EXPIRE", KEYS[2], tonumber(ARGV[4])) end
return 1
```

- **多模型熔断降级**：主供应商 429/5xx 或 TTFT 超阈值时熔断切备模型；400/内容安全拦截返回 `temporal.NewNonRetryableApplicationError` 立即终止无效重试。
- **死循环硬熔断**：除 `max_steps` / `token_budget` 外，同一 `(tool_name, args_hash)` 连续命中 3 次强制中断并转人工介入。

### 4. 万级 SSE 聚合续传与全链路 OpenTelemetry
- **防写放大与断点续传**：LLM Activity 每聚合 80ms（或 12 个 Token）写一次 `XADD sse:stream:{run_id} MAXLEN ~ 2000`，以 Stream ID 作为 SSE `id:`；客户端带 `Last-Event-ID` 重连，`agent-gw` 用 `XREAD BLOCK` 补齐缺失增量；已被裁剪则下发 `event: snapshot` 引导拉取任务快照。
- **全链路追踪**：Temporal OpenTelemetry Interceptor 将入口 W3C `traceparent` 写入 Workflow Header，串联 `HTTP/SSE -> Workflow -> Activity -> LLM/Tool Span`，记录 `llm.model`、`llm.prompt_tokens`、`llm.completion_tokens` 与错误码，支撑成本归因与坏 Case 回放。

## 6.6 故障演练与稳定性兜底

| 故障场景 | 直接影响 | 架构兜底与自愈策略 |
|---|---|---|
| Worker 滚动发版或 OOM 崩溃 | 在途 Activity 中断、SSE 停顿数秒 | Workflow 零丢状态；Temporal 在 `HeartbeatTimeout`（15s）后派发健康节点重试，已完成步骤 Replay 跳过 |
| 主 LLM 供应商 429 / 60s 超时 | 推理延迟飙升、调用报错 | `llm-gateway` 熔断自动切备模型；Activity 指数退避 + `MaximumAttempts` 上限控重试风暴 |
| 写工具超时（下游成功回包丢） | Activity 触发重试 | 透传 `workflow_id:activity_id` 由下游 `(tenant_id, idem_key)` 幂等返回原结果；非幂等接口禁重试走反查 |
| Redis Streams 故障/切主丢流 | SSE 断连、丢失部分实时分片 | 网关下发降级重连，客户端凭 `Last-Event-ID` 续传或改拉 DB 步骤快照，执行状态零受损 |
| 单租户 Agent 死循环刷工具 | 单任务持续烧 Token | `max_steps` + `token_budget` + 重复调用熔断兜底，叠加租户级 RPM/TPM 隔离，不波及他户 |
| Temporal / 底层 DB 短暂抖动 | 提交变慢、步骤延迟推进 | `run-svc` 先落库支持同 `idem_key` 补发；Worker 退避重连，恢复后按并发上限背压消化积压 |
| `agent-gw` 滚动升级 | 万级 SSE 连接面临断开 | 平滑下线期间带 0–5s 随机抖动下发 `event: reconnect`，客户端均匀重连新 Pod 防惊群 |

## 6.7 CloudWeGo / go-zero 落地要点与思考题

| 维度 | CloudWeGo（Hertz + Kitex） | go-zero（rest + zRPC） |
|---|---|---|
| SSE 网关（`agent-gw`） | Hertz 关闭 SSE 写超时，在 `OnShutdown` 中分批下发 `reconnect` 排空连接 | `rest` 单独为 SSE 路由置 `Timeout: 0`，入口叠加 `limit.PeriodLimit` 护航 |
| 内部 RPC（`run-svc` / Tool） | Kitex **非流式 TTHeader 超时传递默认关闭**（`RPCTimeout` 默认 0），需显式开启；K8s 长连接用 **Headless Service + Endpoints/EndpointSlices**（勿用 ClusterIP） | zRPC 默认透传 `grpc-timeout`，同样需配 **Headless Service + EndpointSlices** 均衡长连接 |
| 熔断与防击穿 | 租户配额/路由缓存用 `golang.org/x/sync/singleflight`：`context.WithoutCancel` + 短超时防取消传染，且**不缓存 DB 错误** | 内置 `breaker`（Google SRE 熔断）护航 LLM/Tool；配置查询用 `syncx.SingleFlight`（同上隔离取消且不缓存错误） |
| 生态组件复用 | 复用 [`../../go-ecosystem.md`](../../go-ecosystem.md) 中的 **Temporal**、**Redis** / **NATS**、**Kafka**、**ClickHouse**、**OpenTelemetry**、**Prometheus**、**etcd** | 执行面与可观测底座完全一致，控制面按团队栈自由选型 |

**思考题**：
1. 若将“调用 LLM 获取决策”和“写入审批单到 MySQL”合并在同一个 Activity 里，当 LLM 成功（耗 20K Token）但写 MySQL 瞬间网络失败触发重试，会发生什么？应如何切分边界？
2. 为什么桥接 Worker 与 `agent-gw` 优先选 **Redis Streams / NATS JetStream** 而非 **Redis Pub/Sub**？移动端切网断线 3 秒后两者体验有何本质差异？
3. 某审批类 Workflow 已在线上挂起 10 天，期间代码新增了一步风控校验，直接上线会发生什么错误？应如何无损演进？

---
[← 上一场景：高吞吐短链与分布式发号器](./05-short-url-idgen.md) | [场景目录](./README.md) | [教程总目录](../README.md)
