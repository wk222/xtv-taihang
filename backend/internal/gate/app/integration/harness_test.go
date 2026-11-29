//go:build integration

// 付费闸门真库测试的公共夹具。
//
// 闸门的承诺（I1–I6）全是"并发 / 事务 / 约束"层面的：同一内容并发只能有一个活任务、批准与驳回互斥、
// 预算并发不被绕过、没批准就不提交上游。这些只有真库能证明 —— mock 只能证明"我调用了这几个函数"。
package integration

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	billingrepo "github.com/li904338203/tabtv/backend/internal/billing/repo"
	gateapp "github.com/li904338203/tabtv/backend/internal/gate/app"
	gaterepo "github.com/li904338203/tabtv/backend/internal/gate/repo"
	genapp "github.com/li904338203/tabtv/backend/internal/generation/app"
	gendomain "github.com/li904338203/tabtv/backend/internal/generation/domain"
	genrepo "github.com/li904338203/tabtv/backend/internal/generation/repo"
	"github.com/li904338203/tabtv/backend/internal/platform/id"
	"github.com/li904338203/tabtv/backend/internal/platform/settings"
	"github.com/li904338203/tabtv/backend/internal/platform/testsupport"
	"github.com/li904338203/tabtv/backend/internal/transport/errcode"
	"github.com/li904338203/tabtv/backend/internal/transport/httpx"
)

const (
	ws    = int64(7001)
	payer = int64(7002)
	user  = int64(7003)
	proj  = int64(7004)

	modelCode = "dev_video"
	// 每个计价单位 6 分、时长 10 秒 → 每条估价 60 分。
	fenPerSecond = int64(6)
	durationSec  = 10
	estFen       = fenPerSecond * durationSec
)

// ---- 假的目录、输入解析、上游、设置

type fakeQuoter struct {
	credits    int
	resultType string
}

func (f fakeQuoter) QuoteForAccept(context.Context, genapp.QuoteAsk) (genapp.QuoteAnswer, error) {
	return genapp.QuoteAnswer{
		Credits: f.credits, EstimatedSeconds: 30, ResultType: f.resultType,
		ModelID: 1, OperationID: 2, ProviderCode: "dev", APIProtocol: "dev_fake",
		PriceUnit: "per_second", PriceCredits: f.credits,
	}, nil
}

type fakeInputs struct{}

func (fakeInputs) ResolveForAccept(context.Context, int64, int64, string, string,
	json.RawMessage) (genapp.ResolvedInputs, error) {
	return genapp.ResolvedInputs{
		Inputs:     json.RawMessage(`[{"kind":"text","order":1,"text":"四只狗并排坐着"}]`),
		RoleCounts: map[string]int{"text": 1},
	}, nil
}

// fakeProvider 数上游被提交了几次 —— "上游只被提交 1 次"是闸门最硬的验收口径。
type fakeProvider struct {
	mu      sync.Mutex
	submits int
}

func (f *fakeProvider) Submit(context.Context, genapp.Job) (genapp.SubmitResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.submits++
	return genapp.SubmitResult{Outcome: gendomain.SubmitCompleted, ProviderTaskID: "up-1", Message: "fake"}, nil
}

func (f *fakeProvider) Query(context.Context, genapp.Job, string) (genapp.QueryResult, error) {
	return genapp.QueryResult{Done: true, Success: true, Progress: 100}, nil
}

func (f *fakeProvider) CanQueryByIdempotencyKey() bool { return false }

func (f *fakeProvider) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.submits
}

type refunderAdapter struct{ r *billingrepo.Repo }

func (a refunderAdapter) Refund(ctx context.Context, payerID int64, refType, refID, reason string) error {
	_, err := a.r.Refund(ctx, billingrepo.RefundInput{
		PayerID: payerID, RefType: refType, RefID: refID, Reason: reason,
		CompensationValidFor: 30 * 24 * time.Hour,
	})
	return err
}

type fakeSettings struct {
	mu    sync.Mutex
	bools map[string]bool
	ints  map[string]int
}

func (f *fakeSettings) Bool(k string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.bools[k]
}

func (f *fakeSettings) Int(k string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.ints[k]
}

func (f *fakeSettings) setBool(k string, v bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.bools[k] = v
}

func (f *fakeSettings) setInt(k string, v int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ints[k] = v
}

type fakeLinter struct{ errs int }

func (f fakeLinter) Lint(context.Context, gateapp.LintInput) gateapp.LintResult {
	var r gateapp.LintResult
	for i := 0; i < f.errs; i++ {
		r.Errors = append(r.Errors, gateapp.LintIssue{Code: "no_subtitle_declaration", Message: "缺少“不要字幕”声明"})
	}
	return r
}

// fakeCouncil 回答「这段提示词评审过没有」，并记下被问到的工作区与提示词。
type fakeCouncil struct {
	mu         sync.Mutex
	runID      int64
	verdict    string
	asks       int
	lastWS     int64
	lastPrompt string
}

func (f *fakeCouncil) Find(_ context.Context, workspaceID int64, prompt string) (int64, string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asks++
	f.lastWS, f.lastPrompt = workspaceID, prompt
	return f.runID, f.verdict
}

// ---- 环境

type env struct {
	t        *testing.T
	ctx      context.Context
	pool     *pgxpool.Pool
	nextID   func() int64
	svc      *genapp.Service
	genRepo  *genrepo.Repo
	gateRepo *gaterepo.Repo
	ledger   *billingrepo.Repo
	gate     *gateapp.Service
	st       *fakeSettings
	prov     *fakeProvider
	exec     *genapp.Executor
}

func quietLog() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// newEnv 建一个全新的库与整套服务：闸门已接上，视频估价 60 分/条，账上有 1000 积分。
func newEnv(t *testing.T) *env {
	t.Helper()
	pool := testsupport.Fresh(t)
	gen, _ := id.New(0)
	e := &env{t: t, ctx: context.Background(), pool: pool, nextID: gen.Next}
	e.genRepo = genrepo.New(pool)
	e.gateRepo = gaterepo.New(pool)
	e.ledger = billingrepo.New(pool, gen.Next)

	e.svc = genapp.New(e.genRepo, gen.Next)
	e.svc.SetQuoter(fakeQuoter{credits: 10, resultType: "video"})
	e.svc.SetInputResolver(fakeInputs{})
	e.svc.SetCredits(e.ledger)
	e.svc.SetRefunder(refunderAdapter{e.ledger})

	e.st = &fakeSettings{
		bools: map[string]bool{settings.GateEnabled: true},
		ints:  map[string]int{settings.GateExpireHours: 24},
	}
	e.gate = e.newGate()
	e.svc.SetGate(e.gate)

	e.prov = &fakeProvider{}
	e.exec = genapp.NewExecutor(e.genRepo, e.prov, quietLog())
	e.exec.MaxRunningPerPayer = 1000
	e.exec.PollInterval = 10 * time.Millisecond
	e.exec.SetRefunder(refunderAdapter{e.ledger})
	e.exec.SetGuard(e.gate)

	if _, err := e.ledger.Grant(e.ctx, billingrepo.GrantInput{
		PayerID: payer, Source: "purchase", SourceRefID: "fund", Amount: 1000,
	}); err != nil {
		t.Fatal(err)
	}
	e.setPolicy(nil, false)
	return e
}

// newGate 新建一个闸门服务实例（共用同一个库与设置）；"重启后仍在"的测试用它模拟进程重启。
func (e *env) newGate() *gateapp.Service {
	g := gateapp.New(e.gateRepo, e.genRepo, e.st, e.nextID, quietLog())
	g.SetCanceller(e.svc)
	return g
}

func (e *env) setPolicy(approve *bool, requireCouncil bool) {
	e.t.Helper()
	if err := e.gateRepo.UpsertPolicy(e.ctx, gaterepo.Policy{
		ModelCode: modelCode, Approve: approve, FenPerUnit: fenPerSecond, RequireCouncil: requireCouncil,
	}); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) accept(prompt, key string) (genapp.AcceptResult, error) {
	return e.acceptWith(prompt, key, nil)
}

// acceptWith 在默认参数之外再带一组用户参数（画幅、清晰度、是否带音频……）。
func (e *env) acceptWith(prompt, key string, extra map[string]any) (genapp.AcceptResult, error) {
	p := map[string]any{"prompt": prompt}
	for k, v := range extra {
		p[k] = v
	}
	params, _ := json.Marshal(p)
	return e.svc.Accept(e.ctx, genapp.AcceptInput{
		WorkspaceID: ws, PayerAccountID: payer, UserID: user, ProjectID: proj,
		NodeID: "n_video_1", OperationCode: "text2video", ModelCode: modelCode,
		IdempotencyKey: key, Count: 1, DurationSec: durationSec, Params: params,
	})
}

func (e *env) mustAccept(prompt, key string) int64 {
	e.t.Helper()
	return e.mustAcceptWith(prompt, key, nil)
}

func (e *env) mustAcceptWith(prompt, key string, extra map[string]any) int64 {
	e.t.Helper()
	res, err := e.acceptWith(prompt, key, extra)
	if err != nil {
		e.t.Fatalf("受理失败：%v", err)
	}
	return res.Generation.ID
}

func (e *env) approve(id int64, overrides ...string) (gateapp.View, error) {
	e.t.Helper()
	d, _, err := e.gate.Detail(e.ctx, ws, id)
	if err != nil {
		e.t.Fatalf("取详情失败：%v", err)
	}
	return e.gate.Approve(e.ctx, gateapp.ApproveInput{
		WorkspaceID: ws, GenerationID: id, UserID: user, ContentHash: d.ContentHash, Overrides: overrides,
	})
}

func (e *env) mustApprove(id int64, overrides ...string) {
	e.t.Helper()
	if _, err := e.approve(id, overrides...); err != nil {
		e.t.Fatalf("批准失败：%v", err)
	}
}

func (e *env) status(id int64) string {
	e.t.Helper()
	var s string
	if err := e.pool.QueryRow(e.ctx, `select status from generation where id = $1`, id).Scan(&s); err != nil {
		e.t.Fatal(err)
	}
	return s
}

func (e *env) count(sql string, args ...any) int {
	e.t.Helper()
	var n int
	if err := e.pool.QueryRow(e.ctx, sql, args...).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

func (e *env) outbox(id int64) int {
	return e.count(`select count(*) from outbox_message where aggregate_type = 'generation' and aggregate_id = $1`, id)
}

func (e *env) balance() int {
	e.t.Helper()
	b, err := e.ledger.Balance(e.ctx, payer)
	if err != nil {
		e.t.Fatal(err)
	}
	return int(b)
}

func (e *env) decision(id int64) string {
	e.t.Helper()
	var d string
	if err := e.pool.QueryRow(e.ctx,
		`select coalesce(decision,'') from gate_record where generation_id = $1`, id).Scan(&d); err != nil {
		e.t.Fatal(err)
	}
	return d
}

func bizCode(err error) errcode.Code {
	var be *httpx.BizError
	if errors.As(err, &be) {
		return be.Code
	}
	return 0
}

func bizDetails(err error) map[string]any {
	var be *httpx.BizError
	if errors.As(err, &be) {
		return be.Details
	}
	return nil
}

func boolPtr(b bool) *bool { return &b }
