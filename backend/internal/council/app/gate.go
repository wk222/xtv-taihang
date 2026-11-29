package app

import (
	"context"
	"errors"

	"github.com/li904338203/tabtv/backend/internal/council/domain"
	"github.com/li904338203/tabtv/backend/internal/council/repo"
	gateapp "github.com/li904338203/tabtv/backend/internal/gate/app"
	"github.com/li904338203/tabtv/backend/internal/platform/settings"
)

// 评审会给付费闸门提供两样东西：
//   - 机检（GateLinter）：受理时对视频提示词跑确定性规则，命中的写进审批卡，批准要明确放行；
//   - 评审结论（GateCouncil）：这段提示词有没有被评审会评过、结论是什么，写进审批卡与「必须放行的项」。

// GateLinter 把机检接给闸门。只管视频：这套规则是给视频提示词写的（无字幕声明、口型要求等）。
func (s *Service) GateLinter() gateapp.Linter { return gateLinter{s} }

type gateLinter struct{ s *Service }

func (l gateLinter) Lint(_ context.Context, in gateapp.LintInput) gateapp.LintResult {
	if in.ResultType != "video" {
		return gateapp.LintResult{Errors: []gateapp.LintIssue{}, Warnings: []gateapp.LintIssue{}}
	}
	rep := domain.LintPlan(in.Prompt, l.s.settings.String(settings.CouncilLintMode))
	return gateapp.LintResult{Errors: issues(rep.Errors), Warnings: issues(rep.Warnings)}
}

func issues(in []domain.LintIssue) []gateapp.LintIssue {
	out := make([]gateapp.LintIssue, 0, len(in))
	for _, i := range in {
		out = append(out, gateapp.LintIssue{Code: i.Code, Message: i.Message})
	}
	return out
}

// GateCouncil 把评审结论接给闸门：认的是「评审会的定稿整段出现在这条提示词里」。
func (s *Service) GateCouncil() gateapp.CouncilChecker { return gateCouncil{s} }

type gateCouncil struct{ s *Service }

// Find 找不到、或查库出错都按「没评审过」：判断不了的时候不替人放行。
func (c gateCouncil) Find(ctx context.Context, workspaceID int64, prompt string) (int64, string) {
	run, err := c.s.store.FindReviewed(ctx, workspaceID, prompt)
	if err != nil {
		if !errors.Is(err, repo.ErrNotFound) {
			c.s.log.Warn("查评审结论失败，按没评审过处理", "workspaceId", workspaceID, "error", err)
		}
		return 0, ""
	}
	return run.ID, run.Verdict
}
