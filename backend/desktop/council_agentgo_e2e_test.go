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

// AgentGo 发言人端到端（太行二开 M3 混合方案第二步，设计见 docs/太行tabtv二开_系统设计_2026-11-29.md §17）。
//
// 真实启动整个运行时，发言人换成一个假的 AgentGo 网关（照 AgentGo internal/gateway/openai.go 的行为做：
// 只读 role=user 的消息、会话号取请求体的 user 字段、令牌走 Authorization: Bearer）。
// 关键点：**xtv 里一个文本厂商、一个文本模型都不建**，只把发言模型设成 agentgo，评审会照样开完。
//
// 覆盖：设置里 AgentGo 的令牌读回只给掩码 → 评审会开完（评审提意见、修改员改稿、第二轮通过）→
// 假网关上每位角色固定在自己的会话里（评审各 2 次、修改员 1 次）、令牌每次都带对、没有发过 system 消息 →
// 评审记录里的发言模型是 agentgo → 地址改坏后新任务当场失败（不重试），失败原因是给用户看的、指向该改的设置。

// agentGoE2EToken 是假网关认的令牌（本地假值）。
const agentGoE2EToken = "agentgo-e2e-token-7788"

type agentGoE2EFake struct {
	*httptest.Server
	mu       sync.Mutex
	sessions map[string]int
	badAuth  int
	systems  int
}

func newAgentGoE2EFake(t *testing.T) *agentGoE2EFake {
	t.Helper()
	f := &agentGoE2EFake{sessions: map[string]int{}}
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+agentGoE2EToken {
			f.mu.Lock()
			f.badAuth++
			f.mu.Unlock()
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		var req struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
			User string `json:"user"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		// 与 AgentGo 的 extractOAIMessage 一致：只取 role=user 的消息（多条拼起来），system 会被丢掉。
		var user strings.Builder
		systems := 0
		for _, m := range req.Messages {
			switch m.Role {
			case "system":
				systems++
			case "user":
				user.WriteString(m.Content)
			}
		}
		prompt := user.String()
		_, plan, _ := strings.Cut(prompt, "待评审提示词：\n")
		plan, _, _ = strings.Cut(plan, "\n\n只输出一个 JSON")

		f.mu.Lock()
		f.sessions[req.User]++
		f.systems += systems
		f.mu.Unlock()

		var reply string
		switch {
		case strings.Contains(prompt, "你是视频提示词设计师"):
			reply = councilRevisedPlan
		case strings.Contains(plan, "【修改稿】"):
			reply = `{"pass": true, "issues": [], "suggestions": []}`
		default:
			reply = `{"pass": false, "issues": ["镜头一 - 画面太平 - 补一个明确的镜头运动"], "suggestions": []}`
		}
		gateWriteJSON(w, map[string]any{
			"id": "chatcmpl-agentgo-e2e", "object": "chat.completion", "model": "agentgo-own-model",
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

func (f *agentGoE2EFake) snapshot() (sessions map[string]int, badAuth, systems int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	sessions = map[string]int{}
	for k, v := range f.sessions {
		sessions[k] = v
	}
	return sessions, f.badAuth, f.systems
}

func TestCouncilE2E_AgentGo发言(t *testing.T) {
	if _, err := resources.Postgres(); err != nil {
		t.Skipf("没有 PG 二进制：%v", err)
	}
	ag := newAgentGoE2EFake(t)
	t.Setenv("SEEAITV_DEV_ALLOW_PRIVATE_NETWORK", "true") // 假网关在 127.0.0.1
	dir, err := os.MkdirTemp("", "council_agentgo_e2e_")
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

	// ① 只配发言模型与 AgentGo 的地址、令牌。xtv 里不建任何文本厂商与文本模型。
	code, out := call(http.MethodPut, "/api/v1/settings", map[string]any{
		"council.model": "agentgo", "council.agentgo_url": ag.URL, "council.agentgo_token": agentGoE2EToken,
		"council.rounds": 3,
	})
	ok2xx("改设置", code, out)
	var tokenItem map[string]any
	for _, it := range listField(out, "items") {
		if m, _ := it.(map[string]any); gateStr(m, "key") == "council.agentgo_token" {
			tokenItem = m
		}
	}
	if tokenItem == nil {
		t.Fatal("设置里应当有 council.agentgo_token")
	}
	if gateStr(tokenItem, "kind") != "secret" || gateStr(tokenItem, "value") != "****"+agentGoE2EToken[len(agentGoE2EToken)-4:] ||
		tokenItem["set"] != true {
		t.Fatalf("令牌是密钥类设置：读回只给掩码（末 4 位）、标记已设置，不能回显明文：%v", tokenItem)
	}
	if strings.Contains(gateStr(tokenItem, "value"), agentGoE2EToken) {
		t.Fatalf("令牌明文被回显了：%v", tokenItem)
	}

	code, out = call(http.MethodPost, "/api/v1/projects", map[string]any{"name": "AgentGo 发言端到端"})
	ok2xx("建项目", code, out)
	projectID := gateStr(out, "id")
	accept := func(key string) string {
		t.Helper()
		c, o := call(http.MethodPost, "/api/v1/generations", map[string]any{
			"projectId": projectID, "nodeId": "n_agentgo_" + key, "operation": "text2text", "modelCode": "taihang_council",
			"count": 1, "text": councilDraft, "params": map[string]any{}, "inputs": []any{},
		}, "Idempotency-Key", "council-agentgo-e2e-"+key)
		ok2xx("受理评审会任务 "+key, c, o)
		return gateStr(o, "id")
	}
	wait := func(genID string) (string, map[string]any) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Minute)
		var o map[string]any
		status := ""
		for time.Now().Before(deadline) {
			_, o = call(http.MethodGet, "/api/v1/generations/"+genID, nil)
			if status = gateStr(o, "status"); status == "success" || status == "failed" || status == "cancelled" {
				break
			}
			time.Sleep(500 * time.Millisecond)
		}
		return status, o
	}

	// ② 开会：评审提意见 → 修改员改稿 → 第二轮通过。
	genID := accept("1")
	status, gen := wait(genID)
	if status != "success" {
		t.Fatalf("评审会任务应成功，实际 %q：%v", status, gen)
	}
	code, out = call(http.MethodGet, "/api/v1/generations/"+genID+"/outputs/0", nil)
	ok2xx("取文本产物", code, out)
	if gateStr(out, "type") != "text" || gateStr(out, "text") != councilRevisedPlan {
		t.Fatalf("产物应当是定稿文本：%v", out)
	}

	// ③ 假网关上：每位角色固定在自己的会话里（跨轮复用），令牌每次都对，没发过 system 消息。
	sessions, badAuth, systems := ag.snapshot()
	code, out = call(http.MethodGet, "/api/v1/generations/"+genID+"/council", nil)
	ok2xx("评审记录", code, out)
	runID := gateStr(out, "id")
	want := map[string]int{
		"council-" + runID + "-critic-编剧":        2,
		"council-" + runID + "-critic-导演":        2,
		"council-" + runID + "-critic-审片员":       2,
		"council-" + runID + "-reviser-视频提示词设计师": 1,
	}
	if len(sessions) != len(want) {
		t.Fatalf("会话数不对：%v，期望 %v", sessions, want)
	}
	for k, n := range want {
		if sessions[k] != n {
			t.Fatalf("会话 %s 应当发言 %d 次，实际 %v", k, n, sessions)
		}
	}
	if badAuth != 0 {
		t.Fatalf("令牌每次都该带对，实际被拒 %d 次", badAuth)
	}
	if systems != 0 {
		t.Fatalf("AgentGo 的网关只读 user 消息，发 system 消息等于白发（%d 条）：角色指令应当并进 user 消息", systems)
	}

	// ④ 评审记录：发言模型是 agentgo，两轮、READY、定稿是修改稿。
	if gateStr(out, "status") != "done" || gateStr(out, "verdict") != "READY" || gateStr(out, "finalText") != councilRevisedPlan {
		t.Fatalf("应当开完、READY、定稿是修改稿：%v", out)
	}
	if cfg, _ := out["config"].(map[string]any); gateStr(cfg, "model") != "agentgo" {
		t.Fatalf("记录里的发言模型应当是 agentgo：%v", out["config"])
	}
	if rounds := listField(out, "rounds"); len(rounds) != 2 {
		t.Fatalf("应当开了两轮：%v", out["rounds"])
	}

	// ⑤ 地址改坏：新任务当场失败（配置错误，重试没用，不进重试），原因是给用户看的、指向该改的设置。
	code, out = call(http.MethodPut, "/api/v1/settings", map[string]any{"council.agentgo_url": "ftp://not-agentgo"})
	ok2xx("把地址改坏", code, out)
	before := time.Now()
	badID := accept("2")
	status, gen = wait(badID)
	if status != "failed" {
		t.Fatalf("地址不对应当失败，实际 %q：%v", status, gen)
	}
	if time.Since(before) > 30*time.Second {
		t.Fatalf("配置错误不该走重试退避，却花了 %s", time.Since(before))
	}
	// 节点上看到的是笼统的「生成失败」（生成域把 Provider 的原话统一翻成文案）；具体原因在评审记录里。
	// 这一类（准备阶段之外、发言时发现的配置问题）要有记录可查，所以地址不在受理时预检。
	code, out = call(http.MethodGet, "/api/v1/generations/"+badID+"/council", nil)
	ok2xx("失败任务的评审记录", code, out)
	if gateStr(out, "status") != "failed" || !strings.Contains(gateStr(out, "error"), "council.agentgo_url") {
		t.Fatalf("评审记录应当是失败、并指向该改的设置 council.agentgo_url：%v", out)
	}
	if strings.Contains(gateStr(out, "error"), "ftp://not-agentgo") {
		t.Fatalf("不该回显填进去的地址原值：%v", out["error"])
	}
	if n := ag.total(); n != 7 {
		t.Fatalf("地址不对时不该再向 AgentGo 发言（总共应仍是 7 次 = 三位评审 × 两轮 + 修改员一次），实际 %d", n)
	}
}

func (f *agentGoE2EFake) total() int {
	sessions, _, _ := f.snapshot()
	n := 0
	for _, v := range sessions {
		n += v
	}
	return n
}
