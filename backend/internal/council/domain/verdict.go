package domain

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// 评审裁决：解析模型回复、汇总多位评审。
//
// 移植自 comfy/taihang_core/verdict.py。原则：**宁可拦、不可漏** ——
// 解析不了的回复、自相矛盾的回复（pass=true 但有 issues）一律按「不通过」处理。

// rawLimit 记进评审记录的模型原话上限（字符）。
const rawLimit = 4000

var thinkRe = regexp.MustCompile(`(?s)<think>.*?</think>`)

// extractJSON 从模型回复里取出第一个 `{` 到最后一个 `}` 之间的 JSON 对象
// （容忍代码围栏、前后废话、思考标签）。取不出返回 nil。
func extractJSON(text string) map[string]any {
	cleaned := thinkRe.ReplaceAllString(text, "")
	start, end := strings.Index(cleaned, "{"), strings.LastIndex(cleaned, "}")
	if start < 0 || end <= start {
		return nil
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(cleaned[start:end+1]), &obj); err != nil {
		return nil
	}
	return obj
}

// stringify 把 JSON 里的一项变成一行文字。
func stringify(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(x)
	}
	b, _ := json.Marshal(v)
	return string(b)
}

// asList 把 issues / suggestions 收成字符串列表：缺省 → 空；单个字符串 → 一项；数组 → 逐项去空白去空项。
func asList(v any) []string {
	out := []string{}
	switch x := v.(type) {
	case nil:
	case string:
		if s := strings.TrimSpace(x); s != "" {
			out = append(out, s)
		}
	case []any:
		for _, e := range x {
			if s := strings.TrimSpace(stringify(e)); s != "" {
				out = append(out, s)
			}
		}
	default:
		if s := strings.TrimSpace(stringify(v)); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// truthy 模型自称的 pass：布尔、数字、或「true / yes / pass / 通过 / 可提交」这几个词。
func truthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case float64:
		return x != 0
	case string:
		switch strings.ToLower(strings.TrimSpace(x)) {
		case "true", "yes", "pass", "通过", "可提交":
			return true
		}
		return false
	case []any:
		return len(x) > 0
	case map[string]any:
		return len(x) > 0
	}
	return false
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// ParseCriticReply 把一位评审的回复解析成裁决。plan 是被评审的那一版方案（用来记它的身份）。
func ParseCriticReply(role, text, plan string) Opinion {
	op := Opinion{Role: role, Issues: []string{}, Suggestions: []string{}, Raw: clip(text, rawLimit)}
	if strings.TrimSpace(plan) != "" {
		op.PlanHash = PlanHash(plan)
	}
	obj := extractJSON(text)
	if obj == nil {
		head := clip(strings.ReplaceAll(strings.TrimSpace(text), "\n", " "), 120)
		op.Issues = []string{fmt.Sprintf("评审回复无法解析为 JSON，按不通过处理：%s", head)}
		op.Note = "parse_error"
		return op
	}
	op.Issues = asList(obj["issues"])
	op.Suggestions = asList(obj["suggestions"])
	claimed := truthy(obj["pass"])
	switch {
	case claimed && len(op.Issues) > 0:
		op.Note = "模型自称通过但列了必改项，按不通过处理"
	case !claimed && len(op.Issues) == 0:
		op.Issues = []string{"评审判为不通过，但没有给出具体必改项"}
		op.Note = "pass=false 且无 issues"
	}
	op.Passed = claimed && len(op.Issues) == 0
	return op
}

// AllPassed 至少有一份裁决、且全部通过。
func AllPassed(ops []Opinion) bool {
	if len(ops) == 0 {
		return false
	}
	for _, o := range ops {
		if !o.Passed {
			return false
		}
	}
	return true
}

// Feedback 给修改员看的必改项：机检错误 + 未通过的评审的必改项。全部通过返回空串。
// 建议（suggestions）不进反馈：可改可不改的不该逼着修改员动。
func Feedback(lint LintReport, ops []Opinion) string {
	var blocks []string
	if len(lint.Errors) > 0 {
		lines := make([]string, 0, len(lint.Errors))
		for _, e := range lint.Errors {
			lines = append(lines, "- "+e.Message)
		}
		blocks = append(blocks, "【机检】\n"+strings.Join(lines, "\n"))
	}
	for _, o := range ops {
		if o.Passed {
			continue
		}
		lines := make([]string, 0, len(o.Issues))
		for _, s := range o.Issues {
			lines = append(lines, "- "+s)
		}
		blocks = append(blocks, "【"+o.Role+"】\n"+strings.Join(lines, "\n"))
	}
	return strings.Join(blocks, "\n\n")
}

// CleanPlan 取修改员回复里的方案本身：去思考标签、去首尾空白、去掉把整段包起来的代码围栏。
func CleanPlan(reply string) string {
	s := strings.TrimSpace(thinkRe.ReplaceAllString(reply, ""))
	if strings.HasPrefix(s, "```") && strings.HasSuffix(s, "```") && len(s) >= 6 {
		inner := strings.TrimSuffix(strings.TrimPrefix(s, "```"), "```")
		if nl := strings.Index(inner, "\n"); nl >= 0 && isFenceTag(inner[:nl]) {
			inner = inner[nl+1:] // 去掉围栏后面的语言标注行（```text）
		}
		s = strings.TrimSpace(inner)
	}
	return s
}

// isFenceTag 代码围栏后面的语言标注：短的纯 ASCII 字母数字（或空），如 text / markdown。
// 中文正文紧跟在围栏后面时不是标注，不能丢。
func isFenceTag(s string) bool {
	s = strings.TrimSpace(s)
	if len(s) > 16 {
		return false
	}
	for _, r := range s {
		ok := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '+'
		if !ok {
			return false
		}
	}
	return true
}
