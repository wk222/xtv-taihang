package tools

import (
	"context"
	"testing"

	"github.com/li904338203/xtv/backend/internal/agent/app"
	collab "github.com/li904338203/xtv/backend/internal/collaboration/domain"
)

type fakeSeries struct {
	got app.SeriesUpdate
	ws  int64
	pid int64
}

func (f *fakeSeries) SeriesContext(context.Context, int64, int64) string { return "" }
func (f *fakeSeries) UpdateSeries(_ context.Context, ws, pid int64, _ collab.Role, in app.SeriesUpdate) (app.SeriesUpdateResult, error) {
	f.got, f.ws, f.pid = in, ws, pid
	return app.SeriesUpdateResult{SeriesName: "太行犬", Created: true, Characters: len(in.Characters)}, nil
}

func TestSeriesUpdate_参数转给系列端口(t *testing.T) {
	fs := &fakeSeries{}
	tool := SeriesUpdate{Series: fs}
	res, err := tool.Run(context.Background(), RunContext{WorkspaceID: 1, ProjectID: 2},
		[]byte(`{"name":"太行犬","memory":"全片无人","episodeNo":3,"characters":[{"name":"黑狗","appearance":"黑色短毛"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if fs.ws != 1 || fs.pid != 2 || fs.got.Name != "太行犬" || fs.got.Memory == nil || *fs.got.Memory != "全片无人" ||
		fs.got.EpisodeNo == nil || *fs.got.EpisodeNo != 3 || len(fs.got.Characters) != 1 ||
		fs.got.Characters[0].Appearance != "黑色短毛" {
		t.Fatalf("参数没有原样转给端口：%+v", fs.got)
	}
	if len(res.Content) == 0 {
		t.Fatal("应有返回内容")
	}
}

func TestSeriesUpdate_空修改与未接入报错(t *testing.T) {
	if _, err := (SeriesUpdate{Series: &fakeSeries{}}).Run(context.Background(), RunContext{}, []byte(`{"name":"x"}`)); err == nil {
		t.Error("没有任何要改的字段应报错")
	}
	if _, err := (SeriesUpdate{}).Run(context.Background(), RunContext{}, []byte(`{"memory":"a"}`)); err == nil {
		t.Error("端口为 nil 应报未接入")
	}
	if _, err := (SeriesUpdate{Series: &fakeSeries{}}).Run(context.Background(), RunContext{}, []byte(`{"bogus":1}`)); err == nil {
		t.Error("未知字段应报错")
	}
}
