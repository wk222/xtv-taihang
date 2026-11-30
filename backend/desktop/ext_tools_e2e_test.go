package desktop

import (
	"context"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/li904338203/xtv/backend/internal/platform/resources"
)

// 外部智能体工具网关端到端（AgentGo 经 tools.json 声明的 HTTP 工具打进来）：
// 清单自洽 → 建项目 → 写画布（MCP 操作者落账）→ 读画布 → 提交视频停在等待批准 → 重复提交被拦 → 查进度；
// 全程没有批准工具。
func TestExtTools_外部智能体工具网关(t *testing.T) {
	if _, err := resources.Postgres(); err != nil {
		t.Skipf("没有 PG 二进制：%v", err)
	}
	up := newGateFakeUpstream(t)
	t.Setenv("SEEAITV_DEV_ALLOW_PRIVATE_NETWORK", "true")
	dir, err := os.MkdirTemp("", "ext_tools_")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	rt, call := gateBootAt(t, dir)
	defer rt.Close(context.Background())

	ok2xx := func(what string, code int, out map[string]any) {
		t.Helper()
		if code/100 != 2 {
			t.Fatalf("%s：HTTP %d %v", what, code, out)
		}
	}

	// ① 清单：每个工具都能被 AgentGo 的校验收下（名字、描述、对象型参数、风险词汇、改动类至少 medium）。
	code, out := call(http.MethodGet, "/api/v1/ext/tools/manifest?base=http://127.0.0.1:8180", nil)
	ok2xx("清单", code, out)
	tools, _ := out["tools"].([]any)
	if len(tools) < 6 {
		t.Fatalf("清单应至少有 6 个工具：%v", out)
	}
	seen := map[string]bool{}
	for _, raw := range tools {
		tool, _ := raw.(map[string]any)
		name := gateStr(tool, "name")
		if !strings.HasPrefix(name, "xtv_") || seen[name] {
			t.Errorf("工具名要带 xtv_ 前缀且不重复：%q", name)
		}
		seen[name] = true
		if gateStr(tool, "description") == "" {
			t.Errorf("%s 缺描述（描述是模型决定何时用它的唯一依据）", name)
		}
		if p, _ := tool["parameters"].(map[string]any); gateStr(p, "type") != "object" {
			t.Errorf("%s 的 parameters 必须是 object 型 JSON Schema", name)
		}
		if tool["mutating"] == true && gateStr(tool, "risk") == "low" {
			t.Errorf("%s 会改东西，风险不能是 low", name)
		}
		h, _ := tool["http"].(map[string]any)
		if !strings.HasPrefix(gateStr(h, "url"), "http://127.0.0.1:8180/api/v1/ext/tools/") || gateStr(h, "method") != "POST" {
			t.Errorf("%s 的 http 声明不对：%v", name, h)
		}
	}
	for _, must := range []string{"xtv_create_project", "xtv_canvas_apply", "xtv_generate", "xtv_generation_status"} {
		if !seen[must] {
			t.Errorf("清单缺 %s", must)
		}
	}
	if seen["xtv_approve"] || seen["xtv_gate_approve"] {
		t.Error("批准只能在界面里点：清单里不该有批准工具")
	}
	if code, _ = call(http.MethodGet, "/api/v1/ext/tools/manifest?base=ftp://x", nil); code != http.StatusBadRequest {
		t.Errorf("非 http 的 base 应 400，实际 %d", code)
	}

	// ② 配一个视频模型（同闸门端到端）。
	code, out = call(http.MethodPut, "/api/v1/settings", map[string]any{"provider.allow_private_network": true})
	ok2xx("允许内网上游", code, out)
	code, out = call(http.MethodPut, "/api/v1/admin/models/providers", map[string]any{
		"code": "extfake", "name": "外部网关假上游", "adapterType": "configurable_http", "baseUrl": up.URL,
		"authType": "bearer", "apiKey": map[string]string{"action": "replace", "value": "sk-ext-e2e-123456"},
		"connectTimeoutMs": 5000, "requestTimeoutMs": 60000, "idleTimeoutMs": 60000, "maxRetries": 0,
		"maxConcurrent": 3, "status": "enabled",
	})
	ok2xx("建厂商", code, out)
	model := func(status string) map[string]any {
		return map[string]any{
			"code": "ext_video", "name": "外部网关视频", "providerCode": "extfake", "domain": "video",
			"upstreamModelCode": "fake-video", "apiProtocol": "openai_video", "submitPath": "/v1/videos",
			"queryPath": "/v1/videos/{taskId}", "estSeconds": 60, "status": status, "sort": 1, "maxDurationSec": 12,
		}
	}
	code, out = call(http.MethodPut, "/api/v1/admin/models/", model("disabled"))
	ok2xx("建模型", code, out)
	code, out = call(http.MethodPost, "/api/v1/admin/model-templates/recommend-bindings/ext_video", nil)
	ok2xx("推荐绑定", code, out)
	code, out = call(http.MethodPut, "/api/v1/admin/models/", model("enabled"))
	ok2xx("启用模型", code, out)
	code, out = call(http.MethodPut, "/api/v1/gate/policies/ext_video", map[string]any{"fenPerUnit": 6})
	ok2xx("设闸门单价", code, out)

	run := func(tool string, args map[string]any, header ...string) (int, map[string]any) {
		return call(http.MethodPost, "/api/v1/ext/tools/"+tool, args, header...)
	}

	// ③ 建项目 + 写画布：节点上记的是 MCP 来源，不是站内 Agent 会话、也不是人手。
	code, out = run("xtv_create_project", map[string]any{"name": "外部网关"})
	ok2xx("建项目", code, out)
	pid := gateStr(out, "id")
	if pid == "" {
		t.Fatalf("建项目应返回 id：%v", out)
	}
	code, out = run("xtv_canvas_apply", map[string]any{"projectId": pid, "ops": []any{
		map[string]any{"kind": "add_node", "ref": "ref:v", "node": map[string]any{
			"type": "video", "title": "镜头1", "position": map[string]any{"x": 0, "y": 0}, "params": map[string]any{}}},
	}})
	ok2xx("写画布", code, out)
	ids, _ := out["nodeIds"].([]any)
	if len(ids) != 1 || gateNum(out, "toVersion") <= gateNum(out, "fromVersion") {
		t.Fatalf("应新建 1 个节点并抬高版本：%v", out)
	}
	nodeID, _ := ids[0].(string)

	code, out = run("xtv_read_canvas", map[string]any{"projectId": pid})
	ok2xx("读画布", code, out)
	canvas, _ := out["canvasData"].(map[string]any)
	nodes, _ := canvas["nodes"].([]any)
	if len(nodes) != 1 {
		t.Fatalf("画布上应有 1 个节点：%v", out)
	}
	node, _ := nodes[0].(map[string]any)
	if origin, _ := node["origin"].(map[string]any); gateStr(origin, "kind") != "mcp" {
		t.Fatalf("外部客户端写的节点应记 origin.kind=mcp：%v", node)
	}

	// ④ 提交视频：停在等待批准，上游一次没碰；同内容再来被拦，409 与 40990 原样带回。
	gen := map[string]any{"projectId": pid, "nodeId": nodeID, "operation": "text2video", "modelCode": "ext_video",
		"count": 1, "durationSec": 5, "text": "四条狗站在老卫生室门口，镜头缓慢推近",
		"params": map[string]any{"aspect_ratio": "9:16", "duration": 5}, "inputs": []any{}}
	gen["idempotencyKey"] = "ext-1"
	code, out = run("xtv_generate", gen)
	ok2xx("提交生成", code, out)
	genID := gateStr(out, "id")
	if gateStr(out, "status") != "awaiting_approval" {
		t.Fatalf("视频提交后应停在等待批准：%v", out)
	}
	gen["idempotencyKey"] = "ext-2"
	code, out = run("xtv_generate", gen)
	if code != http.StatusConflict {
		t.Fatalf("同内容再提交应 409，实际 %d %v", code, out)
	}
	if c, _ := out["code"].(float64); int(c) != 40990 {
		t.Fatalf("应是 40990：%v", out)
	}

	code, out = run("xtv_generation_status", map[string]any{"generationId": genID})
	ok2xx("查进度", code, out)
	if gateStr(out, "status") != "awaiting_approval" {
		t.Fatalf("进度应是等待批准：%v", out)
	}
	if n := up.submits.Load(); n != 0 {
		t.Fatalf("没批准，上游不该被提交，实际 %d 次", n)
	}

	// 技能导出：能取到带 front matter 的 SKILL.md；不存在的 404。
	if code, _ = call(http.MethodGet, "/api/v1/ext/skills/"+gateSkillCode+"/SKILL.md", nil); code != http.StatusOK {
		t.Errorf("外部技能应能导出，实际 %d", code)
	}
	if code, _ = call(http.MethodGet, "/api/v1/ext/skills/nope/SKILL.md", nil); code != http.StatusNotFound {
		t.Errorf("不存在的技能应 404，实际 %d", code)
	}

	// ⑤ 参数错误与不存在的工具：明确报错，不当成功。
	if code, _ = run("xtv_generation_status", map[string]any{"generationId": "abc"}); code != http.StatusBadRequest {
		t.Errorf("generationId 不是数字应 400，实际 %d", code)
	}
	if code, _ = run("xtv_approve", map[string]any{}); code != http.StatusNotFound {
		t.Errorf("没有批准工具，应 404，实际 %d", code)
	}

	// ⑥ xtv_api 白名单转发：允许的接口走真实路由（带查询参数）；批准 / 设置 / 管理 / 非法路径一律拒绝，
	// 不会因为「转发」就绕过闸门。
	code, out = run("xtv_api", map[string]any{"method": "GET", "path": "/timelines", "query": map[string]any{"projectId": pid}})
	ok2xx("xtv_api 列时间线", code, out)
	if code, _ = run("xtv_api", map[string]any{"method": "GET", "path": "/scripts/999999999"}); code != http.StatusNotFound {
		t.Errorf("允许的接口 + 不存在的脚本，应原样带回 404，实际 %d", code)
	}
	for _, bad := range []map[string]any{
		{"method": "POST", "path": "/generations/" + genID + "/approve", "body": map[string]any{"contentHash": "x"}},
		{"method": "POST", "path": "/api/v1/generations/" + genID + "/reject"},
		{"method": "PUT", "path": "/settings", "body": map[string]any{"gate.enabled": false}},
		{"method": "PUT", "path": "/gate/policies/ext_video", "body": map[string]any{"fenPerUnit": 0}},
		{"method": "GET", "path": "/admin/models/"},
		{"method": "POST", "path": "/generations", "body": gen},
	} {
		if code, out = run("xtv_api", bad); code != http.StatusForbidden {
			t.Errorf("xtv_api %v 应 403，实际 %d %v", bad["path"], code, out)
		}
	}
	for _, p := range []string{"/scripts/1?x=1", "/scripts/%2e%2e/1", "/../settings", "scripts/1"} {
		if code, _ = run("xtv_api", map[string]any{"method": "GET", "path": p}); code != http.StatusBadRequest {
			t.Errorf("xtv_api 非法路径 %q 应 400，实际 %d", p, code)
		}
	}
	// 绕过尝试之后，那条视频仍然没批准、上游仍然一次没碰。
	code, out = run("xtv_generation_status", map[string]any{"generationId": genID})
	ok2xx("再查进度", code, out)
	if gateStr(out, "status") != "awaiting_approval" || up.submits.Load() != 0 {
		t.Fatalf("xtv_api 不该能批准：状态 %v，上游提交 %d 次", gateStr(out, "status"), up.submits.Load())
	}
}
