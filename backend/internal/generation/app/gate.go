package app

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/li904338203/tabtv/backend/internal/generation/repo"
	"github.com/li904338203/tabtv/backend/internal/transport/errcode"
	"github.com/li904338203/tabtv/backend/internal/transport/httpx"
)

// 【太行二开】付费闸门的端口。
//
// 为什么放在生成域：受理（Accept）与执行（Execute）是"钱花出去"的两个唯一咽喉，闸门只能挂在这两处。
// 闸门的业务（策略、哈希、批准、预算）在 internal/gate，本文件只定义两边约好的接口与数据，
// 生成域因此不 import gate，gate 单向依赖生成域。
//
// 改上游文件的地方只有三处（见 taihang/PATCHES.md）：accept.go 的钩子、worker.go 的守卫、repo 的 content_hash。

// ErrSubmitNotApproved 守卫的结论：这个任务需要批准，而没有批准记录。Executor 据此判失败（不提交、退款）。
var ErrSubmitNotApproved = errors.New("任务未经批准，已拦截提交")

// GateAsk 是一次受理在写库之前交给闸门的全部事实。
type GateAsk struct {
	WorkspaceID, PayerAccountID, UserID, ProjectID int64
	NodeID                                         string
	ModelCode, OperationCode                       string
	ResultType, APIProtocol, ProviderCode          string
	// PriceUnit 是报价的计价单位（per_second / per_image / per_time / per_kchar），闸门据此估价。
	PriceUnit string
	Count     int
	// DurationSec 是受理最终采用的时长（带区间输入时由服务端按区间算，不是客户端报的）。
	DurationSec int
	// Params 是用户参数（不含 _snapshot）；PromptSuffix 是服务端拼的附加段；Inputs 是解析后的输入清单。
	Params       json.RawMessage
	PromptSuffix string
	Inputs       json.RawMessage
	// Origin 受理来源（见 domain.Origin*）。
	Origin string
	// IdempotencyKey 仅供日志与排障。
	IdempotencyKey string
}

// GateHold 是闸门的结论：这次任务必须先等人批准。nil 表示放行，受理流程与上游完全一致。
type GateHold struct {
	// ContentHash 写进 generation.content_hash（同内容进行中唯一）。
	ContentHash string
	// Record 是闸门自己的记录，由闸门在 RecordInTx 里落库；生成域不看内容。
	Record any
}

// Gate 由 internal/gate 实现。
type Gate interface {
	// Evaluate 在受理写库之前调用（事务外）。返回 (nil, nil) 放行；返回 hold 要求等批准；
	// 返回错误则整个受理失败（如同内容已在进行中、超出今日预算）。
	Evaluate(ctx context.Context, ask GateAsk) (*GateHold, error)
	// RecordInTx 在受理的事务里写下闸门记录：与任务、扣费同生共死。
	RecordInTx(ctx context.Context, tx pgx.Tx, generationID int64, ask GateAsk, hold *GateHold) error
	// BeforeSubmit 在 Executor 向上游提交之前调用。返回 ErrSubmitNotApproved 表示不许提交；
	// 返回其它错误表示暂时判断不了（库故障），Executor 把任务放回队列稍后重试。
	BeforeSubmit(ctx context.Context, g repo.Generation) error
}

// SetGate 接上付费闸门。⚠️ 在装配里调用一次；不接则整个闸门不存在，受理与执行与上游逐字等价。
func (s *Service) SetGate(g Gate) { s.gate = g }

// HasGate 供装配测试确认已注入。
func (s *Service) HasGate() bool { return s.gate != nil }

// gateAsk 把受理的中间结果整理成闸门的入参。
func (s *Service) gateAsk(in AcceptInput, p prepared) GateAsk {
	return GateAsk{
		WorkspaceID: in.WorkspaceID, PayerAccountID: in.PayerAccountID, UserID: in.UserID,
		ProjectID: in.ProjectID, NodeID: in.NodeID,
		ModelCode: in.ModelCode, OperationCode: p.operation,
		ResultType: p.quote.ResultType, APIProtocol: p.quote.APIProtocol, ProviderCode: p.quote.ProviderCode,
		PriceUnit: p.quote.PriceUnit, Count: maxInt(p.count, 1), DurationSec: p.duration,
		Params: p.params, PromptSuffix: p.suffix, Inputs: p.inputs,
		Origin: in.Origin, IdempotencyKey: in.IdempotencyKey,
	}
}

// contentLiveError 把"同内容进行中"的唯一索引冲突翻成给用户看的 409（附上已有任务的 ID 与状态）。
func (s *Service) contentLiveError(ctx context.Context, ask GateAsk, hash string) error {
	e := httpx.Errf(errcode.GateDuplicateLive, "相同内容的任务已经在进行中，不再重复提交")
	existing, err := s.repo.FindLiveByContentHash(ctx, ask.WorkspaceID, hash)
	if err != nil {
		return e.WithDetails(map[string]any{"reason": "gate_duplicate_live"})
	}
	return e.WithDetails(map[string]any{
		"reason":        "gate_duplicate_live",
		"existingId":    itoa(existing.ID),
		"existingState": existing.Status,
	})
}

// SetGuard 接上提交守卫（见 Gate.BeforeSubmit）。⚠️ 与 Service.SetGate 用同一个闸门实例。
func (e *Executor) SetGuard(g Gate) { e.guard = g }

// checkGuard 在领到任务之后、向上游提交之前问守卫。返回 true 表示可以提交；
// false 表示已经处理完（判失败 / 放回队列），调用方直接返回 outcome。
func (e *Executor) checkGuard(ctx context.Context, g repo.Generation) (ok bool, outcome Outcome, err error) {
	if e.guard == nil {
		return true, "", nil
	}
	gerr := e.guard.BeforeSubmit(ctx, g)
	switch {
	case gerr == nil:
		return true, "", nil
	case errors.Is(gerr, ErrSubmitNotApproved):
		// ⚠️ 不提交、判失败并退款。错误码单开，运维一眼能捞出"被闸门拦下的"任务。
		e.log.Warn("付费闸门拦截：任务未经批准", "generationId", g.ID)
		e.fail(ctx, g, ErrorCodeApprovalMissing, "任务未经批准，已拦截提交，请重新发起并批准", nil)
		return false, OutcomeDone, nil
	default:
		// 库暂时不可用之类：判断不了就不提交，放回队列稍后再来。⚠️ 不能放行 —— 宁可晚，不能漏。
		if _, rerr := e.repo.ReleaseToQueue(ctx, g.ID); rerr != nil {
			return false, OutcomeRetry, rerr
		}
		return false, OutcomeRetry, gerr
	}
}

// ErrorCodeApprovalMissing 守卫拦截时的错误码。
const ErrorCodeApprovalMissing = "approval_missing"
