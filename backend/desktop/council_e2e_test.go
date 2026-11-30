package desktop

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/li904338203/xtv/backend/internal/platform/resources"
)

// 评审会端到端（太行二开 M3 验收，设计见 docs/太行tabtv二开_系统设计_2026-11-29.md §6、§15）。
//
// 真实启动整个运行时，上游换成两个假服务：一个 OpenAI Chat 兼容的文本上游（评审与修改员发言用，
// 按角色出剧本）、一个 OpenAI Video 兼容的视频上游（数「被提交了几次」）。
//
// 覆盖：评审会模型自动装进目录 → 选它受理一个文本任务 → 第一轮评审提意见、修改员改稿 → 第二轮全票通过 →
// 定稿作为文本产物交回、评审记录接口能读到每一轮 → 上游发言恰好 5 次（没有重复花钱）；
// 再接闸门：把定稿放进视频提示词，审批卡上带着评审结论、策略要求评审也不用放行；没评审过、机检又有错误的
// 提示词则要放行 lint 与 council，不放行批不了。

const (
	// 第一轮的输入：没有无字幕声明，机检必拦；评审（假上游）也会提意见。
	councilDraft = "黑狗站在院子里，镜头缓慢推近。"
	// 修改员（假上游）给出的新稿：过机检，且带着「【修改稿】」的记号，假评审凭它在第二轮放行。
	councilRevisedPlan = "【修改稿】无字幕。黑狗四脚着地站在地面，镜头缓慢推近。再次声明：无字幕。"
)

// councilChatFake 是 OpenAI Chat 兼容的文本上游，按系统指令认出是评审还是修改员。
type councilChatFake struct {
	*httptest.Server
	mu       sync.Mutex
	critics  int
	revisers int
}

func newCouncilChatFake(t *testing.T) *councilChatFake {
	t.Helper()
	f := &councilChatFake{}
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		var system, user string
		for _, m := range req.Messages {
			switch m.Role {
			case "system":
				system = m.Content
			case "user":
				user = m.Content
			}
		}
		// 评审的用户消息里「待评审提示词：」后面是这一轮评的方案。
		_, plan, _ := strings.Cut(user, "待评审提示词：\n")
		plan, _, _ = strings.Cut(plan, "\n\n只输出一个 JSON")

		f.mu.Lock()
		var reply string
		switch {
		case strings.HasPrefix(system, "你是视频提示词设计师"):
			f.revisers++
			reply = councilRevisedPlan
		case strings.Contains(plan, "【修改稿】"):
			f.critics++
			reply = `{"pass": true, "issues": [], "suggestions": []}`
		default:
			f.critics++
			reply = `{"pass": false, "issues": ["镜头一 - 画面太平 - 补一个明确的镜头运动"], "suggestions": []}`
		}
		f.mu.Unlock()
		gateWriteJSON(w, map[string]any{
			"id": "chatcmpl-e2e", "object": "chat.completion", "model": "fake-chat",
			"choices": []any{map[string]any{
				"index": 0, "finish_reason": "stop",
				"message": map[string]any{"role": "assistant", "content": reply},
			}},
		})
	})
	f.Server = httptest.NewServer(mux)
	t.Cleanup(f.Close)
	return f
}

func (f *councilChatFake) counts() (critics, revisers int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.critics, f.revisers
}

func TestCouncilE2E_评审会端到端(t *testing.T) {
	if _, err := resources.Postgres(); err != nil {
		t.Skipf("没有 PG 二进制：%v", err)
	}
	chat := newCouncilChatFake(t)
	video := newGateFakeUpstream(t)
	t.Setenv("SEEAITV_DEV_ALLOW_PRIVATE_NETWORK", "true") // 假上游在 127.0.0.1
	dir, err := os.MkdirTemp("", "council_e2e_")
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

	// ① 评审会模型在启动时就装进了目录：启用状态、文本类型、绑了文本操作。
	found := false
	for _, it := range getArray(t, rt, "/api/v1/admin/models/") {
		if gateStr(it, "code") != "taihang_council" {
			continue
		}
		found = true
		if gateStr(it, "status") != "enabled" || gateStr(it, "domain") != "text" || gateStr(it, "apiProtocol") != "generic_sync" {
			t.Fatalf("评审会模型应当是启用的文本模型（通用同步协议）：%v", it)
		}
		bound := false
		for _, b := range listField(it, "operations") {
			if bm, _ := b.(map[string]any); gateStr(bm, "operation") == "text2text" && bm["enabled"] == true {
				bound = true
			}
		}
		if !bound {
			t.Fatalf("评审会模型应当绑定并启用 text2text：%v", it["operations"])
		}
	}
	if !found {
		t.Fatal("目录里应当有评审会模型 taihang_council")
	}

	// ② 配上游：文本厂商 + 文本模型（评审与修改员发言用）+ 视频厂商 + 视频模型（看闸门联动用）。
	code, out := call(http.MethodPut, "/api/v1/settings", map[string]any{
		"provider.allow_private_network": true, "council.model": "council_chat", "council.rounds": 3,
	})
	ok2xx("改设置", code, out)
	provider := func(code, name, baseURL string) {
		t.Helper()
		c, o := call(http.MethodPut, "/api/v1/admin/models/providers", map[string]any{
			"code": code, "name": name, "adapterType": "configurable_http", "baseUrl": baseURL,
			"authType": "bearer", "apiKey": map[string]string{"action": "replace", "value": "sk-council-e2e-123456"},
			"connectTimeoutMs": 5000, "requestTimeoutMs": 60000, "idleTimeoutMs": 60000, "maxRetries": 0,
			"maxConcurrent": 3, "status": "enabled",
		})
		ok2xx("建厂商 "+code, c, o)
	}
	provider("chatfake", "评审假文本上游", chat.URL+"/v1")
	provider("gatefake", "闸门假视频上游", video.URL)
	model := func(m map[string]any, status string) {
		t.Helper()
		m["status"] = status
		c, o := call(http.MethodPut, "/api/v1/admin/models/", m)
		ok2xx("存模型 "+gateStr(m, "code")+"/"+status, c, o)
	}
	chatModel := map[string]any{
		"code": "council_chat", "name": "评审假文本", "providerCode": "chatfake", "domain": "text",
		"upstreamModelCode": "fake-chat", "apiProtocol": "openai_chat", "submitPath": "/chat/completions",
		"estSeconds": 30, "sort": 1,
	}
	videoModel := map[string]any{
		"code": "gate_video", "name": "闸门视频", "providerCode": "gatefake", "domain": "video",
		"upstreamModelCode": "fake-video", "apiProtocol": "openai_video", "submitPath": "/v1/videos",
		"queryPath": "/v1/videos/{taskId}", "estSeconds": 60, "sort": 2, "maxDurationSec": 12,
	}
	for _, m := range []map[string]any{chatModel, videoModel} {
		model(m, "disabled")
		c, o := call(http.MethodPost, "/api/v1/admin/model-templates/recommend-bindings/"+gateStr(m, "code"), nil)
		ok2xx("推荐绑定 "+gateStr(m, "code"), c, o)
		model(m, "enabled")
	}
	code, out = call(http.MethodPut, "/api/v1/gate/policies/gate_video", map[string]any{
		"approve": nil, "fenPerUnit": 6, "requireCouncil": true,
	})
	ok2xx("设闸门策略（要求过评审会）", code, out)

	code, out = call(http.MethodPost, "/api/v1/projects", map[string]any{"name": "评审会端到端"})
	ok2xx("建项目", code, out)
	projectID := gateStr(out, "id")

	// ③ 选评审会模型受理一个文本任务：不进等待批准（免费文本），直接排队开会。
	code, out = call(http.MethodPost, "/api/v1/generations", map[string]any{
		"projectId": projectID, "nodeId": "n_council_1", "operation": "text2text", "modelCode": "taihang_council",
		"count": 1, "text": councilDraft, "params": map[string]any{}, "inputs": []any{},
	}, "Idempotency-Key", "council-e2e-1")
	ok2xx("受理评审会任务", code, out)
	genID := gateStr(out, "id")
	if st := gateStr(out, "status"); st == "awaiting_approval" {
		t.Fatalf("文本任务不该进等待批准：%v", out)
	}

	// ④ 等开完：评审提意见 → 修改员改稿 → 第二轮通过。
	deadline := time.Now().Add(2 * time.Minute)
	status := ""
	for time.Now().Before(deadline) {
		_, out = call(http.MethodGet, "/api/v1/generations/"+genID, nil)
		if status = gateStr(out, "status"); status == "success" || status == "failed" || status == "cancelled" {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	if status != "success" {
		t.Fatalf("评审会任务应成功，实际 %q：%v", status, out)
	}
	code, out = call(http.MethodGet, "/api/v1/generations/"+genID+"/outputs/0", nil)
	ok2xx("取文本产物", code, out)
	if gateStr(out, "type") != "text" || gateStr(out, "text") != councilRevisedPlan {
		t.Fatalf("产物应当是定稿文本：%v", out)
	}
	if c, r := chat.counts(); c != 6 || r != 1 {
		t.Fatalf("上游发言应当恰好 评审 6 次（两轮 × 三位，v3 起含审片员）+ 修改员 1 次，实际 %d + %d", c, r)
	}

	// ⑤ 评审记录：每一轮的机检、每位评审的裁决、修改员的新稿、结论都在。
	code, out = call(http.MethodGet, "/api/v1/generations/"+genID+"/council", nil)
	ok2xx("评审记录", code, out)
	runID := gateStr(out, "id")
	if gateStr(out, "status") != "done" || gateStr(out, "verdict") != "READY" || gateStr(out, "finalText") != councilRevisedPlan {
		t.Fatalf("应当开完、READY、定稿是修改稿：%v", out)
	}
	if cfg, _ := out["config"].(map[string]any); gateStr(cfg, "model") != "council_chat" {
		t.Fatalf("发言模型应当取设置里的 council_chat：%v", out["config"])
	}
	rounds, _ := out["rounds"].([]any)
	if len(rounds) != 2 {
		t.Fatalf("应当开了两轮：%v", out["rounds"])
	}
	r1, _ := rounds[0].(map[string]any)
	r2, _ := rounds[1].(map[string]any)
	if lint, _ := r1["lint"].(map[string]any); len(listField(lint, "errors")) == 0 {
		t.Fatalf("第一轮的方案没有无字幕声明，机检应当有错误：%v", r1["lint"])
	}
	if ops := listField(r1, "opinions"); len(ops) != 3 || r1["passed"] != false {
		t.Fatalf("第一轮三位评审都应当提意见、本轮不通过：%v", r1)
	}
	if rev, _ := r1["revision"].(map[string]any); gateStr(rev, "text") != councilRevisedPlan {
		t.Fatalf("第一轮应当有修改员的新稿：%v", r1["revision"])
	}
	if ops := listField(r2, "opinions"); len(ops) != 3 || r2["passed"] != true {
		t.Fatalf("第二轮三位评审应当通过、本轮通过：%v", r2)
	}
	// 别的任务没有评审记录。
	code, _ = call(http.MethodGet, "/api/v1/generations/1/council", nil)
	if code != http.StatusNotFound {
		t.Fatalf("没开过会的任务应 404，实际 %d", code)
	}
	// 按评审记录号取（审批卡上闸门记着的是这个号）：与按任务取到的是同一场会；不存在的号 404。
	code, byRun := call(http.MethodGet, "/api/v1/council/runs/"+runID, nil)
	ok2xx("按记录号取评审记录", code, byRun)
	if gateStr(byRun, "id") != runID || gateStr(byRun, "generationId") != genID ||
		gateStr(byRun, "finalText") != councilRevisedPlan || len(listField(byRun, "rounds")) != 2 {
		t.Fatalf("按记录号取到的应当是同一场会：%v", byRun)
	}
	if code, _ = call(http.MethodGet, "/api/v1/council/runs/987654321", nil); code != http.StatusNotFound {
		t.Fatalf("不存在的记录号应 404，实际 %d", code)
	}

	// ⑥ 接闸门：把定稿放进视频提示词。审批卡带着评审结论，策略要求评审也不用放行。
	videoAccept := func(key, text string) (int, map[string]any) {
		return call(http.MethodPost, "/api/v1/generations", map[string]any{
			"projectId": projectID, "nodeId": "n_video_" + key, "operation": "text2video", "modelCode": "gate_video",
			"count": 1, "durationSec": 5, "text": text,
			"params": map[string]any{"aspect_ratio": "9:16"}, "inputs": []any{},
		}, "Idempotency-Key", "council-e2e-video-"+key)
	}
	code, out = videoAccept("a", councilRevisedPlan+"\n竖屏 9:16")
	ok2xx("受理评审过的视频", code, out)
	vidA := gateStr(out, "id")
	code, out = call(http.MethodGet, "/api/v1/generations/"+vidA+"/gate", nil)
	ok2xx("评审过的视频审批详情", code, out)
	rec, _ := out["record"].(map[string]any)
	if gateStr(rec, "councilVerdict") != "READY" || gateStr(rec, "councilRunId") != runID {
		t.Fatalf("审批卡应带着评审结论 READY 与评审记录 %s：%v", runID, rec)
	}
	if need := listField(rec, "requiredOverrides"); len(need) != 0 {
		t.Fatalf("评审过且机检无错误，不该要求放行：%v", need)
	}
	if lint, _ := rec["lint"].(map[string]any); len(listField(lint, "errors")) != 0 {
		t.Fatalf("评审会的定稿过机检，不该有错误：%v", rec["lint"])
	}

	// ⑦ 没评审过、机检又有错误的提示词：要放行 lint 与 council，不放行批不了。
	code, out = videoAccept("b", councilDraft)
	ok2xx("受理没评审过的视频", code, out)
	vidB := gateStr(out, "id")
	code, out = call(http.MethodGet, "/api/v1/generations/"+vidB+"/gate", nil)
	ok2xx("没评审过的视频审批详情", code, out)
	rec, _ = out["record"].(map[string]any)
	if gateStr(rec, "councilVerdict") != "" {
		t.Fatalf("没评审过不该带评审结论：%v", rec)
	}
	if lint, _ := rec["lint"].(map[string]any); len(listField(lint, "errors")) == 0 {
		t.Fatalf("没有无字幕声明的视频提示词，闸门上的机检应当有错误（评审会域的机检要真的接上）：%v", rec["lint"])
	}
	if need := strings.Join(toStrings(listField(rec, "requiredOverrides")), ","); need != "council,lint" && need != "lint,council" {
		t.Fatalf("应当要求放行 lint 与 council：%q", need)
	}
	hashB := gateStr(rec, "contentHash")
	code, out = call(http.MethodPost, "/api/v1/generations/"+vidB+"/approve", map[string]any{"contentHash": hashB})
	if code != http.StatusUnprocessableEntity {
		t.Fatalf("不带放行项应 422，实际 %d %v", code, out)
	}
	if c, _ := out["code"].(float64); int(c) != 42290 {
		t.Fatalf("应是 42290（GATE_OVERRIDE_REQUIRED）：%v", out)
	}
	if n := video.submits.Load(); n != 0 {
		t.Fatalf("没批准之前视频上游不该被提交，实际 %d 次", n)
	}
	code, out = call(http.MethodPost, "/api/v1/generations/"+vidB+"/reject", map[string]any{"note": "不批了"})
	ok2xx("驳回没评审过的视频", code, out)

	// ⑧ 评审过的那条：不带放行项就能批准，上游恰好提交 1 次、成功。
	hashA := gateStr(rec2(call, vidA), "contentHash")
	code, out = call(http.MethodPost, "/api/v1/generations/"+vidA+"/approve", map[string]any{"contentHash": hashA})
	ok2xx("批准评审过的视频（不带放行项）", code, out)
	deadline = time.Now().Add(2 * time.Minute)
	for time.Now().Before(deadline) {
		_, out = call(http.MethodGet, "/api/v1/generations/"+vidA, nil)
		if status = gateStr(out, "status"); status == "success" || status == "failed" || status == "cancelled" {
			break
		}
		time.Sleep(time.Second)
	}
	if status != "success" {
		t.Fatalf("评审过的视频批准后应成功，实际 %q：%v", status, out)
	}
	if n := video.submits.Load(); n != 1 {
		t.Fatalf("视频上游应恰好被提交 1 次，实际 %d 次", n)
	}
	// 上游发言次数没有因为后面的视频受理而变（没有谁偷偷再开会）。
	if c, r := chat.counts(); c != 6 || r != 1 {
		t.Fatalf("评审会的上游发言次数不该再增加，实际 %d + %d", c, r)
	}

	// ⑨ 准备阶段就被拒的会（发言模型指定错了）：任务失败，节点上只有笼统的文案；
	// 具体原因留在一条 not_started 的失败评审记录里 —— 评审抽屉与节点上的失败提示读的是它。
	code, out = call(http.MethodPut, "/api/v1/settings", map[string]any{"council.model": "不存在的模型"})
	ok2xx("把发言模型改成不存在的", code, out)
	code, out = call(http.MethodPost, "/api/v1/generations", map[string]any{
		"projectId": projectID, "nodeId": "n_council_2", "operation": "text2text", "modelCode": "taihang_council",
		"count": 1, "text": councilDraft, "params": map[string]any{}, "inputs": []any{},
	}, "Idempotency-Key", "council-e2e-2")
	ok2xx("受理第二个评审会任务", code, out)
	badGen := gateStr(out, "id")
	deadline = time.Now().Add(time.Minute)
	for time.Now().Before(deadline) {
		_, out = call(http.MethodGet, "/api/v1/generations/"+badGen, nil)
		if status = gateStr(out, "status"); status == "success" || status == "failed" || status == "cancelled" {
			break
		}
		time.Sleep(300 * time.Millisecond)
	}
	if status != "failed" {
		t.Fatalf("发言模型不存在，评审会任务应失败，实际 %q：%v", status, out)
	}
	genErr := gateStr(out, "errorMessage")
	if strings.Contains(genErr, "不存在的模型") {
		t.Fatalf("任务上的失败文案是笼统的，具体原因只放在评审记录里：%q", genErr)
	}
	code, out = call(http.MethodGet, "/api/v1/generations/"+badGen+"/council", nil)
	ok2xx("没开成的评审记录", code, out)
	if gateStr(out, "status") != "failed" || gateStr(out, "note") != "not_started" || gateStr(out, "verdict") != "" ||
		len(listField(out, "rounds")) != 0 {
		t.Fatalf("应当是 failed、note=not_started、没有结论没有轮次：%v", out)
	}
	if reason := gateStr(out, "error"); !strings.Contains(reason, "不存在的模型") || reason == genErr {
		t.Fatalf("评审记录里应当有具体原因（含出问题的模型名），且不是任务上那句笼统的：%q", reason)
	}
	if cfg, _ := out["config"].(map[string]any); len(listField(cfg, "critics")) == 0 {
		t.Fatalf("没开成的记录也要带完整配置（接口契约里 critics 是数组）：%v", out["config"])
	}
	badRun := gateStr(out, "id")
	code, byRun = call(http.MethodGet, "/api/v1/council/runs/"+badRun, nil)
	ok2xx("按记录号取没开成的评审记录", code, byRun)
	if gateStr(byRun, "generationId") != badGen || gateStr(byRun, "note") != "not_started" {
		t.Fatalf("按记录号取到的应当是那条没开成的记录：%v", byRun)
	}
	if c, r := chat.counts(); c != 6 || r != 1 {
		t.Fatalf("没开成的会不该有任何上游发言，实际 %d + %d", c, r)
	}
}

// getArray 读一个直接返回数组的接口（gateCaller 只认对象）。
func getArray(t *testing.T, rt *Runtime, path string) []map[string]any {
	t.Helper()
	rec := httptest.NewRecorder()
	rt.Handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s：HTTP %d %s", path, rec.Code, rec.Body.String())
	}
	var out []map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("GET %s 的返回不是数组：%v", path, err)
	}
	return out
}

func listField(m map[string]any, key string) []any {
	v, _ := m[key].([]any)
	return v
}

func toStrings(in []any) []string {
	out := make([]string, 0, len(in))
	for _, e := range in {
		if s, ok := e.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// rec2 取一条任务的审批记录。
func rec2(call gateCaller, genID string) map[string]any {
	_, out := call(http.MethodGet, "/api/v1/generations/"+genID+"/gate", nil)
	rec, _ := out["record"].(map[string]any)
	return rec
}
