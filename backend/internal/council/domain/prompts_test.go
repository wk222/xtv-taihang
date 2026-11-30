package domain

import (
	"reflect"
	"strings"
	"testing"
)

func TestChecklist_内置角色都有清单(t *testing.T) {
	for _, role := range AllCritics() {
		cl, ok := Checklist(role)
		if !ok || strings.TrimSpace(cl) == "" {
			t.Errorf("%s 没有清单", role)
		}
		if !strings.Contains(cl, "1. ") {
			t.Errorf("%s 的清单应是编号列表：%q", role, cl)
		}
	}
	if _, ok := Checklist("导播"); ok {
		t.Error("没有内置的角色不该有清单")
	}
	// 纯文本评审员判断不了的两条不能混进清单（见 prompts.go 的差异说明）。
	dir, _ := Checklist("导演")
	if strings.Contains(dir, "素材可达") || strings.Contains(dir, "费用与上限") {
		t.Error("导演清单不该含需要联网探活 / 查账本的条目")
	}
}

func TestParseCritics(t *testing.T) {
	cases := []struct {
		in   string
		want []string
	}{
		{"", []string{"编剧", "导演", "审片员"}},
		{"编剧,导演,审片员", []string{"编剧", "导演", "审片员"}},
		{"审片员、导演、编剧", []string{"编剧", "导演", "审片员"}}, // 顺序以内置为准
		{"编剧", []string{"编剧"}},
		{"  导演 ；导演", []string{"导演"}},           // 去重
		{"导播,场记", []string{"编剧", "导演", "审片员"}}, // 全不认识 → 用全部，不能因为配错而零评审
		{"导播，编剧", []string{"编剧"}},
	}
	for _, c := range cases {
		if got := ParseCritics(c.in); !reflect.DeepEqual(got, c.want) {
			t.Errorf("ParseCritics(%q) = %v，要 %v", c.in, got, c.want)
		}
	}
}

func TestPrompts_形状(t *testing.T) {
	sys := CriticSystem("编剧")
	if !strings.Contains(sys, "编剧") || !strings.Contains(sys, "不要提") {
		t.Errorf("评审员系统指令不对：%s", sys)
	}
	revSys := CriticSystem("审片员")
	if !strings.Contains(revSys, "审片员") || !strings.Contains(revSys, "踩坑") {
		t.Errorf("审片员系统指令不对：%s", revSys)
	}
	// 真跑里编剧要求把台词补进提示词、机检又不许有，三轮来回翻；这几句是把它拉住的。
	for _, want := range []string{"台词原文只在需求单里", "不要要求把台词补进提示词", "需求单没给台词原文时，台词类条目视为通过"} {
		if !strings.Contains(sys, want) {
			t.Errorf("评审员系统指令缺 %q：%s", want, sys)
		}
	}
	user := CriticUser("需求单正文", "清单正文", "方案正文")
	for _, want := range []string{"需求单（评审依据）：\n需求单正文", "你的清单：\n清单正文", "待评审提示词：\n方案正文", `"pass"`} {
		if !strings.Contains(user, want) {
			t.Errorf("评审员消息缺 %q：\n%s", want, user)
		}
	}
	rev := ReviserUser("需求单正文", "方案正文", "必改正文")
	for _, want := range []string{"需求单：\n需求单正文", "当前提示词：\n方案正文", "评审必改项：\n必改正文", "只输出提示词"} {
		if !strings.Contains(rev, want) {
			t.Errorf("修改员消息缺 %q：\n%s", want, rev)
		}
	}
	if !strings.Contains(ReviserInstruction, "无字幕") {
		t.Error("修改员指令要强调无字幕声明（与机检规则对齐）")
	}
}
