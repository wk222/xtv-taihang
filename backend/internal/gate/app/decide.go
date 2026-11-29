package app

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/li904338203/tabtv/backend/internal/gate/domain"
	gaterepo "github.com/li904338203/tabtv/backend/internal/gate/repo"
	gendomain "github.com/li904338203/tabtv/backend/internal/generation/domain"
	genrepo "github.com/li904338203/tabtv/backend/internal/generation/repo"
	"github.com/li904338203/tabtv/backend/internal/transport/errcode"
	"github.com/li904338203/tabtv/backend/internal/transport/httpx"
)

// ApproveInput 是一次批准。ContentHash 必须是界面上给人看的那一份的哈希：批准的是"看到的内容"。
type ApproveInput struct {
	WorkspaceID, GenerationID, UserID int64
	ContentHash                       string
	// Overrides 对机检有错 / 评审没过明确放行的项（"lint" / "council"）。
	Overrides []string
	Note      string
}

// Approve 批准一条等待中的任务：一个事务里完成「校验 → 预算 → awaiting→queued → outbox → 记决定」。
//
// ⚠️ 全部在同一个事务里：任务放行了却没记批准记录（或反过来）都是事故 ——
// 前者让守卫在提交时把一个"已放行"的任务当成没批准拦下，后者让账本里有一笔"批准了却没花"的钱。
func (s *Service) Approve(ctx context.Context, in ApproveInput) (View, error) {
	for _, o := range in.Overrides {
		if !domain.KnownOverride(o) {
			return View{}, httpx.Errf(errcode.InvalidArgument, "不认识的放行项："+o)
		}
	}
	cfg := s.Config()

	tx, err := s.gen.Pool().Begin(ctx)
	if err != nil {
		return View{}, httpx.Wrap(errcode.Internal, err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// ① 先锁任务再锁闸门记录（所有路径同一个加锁顺序），再校验。
	g, err := s.gen.GetForUpdateInTx(ctx, tx, in.WorkspaceID, in.GenerationID)
	if err != nil {
		if errors.Is(err, genrepo.ErrNotFound) {
			return View{}, httpx.Err(errcode.NotFound)
		}
		return View{}, httpx.Wrap(errcode.Internal, err)
	}
	rec, err := s.repo.LockInTx(ctx, tx, in.WorkspaceID, in.GenerationID)
	if err != nil {
		if errors.Is(err, gaterepo.ErrNotFound) {
			return View{}, httpx.Errf(errcode.InvalidStateTransition, "这个任务不需要批准")
		}
		return View{}, httpx.Wrap(errcode.Internal, err)
	}
	if rec.Decision != "" {
		return View{}, httpx.Errf(errcode.InvalidStateTransition,
			"这个任务已经"+decisionLabel(rec.Decision)+"，不能再批准")
	}
	if g.Status != gendomain.StatusAwaitingApproval {
		return View{}, httpx.Errf(errcode.InvalidStateTransition,
			"任务已经"+genStatusLabel(g.Status)+"，不能再批准")
	}

	// ② 批准的必须是给人看的那一份。
	if in.ContentHash != rec.ContentHash {
		return View{}, httpx.Errf(errcode.VersionConflict, "任务内容已变化，请刷新后再批准").
			WithDetails(map[string]any{"reason": "gate_hash_mismatch"})
	}

	// ③ 机检有错 / 评审没过：必须明确放行，写进决定记录。
	required := domain.RequiredOverrides(lintErrorCount(rec.Lint), rec.RequireCouncil, rec.CouncilVerdict)
	if missing := domain.MissingOverrides(required, in.Overrides); len(missing) > 0 {
		return View{}, httpx.Err(errcode.GateOverrideRequired).
			WithDetails(map[string]any{"reason": "gate_override_required", "missing": missing})
	}

	// ④ 今日预算：先取预算锁再求和，同一工作区的批准串行化，并发批准绕不过去。
	if cfg.DailyBudgetFen > 0 {
		if err := s.repo.LockBudgetInTx(ctx, tx, in.WorkspaceID); err != nil {
			return View{}, httpx.Wrap(errcode.Internal, err)
		}
		spent, err := s.repo.SumApprovedFenInTx(ctx, tx, in.WorkspaceID, startOfDay(s.now()))
		if err != nil {
			return View{}, httpx.Wrap(errcode.Internal, err)
		}
		if spent+rec.EstFen > cfg.DailyBudgetFen {
			return View{}, httpx.Errf(errcode.QuotaExceeded,
				"超出今日预算：今日已批 "+yuan(spent)+" 元，本条预估 "+yuan(rec.EstFen)+
					" 元，上限 "+yuan(cfg.DailyBudgetFen)+" 元").
				WithDetails(map[string]any{"reason": "gate_over_budget", "spentFen": spent,
					"estFen": rec.EstFen, "budgetFen": cfg.DailyBudgetFen})
		}
	}

	// ⑤ 放行：awaiting_approval → queued，死线从批准这一刻开始算，同事务写 outbox 与决定。
	_, estSeconds := snapshotFacts(g.ParamsSnapshot)
	released, err := s.gen.ReleaseApprovedInTx(ctx, tx, g.ID, gendomain.DeadlineAt(s.now(), estSeconds))
	if err != nil {
		return View{}, httpx.Wrap(errcode.Internal, err)
	}
	if !released {
		return View{}, httpx.Errf(errcode.InvalidStateTransition, "任务状态已变化，请刷新")
	}
	payload, err := json.Marshal(gendomain.OutboxPayload{
		GenerationID: itoa(g.ID), WorkspaceID: itoa(g.WorkspaceID), PayerAccountID: itoa(g.PayerAccountID),
		OperationCode: rec.OperationCode, ModelCode: rec.ModelCode, SchemaVersion: 1,
	})
	if err != nil {
		return View{}, httpx.Wrap(errcode.Internal, err)
	}
	if err := s.gen.InsertOutboxInTx(ctx, tx, s.nextID(), "generation", g.ID,
		gendomain.OutboxTopic, payload); err != nil {
		return View{}, httpx.Wrap(errcode.Internal, err)
	}
	decided, err := s.repo.ApproveInTx(ctx, tx, g.ID, in.UserID, in.Overrides, in.Note)
	if err != nil {
		return View{}, httpx.Wrap(errcode.Internal, err)
	}
	if !decided {
		return View{}, httpx.Errf(errcode.InvalidStateTransition, "这个任务已经有决定了，请刷新")
	}
	if err := tx.Commit(ctx); err != nil {
		return View{}, httpx.Wrap(errcode.Internal, err)
	}
	s.log.InfoContext(ctx, "付费闸门：已批准", "generationId", g.ID, "estFen", rec.EstFen,
		"overrides", in.Overrides, "userId", in.UserID)

	row, err := s.repo.GetRow(ctx, in.WorkspaceID, g.ID)
	if err != nil {
		return View{}, httpx.Wrap(errcode.Internal, err)
	}
	return toView(row), nil
}

// Reject 驳回一条等待中的任务：先记决定（与批准互斥），再取消任务并退款。
//
// ⚠️ 顺序不能反：先取消、后记决定的话，中间崩了会留下"任务已取消、记录仍在待批准"的悬空记录，
// 而批准又会因为任务不在等待状态被拒 —— 那条记录就永远躺在待批准列表里。
// 现在的顺序里，决定写下之后批准就再也成不了；取消没做完由扫描器补（见 Sweep）。
func (s *Service) Reject(ctx context.Context, workspaceID, generationID, userID int64, note string) (View, error) {
	row, err := s.repo.GetRow(ctx, workspaceID, generationID)
	if err != nil {
		if errors.Is(err, gaterepo.ErrNotFound) {
			return View{}, httpx.Errf(errcode.NotFound, "这个任务没有批准记录")
		}
		return View{}, httpx.Wrap(errcode.Internal, err)
	}
	if row.Decision != "" {
		return View{}, httpx.Errf(errcode.InvalidStateTransition,
			"这个任务已经"+decisionLabel(row.Decision)+"，不能再驳回")
	}
	ok, err := s.repo.Decide(ctx, workspaceID, generationID, domain.DecisionRejected, userID, note)
	if err != nil {
		return View{}, httpx.Wrap(errcode.Internal, err)
	}
	if !ok {
		// 影响 0 行：要么刚被批准了，要么任务已经不在等待状态（被取消了）。
		return View{}, httpx.Errf(errcode.InvalidStateTransition, "任务状态已变化，不能驳回，请刷新")
	}
	s.log.InfoContext(ctx, "付费闸门：已驳回", "generationId", generationID, "userId", userID)
	s.cancelWaiting(ctx, workspaceID, generationID, "已驳回")

	row, err = s.repo.GetRow(ctx, workspaceID, generationID)
	if err != nil {
		return View{}, httpx.Wrap(errcode.Internal, err)
	}
	return toView(row), nil
}

// cancelWaiting 取消一个已被决定为驳回 / 过期的等待任务。失败只记日志：决定已经写下，扫描器会补。
func (s *Service) cancelWaiting(ctx context.Context, workspaceID, generationID int64, reason string) bool {
	if s.cancel == nil {
		s.log.ErrorContext(ctx, "付费闸门：没有接取消端口，无法取消被驳回的任务", "generationId", generationID)
		return false
	}
	err := s.cancel.Cancel(ctx, workspaceID, generationID, reason)
	var be *httpx.BizError
	switch {
	case err == nil:
		return true
	case errors.As(err, &be) && be.Code == errcode.InvalidStateTransition:
		// 已经不是可取消的状态（被别的途径取消了）：目的已达到。
		return true
	default:
		s.log.WarnContext(ctx, "付费闸门：取消任务失败，稍后由扫描器补做", "generationId", generationID, "error", err)
		return false
	}
}

// SweepStats 是一轮扫描的结果。
type SweepStats struct {
	Expired  int `json:"expired"`
	Repaired int `json:"repaired"`
	Closed   int `json:"closed"`
}

// Sweep 一轮后台扫描（每分钟一次），做三件事：
//
//  1. 到期没人决定的 → 记"过期"再取消（退款）；
//  2. 已经决定驳回 / 过期、任务却还在等待的（决定写了、取消没做完就崩了）→ 补取消；
//  3. 没人决定、任务却被别的途径取消 / 判失败的（用户在任务列表里直接取消）→ 把记录收尾成"驳回"。
//
// 三件事互相独立，一件出错不影响其它；返回第一个错误供调用方记日志。
func (s *Service) Sweep(ctx context.Context) (SweepStats, error) {
	var st SweepStats
	var first error
	keep := func(err error) {
		if err != nil && first == nil {
			first = err
		}
	}

	expired, err := s.repo.ListExpired(ctx, 100)
	keep(err)
	for _, x := range expired {
		ok, err := s.repo.Decide(ctx, x.WorkspaceID, x.GenerationID, domain.DecisionExpired, 0, "等待批准超时")
		if err != nil {
			keep(err)
			continue
		}
		if ok {
			st.Expired++
			s.cancelWaiting(ctx, x.WorkspaceID, x.GenerationID, "等待批准超时，已自动取消")
		}
	}

	waiting, err := s.repo.ListDecidedButWaiting(ctx, 100)
	keep(err)
	for _, x := range waiting {
		if s.cancelWaiting(ctx, x.WorkspaceID, x.GenerationID, "已驳回") {
			st.Repaired++
		}
	}

	n, err := s.repo.CloseOrphans(ctx)
	keep(err)
	st.Closed = int(n)
	return st, first
}

func decisionLabel(d string) string {
	switch d {
	case domain.DecisionApproved:
		return "批准"
	case domain.DecisionRejected:
		return "驳回"
	case domain.DecisionExpired:
		return "过期"
	}
	return d
}

func genStatusLabel(status string) string {
	switch status {
	case gendomain.StatusQueued:
		return "排队"
	case gendomain.StatusRunning:
		return "在生成"
	case gendomain.StatusSuccess:
		return "完成"
	case gendomain.StatusFailed:
		return "失败"
	case gendomain.StatusCancelled:
		return "取消"
	}
	return status
}
