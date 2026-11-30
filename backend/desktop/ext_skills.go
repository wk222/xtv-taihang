package desktop

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/li904338203/xtv/backend/internal/transport/errcode"
	"github.com/li904338203/xtv/backend/internal/transport/httpx"
)

// 【太行二开】给外部智能体（AgentGo）的技能导出。
//
// 站内技能（taihang_skill.go 的 gateSkillBody）写的是站内工具名与流程（ask_user / submit_plan / generate wait=true），
// 外部智能体没有这些，直接拿去会让它调不存在的工具。这里给同一件事的外部版：用 `xtv_*` 工具、
// 提交后靠 xtv_generation_status 看进度。两份正文各自成文，但「不能丢的规矩」由测试钉住同一组短语
// （taihang_skill_test.go / ext_tools_e2e_test.go 的 TestExtSkills_规矩与站内版一致）。
//
// 用法：GET /api/v1/ext/skills 列出；GET /api/v1/ext/skills/{code}/SKILL.md 取带 front matter 的文件，
// 放进 AgentGo 的技能目录即可。

type extSkill struct {
	Code        string
	Name        string
	Description string
	Body        string
}

func extSkills() []extSkill {
	return []extSkill{{
		Code: gateSkillCode, Name: "视频出片（先评审、再批准）",
		Description: "用 xtv 出一条视频：先把提示词交给评审会改好，再提交视频；提交后停在「等待批准」，由用户在 xtv 界面里批准才会花钱。",
		Body:        gateSkillBodyExternal,
	}}
}

func (s extSkill) markdown() string {
	return fmt.Sprintf("---\nname: %s\ndescription: %s\n---\n\n%s", s.Code, strings.ReplaceAll(s.Description, "\n", " "), s.Body)
}

func mountExtSkills(r chi.Router) {
	r.Get("/ext/skills", func(w http.ResponseWriter, _ *http.Request) {
		items := []map[string]any{}
		for _, s := range extSkills() {
			items = append(items, map[string]any{"code": s.Code, "name": s.Name, "description": s.Description})
		}
		writeJSON(w, map[string]any{"items": items})
	})
	r.Get("/ext/skills/{code}/SKILL.md", func(w http.ResponseWriter, req *http.Request) {
		code := chi.URLParam(req, "code")
		for _, s := range extSkills() {
			if s.Code == code {
				w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
				_, _ = fmt.Fprint(w, s.markdown())
				return
			}
		}
		httpx.Fail(w, req, httpx.Errf(errcode.NotFound, "没有这个技能"))
	})
}

const gateSkillBodyExternal = `# 视频出片（先评审、再批准）

本技能用于「一条视频要先把提示词改好、再由用户批准才提交」的流程，用 xtv 的工具完成。xtv 里所有视频生成都经过付费闸门：任务受理后先停在「等待批准」，用户在 xtv 界面里核对内容与估价并点「批准」，才会提交给上游、才会产生费用。你没有批准的工具，也不要想办法绕过。

## 什么时候用
- 用户要出一条视频，并且在意提示词质量、花费或成片风险时，用本技能。
- 只是改图、写文案、排分镜等不出视频的事，不用本技能。

## 步骤
1. 弄清需求：先向用户确认镜头内容、画幅、时长、用哪个视频模型、有没有台词，缺任何一项且会改变成片时一次问完。不同模型的单次最长时长不同，拿不准就用 xtv_estimate 按计划时长报价，报不出来就是超了上限。
2. 确认费用：告诉用户要生成的内容、模型、时长，以及 xtv_estimate 给出的估价（金额以估价为准，你不要自己写价格），等用户同意再继续。免费通道的模型单价是 0，照实说「该模型不收费」；用户若把这个模型设成了「免批准」，提交后会直接开始生成，不会停在等待批准。
3. 评审提示词：先 xtv_create_project（或用用户给的项目），再用 xtv_canvas_apply 建一个文本节点和一个视频节点，并 add_edge 从文本节点连到视频节点（让用户在画布上看清「评审定稿 → 视频」）。然后对文本节点调用 xtv_generate（operation=text2text，modelCode=taihang_council，text 填提示词初稿）开评审会，用 xtv_generation_status 等它完成，再 xtv_read_canvas 读出文本节点的产出，那就是评审定稿。
   - 结论是通过：照常往下走。
   - 结论是没通过（轮数用完仍有必改项）：把评审指出的问题原样告诉用户，问用户是改需求重来、还是明确放行；不要自己把意见抹掉或换个说法蒙混。
4. 提交视频：对视频节点调用 xtv_generate，text 填上一步读到的评审定稿（原文，不要改写）。必须同时给 durationSec 和 params.duration，两者是同一个数：视频协议只读 params.duration，计价读 durationSec，只写一个会出现「按 5 秒出片、按 10 秒计价」的错位。画幅写在 params.aspect_ratio。
5. 等用户批准：xtv_generate 返回的状态是「等待批准」（awaiting_approval）就是成功受理了（返回别的状态说明这个模型被设成了免批准，已经开始生成，按普通生成等结果即可）。告诉用户：任务已提交到待批准队列，在 xtv 界面右上角的待批准徽标或视频节点上核对提示词、估价与评审结论后批准；批准前不会提交上游、不会花钱。然后结束本轮，不要轮询，不要重复提交同样的生成（会被拦下，提示已有一个在等批准）。

## 脚本、分镜、时间线、成片
- 写脚本 / 分镜、建生成分组、排时间线、渲染成片、智能剪辑、导演台，用 xtv_api（method + path，接口清单在它的说明里，不在清单里的会被拒绝）。
- xtv_api 里没有批准、驳回、闸门策略、设置这类接口，提交生成也请用 xtv_generate；视频类产出照样停在「等待批准」。
- 渲染成片（POST /timelines/{id}/renders）与让模型出剪辑方案、翻译字幕会占用算力或模型额度：先告诉用户要做什么再调用，不要循环重试。

## 要求
- 提示词里不写台词原文、素材地址、费用；台词原文只放在需求里。评审会按这个约定检查，提示词里没有台词是正确的。
- 同一条视频只提交一次。被告知「已有同样内容在等待批准」时，把那一条指给用户，不要改几个字再提交。
- 用户驳回或批准过期后，才可以按新的理由重新提交。

## 总结
- 第一句说「已提交到待批准队列，等你批准后才会生成」，再列出模型、时长、画幅与评审结论。
- 你没有看过成片：不要声称视频里一定出现了什么画面、动作或台词。
- 不要说「已经批准」「已经出片」，除非用户明确告诉你批准过、且任务状态是成功。
`
