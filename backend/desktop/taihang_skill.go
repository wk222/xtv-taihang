package desktop

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	agentapp "github.com/li904338203/xtv/backend/internal/agent/app"
	agentdomain "github.com/li904338203/xtv/backend/internal/agent/domain"
	agentrepo "github.com/li904338203/xtv/backend/internal/agent/repo"
)

const gateSkillVersion = 3

// 【太行二开】Agent 技能「视频出片（先评审、再批准）」（M5）。
//
// 教 Agent 在这条分叉里怎么出一条视频：评审会节点 → 视频节点 → 受理后停在「等待批准」，批准只能用户点。
// 不放进 seed 的内置清单（那是上游文件），启动时幂等写入：code 已存在就不碰（用户改过、停用过都保持原样）。
// 技能 code 用 taihang_ 前缀，和上游内置技能、营销技能（mk_）分开。

const gateSkillCode = "taihang_video_gate"

// 太行技能的版本标记：写在正文末尾。启动时库里的正文带标记且版本比包里的旧 → 更新；
// 没有标记（用户改过正文）或版本不旧 → 一律不碰。
const skillMarkerPrefix = "<!-- taihang-skill v"

func skillMarker(v int) string { return fmt.Sprintf("%s%d -->", skillMarkerPrefix, v) }

// markerVersion 读出正文里的版本标记；没有标记返回 0。
func markerVersion(body string) int {
	i := strings.LastIndex(body, skillMarkerPrefix)
	if i < 0 {
		return 0
	}
	var v int
	if _, err := fmt.Sscanf(body[i+len(skillMarkerPrefix):], "%d -->", &v); err != nil {
		return 0
	}
	return v
}

type taihangSkill struct {
	in      agentapp.SkillInput
	version int
}

func taihangSkills() []taihangSkill {
	return []taihangSkill{
		{version: gateSkillVersion, in: agentapp.SkillInput{
			Code: gateSkillCode, Name: "视频出片（先评审、再批准）", Category: "视频生成",
			Description: "出一条视频的完整流程：先把提示词交给评审会改好，再建视频节点提交；提交后任务停在「等待批准」，" +
				"由用户在界面里核对并批准才会真正提交上游、产生费用。适合需要把关质量与花费的片子。",
			Tags: []string{"评审会", "批准", "视频", "把关"},
			Body: gateSkillBody + "\n\n" + skillMarker(gateSkillVersion),
			Steps: []agentdomain.SkillStep{
				{No: 1, Name: "弄清需求", Checkpoint: true},
				{No: 2, Name: "确认费用", Checkpoint: true},
				{No: 3, Name: "评审提示词", Checkpoint: false},
				{No: 4, Name: "提交视频", Checkpoint: false},
				{No: 5, Name: "等用户批准", Checkpoint: false},
			},
			Sort: 42,
		}},
		{version: baseSkillVersion, in: agentapp.SkillInput{
			Code: baseSkillCode, Name: "太行创作规则", Category: "画布与工作流",
			Description: "所有会话默认带上：可用技能与附属文档清单、提示词机检硬规则、参数写法、画布连线与工作流搭法、提交与收尾。",
			Tags:        []string{"太行", "规则", "工作流"},
			Body:        baseSkillBody + "\n\n" + skillMarker(baseSkillVersion),
			Sort:        5,
		}},
		{version: seriesSkillVersion, in: agentapp.SkillInput{
			Code: seriesSkillCode, Name: "连续剧规划", Category: "视频生成",
			Description: "多集内容：系列 = 文件夹、一集 = 一个项目。先用 series_update 写全剧设定（梗概、角色卡、圣经、记忆），" +
				"再一轮只展开一集，每集收尾更新进度；同一系列的每一集自动带上系列设定。",
			Tags: []string{"连续剧", "分集", "系列", "角色一致"},
			Body: seriesSkillBody + "\n\n" + skillMarker(seriesSkillVersion),
			Steps: []agentdomain.SkillStep{
				{No: 1, Name: "弄清规格", Checkpoint: true},
				{No: 2, Name: "定全剧圣经", Checkpoint: false},
				{No: 3, Name: "展开当前一集", Checkpoint: true},
				{No: 4, Name: "收尾并更新进度", Checkpoint: false},
			},
			Sort: 43,
		}},
	}
}

// installGateSkill 幂等写入太行的 Agent 技能（名字沿用 M5，assemble.go 里的调用不用动）。
func installGateSkill(ctx context.Context, admin *agentapp.SkillAdmin, operatorID int64, log *slog.Logger) error {
	all, err := admin.List(ctx)
	if err != nil {
		return fmt.Errorf("读取技能列表失败：%w", err)
	}
	for _, def := range taihangSkills() {
		var have *agentrepo.AdminSkill
		for i := range all {
			if all[i].Code == def.in.Code {
				have = &all[i]
				break
			}
		}
		if have == nil {
			saved, err := admin.Create(ctx, operatorID, def.in)
			if err != nil {
				return fmt.Errorf("写入技能 %s：%w", def.in.Code, err)
			}
			if _, err := admin.SetEnabled(ctx, operatorID, saved.ID, true); err != nil {
				return fmt.Errorf("启用技能 %s：%w", def.in.Code, err)
			}
			log.Info("太行技能已写入", "skill", def.in.Code, "version", def.version)
			continue
		}
		v := markerVersion(have.Body)
		if v == 0 && def.in.Code == gateSkillCode && strings.HasPrefix(have.Body, "# 视频出片（先评审、再批准）") {
			v = 1 // M5 写入的初版没有标记
		}
		if v == 0 || v >= def.version {
			continue // 用户改过正文，或已是新版：不碰
		}
		if _, err := admin.Update(ctx, operatorID, have.ID, have.Version, def.in); err != nil {
			return fmt.Errorf("更新技能 %s：%w", def.in.Code, err)
		}
		log.Info("太行技能已更新", "skill", def.in.Code, "version", def.version)
	}
	return nil
}

const gateSkillBody = `# 视频出片（先评审、再批准）

当前会话阶段：{{state}}。
本技能用于「一条视频要先把提示词改好、再由用户批准才提交」的流程。这个工作区里所有视频生成都经过付费闸门：任务受理后先停在「等待批准」，用户在界面里核对内容与估价并点「批准」，才会提交给上游、才会产生费用。你没有批准的工具，也不要想办法绕过。

## 什么时候用
- 用户要出一条视频，并且在意提示词质量、花费或成片风险时，用本技能。
- 只是改图、写文案、排分镜等不出视频的事，不用本技能。
- 要出多镜头长片时，先用「多镜头短片规划」把镜头拆好，再对每一镜按本技能的第 3~5 步提交。

## 步骤
1. 弄清需求（需要用户确认）：确认镜头内容、画幅、时长、用哪个视频模型、有没有台词。缺任何一项且会改变成片时，用 ask_user 一次问完。时长以模型目录为准：不同模型的单次最长时长不同，拿不准就用 quote 按计划时长报价，报不出来就是超了上限。
2. 确认费用（需要用户确认）：用 submit_plan 提交。写清要生成的内容与模型、时长；金额由平台报价，你不写价格。免费通道的模型单价是 0，照实说「该模型不收费」；用户若把这个模型设成了「免批准」，提交后会直接开始生成，不会停在等待批准。
3. 评审提示词：用 canvas_apply 建一个文本节点（model 填 taihang_council，prompt 写提示词初稿）、一个视频节点（model、画幅 aspect_ratio、时长 duration，prompt 留空），再 add_edge 从文本节点连到视频节点（连线让用户在画布上看清「评审定稿 → 视频」）。然后对文本节点调用 generate（operationCode=text2text，modelCode=taihang_council，wait=true）开评审会。会开完，用 read_canvas 读文本节点：generation.councilVerdict 是结论（READY = 通过，BLOCKED = 没通过），generation.output.text 是定稿，councilIssues 是没通过时的必改项。结论只看 councilVerdict，不要看定稿读起来顺不顺、也不要自己判断「大概过了」。
   - councilVerdict=READY：照常往下走。
   - councilVerdict=BLOCKED（轮数用完仍有必改项）：不准提交视频，也不准对用户说「评审通过」。先照 councilIssues 里的必改项把提示词改好：用 update_node 改文本节点的 prompt（画布上能看到改了什么），再对文本节点重新开一次评审会；这样最多再改一轮。还是 BLOCKED，就把 councilIssues 原样告诉用户，问用户是改需求重来、还是明确放行；不要自己把意见抹掉或换个说法蒙混。
   - 没读到 councilVerdict（空）：说明会还没开完或读取失败，不要提交，告诉用户情况。
   - 画布要像一张工作板，不要只放一个评审节点：保留 plan.md；评审节点标题写清是哪一镜、哪一版；每一镜一个评审节点 + 一个视频节点并连线；用角色参考图出片时，把「用了哪几张参考图（角色名）」写进视频节点标题或 plan.md，让用户在画布上就能看到依据；评审改过的提示词留在文本节点里，不要另起一个看不见的版本。
4. 提交视频：只有 councilVerdict=READY（或用户明确说「放行」）才可以。对视频节点调用 generate，wait=false，prompt 填上一步读到的评审定稿（原文，不要改写）。必须同时给 durationSec 和 params.duration，两者是同一个数：视频协议只读 params.duration，计价读 durationSec，只写一个会出现「按 5 秒出片、按 10 秒计价」的错位。画幅写在 params.aspect_ratio。
5. 等用户批准：generate 返回的状态是「等待批准」就是成功受理了（返回别的状态说明这个模型被设成了免批准，已经开始生成，按普通生成等结果即可）。告诉用户：任务已提交到待批准队列，在界面右上角的待批准徽标或视频节点上核对提示词、估价与评审结论后批准；批准前不会提交上游、不会花钱。然后结束本轮，不要轮询，不要重复提交同样的生成（会被拦下，提示已有一个在等批准）。

## 要求
- 提示词硬规则（闸门机检，不满足会被判错、要用户放行）：开头 220 字内写「画面无字幕、无文字水印」，结尾 160 字内再写一次；不用引号包台词；不用肯定语气写「探头、扒着、悬空、悬浮」，写「四脚着地站在地面」；用了参考音频必须写「说话者嘴巴持续明显开合对口型」。
- 提示词里不写台词原文、素材地址、费用；台词原文只放在需求里。评审会按这个约定检查，提示词里没有台词是正确的。
- 同一条视频只提交一次。被告知「已有同样内容在等待批准」时，把那一条指给用户，不要改几个字再提交。
- 用户驳回或批准过期后，才可以按新的理由重新提交。

## 总结
- 第一句说「已提交到待批准队列，等你批准后才会生成」，再列出模型、时长、画幅与评审结论（评审结论照抄 councilVerdict：READY 才能写「通过」，用户放行的要写明「评审未通过，按你的放行提交」）。
- 你没有看过成片：不要声称视频里一定出现了什么画面、动作或台词。
- 不要说「已经批准」「已经出片」，除非用户明确告诉你批准过、且任务状态是成功。
`
