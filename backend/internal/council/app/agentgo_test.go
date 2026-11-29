package app_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/li904338203/tabtv/backend/internal/council/app"
	"github.com/li904338203/tabtv/backend/internal/council/domain"
	"github.com/li904338203/tabtv/backend/internal/council/engine"
	gendomain "github.com/li904338203/tabtv/backend/internal/generation/domain"
	"github.com/li904338203/tabtv/backend/internal/platform/settings"
	"github.com/li904338203/tabtv/backend/internal/platform/usererr"
	"github.com/li904338203/tabtv/backend/internal/provider/transport"
)

// AgentGo 发言人（太行二开 M3 混合方案第二步）。假的 AgentGo 网关照着它真实的 /v1/chat/completions 行为做：
// 只认 role=user 的消息、会话号取请求体的 user 字段、令牌走 Authorization: Bearer。

const (
	agentGoToken = "tok-agentgo-secret-123"
	// 假网关出错时在响应体里放的「内部细节」：绝不能出现在给用户看的话里。
	agentGoInternal = "SECRET-INTERNAL-DETAIL sk-live-should-not-leak"
)

// agentGoHit 是假网关收到的一次请求。
type agentGoHit struct {
	Method, Path, Auth, ContentType string
	Body                            struct {
		Messages []struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"messages"`
		Stream bool   `json:"stream"`
		User   string `json:"user"`
	}
	Raw map[string]any
}

type agentGoFake struct {
	*httptest.Server
	mu   sync.Mutex
	hits []agentGoHit
	// respond 决定怎么回；缺省回 reply 里的文字。
	respond func(w http.ResponseWriter, r *http.Request)
	reply   string
}

func newAgentGoFake(t *testing.T, reply string) *agentGoFake {
	t.Helper()
	f := &agentGoFake{reply: reply}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hit := agentGoHit{Method: r.Method, Path: r.URL.Path, Auth: r.Header.Get("Authorization"),
			ContentType: r.Header.Get("Content-Type")}
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &hit.Body)
		_ = json.Unmarshal(raw, &hit.Raw)
		f.mu.Lock()
		f.hits = append(f.hits, hit)
		respond := f.respond
		f.mu.Unlock()
		if respond != nil {
			respond(w, r)
			return
		}
		writeChat(w, f.reply)
	}))
	t.Cleanup(f.Close)
	return f
}

func writeChat(w http.ResponseWriter, content string) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"id": "chatcmpl-x", "object": "chat.completion", "model": "whatever-agentgo-uses",
		"choices": []any{map[string]any{"index": 0, "finish_reason": "stop",
			"message": map[string]any{"role": "assistant", "content": content}}},
	})
}

func (f *agentGoFake) all() []agentGoHit {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]agentGoHit(nil), f.hits...)
}

func (f *agentGoFake) only(t *testing.T) agentGoHit {
	t.Helper()
	hits := f.all()
	if len(hits) != 1 {
		t.Fatalf("假网关应当恰好收到 1 次请求，实际 %d 次", len(hits))
	}
	return hits[0]
}

func newAgentGo(url, token string, allowPrivate bool) *app.AgentGoSpeaker {
	return &app.AgentGoSpeaker{
		Client: transport.NewClient(transport.URLPolicy{AllowPrivate: allowPrivate}),
		Settings: fakeSettings{m: map[string]any{
			settings.CouncilAgentGoURL: url, settings.CouncilAgentGoToken: token,
		}},
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
}

func criticReq(run int64, round int, role string) engine.SpeakRequest {
	return engine.SpeakRequest{
		RunID: run, Round: round, Role: role, Kind: engine.KindCritic, Model: domain.AgentGoModel,
		System: "你是严格的短剧" + role + "评审。", User: "待评审提示词：\n黑狗站在院子里。",
	}
}

// userSession 让假网关收一次发言，返回它收到的会话号。
func userSession(t *testing.T, f *agentGoFake, req engine.SpeakRequest) string {
	t.Helper()
	before := len(f.all())
	if _, err := newAgentGo(f.URL, "", true).Speak(context.Background(), req); err != nil {
		t.Fatalf("发言失败：%v", err)
	}
	hits := f.all()
	if len(hits) != before+1 {
		t.Fatalf("应当多收到 1 次请求：%d → %d", before, len(hits))
	}
	return hits[len(hits)-1].Body.User
}

// ---------------------------------------------------------------- 请求与回复

func TestAgentGo_请求形状(t *testing.T) {
	f := newAgentGoFake(t, "  {\"pass\": true, \"issues\": []}\n")
	req := criticReq(9001, 1, "编剧")
	got, err := newAgentGo(f.URL, agentGoToken, true).Speak(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if got != `{"pass": true, "issues": []}` {
		t.Fatalf("回复应当去掉首尾空白原样交回：%q", got)
	}
	hit := f.only(t)
	if hit.Method != http.MethodPost || hit.Path != "/v1/chat/completions" {
		t.Fatalf("应当 POST /v1/chat/completions：%s %s", hit.Method, hit.Path)
	}
	if hit.Auth != "Bearer "+agentGoToken {
		t.Fatalf("令牌应当走 Authorization: Bearer：%q", hit.Auth)
	}
	if !strings.HasPrefix(hit.ContentType, "application/json") {
		t.Fatalf("Content-Type 应是 JSON：%q", hit.ContentType)
	}
	if hit.Body.Stream {
		t.Fatal("评审要整段回复再解析，不开流式")
	}
	if _, has := hit.Raw["model"]; has {
		t.Fatalf("不指定 model（AgentGo 用它自己配好的模型）：%v", hit.Raw)
	}
	if hit.Body.User != "council-9001-critic-编剧" {
		t.Fatalf("会话号应走请求体的 user 字段：%q", hit.Body.User)
	}
	// 网关只读 role=user 的消息：角色指令必须并在这一条里，且只发这一条。
	if len(hit.Body.Messages) != 1 || hit.Body.Messages[0].Role != "user" {
		t.Fatalf("应当只发一条 role=user 的消息：%+v", hit.Body.Messages)
	}
	c := hit.Body.Messages[0].Content
	for _, want := range []string{"不要调用任何工具", "只输出任务要求的内容本身", req.System, req.User} {
		if !strings.Contains(c, want) {
			t.Fatalf("消息里应当有 %q：\n%s", want, c)
		}
	}
	if strings.Index(c, req.System) > strings.Index(c, req.User) {
		t.Fatalf("角色指令应当在任务前面：\n%s", c)
	}
}

func TestAgentGo_没有令牌就不带Authorization头(t *testing.T) {
	for _, tok := range []string{"", "   "} {
		f := newAgentGoFake(t, "好")
		if _, err := newAgentGo(f.URL, tok, true).Speak(context.Background(), criticReq(1, 1, "编剧")); err != nil {
			t.Fatal(err)
		}
		if got := f.only(t).Auth; got != "" {
			t.Fatalf("令牌 %q 等于没填，不该带 Authorization：%q", tok, got)
		}
	}
}

func TestAgentGo_会话号(t *testing.T) {
	f := newAgentGoFake(t, "好")
	reviser := engine.SpeakRequest{RunID: 9001, Round: 1, Role: domain.ReviserRole, Kind: engine.KindReviser,
		Model: domain.AgentGoModel, System: "s", User: "u"}

	r1 := userSession(t, f, criticReq(9001, 1, "编剧"))
	r2 := userSession(t, f, criticReq(9001, 2, "编剧"))
	if r1 != r2 {
		t.Fatalf("同一场会里同一位评审应当跨轮用同一个会话（它才记得自己上一轮的意见）：%q ≠ %q", r1, r2)
	}
	if other := userSession(t, f, criticReq(9001, 1, "导演")); other == r1 {
		t.Fatalf("不同角色不能共用会话：%q", other)
	}
	if other := userSession(t, f, criticReq(9002, 1, "编剧")); other == r1 {
		t.Fatalf("不同的会不能共用会话：%q", other)
	}
	if got, want := userSession(t, f, reviser), "council-9001-reviser-"+domain.ReviserRole; got != want {
		t.Fatalf("修改员的会话号：%q，期望 %q", got, want)
	}
	// 同名的评审与修改员也不串（评审角色名是用户自己写的）。
	asCritic := reviser
	asCritic.Kind = engine.KindCritic
	if userSession(t, f, asCritic) == userSession(t, f, reviser) {
		t.Fatal("评审与修改员即使角色名相同也要分开")
	}

	for role, want := range map[string]string{
		"a/b:c d":               "council-5-critic-a_b_c_d", // 不留路径分隔符、冒号、空格
		"../../etc":             "council-5-critic-______etc",
		"":                      "council-5-critic-x",
		strings.Repeat("长", 40): "council-5-critic-" + strings.Repeat("长", 24),
		"Director_2-b":          "council-5-critic-Director_2-b",
	} {
		if got := userSession(t, f, criticReq(5, 1, role)); got != want {
			t.Errorf("角色 %q 的会话号：%q，期望 %q", role, got, want)
		}
	}
}

func TestAgentGo_地址的几种写法(t *testing.T) {
	for _, suffix := range []string{"", "/", "/v1", "/v1/", "/v1/chat/completions", "//"} {
		f := newAgentGoFake(t, "好")
		if _, err := newAgentGo(f.URL+suffix, "", true).Speak(context.Background(), criticReq(1, 1, "编剧")); err != nil {
			t.Fatalf("地址写成 %q：%v", suffix, err)
		}
		if got := f.only(t).Path; got != "/v1/chat/completions" {
			t.Errorf("地址后缀 %q 应当规整到 /v1/chat/completions，实际打到 %q", suffix, got)
		}
	}
	// 前面还挂着反向代理的路径前缀。
	f := newAgentGoFake(t, "好")
	if _, err := newAgentGo(f.URL+"/agentgo/", "", true).Speak(context.Background(), criticReq(1, 1, "编剧")); err != nil {
		t.Fatal(err)
	}
	if got := f.only(t).Path; got != "/agentgo/v1/chat/completions" {
		t.Errorf("路径前缀应当保留：%q", got)
	}
}

func TestAgentGo_坏地址在发出请求之前就拒绝(t *testing.T) {
	f := newAgentGoFake(t, "好")
	hostPort := strings.TrimPrefix(f.URL, "http://")
	// 凡是「合法地址 + 多余的东西」的坏地址都指向假网关本身：规整没挡住的话，请求会真的到达假网关，下面的计数就会露馅
	// （指向一个没人听的端口的话，会被「连不上」的提示混过去）。
	for _, bad := range []string{
		"", "   ", "ftp://" + hostPort, hostPort, "http://", "http://user:pass-word-9@" + hostPort,
		f.URL + "?token=abc", f.URL + "#x",
	} {
		_, err := newAgentGo(bad, "", true).Speak(context.Background(), criticReq(1, 1, "编剧"))
		if err == nil || !strings.Contains(err.Error(), "council.agentgo_url") {
			t.Errorf("地址 %q 应当被拒，并告诉用户去改 council.agentgo_url：%v", bad, err)
			continue
		}
		if strings.Contains(err.Error(), "pass-word-9") || strings.Contains(err.Error(), "token=abc") {
			t.Errorf("提示里不能回显填进去的原值（可能带口令）：%v", err)
		}
	}
	if n := len(f.all()); n != 0 {
		t.Fatalf("坏地址不该发出任何请求，实际 %d 次", n)
	}
}

// recDoer 记下发给传输层的请求参数，回一个固定的成功响应。
type recDoer struct{ got transport.Request }

func (d *recDoer) Do(_ context.Context, req transport.Request) (transport.Response, error) {
	d.got = req
	body, _ := json.Marshal(map[string]any{"choices": []any{
		map[string]any{"message": map[string]any{"role": "assistant", "content": "好"}}}})
	return transport.Response{StatusCode: http.StatusOK, Body: body, Kind: transport.ErrorNone}, nil
}

func TestAgentGo_传输层的时限_整体不抢在引擎的单次上限之前_连接不干等(t *testing.T) {
	d := &recDoer{}
	sp := &app.AgentGoSpeaker{Client: d, Settings: fakeSettings{m: map[string]any{
		settings.CouncilAgentGoURL: "http://127.0.0.1:8787",
	}}}
	if _, err := sp.Speak(context.Background(), criticReq(1, 1, "编剧")); err != nil {
		t.Fatal(err)
	}
	if d.got.URL != "http://127.0.0.1:8787/v1/chat/completions" || d.got.Method != http.MethodPost {
		t.Fatalf("请求目标不对：%s %s", d.got.Method, d.got.URL)
	}
	// 传输层缺省的整体时限只有 60 秒：不显式放宽，AgentGo 一次慢回复会在引擎给的 120 秒之前被掐掉。
	if d.got.Opts.RequestTimeout <= engine.DefaultCallTimeout {
		t.Fatalf("整体时限应当比引擎的单次发言上限（%s）长，由引擎的 ctx 来定超时：%s", engine.DefaultCallTimeout, d.got.Opts.RequestTimeout)
	}
	// AgentGo 在本机，连不上基本就是没启动，别干等。
	if ct := d.got.Opts.ConnectTimeout; ct <= 0 || ct > 10*time.Second {
		t.Fatalf("连接时限应当是几秒：%s", ct)
	}
}

// ---------------------------------------------------------------- 失败要翻成给用户看的话

// respondWith 让假网关回固定的状态码与响应体。
func respondWith(code int, body string) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(code)
		_, _ = io.WriteString(w, body)
	}
}

func TestAgentGo_失败翻成给用户看的话(t *testing.T) {
	status := respondWith
	cases := []struct {
		name    string
		respond func(http.ResponseWriter, *http.Request)
		want    string
	}{
		{"401 令牌不对", status(401, "unauthorized "+agentGoInternal), "令牌"},
		{"403", status(403, agentGoInternal), "令牌"},
		{"404 地址指错了", status(404, agentGoInternal), "找不到聊天接口"},
		{"405", status(405, agentGoInternal), "找不到聊天接口"},
		{"429 繁忙", status(429, agentGoInternal), "正忙"},
		{"500", status(500, `{"error":{"message":"`+agentGoInternal+`"}}`), "处理出错"},
		{"502（网关把智能体的错误包成 502）", status(502, `{"error":{"message":"`+agentGoInternal+`"}}`), "处理出错"},
		{"其它 4xx", status(400, agentGoInternal), "没有接受这次请求"},
		{"重定向", func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "https://elsewhere.invalid/x", http.StatusFound)
		}, "重定向"},
		{"200 但没有内容（AgentGo 的网关会把智能体的错误吞掉）", func(w http.ResponseWriter, _ *http.Request) { writeChat(w, "  \n") }, "没有返回内容"},
		{"200 content 是 null", status(200, `{"choices":[{"message":{"content":null}}]}`), "没有返回内容"},
		{"200 不是 JSON（指到了别的服务）", status(200, "<html>"+agentGoInternal+"</html>"), "格式不对"},
		{"200 没有 choices", status(200, `{"choices":[]}`), "格式不对"},
		{"200 content 不是字符串", status(200, `{"choices":[{"message":{"content":[{"type":"text","text":"x"}]}}]}`), "格式不对"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newAgentGoFake(t, "")
			f.respond = c.respond
			_, err := newAgentGo(f.URL, agentGoToken, true).Speak(context.Background(), criticReq(1, 1, "编剧"))
			if err == nil {
				t.Fatal("应当失败")
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Fatalf("提示应当含 %q：%v", c.want, err)
			}
			// 上游原话、令牌一律不能出现在给用户看的话里（这句话会写进评审记录）。
			for _, secret := range []string{"SECRET-INTERNAL-DETAIL", "sk-live", agentGoToken} {
				if strings.Contains(err.Error(), secret) {
					t.Fatalf("提示里不能出现 %q：%v", secret, err)
				}
			}
			var ue *usererr.Error
			if !errors.As(err, &ue) || ue.Detail() == "" {
				t.Fatalf("应当是给用户看的错误（usererr.Error，原因留在 Detail 里给日志）：%T %v", err, err)
			}
		})
	}
}

func TestAgentGo_连不上时说明怎么办(t *testing.T) {
	f := newAgentGoFake(t, "好")
	url := f.URL
	f.Close() // 端口还在，但没人听了
	_, err := newAgentGo(url, "", true).Speak(context.Background(), criticReq(1, 1, "编剧"))
	if err == nil || !strings.Contains(err.Error(), "连不上 AgentGo") || !strings.Contains(err.Error(), "agentgo serve") ||
		!strings.Contains(err.Error(), strings.TrimPrefix(url, "http://")) {
		t.Fatalf("应当说明连不上、该启动 AgentGo、并带上地址端口：%v", err)
	}
}

func TestAgentGo_内网被出网策略挡住时说明开哪个开关(t *testing.T) {
	f := newAgentGoFake(t, "好") // httptest 在 127.0.0.1
	_, err := newAgentGo(f.URL, "", false).Speak(context.Background(), criticReq(1, 1, "编剧"))
	if err == nil || !strings.Contains(err.Error(), "provider.allow_private_network") {
		t.Fatalf("应当告诉用户打开 provider.allow_private_network：%v", err)
	}
	if n := len(f.all()); n != 0 {
		t.Fatalf("被策略挡住就不该发出请求，实际 %d 次", n)
	}
}

func TestAgentGo_回复超时(t *testing.T) {
	f := newAgentGoFake(t, "")
	f.respond = func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(5 * time.Second):
		case <-r.Context().Done():
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	_, err := newAgentGo(f.URL, "", true).Speak(ctx, criticReq(1, 1, "编剧"))
	if err == nil || !strings.Contains(err.Error(), "限定时间") {
		t.Fatalf("应当说 AgentGo 没在限定时间内回复：%v", err)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("原因里要留着 DeadlineExceeded（引擎、服务靠它分辨超时）：%v", err)
	}
}

func TestAgentGo_被取消时原样交回(t *testing.T) {
	f := newAgentGoFake(t, "")
	f.respond = func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(5 * time.Second):
		case <-r.Context().Done():
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(150*time.Millisecond, cancel)
	_, err := newAgentGo(f.URL, "", true).Speak(ctx, criticReq(1, 1, "编剧"))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("被取消要原样交回 context.Canceled（服务靠它认出是被停的，不是 AgentGo 坏了）：%v", err)
	}
	var ue *usererr.Error
	if errors.As(err, &ue) {
		t.Fatalf("被取消不该包成「AgentGo 出错」的提示：%v", err)
	}
}

// ---------------------------------------------------------------- 分派

type tagSpeaker struct {
	mu    sync.Mutex
	tag   string
	calls []engine.SpeakRequest
}

func (s *tagSpeaker) Speak(_ context.Context, req engine.SpeakRequest) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, req)
	return s.tag, nil
}

func TestRouter_按记录里的发言模型分派(t *testing.T) {
	text, ag := &tagSpeaker{tag: "text"}, &tagSpeaker{tag: "agentgo"}
	r := app.Router{Text: text, AgentGo: ag}
	for model, want := range map[string]string{domain.AgentGoModel: "agentgo", "ds4": "text", "": "text", "AgentGo": "text"} {
		got, err := r.Speak(context.Background(), engine.SpeakRequest{Model: model})
		if err != nil || got != want {
			t.Errorf("发言模型 %q 应当由 %s 发言：%q %v", model, want, got, err)
		}
	}
	if len(ag.calls) != 1 || len(text.calls) != 3 {
		t.Fatalf("分派次数不对：agentgo %d、text %d", len(ag.calls), len(text.calls))
	}
}

// ---------------------------------------------------------------- 服务：选了 AgentGo 之后

func TestSubmit_AgentGo发言_不查文本模型目录(t *testing.T) {
	e := newEnv(t, allPass)
	e.models.list = nil // tabtv 里一个文本模型都没有
	e.st.m[settings.CouncilModel] = domain.AgentGoModel
	e.st.m[settings.CouncilAgentGoURL] = "http://127.0.0.1:8787"
	e.build()

	res := submit(t, e, job(31, cleanPlan))
	if res.Outcome != gendomain.SubmitCompleted || len(res.Outputs) != 1 {
		t.Fatalf("没有文本模型也应当能用 AgentGo 开完会：%+v", res)
	}
	if got := e.store.get(31).Config.Model; got != domain.AgentGoModel {
		t.Fatalf("记录里的发言模型应当是 %q：%q", domain.AgentGoModel, got)
	}
	if e.speaker.total() == 0 {
		t.Fatal("应当发过言")
	}
	for _, c := range e.speaker.calls {
		if c.Model != domain.AgentGoModel {
			t.Fatalf("每次发言带的模型都应当是 %q（Router 凭它分派）：%q", domain.AgentGoModel, c.Model)
		}
	}
}

func TestSubmit_会商指令选AgentGo_大小写不敏感(t *testing.T) {
	e := newEnv(t, allPass)
	e.st.m[settings.CouncilModel] = "text-a" // 设置里默认走 tabtv 的文本模型，这一场用指令改成 AgentGo
	e.st.m[settings.CouncilAgentGoURL] = "http://127.0.0.1:8787"
	submit(t, e, job(32, "@会商 模型=AgentGo\n"+cleanPlan))
	run := e.store.get(32)
	if run.Config.Model != domain.AgentGoModel {
		t.Fatalf("指令里写 AgentGo（不分大小写）应当归一成 %q：%q", domain.AgentGoModel, run.Config.Model)
	}
	for _, c := range e.speaker.calls {
		if c.Model != domain.AgentGoModel {
			t.Fatalf("发言带的模型：%q", c.Model)
		}
	}
	// 另一场不写指令，仍然走设置里的文本模型：AgentGo 是这一场的选择，不是全局状态。
	submit(t, e, job(33, cleanPlan))
	if got := e.store.get(33).Config.Model; got != "text-a" {
		t.Fatalf("没写指令的会应当仍用设置里的 text-a：%q", got)
	}
}

// agentGoEnv 搭一个「发言模型 = agentgo、发言人是真的 AgentGoSpeaker」的服务环境。
func agentGoEnv(t *testing.T, speaker *app.AgentGoSpeaker) *env {
	t.Helper()
	e := newEnv(t, allPass)
	e.models.list = nil
	e.st.m[settings.CouncilModel] = domain.AgentGoModel
	e.svc.SetSpeaker(app.Router{Text: &tagSpeaker{tag: "不该被用到"}, AgentGo: speaker})
	return e
}

// 发言失败要分两类：配置问题（地址、令牌、出网策略）重试一百遍也一样 → HTTP 400 直接判失败，别进重试退避；
// 对面一时的问题（没启动、忙、出错、超时、回复异常）→ HTTP 503 让执行器退避重试。
// 两类都要在评审记录里留下给用户看的原因（用户在节点上只看到笼统的「生成失败」，原因得去评审记录里看）。
func TestSubmit_AgentGo发言失败_配置问题不重试_临时问题可重试(t *testing.T) {
	cases := []struct {
		name    string
		respond func(http.ResponseWriter, *http.Request)
		url     func(f *agentGoFake) string // 缺省用假网关的地址
		status  int
		want    string
	}{
		{"401 令牌不对", respondWith(401, "unauthorized"), nil, http.StatusBadRequest, "令牌"},
		{"404 地址指错了", respondWith(404, "x"), nil, http.StatusBadRequest, "找不到聊天接口"},
		{"400 对面不认这个请求", respondWith(400, "x"), nil, http.StatusBadRequest, "没有接受这次请求"},
		{"302 被重定向", func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "https://x.invalid/", http.StatusFound)
		},
			nil, http.StatusBadRequest, "重定向"},
		{"地址是空的", nil, func(*agentGoFake) string { return "" }, http.StatusBadRequest, "council.agentgo_url"},
		{"地址写错了", nil, func(*agentGoFake) string { return "ftp://not-agentgo" }, http.StatusBadRequest, "council.agentgo_url"},

		{"429 对面正忙", respondWith(429, "x"), nil, http.StatusServiceUnavailable, "正忙"},
		{"500 对面出错", respondWith(500, "x"), nil, http.StatusServiceUnavailable, "处理出错"},
		{"502 对面把智能体的错误包成 502", respondWith(502, "x"), nil, http.StatusServiceUnavailable, "处理出错"},
		{"200 但没有内容", func(w http.ResponseWriter, _ *http.Request) { writeChat(w, "") }, nil, http.StatusServiceUnavailable, "没有返回内容"},
		{"200 不是 OpenAI 格式", respondWith(200, "<html>"), nil, http.StatusServiceUnavailable, "格式不对"},
		{"没启动（连不上）", nil, func(f *agentGoFake) string { u := f.URL; f.Close(); return u }, http.StatusServiceUnavailable, "连不上 AgentGo"},
	}
	for i, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newAgentGoFake(t, "")
			f.respond = c.respond
			url := f.URL
			if c.url != nil {
				url = c.url(f)
			}
			e := agentGoEnv(t, newAgentGo(url, agentGoToken, true))
			gen := int64(40 + i)
			res := submit(t, e, job(gen, cleanPlan))
			wantRejected(t, res, c.status, c.want)
			run := e.store.get(gen)
			if run.Status != domain.StatusFailed || !strings.Contains(run.Error, c.want) {
				t.Fatalf("评审记录应当是失败、并留下给用户看的原因（含 %q）：%s %q", c.want, run.Status, run.Error)
			}
			if run.Config.Model != domain.AgentGoModel {
				t.Fatalf("记录里的发言模型：%q", run.Config.Model)
			}
			// 原话、令牌不能进记录。
			if strings.Contains(run.Error, agentGoToken) || strings.Contains(res.Message, agentGoToken) {
				t.Fatalf("令牌不能出现在失败原因里：%q", run.Error)
			}
		})
	}
}

func TestSubmit_AgentGo被出网策略挡住_判配置问题_不重试(t *testing.T) {
	f := newAgentGoFake(t, "好") // httptest 在 127.0.0.1
	e := agentGoEnv(t, newAgentGo(f.URL, "", false))
	res := submit(t, e, job(60, cleanPlan))
	wantRejected(t, res, http.StatusBadRequest, "provider.allow_private_network")
	if n := len(f.all()); n != 0 {
		t.Fatalf("被策略挡住就不该发出请求：%d", n)
	}
	if run := e.store.get(60); run.Status != domain.StatusFailed || !strings.Contains(run.Error, "provider.allow_private_network") {
		t.Fatalf("评审记录里应当留下该开哪个开关：%s %q", run.Status, run.Error)
	}
}

func TestSubmit_AgentGo回复超时_可重试_原因进记录(t *testing.T) {
	f := newAgentGoFake(t, "")
	f.respond = func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(5 * time.Second):
		case <-r.Context().Done():
		}
	}
	e := agentGoEnv(t, newAgentGo(f.URL, "", true))
	e.svc.SetTimeouts(time.Minute, 200*time.Millisecond) // 单次发言上限 200ms
	res := submit(t, e, job(61, cleanPlan))
	wantRejected(t, res, http.StatusServiceUnavailable, "限定时间")
	if run := e.store.get(61); run.Status != domain.StatusFailed || !strings.Contains(run.Error, "限定时间") {
		t.Fatalf("评审记录里应当说明 AgentGo 没在限定时间内回复：%s %q", run.Status, run.Error)
	}
}

// 让一场完整的会走真的 AgentGoSpeaker + 假网关：第一轮评审提意见、修改员改稿、第二轮通过。
// 假网关只会收到一条 user 消息，所以靠消息里的角色指令认出是评审还是修改员。
func TestSubmit_AgentGo发言_整场会走假网关(t *testing.T) {
	hits := &agentGoRecorder{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
			User string `json:"user"`
		}
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &body)
		hits.add(body.User)
		msg := ""
		if len(body.Messages) > 0 {
			msg = body.Messages[0].Content
		}
		switch {
		case strings.Contains(msg, "你是视频提示词设计师"):
			writeChat(w, revised)
		case strings.Contains(msg, "【修改稿】"):
			writeChat(w, passReply)
		default:
			writeChat(w, failReply("镜头一 - 画面太平 - 补一个镜头运动"))
		}
	}))
	t.Cleanup(srv.Close)

	e := newEnv(t, allPass)
	e.models.list = nil
	e.st.m[settings.CouncilModel] = domain.AgentGoModel
	e.st.m[settings.CouncilAgentGoURL] = srv.URL
	e.svc.SetSpeaker(app.Router{
		Text:    &tagSpeaker{tag: "不该被用到"},
		AgentGo: newAgentGo(srv.URL, agentGoToken, true),
	})

	res := submit(t, e, job(35, noSubtitle))
	if len(res.Outputs) != 1 || res.Outputs[0].Text != revised {
		t.Fatalf("定稿应当是修改稿：%+v", res)
	}
	run := e.store.get(35)
	if run.Verdict != domain.VerdictReady || len(run.Rounds) != 2 {
		t.Fatalf("应当两轮、READY：%s %d 轮", run.Verdict, len(run.Rounds))
	}
	// 两轮里每位评审各说两次、修改员说一次，每位角色固定在自己的一个会话里。
	got := hits.counts()
	want := map[string]int{
		"council-9001-critic-编剧": 2, "council-9001-critic-导演": 2,
		"council-9001-reviser-" + domain.ReviserRole: 1,
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("各会话的发言次数：%v，期望 %v", got, want)
	}
}

type agentGoRecorder struct {
	mu sync.Mutex
	m  map[string]int
}

func (r *agentGoRecorder) add(session string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.m == nil {
		r.m = map[string]int{}
	}
	r.m[session]++
}

func (r *agentGoRecorder) counts() map[string]int {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := map[string]int{}
	for k, v := range r.m {
		out[k] = v
	}
	return out
}
