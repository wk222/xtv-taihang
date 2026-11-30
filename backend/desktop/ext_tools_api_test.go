package desktop

import (
	"strings"
	"testing"
)

func TestExtAPIPath_规整与拒绝(t *testing.T) {
	good := map[string]string{
		"/scripts/12":              "/scripts/12",
		"/api/v1/scripts/12":       "/api/v1/scripts/12"[len("/api/v1"):],
		"/scripts/12/":             "/scripts/12",
		"  /timelines  ":           "/timelines",
		"/projects/1/smartcuts/2/": "/projects/1/smartcuts/2",
	}
	for in, want := range good {
		got, ok := extAPIPath(in)
		if !ok || got != want {
			t.Errorf("extAPIPath(%q) = %q,%v，期望 %q", in, got, ok, want)
		}
	}
	for _, in := range []string{
		"", "scripts/1", "/scripts/1?x=1", "/scripts/1#a", "/scripts/%2e%2e/1", "/scripts/../settings",
		"/scripts//1", `/scripts\1`, "/scripts/1\n2", "/scripts/中文", "http://evil/scripts/1", "//evil/x",
		"/" + strings.Repeat("a", 250),
	} {
		if got, ok := extAPIPath(in); ok {
			t.Errorf("extAPIPath(%q) 应被拒绝，实际通过为 %q", in, got)
		}
	}
}

func TestExtAPIMatch_白名单(t *testing.T) {
	allow := [][2]string{
		{"GET", "/scripts/1"}, {"POST", "/scripts"}, {"PUT", "/scripts/1/shots/2/prompts/image"},
		{"POST", "/scripts/1/shots/2/move"}, {"PUT", "/scripts/1/shots/order"},
		{"GET", "/projects/1/nodes/2/script"}, {"POST", "/groups/3/cancel"},
		{"POST", "/timelines/1/renders"}, {"GET", "/timelines"}, {"PATCH", "/timelines/1/tracks/2/clips/3/trim"},
		{"POST", "/projects/1/smartcuts/2/plan/3/apply"}, {"POST", "/projects/1/director-scenes/2/build"},
		{"GET", "/smartcut/config"}, {"GET", "/director/build-config"},
	}
	for _, c := range allow {
		if !extAPIMatch(c[0], c[1]) {
			t.Errorf("%s %s 应在白名单里", c[0], c[1])
		}
	}
	deny := [][2]string{
		// 花钱的决定与规则
		{"POST", "/generations/1/approve"}, {"POST", "/generations/1/reject"}, {"PUT", "/gate/policies/m"},
		{"GET", "/gate/pending"}, {"PUT", "/settings"}, {"GET", "/settings"},
		// 有专用工具的
		{"POST", "/generations"}, {"POST", "/projects"}, {"GET", "/projects/1"}, {"PUT", "/projects/1"},
		// 管理端与其他
		{"GET", "/admin/models/"}, {"DELETE", "/admin/models/x"}, {"POST", "/ext/tools/xtv_generate"},
		{"GET", "/media/1"}, {"POST", "/projects/1/nodes/2/script"},
		// 数字之外不行、方法不对不行
		{"GET", "/scripts/abc"}, {"GET", "/scripts/1/../2"}, {"DELETE", "/scripts/1"}, {"POST", "/scripts/1"},
		{"GET", "/scripts/1/shots/2/prompts/BAD-KIND"}, {"get", "/scripts/1"},
	}
	for _, c := range deny {
		if extAPIMatch(c[0], c[1]) {
			t.Errorf("%s %s 不该在白名单里", c[0], c[1])
		}
	}
}

func TestExtAPIAllow_白名单自洽(t *testing.T) {
	seen := map[string]bool{}
	for _, e := range extAPIAllow {
		key := e.Method + " " + e.Path
		if seen[key] {
			t.Errorf("白名单重复：%s", key)
		}
		seen[key] = true
		if e.Note == "" {
			t.Errorf("%s 缺少说明", key)
		}
		if e.re == nil {
			t.Errorf("%s 没编译正则", key)
		}
		// 白名单里绝不能出现这些前缀：批准 / 闸门 / 设置 / 管理 / 直接生成 / 项目与画布 / 网关自己。
		for _, bad := range []string{"/generations", "/gate", "/settings", "/admin", "/ext/", "/media"} {
			if strings.HasPrefix(e.Path, bad) {
				t.Errorf("白名单不该包含 %s", key)
			}
		}
		if e.Path == "/projects/{id}" || strings.HasSuffix(e.Path, "/approve") || strings.HasSuffix(e.Path, "/reject") {
			t.Errorf("白名单不该包含 %s", key)
		}
	}
	desc := extAPIDescription()
	for _, e := range extAPIAllow {
		if !strings.Contains(desc, e.Method+" "+e.Path) {
			t.Errorf("工具说明里缺 %s %s", e.Method, e.Path)
		}
	}
}
