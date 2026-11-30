package desktop

import (
	"context"
	"errors"
	"io"
	"log/slog"

	"github.com/jackc/pgx/v5/pgxpool"

	catalogapp "github.com/li904338203/xtv/backend/internal/catalog/app"
	catalogdomain "github.com/li904338203/xtv/backend/internal/catalog/domain"
	councildomain "github.com/li904338203/xtv/backend/internal/council/domain"
	genrepo "github.com/li904338203/xtv/backend/internal/generation/repo"
	mediaapp "github.com/li904338203/xtv/backend/internal/media/app"
	"github.com/li904338203/xtv/backend/internal/platform/settings"
	providerapp "github.com/li904338203/xtv/backend/internal/provider/app"
	qcapp "github.com/li904338203/xtv/backend/internal/qc/app"
	qcrepo "github.com/li904338203/xtv/backend/internal/qc/repo"
	"github.com/li904338203/xtv/backend/internal/transport/errcode"
	"github.com/li904338203/xtv/backend/internal/transport/httpx"
)

// 【太行二开】出片后质检与人审装配（缺口 A，S6 / S7）。
func newQC(pool *pgxpool.Pool, genRepo *genrepo.Repo, media *mediaapp.Service,
	text *providerapp.HTTPProvider, catalog *catalogapp.Service, st *settings.Store,
	nextID func() int64, log *slog.Logger) *qcapp.Service {
	return qcapp.New(
		qcrepo.New(pool),
		qcGensAdapter{genRepo},
		qcMediaAdapter{media},
		qcapp.NewMediaSheetStore(media),
		qcapp.FFVideoInspector{},
		qcVisionAdapter{text: text, catalog: catalog},
		st,
		nextID,
		log,
	)
}

type qcGensAdapter struct{ r *genrepo.Repo }

func (a qcGensAdapter) Detail(ctx context.Context, workspaceID, generationID int64) (qcapp.GenerationDetail, error) {
	g, err := a.r.Get(ctx, workspaceID, generationID)
	if errors.Is(err, genrepo.ErrNotFound) {
		return qcapp.GenerationDetail{}, httpx.Errf(errcode.NotFound, "生成任务不存在")
	}
	if err != nil {
		return qcapp.GenerationDetail{}, err
	}
	outs, err := a.r.ListOutputs(ctx, generationID)
	if err != nil {
		return qcapp.GenerationDetail{}, err
	}
	brief, dur, ratio := qcapp.ExtractParamsHints(g.ParamsSnapshot)
	qOuts := make([]qcapp.GenerationOutput, 0, len(outs))
	for _, o := range outs {
		qOuts = append(qOuts, qcapp.GenerationOutput{
			Idx:        o.Idx,
			OutputType: o.OutputType,
			MediaID:    o.MediaObjectID,
		})
	}
	return qcapp.GenerationDetail{
		ID:          g.ID,
		WorkspaceID: g.WorkspaceID,
		Status:      g.Status,
		Brief:       brief,
		DurationSec: dur,
		AspectRatio: ratio,
		Outputs:     qOuts,
	}, nil
}

type qcMediaAdapter struct{ svc *mediaapp.Service }

func (a qcMediaAdapter) OpenVideo(ctx context.Context, mediaID int64) (io.ReadCloser, string, error) {
	rc, obj, err := a.svc.Open(ctx, mediaID)
	if err != nil {
		return nil, "", err
	}
	return rc, obj.ContentType, nil
}

type qcVisionAdapter struct {
	text    *providerapp.HTTPProvider
	catalog *catalogapp.Service
}

func (a qcVisionAdapter) ScoreSheet(ctx context.Context, modelCode, system, user, sheetDataURI string) (string, error) {
	return a.text.CompleteText(ctx, providerapp.TextInput{
		ModelCode: modelCode,
		System:    system,
		User:      user,
		Images:    []string{sheetDataURI},
		Operation: "qc",
	})
}

func (a qcVisionAdapter) DefaultVisionModel(ctx context.Context) (string, error) {
	list, err := a.catalog.ListModels(ctx)
	if err != nil {
		return "", err
	}
	for _, m := range list {
		if m.Domain != "text" || m.Status != "enabled" || m.Code == councildomain.ModelCode {
			continue
		}
		if p, ok := catalogdomain.LookupProtocol(m.APIProtocol); !ok || p.IsAsync {
			continue
		}
		return m.Code, nil
	}
	return "", nil
}
