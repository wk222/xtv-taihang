package desktop

import (
	"regexp"
	"strings"
	"testing"
)

// 外部版技能：只提到存在的 tabtv_* 工具，并且和站内版共享同一组「不能丢的规矩」。
func TestExtSkills_规矩与站内版一致(t *testing.T) {
	g := newExtGateway(nil, 1, 1)
	known := map[string]bool{}
	for _, tool := range g.tools {
		known[extToolPrefix+tool.Name] = true
	}
	rule := regexp.MustCompile(`tabtv_[a-z_]+`)
	for _, s := range extSkills() {
		for _, name := range rule.FindAllString(s.Body, -1) {
			if !known[name] {
				t.Errorf("外部技能 %s 提到了不存在的工具 %s", s.Code, name)
			}
		}
		// 站内工具名不该漏进外部版（外部智能体没有它们）。
		for _, internal := range []string{"ask_user", "submit_plan", "wait=true", "wait=false", "{{state}}"} {
			if strings.Contains(s.Body, internal) {
				t.Errorf("外部技能 %s 里不该出现站内专属内容 %q", s.Code, internal)
			}
		}
		// 与站内版共享的规矩。
		for _, must := range []string{
			"taihang_council", "params.duration", "durationSec", "等待批准", "不要想办法绕过", "没有看过成片",
			"不要重复提交", "原文，不要改写",
		} {
			if !strings.Contains(gateSkillBody, must) {
				t.Errorf("站内版丢了 %q（这条规矩两份正文必须一致）", must)
			}
			if !strings.Contains(s.Body, must) {
				t.Errorf("外部版丢了 %q", must)
			}
		}
		md := s.markdown()
		if !strings.HasPrefix(md, "---\nname: "+s.Code+"\n") || !strings.Contains(md, "\n---\n\n# ") {
			t.Errorf("SKILL.md 的 front matter 不对：%q", md[:min(len(md), 80)])
		}
	}
}
