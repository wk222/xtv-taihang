package app

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/li904338203/tabtv/backend/internal/council/domain"
	"github.com/li904338203/tabtv/backend/internal/council/engine"
	"github.com/li904338203/tabtv/backend/internal/council/repo"
	gatedomain "github.com/li904338203/tabtv/backend/internal/gate/domain"
	genapp "github.com/li904338203/tabtv/backend/internal/generation/app"
	gendomain "github.com/li904338203/tabtv/backend/internal/generation/domain"
)

// failure 是开会前后遇到的、已经能给用户看的失败。transient 为真表示值得重试
// （重试时同一个任务从最后一个完整轮次接着开，不会重复花钱）。
type failure struct {
	msg       string
	cause     error
	transient bool
}

func (f *failure) Error() string { return f.msg }
func (f *failure) Unwrap() error { return f.cause }

func permanent(msg string) error { return &failure{msg: msg} }

func transient(msg string, cause error) error {
	return &failure{msg: msg, cause: cause, transient: true}
}

// Provider 是挂在上游适配器前面的一道：评审会模型的任务由评审会自己开，其余原样交给后面的路由。
type Provider struct {
	svc  *Service
	next genapp.Provider
}

// Wrap 把评审会接到执行器的上游适配器前面。
func (s *Service) Wrap(next genapp.Provider) genapp.Provider { return &Provider{svc: s, next: next} }

func (p *Provider) Submit(ctx context.Context, job genapp.Job) (genapp.SubmitResult, error) {
	if job.ModelCode == domain.ModelCode {
		return p.svc.Submit(ctx, job)
	}
	return p.next.Submit(ctx, job)
}

func (p *Provider) Query(ctx context.Context, job genapp.Job, providerTaskID string) (genapp.QueryResult, error) {
	if job.ModelCode == domain.ModelCode {
		// 评审会同步开完，没有上游任务号可查；走到这里说明状态机出了岔子，报错让它显形。
		return genapp.QueryResult{}, errors.New("评审会没有可查询的上游任务")
	}
	return p.next.Query(ctx, job, providerTaskID)
}

// CanQueryByIdempotencyKey 不替评审会回答：这个问题只在「提交结果不确定」时问，
// 而它决定的是要不要重发给真正的上游（视频等），答错会重复花钱。评审会的重试靠记录续跑，不靠这个。
func (p *Provider) CanQueryByIdempotencyKey() bool { return p.next.CanQueryByIdempotencyKey() }

// Submit 开一场评审会并等它开完，把定稿当作任务的文本产物交回。
//
// 同一个任务只会有一场会（council_run.generation_id 唯一）：开完的会重复提交直接取结果；
// 失败 / 中断的会重试时接着已完成的轮次往下开。
func (s *Service) Submit(ctx context.Context, job genapp.Job) (genapp.SubmitResult, error) {
	run, err := s.prepare(ctx, job)
	if err != nil {
		return s.reject(err), nil
	}
	if run.Status == domain.StatusDone {
		return s.completed(run), nil
	}
	timedOut, err := s.drive(ctx, &run)
	if err != nil {
		return s.settle(ctx, &run, err, timedOut)
	}
	return s.completed(run), nil
}

// prepare 取回或新建这个任务的评审会记录。
func (s *Service) prepare(ctx context.Context, job genapp.Job) (domain.Run, error) {
	info, err := s.gens.Info(ctx, job.GenerationID)
	if err != nil {
		return domain.Run{}, transient("读取任务失败，请稍后重试", err)
	}

	existing, err := s.store.ByGeneration(ctx, job.GenerationID)
	switch {
	case err == nil:
		if existing.Status != domain.StatusRunning && existing.Status != domain.StatusDone {
			if existing.Note == domain.NoteNotStarted {
				// 准备阶段就被拒了的记录（见 refuse）：这个任务没开过会，什么时候重来都是同一个原因，不能当成
				// 「接着上次的轮次往下开」—— 它可能没有输入、没有可用的发言模型，硬开只会开出一场空会。
				return domain.Run{}, permanent(cmp.Or(existing.Error, "这个任务的评审会没有开起来"))
			}
			if _, err := s.store.Reopen(ctx, existing.ID); err != nil {
				return domain.Run{}, transient("恢复评审记录失败，请稍后重试", err)
			}
			existing.Status, existing.Error, existing.FinishedAt = domain.StatusRunning, "", nil
		}
		return existing, nil
	case !errors.Is(err, repo.ErrNotFound):
		return domain.Run{}, transient("读取评审记录失败，请稍后重试", err)
	}

	input, dir := domain.ParseDirective(composeInput(job))
	input = strings.TrimSpace(input)
	if input == "" {
		return domain.Run{}, s.refuse(ctx, info, job, dir, "",
			permanent("没有可评审的文字：把方案连到评审会节点，或写在它的提示词里"))
	}
	if n := utf8.RuneCountInString(input); n > domain.MaxInputRunes {
		// 超长的输入不存进记录（它可能有几十万字），记录里只留原因。
		return domain.Run{}, s.refuse(ctx, info, job, dir, "",
			permanent(fmt.Sprintf("输入太长（%d 字）：评审会最多处理 %d 字，请先精简", n, domain.MaxInputRunes)))
	}
	cfg, err := s.config(ctx, dir)
	if err != nil {
		return domain.Run{}, s.refuse(ctx, info, job, dir, input, err)
	}
	run, _, err := s.store.Begin(ctx, domain.Run{
		ID: s.nextID(), WorkspaceID: info.WorkspaceID, GenerationID: job.GenerationID,
		Status: domain.StatusRunning, Version: domain.Version, Config: cfg, Input: input,
		Rounds: []domain.Round{}, FinalText: input, StartedAt: s.now(),
	})
	if err != nil {
		return domain.Run{}, transient("建立评审记录失败，请稍后重试", err)
	}
	return run, nil
}

// refuse 在准备阶段就判了「永久失败」（没有输入、输入太长、没有可用的发言模型……）时，给这个任务留一条
// 失败的评审记录，再把原来的错误原样交回。
//
// 为什么要留：节点上看到的失败原因是生成域统一翻成的笼统文案（「生成失败，请稍后重试」），具体原因只有
// 评审记录能给用户看（评审抽屉与节点上的失败提示都读它）。不留的话，用户只知道失败了，不知道该改什么。
// 值得重试的失败（读库出错之类）不留：重试时会正常建记录。
func (s *Service) refuse(ctx context.Context, info GenInfo, job genapp.Job, dir domain.Directive, input string, err error) error {
	var f *failure
	if !errors.As(err, &f) || f.transient {
		return err
	}
	run, created, berr := s.store.Begin(ctx, domain.Run{
		ID: s.nextID(), WorkspaceID: info.WorkspaceID, GenerationID: job.GenerationID,
		Status: domain.StatusRunning, Version: domain.Version, Config: s.baseConfig(dir), Input: input,
		Rounds: []domain.Round{}, FinalText: input, StartedAt: s.now(),
	})
	switch {
	case berr != nil:
		s.log.Warn("没能给没开成的评审会留下记录", "generationId", job.GenerationID, "error", berr)
	case created:
		// 不是自己刚建的（别处已经建了）就不动：那条记录有它自己的结局。
		run.Note = domain.NoteNotStarted
		s.close(ctx, &run, domain.StatusFailed, f.msg)
	}
	return err
}

// composeInput 把任务的输入拼成评审会要评的文字：上游文本（按连线顺序）→ 本节点的提示词 → 素材词。
// 与闸门算「生效提示词」是同一个函数，所以评审过的文字出现在视频提示词里时能认得出来。
func composeInput(job genapp.Job) string {
	var tree struct {
		Snapshot struct {
			PromptSuffix string `json:"promptSuffix"`
		} `json:"_snapshot"`
	}
	_ = json.Unmarshal(job.Params, &tree)
	return gatedomain.EffectivePrompt(gatedomain.ParseInputs(job.Inputs), job.Params, tree.Snapshot.PromptSuffix)
}

// drive 在整场上限与任务状态的看护下跑引擎。timedOut 表示是整场超时（不是某次发言超时）。
func (s *Service) drive(ctx context.Context, run *domain.Run) (timedOut bool, err error) {
	rctx, cancel := context.WithTimeout(ctx, s.runTimeout)
	defer cancel()
	deps := engine.Deps{
		Speaker: s.speaker, CallTimeout: s.callTimeout, Now: s.now,
		Save: func(c context.Context, r *domain.Run) error {
			if err := s.store.Save(c, r); err != nil {
				return err
			}
			// 心跳只是「我还活着」的信号，写不进去不值得为它中断一场正在开的会。
			if err := s.gens.Heartbeat(c, r.GenerationID, progress(r)); err != nil && c.Err() == nil {
				s.log.Warn("评审会刷新任务心跳失败", "generationId", r.GenerationID, "error", err)
			}
			return nil
		},
		ShouldStop: func(c context.Context) error {
			info, err := s.gens.Info(c, run.GenerationID)
			if err != nil {
				return transient("读取任务状态失败，请稍后重试", err)
			}
			if info.Status != gendomain.StatusRunning {
				return engine.ErrStopped
			}
			return nil
		},
	}
	err = engine.Run(rctx, deps, run)
	return err != nil && rctx.Err() != nil && ctx.Err() == nil, err
}

// settle 会没开成时的收尾：给记录落一个终态，并告诉执行器该不该重试。
func (s *Service) settle(parent context.Context, run *domain.Run, err error, timedOut bool) (genapp.SubmitResult, error) {
	switch {
	case errors.Is(err, repo.ErrNotRunning):
		// 库里这场会已经被定了（任务被判超时 / 被取消）：不再写，也不重试。
		return s.reject(permanent("评审会已经结束")), nil
	case errors.Is(err, engine.ErrStopped):
		const msg = "任务已取消，评审会已停止"
		s.close(parent, run, domain.StatusCancelled, msg)
		return s.reject(permanent(msg)), nil
	case parent.Err() != nil:
		// 进程在退出：记录原样留着（仍是进行中），不判失败；任务由恢复扫描接手。
		return genapp.SubmitResult{}, parent.Err()
	case timedOut:
		msg := fmt.Sprintf("评审会超过 %s没开完（已开完 %d 轮），已停止", humanDuration(s.runTimeout), doneRounds(run))
		s.close(parent, run, domain.StatusFailed, msg)
		return s.reject(permanent(msg)), nil
	}
	msg := userMessage(err)
	s.log.Warn("评审会没开成", "generationId", run.GenerationID, "runId", run.ID, "error", err)
	s.close(parent, run, domain.StatusFailed, msg)
	if errors.Is(err, errConfig) {
		// 发言人的配置有误（AgentGo 的地址、令牌、出网策略）：重试一百遍也一样，直接判失败，
		// 失败原因留在评审记录里（修好配置后重新发起即可）。
		return s.reject(permanent(msg)), nil
	}
	return s.reject(transient(msg, err)), nil
}

// userMessage 取一条能给用户看的失败原因：落库失败只说「记录失败」，底层原因进日志。
func userMessage(err error) string {
	if errors.Is(err, engine.ErrSave) {
		return engine.ErrSave.Error() + "，请稍后重试"
	}
	var f *failure
	if errors.As(err, &f) {
		return f.msg
	}
	return err.Error()
}

// humanDuration 给用户看的时长（带单位和后面的空格，直接接在句子里）。
func humanDuration(d time.Duration) string {
	if d >= time.Minute {
		return fmt.Sprintf("%d 分钟", int(d.Minutes()))
	}
	return fmt.Sprintf("%d 秒", max(int(d.Seconds()), 1))
}

func doneRounds(run *domain.Run) int {
	n := 0
	for _, r := range run.Rounds {
		if r.Done() {
			n++
		}
	}
	return n
}

// close 给记录落终态（失败 / 取消）。此时原来的 ctx 可能已经作废，所以另开一个短的。
func (s *Service) close(parent context.Context, run *domain.Run, status domain.Status, msg string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), settleTimeout)
	defer cancel()
	at := s.now()
	run.Status, run.Error, run.FinishedAt = status, msg, &at
	if err := s.store.Save(ctx, run); err != nil && !errors.Is(err, repo.ErrNotRunning) {
		s.log.Warn("记录评审会终态失败", "runId", run.ID, "status", status, "error", err)
	}
}

// reject 把失败翻成执行器认得的「上游拒绝」：HTTP 状态码只用来分重试类别（5xx 可重试，4xx 直接判失败）。
func (s *Service) reject(err error) genapp.SubmitResult {
	status := http.StatusBadRequest
	var f *failure
	if errors.As(err, &f) && f.transient {
		status = http.StatusServiceUnavailable
	}
	return genapp.SubmitResult{Outcome: gendomain.SubmitRejected, HTTPStatus: status, Message: userMessage(err)}
}

// completed 把开完的会交回执行器：定稿是文本产物，元信息里带结论。
func (s *Service) completed(run domain.Run) genapp.SubmitResult {
	info := map[string]any{
		"runId": strconv.FormatInt(run.ID, 10), "verdict": run.Verdict, "finalHash": run.FinalHash,
		"rounds": len(run.Rounds), "version": run.Version, "note": run.Note,
	}
	meta, _ := json.Marshal(map[string]any{"council": info})
	return genapp.SubmitResult{
		Outcome: gendomain.SubmitCompleted, Raw: meta,
		Outputs: []genapp.ProviderOutput{{Type: "text", Text: run.FinalText, Meta: meta}},
	}
}
