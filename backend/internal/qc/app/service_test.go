package app

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/li904338203/xtv/backend/internal/qc/domain"
)

type memStore struct {
	recs map[int]domain.Record
}

func (m *memStore) UpsertBatch(_ context.Context, recs []domain.Record) error {
	if m.recs == nil {
		m.recs = map[int]domain.Record{}
	}
	for _, r := range recs {
		m.recs[r.OutputIndex] = r
	}
	return nil
}

func (m *memStore) ListByGeneration(_ context.Context, _, _ int64) ([]domain.Record, error) {
	var out []domain.Record
	for i := 0; i < 10; i++ {
		if r, ok := m.recs[i]; ok {
			out = append(out, r)
		}
	}
	return out, nil
}

func (m *memStore) SetDecision(_ context.Context, _, _ int64, idx int, decision, note string, uid int64, now time.Time) (domain.Record, error) {
	r := m.recs[idx]
	r.HumanDecision = decision
	r.HumanNote = note
	r.DecidedBy = &uid
	r.DecidedAt = &now
	m.recs[idx] = r
	return r, nil
}

type fakeGens struct{ detail GenerationDetail }

func (f fakeGens) Detail(context.Context, int64, int64) (GenerationDetail, error) {
	return f.detail, nil
}

type fakeMedia struct{}

func (fakeMedia) OpenVideo(context.Context, int64) (io.ReadCloser, string, error) {
	return io.NopCloser(strings.NewReader("fake-mp4-bytes")), "video/mp4", nil
}

type fakeInspector struct {
	probes map[string]domain.ProbeResult
}

func (fakeInspector) InspectFile(context.Context, string) (domain.ProbeResult, []byte, error) {
	return domain.ProbeResult{DurationMS: 5000, Width: 720, Height: 1280, FrameStdDev: 25, SampleFrames: 6}, []byte{0xFF, 0xD8, 0xFF}, nil
}

type fakeSheets struct {
	nextID  int64
	uploads [][]byte
	release []int64
}

func (f *fakeSheets) UploadSheet(_ context.Context, _, _ int64, jpeg []byte) (int64, error) {
	f.nextID += 1000
	f.uploads = append(f.uploads, jpeg)
	return f.nextID, nil
}

func (f *fakeSheets) ReleaseSheet(_ context.Context, _ int64, mediaID int64) error {
	f.release = append(f.release, mediaID)
	return nil
}

type fakeVision struct {
	replies []string
	idx     int
}

func (v *fakeVision) DefaultVisionModel(context.Context) (string, error) { return "vlm-1", nil }
func (v *fakeVision) ScoreSheet(context.Context, string, string, string, string) (string, error) {
	r := v.replies[v.idx]
	v.idx++
	return r, nil
}

func TestService_多候选质检自动推荐与退回建议(t *testing.T) {
	store := &memStore{}
	sheets := &fakeSheets{}
	var idSeq int64 = 100
	svc := New(
		store,
		fakeGens{detail: GenerationDetail{
			ID: 77, WorkspaceID: 1, Status: "success", Brief: "黑狗站院子里", DurationSec: 5, AspectRatio: "9:16",
			Outputs: []GenerationOutput{
				{Idx: 0, OutputType: "video", MediaID: 1001},
				{Idx: 1, OutputType: "video", MediaID: 1002},
			},
		}},
		fakeMedia{},
		sheets,
		fakeInspector{},
		&fakeVision{replies: []string{
			`{"score":5,"verdict":"warn","summary":"略有抖动","issues":["轻微抖动"]}`,
			`{"score":9,"verdict":"pass","summary":"清晰稳定","issues":[]}`,
		}},
		nil,
		func() int64 { idSeq++; return idSeq },
		nil,
	)

	rep, err := svc.Inspect(context.Background(), 1, 77, 99, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Records) != 2 || rep.RecommendedIndex != 1 {
		t.Fatalf("应选出候选 1 为最佳推荐，得到 %+v", rep)
	}
	if !rep.Records[1].Recommended || rep.Records[0].Recommended {
		t.Fatalf("推荐标记不对：%+v", rep.Records)
	}
	for _, r := range rep.Records {
		if r.SheetMediaID <= 0 {
			t.Fatalf("联系表应存成媒体对象（sheetMediaId>0）：%+v", r)
		}
	}

	rej, err := svc.Reject(context.Background(), 1, 77, 0, 99, "主体偏小")
	if err != nil {
		t.Fatal(err)
	}
	if rej.Record.HumanDecision != domain.DecisionRejected || !strings.Contains(rej.RetryPromptHint, "主体偏小") {
		t.Fatalf("退回与建议异常：%+v", rej)
	}
}
