// Package engine 是评审会的循环：每轮 = 机检 → 评审（并行）→ 有意见则修改 → 下一轮，
// 直到全部通过（READY）或轮数用完（BLOCKED）。
//
// 引擎不认识数据库、不认识任何具体的模型 —— 谁来发言是 Speaker 的事（混合方案：先用 tabtv 自己的文本模型，
// 以后可以换成 AgentGo 的会话），记录怎么落库是 Save 的事。它只保证三件事：
//
//  1. 每一步（机检完、每位评审回话、修改完）先落记录再继续，崩了能从最后一个完整轮次续跑；
//  2. 解析不了的、自相矛盾的评审一律按不通过（宁可拦、不可漏）；
//  3. 每一步之间都问一次「还要不要继续」（任务被取消、超时），不白烧钱。
package engine

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/li904338203/tabtv/backend/internal/council/domain"
)

// Kind 是一次发言的类别。
type Kind string

const (
	KindCritic  Kind = "critic"
	KindReviser Kind = "reviser"
)

// SpeakRequest 是让一位角色说一次话。
type SpeakRequest struct {
	RunID  int64
	Round  int
	Role   string
	Kind   Kind
	Model  string
	System string
	User   string
}

// Speaker 是「谁来发言」的适配器：默认用 tabtv 的文本模型，也可以接 AgentGo 之类的会话。
// 返回的错误要能直接给用户看（文本模型适配器已经过 usererr.Wrap）。
type Speaker interface {
	Speak(ctx context.Context, req SpeakRequest) (string, error)
}

// ErrStopped 是 ShouldStop 用来表示「不用继续了」（任务被取消等）。
var ErrStopped = errors.New("评审会已停止")

// ErrSave 表示记录落不了库。错误里带着底层原因（给日志），对用户只说 ErrSave 这一句。
var ErrSave = errors.New("记录评审进度失败")

// 单次发言的默认上限。整场会的上限由调用方给 ctx。
const DefaultCallTimeout = 120 * time.Second

// parseRetries 评审回复读不出来时，再问几次（只问格式，不多花很多钱）。
const parseRetries = 1

const parseRetryHint = "\n\n（上一次回复不是合法的 JSON。这一次只输出一个 JSON 对象，不要任何其它文字。）"

// Deps 是引擎要用的外部能力。
type Deps struct {
	Speaker Speaker
	// Save 把当前整份记录落库（必填）。引擎在每一步之后调用；返回错误则整场会停下（记录落不了就不往下花钱）。
	Save func(ctx context.Context, run *domain.Run) error
	// ShouldStop 每一步之间问一次；返回非 nil 就停（通常是 ErrStopped）。可空。
	ShouldStop func(ctx context.Context) error
	// CallTimeout 单次发言上限，缺省 DefaultCallTimeout。
	CallTimeout time.Duration
	Now         func() time.Time
}

func (d Deps) now() time.Time {
	if d.Now != nil {
		return d.Now()
	}
	return time.Now()
}

func (d Deps) stop(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if d.ShouldStop != nil {
		return d.ShouldStop(ctx)
	}
	return nil
}

// Run 跑完（或续跑）一场评审会。run 由调用方建好（新的，或从库里读出来的 running 状态），引擎原地修改它。
//
// 返回 nil 表示会开完了（run.Status=done，Verdict 是 READY 或 BLOCKED，已落库）；
// 返回错误表示中途停了（发言失败、记录落不了、被取消、超时）：已完成的轮次留在 run 里，状态仍是 running，
// 由调用方决定记成 failed 还是 cancelled。
func Run(ctx context.Context, d Deps, run *domain.Run) error {
	if d.Speaker == nil || d.Save == nil {
		return errors.New("评审会引擎缺少发言人或记录器")
	}
	cfg := run.Config
	if cfg.Rounds < 1 || len(cfg.Critics) == 0 || cfg.MaxParallel < 1 {
		return fmt.Errorf("评审会配置不合法：%d 轮、%d 位评审、并行 %d", cfg.Rounds, len(cfg.Critics), cfg.MaxParallel)
	}
	if run.Status == "" {
		run.Status = domain.StatusRunning
	}

	// 续跑：没完整结束的轮次整个丢掉重来（重新评一遍只是几次调用，比猜它停在哪一步可靠）。
	for n := len(run.Rounds); n > 0 && !run.Rounds[n-1].Done(); n-- {
		run.Rounds = run.Rounds[:n-1]
	}
	if verdict, note, ok := concluded(run); ok {
		return conclude(ctx, d, run, verdict, note)
	}

	for r := len(run.Rounds) + 1; r <= cfg.Rounds; r++ {
		if err := d.stop(ctx); err != nil {
			return err
		}
		plan := run.Plan()
		run.Rounds = append(run.Rounds, domain.Round{
			Index: r, PlanIn: plan, PlanHash: domain.PlanHash(plan),
			Lint: domain.LintPlan(plan, cfg.LintMode), Opinions: []domain.Opinion{}, StartedAt: d.now(),
		})
		idx := r - 1
		if err := d.Save(ctx, run); err != nil {
			return saveErr(err)
		}

		if err := runCritics(ctx, d, run, idx); err != nil {
			return err
		}
		round := &run.Rounds[idx]
		round.Passed = round.Lint.OK() && domain.AllPassed(round.Opinions)
		if round.Passed {
			finishRound(round, d.now())
			return conclude(ctx, d, run, domain.VerdictReady, "")
		}

		if err := d.stop(ctx); err != nil {
			return err
		}
		text, err := revise(ctx, d, run, idx)
		if err != nil {
			return err
		}
		round = &run.Rounds[idx]
		round.Revision = &domain.Revision{Text: text, Unreviewed: r == cfg.Rounds}
		finishRound(round, d.now())
		run.FinalText = text
		if err := d.Save(ctx, run); err != nil {
			return saveErr(err)
		}
		if domain.PlanHash(text) == round.PlanHash {
			// 修改员一个字没改：再评一遍还是同样的结论，别再烧钱。
			return conclude(ctx, d, run, domain.VerdictBlocked, domain.NoteNoChange)
		}
	}
	return conclude(ctx, d, run, domain.VerdictBlocked, domain.NoteRoundsExhausted)
}

func finishRound(r *domain.Round, at time.Time) { r.FinishedAt = &at }

func saveErr(err error) error { return fmt.Errorf("%w：%w", ErrSave, err) }

// concluded 续跑时：最后一个完整轮次已经通过、或修改员没改动方案的，直接收尾。
// （轮数已用完的不在这里判：循环一轮都不进，自然落到「轮数用完」的收尾。）
func concluded(run *domain.Run) (verdict, note string, ok bool) {
	n := len(run.Rounds)
	if n == 0 {
		return "", "", false
	}
	last := run.Rounds[n-1]
	switch {
	case last.Passed:
		return domain.VerdictReady, "", true
	case last.Revision != nil && domain.PlanHash(last.Revision.Text) == last.PlanHash:
		return domain.VerdictBlocked, domain.NoteNoChange, true
	}
	return "", "", false
}

// conclude 收尾：定稿、定稿机检、结论，落库。
func conclude(ctx context.Context, d Deps, run *domain.Run, verdict, note string) error {
	final := run.Plan()
	at := d.now()
	run.Verdict, run.Note, run.Status = verdict, note, domain.StatusDone
	run.FinalText, run.FinalHash = final, domain.PlanHash(final)
	run.Lint = domain.LintPlan(final, run.Config.LintMode)
	run.FinishedAt = &at
	if err := d.Save(ctx, run); err != nil {
		return saveErr(err)
	}
	return nil
}

// speak 让一位角色说一次话，带单次上限。
func speak(ctx context.Context, d Deps, req SpeakRequest) (string, error) {
	timeout := d.CallTimeout
	if timeout <= 0 {
		timeout = DefaultCallTimeout
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return d.Speaker.Speak(cctx, req)
}

// runCritics 让配置里的评审并行各评一遍，每位回话后立刻落一次记录。
func runCritics(ctx context.Context, d Deps, run *domain.Run, idx int) error {
	cfg := run.Config
	round := &run.Rounds[idx]
	// 发言用到的值先拷出来：并行的评审只读这些副本，不去碰正在被落库的 run。
	base := SpeakRequest{RunID: run.ID, Round: round.Index, Kind: KindCritic, Model: cfg.Model}
	brief, plan := run.Input, round.PlanIn

	var (
		mu   sync.Mutex
		wg   sync.WaitGroup
		sem  = make(chan struct{}, cfg.MaxParallel)
		errs = make([]error, len(cfg.Critics))
	)
	for i, role := range cfg.Critics {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			if err := d.stop(ctx); err != nil {
				errs[i] = err
				return
			}
			op, err := consult(ctx, d, base, brief, role, plan)
			if err != nil {
				errs[i] = fmt.Errorf("评审「%s」没有回话：%w", role, err)
				return
			}
			mu.Lock()
			defer mu.Unlock()
			round.Opinions = append(round.Opinions, op)
			if err := d.Save(ctx, run); err != nil {
				errs[i] = saveErr(err)
			}
		}()
	}
	wg.Wait()

	order := map[string]int{}
	for i, role := range cfg.Critics {
		order[role] = i
	}
	sort.SliceStable(round.Opinions, func(a, b int) bool { return order[round.Opinions[a].Role] < order[round.Opinions[b].Role] })
	return errors.Join(errs...)
}

// consult 问一位评审；回复读不出来时再问一次格式。
func consult(ctx context.Context, d Deps, base SpeakRequest, brief, role, plan string) (domain.Opinion, error) {
	checklist, ok := domain.Checklist(role)
	if !ok {
		return domain.Opinion{}, fmt.Errorf("没有「%s」的评审清单", role)
	}
	req := base
	req.Role, req.System, req.User = role, domain.CriticSystem(role), domain.CriticUser(brief, checklist, plan)
	var op domain.Opinion
	for attempt := 0; attempt <= parseRetries; attempt++ {
		reply, err := speak(ctx, d, req)
		if err != nil {
			return domain.Opinion{}, err
		}
		op = domain.ParseCriticReply(role, reply, plan)
		if op.Note != "parse_error" {
			return op, nil
		}
		req.User += parseRetryHint
	}
	return op, nil
}

// revise 让修改员按必改项改出新方案。
func revise(ctx context.Context, d Deps, run *domain.Run, idx int) (string, error) {
	round := run.Rounds[idx]
	feedback := domain.Feedback(round.Lint, round.Opinions)
	reply, err := speak(ctx, d, SpeakRequest{
		RunID: run.ID, Round: round.Index, Role: domain.ReviserRole, Kind: KindReviser, Model: run.Config.Model,
		System: domain.ReviserInstruction, User: domain.ReviserUser(run.Input, round.PlanIn, feedback),
	})
	if err != nil {
		return "", fmt.Errorf("修改员没有回话：%w", err)
	}
	text := domain.CleanPlan(reply)
	if text == "" {
		return "", errors.New("修改员没有给出新方案")
	}
	return text, nil
}
