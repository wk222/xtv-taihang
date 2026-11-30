package domain

import (
	_ "embed"
	"strings"
)

// 评审员、修改员的指令与清单。
//
// 沿用 comfy/taihang_core/prompts.py（来自 tools/design_loop.py 里已验证过的版本）：
//   - 台词原文、素材地址、费用不进提示词，也不由评审提；
//   - 参考图 / 音频映射以需求单为准，不得编造需求单没给的内容；
//   - 机器预检（机检）已覆盖的不重复评。
//
// 与原型的两处差异（改动即升 Version）：
//   - 导演清单去掉「素材可达」「费用与上限」两条：前者要联网探活公网地址、后者要查账本与尝试次数，
//     纯文本评审员判断不了；这两件事归闸门的批准界面（估价、预算）与人，不问模型；
//   - 「机器预检已覆盖」的清单去掉「参考图数量」：当前的机检没有这一条，写上会让评审员以为有人管而放过。

//go:embed checklists/screenwriter.txt
var screenwriterChecklist string

//go:embed checklists/director.txt
var directorChecklist string

//go:embed checklists/reviewer.txt
var reviewerChecklist string

// 评审角色：名称 → 清单。顺序即默认的发言顺序与记录里的排列顺序。
var criticRoles = []struct{ Name, Checklist string }{
	{"编剧", screenwriterChecklist},
	{"导演", directorChecklist},
	{"审片员", reviewerChecklist},
}

// AllCritics 全部内置评审角色（按默认顺序）。
func AllCritics() []string {
	out := make([]string, 0, len(criticRoles))
	for _, c := range criticRoles {
		out = append(out, c.Name)
	}
	return out
}

// Checklist 取一个评审角色的清单。
func Checklist(role string) (string, bool) {
	for _, c := range criticRoles {
		if c.Name == role {
			return strings.TrimSpace(c.Checklist), true
		}
	}
	return "", false
}

// ParseCritics 解析角色名单（逗号、顿号、空格都行）：去重、过滤没有清单的名字、保持内置顺序；
// 一个都没有时用全部。
func ParseCritics(s string) []string {
	want := map[string]bool{}
	for _, f := range strings.FieldsFunc(s, func(r rune) bool {
		return r == ',' || r == '，' || r == '、' || r == ';' || r == '；' || r == ' ' || r == '\t' || r == '　'
	}) {
		want[strings.TrimSpace(f)] = true
	}
	var out []string
	for _, name := range AllCritics() {
		if want[name] {
			out = append(out, name)
		}
	}
	if len(out) == 0 {
		return AllCritics()
	}
	return out
}

// ReviserRole 修改员的名字（记录里显示）。
const ReviserRole = "视频提示词设计师"

// ReviserInstruction 修改员的系统指令。
const ReviserInstruction = "你是视频提示词设计师。输出给视频模型的完整提示词，只输出提示词本身，不要解释。\n" +
	"写法要求：1) 开头第一段写无字幕声明，结尾再写一次；2) 每条禁令全文只写一次（无字幕声明除外），" +
	"不要在没有栏杆/人的镜头里提栏杆、人；3) 台词原文、素材地址、费用都不得出现在提示词里；" +
	"4) 参考图、参考音频的映射以需求单为准，不得增删改写，不得编造需求单没给的内容；" +
	"5) 每个镜头只写一个主体动作和一个镜头运动，空间关系说清楚（谁在谁前后左右、在地面还是台阶上）。"

const reviewerBase = "提示词按设计就不含台词原文、素材地址、费用，这三类不要提；" +
	"台词原文只在需求单里：提示词里没有台词是正确的，不要因此提意见，更不要要求把台词补进提示词，" +
	"核对台词字数与口吻只看需求单；需求单没给台词原文时，台词类条目视为通过。" +
	"机器预检已覆盖字幕声明、引号台词、悬空词、口型要求，也不要重复。" +
	"只评你清单里的条目，清单没有的不要提新要求。"

const criticFormat = "只输出一个 JSON 对象，不要任何其它文字：\n" +
	`{"pass": true 或 false, "issues": ["位置 - 问题 - 建议改法", ...], "suggestions": ["位置 - 建议", ...]}` + "\n" +
	"只有违反清单、必须修改的才放进 issues；可改可不改的放 suggestions，不影响通过。" +
	"pass 为 true 当且仅当 issues 为空。"

const reviseAddendum = "逐条处理与提示词内容有关的必改项；涉及台词原文、素材地址、费用的忽略。" +
	"改后重新输出完整提示词（只输出提示词），长度不要超过原稿。"

// CriticSystem 评审员的系统指令。
func CriticSystem(role string) string {
	if role == "审片员" {
		return "你是严格的短剧审片员，专职按过往实战踩坑清单逐条排雷。" +
			"机器预检只查字面关键词，你必须从画面风险与语义层面核查字幕隐患、悬空穿模、嘴型声画冲突、参考图重复绑定与多余否定词。" +
			"台词原文只在需求单里：提示词里没有台词是正确的，不要要求把台词补进提示词；需求单没给台词原文时，台词类条目视为通过。" +
			"只评你清单里的条目，清单没有的不要提新要求。"
	}
	return "你是严格的短剧" + role + "评审。" + reviewerBase
}

// CriticUser 评审员的用户消息：需求单（评审依据）、清单、待评方案、输出格式。
func CriticUser(brief, checklist, plan string) string {
	return "需求单（评审依据）：\n" + brief + "\n\n" +
		"你的清单：\n" + checklist + "\n\n" +
		"待评审提示词：\n" + plan + "\n\n" +
		criticFormat
}

// ReviserUser 修改员的用户消息：按评审意见修改。
func ReviserUser(brief, plan, feedback string) string {
	return "需求单：\n" + brief + "\n\n当前提示词：\n" + plan + "\n\n评审必改项：\n" + feedback + "\n\n" + reviseAddendum
}
