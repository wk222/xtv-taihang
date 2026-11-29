// Package app 是付费闸门的应用层：受理时判断要不要先等人批准、批准 / 驳回、预算、过期扫描、账本。
//
// 【太行二开】设计见 docs/太行tabtv二开_系统设计_2026-11-29.md §5。
//
// 闸门只挂在"钱花出去"的两个咽喉上（见 generation/app/gate.go）：
//   - 受理（Accept）：需要批准的任务落成 awaiting_approval，没有 outbox、没有死线，Worker 看不见它；
//   - 提交（Execute）：向上游提交之前再问一次守卫 BeforeSubmit，没有批准记录就不提交。
//
// 两道门各自独立成立：就算受理那一道被绕开（旧数据、手工改库、将来某个新入口漏了钩子），
// 提交这一道仍然拦得住。
package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/li904338203/tabtv/backend/internal/gate/domain"
	gaterepo "github.com/li904338203/tabtv/backend/internal/gate/repo"
	genapp "github.com/li904338203/tabtv/backend/internal/generation/app"
	genrepo "github.com/li904338203/tabtv/backend/internal/generation/repo"
	"github.com/li904338203/tabtv/backend/internal/platform/settings"
	"github.com/li904338203/tabtv/backend/internal/transport/errcode"
	"github.com/li904338203/tabtv/backend/internal/transport/httpx"
)

// Settings 是设置表的读取端口（*settings.Store 满足）。
type Settings interface {
	Bool(key string) bool
	Int(key string) int
}

// Canceller 取消任务并善后（退款、回写节点与组、发事件）。由生成域的 Service 实现。
type Canceller interface {
	Cancel(ctx context.Context, workspaceID, id int64, reason string) error
}

// LintInput / LintResult / Linter 是机检端口。没有接入时机检结果恒为空；
// 评审会（internal/council）接入后，对视频提示词跑确定性规则（花钱之前拦下已知必翻车的写法）。
type LintInput struct {
	ModelCode, OperationCode, ResultType, Prompt string
	Params                                       json.RawMessage
	Inputs                                       []domain.BriefInput
}

type LintIssue struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type LintResult struct {
	Errors   []LintIssue `json:"errors"`
	Warnings []LintIssue `json:"warnings"`
}

type Linter interface {
	Lint(ctx context.Context, in LintInput) LintResult
}

// CouncilChecker 回答「这段要花钱的提示词评审过没有」：找工作区里一场开完了的评审会，
// 它的定稿整段出现在 prompt 里，返回那场会的编号与结论（READY / BLOCKED）；没有评审过返回 (0, "")。
// 由评审会（internal/council）实现；没接入时一律当没评审过。
type CouncilChecker interface {
	Find(ctx context.Context, workspaceID int64, prompt string) (runID int64, verdict string)
}

type Service struct {
	repo     *gaterepo.Repo
	gen      *genrepo.Repo
	settings Settings
	cancel   Canceller
	linter   Linter
	council  CouncilChecker
	nextID   func() int64
	now      func() time.Time
	log      *slog.Logger
}

var _ genapp.Gate = (*Service)(nil)

func New(r *gaterepo.Repo, gen *genrepo.Repo, st Settings, nextID func() int64, log *slog.Logger) *Service {
	if log == nil {
		log = slog.Default()
	}
	return &Service{repo: r, gen: gen, settings: st, nextID: nextID, now: time.Now, log: log}
}

// SetCanceller 接上取消端口（驳回 / 过期要靠它真正停掉任务并退款）。
func (s *Service) SetCanceller(c Canceller) { s.cancel = c }

// SetLinter 接上机检（评审会提供）。
func (s *Service) SetLinter(l Linter) { s.linter = l }

// SetCouncil 接上评审结论的查询（评审会提供）。
func (s *Service) SetCouncil(c CouncilChecker) { s.council = c }

// SetClock 仅测试用：固定"现在"。
func (s *Service) SetClock(f func() time.Time) { s.now = f }

// Config 读出当前全局配置（现读不缓存：设置页改了立刻生效）。
func (s *Service) Config() domain.Config {
	hours := s.settings.Int(settings.GateExpireHours)
	if hours < 1 {
		hours = 24
	}
	return domain.Config{
		Enabled:        s.settings.Bool(settings.GateEnabled),
		DailyBudgetFen: int64(s.settings.Int(settings.GateDailyBudgetYuan)) * 100,
		ExpireHours:    hours,
	}
}

// ---------------------------------------------------------------- genapp.Gate

// Evaluate 受理在写库之前问闸门：要不要先等批准。
func (s *Service) Evaluate(ctx context.Context, ask genapp.GateAsk) (*genapp.GateHold, error) {
	cfg := s.Config()
	if !cfg.Enabled {
		return nil, nil
	}
	pol, err := s.repo.GetPolicy(ctx, ask.ModelCode)
	if err != nil {
		return nil, httpx.Wrap(errcode.Internal, err)
	}
	if !cfg.RequiresApproval(pol, ask.ResultType) {
		return nil, nil
	}

	inputs := domain.ParseInputs(ask.Inputs)
	sums, err := s.repo.MediaChecksums(ctx, ask.WorkspaceID, domain.MediaIDs(inputs))
	if err != nil {
		return nil, httpx.Wrap(errcode.Internal, err)
	}
	prompt := domain.EffectivePrompt(inputs, ask.Params, ask.PromptSuffix)
	hash := domain.ContentHash(domain.HashInput{
		ModelCode: ask.ModelCode, OperationCode: ask.OperationCode, Prompt: prompt,
		Params: ask.Params, Inputs: domain.Identities(inputs, sums),
		DurationSec: ask.DurationSec, Count: ask.Count,
	})

	// "同内容进行中唯一"不在这里判：这里查了也只是个快照，真正的裁决是受理事务里的部分唯一索引。
	// 这里只查"以前成功过没有"，用来在批准界面提醒（不静默复用旧结果：复用会让等结果的工作流节点永远等不到）。
	prev, err := s.gen.LatestSuccessByContentHash(ctx, ask.WorkspaceID, hash)
	if err != nil {
		return nil, httpx.Wrap(errcode.Internal, err)
	}

	lint := LintResult{Errors: []LintIssue{}, Warnings: []LintIssue{}}
	if s.linter != nil {
		lint = s.linter.Lint(ctx, LintInput{
			ModelCode: ask.ModelCode, OperationCode: ask.OperationCode, ResultType: ask.ResultType,
			Prompt: prompt, Params: ask.Params, Inputs: domain.Brief(inputs),
		})
		if lint.Errors == nil {
			lint.Errors = []LintIssue{}
		}
		if lint.Warnings == nil {
			lint.Warnings = []LintIssue{}
		}
	}
	lintJSON, _ := json.Marshal(lint)
	briefJSON, _ := json.Marshal(domain.Brief(inputs))

	// 评审结论：这段提示词是不是评审会评过的定稿。无论策略要不要求评审都查并记下，审批卡上能看到。
	var councilRun int64
	var councilVerdict string
	if s.council != nil {
		councilRun, councilVerdict = s.council.Find(ctx, ask.WorkspaceID, prompt)
	}

	// 估价与规格出自同一组事实：卡片上的「数量 × 单价」与总价从同一个 EstimateUnits 来，不会对不上。
	// 规格此刻存下、之后不重算（批准的是当时看到的那一版）。
	promptRunes := domain.PromptRunes(prompt)
	specJSON, _ := json.Marshal(domain.BuildSpec(domain.SpecInput{
		ResultType: ask.ResultType, PriceUnit: ask.PriceUnit, FenPerUnit: pol.FenPerUnit,
		Count: ask.Count, DurationSec: ask.DurationSec, PromptRunes: promptRunes, Params: ask.Params,
	}))

	now := s.now()
	return &genapp.GateHold{
		ContentHash: hash,
		Record: gaterepo.Record{
			WorkspaceID: ask.WorkspaceID, ContentHash: hash,
			ModelCode: ask.ModelCode, OperationCode: ask.OperationCode, ResultType: ask.ResultType,
			EstFen:          domain.EstimateFen(ask.PriceUnit, pol.FenPerUnit, ask.Count, ask.DurationSec, promptRunes),
			Spec:            specJSON,
			EffectivePrompt: prompt, InputsBrief: briefJSON, Lint: lintJSON,
			RequireCouncil: pol.RequireCouncil, CouncilRunID: councilRun, CouncilVerdict: councilVerdict,
			PrevSuccessID: prev,
			RequestedBy:   ask.UserID, ExpiresAt: now.Add(time.Duration(cfg.ExpireHours) * time.Hour),
		},
	}, nil
}

// RecordInTx 在受理的事务里写下闸门记录：与任务、扣费同生共死。
func (s *Service) RecordInTx(ctx context.Context, tx pgx.Tx, generationID int64,
	_ genapp.GateAsk, hold *genapp.GateHold) error {
	rec, ok := hold.Record.(gaterepo.Record)
	if !ok {
		return fmt.Errorf("闸门记录类型不对：%T", hold.Record)
	}
	rec.GenerationID = generationID
	return s.repo.InsertInTx(ctx, tx, rec)
}

// BeforeSubmit 是提交上游之前的最后一道门（Executor 在领到任务后调用）。
//
//   - 有批准记录且已批准 → 放行（顺手记下第一次提交的时间）；
//   - 有记录但没批准（驳回 / 过期 / 还在等）→ ErrSubmitNotApproved；
//   - 没有记录：只有"本来就不归闸门管"（闸门关闭 / 免批准的模型 / 非视频）才放行，否则同样拦；
//   - 查库出错 → 返回错误，Executor 放回队列稍后再来。⚠️ 判断不了的时候绝不放行。
func (s *Service) BeforeSubmit(ctx context.Context, g genrepo.Generation) error {
	rec, err := s.repo.Get(ctx, g.ID)
	switch {
	case err == nil:
		if rec.Decision != domain.DecisionApproved {
			return genapp.ErrSubmitNotApproved
		}
		return s.repo.MarkSubmitted(ctx, g.ID)
	case errors.Is(err, gaterepo.ErrNotFound):
		return s.checkExempt(ctx, g)
	default:
		return err
	}
}

// checkExempt 没有闸门记录时：这个任务按当前规则本来要不要批准。
func (s *Service) checkExempt(ctx context.Context, g genrepo.Generation) error {
	cfg := s.Config()
	if !cfg.Enabled {
		return nil
	}
	modelCode, _ := snapshotFacts(g.ParamsSnapshot)
	pol, err := s.repo.GetPolicy(ctx, modelCode)
	if err != nil {
		return err
	}
	if cfg.RequiresApproval(pol, g.ResultType) {
		return genapp.ErrSubmitNotApproved
	}
	return nil
}

// snapshotFacts 从参数快照的 `_snapshot` 段取模型码与预计耗时（秒）。
func snapshotFacts(params json.RawMessage) (modelCode string, estSeconds int) {
	var x struct {
		Snap struct {
			ModelCode  string `json:"modelCode"`
			EstSeconds int    `json:"estSeconds"`
		} `json:"_snapshot"`
	}
	_ = json.Unmarshal(params, &x)
	return x.Snap.ModelCode, x.Snap.EstSeconds
}

// ---------------------------------------------------------------- 视图

// View 是一条闸门记录给界面看的样子（待批准列表、详情、账本共用）。
type View struct {
	GenerationID     int64           `json:"generationId,string"`
	ProjectID        int64           `json:"projectId,string"`
	NodeID           string          `json:"nodeId,omitempty"`
	GenerationStatus string          `json:"generationStatus"`
	ContentHash      string          `json:"contentHash"`
	ModelCode        string          `json:"modelCode"`
	OperationCode    string          `json:"operationCode"`
	ResultType       string          `json:"resultType"`
	EstFen           int64           `json:"estFen"`
	Spec             domain.Spec     `json:"spec"`
	EffectivePrompt  string          `json:"effectivePrompt"`
	Inputs           json.RawMessage `json:"inputs"`
	Lint             json.RawMessage `json:"lint"`
	RequireCouncil   bool            `json:"requireCouncil"`
	CouncilRunID     int64           `json:"councilRunId,string,omitempty"`
	CouncilVerdict   string          `json:"councilVerdict,omitempty"`
	// RequiredOverrides 批准时必须明确放行的项（机检有错 / 评审没过）。
	RequiredOverrides []string   `json:"requiredOverrides"`
	PrevSuccessID     int64      `json:"prevSuccessId,string,omitempty"`
	RequestedAt       time.Time  `json:"requestedAt"`
	ExpiresAt         time.Time  `json:"expiresAt"`
	Decision          string     `json:"decision,omitempty"`
	DecidedAt         *time.Time `json:"decidedAt,omitempty"`
	DecidedBy         int64      `json:"decidedBy,string,omitempty"`
	Overrides         []string   `json:"overrides,omitempty"`
	Note              string     `json:"note,omitempty"`
	SubmittedAt       *time.Time `json:"submittedAt,omitempty"`
}

func toView(r gaterepo.Row) View {
	required := domain.RequiredOverrides(lintErrorCount(r.Lint), r.RequireCouncil, r.CouncilVerdict)
	if required == nil {
		required = []string{}
	}
	var overrides []string
	_ = json.Unmarshal(r.Overrides, &overrides)
	// 旧记录（迁移 09003 之前受理的）存的是 {}：读出来是零值（count 为 0），界面据此不显示规格行。
	var spec domain.Spec
	_ = json.Unmarshal(r.Spec, &spec)
	return View{
		GenerationID: r.GenerationID, ProjectID: r.ProjectID, NodeID: r.NodeID,
		GenerationStatus: r.GenStatus, ContentHash: r.ContentHash,
		ModelCode: r.ModelCode, OperationCode: r.OperationCode, ResultType: r.ResultType,
		EstFen: r.EstFen, Spec: spec, EffectivePrompt: r.EffectivePrompt,
		Inputs: rawOr(r.InputsBrief, "[]"), Lint: rawOr(r.Lint, "{}"),
		RequireCouncil: r.RequireCouncil, CouncilRunID: r.CouncilRunID, CouncilVerdict: r.CouncilVerdict,
		RequiredOverrides: required, PrevSuccessID: r.PrevSuccessID,
		RequestedAt: r.RequestedAt, ExpiresAt: r.ExpiresAt,
		Decision: r.Decision, DecidedAt: r.DecidedAt, DecidedBy: r.DecidedBy,
		Overrides: overrides, Note: r.Note, SubmittedAt: r.SubmittedAt,
	}
}

func rawOr(b json.RawMessage, def string) json.RawMessage {
	if len(b) == 0 {
		return json.RawMessage(def)
	}
	return b
}

// lintErrorCount 数机检结果里 error 级问题的个数。
func lintErrorCount(raw json.RawMessage) int {
	var x struct {
		Errors []json.RawMessage `json:"errors"`
	}
	_ = json.Unmarshal(raw, &x)
	return len(x.Errors)
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

// yuan 把分格式化成"12.34"（只用在给人看的报错文案里）。
func yuan(fen int64) string { return fmt.Sprintf("%d.%02d", fen/100, fen%100) }

// startOfDay 是 now 所在本地日的零点（今日预算按本机时区的自然日算）。
func startOfDay(now time.Time) time.Time {
	y, m, d := now.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, now.Location())
}

// ---------------------------------------------------------------- 查询

// Summary 是待批准 / 账本页顶部的汇总。
type Summary struct {
	PendingCount       int   `json:"pendingCount"`
	PendingFen         int64 `json:"pendingFen"`
	TodayApprovedCount int   `json:"todayApprovedCount"`
	TodayApprovedFen   int64 `json:"todayApprovedFen"`
	// DailyBudgetFen 今日预算上限（分），0 = 不限。
	DailyBudgetFen int64 `json:"dailyBudgetFen"`
}

func (s *Service) summary(ctx context.Context, workspaceID int64) (Summary, error) {
	t, err := s.repo.Totals(ctx, workspaceID, startOfDay(s.now()))
	if err != nil {
		return Summary{}, httpx.Wrap(errcode.Internal, err)
	}
	return Summary{
		PendingCount: t.PendingCount, PendingFen: t.PendingFen,
		TodayApprovedCount: t.SinceApprovedCount, TodayApprovedFen: t.SinceApprovedFen,
		DailyBudgetFen: s.Config().DailyBudgetFen,
	}, nil
}

// Pending 待批准列表。
func (s *Service) Pending(ctx context.Context, workspaceID int64) ([]View, Summary, error) {
	rows, err := s.repo.ListPending(ctx, workspaceID, 200)
	if err != nil {
		return nil, Summary{}, httpx.Wrap(errcode.Internal, err)
	}
	sum, err := s.summary(ctx, workspaceID)
	if err != nil {
		return nil, Summary{}, err
	}
	return views(rows), sum, nil
}

// Ledger 已决定的记录（批准 / 驳回 / 过期），按决定时间新到旧。cursor 是上一页最后一条的 "<微秒时间戳>_<任务ID>"。
func (s *Service) Ledger(ctx context.Context, workspaceID int64, limit int, cursor string) ([]View, string, Summary, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	var beforeAt time.Time
	var beforeID int64
	if cursor != "" {
		msText, idText, found := strings.Cut(cursor, "_")
		ms, err1 := strconv.ParseInt(msText, 10, 64)
		id, err2 := strconv.ParseInt(idText, 10, 64)
		if !found || err1 != nil || err2 != nil || id <= 0 {
			return nil, "", Summary{}, httpx.Errf(errcode.InvalidPagination, "游标非法")
		}
		beforeAt, beforeID = time.UnixMicro(ms), id
	}
	rows, err := s.repo.ListLedger(ctx, workspaceID, limit+1, beforeAt, beforeID)
	if err != nil {
		return nil, "", Summary{}, httpx.Wrap(errcode.Internal, err)
	}
	next := ""
	if len(rows) > limit {
		rows = rows[:limit]
		last := rows[len(rows)-1]
		if last.DecidedAt != nil {
			// 微秒：库里的时间戳是微秒精度，截到毫秒会让同一毫秒内更早的几条在下一页被漏掉。
			next = fmt.Sprintf("%d_%d", last.DecidedAt.UnixMicro(), last.GenerationID)
		}
	}
	sum, err := s.summary(ctx, workspaceID)
	if err != nil {
		return nil, "", Summary{}, err
	}
	return views(rows), next, sum, nil
}

func views(rows []gaterepo.Row) []View {
	out := make([]View, 0, len(rows))
	for _, r := range rows {
		out = append(out, toView(r))
	}
	return out
}

// Detail 一条任务的闸门详情；任务不归闸门管（没有记录）时 404。
func (s *Service) Detail(ctx context.Context, workspaceID, generationID int64) (View, Summary, error) {
	row, err := s.repo.GetRow(ctx, workspaceID, generationID)
	if err != nil {
		if errors.Is(err, gaterepo.ErrNotFound) {
			return View{}, Summary{}, httpx.Errf(errcode.NotFound, "这个任务没有批准记录")
		}
		return View{}, Summary{}, httpx.Wrap(errcode.Internal, err)
	}
	sum, err := s.summary(ctx, workspaceID)
	if err != nil {
		return View{}, Summary{}, err
	}
	return toView(row), sum, nil
}

// ---------------------------------------------------------------- 配置与策略

// PolicyView / PolicyInput 是模型级策略。
type PolicyView struct {
	ModelCode      string `json:"modelCode"`
	Approve        *bool  `json:"approve"`
	FenPerUnit     int64  `json:"fenPerUnit"`
	RequireCouncil bool   `json:"requireCouncil"`
}

type PolicyInput struct {
	Approve        *bool `json:"approve"`
	FenPerUnit     int64 `json:"fenPerUnit"`
	RequireCouncil bool  `json:"requireCouncil"`
}

// ConfigView 是闸门的全局配置加全部模型策略（设置页用）。
type ConfigView struct {
	Enabled        bool         `json:"enabled"`
	DailyBudgetFen int64        `json:"dailyBudgetFen"`
	ExpireHours    int          `json:"expireHours"`
	Policies       []PolicyView `json:"policies"`
}

func (s *Service) ConfigView(ctx context.Context) (ConfigView, error) {
	pols, err := s.repo.ListPolicies(ctx)
	if err != nil {
		return ConfigView{}, httpx.Wrap(errcode.Internal, err)
	}
	cfg := s.Config()
	out := ConfigView{Enabled: cfg.Enabled, DailyBudgetFen: cfg.DailyBudgetFen,
		ExpireHours: cfg.ExpireHours, Policies: make([]PolicyView, 0, len(pols))}
	for _, p := range pols {
		out.Policies = append(out.Policies, PolicyView{ModelCode: p.ModelCode, Approve: p.Approve,
			FenPerUnit: p.FenPerUnit, RequireCouncil: p.RequireCouncil})
	}
	return out, nil
}

// SetPolicy 写入一个模型的策略。
func (s *Service) SetPolicy(ctx context.Context, modelCode string, in PolicyInput) (PolicyView, error) {
	if modelCode == "" || len(modelCode) > 64 {
		return PolicyView{}, httpx.Errf(errcode.InvalidArgument, "模型码不能为空且不超过 64 个字符")
	}
	if in.FenPerUnit < 0 || in.FenPerUnit > 100_000_000 {
		return PolicyView{}, httpx.Errf(errcode.InvalidArgument, "单价应在 0 到 100000000 分之间")
	}
	if err := s.repo.UpsertPolicy(ctx, gaterepo.Policy{ModelCode: modelCode, Approve: in.Approve,
		FenPerUnit: in.FenPerUnit, RequireCouncil: in.RequireCouncil}); err != nil {
		return PolicyView{}, httpx.Wrap(errcode.Internal, err)
	}
	return PolicyView{ModelCode: modelCode, Approve: in.Approve, FenPerUnit: in.FenPerUnit,
		RequireCouncil: in.RequireCouncil}, nil
}

// DeletePolicy 删掉一个模型的策略（回到全部默认）。
func (s *Service) DeletePolicy(ctx context.Context, modelCode string) error {
	if err := s.repo.DeletePolicy(ctx, modelCode); err != nil {
		return httpx.Wrap(errcode.Internal, err)
	}
	return nil
}
