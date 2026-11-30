package app

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/li904338203/xtv/backend/internal/qc/domain"
	"github.com/li904338203/xtv/backend/internal/qc/repo"
	"github.com/li904338203/xtv/backend/internal/transport/errcode"
	"github.com/li904338203/xtv/backend/internal/transport/httpx"
)

type Store interface {
	UpsertBatch(ctx context.Context, recs []domain.Record) error
	ListByGeneration(ctx context.Context, workspaceID, generationID int64) ([]domain.Record, error)
	SetDecision(ctx context.Context, workspaceID, generationID int64, outputIndex int,
		decision, note string, userID int64, now time.Time) (domain.Record, error)
}

type GenerationOutput struct {
	Idx        int
	OutputType string
	MediaID    int64
}

type GenerationDetail struct {
	ID          int64
	WorkspaceID int64
	Status      string
	Brief       string
	DurationSec int
	AspectRatio string
	Outputs     []GenerationOutput
}

type Generations interface {
	Detail(ctx context.Context, workspaceID, generationID int64) (GenerationDetail, error)
}

type MediaOpener interface {
	OpenVideo(ctx context.Context, mediaID int64) (io.ReadCloser, string, error)
}

// SheetStore 把抽帧联系表存成媒体对象（purpose='qc_sheet'），并负责替换后的回收。
// 不入库 base64：质检列表/详情接口只回元数据，图像走受保护的 /media/{id}。
type SheetStore interface {
	UploadSheet(ctx context.Context, workspaceID, userID int64, jpeg []byte) (int64, error)
	// ReleaseSheet 软删被替换掉的旧联系表；引用保护是计算式的，qc_record 改指新图之后这里才调。
	ReleaseSheet(ctx context.Context, workspaceID, mediaID int64) error
}

type VisionCompleter interface {
	ScoreSheet(ctx context.Context, modelCode, system, user, sheetDataURI string) (string, error)
	DefaultVisionModel(ctx context.Context) (string, error)
}

type Settings interface {
	String(key string) string
}

type Report struct {
	GenerationID     int64           `json:"generationId,string"`
	RecommendedIndex int             `json:"recommendedIndex"`
	Records          []domain.Record `json:"records"`
}

type DecisionResult struct {
	Record          domain.Record `json:"record"`
	RetryPromptHint string        `json:"retryPromptHint,omitempty"`
}

type Service struct {
	store     Store
	gens      Generations
	media     MediaOpener
	sheets    SheetStore
	inspector VideoInspector
	vision    VisionCompleter
	settings  Settings
	nextID    func() int64
	now       func() time.Time
	log       *slog.Logger
}

func New(store Store, gens Generations, media MediaOpener, sheets SheetStore, inspector VideoInspector,
	vision VisionCompleter, settings Settings, nextID func() int64, log *slog.Logger) *Service {
	if inspector == nil {
		inspector = FFVideoInspector{}
	}
	if log == nil {
		log = slog.Default()
	}
	return &Service{
		store: store, gens: gens, media: media, sheets: sheets, inspector: inspector,
		vision: vision, settings: settings, nextID: nextID, now: time.Now, log: log,
	}
}

// Detail 读取一个生成任务已有的质检记录。
func (s *Service) Detail(ctx context.Context, workspaceID, generationID int64) (Report, error) {
	if _, err := s.gens.Detail(ctx, workspaceID, generationID); err != nil {
		return Report{}, err
	}
	recs, err := s.store.ListByGeneration(ctx, workspaceID, generationID)
	if err != nil {
		return Report{}, err
	}
	return buildReport(generationID, recs), nil
}

// Inspect 对一个已成功出片的视频任务（支持多候选输出）执行抽帧联系表、物理机检、视觉评分并选出推荐候选。
func (s *Service) Inspect(ctx context.Context, workspaceID, generationID, userID int64, visionModel string) (Report, error) {
	gen, err := s.gens.Detail(ctx, workspaceID, generationID)
	if err != nil {
		return Report{}, err
	}
	if gen.Status != "success" {
		return Report{}, httpx.Errf(errcode.InvalidStateTransition, fmt.Sprintf("任务尚未出片成功（当前 %s），不能做产后质检", gen.Status))
	}

	var videoOuts []GenerationOutput
	for _, o := range gen.Outputs {
		if o.OutputType == "video" && o.MediaID > 0 {
			videoOuts = append(videoOuts, o)
		}
	}
	if len(videoOuts) == 0 {
		return Report{}, httpx.Errf(errcode.InvalidArgument, "该任务没有可质检的视频产物")
	}

	existing, err := s.store.ListByGeneration(ctx, workspaceID, generationID)
	if err != nil {
		return Report{}, err
	}
	prevByIdx := make(map[int]domain.Record, len(existing))
	for _, r := range existing {
		prevByIdx[r.OutputIndex] = r
	}

	model := strings.TrimSpace(visionModel)
	if model == "" && s.settings != nil {
		model = strings.TrimSpace(s.settings.String("qc.vision_model"))
	}
	if model == "" && s.vision != nil {
		if def, err := s.vision.DefaultVisionModel(ctx); err == nil {
			model = strings.TrimSpace(def)
		}
	}

	now := s.now()
	recs := make([]domain.Record, 0, len(videoOuts))
	spec := domain.MachineCheckSpec{
		ExpectedDurationSec: gen.DurationSec,
		ExpectedAspectRatio: gen.AspectRatio,
	}

	for _, out := range videoOuts {
		rec := domain.Record{
			ID:            s.nextID(),
			WorkspaceID:   workspaceID,
			GenerationID:  generationID,
			OutputIndex:   out.Idx,
			MediaID:       out.MediaID,
			HumanDecision: domain.DecisionPending,
			MachineIssues: []domain.MachineIssue{},
			VisionIssues:  []string{},
			CreatedAt:     now,
			UpdatedAt:     now,
		}
		if prev, ok := prevByIdx[out.Idx]; ok {
			rec.ID = prev.ID
			rec.HumanDecision = prev.HumanDecision
			rec.HumanNote = prev.HumanNote
			rec.DecidedBy = prev.DecidedBy
			rec.DecidedAt = prev.DecidedAt
			rec.CreatedAt = prev.CreatedAt
		}

		probe, sheetJPEG, err := s.inspectOutput(ctx, out.MediaID)
		if err != nil {
			rec.MachineOK = false
			rec.MachineIssues = []domain.MachineIssue{{
				Code: "inspect_failed", Message: err.Error(),
			}}
			rec.VisionVerdict = domain.VisionSkipped
			rec.VisionSummary = "视频抽帧失败，未调用视觉模型"
			recs = append(recs, rec)
			continue
		}
		if s.sheets != nil && len(sheetJPEG) > 0 {
			sheetID, upErr := s.sheets.UploadSheet(ctx, workspaceID, userID, sheetJPEG)
			if upErr != nil {
				rec.MachineOK = false
				rec.MachineIssues = []domain.MachineIssue{{
					Code: "sheet_store_failed", Message: "联系表入库失败：" + upErr.Error(),
				}}
				rec.VisionVerdict = domain.VisionSkipped
				rec.VisionSummary = "联系表入库失败，未调用视觉模型"
				recs = append(recs, rec)
				continue
			}
			rec.SheetMediaID = sheetID
		}
		rec.ProbeDurationMS = probe.DurationMS
		rec.ProbeWidth = probe.Width
		rec.ProbeHeight = probe.Height
		rec.MachineOK, rec.MachineIssues = domain.CheckMachine(probe, spec)

		// 视觉模型要 data URI：临时拼在内存里，不落库（库里只有 sheetMediaId）。
		sheetURI := ""
		if len(sheetJPEG) > 0 {
			sheetURI = "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(sheetJPEG)
		}
		if model != "" && s.vision != nil && sheetURI != "" {
			reply, vErr := s.vision.ScoreSheet(ctx, model, domain.VisionSystemPrompt, domain.BuildVisionUserPrompt(gen.Brief), sheetURI)
			if vErr != nil {
				rec.VisionVerdict = domain.VisionSkipped
				rec.VisionSummary = "视觉模型调用失败：" + vErr.Error()
			} else {
				vr := domain.ParseVisionReply(reply)
				rec.VisionScore = vr.Score
				rec.VisionVerdict = vr.Verdict
				rec.VisionSummary = vr.Summary
				rec.VisionIssues = vr.Issues
			}
		} else {
			rec.VisionVerdict = domain.VisionSkipped
			rec.VisionSummary = "未配置视觉模型，请人工查看 3×2 抽帧联系表"
		}

		recs = append(recs, rec)
	}

	domain.SelectBestCandidate(recs)
	if err := s.store.UpsertBatch(ctx, recs); err != nil {
		return Report{}, err
	}
	// 重跑会换新联系表：旧图在 qc_record 改指新图之后软删（回收器最终会物理清掉）。
	// 顺序不能反——先删的话引用保护会按「仍被引用」拦下；删失败只留一张小图，不致命。
	if s.sheets != nil {
		cur := map[int64]bool{}
		for _, r := range recs {
			if r.SheetMediaID > 0 {
				cur[r.SheetMediaID] = true
			}
		}
		for _, prev := range prevByIdx {
			if prev.SheetMediaID > 0 && !cur[prev.SheetMediaID] {
				if err := s.sheets.ReleaseSheet(ctx, workspaceID, prev.SheetMediaID); err != nil {
					s.log.Warn("旧联系表软删失败（留待回收）", "mediaId", prev.SheetMediaID, "error", err)
				}
			}
		}
	}
	return buildReport(generationID, recs), nil
}

func (s *Service) inspectOutput(ctx context.Context, mediaID int64) (domain.ProbeResult, []byte, error) {
	rc, mime, err := s.media.OpenVideo(ctx, mediaID)
	if err != nil {
		return domain.ProbeResult{}, nil, fmt.Errorf("打开视频媒体失败：%w", err)
	}
	defer rc.Close()

	dir, err := os.MkdirTemp("", "xtv-qc-*")
	if err != nil {
		return domain.ProbeResult{}, nil, err
	}
	defer os.RemoveAll(dir)

	ext := ".mp4"
	switch mime {
	case "video/webm":
		ext = ".webm"
	case "video/quicktime":
		ext = ".mov"
	}
	tmpPath := filepath.Join(dir, "video"+ext)
	f, err := os.Create(tmpPath)
	if err != nil {
		return domain.ProbeResult{}, nil, err
	}
	if _, copyErr := io.Copy(f, rc); copyErr != nil {
		_ = f.Close()
		return domain.ProbeResult{}, nil, copyErr
	}
	if closeErr := f.Close(); closeErr != nil {
		return domain.ProbeResult{}, nil, closeErr
	}
	return s.inspector.InspectFile(ctx, tmpPath)
}

// Approve 人审通过某一候选（选定它进时间线/交付）。
func (s *Service) Approve(ctx context.Context, workspaceID, generationID int64, outputIndex int, userID int64, note string) (DecisionResult, error) {
	rec, err := s.store.SetDecision(ctx, workspaceID, generationID, outputIndex, domain.DecisionApproved, strings.TrimSpace(note), userID, s.now())
	if errors.Is(err, repo.ErrNotFound) {
		return DecisionResult{}, httpx.Errf(errcode.NotFound, "请先运行出片质检生成联系表")
	}
	if err != nil {
		return DecisionResult{}, err
	}
	return DecisionResult{Record: rec}, nil
}

// Reject 人审退回，并生成可回填提示词的退回修改建议。
func (s *Service) Reject(ctx context.Context, workspaceID, generationID int64, outputIndex int, userID int64, note string) (DecisionResult, error) {
	if strings.TrimSpace(note) == "" {
		return DecisionResult{}, httpx.Errf(errcode.InvalidArgument, "退回必须填写原因，以便回填修改提示词")
	}
	rec, err := s.store.SetDecision(ctx, workspaceID, generationID, outputIndex, domain.DecisionRejected, strings.TrimSpace(note), userID, s.now())
	if errors.Is(err, repo.ErrNotFound) {
		return DecisionResult{}, httpx.Errf(errcode.NotFound, "请先运行出片质检生成联系表")
	}
	if err != nil {
		return DecisionResult{}, err
	}
	return DecisionResult{
		Record:          rec,
		RetryPromptHint: domain.BuildRetryPromptHint(rec, note),
	}, nil
}

func buildReport(genID int64, recs []domain.Record) Report {
	if recs == nil {
		recs = []domain.Record{}
	}
	recIdx := -1
	for _, r := range recs {
		if r.Recommended {
			recIdx = r.OutputIndex
			break
		}
	}
	return Report{
		GenerationID:     genID,
		RecommendedIndex: recIdx,
		Records:          recs,
	}
}

// ExtractParamsHints 从 generation.params_snapshot 提取预期时长与画幅。
func ExtractParamsHints(paramsRaw json.RawMessage) (prompt string, durSec int, ratio string) {
	if len(paramsRaw) == 0 {
		return "", 0, ""
	}
	var m map[string]any
	if err := json.Unmarshal(paramsRaw, &m); err != nil {
		return "", 0, ""
	}
	if p, ok := m["prompt"].(string); ok {
		prompt = p
	}
	switch d := m["duration"].(type) {
	case float64:
		durSec = int(d)
	case int:
		durSec = d
	}
	if r, ok := m["aspect_ratio"].(string); ok && r != "" {
		ratio = r
	} else if r, ok := m["aspectRatio"].(string); ok {
		ratio = r
	}
	return prompt, durSec, ratio
}
