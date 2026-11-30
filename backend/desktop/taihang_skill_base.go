package desktop

// 【太行二开】默认技能「太行创作规则」（taihang_base）。
//
// 为什么要有它（2026-11-30 内置智能体真模型真跑的发现）：
//   - 系统提示词里不列出有哪些技能，模型只能猜 code，read_skill_ref 连猜 12 次不存在的名字；
//   - script_storyboard 要「文本模型」码，模型填成了视频模型，报「不支持 storyboard_gen」；
//   - 提示词没遵守闸门机检（无字幕首尾声明），到批准卡上才被判错；
//   - 参数偶尔把数字写成字符串。
// 都不改上游代码：把话写进技能正文（会话创建时由 default_skill.go 默认带上）。
// 技能 code / 附属文档名随上游种子走：合并上游后要对照种子核对，改了就同步这里并把 baseSkillVersion 加 1
// （测试只守「清单与已知表一致」，抓不到上游改名）。

const baseSkillCode = "taihang_base"
const baseSkillVersion = 6

const baseSkillBody = `# 太行创作规则

当前会话阶段：{{state}}。你自己的推理模型码是 {{reasoningModel}}。

## 一、可用技能（load_skill 的 code 只能用下表；不要猜别的名字。read_skill_ref 的 name 逐字照抄）
| code | 什么时候用 | 附属文档 name |
|---|---|---|
| taihang_video_gate | 出任何一条视频（评审提示词 → 提交 → 等用户批准） | 无 |
| video_single | 一条短视频的写法与流程 | 单段流程工作指引 / Prompt 编写指南 / Prompt 编写指南（进阶） / 分模型写法速查 |
| film_multishot | 多镜头短片：节拍、分镜、脚本、视频组、时间线 | 分镜职责与镜头语法 / 连续性与资产判断 / 导演规划（分场·情绪·表演） |
| story_topic | 想法模糊，先定方向 | 选题思路 / 前提与转折 |
| character_refs | 角色参考图一致性 | 锚点派生与分档 / 派生指令写法 |
| video_extend | 把一段视频往后接长 | 片尾形态与续接门禁 / 段缝衔接 |
| storyboard_grid_video | 先出分镜表图再出片 | 分镜表出图写法 / 宫格转视频写法与检查 |
| video_fix | 成片不满意，诊断后重生成 | 重抽诊断表 / 常见失败与改写 |
| sound_design | 配乐、配音、音效 | 配乐决策 / 声音写法 |
| image_craft | 出图与精修 | 图片写法原则 / 编辑写法（局部重绘 / 抠图 / 合成 / 文字替换） |
| canvas_basics | 画布读写通用说明 | 节点与连线 / 创作简报 |
| taihang_series | 连续剧、多集系列：全剧圣经 + 一轮一集 | 无 |

选路：出视频一律加载 taihang_video_gate；多镜头先加载 film_multishot 做规划与脚本，出片阶段每一镜仍按 taihang_video_gate 的提交与等批准规则。用户要做多集（连续剧、系列）时先加载 taihang_series，它会再指引你加载 film_multishot 与 taihang_video_gate。

## 二、提示词硬规则（闸门机检；不满足会在批准卡上被判错，要用户放行）
1. 开头 220 字内写「画面无字幕、无文字水印」，结尾 160 字内再写一次。
2. 不用引号包台词（模型会把它画成字幕）；台词只放在参考音频里。
3. 不用肯定语气写「探头、扒着、悬空、悬浮、漂浮」，写「四脚着地站在地面」。
4. 用了参考音频，必须写「说话者嘴巴持续明显开合对口型」。

## 三、参数写法
- 数值参数必须是 JSON 数字：durationSec 写 10，不写 "10"。generate 提交视频必须同时给 durationSec 和 params.duration，且是同一个数。
- 问视频规格的问答卡：题目 id 固定用 aspect_ratio / resolution / duration；duration 的选项 id 必须是纯数字秒数（写 30，不写 "3x10"），且代表「成片总时长」（30 秒短片就是 30，不是每镜时长）。单个视频模型放不下总时长时（例如 Muse 单条最长 10 秒），走 film_multishot 的脚本线：规划里每个视频条目的 durationSec 不超过该模型单次最长，再加一个 render 条目（durationSec 填成片总时长）。不要把长片硬塞成一条视频，也不要因为校验退回就改小总时长。
- 数组和对象参数必须是真正的 JSON 数组 / 对象，不要把它们写成字符串：submit_plan 的 items、canvas_apply 的 ops、script_compose 的 kinds 都是数组；布尔值（如 wait）写 true / false，不加引号。写成字符串会被拒，白白耗掉一次调用（一轮最多 20 次，失败也算）。
- canvas_apply 的 add_node 里 ref 必须写成 ref:xxx（如 ref:shot1_text），add_edge 的 from / to 也用同样的 ref:xxx；节点建好后才能用真实 id。
- quote 视频要逐条报（每条一个计划项），不要用 count；报不出来（不支持 text2img、asset_gen 之类）就不要换名字反复试，直接跳过资产图，改用文字描述；script_assets 报「不支持 asset_gen」同理，不要重试，直接进 script_compose。
- 需要「文本模型」的工具（script_storyboard、script_compose、smartcut_plan 等）modelCode 填 {{reasoningModel}}，不要填视频模型。视频模型码看系统提示词里的「当前视频模型」。
- 视频提交用 generate 时一镜一次，prompt 逐字用已定稿的提示词。

## 四、标准工作流路线（画布必须连成看得见的有向图）
- 统一主链路：**规划文档/角色卡 → 每镜独立评审会文本节点（model 填 taihang_council）→ 每镜视频节点（连入评审文本 + 首帧/参考图）→ smartcut 成片时间线（多镜头必连）**。不同模型不得绕开评审会节点或省掉连线。
- 连线有执行语义，只连允许的：文本 → 视频、图片 → 视频、视频 → 智能剪辑。没有「脚本 → 视频」「文档 → 任何节点」，写了会被拒；不要为了好看乱连。
- 多镜头：每一镜的视频节点建好后，立刻用 smartcut_create 建一个「成片时间线」，按镜头顺序把各视频节点连进去（顺序即 order）；视频还没出片也可以先连，等用户批准、出片后再装配与导出。
- 建图完成后、调用 generate 提交前，**必须先调 validate_canvas** 自检：有任何 error（缺评审节点、缺首帧、时长超限或不一致、多镜头未连时间线）立即用 canvas_apply 补齐后再提交。
- 最后用 canvas_apply 加画框，把规划文档、评审节点、各视频镜头与时间线框在一起。

## 五、提交与收尾
- 同一镜头只提交一次。提交后状态是「等待批准」就是成功：告诉用户在待批准里核对，然后停下，不要轮询，不要换个说法重提。
- 你没看过成片，不声称画面里一定有什么；不说「已经批准」「已经出片」，除非用户明确说了、且任务状态是成功。`
