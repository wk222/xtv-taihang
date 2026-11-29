package app

import (
	"context"
	"errors"

	catalogapp "github.com/li904338203/tabtv/backend/internal/catalog/app"
	catalogdomain "github.com/li904338203/tabtv/backend/internal/catalog/domain"
	"github.com/li904338203/tabtv/backend/internal/council/domain"
	genrepo "github.com/li904338203/tabtv/backend/internal/generation/repo"
	providerapp "github.com/li904338203/tabtv/backend/internal/provider/app"
)

// 把别的域的服务适配成评审会要用的窄口。评审会只依赖这些窄口，装配时才接上真东西。

// GenerationsFrom 适配生成仓储。
//
// 用的是不带工作区条件的 GetForOps：这是执行侧（评审会已经由执行器领到任务、没有用户请求上下文）的调用，
// 任务的归属在受理时校验过了；任何用户侧的路径都不该走这里。
func GenerationsFrom(r *genrepo.Repo) Generations { return genAdapter{r} }

type genAdapter struct{ r *genrepo.Repo }

func (a genAdapter) Info(ctx context.Context, id int64) (GenInfo, error) {
	g, err := a.r.GetForOps(ctx, id)
	if errors.Is(err, genrepo.ErrNotFound) {
		return GenInfo{}, ErrGenerationGone
	}
	if err != nil {
		return GenInfo{}, err
	}
	return GenInfo{WorkspaceID: g.WorkspaceID, Status: g.Status}, nil
}

func (a genAdapter) Heartbeat(ctx context.Context, id int64, progress int) error {
	return a.r.Heartbeat(ctx, id, progress)
}

// ModelsFrom 适配目录服务：可用的同步文本模型（启用、文本域、协议不是异步），评审会自己除外。
func ModelsFrom(c *catalogapp.Service) Models { return modelsAdapter{c} }

type modelsAdapter struct{ c *catalogapp.Service }

func (m modelsAdapter) TextModels(ctx context.Context) ([]string, error) {
	list, err := m.c.ListModels(ctx)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, x := range list {
		if x.Domain != "text" || x.Status != "enabled" || x.Code == domain.ModelCode {
			continue
		}
		if p, ok := catalogdomain.LookupProtocol(x.APIProtocol); !ok || p.IsAsync {
			continue
		}
		out = append(out, x.Code)
	}
	return out, nil
}

// TextFrom 适配 provider 域的同步文本调用。
func TextFrom(h *providerapp.HTTPProvider) TextCompleter { return textAdapter{h} }

type textAdapter struct{ h *providerapp.HTTPProvider }

func (t textAdapter) CompleteText(ctx context.Context, modelCode, system, user, operation string) (string, error) {
	return t.h.CompleteText(ctx, providerapp.TextInput{
		ModelCode: modelCode, System: system, User: user, Operation: operation,
	})
}
