package app_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/li904338203/tabtv/backend/internal/council/app"
	"github.com/li904338203/tabtv/backend/internal/council/domain"
	"github.com/li904338203/tabtv/backend/internal/council/engine"
	"github.com/li904338203/tabtv/backend/internal/council/repo"
	gateapp "github.com/li904338203/tabtv/backend/internal/gate/app"
	genapp "github.com/li904338203/tabtv/backend/internal/generation/app"
	gendomain "github.com/li904338203/tabtv/backend/internal/generation/domain"
	"github.com/li904338203/tabtv/backend/internal/platform/settings"
)

const (
	// 能过机检的方案（同引擎测试）：首尾都有「无字幕」声明，没有引号台词。
	cleanPlan  = "无字幕、无水印的干净画面。一只黑色太行犬四脚着地站在院子的地面上，镜头缓慢推近。结尾再次声明：无字幕。"
	revised    = "【修改稿】无字幕。黑狗四脚着地站在地面，镜头缓慢推近。再次声明：无字幕。"
	noSubtitle = "黑狗站在院子里，镜头缓慢推近。" // 机检必拦：首尾都没有无字幕声明
	passReply  = `{"pass": true, "issues": [], "suggestions": []}`
	wsID       = int64(500)
)

func failReply(issue string) string {
	b, _ := json.Marshal(map[string]any{"pass": false, "issues": []string{issue}, "suggestions": []string{}})
	return string(b)
}

// ---------------------------------------------------------------- 假的外部世界

// memStore 是内存里的评审记录：语义对齐 repo.Repo（唯一键 generation_id；写入只认进行中的记录）。
type memStore struct {
	mu       sync.Mutex
	runs     map[int64]domain.Run // 以任务号为键
	saves    int
	saveErr  func(n int) error // 第 n 次写入要不要失败
	staleErr error             // 读「久没动静的记录」失败
	beginErr error             // 建记录失败
	byIDErr  error             // 按记录号读失败
}

func newStore() *memStore { return &memStore{runs: map[int64]domain.Run{}} }

// clone 深拷一份记录，像库一样「写进去的和读出来的互不相干」。
//
// ⚠️ 必须解码进**全新的变量**：直接 json.Unmarshal 进 `c.Rounds` / `c.Config` 会复用原切片的底层数组，
// 等于在写引擎正在并行读的那块内存（-race 抓到过：评审并行遍历 cfg.Critics 时被它覆写）。
func clone(r domain.Run) domain.Run {
	c := r
	var rounds []domain.Round
	b, _ := json.Marshal(r.Rounds)
	_ = json.Unmarshal(b, &rounds)
	if rounds == nil {
		rounds = []domain.Round{}
	}
	c.Rounds = rounds
	var cfg domain.Config
	b, _ = json.Marshal(r.Config)
	_ = json.Unmarshal(b, &cfg)
	c.Config = cfg
	if r.FinishedAt != nil {
		t := *r.FinishedAt
		c.FinishedAt = &t
	}
	return c
}

func (m *memStore) Begin(_ context.Context, run domain.Run) (domain.Run, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.beginErr != nil {
		return domain.Run{}, false, m.beginErr
	}
	if old, ok := m.runs[run.GenerationID]; ok {
		return clone(old), false, nil
	}
	c := clone(run)
	c.UpdatedAt = time.Now()
	m.runs[run.GenerationID] = c
	return clone(c), true, nil
}

func (m *memStore) ByGeneration(_ context.Context, gen int64) (domain.Run, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.runs[gen]
	if !ok {
		return domain.Run{}, repo.ErrNotFound
	}
	return clone(r), nil
}

func (m *memStore) ByGenerationInWorkspace(ctx context.Context, ws, gen int64) (domain.Run, error) {
	r, err := m.ByGeneration(ctx, gen)
	if err == nil && r.WorkspaceID != ws {
		return domain.Run{}, repo.ErrNotFound
	}
	return r, err
}

func (m *memStore) ByIDInWorkspace(_ context.Context, ws, id int64) (domain.Run, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.byIDErr != nil {
		return domain.Run{}, m.byIDErr
	}
	for _, r := range m.runs {
		if r.ID == id && r.WorkspaceID == ws {
			return clone(r), nil
		}
	}
	return domain.Run{}, repo.ErrNotFound
}

func (m *memStore) Reopen(_ context.Context, id int64) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for g, r := range m.runs {
		if r.ID == id && (r.Status == domain.StatusFailed || r.Status == domain.StatusCancelled) {
			r.Status, r.Error, r.FinishedAt, r.UpdatedAt = domain.StatusRunning, "", nil, time.Now()
			m.runs[g] = r
			return true, nil
		}
	}
	return false, nil
}

func (m *memStore) Save(_ context.Context, run *domain.Run) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.saves++
	if m.saveErr != nil {
		if err := m.saveErr(m.saves); err != nil {
			return err
		}
	}
	stored, ok := m.runs[run.GenerationID]
	if !ok || stored.Status != domain.StatusRunning {
		return repo.ErrNotRunning
	}
	next := clone(*run)
	next.Config, next.Input, next.WorkspaceID = stored.Config, stored.Input, stored.WorkspaceID // 开会时定下，之后不改
	next.UpdatedAt = time.Now()
	m.runs[run.GenerationID] = next
	return nil
}

// Stale 对齐 repo.Stale：进行中且 updated_at 早于「现在 - idle」，最久没动的在前。
func (m *memStore) Stale(_ context.Context, idle time.Duration, limit int) ([]domain.Run, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.staleErr != nil {
		return nil, m.staleErr
	}
	var out []domain.Run
	for _, r := range m.runs {
		if r.Status == domain.StatusRunning && r.UpdatedAt.Before(time.Now().Add(-idle)) {
			out = append(out, clone(r))
		}
	}
	sort.Slice(out, func(a, b int) bool {
		if !out[a].UpdatedAt.Equal(out[b].UpdatedAt) {
			return out[a].UpdatedAt.Before(out[b].UpdatedAt)
		}
		return out[a].ID < out[b].ID
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// age 把一场会的「上次写入」拨到 d 之前（测试里没有真的等）。
func (m *memStore) age(gen int64, d time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.runs[gen]
	r.UpdatedAt = time.Now().Add(-d)
	m.runs[gen] = r
}

func (m *memStore) FindReviewed(_ context.Context, ws int64, prompt string) (domain.Run, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var best *domain.Run
	for _, r := range m.runs {
		if r.WorkspaceID != ws || r.Verdict == "" || utf8.RuneCountInString(r.FinalText) < repo.MinReviewedRunes ||
			!strings.Contains(prompt, r.FinalText) {
			continue
		}
		if best == nil || (r.Verdict == domain.VerdictReady && best.Verdict != domain.VerdictReady) {
			c := clone(r)
			best = &c
		}
	}
	if best == nil {
		return domain.Run{}, repo.ErrNotFound
	}
	return *best, nil
}

func (m *memStore) get(gen int64) domain.Run {
	m.mu.Lock()
	defer m.mu.Unlock()
	return clone(m.runs[gen])
}

type fakeGens struct {
	mu     sync.Mutex
	status string
	beats  int
	last   int
	// 单个任务的状态 / 读取失败（没设的任务一律用 status）：收尾孤儿的测试要让不同任务处在不同状态。
	byGen   map[int64]string
	infoErr map[int64]error
}

func (g *fakeGens) Info(_ context.Context, id int64) (app.GenInfo, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if err := g.infoErr[id]; err != nil {
		return app.GenInfo{}, err
	}
	if st, ok := g.byGen[id]; ok {
		return app.GenInfo{WorkspaceID: wsID, Status: st}, nil
	}
	return app.GenInfo{WorkspaceID: wsID, Status: g.status}, nil
}

func (g *fakeGens) setGen(id int64, status string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.byGen == nil {
		g.byGen = map[int64]string{}
	}
	g.byGen[id] = status
}

func (g *fakeGens) failInfo(id int64, err error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.infoErr == nil {
		g.infoErr = map[int64]error{}
	}
	g.infoErr[id] = err
}

func (g *fakeGens) Heartbeat(_ context.Context, _ int64, progress int) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.beats++
	g.last = progress
	return nil
}

func (g *fakeGens) setStatus(s string) {
	g.mu.Lock()
	g.status = s
	g.mu.Unlock()
}

type fakeModels struct {
	list []string
	err  error
}

func (f fakeModels) TextModels(context.Context) ([]string, error) { return f.list, f.err }

type fakeSettings struct{ m map[string]any }

func (f fakeSettings) Int(k string) int {
	if v, ok := f.m[k].(int); ok {
		return v
	}
	return 0
}
func (f fakeSettings) String(k string) string {
	if v, ok := f.m[k].(string); ok {
		return v
	}
	return ""
}

// scriptSpeaker 按脚本回话并记下每一次发言。
type scriptSpeaker struct {
	mu    sync.Mutex
	calls []engine.SpeakRequest
	fn    func(ctx context.Context, req engine.SpeakRequest) (string, error)
}

func (s *scriptSpeaker) Speak(ctx context.Context, req engine.SpeakRequest) (string, error) {
	s.mu.Lock()
	s.calls = append(s.calls, req)
	s.mu.Unlock()
	return s.fn(ctx, req)
}

func (s *scriptSpeaker) count(kind engine.Kind) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, c := range s.calls {
		if c.Kind == kind {
			n++
		}
	}
	return n
}

func (s *scriptSpeaker) total() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.calls)
}

// ---------------------------------------------------------------- 搭台

type env struct {
	store   *memStore
	gens    *fakeGens
	st      fakeSettings
	models  fakeModels
	speaker *scriptSpeaker
	svc     *app.Service
}

func allPass(engine.SpeakRequest) (string, error) { return passReply, nil }

func newEnv(t *testing.T, fn func(engine.SpeakRequest) (string, error)) *env {
	t.Helper()
	e := &env{
		store: newStore(), gens: &fakeGens{status: gendomain.StatusRunning},
		st: fakeSettings{m: map[string]any{
			settings.CouncilModel: "", settings.CouncilRounds: 3, settings.CouncilCritics: "编剧,导演",
			settings.CouncilMaxParallel: 2, settings.CouncilLintMode: "enforce",
		}},
		models: fakeModels{list: []string{"text-a", "text-b"}},
		speaker: &scriptSpeaker{fn: func(_ context.Context, req engine.SpeakRequest) (string, error) {
			return fn(req)
		}},
	}
	e.build()
	return e
}

func (e *env) build() {
	e.svc = app.New(e.store, e.gens, e.models, e.st, e.speaker, func() int64 { return 9001 },
		slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func job(gen int64, texts ...string) genapp.Job { return jobWith(gen, "", "", texts...) }

// jobWith 拼一个评审会任务：上游文本（按连线顺序）、本节点的提示词参数、素材词后缀。
func jobWith(gen int64, prompt, suffix string, texts ...string) genapp.Job {
	ins := make([]map[string]any, 0, len(texts))
	for i, t := range texts {
		ins = append(ins, map[string]any{"kind": "text", "order": i + 1, "text": t})
	}
	inputs, _ := json.Marshal(ins)
	params, _ := json.Marshal(map[string]any{
		"prompt":    prompt,
		"_snapshot": map[string]any{"modelCode": domain.ModelCode, "promptSuffix": suffix},
	})
	return genapp.Job{
		GenerationID: gen, OperationCode: domain.Operation, ModelCode: domain.ModelCode, ResultType: "text",
		Params: params, Inputs: inputs,
	}
}

func submit(t *testing.T, e *env, j genapp.Job) genapp.SubmitResult {
	t.Helper()
	res, err := e.svc.Submit(context.Background(), j)
	if err != nil {
		t.Fatalf("Submit 返回了错误（应当只用结果表达失败）：%v", err)
	}
	return res
}

func wantRejected(t *testing.T, res genapp.SubmitResult, status int, contains string) {
	t.Helper()
	if res.Outcome != gendomain.SubmitRejected || res.HTTPStatus != status || !strings.Contains(res.Message, contains) {
		t.Fatalf("应当被拒（HTTP %d，信息含 %q）：%+v", status, contains, res)
	}
}

// ---------------------------------------------------------------- 开会

func TestSubmit_开完一场会_定稿作为文本产物交回(t *testing.T) {
	e := newEnv(t, func(engine.SpeakRequest) (string, error) { return passReply, nil })
	res := submit(t, e, job(7, cleanPlan))
	if res.Outcome != gendomain.SubmitCompleted || len(res.Outputs) != 1 {
		t.Fatalf("应当完成并交回一个产物：%+v", res)
	}
	out := res.Outputs[0]
	if out.Type != "text" || out.Text != cleanPlan {
		t.Fatalf("产物应当是定稿文本：%+v", out)
	}
	var meta struct {
		Council struct {
			RunID, Verdict, FinalHash string
			Rounds, Version           int
		} `json:"council"`
	}
	if err := json.Unmarshal(out.Meta, &meta); err != nil {
		t.Fatal(err)
	}
	if meta.Council.RunID != "9001" || meta.Council.Verdict != domain.VerdictReady || meta.Council.Rounds != 1 ||
		meta.Council.FinalHash != domain.PlanHash(cleanPlan) || meta.Council.Version != domain.Version {
		t.Fatalf("产物元信息里应带评审结论：%s", out.Meta)
	}
	run := e.store.get(7)
	if run.Status != domain.StatusDone || run.Verdict != domain.VerdictReady || run.WorkspaceID != wsID {
		t.Fatalf("记录应当是 done/READY 且归属工作区：%+v", run)
	}
	if run.Config.Model != "text-a" || run.Config.Rounds != 3 {
		t.Fatalf("没指定发言模型时取第一个可用的文本模型：%+v", run.Config)
	}
	if e.gens.beats == 0 || e.gens.last > 95 {
		t.Fatalf("每一步都要给任务刷心跳，进度在完成前不超过 95：beats=%d last=%d", e.gens.beats, e.gens.last)
	}
}

func TestSubmit_评审提意见_修改后通过(t *testing.T) {
	e := newEnv(t, func(req engine.SpeakRequest) (string, error) {
		switch {
		case req.Kind == engine.KindReviser:
			return revised, nil
		case strings.Contains(req.User, "【修改稿】"): // 第二轮评的是修改稿
			return passReply, nil
		}
		return failReply("镜头太平"), nil
	})
	res := submit(t, e, job(7, cleanPlan))
	if res.Outcome != gendomain.SubmitCompleted || res.Outputs[0].Text != revised {
		t.Fatalf("应当交回修改后的定稿：%+v", res)
	}
	if run := e.store.get(7); len(run.Rounds) != 2 || run.Verdict != domain.VerdictReady {
		t.Fatalf("应当两轮、READY：%+v", run)
	}
}

func TestSubmit_输入按连线顺序拼接_指令行不进评审内容(t *testing.T) {
	e := newEnv(t, allPass)
	submit(t, e, jobWith(7, "第三段：节点自己的提示词", "第四段：素材词",
		"第一段：上游甲\n@会商 轮数=2 模型=text-b", "第二段：上游乙"))
	run := e.store.get(7)
	want := "第一段：上游甲\n第二段：上游乙\n第三段：节点自己的提示词\n第四段：素材词"
	if run.Input != want {
		t.Fatalf("输入应当按 上游文本→节点提示词→素材词 拼，并去掉指令行：\n%q\n%q", run.Input, want)
	}
	if run.Config.Rounds != 2 || run.Config.Model != "text-b" {
		t.Fatalf("指令行应当改这一场的配置：%+v", run.Config)
	}
}

// 输入不合格：直接拒（HTTP 400，执行器不重试），一次发言都不花。
// 拒掉之后留下什么记录，见 prepare_fail_test.go。
func TestSubmit_输入不合格直接拒绝_不重试(t *testing.T) {
	e := newEnv(t, allPass)
	wantRejected(t, submit(t, e, job(1)), http.StatusBadRequest, "没有可评审的文字")
	wantRejected(t, submit(t, e, job(2, "   \n  ")), http.StatusBadRequest, "没有可评审的文字")
	wantRejected(t, submit(t, e, job(3, strings.Repeat("字", domain.MaxInputRunes+1))), http.StatusBadRequest, "输入太长")
	if e.speaker.total() != 0 {
		t.Fatalf("输入不合格不该花一次发言，实际 %d 次", e.speaker.total())
	}
}

func TestSubmit_发言模型的选择(t *testing.T) {
	t.Run("设置里指定", func(t *testing.T) {
		e := newEnv(t, allPass)
		e.st.m[settings.CouncilModel] = "text-b"
		submit(t, e, job(7, cleanPlan))
		if m := e.store.get(7).Config.Model; m != "text-b" {
			t.Fatalf("应当用设置里指定的模型：%s", m)
		}
	})
	t.Run("指定的模型不可用", func(t *testing.T) {
		e := newEnv(t, allPass)
		e.st.m[settings.CouncilModel] = "写错了的模型"
		wantRejected(t, submit(t, e, job(7, cleanPlan)), http.StatusBadRequest, "写错了的模型 不可用")
	})
	t.Run("不能让评审会自己发言", func(t *testing.T) {
		e := newEnv(t, allPass)
		e.st.m[settings.CouncilModel] = domain.ModelCode
		wantRejected(t, submit(t, e, job(7, cleanPlan)), http.StatusBadRequest, "不能是评审会自己")
	})
	t.Run("一个文本模型都没有", func(t *testing.T) {
		e := newEnv(t, allPass)
		e.models.list = nil
		e.build()
		wantRejected(t, submit(t, e, job(7, cleanPlan)), http.StatusBadRequest, "没有可用的文本模型")
	})
	t.Run("读不到模型列表可以重试", func(t *testing.T) {
		e := newEnv(t, allPass)
		e.models.err = errors.New("pg: 连接被拒绝")
		e.build()
		res := submit(t, e, job(7, cleanPlan))
		wantRejected(t, res, http.StatusServiceUnavailable, "读取模型列表失败")
		if strings.Contains(res.Message, "pg:") {
			t.Fatalf("底层原因不该给用户看：%s", res.Message)
		}
	})
}

// ---------------------------------------------------------------- 幂等与续跑

func TestSubmit_同一个任务重复提交_不再开第二场会(t *testing.T) {
	e := newEnv(t, allPass)
	first := submit(t, e, job(7, cleanPlan))
	calls := e.speaker.total()
	second := submit(t, e, job(7, cleanPlan))
	if second.Outcome != gendomain.SubmitCompleted || second.Outputs[0].Text != first.Outputs[0].Text {
		t.Fatalf("重复提交应当直接取回同一个结果：%+v", second)
	}
	if e.speaker.total() != calls || len(e.store.runs) != 1 {
		t.Fatalf("重复提交不该再发言、不该再建记录：发言 %d→%d，记录 %d", calls, e.speaker.total(), len(e.store.runs))
	}
}

func TestSubmit_发言失败_可重试_重试时接着开(t *testing.T) {
	fail := true
	e := newEnv(t, func(req engine.SpeakRequest) (string, error) {
		switch {
		case req.Kind == engine.KindReviser:
			return revised, nil
		case strings.Contains(req.User, "【修改稿】"):
			if fail {
				return "", errors.New("上游模型暂时不可用，请稍后重试")
			}
			return passReply, nil
		}
		return failReply("镜头太平"), nil
	})

	res := submit(t, e, job(7, cleanPlan))
	wantRejected(t, res, http.StatusServiceUnavailable, "上游模型暂时不可用")
	run := e.store.get(7)
	if run.Status != domain.StatusFailed || !strings.Contains(run.Error, "上游模型暂时不可用") {
		t.Fatalf("记录应当是 failed 并写明原因：%+v", run)
	}
	done := 0
	for _, r := range run.Rounds {
		if r.Done() {
			done++
		}
	}
	if done != 1 {
		t.Fatalf("第一轮已经完整开完，应当留在记录里：%+v", run.Rounds)
	}

	fail = false
	revisers := e.speaker.count(engine.KindReviser)
	res = submit(t, e, job(7, cleanPlan))
	if res.Outcome != gendomain.SubmitCompleted || res.Outputs[0].Text != revised {
		t.Fatalf("重试应当接着开完：%+v", res)
	}
	if n := e.speaker.count(engine.KindReviser); n != revisers {
		t.Fatalf("已经开完的第一轮不该重做（修改员再被叫了 %d 次）", n-revisers)
	}
	if run = e.store.get(7); run.Status != domain.StatusDone || run.Error != "" || len(run.Rounds) != 2 {
		t.Fatalf("续跑后应当 done、清掉错误、共两轮：%+v", run)
	}
}

// ---------------------------------------------------------------- 取消、超时、关停

func TestSubmit_任务被取消_立刻停手(t *testing.T) {
	e := newEnv(t, nil)
	e.speaker.fn = func(context.Context, engine.SpeakRequest) (string, error) {
		e.gens.setStatus(gendomain.StatusCancelled) // 第一位评审说完话，任务就被用户取消了
		return failReply("镜头太平"), nil
	}
	res := submit(t, e, job(7, cleanPlan))
	wantRejected(t, res, http.StatusBadRequest, "任务已取消")
	if run := e.store.get(7); run.Status != domain.StatusCancelled {
		t.Fatalf("记录应当是 cancelled：%s", run.Status)
	}
	if n := e.speaker.total(); n > 2 {
		t.Fatalf("取消之后不该继续花钱，实际发言 %d 次", n)
	}
}

func TestSubmit_整场超时_不再重试(t *testing.T) {
	e := newEnv(t, nil)
	e.speaker.fn = func(ctx context.Context, _ engine.SpeakRequest) (string, error) {
		<-ctx.Done()
		return "", ctx.Err()
	}
	e.svc.SetTimeouts(100*time.Millisecond, 10*time.Second)
	res := submit(t, e, job(7, cleanPlan))
	wantRejected(t, res, http.StatusBadRequest, "没开完")
	if run := e.store.get(7); run.Status != domain.StatusFailed || !strings.Contains(run.Error, "没开完") {
		t.Fatalf("记录应当是 failed 并写明超时：%+v", run)
	}
}

func TestSubmit_进程关停_记录原样留着_交给恢复扫描(t *testing.T) {
	e := newEnv(t, nil)
	ctx, cancel := context.WithCancel(context.Background())
	e.speaker.fn = func(c context.Context, _ engine.SpeakRequest) (string, error) {
		cancel() // 开会开到一半，进程要退出了
		<-c.Done()
		return "", c.Err()
	}
	res, err := e.svc.Submit(ctx, job(7, cleanPlan))
	if !errors.Is(err, context.Canceled) || res.Outcome != "" {
		t.Fatalf("关停应当返回 ctx 错误、不给出结果：%+v %v", res, err)
	}
	if run := e.store.get(7); run.Status != domain.StatusRunning || run.Error != "" {
		t.Fatalf("记录应当仍是进行中、不判失败：%+v", run)
	}
}

func TestSubmit_库里已经定了结论_迟到的写入作废_不重试(t *testing.T) {
	e := newEnv(t, allPass)
	e.store.saveErr = func(n int) error {
		if n >= 2 {
			return repo.ErrNotRunning // 开到一半，这场会已经被别处判了失败 / 取消
		}
		return nil
	}
	wantRejected(t, submit(t, e, job(7, cleanPlan)), http.StatusBadRequest, "评审会已经结束")
}

func TestSubmit_记录落不了库_可重试且不泄露底层原因(t *testing.T) {
	e := newEnv(t, allPass)
	e.store.saveErr = func(n int) error {
		if n >= 2 {
			return errors.New("pg: connection refused 127.0.0.1:5432")
		}
		return nil
	}
	res := submit(t, e, job(7, cleanPlan))
	wantRejected(t, res, http.StatusServiceUnavailable, "记录评审进度失败")
	if strings.Contains(res.Message, "127.0.0.1") || strings.Contains(res.Message, "pg:") {
		t.Fatalf("底层原因不该给用户看：%s", res.Message)
	}
}

// ---------------------------------------------------------------- 接到执行器前面

type nextProvider struct {
	submits []string
	queries int
	canQ    bool
}

func (n *nextProvider) Submit(_ context.Context, j genapp.Job) (genapp.SubmitResult, error) {
	n.submits = append(n.submits, j.ModelCode)
	return genapp.SubmitResult{Outcome: gendomain.SubmitAccepted, ProviderTaskID: "up-1"}, nil
}

func (n *nextProvider) Query(context.Context, genapp.Job, string) (genapp.QueryResult, error) {
	n.queries++
	return genapp.QueryResult{Done: true, Success: true}, nil
}

func (n *nextProvider) CanQueryByIdempotencyKey() bool { return n.canQ }

func TestWrap_只截评审会模型_其余原样交给后面的上游(t *testing.T) {
	e := newEnv(t, allPass)
	next := &nextProvider{canQ: true}
	p := e.svc.Wrap(next)

	other := genapp.Job{GenerationID: 8, ModelCode: "some_video", OperationCode: "text2video", ResultType: "video"}
	res, err := p.Submit(context.Background(), other)
	if err != nil || res.Outcome != gendomain.SubmitAccepted || len(next.submits) != 1 || next.submits[0] != "some_video" {
		t.Fatalf("别的模型应当原样交给后面的上游：%+v %v %v", res, err, next.submits)
	}
	if _, err := p.Query(context.Background(), other, "up-1"); err != nil || next.queries != 1 {
		t.Fatalf("别的模型的查询也原样交给后面：%v %d", err, next.queries)
	}

	res, err = p.Submit(context.Background(), job(7, cleanPlan))
	if err != nil || res.Outcome != gendomain.SubmitCompleted || len(next.submits) != 1 {
		t.Fatalf("评审会模型应当自己开会、不碰后面的上游：%+v %v %v", res, err, next.submits)
	}
	if _, err := p.Query(context.Background(), job(7, cleanPlan), "x"); err == nil || next.queries != 1 {
		t.Fatalf("评审会没有可查询的上游任务，查询应当报错而不是被转走：%v %d", err, next.queries)
	}
	// 这个口只在「提交结果不确定」时被问，决定的是要不要重发给真正的上游：必须如实转给后面，不能替评审会回答。
	if !p.CanQueryByIdempotencyKey() {
		t.Fatal("应当原样转发后面上游的答案")
	}
	next.canQ = false
	if p.CanQueryByIdempotencyKey() {
		t.Fatal("后面不能反查时，这里也不能说能")
	}
}

// ---------------------------------------------------------------- 给闸门的两样东西

func TestGateLinter_只查视频_按设置里的严重度(t *testing.T) {
	e := newEnv(t, allPass)
	lint := e.svc.GateLinter()
	ctx := context.Background()

	res := lint.Lint(ctx, gateapp.LintInput{ResultType: "video", Prompt: noSubtitle})
	if len(res.Errors) == 0 {
		t.Fatalf("没有无字幕声明的视频提示词应当有机检错误：%+v", res)
	}
	if res := lint.Lint(ctx, gateapp.LintInput{ResultType: "video", Prompt: cleanPlan}); len(res.Errors) != 0 {
		t.Fatalf("干净的方案不该有错误：%+v", res)
	}
	if res := lint.Lint(ctx, gateapp.LintInput{ResultType: "image", Prompt: noSubtitle}); len(res.Errors)+len(res.Warnings) != 0 {
		t.Fatalf("规则是给视频提示词写的，别的类型不查：%+v", res)
	}
	e.st.m[settings.CouncilLintMode] = "warn"
	if res := lint.Lint(ctx, gateapp.LintInput{ResultType: "video", Prompt: noSubtitle}); len(res.Errors) != 0 || len(res.Warnings) == 0 {
		t.Fatalf("warn 模式命中只算警告：%+v", res)
	}
	e.st.m[settings.CouncilLintMode] = "off"
	if res := lint.Lint(ctx, gateapp.LintInput{ResultType: "video", Prompt: noSubtitle}); len(res.Errors)+len(res.Warnings) != 0 {
		t.Fatalf("off 模式不查：%+v", res)
	}
	// 没有命中时也要给空数组而不是 null：审批卡的 JSON 里 errors / warnings 永远是数组。
	b, _ := json.Marshal(lint.Lint(ctx, gateapp.LintInput{ResultType: "video", Prompt: cleanPlan}))
	if !strings.Contains(string(b), `"errors":[]`) || !strings.Contains(string(b), `"warnings":[]`) {
		t.Fatalf("空结果应当序列化成空数组：%s", b)
	}
}

func TestGateCouncil_认评审过的定稿(t *testing.T) {
	e := newEnv(t, allPass)
	submit(t, e, job(7, cleanPlan))
	c := e.svc.GateCouncil()
	ctx := context.Background()

	id, verdict := c.Find(ctx, wsID, "镜头一：\n"+cleanPlan+"\n（节点自己的补充）")
	if id != 9001 || verdict != domain.VerdictReady {
		t.Fatalf("定稿整段出现在提示词里应当认出来：%d %q", id, verdict)
	}
	if id, verdict := c.Find(ctx, wsID, "完全不相干的另一段提示词，没有评审过。"); id != 0 || verdict != "" {
		t.Fatalf("没评审过应当返回 (0, \"\")：%d %q", id, verdict)
	}
	if id, _ := c.Find(ctx, wsID+1, cleanPlan); id != 0 {
		t.Fatalf("别的工作区评审过的不算：%d", id)
	}
}

func TestDetail_按工作区取评审记录(t *testing.T) {
	e := newEnv(t, allPass)
	ctx := context.Background()
	if _, err := e.svc.Detail(ctx, wsID, 7); err == nil || !strings.Contains(err.Error(), "没有评审记录") {
		t.Fatalf("没开过会应当说没有评审记录：%v", err)
	}
	submit(t, e, job(7, cleanPlan))
	run, err := e.svc.Detail(ctx, wsID, 7)
	if err != nil || run.Verdict != domain.VerdictReady || len(run.Rounds) != 1 {
		t.Fatalf("应当取到评审记录：%+v %v", run, err)
	}
	if _, err := e.svc.Detail(ctx, wsID+1, 7); err == nil {
		t.Fatal("别的工作区取不到（按 404 处理，不泄露存在性）")
	}
}
