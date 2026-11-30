//go:build integration

// 出片质检的真库全链路（缺口 A 的验收口径）：
// 真库 qc_record + 真媒体服务（内存 S3）+ 真 ffmpeg 抽帧，只有生成任务与视觉模型是假的。
// mock 只能证明"调了这几个函数"；这里证明的是：联系表真的进了对象存储、人审裁决重跑质检后还在、
// 被替换的旧联系表真的会软删、媒体的计算式引用保护真的查得到 qc_record。
package integration

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	mediaapp "github.com/li904338203/xtv/backend/internal/media/app"
	mediadomain "github.com/li904338203/xtv/backend/internal/media/domain"
	mediarepo "github.com/li904338203/xtv/backend/internal/media/repo"
	"github.com/li904338203/xtv/backend/internal/platform/ffbin"
	"github.com/li904338203/xtv/backend/internal/platform/id"
	"github.com/li904338203/xtv/backend/internal/platform/testsupport"
	qcapp "github.com/li904338203/xtv/backend/internal/qc/app"
	"github.com/li904338203/xtv/backend/internal/qc/domain"
	qcrepo "github.com/li904338203/xtv/backend/internal/qc/repo"
)

const (
	wsID   = int64(8101)
	userID = int64(8102)
	genID  = int64(8103)
)

type fakeGens struct{ outs []qcapp.GenerationOutput }

func (f fakeGens) Detail(context.Context, int64, int64) (qcapp.GenerationDetail, error) {
	return qcapp.GenerationDetail{
		ID: genID, WorkspaceID: wsID, Status: "success", Brief: "一只黑狗站在院子里",
		DurationSec: 1, AspectRatio: "", Outputs: f.outs,
	}, nil
}

type mediaOpener struct{ svc *mediaapp.Service }

func (a mediaOpener) OpenVideo(ctx context.Context, mediaID int64) (io.ReadCloser, string, error) {
	rc, obj, err := a.svc.Open(ctx, mediaID)
	if err != nil {
		return nil, "", err
	}
	return rc, obj.ContentType, nil
}

type fixedVision struct{ calls int }

func (v *fixedVision) DefaultVisionModel(context.Context) (string, error) { return "vlm-fake", nil }
func (v *fixedVision) ScoreSheet(_ context.Context, model, system, user, sheetDataURI string) (string, error) {
	v.calls++
	// 视觉模型拿到的仍必须是 data URI（它只是不落库）。
	if !strings.HasPrefix(sheetDataURI, "data:image/jpeg;base64,") {
		return `{"score":0,"verdict":"fail","summary":"sheet 不是 data URI","issues":[]}`, nil
	}
	return `{"score":8,"verdict":"pass","summary":"画面清晰","issues":[]}`, nil
}

func quietLog() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

type refChecker struct {
	fn func(context.Context, int64) ([]int64, error)
}

func (c refChecker) Kind() string { return "qc_sheet" }
func (c refChecker) References(ctx context.Context, mediaID int64) ([]int64, error) {
	return c.fn(ctx, mediaID)
}

type env struct {
	t      *testing.T
	ctx    context.Context
	pool   *pgxpool.Pool
	svc    *qcapp.Service
	repo   *qcrepo.Repo
	media  *mediaapp.Service
	video1 int64
	video2 int64
	vision *fixedVision
}

func newEnv(t *testing.T) *env {
	t.Helper()
	if _, err := exec.LookPath(ffbin.FFmpeg()); err != nil {
		t.Skip("本机没有 ffmpeg，跳过真链路")
	}
	pool := testsupport.Fresh(t)
	store, _ := testsupport.FakeObjectStore(t)
	gen, _ := id.New(0)
	mediaSvc := mediaapp.New(mediarepo.New(pool), store, gen.Next)
	mediaSvc.SetLogger(quietLog())
	// 与 desktop 装配同一笔：qc 联系表的删除保护是计算式的，不注册就等于没有。
	qcRepo := qcrepo.New(pool)
	mediaSvc.AddReferenceChecker(refChecker{fn: qcRepo.MediaReferences})

	raw, err := os.ReadFile("../../../../desktop/testdata/one_second.mp4")
	if err != nil {
		t.Fatalf("读测试视频失败（路径应相对本包）：%v", err)
	}
	uploadVideo := func() int64 {
		up, err := mediaSvc.Upload(context.Background(), mediaapp.UploadInput{
			WorkspaceID: wsID, UserID: userID, Purpose: "generation_output",
			DeclaredMIME: "video/mp4", FileName: "out.mp4", Size: int64(len(raw)),
			Body: bytes.NewReader(raw), ExpectKind: mediadomain.KindVideo,
		})
		if err != nil {
			t.Fatalf("上传视频媒体失败：%v", err)
		}
		return up.ID
	}
	e := &env{t: t, ctx: context.Background(), pool: pool, repo: qcRepo, media: mediaSvc, vision: &fixedVision{}}
	e.video1 = uploadVideo()
	e.video2 = uploadVideo()

	gens := fakeGens{outs: []qcapp.GenerationOutput{
		{Idx: 0, OutputType: "video", MediaID: e.video1},
		{Idx: 1, OutputType: "video", MediaID: e.video2},
	}}
	e.svc = qcapp.New(
		e.repo, gens, mediaOpener{mediaSvc}, qcapp.NewMediaSheetStore(mediaSvc),
		qcapp.FFVideoInspector{}, e.vision, nil, gen.Next, quietLog(),
	)
	return e
}

func TestChain_质检到人审再到重跑的全链路(t *testing.T) {
	e := newEnv(t)

	// 1. 质检：两个候选都出记录，联系表真的存成媒体对象且对象存储里拿得到 JPEG。
	rep, err := e.svc.Inspect(e.ctx, wsID, genID, userID, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Records) != 2 {
		t.Fatalf("两个候选应各一条记录：%+v", rep.Records)
	}
	if e.vision.calls != 2 {
		t.Errorf("两个候选应各调一次视觉模型，实际 %d", e.vision.calls)
	}
	sheets := map[int]int64{}
	for _, r := range rep.Records {
		if r.SheetMediaID <= 0 {
			t.Fatalf("候选 %d 没有 sheetMediaId：%+v", r.OutputIndex, r)
		}
		if r.VisionScore != 8 || r.VisionVerdict != "pass" {
			t.Errorf("视觉评分没落库：%+v", r)
		}
		sheets[r.OutputIndex] = r.SheetMediaID
		obj, err := e.media.Get(e.ctx, r.SheetMediaID)
		if err != nil {
			t.Fatalf("联系表媒体行读不出来：%v", err)
		}
		if obj.Purpose != "qc_sheet" || obj.ContentType != "image/jpeg" {
			t.Errorf("联系表媒体行不对：%+v", obj)
		}
		rc, err := openSheet(e, r.SheetMediaID)
		if err != nil {
			t.Fatalf("联系表对象读不出来：%v", err)
		}
		head := make([]byte, 2)
		if _, err := io.ReadFull(rc, head); err != nil {
			t.Fatalf("联系表对象为空：%v", err)
		}
		rc.Close()
		if head[0] != 0xFF || head[1] != 0xD8 {
			t.Errorf("对象存储里的联系表不是 JPEG：% x", head)
		}
		if r.ProbeWidth <= 0 || r.ProbeDurationMS <= 0 {
			t.Errorf("真实 ffprobe 应读出宽高与时长：%+v", r)
		}
	}

	// 2. 引用保护：删除还在用的联系表必须被拦（计算式——当场查 qc_record）。
	refs, err := e.repo.MediaReferences(e.ctx, sheets[0])
	if err != nil || len(refs) == 0 {
		t.Fatalf("MediaReferences 应查到引用：%v %v", refs, err)
	}
	if err := e.media.Delete(e.ctx, wsID, sheets[0]); err == nil {
		t.Error("还在被质检记录引用的联系表不该删得掉")
	}

	// 3. 人审通过候选 0。
	if _, err := e.svc.Approve(e.ctx, wsID, genID, 0, userID, "这版可用"); err != nil {
		t.Fatal(err)
	}

	// 4. 重跑质检：裁决必须保留（重跑不洗掉人审），新联系表换图，旧图软删。
	rep2, err := e.svc.Inspect(e.ctx, wsID, genID, userID, "")
	if err != nil {
		t.Fatal(err)
	}
	var rec0, rec1Found bool
	for _, r := range rep2.Records {
		if r.OutputIndex == 0 {
			rec0 = true
			if r.HumanDecision != domain.DecisionApproved || r.HumanNote != "这版可用" {
				t.Errorf("重跑后人审裁决丢了：%+v", r)
			}
			if r.SheetMediaID == sheets[0] {
				t.Error("重跑应换新联系表")
			}
		}
		if r.OutputIndex == 1 {
			rec1Found = true
		}
	}
	if !rec0 || !rec1Found {
		t.Fatal("重跑后记录不全")
	}
	var oldStatus string
	if err := e.pool.QueryRow(e.ctx, `select status from media_object where id = $1`, sheets[0]).Scan(&oldStatus); err != nil {
		t.Fatal(err)
	}
	if oldStatus != "deleted" {
		t.Errorf("被替换的旧联系表应软删，实际 status=%s", oldStatus)
	}

	// 5. 退回候选 1 必须带原因，且给出可回填的修改建议。
	if _, err := e.svc.Reject(e.ctx, wsID, genID, 1, userID, ""); err == nil {
		t.Error("空原因退回应被拒")
	}
	rej, err := e.svc.Reject(e.ctx, wsID, genID, 1, userID, "主体偏小，看不清狗")
	if err != nil {
		t.Fatal(err)
	}
	if rej.Record.HumanDecision != domain.DecisionRejected || !strings.Contains(rej.RetryPromptHint, "主体偏小") {
		t.Errorf("退回落库与建议不对：%+v", rej)
	}

	// 6. Detail 读回：与库一致（不依赖 inspect 的内存态）。
	rep3, err := e.svc.Detail(e.ctx, wsID, genID)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep3.Records) != 2 {
		t.Fatalf("Detail 应读回两条：%+v", rep3.Records)
	}

	// 7. 没质检过的任务 approve 应是「请先运行质检」而不是抱错。
	if _, err := e.svc.Approve(e.ctx, wsID, genID, 9, userID, ""); err == nil {
		t.Error("不存在的候选不应批准成功")
	}
}

func openSheet(e *env, sheetID int64) (io.ReadCloser, error) {
	rc, _, err := e.media.Open(e.ctx, sheetID)
	return rc, err
}

func TestRepo_裁决写入与唯一键(t *testing.T) {
	pool := testsupport.Fresh(t)
	r := qcrepo.New(pool)
	ctx := context.Background()
	now := time.Now().Truncate(time.Millisecond)

	rec := domain.Record{
		ID: 1, WorkspaceID: wsID, GenerationID: genID, OutputIndex: 0, MediaID: 5,
		SheetMediaID: 6, ProbeDurationMS: 1000, ProbeWidth: 320, ProbeHeight: 240,
		MachineOK: true, MachineIssues: []domain.MachineIssue{}, VisionScore: 7, VisionVerdict: "pass",
		VisionSummary: "s", VisionIssues: []string{}, Recommended: true,
		HumanDecision: domain.DecisionPending, CreatedAt: now, UpdatedAt: now,
	}
	if err := r.UpsertBatch(ctx, []domain.Record{rec}); err != nil {
		t.Fatal(err)
	}
	// 同一 (generation, output) 再 upsert 走冲突更新而不是报错（唯一键护航）。
	rec.VisionScore = 9
	if err := r.UpsertBatch(ctx, []domain.Record{rec}); err != nil {
		t.Fatalf("重跑 upsert 不应报唯一键冲突：%v", err)
	}
	list, err := r.ListByGeneration(ctx, wsID, genID)
	if err != nil || len(list) != 1 {
		t.Fatalf("应只有一条记录：%v %+v", err, list)
	}
	if list[0].VisionScore != 9 || list[0].SheetMediaID != 6 {
		t.Errorf("冲突更新没生效：%+v", list[0])
	}

	// SetDecision 落库并读回。
	got, err := r.SetDecision(ctx, wsID, genID, 0, domain.DecisionApproved, "ok", userID, now)
	if err != nil {
		t.Fatal(err)
	}
	if got.HumanDecision != domain.DecisionApproved || got.DecidedBy == nil || *got.DecidedBy != userID {
		t.Errorf("裁决落库不对：%+v", got)
	}
	// 不存在的候选：ErrNotFound（service 据此翻成「请先运行质检」）。
	if _, err := r.SetDecision(ctx, wsID, genID, 8, domain.DecisionApproved, "", userID, now); err == nil {
		t.Error("不存在的候选应报 ErrNotFound")
	}
}
