package desktop

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/jackc/pgx/v5/pgxpool"

	catalogapp "github.com/li904338203/tabtv/backend/internal/catalog/app"
	catalogdomain "github.com/li904338203/tabtv/backend/internal/catalog/domain"
	councilapp "github.com/li904338203/tabtv/backend/internal/council/app"
	councildomain "github.com/li904338203/tabtv/backend/internal/council/domain"
	councilrepo "github.com/li904338203/tabtv/backend/internal/council/repo"
	genrepo "github.com/li904338203/tabtv/backend/internal/generation/repo"
	"github.com/li904338203/tabtv/backend/internal/platform/settings"
	providerapp "github.com/li904338203/tabtv/backend/internal/provider/app"
	"github.com/li904338203/tabtv/backend/internal/provider/transport"
)

// 【太行二开】评审会的装配（M3，设计见 docs/太行tabtv二开_系统设计_2026-11-29.md §6、§15）。
//
// 评审会在模型目录里是一个内置的文本模型（taihang_council）：用户在画布节点上选它再点生成就开会，
// 受理、排队、执行、重试、取消走生成域现成的路径。装进目录是为了让它出现在模型下拉里、过同一套
// 能力校验与计价，而不是另开一条受理链路；真正的执行在 buildProvider 里被评审会按模型编码截走，
// 所以下面的地址只是占位（.invalid 域名永远解析不了，万一走漏了也只会立刻失败，不会打到别人家）。

// newCouncil 建评审会服务。发言人有两个，由 Router 按这场会记下的发言模型分派：
//   - 默认：tabtv 自己的文本模型（和脚本分镜、提示词优化同一条上游通道，同一套出网策略与调用日志）；
//   - 发言模型填 agentgo（设置 council.model 或会商指令「@会商 模型=agentgo」）：AgentGo 的持续会话，
//     每位角色一个会话。AgentGo 在本机，走和别的上游同一个传输层与同一套出网策略，所以要
//     provider.allow_private_network（allowPrivate 就是装配时定下来的那个值）。
func newCouncil(pool *pgxpool.Pool, text *providerapp.HTTPProvider, catalog *catalogapp.Service,
	genRepo *genrepo.Repo, st *settings.Store, allowPrivate bool, nextID func() int64, log *slog.Logger) *councilapp.Service {
	speaker := councilapp.Router{
		Text: councilapp.TextModelSpeaker{C: councilapp.TextFrom(text)},
		AgentGo: &councilapp.AgentGoSpeaker{
			Client:   transport.NewClient(transport.URLPolicy{AllowPrivate: allowPrivate}),
			Settings: st, Log: log,
		},
	}
	return councilapp.New(councilrepo.New(pool), councilapp.GenerationsFrom(genRepo), councilapp.ModelsFrom(catalog), st,
		speaker, nextID, log)
}

const (
	councilProviderName = "太行"
	councilModelName    = "评审会（多智能体）"
	// 占位地址：评审会不走网络，见文件头注释。
	councilPlaceholderURL = "https://council.invalid"
	// 评审会模型在下拉里排在最后：默认选中的仍是普通文本模型。
	councilModelSort = 900
	// councilEstSeconds 评审会一场的预计耗时，决定任务死线 max(30, est×3)；默认三轮、每轮几次模型调用。
	councilEstSeconds = 600
)

// installCouncilModel 把评审会的厂商与模型写进目录（幂等：按 code 不存在才建，已存在的一律不改，
// 用户停用了或改了名就保持原样）。必须在 SyncProtocols 与 freePricing 之后（模型保存要协议、发布检查要价格）。
func installCouncilModel(ctx context.Context, svc *catalogapp.Service, operatorID int64, log *slog.Logger) error {
	providers, err := svc.ListProviders(ctx)
	if err != nil {
		return fmt.Errorf("读取厂商列表失败：%w", err)
	}
	hasProvider := false
	for _, p := range providers {
		hasProvider = hasProvider || p.Code == councildomain.ProviderCode
	}
	if !hasProvider {
		if err := svc.SaveProvider(ctx, operatorID, catalogapp.ProviderInput{
			Code: councildomain.ProviderCode, Name: councilProviderName, AdapterType: "configurable_http",
			BaseURL: councilPlaceholderURL, AuthType: "none",
			ConnectTimeoutMS: 5000, RequestTimeoutMS: 600000, IdleTimeoutMS: 120000,
			// 评审会每场里评审是并行发言的，同时开的场数收一下，免得把文本上游打满。
			MaxConcurrent: 2, Status: "enabled",
		}); err != nil {
			return fmt.Errorf("评审会厂商：%w", err)
		}
	}

	models, err := svc.ListModels(ctx)
	if err != nil {
		return fmt.Errorf("读取模型列表失败：%w", err)
	}
	for _, m := range models {
		if m.Code == councildomain.ModelCode {
			return nil
		}
	}
	maxChars := councildomain.MaxInputRunes
	in := catalogapp.ModelInput{
		Code: councildomain.ModelCode, Name: councilModelName, ProviderCode: councildomain.ProviderCode,
		Domain: "text", UpstreamModelCode: councildomain.ModelCode, APIProtocol: "generic_sync",
		SubmitPath: "/council", EstSeconds: councilEstSeconds, MaxInputChars: &maxChars,
		Status: "disabled", Sort: councilModelSort,
	}
	// 与厂商模板同一个顺序：先以停用建出来、绑上操作与能力，再启用（启用要过发布检查）。
	if err := svc.SaveModel(ctx, operatorID, in); err != nil {
		return fmt.Errorf("评审会模型：%w", err)
	}
	if err := svc.SaveModelOperation(ctx, operatorID, in.Code, councildomain.Operation, true, nil); err != nil {
		return fmt.Errorf("评审会模型绑定操作：%w", err)
	}
	// 只收文字：评审的是方案文本，连图进来也用不上，受理时就明说比悄悄忽略好。
	if err := svc.SaveCapability(ctx, operatorID, in.Code, councildomain.Operation,
		catalogdomain.Capability{Role: catalogdomain.RoleText, MinCount: 0, MaxCount: 8}); err != nil {
		return fmt.Errorf("评审会模型能力：%w", err)
	}
	in.Status = "enabled"
	if err := svc.SaveModel(ctx, operatorID, in); err != nil {
		return fmt.Errorf("启用评审会模型：%w", err)
	}
	log.Info("评审会模型已写入目录", "model", in.Code)
	return nil
}
