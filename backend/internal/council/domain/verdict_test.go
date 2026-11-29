package domain

import (
	"strings"
	"testing"
)

func TestParseCriticReply_通过与不通过(t *testing.T) {
	plan := "某方案"
	cases := []struct {
		name, reply string
		passed      bool
		issues      int
		note        string
	}{
		{"干净通过", `{"pass": true, "issues": [], "suggestions": ["镜头二可以更短"]}`, true, 0, ""},
		{"明确不通过", `{"pass": false, "issues": ["镜头一 - 台词太长 - 缩句"], "suggestions": []}`, false, 1, ""},
		{"自称通过却列了必改项", `{"pass": true, "issues": ["镜头一 - 有问题 - 改"]}`, false, 1, "自称通过"},
		{"不通过却没有必改项", `{"pass": false, "issues": []}`, false, 1, "pass=false"},
		{"pass 写成中文", `{"pass": "通过", "issues": []}`, true, 0, ""},
		{"pass 写成 yes", `{"pass": "YES", "issues": []}`, true, 0, ""},
		{"pass 缺省按不通过", `{"issues": []}`, false, 1, "pass=false"},
		{"pass 是字符串 false", `{"pass": "false", "issues": ["x"]}`, false, 1, ""},
		{"issues 是单个字符串", `{"pass": false, "issues": "只有一条"}`, false, 1, ""},
		{"issues 里夹空项", `{"pass": false, "issues": ["", "  ", "真问题"]}`, false, 1, ""},
		{"代码围栏与废话", "好的，结果如下：\n```json\n{\"pass\": true, \"issues\": []}\n```\n以上。", true, 0, ""},
		{"带思考标签", "<think>让我想想 {乱写}</think>{\"pass\": true, \"issues\": []}", true, 0, ""},
	}
	for _, c := range cases {
		op := ParseCriticReply("编剧", c.reply, plan)
		if op.Passed != c.passed || len(op.Issues) != c.issues {
			t.Errorf("%s：passed=%v issues=%v（要 %v / %d 条）", c.name, op.Passed, op.Issues, c.passed, c.issues)
		}
		if c.note != "" && !strings.Contains(op.Note, c.note) {
			t.Errorf("%s：note=%q 应含 %q", c.name, op.Note, c.note)
		}
		if op.PlanHash != PlanHash(plan) || op.Role != "编剧" {
			t.Errorf("%s：裁决要带上评的是哪一版方案：%+v", c.name, op)
		}
	}
}

func TestParseCriticReply_解析不了一律按不通过(t *testing.T) {
	for _, reply := range []string{
		"", "可以提交，没有问题", "{坏掉的 json", `{"pass": true`, "[1,2,3]", `"pass"`, "}{",
		"前面有 {大括号} 后面又有 {另一个}", // 第一个 { 到最后一个 } 不是合法 JSON
	} {
		op := ParseCriticReply("导演", reply, "方案")
		if op.Passed {
			t.Errorf("%q 解析不了，不该通过", reply)
		}
		if len(op.Issues) == 0 || op.Note != "parse_error" {
			t.Errorf("%q 应给出一条解析失败的必改项并标记 parse_error：%+v", reply, op)
		}
	}
	// 原话要截断：别把一大段模型废话整个存进记录。
	long := strings.Repeat("话", 10000)
	if op := ParseCriticReply("导演", long, ""); len([]rune(op.Raw)) > rawLimit {
		t.Errorf("原话应截断到 %d 字，实际 %d", rawLimit, len([]rune(op.Raw)))
	}
	if op := ParseCriticReply("导演", `{"pass":true,"issues":[]}`, "  "); op.PlanHash != "" {
		t.Errorf("方案为空时不带哈希：%q", op.PlanHash)
	}
}

func TestParseCriticReply_数值与非字符串元素(t *testing.T) {
	op := ParseCriticReply("编剧", `{"pass": 1, "issues": [], "suggestions": [1, true, {"a": 1}, null]}`, "p")
	if !op.Passed {
		t.Errorf("pass=1 应视为通过：%+v", op)
	}
	if len(op.Suggestions) != 3 { // null 被丢掉，其余转成文字
		t.Errorf("suggestions 应保留 3 项非空元素：%v", op.Suggestions)
	}
	if op := ParseCriticReply("编剧", `{"pass": 0, "issues": []}`, "p"); op.Passed {
		t.Errorf("pass=0 不该通过")
	}
}

func TestAllPassed(t *testing.T) {
	ok := Opinion{Passed: true}
	no := Opinion{Passed: false}
	if AllPassed(nil) {
		t.Error("没有任何裁决不能算通过")
	}
	if !AllPassed([]Opinion{ok, ok}) || AllPassed([]Opinion{ok, no}) {
		t.Error("全部通过才算通过")
	}
}

func TestFeedback_只含必改项(t *testing.T) {
	lint := LintReport{Errors: []LintIssue{{Code: "hang_pose_risk", Message: "改成四脚着地"}}}
	ops := []Opinion{
		{Role: "编剧", Passed: true, Suggestions: []string{"可改可不改"}},
		{Role: "导演", Passed: false, Issues: []string{"镜头一 - 太多动作", "结尾 - 没有记忆点"}},
	}
	got := Feedback(lint, ops)
	for _, want := range []string{"【机检】", "- 改成四脚着地", "【导演】", "- 镜头一 - 太多动作", "- 结尾 - 没有记忆点"} {
		if !strings.Contains(got, want) {
			t.Errorf("反馈缺 %q：\n%s", want, got)
		}
	}
	if strings.Contains(got, "编剧") || strings.Contains(got, "可改可不改") {
		t.Errorf("通过的评审与建议不进反馈：\n%s", got)
	}
	if Feedback(LintReport{}, []Opinion{{Passed: true}}) != "" {
		t.Error("全部通过时反馈应为空")
	}
	// 警告不是必改项。
	if Feedback(LintReport{Warnings: []LintIssue{{Message: "只是警告"}}}, nil) != "" {
		t.Error("警告不进反馈")
	}
}

func TestCleanPlan(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"原样", "  无字幕。镜头一。  ", "无字幕。镜头一。"},
		{"思考标签", "<think>想一想</think>\n无字幕。镜头一。", "无字幕。镜头一。"},
		{"整段围栏", "```\n无字幕。镜头一。\n```", "无字幕。镜头一。"},
		{"带语言标注的围栏", "```text\n无字幕。镜头一。\n```", "无字幕。镜头一。"},
		{"围栏后面直接是中文不能当标注丢掉", "```无字幕。镜头一。\n镜头二。```", "无字幕。镜头一。\n镜头二。"},
		{"只有一边围栏不动", "```无字幕。镜头一。", "```无字幕。镜头一。"},
		{"空", "   ", ""},
	}
	for _, c := range cases {
		if got := CleanPlan(c.in); got != c.want {
			t.Errorf("%s：got %q want %q", c.name, got, c.want)
		}
	}
}
