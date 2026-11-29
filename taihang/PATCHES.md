# 太行 tabtv 二开：补丁清单

对上游（tabtv `d35e38e`）文件的所有改动都登记在这里。合并上游、评估冲突、回退某项功能时以本文为准。
设计依据：`D:\AI短剧\docs\太行tabtv二开_系统设计_2026-11-29.md`（§2.3 补丁预算：非测试、非生成的上游文件 ≤ 25 个）。

## 目录

1. 统计与预算
2. 新增文件（不会与上游冲突）
3. 对上游文件的补丁
   - 3.1 生成域（generation）
   - 3.2 装配与后台（desktop）
   - 3.3 迁移与设置（platform）
   - 3.4 状态词审计（其他域）
   - 3.5 契约（api）
4. 生成产物（不手工合并，合并后重新生成）
5. 合并上游的步骤
6. 待办补丁（后续里程碑）

## 1. 统计与预算

| 类别 | 数量 | 说明 |
|---|---|---|
| 手写的上游源文件补丁 | 19 | 预算 ≤ 25，M1 用掉 19 |
| 上游测试文件补丁 | 3 | 不计入预算：`execute_test.go`、`migrate_integration_test.go`、`content/domain/task_test.go` |
| 生成产物 | 4 | `api_gen.go`、`errcode_gen.go`、`api.ts`、`errors.ts` |
| 新增文件 | 见 §2 | 全部在新目录或新文件，不碰上游内容 |

⚠️ M2（前端）预计再补 5～6 个上游前端文件（`utils/canvas.ts`、`utils/asyncState.ts`、`stores/generation.ts`、`BaseNode.vue`、`ParamPanel.vue` 等），合计会逼近 25。超出前要先回设计文档改预算并写明原因。

## 2. 新增文件（不会与上游冲突）

| 路径 | 作用 |
|---|---|
| `backend/internal/gate/domain/` | 内容哈希、有效提示词、策略、估价（纯函数，无库无网络） |
| `backend/internal/gate/repo/` | `gate_record`、`gate_model_policy` 的读写；预算锁；账本；过期扫描 |
| `backend/internal/gate/app/` | `Evaluate` / `RecordInTx` / `BeforeSubmit`；批准、驳回、过期扫描；账本与配置视图 |
| `backend/internal/gate/transport/` | 8 个 HTTP 接口 |
| `backend/internal/gate/app/integration/` | I1～I6 不变量的真库测试（25 条） |
| `backend/internal/generation/app/gate.go` | 生成域的闸门端口（`Gate`、`GateHold`、`Executor.SetGuard`） |
| `backend/internal/generation/repo/gate.go` | 内容哈希相关查询、放行事务用的写入 |
| `backend/migrations/09001_gate.sql` | 状态约束、`content_hash`、部分唯一索引、两张新表 |
| `backend/desktop/gate_e2e_test.go`、`backend/desktop/testdata/one_second.mp4` | 端到端：受理 → 等待批准 → 重启 → 批准 → 上游只提交 1 次 |
| `taihang/scripts/gen.ps1` | Windows 上替代 `make gen` 的契约生成脚本 |
| `taihang/scripts/verify_gate.ps1` | 闸门验收：单测 + 集成 + 端到端，串行计时，约 6 分钟 |
| `taihang/PATCHES.md` | 本文 |

## 3. 对上游文件的补丁

### 3.1 生成域（generation）

| 文件 | 改动 | 为什么 | 合并时注意 |
|---|---|---|---|
| `generation/domain/accept.go` | 新增常量 `StatusAwaitingApproval` | 新状态「等待批准」 | 上游若加新状态，两处并存即可 |
| `generation/domain/execute.go` | `Transition` 认 `awaiting_approval` | 状态机要认得它 | — |
| `generation/app/accept.go` | `Accept` 里调闸门：算哈希、按策略落成 `awaiting_approval`（无 outbox、无死线）、唯一冲突转 40990、同事务写闸门记录 | **唯一的受理入口**，三条入口（整图、单点、Agent）全覆盖 | 热点文件：上游改 `Accept` 时先看这里的 `【太行二开】` 注释块 |
| `generation/app/worker.go` | `Execute` 在 `Submit` 前调提交守卫 | 第二道防线：消息从哪来都不绕过批准 | 守卫调用在死线检查之后、组装 `Job` 之前 |
| `generation/app/outcome.go` | `statusLabel` 加「等待批准」 | 中文名 | — |
| `generation/repo/repo.go` | `content_hash` 入库与读取；`ErrContentLive`（按约束名区分）；`constraintOf` | 同内容并发由唯一索引裁决 | 列清单变了要同步 `selectCols` 与 `scanTargets` |
| `generation/repo/output.go` | `Cancel` 允许从 `awaiting_approval` 开始 | 驳回与过期复用现有取消 | — |

### 3.2 装配与后台（desktop）

| 文件 | 改动 |
|---|---|
| `desktop/assemble.go` | 构造闸门服务、接入生成域与取消器、挂载路由 |
| `desktop/background.go` | 执行器接守卫；每分钟一次过期与修复扫描 |

### 3.3 迁移与设置（platform）

| 文件 | 改动 |
|---|---|
| `platform/migrate/migrate.go` | `Up` 加 `goose.WithAllowMissing()`：`09xxx` 号段与上游后补的小号迁移能共存 |
| `platform/settings/settings.go` | 三个键：`gate.enabled`、`gate.daily_budget_yuan`、`gate.expire_hours`（见该文件） |

### 3.4 状态词审计（其他域）

`awaiting_approval` 是新状态。以下是读过全部「按状态分支」的消费者后，**需要补**的地方（其余消费者对它天然正确，见 §3.4.1）。

| 文件 | 改动 | 不改的后果 |
|---|---|---|
| `projectpkg/import.go` | 导入时把等待批准当成在途 | 导入项目里等待批准的节点被当成终态 |
| `smartcut/app/cliptools.go` | `clipBusy`、`markPending` 把它当成在途 | 剪辑片段在任务等批准时被判为空闲，可重复发起 |
| `content/domain/task.go` | `NormalizeState`、`RawStatesFor`、`AllRawStates` 把它映射成排队中 | **未知值落进 failed**：每条等批准的任务在任务中心显示成失败 |
| `content/repo/task.go` | 联合查询的 `case` 同步映射 | 筛选与列表对不上 |
| `canvas/app/resolve.go` | `upstreamMessage` 说「上游在等待批准，请先批准它」 | 显示成「尚未就绪（awaiting_approval）」，用户不知道要动手 |
| `agent/tools/generate.go` | 受理结果是等待批准时给模型一句说明 | 模型会为一个「没动静」的任务重复发起同样的生成 |

#### 3.4.1 不需要改（已核对）

| 消费者 | 为什么天然正确 |
|---|---|
| `ClaimForRun`、`FindStale`、`Finish`、`SaveOutputsAndFinish` | 都只认 `queued/running` |
| outbox 回放、恢复扫描 | 等待批准没有 outbox 行 |
| `generation/domain.IsTerminal` 的全部调用方（Agent 等待、补偿、扫描） | 它不是终态 → 一直等到批准或过期 |
| 脚本 `GroupGenResult` / `AssetGenResult`、整图运行推进 | 只判 success/failed/cancelled → 等待批准等于进行中；取消时由 `Service.Cancel` 通知它们 |
| `desktop/lifecycle.go` 关窗口询问 | 等待批准的任务在库里，关窗口不丢；不该为它拦退出 |
| `content/repo/opstask.go` 卡住任务查询 | 要求 `deadline_at is not null`，等待批准没有死线 |
| `canvas/app/service.go` `ActiveTaskCounter` | 上游没有实现它，不存在行为 |

### 3.5 契约（api）

| 文件 | 改动 |
|---|---|
| `api/errors.yaml` | 新增 `40990 GATE_DUPLICATE_LIVE`（HTTP 409）、`42290 GATE_OVERRIDE_REQUIRED`（HTTP 422），取 90 号段避开上游 |
| `api/openapi.yaml` | tag `gate`；8 个接口；`Gate*` 模型；`GenerationStatus` 与 `SmartcutGeneration.status` 枚举加 `awaiting_approval` |

## 4. 生成产物（不手工合并，合并后重新生成）

运行 `taihang\scripts\gen.ps1` 重新生成：

- `backend/internal/transport/apigen/api_gen.go`
- `backend/internal/transport/errcode/errcode_gen.go`
- `packages/api-client/src/generated/api.ts`
- `packages/api-client/src/generated/errors.ts`

## 5. 合并上游的步骤

1. `git fetch upstream`，在新分支上 `git merge upstream/main`。
2. 冲突只会出现在 §3 的文件里；按各表「合并时注意」解决。生成产物的冲突一律取任意一边，再跑 `gen.ps1` 覆盖。
3. 迁移：上游新增的 `00xxx` 号迁移与我们的 `09001` 共存（`WithAllowMissing`）；表数断言（`migrate_integration_test.go`）要按合并后的实际数更新。
4. 跑 `go build ./...`、`go vet ./...`，再跑闸门集成测试与桌面端到端（见 §6 之前的验收命令）。
5. 合并后**重新审计状态词**：上游若新增了读生成状态的代码，对照 §3.4 的做法确认它对 `awaiting_approval` 正确。

## 6. 待办补丁（后续里程碑）

| 里程碑 | 文件 | 改动 |
|---|---|---|
| M2 | `frontend/utils/canvas.ts`、`utils/asyncState.ts`、`stores/generation.ts` | 状态词表、不判终态但不轮询超时 |
| M2 | `frontend/components/canvas/BaseNode.vue`、`ParamPanel.vue` | 等待批准徽标与按钮、生成按钮禁用条件 |
| M3 | `provider/app/routing.go` | 协议码 `council` 分派到评审会 Provider |
| M3 | `wiring/core.go` 等 | 构造并注入评审会 |
