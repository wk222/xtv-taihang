// Package app 是评审会的应用层：把「一个文本模型任务」变成「一场评审会」。
//
// 【太行二开】设计见 docs/太行tabtv二开_系统设计_2026-11-29.md §6、§15。
//
// 评审会在目录里是一个普通的文本模型（taihang_council），画布上选它再点生成就开会：
//   - 受理、扣费（免费通道为 0）、排队、死线、取消、退款，全部走生成域现成的路径，评审会不另起炉灶；
//   - 执行器把这个模型的任务交给 Provider（见 provider.go），由它开会，开完把定稿当作文本产物交回；
//   - 会的全过程落在 council_run（每一轮、每位评审、修改员的新稿），界面与闸门都读它。
//
// 谁来发言是 engine.Speaker 的事：默认用 tabtv 自己的文本模型（speaker.go），发言模型填 agentgo 时
// 换成 AgentGo 的持续会话（agentgo.go）；由 Router 按这场会记下的发言模型分派。
package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/li904338203/tabtv/backend/internal/council/domain"
	"github.com/li904338203/tabtv/backend/internal/council/engine"
	"github.com/li904338203/tabtv/backend/internal/council/repo"
	"github.com/li904338203/tabtv/backend/internal/platform/settings"
	"github.com/li904338203/tabtv/backend/internal/transport/errcode"
	"github.com/li904338203/tabtv/backend/internal/transport/httpx"
)

// Store 是评审记录的存取（*repo.Repo 满足）。
type Store interface {
	Begin(ctx context.Context, run domain.Run) (domain.Run, bool, error)
	ByGeneration(ctx context.Context, generationID int64) (domain.Run, error)
	ByGenerationInWorkspace(ctx context.Context, workspaceID, generationID int64) (domain.Run, error)
	// ByIDInWorkspace 按评审记录号取（审批卡上只带记录号，不带评审会任务的号）。
	ByIDInWorkspace(ctx context.Context, workspaceID, id int64) (domain.Run, error)
	Reopen(ctx context.Context, id int64) (bool, error)
	Save(ctx context.Context, run *domain.Run) error
	FindReviewed(ctx context.Context, workspaceID int64, prompt string) (domain.Run, error)
	// Stale 取进行中却已久没写过的记录（最久没动的在前），收尾孤儿用。
	Stale(ctx context.Context, idleFor time.Duration, limit int) ([]domain.Run, error)
}

// GenInfo 是评审会要知道的任务信息。
type GenInfo struct {
	WorkspaceID int64
	Status      string
}

// ErrGenerationGone 任务已经不存在（被清理了）。Generations.Info 找不到任务时返回它。
var ErrGenerationGone = errors.New("任务不存在")

// Generations 是生成域的窄口：任务在哪个工作区、现在什么状态，以及刷新心跳。
type Generations interface {
	// Info 读任务；任务不存在时返回 ErrGenerationGone（用 errors.Is 判断）。
	Info(ctx context.Context, id int64) (GenInfo, error)
	// Heartbeat 让恢复扫描知道这个任务还活着（评审会一开就是几分钟，没有上游任务号可查，
	// 心跳停了十分钟会被当成「提交结果不确定」判失败）。
	Heartbeat(ctx context.Context, id int64, progress int) error
}

// Models 回答「没有指定发言模型时用哪个」：第一个可用的同步文本模型（评审会自己除外）。
type Models interface {
	TextModels(ctx context.Context) ([]string, error)
}

// Settings 是设置表的读取端口（*settings.Store 满足）。
type Settings interface {
	Int(key string) int
	String(key string) string
}

const (
	// DefaultRunTimeout 一场会的总时长上限。到了就收手：已经开完的轮次留在记录里。
	DefaultRunTimeout = 10 * time.Minute
	// 记录终态用的写库时限：会因超时或取消停下时，原来的 ctx 已经作废，要另开一个。
	settleTimeout = 10 * time.Second
	// progressCap 开会过程中任务进度最多报到多少（100 留给真正完成）。
	progressCap = 95
)

type Service struct {
	store    Store
	gens     Generations
	models   Models
	settings Settings
	speaker  engine.Speaker
	nextID   func() int64
	log      *slog.Logger
	now      func() time.Time

	runTimeout  time.Duration
	callTimeout time.Duration
}

func New(store Store, gens Generations, models Models, st Settings, speaker engine.Speaker,
	nextID func() int64, log *slog.Logger) *Service {
	if log == nil {
		log = slog.Default()
	}
	return &Service{
		store: store, gens: gens, models: models, settings: st, speaker: speaker, nextID: nextID,
		log: log, now: time.Now, runTimeout: DefaultRunTimeout, callTimeout: engine.DefaultCallTimeout,
	}
}

// SetTimeouts 仅测试用：缩短整场与单次发言的上限。
func (s *Service) SetTimeouts(run, call time.Duration) { s.runTimeout, s.callTimeout = run, call }

// SetSpeaker 换发言人（例如接上 AgentGo 的会话）。
func (s *Service) SetSpeaker(sp engine.Speaker) { s.speaker = sp }

// Detail 一个任务的评审记录；这个任务没开过会（不是评审会模型的任务）时 404。
func (s *Service) Detail(ctx context.Context, workspaceID, generationID int64) (domain.Run, error) {
	run, err := s.store.ByGenerationInWorkspace(ctx, workspaceID, generationID)
	switch {
	case errors.Is(err, repo.ErrNotFound):
		return domain.Run{}, httpx.Errf(errcode.NotFound, "这个任务没有评审记录")
	case err != nil:
		return domain.Run{}, httpx.Wrap(errcode.Internal, err)
	}
	return run, nil
}

// DetailByRun 按评审记录号取一场会的记录（审批卡要看「这个视频提示词是按哪一场会评审的」）；
// 不存在或属于别的工作区都按 404 处理，不泄露存在性。
func (s *Service) DetailByRun(ctx context.Context, workspaceID, runID int64) (domain.Run, error) {
	run, err := s.store.ByIDInWorkspace(ctx, workspaceID, runID)
	switch {
	case errors.Is(err, repo.ErrNotFound):
		return domain.Run{}, httpx.Errf(errcode.NotFound, "没有这场评审记录")
	case err != nil:
		return domain.Run{}, httpx.Wrap(errcode.Internal, err)
	}
	return run, nil
}

// baseConfig 是设置里的默认值叠上输入里的会商指令（还没有确定发言用哪个模型、也没有查过它可不可用）。
func (s *Service) baseConfig(d domain.Directive) domain.Config {
	cfg := domain.NewConfig(
		s.settings.String(settings.CouncilModel), s.settings.Int(settings.CouncilRounds),
		s.settings.String(settings.CouncilCritics), s.settings.Int(settings.CouncilMaxParallel),
		s.settings.String(settings.CouncilLintMode))
	return d.Apply(cfg)
}

// config 读出这一场会的配置：设置里的默认值，叠上输入里的会商指令，再确定发言用哪个模型。
func (s *Service) config(ctx context.Context, d domain.Directive) (domain.Config, error) {
	cfg := s.baseConfig(d)
	if strings.EqualFold(strings.TrimSpace(cfg.Model), domain.AgentGoModel) {
		// 让 AgentGo 发言：它用自己配好的模型，不查 tabtv 的文本模型目录（目录里一个文本模型都没有也能开会）。
		// 地址、令牌对不对在这里不查：留到第一次发言时发现 —— 失败原因同样会写进评审记录，
		// 并且被判成「配置问题、不重试」（见 settle）。
		cfg.Model = domain.AgentGoModel
		return cfg, nil
	}
	list, err := s.models.TextModels(ctx)
	if err != nil {
		return cfg, transient("读取模型列表失败", err)
	}
	if cfg.Model == "" && len(list) > 0 {
		cfg.Model = list[0]
	}
	switch {
	case cfg.Model == "":
		return cfg, permanent("没有可用的文本模型：请在设置里指定评审会用哪个文本模型（council.model），或先启用一个文本模型")
	case cfg.Model == domain.ModelCode:
		return cfg, permanent("评审会的发言模型不能是评审会自己：请改用一个普通的文本模型")
	case !slices.Contains(list, cfg.Model):
		// 提前拒掉：发言的请求要等到开会才发出，模型名写错的话会白白重试几次才报「模型不存在」。
		return cfg, permanent(fmt.Sprintf("发言模型 %s 不可用：它没有启用，或不是文本模型（council.model 或会商指令里指定的）", cfg.Model))
	}
	return cfg, nil
}

// progress 估一个进度值：每轮平分，轮里按「已回话的评审 + 修改员」细分，最多报到 progressCap。
func progress(run *domain.Run) int {
	rounds := max(run.Config.Rounds, 1)
	step := 100.0 / float64(rounds)
	done := 0.0
	for _, r := range run.Rounds {
		if r.Done() {
			done += step
			continue
		}
		done += step * float64(len(r.Opinions)) / float64(len(run.Config.Critics)+1)
	}
	return min(int(done), progressCap)
}
