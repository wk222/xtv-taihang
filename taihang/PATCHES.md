# 太行 xtv 二开：补丁清单

对上游（xtv `d35e38e`）文件的所有改动都登记在这里。合并上游、评估冲突、回退某项功能时以本文为准。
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
   - 3.6 前端（frontend）
   - 3.7 桌面壳：Wails v2 → v3.1.0（M5）
4. 生成产物（不手工合并，合并后重新生成）
5. 合并上游的步骤
6. 待办补丁（后续里程碑）
7. 改名：tabtv → xtv（2026-11-30）
8. 系列（连续剧）功能（2026-12-01）

> ⚠️ 本文与代码注释里「上游 xtv」「xtv `d35e38e`」等字样，指的是**上游项目 tabtv**（改名时被一并替换）。真正与上游对接的只有 git remote `upstream`（github.com/li904338203/tabtv）。

## 1. 统计与预算

| 类别 | 数量 | 说明 |
|---|---|---|
| 手写的上游源文件补丁 | 34 | 预算放宽至 ≤ 35（M8 画布 UI / 校验 / 质检闭环新增 4 处；**M8 收口轮再添 5 处**：`app/updater/check.go` 更新源默认关闭、`README.md` / `README.en.md` 下载与构建说明对齐二开、`frontend/utils/agentState.ts` 与 `frontend/stores/agent.ts` 重复类型导出收编。另有 `wails.json` 删除与 `probe.yml` 迁移，见 §3.7。用户明确要求「按最好方式修，别怕改动大」） |
| 桌面壳迁移（Wails v2 → v3.1.0，**M5，用户明确要求**） | 8 | 单列、不计入上面的预算：`main.go`、`app/save.go`、`go.mod`、`go.sum`、`Makefile`、`.github/workflows/ci.yml`、`.github/workflows/release.yml`、`build/package.sh`；细节与回退办法见 §3.7 |
| 上游测试文件补丁 | 7 | 不计入预算：`execute_test.go`、`migrate_integration_test.go`、`content/domain/task_test.go`、**M5**：`desktop/builtin_content_test.go`；**收口轮**：`desktop/council_e2e_test.go` 与 `desktop/council_agentgo_e2e_test.go` 期望改三位评审（M8 加了审片员却漏改 e2e）、`timeline/domain/render_audio_test.go` 的 ffmpeg/ffprobe 调用改走 `ffbin.Path`（开发机 PATH 里 MPV 的 ffmpeg 不带 ffprobe，且测试不该依赖 PATH） |
| 生成产物 | 4 | `api_gen.go`、`errcode_gen.go`、`api.ts`、`errors.ts` |
| 新增文件 | 见 §2 | 全部在新目录或新文件，不碰上游内容 |

⚠️ **名额已用完（25 / 25）**：M5 的设置页只在 `utils/settingsNav.ts` 的分区表里加了一行（那里本来就写着「新增分区只改这里」），页面与组件全是新文件。之后再要动清单外的上游源文件，必须先腾出名额（把某处改动改成新文件 + 已登记文件里的一行）或调整预算并写明理由。
- M2 实际比预估少用一个：`utils/asyncState.ts` **没有**改（等待批准不是终态，`isTerminalStatus` 本来就不认它，测试钉住了这一点）。
- M3 **没有新增任何上游源文件补丁**（原计划要动 `provider/app/routing.go` 与 `wiring/core.go`，会超预算）。做法：评审会在目录里是一个用既有协议 `generic_sync` 的普通文本模型，执行时由 `council.Wrap` 按**模型码**把它截走（见 §3.2）；装配只用到已在清单里的 `desktop/assemble.go`、`desktop/background.go`、`platform/settings/settings.go`、`api/openapi.yaml`。
- M2b（审批卡补规格）**也没有新增上游源文件补丁**：后端全在 gate 包与新迁移 `09003` 里，契约只在已登记的 `api/openapi.yaml` 里加了 `GateSpec` 与 `GateRecord.spec`，前端只改 `components/taihang/` 与 `utils/gate.ts`（都是新文件，见 §2）。
- AgentGo 发言适配器**同样没有新增上游源文件补丁**：适配器、路由、失败分类全在 `internal/council/app/`（新目录）；只在**已登记**的 `platform/settings/settings.go`（两个键）与 `desktop/assemble.go`（把出网策略开关传给评审会装配，一行）里各加了几行，见 §3.2、§3.3。
- M4 后端（评审抽屉要读的两件事）**还是没有新增上游源文件补丁**：准备阶段被拒的会也留一条失败记录（`note = not_started`，在 `internal/council/app/provider.go` 的 `refuse`）、新接口 `GET /council/runs/{runId}`（`internal/council/transport/`、`repo/`、`app/` 全在 council 新目录里）；契约只在已登记的 `api/openapi.yaml` 加了一个路径与 `CouncilRun.note` 的枚举值。
- M4 前端**同样没有新增上游源文件补丁**：评审的纯函数、store、三个组件全在新文件里（见 §2）；对上游文件只是在**已登记**的 `components/canvas/BaseNode.vue` 里再改 4 处、共 8 行（见 §3.6），评审抽屉本身挂在我们自己的 `GatePendingBadge.vue` 里（`app.vue` 里已有它的一行，没有再动 `app.vue`）。

## 2. 新增文件（不会与上游冲突）

| 路径 | 作用 |
|---|---|
| `backend/internal/gate/domain/` | 内容哈希、有效提示词、策略、估价（纯函数，无库无网络）。**M2b**：`spec.go`——审批卡的规格与计价算式（`BuildSpec`、`EstimateUnits`；画幅 / 清晰度 / 音频取自用户参数） |
| `backend/internal/gate/repo/` | `gate_record`、`gate_model_policy` 的读写；预算锁；账本；过期扫描 |
| `backend/internal/gate/app/` | `Evaluate` / `RecordInTx` / `BeforeSubmit`；批准、驳回、过期扫描；账本与配置视图 |
| `backend/internal/gate/transport/` | 8 个 HTTP 接口 |
| `backend/internal/gate/app/integration/` | I1～I6 不变量的真库测试（33 条）；**M2b** 的 `gate_spec_test.go`：规格落库、列表 / 详情 / 账本一致、受理后改价不改卡、旧记录读得出来 |
| `backend/internal/generation/app/gate.go` | 生成域的闸门端口（`Gate`、`GateHold`、`Executor.SetGuard`） |
| `backend/internal/generation/repo/gate.go` | 内容哈希相关查询、放行事务用的写入 |
| `backend/migrations/09001_gate.sql` | 状态约束、`content_hash`、部分唯一索引、两张新表 |
| `backend/desktop/gate_e2e_test.go`、`backend/desktop/testdata/one_second.mp4` | 端到端：受理 → 等待批准 → 重启 → 批准 → 上游只提交 1 次 |
| `frontend/utils/gate.ts`（+ `.test.ts`） | 前端闸门纯函数：状态词、金额（估价与已花费分开）、批准条件、错误翻成人话、倒计时 |
| `frontend/utils/gateAccept.ts`（+ `.test.ts`） | 受理被拦（40990）时的转交：动态引入闸门 store，不让首屏包变大 |
| `frontend/stores/gate.ts`（+ `.test.ts`） | 待批准列表、详情缓存、批准 / 驳回、每 15 秒与回到页面时刷新 |
| `frontend/stores/generation.gate.test.ts` | 生成 store 的闸门行为测试（等待批准不轮询、批准后重新接上、刷新后重新跟踪） |
| `frontend/components/taihang/` | `GateNodeOverlay.vue`（节点上的「等待批准」）、`GatePendingBadge.vue`（全站徽标 + 列表；**M4**：同时挂评审抽屉）、`GateApproveDialog.vue`（审批对话框；**M4**：评审会一行、「查看评审过程」、评审之后追加的内容黄底高亮 + 图例） |
| `frontend/utils/council.ts`（+ `.test.ts`）、`frontend/utils/councilModel.ts` | **M4**：评审会前端纯函数：状态词、结论词、发言人名、机检与意见的一句话、用时、「会还要不要继续盯」、提示词相对定稿的覆盖切分（与闸门同一条判定规则，空白不涂黄）。`councilModel.ts` 只有一个常量与一个判断，**单独成文件**是因为 `BaseNode.vue` 在画布首屏包里，只能静态引入这一个极小的文件 |
| `frontend/stores/council.ts`（+ `.test.ts`） | **M4**：评审记录 store：按任务号 / 记录号读、单飞、同一场会的多个关注者共用一个轮询（进行中 1.5 秒；页面不可见时暂停）、抽屉开关 |
| `frontend/components/taihang/CouncilDrawer.vue`、`CouncilNodeChip.vue`、`CouncilFailedReason.vue` | **M4**：评审抽屉（全站一个）；评审会节点上的角标（一句话说开到哪了，点开抽屉）；评审会节点失败时在失败层里写出评审记录里的真实原因（任务上的 `errorMessage` 是统一的笼统文案） |
| `backend/internal/council/domain/` | 评审会领域（M3）：类型、机检（移植自 `prompt_lint.py`，482 条金标用例对拍）、裁决解析、提示词、`@会商` 指令、两份评审清单；纯函数，无库无网络 |
| `backend/internal/council/engine/` | 评审会引擎：机检 → 评审（并行）→ 修改员的循环；发言人是 `Speaker` 端口；从最后一个完整轮次续跑；每一步先落库 |
| `backend/internal/council/repo/` | `council_run` 的读写：一个任务一场会（唯一键）、写入只认进行中、重开、闸门找「评审过的提示词」、孤儿扫描的「久没动静」查询 |
| `backend/internal/council/app/` | 应用层：`Provider`（接在执行器前，按模型码截走评审会任务）、开会 / 续跑 / 收尾、孤儿收尾 `Sweep`、发言人适配（xtv 文本模型）、闸门适配（机检与评审结论）、各域窄口适配。**AgentGo 发言适配器**：`agentgo.go`（`AgentGoSpeaker` 经 provider 传输层调 AgentGo 的 `/v1/chat/completions`、`Router` 按记录里的发言模型分派、失败分「配置 / 临时」两类）与 `agentgo_test.go`（假网关 + 18 个顶层用例） |
| `backend/internal/council/transport/` | `GET /generations/{id}/council`、`GET /council/runs/{runId}`（M4） |
| `backend/migrations/09002_council.sql` | `council_run` 表（约束：状态四种、结论两种、开完必有结论） |
| `backend/migrations/09003_gate_spec.sql` | M2b：`gate_record.spec jsonb not null default '{}'`（受理时存下的规格；旧记录是 `{}`） |
| `backend/desktop/taihang_council.go` | 启动时幂等写入评审会的厂商 / 模型 / 操作 / 能力（只在不存在时装，用户改过的不覆盖）+ 装配评审会服务 |
| `backend/desktop/council_e2e_test.go` | 端到端：目录里有评审会模型 → 文本任务开一场会 → 评审记录接口 → 视频任务带着评审结论过闸门 → 没评审的被要求放行 → 上游视频只提交 1 次 |
| `backend/desktop/council_agentgo_e2e_test.go` | 端到端（AgentGo 发言人）：xtv 里不建任何文本模型，只设 `council.model=agentgo` 与假 AgentGo 网关的地址 / 令牌 → 评审会开完 → 每位角色固定在自己的会话里、令牌每次带对、没发过 system 消息 → 地址改坏后新任务当场失败（不重试），原因写进评审记录 |
| `taihang/scripts/golden/` | 机检金标：用例生成脚本（`gen_lint_cases.ps1`）与 Python 原版生成金标的脚本（`gen_lint_golden.py`，一次性开发工具，不进部署物） |
| `taihang/scripts/verify_council.ps1` | 评审会验收：单测（带 `-race`）+ 集成 + 桌面端到端，串行计时；`-Full` 跑整个 desktop 包 |
| `backend/cmd/fakeupstream/` | OpenAI Video 兼容的假上游，只数提交次数（`GET /_stats`）：验收「批准前一次不碰」的依据。**M4**：`chat.go` 加了评审会发言的 OpenAI Chat 兼容端点（脚本化：第 1 轮不通过 → 修改员改稿 → 第 2 轮通过；草稿带「另一稿」改出另一份定稿；`-chat-delay` 放慢每次发言，浏览器才看得到「评审中」），`/_stats` 多了评审与修改员的发言次数 |
| `taihang/scripts/smoke_gate_up.ps1`、`smoke_gate_down.ps1` | 起 / 拆浏览器冒烟环境：假上游 + 无窗口后端 + 种子数据（+ nuxt dev）。`up` 默认先增量编译 headless 与假上游（不然浏览器验收测的是上一版二进制），`-NoBuild` 跳过；种子写入不幂等，数据目录里已有种子时要加 `-FreshData` |
| `taihang/scripts/e2e_gate_ui.mjs`、`cdp.mjs` | 真实 Edge（无头）驱动的闸门端到端验收，30 条断言（M2b 加了 3 条：审批卡的规格、计价算式、列表行的规格）；`cdp.mjs` 是零依赖的 CDP 客户端（**M4**：启动参数关掉了窗口遮挡检测，否则窗口被别的窗口盖住时页面被当成不可见，抽屉 / 对话框的关闭动画停在半路） |
| `taihang/scripts/e2e_council_ui.mjs` | **M4**：评审会的浏览器端到端验收：开会时节点角标与抽屉实时更新、抽屉内容、审批卡的评审结论与追加内容高亮、评审会没开成时失败层写真实原因、轮数用完没通过的会、没评审过又要求评审的视频；每次用新节点号与全新浏览器档案 |
| `backend/cmd/musebridge/` | **M5**：把 xtv 的 `openai_video` 协议翻成 muse2api 的接口（免费视频通道）：提交 / 查询 / 取片三个端点 + `/v1/models`；提交前就拒掉 muse 做不了的（超 10 秒、视频 / 音频参考、首尾帧、多图）；首帧图自己取回转 data URI；只监听回环；密钥不进日志。**不占上游补丁名额** |
| `taihang/scripts/real_deps.ps1` | **M5**：起 / 停真跑依赖的外部服务（muse2api、secretary-api、AgentGo `--serve`）；只记录并停自己起的进程（`<Root>\ext_pids.json`） |
| `taihang/scripts/real_up.ps1`、`real_run.mjs` | **M5**：真跑环境（真实文本模型 + muse）与驱动（`council` / `video [--approve]` / `collect`）。文本模型密钥运行时取，不落盘；拆除用 `smoke_gate_down.ps1 -Root <Root>` |
| `frontend/pages/settings/gate.vue`、`frontend/components/taihang/GatePolicyTable.vue`、`frontend/utils/gateSettings.ts`（+ `.test.ts`） | **M5**：设置 → 付费闸门与评审会：闸门总开关 / 日预算 / 过期；每个模型的批准策略、单价（元 ↔ 分）、是否先过评审会（每行单独保存、可恢复默认）；评审会发言人 / 轮数 / 角色 / 并行度 / 机检严厉度；AgentGo 地址与令牌（令牌只显示尾号，**从不把掩码写回**）。⚠️ `COUNCIL_MODEL_CODE` 只能从 `councilModel.ts` 引入，别在 `gateSettings.ts` 再导出同名常量（Nuxt 自动导入重名会把整个文件拖进画布首屏包） |
| `backend/desktop/taihang_skill.go`（+ `_test.go`） | **M5**：Agent 技能「视频出片（先评审、再批准）」，code `taihang_video_gate`；启动时幂等写入并启用，已存在就不碰（用户改过 / 停用过保持原样）。教 Agent：评审会节点 → 视频节点 → `params.duration` 与 `durationSec` 同值 → `wait=false` 提交 → 受理后停在「等待批准」告诉用户去批准、不重复提交 |
| `frontend/pages/video/workbench/[projectId].vue`、`frontend/utils/workbench.ts`（+ `.test.ts`）、`frontend/middleware/taihang-workbench.global.ts`、`frontend/plugins/10.embed.client.ts` | **M6 工作台**：左 Agent 对话、右实时画布（iframe 嵌入画布页）。中间件把「全屏对话页」与「带会话的画布页」重定向到工作台（`embed=1` / `classic=1` 放行；顶栏「关闭分屏」写本地偏好 `taihang:workbench=0` 后回上游页面）。**为什么用 iframe**：画布 store / 自动保存是全局的，iframe 是独立文档，不会和对话页互踩；画布本来就是多端协作，不需要只读。嵌入态收拾在插件里：撤销画布页的「< 1024px 请使用桌面设备」、收起侧栏、隐藏自带 Agent 面板（直接改 store 的 ref，**不走 `setPanelOpen`**，免得把用户在别处的面板偏好也关了）、**把宿主实时事件从父窗口 postMessage 转进来**（Wails 只把事件推给顶层页面，iframe 里收不到）。⚠️ 插件里的 `useAgentStore` 必须动态引入，静态引入会把整个 agent store 拖进首屏包（实测 +5.8 KB gzip）。**不占上游补丁名额** |
| `backend/desktop/ext_tools.go`、`ext_skills.go`（+ `ext_tools_e2e_test.go`、`ext_skills_test.go`、`ext_manifest_test.go`、`ext_contract_test.go`） | **M6 外部智能体网关**（给 AgentGo 等）：`POST /api/v1/ext/tools/{name}` 执行、`GET /ext/tools/manifest` 吐 AgentGo 的 `tools.json`（HTTP 声明式工具）、`GET /ext/skills[/{code}/SKILL.md]` 吐外部版技能。7 个工具：`xtv_list_projects / create_project / read_canvas / canvas_apply / estimate / generate / generation_status`（M7 加了第 8 个 `xtv_api`，见下）。**工具表只有一份**，清单和执行都从它出。画布写入以 MCP 操作者落账（节点记 `origin.kind=mcp`、`clientName=AgentGo`，与站内 Agent 和人手互不可改）；提交生成转发 `POST /generations`，付费闸门照常拦下；**没有批准工具**（测试钉住）。路由不进 OpenAPI 契约（机器客户端用），由 `ext_contract_test.go` 的 `init` 登记进契约测试的白名单，不改上游 `contract_test.go`。⚠️ 转发时必须清掉 chi 的路由上下文，否则内部请求一律 404 |
| `backend/desktop/approve_guard.go`（+ `approve_guard_test.go`） | **M7 批准口令**：环境变量 `XTV_APPROVE_SECRET` 非空时，`POST /generations/{id}/approve|reject`、`/gate/` 下写操作、`PUT /settings` 必须带请求头 `X-Xtv-Approve-Secret`（常量时间比较，403）；读操作与发起生成不受影响；未设口令 = 空操作（桌面版、测试不变）。口令只由启动无窗口后端的人设置，不进清单 / 技能 / 工具参数；网关转发只带 `Authorization` 与 `X-Workspace-Id` 两个头，外部智能体塞不进去。⚠️ 防的是「拿不到口令的外部智能体」，防不住同机能读环境变量 / 直接改库的程序 |
| `frontend/utils/approveSecret.ts`（+ `.test.ts`）、`frontend/plugins/20.approve-secret.client.ts`、`frontend/components/taihang/ApproveSecret.vue` | **M7**：浏览器端口令（localStorage）；插件包一层 `window.fetch`，只给上述几类写请求补头（规则与后端 `needsApproveSecret` 同一套，两边测试各钉一份）；设置 → 付费闸门页里填。桌面版没有口令，插件什么都不做 |
| `backend/desktop/ext_tools_api.go`（+ `ext_tools_api_test.go`） | **M7 `xtv_api`**：受限的通用接口工具。**白名单转发**——方法 + 路径必须命中表里某一行（脚本 / 分镜 / 素材、分组、时间线 / 渲染、智能剪辑、导演台共 60 行），才交给整个路由；路径规整（不许查询串 / 编码 / `..` / `//` / 域名）；批准、闸门、设置、管理端、直接生成、项目与画布写入都不在表里（测试逐条钉住，端到端里还验证了「绕过尝试之后视频仍停在等待批准、上游 0 次提交」）。工具说明里的接口清单从同一张表生成；清单里超时给 300 秒（智能剪辑规划 / 翻译要同步调模型） |
| `backend/desktop/taihang_skill_base.go`、`default_skill.go`（+ `taihang_skill_test.go`） | **内置智能体默认技能**：`taihang_base`（太行创作规则）启动时幂等写入并启用（`taihang_skill.go` 加了版本标记 `<!-- taihang-skill vN -->`，旧版自动升级，用户改过（无标记）的不碰）。内容：可用技能码与附属文档的确切名字（真跑时模型连猜 12 次不存在的名字）、提示词四条机检硬规则、参数写法（数字别传字符串、时长选项 id 写纯数字、文本模型用 `{{reasoningModel}}`）、画布连线规则、长片走脚本线。`defaultSkillMiddleware`：建会话（`POST /agent/sessions`）没带 `skillCode` 且场景为空 / general 时补上 `taihang_base`，其余请求原样放行。⚠️ 技能表里的上游技能码 / 文档名写死，合并上游后要人工核对（测试只查静态表） |
| `backend/desktop/taihang_skill_series.go` | **连续剧规划技能** `taihang_series`（新文件，在 `taihang_skills()` 里登记）：xtv 没有「剧集」概念，靠项目文档串起来——`/notes/series.md` 全剧圣经、`/.memory.md` 精简进度（每轮进系统提示词，限 1500 字）、`/notes/epNN.md` 各集节拍、`/plan.md` 只放当前一集；一轮只展开一集，收尾更新集数表与进度。角色卡逐字复用保跨集长相 |
| `backend/internal/provider/protocol/video_muse.go`（+ `_test.go`）、`backend/internal/catalog/domain/protocol_muse.go` | **`muse_video` 协议**：行为同 `openai_video`，只把单条视频上限压到 10 秒（muse 本来就只能 10 秒）。作用：平台报价时 30 秒一条会失败，内置智能体才会去规划「分镜 → 视频组 → 渲染」的脚本线，而不是一条 30 秒了事。**muse 模型的协议要选 `muse_video`**（`real_up.ps1` / `agent_up.ps1` 已改；已有数据库里的 muse 模型要手工改一次）。都是新文件，不占上游补丁名额 |
| `taihang/scripts/agent_up.ps1`、`agent_run.mjs` | 内置智能体真模型真跑：`agent_up` 起环境（secretary 的 qwen3.7-max / deepseek-v4-flash + muse 视频模型，muse 桥不启动所以什么都提交不出去）；`agent_run` 驱动会话、自动答卡（`--prefer` 指定倾向）、停在待批准处，从不批准付费视频 |
| `taihang/scripts/make_brand.ps1` + 覆盖的品牌图 | **换 logo**：生成 xtv 自己的图标（琥珀渐变圆角方块 + 狗爪 + 播放键）与「xtv」字标，**覆盖**上游的 `build/appicon.png`、`build/windows/appicon.ico`、`frontend/public/favicon.ico`、`frontend/public/brand/*.png`（上游是 tabtv 的蓝紫播放键）。纯二进制资源，合并上游时冲突一律留我方；改完要重新 `pnpm generate` + `build_desktop.ps1`。⚠️ 构建前先删 `frontend/.nuxt` 与 `.output`：残留的 dev 状态会让 `generate` 产出引用 `/_nuxt/@vite/client` 的 index.html，桌面版黑屏 |
| `taihang/scripts/ui_up.ps1` | 在已有数据上起后端 + nuxt dev（不播种、不删数据），浏览器看画布；拆除同 `smoke_gate_down.ps1` |
| `frontend/plugins/30.home-button.client.ts` | **导航**：画布页（非嵌入）顶栏最前面插「‹ 首页」「工作台」两个按钮（上游只有 logo 能返回，且回的是项目列表）；不改上游 `CanvasBoard.vue`。同时 `utils/workbench.ts` 的 `workbenchRedirect` 改成**画布页一律进工作台**（没带会话的也进；`classic=1` 才是全屏画布），工作台顶栏加「‹ 首页」。要手搭走「全屏画布」 |
| `taihang/scripts/agentgo_link.ps1` | **M6**：把 xtv 吐出的 `tools.json` 与技能搬进 AgentGo 数据目录（只替换 `xtv_` 开头的条目、写前备份、原子写）；不含任何工具定义，xtv 改了重跑即可 |
| `taihang/scripts/bundle_size.mjs` | **M5**：首屏包体积对比（基线 vs 当前的 Nuxt 静态产物，按静态依赖闭包算 gzip；`rel="prefetch"` 不算首屏） |
| `taihang/scripts/gen.ps1` | Windows 上替代 `make gen` 的契约生成脚本 |
| `taihang/scripts/verify_gate.ps1` | 闸门验收：单测 + 集成 + 端到端，串行计时；默认走快速档，收尾清测试库 |
| `taihang/scripts/fast_env.ps1` | 快速档：把测试集群 / 临时目录 / 冒烟数据指到 NVMe（F:）；D: 是机械盘，一次刷盘 44 ms vs 0.5 ms |
| `taihang/scripts/test_clean.ps1` | 清共享测试集群里累积的测试库（`-Stop` 同时停集群）；直接用 `go test` 跑集成测试后要靠它收拾 |
| `taihang/PATCHES.md` | 本文 |
| `backend/internal/canvas/domain/layout.go`（+ `layout_test.go`） | **M8 自动排布**：`AutoPlaceBatch` 在 `canvas_apply` / `generate` 未指定坐标或坐标重叠时按同批连线拓扑自动分列落位、绝不叠压 |
| `backend/internal/council/domain/checklists/reviewer.txt` | **M8 三角评审**：新增「审片员」角色清单（字幕隐患 / 隐性悬空 / 嘴型冲突 / 参考图重复 / 多余否定词），与编剧、导演三方并行评审 |
| `backend/internal/workflow/domain/validate_canvas.go`（+ `_test.go`）、`backend/internal/agent/tools/validate_canvas.go`、`backend/desktop/taihang_validate.go` | **M8 缺口 B**：建图确定性校验（评审连线、首尾帧、时长与模型上限、多镜头全部连入 smartcut 时间线），提供只读 HTTP 接口与 `validate_canvas` / `xtv_validate_canvas` 工具 |
| `backend/migrations/09004_qc.sql`、`backend/internal/qc/`、`backend/desktop/taihang_qc.go`、`frontend/utils/qc.ts`、`stores/qc.ts`、`components/taihang/QcNodeChip.vue`、`QcDrawer.vue` | **M8 缺口 A**：出片后 `ffbin` 3×2 抽帧联系表 + 物理机检 + 视觉评分择优 + 人工通过 / 退回修改建议闭环。接口已进 OpenAPI 契约（不再走 `notInContract` 白名单）；Snowflake id 按统一契约输出字符串；`qc/inspect` 可能调用付费视觉模型，要求 generate 权限。**收口轮**：联系表不入库 base64——存成 purpose=`qc_sheet` 的媒体对象（`sheet_media_id`），`qc/app/sheet_store.go` 是媒体服务 → SheetStore 的唯一适配器（桌面装配与集成测试共用）；删除保护走计算式引用（`qcrepo.MediaReferences`，装配注册进媒体服务，与其它域同一套）；重跑质检换新图、旧图在改指之后软删 |
| `backend/internal/qc/app/ffprobe_sheet_test.go`、`backend/internal/qc/app/integration/qc_chain_test.go` | **QC 真实链路测试**：真 ffmpeg 抽帧（彩色 testsrc / 纯黑 / 坏文件）；真库 + 真媒体服务（内存 S3）+ 真 ffmpeg 全链路——联系表进对象存储、引用保护拦删除、重跑保人审、旧图软删、approve/reject 落库 |
| `taihang/scripts/doctor.ps1` | 环境自检（Go / Node / pnpm / wails3 / ffmpeg / 内嵌 PG / 字体 / NSIS），只读；FAIL 退出码 1。⚠️ 中文脚本必须带 UTF-8 BOM 保存（PS5.1 无 BOM 按 ANSI 读）；函数名别用单字母 `R`——是 Invoke-History 的内置别名，别名优先级压过函数 |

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
| `desktop/assemble.go` | 构造闸门服务、接入生成域与取消器、挂载路由。**M3**：目录同步协议之后装入评审会模型（`installCouncilModel`）；构造评审会服务并把它的机检与评审结论接到闸门（`SetLinter`、`SetCouncil`）；挂载评审记录接口。**AgentGo 发言适配器**：构造评审会时多传一个参数——出网策略开关 `cfg.Dev.AllowPrivateNetwork`（AgentGo 在本机，适配器用它建传输层）。**M5**：技能管理服务建好后调用 `installGateSkill`（3 行，写入 Agent 技能「视频出片」）。**M6**：路由建好前 `newExtGateway(...)`、`extGW.router = r`（2 行）；`/api/v1` 里挂 `extGW.mount`（4 行，带 `RequireUser` 与工作区上下文）——外部智能体网关，见 §2。**M7**：`r.Use(approveGuardFromEnv())`（1 行，批准口令中间件，见 §2） |
| `desktop/background.go` | 执行器接守卫；每分钟一次过期与修复扫描。**M3**：`buildProvider` 里用 `council.Wrap` 把评审会模型的任务截走（其余原样交给后面的路由）；每分钟一次评审会孤儿收尾 |

### 3.3 迁移与设置（platform）

| 文件 | 改动 |
|---|---|
| `platform/migrate/migrate.go` | `Up` 加 `goose.WithAllowMissing()`：`09xxx` 号段与上游后补的小号迁移能共存 |
| `platform/settings/settings.go` | 三个闸门键：`gate.enabled`、`gate.daily_budget_yuan`、`gate.expire_hours`；**M3** 五个评审会键：`council.model`（空 = 第一个可用文本模型）、`council.rounds`（3，1–5）、`council.critics`（`编剧,导演`）、`council.max_parallel`（2，1–4）、`council.lint_mode`（`enforce` / `warn` / `off`，默认 `enforce`）；**AgentGo 发言适配器**两个键：`council.agentgo_url`（默认 `http://127.0.0.1:8787`）、`council.agentgo_token`（密钥类，读回只给掩码）；`council.model` 可以填保留名 `agentgo` |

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

### 3.4+ 发行身份与更新（收口轮）

| 文件 | 改动 | 合并时注意 |
|---|---|---|
| `app/updater/check.go` | `DefaultFeed` 从上游 releases 地址改成默认空（var，可 ldflags 注入）：上游发布页发的是上游的包，拿它当更新源会把二开静默换回上游。空源时 `Latest` 报 `ErrNoFeed` 且**不发任何网络请求**；有了自己的发布仓库用 `-X …/updater.DefaultFeed=…` 注入恢复 | 上游若改更新器，别把 upstream feed 硬编码回来 |
| `README.md` / `README.en.md` | 下载表替换为二开说明（上游 releases 不含二开功能；自行源码构建；应用内更新默认关闭及恢复方法）；构建章节改成 Wails v3 现实（`build_desktop.ps1`、只有 Windows 迁移完）；功能清单的「自动更新」一行同步 | 合并上游 README 营销内容时保留二开说明块 |

### 3.5 契约（api）

| 文件 | 改动 |
|---|---|
| `api/errors.yaml` | 新增 `40990 GATE_DUPLICATE_LIVE`（HTTP 409）、`42290 GATE_OVERRIDE_REQUIRED`（HTTP 422），取 90 号段避开上游 |
| `api/openapi.yaml` | tag `gate`；8 个接口；`Gate*` 模型；`GenerationStatus` 与 `SmartcutGeneration.status` 枚举加 `awaiting_approval`。**M3**：tag `council`；接口 `GET /generations/{generationId}/council`（`getGenerationCouncil`）；模型 `CouncilStatus`、`CouncilVerdict`、`CouncilConfig`、`CouncilOpinion`、`CouncilRevision`、`CouncilRound`、`CouncilRun`；`GateLint` 的说明改成「评审会域的机检」。**M2b**：模型 `GateSpec`（时长、条数、计价单位 / 数量 / 单价、画幅、清晰度、音频）；`GateRecord` 加必有字段 `spec`。**M4**：接口 `GET /council/runs/{runId}`（`getCouncilRun`，参数 `CouncilRunId`，按评审记录号取，审批卡用）；`CouncilRun.note` 枚举加 `not_started`（准备阶段就被拒的会）；`getGenerationCouncil` 的说明补了「没开成的会也有记录」。**M8**：tag `qc`；接口 `GET /generations/{generationId}/qc`、`POST /generations/{generationId}/qc/inspect|approve|reject`；模型 `QcMachineIssue`、`QcRecord`、`QcReport`、`QcInspectRequest`、`QcDecisionRequest`、`QcDecisionResult`（出片后质检与人审；`inspect` 可能调用付费视觉模型，需要 generate 权限）。**收口轮**：`QcRecord.contactSheetB64` 改为 `sheetMediaId`——联系表存成 purpose=`qc_sheet` 的媒体对象（不进素材库），图像走受保护 `GET /media/{id}`，接口只回元数据 |

### 3.6 前端（frontend）

共 6 个文件，M2 约 40 行改动；**M4 只在其中的 `BaseNode.vue` 里又改了 4 处（8 行）**，没有新增文件；**M5 加了第 6 个：`utils/settingsNav.ts` 一行**（分区表里的「付费闸门」）。其余全部在新文件里（见 §2）。

| 文件 | 改动 | 为什么 | 合并时注意 |
|---|---|---|---|
| `utils/canvas.ts` | `GENERATION_STATUS_LABELS` 加 `awaiting_approval: "等待批准"` | 节点头部的状态词 | — |
| `stores/generation.ts` | ① 本地常量 `isAwaitingApproval` + `refreshGatePending()`（动态引入）；② `poll` 拆成 `poll`（单飞）+ `pollLoop`，等待批准时收手不轮询；③ `applyResponse`：离开等待批准要重新接上轮询，进入时通知闸门刷新；④ `restoreNode` 认 `awaiting_approval`；⑤ 新增导出 `refresh(id)` | 等待批准不是在跑，轮询要停；批准后要有人盯到终态；刷新页面后要重新跟踪 | ⚠️ **不许在这里静态 import `utils/gate` 或 `stores/gate`**：本文件在画布页首屏包里，闸门代码必须按需加载（实测静态引入 +3.6 KB gz，改成动态后 +2.0 KB gz） |
| `components/canvas/BaseNode.vue` | `defineAsyncComponent` 引入 `GateNodeOverlay`；在失败遮罩那行前加一行 `<component :is>`（`generation?.status === 'awaiting_approval'` 时显示）。**M4 又加 4 处（共 8 行：+7 −1）**：① `defineAsyncComponent` 引入 `CouncilNodeChip`、`CouncilFailedReason`；② `councilNode` 计算属性（文本节点且模型码是 `taihang_council`；`councilIsCouncilModel` 来自 Nuxt 对 `utils/councilModel.ts` 的自动引入，极小）；③ 紧跟在 `GateNodeOverlay` 那行之后一行 `<component :is="CouncilNodeChip">`（评审会节点有任务号时显示角标）；④ 失败层那一整行里 `<small>{{ generation.error }}</small>` 与「重试」按钮之间插入 `<component :is="CouncilFailedReason">`（这一行是**改**不是加，合并冲突时最容易撞上） | 节点上直接批准 / 取消；评审会节点上看进度、失败时看真实原因 | 插在 `failed` 遮罩之前，别动其余遮罩的顺序。⚠️ **不许在这里静态引入 `stores/council` 或 `utils/council`**（画布首屏包；只有 `utils/councilModel.ts` 可以） |
| `components/canvas/ParamPanel.vue` | 「生成」按钮 `:disabled` 加 `awaitingApproval`，`:title` 说明原因；`generate()` 的 catch 里先交给 `gateHandleAcceptError` | 等批准期间不能再点；40990 要引导去批准已有任务而不是报「生成失败」 | catch 里这一行要在原有错误处理之前 |
| `app.vue` | 模板里加一行 `<LazyTaihangGatePendingBadge />` | 全站徽标，不依赖当前页面 | 上游若给 `app.vue` 加了 `<script>`，注意不要把徽标放进条件块 |
| `utils/settingsNav.ts` | **M5**：`SETTINGS_SECTIONS` 里在「常规」前加一行 `{ key: "gate", path: "/settings/gate", label: "付费闸门", … }` | 设置页侧栏的「付费闸门」入口（页面本身是新文件 `pages/settings/gate.vue`） | 上游往分区表加新项不冲突，保留这一行即可 |
| `utils/agentState.ts` | **收口轮**：删掉与 `utils/agentMessages.ts` 重复的 `AgentMessage/AgentStep/AgentCard/AgentTurn` 四个类型导出，改为 type-only import | Nuxt 自动导入重名警告（且可能解析错来源）；唯一导出点是 `agentMessages.ts` | 上游若再加重复导出，继续收编到 agentMessages |
| `stores/agent.ts` | **收口轮**：`AgentTurnLedger` 导出同样收编；消息类型改从 `~/utils/agentMessages` import | 同上 | — |
| `scripts/director-bundle-check.mjs` / `scripts/smartcut-bundle-check.mjs` | **收口轮**：基线路径从 `../..` 修正为脚本同目录。原来落在仓库外的 `docs/agent/*/evidence/`（docs 根本不在版本库），基线永远无法提交，CI 门禁在设计上就不可能成立——这正是它一直没进 CI 的根因。基线已记录并入库（`frontend/scripts/bundle-baseline.*.json`），CI Ubuntu 腿在 build 后跑两个检查 | 上游若改脚本注意保留仓库内基线路径 |
| `utils/canvas.ts` | **SOTA-2**：① `newNodePosition` 旁加 `findFreeNodePosition`（行优先宽网格+碰撞扫描，收口轮落位修复）；② `ruleOf` 旁加 `connectionVerdict`（拖拽连线即时裁决：自连/重复/规则表 pairwise，模式数量约束仍归服务端终审） | 都是纯函数追加，不改既有函数行为 | 合并时注意 `connectionVerdict` 依赖 `ruleOf` 的字段归一 |
| `components/canvas/CanvasBoard.vue` | **SOTA-2**：`isConnectionValid` + VueFlow 挂 `:is-valid-connection`——拖拽过程即时反馈，松手前就知道连不连得通（此前落线后才服务端报错）；import 加 `connectionVerdict`。**收口轮**：`addNode` 落位换 `findFreeNodePosition` | 上游若改 connect 流程注意保留 isValidConnection 绑定 |
| `components/canvas/ParamPanel.vue` | **SOTA-3**：`requestInputs` 换共享装配 `buildRequestInputs`（utils/generationRequest）——级联执行器与面板同源，输入构造全项目一处 | 逻辑等价搬运，无行为变化 | 上游若改输入装配，注意真正的构造处在 utils/generationRequest.ts |
| `components/canvas/CanvasViewTools.vue` | **SOTA-3**：级联重跑按钮（Workflow 图标，整理画布旁）+ `cascade` emit + `cascadeRunning/cascadeProgress` props | 纯展示组件，动作仍抛给 CanvasBoard | 上游若改工具条注意保留 cascade emit 连线 |
| `stores/cascade.ts`（新增）/ `utils/canvasCascade.ts`（新增）/ `utils/generationRequest.ts`（新增） | **SOTA-3** 级联执行：规划器（脏+自脏+失败者，深度序拓扑）+ 执行器（逐节点现构造请求、等终态、断点续跑语义）+ 共享输入装配 | 太行新增文件 | —— |

### 3.7 桌面壳：Wails v2 → v3.1.0（M5）

用户要求换 v3 正式版。**只动桌面壳，不动后端与前端业务代码**：前端仍用 v2 时代的 `window.go` / `window.runtime` 接口，由新增的垫片接上 v3 运行时（`utils/desktopBridge.ts` 及其调用方一行未改）。

| 文件 | 改动 | 合并时注意 |
|---|---|---|
| `main.go` | 整体改写：`application.New`（资源处理器 + 中间件链、服务、单实例、自己的信号处理）；窗口 `NewWithOptions`；关窗口钩子 `WindowClosing`（取消 → 询问 → 自己 `quit`）；四按钮询问用 `Dialog.Question`；`/wails/runtime.js` 由 `runtimeJS` 中间件补上；`XTV_WEBVIEW_DEBUG_PORT` 打开 WebView2 调试口（排错用） | 上游若改 `main.go`，以业务装配（`boot`、`CloseGuard`、更新器）为准手工合入 |
| `app/save.go` | `SaveMiddleware()` 改用 v3 的 `Dialog.SaveFile()`；内部 `saveMiddleware(dialog)` 与测试不变 | — |
| `go.mod` / `go.sum` | `wails/v2 v2.17.1` → `wails/v3 v3.1.0` | 合并后 `go mod tidy` |
| `Makefile` | `package` 目标的 `wails build` 换成 `taihang/scripts/build_desktop.ps1`（仅 Windows；其他平台报错说明未迁移） | macOS / Linux 的 v3 构建（CGO、签名、公证）**本分支没做** |
| `.github/workflows/ci.yml` / `.github/workflows/release.yml` | CI push 覆盖 `taihang` 分支；构建矩阵收敛到 Windows；`wails build` v2 换成 `taihang/scripts/build_desktop.ps1`，release 显式注入版本 / commit / buildTime；CI 另外跑 Windows 安装包 smoke，防止 exe 能编但 NSIS 包装坏掉；Ubuntu 腿在 `nuxt build` 后跑 director / smartcut 两个首屏包体积预算（基线在仓库内） | 这不是放弃三平台的决定，只是承认 v3 macOS / Linux 尚未迁移；移植时恢复矩阵并共用同一构建脚本或平台脚本 |
| `build/package.sh` | Windows 安装包图标路径从不存在的 `icon.ico` 改成实际存在的 `appicon.ico`；`makensis` 显式 `-INPUTCHARSET UTF8`（NSIS 3 不会只靠 `Unicode true` 正确识别无 BOM 的 UTF-8 中文脚本）；三处「先 wails build」的报错文案改成 v3 现实 | 上游品牌资源合并时注意不要回退成旧图标名；不要删掉输入编码参数 |
| `.github/workflows/probe.yml` | v2 `wails build` 换成同一构建脚本加 `-Tags 'production probe'`；矩阵收敛到 Windows（Linux 腿的 v3 链未迁移）；`XTV_PROBE` 提到 job 级 env（脚本内的 `pnpm generate` 继承它） | 手动触发的诊断 workflow；迁移 macOS / Linux 时一并恢复 |
| `wails.json` | **删除**。v3 不用它（`generate syso` 与 `go build` 都不读，实测），留着只会让后来者以为 v2 CLI 还能用 | 上游若改它直接忽略 |

新增文件（全部不碰上游）：

| 路径 | 作用 |
|---|---|
| `app/service.go` | `ServiceStartup`：v3 把 `App` 当服务启动时转调原来的 `Startup(ctx)`；绑定方法全名 `github.com/li904338203/xtv/app.App.<Method>` |
| `app/static.go`（+ `static_test.go`） | `StaticWithSPA`：先按文件返回前端产物，没有再回 `index.html`；固定 `.js/.css/...` 的 MIME。**v3 的 `Assets.Handler` 就是全部**，不自己提供静态文件会得到「首页能开、脚本样式全 404」的黑屏；Windows 注册表把 `.js` 登记成 `text/plain` 时模块脚本会被浏览器拒绝 |
| `frontend/utils/hostRuntime.ts`（+ `.test.ts`）、`frontend/plugins/00.host.client.ts` | 垫片：在宿主页（`wails.localhost` / `wails:`）动态 `import("/wails/runtime.js")`，把 `window.go.app.App.*` 接到 `Call.ByName`，`window.runtime.EventsOn / BrowserOpenURL` 接到 `Events.On` / `Browser.OpenURL`；浏览器里是空操作 |
| `build/windows/{wails.exe.manifest,info.json,appicon.ico}` | Windows 清单（Common-Controls v6：关窗口询问的四个自定义按钮靠它，缺了会退回两按钮 MessageBox）、版本信息、图标 |
| `taihang/scripts/build_desktop.ps1` | 前端 `pnpm generate` → `wails3 generate syso` → `go build -tags production -ldflags "-H windowsgui"`；syso 编完即删。工具链可移植：`-Wails3` / `XTV_WAILS3` 指定，未指定自动安装固定 v3.1.0 到 `build/bin/tools`；版本 / commit / buildTime 可由 CI 与 release 显式注入 |
| `taihang/scripts/cdp_eval.mjs`、`win_front.ps1` | 排错：连 WebView2 调试口执行表达式 / 刷新抓控制台 / 直接截页面（`SHOT=`），不依赖窗口在前台 |

## 4. 生成产物（不手工合并，合并后重新生成）

运行 `taihang\scripts\gen.ps1` 重新生成：

- `backend/internal/transport/apigen/api_gen.go`
- `backend/internal/transport/errcode/errcode_gen.go`
- `packages/api-client/src/generated/api.ts`
- `packages/api-client/src/generated/errors.ts`

## 5. 合并上游的步骤

1. `git fetch upstream`，在新分支上 `git merge upstream/main`。
2. 冲突只会出现在 §3 的文件里；按各表「合并时注意」解决。生成产物的冲突一律取任意一边，再跑 `gen.ps1` 覆盖。
3. 迁移：上游新增的 `00xxx` 号迁移与我们的 `09001`、`09002`、`09003` 共存（`WithAllowMissing`）；表数断言（`migrate_integration_test.go`，现为 122）要按合并后的实际数更新。同一个测试里「回滚 09001」、以及 `09003` 的规格列测试，都是一路回滚到该版本也退掉为止（`Down` 只退最新一条），不要改回写死「退一次」。
4. 跑 `go build ./...`、`go vet ./...`，再跑闸门集成测试与桌面端到端（`taihang\scripts\verify_gate.ps1`）。
5. 合并后**重新审计状态词**：上游若新增了读生成状态的代码，对照 §3.4 的做法确认它对 `awaiting_approval` 正确。
6. 前端：`pnpm exec vitest run`、`pnpm exec nuxt typecheck`、`pnpm exec eslint .`，再起浏览器冒烟（`smoke_gate_up.ps1 -Nuxt -FreshData` → `node taihang\scripts\e2e_gate_ui.mjs` → `node taihang\scripts\e2e_council_ui.mjs` → `smoke_gate_down.ps1`）。**界面断言必须在真浏览器里跑**：单测里 `gateFormatFen` 没错，也没拦住「已批准 未设单价 / 不限」这种读不通的文案。vitest 单独跑只要几秒，**不要和 eslint 并行**（并行时偶发 3 个超时失败）。

## 6. 待办补丁（后续里程碑）

| 里程碑 | 文件 | 改动 |
|---|---|---|
| M5 | 设置界面（闸门预算 / 单价、评审会五个键、AgentGo 地址与令牌） | 优先做成新页面或 `components/taihang/` 下的新组件；只有必须在上游设置页里加入口时才用掉最后一个名额。⚠️ 密钥项（`council.agentgo_token`）读回只有掩码，界面不能把没改过的掩码当新值回传 |
| M5 | Wails 桌面构建 | 构建脚本与资源在 `taihang/` 下；随这次构建跑一次 `frontend/scripts/director-bundle-check.mjs`（本分支没有它的基线文件，要先 `--record` 或手工比对 M4 前后的画布页静态包体积） |

（M4 已完成，没有占用名额，见 §1。）

## 7. 改名：tabtv → xtv（2026-11-30）
8. 系列（连续剧）功能（2026-12-01）

用户决定「全改、不留兼容」。这一步**不计入补丁预算**，但它改变了合并上游的做法，务必读完。

### 7.1 改了什么

| 类别 | 旧 | 新 |
|---|---|---|
| Go 模块路径 | `github.com/li904338203/tabtv`、`.../tabtv/backend` | `github.com/li904338203/xtv`、`.../xtv/backend`（约 700 个上游 `.go` 文件的 import 随之改变） |
| 前端包名 | `@tabtv/api-client`、`@tabtv/ui`、`@tabtv/web` | `@xtv/...` |
| 可执行文件、窗口标题、安装器 | `tabtv.exe`、`tabtv.nsi`、`tabtv.desktop` | `xtv.*` |
| 数据目录 | `%APPDATA%\tabtv`、`tabtv.json`、`tabtv.conf` | `%APPDATA%\xtv`、`xtv.json`、`xtv.conf` |
| 内嵌数据库 | 用户 / 库名 `tabtv` | `xtv`（⚠️ 旧数据目录里的库叫 tabtv，不会被新版识别，见 7.3） |
| 环境变量 | `TABTV_DATA_DIR`、`TABTV_PG_HOME`、`TABTV_WEBVIEW_DEBUG_PORT` 等全部 `TABTV_*` | `XTV_*`（不读旧名） |
| 外部智能体工具 | `tabtv_list_projects` 等 7 个 | `xtv_*` |
| 项目包后缀、设置导出格式 | `.tabtv.zip`、`format:"tabtv.settings"` | `.xtv.zip`、`"xtv.settings"`（旧导出文件不能导入） |
| 开发目录 | `D:\tabtv`、`F:\tabtv_fast` | `D:\xtv`、`F:\xtv_fast` |
| AgentGo 侧 | `internal/declaredtool/tabtv_manifest_test.go`、`TABTV_TOOLS_JSON` | `xtv_manifest_test.go`、`XTV_TOOLS_JSON` |
| `D:\AI短剧` 下的旧探针 | `taihang-gateway\scripts\*tabtv*`、`studio\gateway_spike\tabtv_*.json` | 同名换 `xtv` |

### 7.2 刻意没改的

| 项 | 原因 |
|---|---|
| `build/fetch-third-party.sh` 里 ffmpeg / pg 预编译包的 `…tabtv…` 下载地址 | 那是真实存在的上游发布页，改了就下载不到。（README 的下载表曾经是同一类，**收口轮已删**：它指给用户的上游包不含二开功能，比没有更误导；ffmpeg / pg 是构建输入不是用户产物，两回事） |
| git remote `upstream`（github.com/li904338203/tabtv） | 它就是上游 |
| `D:\AI短剧\docs\太行tabtv二开_*.md` 历史文档的文件名和正文 | 是当时的记录；文档里的 `D:\tabtv`、`TABTV_*`、`tabtv_*` 读作旧名。新增文档用 xtv |
| `D:\AI短剧\.cache\tabtv_src`（上游快照，remote `snapshot` 指向它） | 只读参照物 |

### 7.3 对已有数据的影响

用户确认：旧数据不需要保存，当作新项目。旧名数据目录（库名、状态文件都叫 tabtv）新版不认；开发机上的 `F:\xtv_fast\real\data` 已删除，其余测试数据已重建。没有 `%APPDATA%\tabtv`，没有真实用户数据受影响。不提供迁移。

### 7.4 合并上游的新做法（取代 §5 第 1～2 步的直接合并）

上游每个 `.go` 文件的 import 都是 `tabtv`，直接 `git merge upstream/main` 会在几百个文件上冲突。改成：

1. `git fetch upstream`，把 `upstream/main` 检出到一个临时目录（`git worktree add D:\xtv\merge_tmp upstream/main`）。
2. `pwsh -NoProfile -File taihang\scripts\rename_xtv.ps1 -Path D:\xtv\merge_tmp`（规则同本次；保护外部网址与历史文档名；幂等）。
3. 在临时目录里提交，再在 `taihang` 分支上 `git merge <那个提交>`。这时冲突只剩 §3 里真正的逻辑改动。
4. 之后照 §5 第 3 步起走。

### 7.5 验证

| 项 | 结果 |
|---|---|
| 全量替换 | 916 个文本文件改动；文件名改 6 个（含 AgentGo 侧 1 个）；`git status` 只有修改与 4 个改名的新旧文件，没有误删 |
| 前端 | vitest 143 个文件 / 1812 条全过；`pnpm generate`（含类型检查）通过；pnpm 工作区的 2989 条 junction 重指到新目录 |
| 后端 | `go build ./...`、`go vet`、`gofmt` 干净；`go test ./desktop/`（454 秒）、`platform`（含 pgembed 205 秒）、`council`、`agent` 全过 |
| 桌面版 | 重新构建（前端 627 秒 + 编译 28 秒）→ `xtv.exe` 76.4 MB；设 `XTV_DATA_DIR` 启动，进到设置页，新数据目录里生成 `xtv.json`，关窗后进程与 postgres 都退干净 |
| 改名脚本 | `rename_xtv.ps1` 在样例目录验证：改代码、保护网址与历史文档名、跳过 node_modules、改文件名；对当前仓库再跑为 0 改动 |

## 8. 系列（连续剧）功能（2026-12-01）

文件夹 = 系列，一集 = 文件夹里的一个项目（一块画布）；系列设定（梗概 / 精简记忆 / 全剧圣经 / 角色卡）存库，智能体每轮自动读取，并可用 `series_update` 工具写入。

### 8.1 新增文件

| 路径 | 作用 |
|---|---|
| `backend/migrations/09005_series.sql` | `folder` 加 `is_series / logline / bible / memory`；`project` 加 `episode_no`；新表 `series_character` |
| `backend/internal/canvas/repo/series.go`、`app/series.go`、`transport/series.go`（+ 测试） | 读写、校验与上限、`UpdateSeriesForProject`（按名建 / 复用文件夹并归入）、四个 HTTP 接口 |
| `backend/internal/agent/tools/series.go`（+ 测试） | `series_update` 工具（免费、编辑类、规划 / 执行态可用） |
| `frontend/pages/video/series/[folderId].vue` | 系列主页：总览 / 角色 / 分集，一键新建一集 |

### 8.2 对上游文件的补丁

| 文件 | 改了什么 |
|---|---|
| `api/openapi.yaml`（+ 两份生成产物） | 4 个路径、`Series*` 三个模式、`Folder.isSeries` |
| `backend/internal/canvas/repo/repo.go` | `Folder.IsSeries`，列表 / 新建 / 重命名带出该列 |
| `backend/internal/canvas/transport/http.go` | `folderResp.isSeries`、挂载 `mountSeries` |
| `backend/internal/agent/app/{ports,runner,context,loop}.go` | `Series` 端口；提示词里「## 系列设定」一节 |
| `backend/internal/agent/domain/tools.go`、`tools/planning.go` | 登记第 10 个工具 `series_update`（测试里的工具清单同步更新） |
| `backend/internal/wiring/{agent,agent_tools}.go` | 适配器接线 |
| `backend/internal/platform/migrate/integration/migrate_integration_test.go` | 业务表数 123 → 124 |
| `frontend/pages/video/projects.vue`、`assets/css/main.css` | 系列文件夹角标、点击进系列主页、菜单「系列主页 / 设为系列…」 |

> 预算：此处新增的上游源文件补丁（canvas repo/transport、agent 6 处、wiring 2 处、projects.vue、main.css）按「用户明确要求的新功能」单列，不计入 §1 的 35 个。
### 8.3 主界面入口（同日补）

用户反馈「主界面没体现出来」后补：侧栏「系列」、创造页的系列选择条、创造时自动归入系列并编集号。

| 文件 | 改了什么 |
|---|---|
| `frontend/components/AppSidebar.vue` | 侧栏加「系列」项；系列页下「画布创造」不再一起高亮 |
| `frontend/pages/create.vue` | 挂 `SeriesPicker`；「空白画布」选了系列时也归入系列 |
| `frontend/components/agent/composer/AgentModeComposer.vue`、`utils/quickGenerate.ts` | 创造页发送带 `createProject.folderId` |
| `api/openapi.yaml`（+ 生成产物） | `AgentCreateSessionRequest.createProject.folderId` |
| `backend/internal/agent/transport/http.go`、`agent/app/service.go`、`wiring/agent_api.go` | 解析 `folderId`；建会话之前调 `JoinSeries`（可选接口，不动端口定义，测试替身不受影响） |
| 新增 | `components/taihang/SeriesPicker.vue`、`composables/useCurrentSeries.ts`、`pages/video/series/index.vue`、`canvas/app.Service.JoinSeries`（+ 集成测试） |
### 8.4 角色参考图（角色即资产）

| 文件 | 改了什么 |
|---|---|
| `backend/internal/canvas/app/series.go` | 保存角色时校验参考图：须是本工作区的图片；系列上下文写入每个角色的 mediaId 和「用 `{kind:"reference",referenceId}` 引用」的规则 |
| `backend/internal/canvas/repo/series.go` | `SeriesMediaReferences`：按 mediaId 反查哪些角色在用 |
| `backend/desktop/adapters.go` | 向媒体删除保护 / GC 注册「系列角色」引用检查器（被角色用着的图删不掉） |
| `frontend/pages/video/series/[folderId].vue` | 角色卡「参考图 n/8」：上传、从素材库选、移除 |
| 新增 `taihang/scripts/agent_run_page.js` | 在桌面页里驱动真实智能体跑一集（遇闸门即停，不批准） |
### 8.5 read_canvas 带出文本产物正文

| 文件 | 改了什么 |
|---|---|
| `backend/internal/generation/repo/node_latest.go` | `LatestByNode` 多查 `text_content` |
| `backend/internal/agent/app/ports_tools.go`、`wiring/agent_tools.go` | `NodeGeneration.OutputText` 贯通 |
| `backend/internal/agent/tools/read_canvas.go` | 输出 `generation.output.text` / `textTruncated`，描述里告知模型 |
| 测试 | `planning_test.go`（带出正文与截断）、`node_latest_integration_test.go`（真库） |
### 8.6 评审结论进 read_canvas

| 文件 | 改了什么 |
|---|---|
| `backend/internal/generation/repo/node_latest.go` | `LatestByNode` 左连 `council_run`，带出 verdict / 轮数 / BLOCKED 时的必改项 |
| `backend/internal/agent/app/ports_tools.go`、`wiring/agent_tools.go`、`agent/tools/read_canvas.go` | `councilVerdict` / `councilRounds` / `councilIssues` 贯通 |
| `backend/desktop/taihang_skill.go` | 视频出片技能 v3：以 councilVerdict 为准，BLOCKED 不提交，画布要像工作板 |
| 测试 | `planning_test.go`、`node_latest_integration_test.go`（真库） |