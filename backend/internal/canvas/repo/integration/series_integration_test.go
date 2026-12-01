//go:build integration

// 系列（连续剧，迁移 09005）的真库测试：系列 = 文件夹，一集 = 文件夹里的项目。
//
// ⚠️ 必须真库：分集排序（集号 null 排最后）、角色整表替换的事务、同名冲突、
// 「项目不在文件夹时建文件夹并移入」都由 SQL 决定。
package integration

import (
	"context"
	"errors"
	"strings"
	"testing"

	canvasapp "github.com/li904338203/xtv/backend/internal/canvas/app"
	"github.com/li904338203/xtv/backend/internal/canvas/repo"
	collab "github.com/li904338203/xtv/backend/internal/collaboration/domain"
)

func TestSeries_智能体建系列_合并角色_分集排序(t *testing.T) {
	r, _, next := setup(t)
	svc := canvasapp.New(r, next)
	ctx := context.Background()
	owner := collab.RoleOwner

	ep2 := mustInsert(t, r, next, ws, "第二集")
	ep1 := mustInsert(t, r, next, ws, "第一集")
	special := mustInsert(t, r, next, ws, "系列主页")

	// 项目不在文件夹：不给 name 报错；给了就建同名文件夹并移入。
	if _, err := svc.UpdateSeriesForProject(ctx, ws, ep1, owner, canvasapp.SeriesProjectUpdate{}); err == nil {
		t.Fatal("项目不在任何系列时不给 name 应报错")
	}
	memory := "全片无人，写实"
	no1, no2 := 1, 2
	res, err := svc.UpdateSeriesForProject(ctx, ws, ep1, owner, canvasapp.SeriesProjectUpdate{
		Name: "太行犬", Memory: &memory, EpisodeNo: &no1,
		Characters: []repo.SeriesCharacter{{Name: "黑狗", Appearance: "黑色短毛太行犬，耳尖直立", Voice: "低沉"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Created || res.SeriesName != "太行犬" || res.Characters != 1 || res.FolderID == 0 {
		t.Fatalf("结果不对：%+v", res)
	}
	// 同名文件夹已存在时复用，不重复建；其余两集也移进来。
	for _, id := range []int64{ep2, special} {
		r2, err := svc.UpdateSeriesForProject(ctx, ws, id, owner, canvasapp.SeriesProjectUpdate{Name: "太行犬"})
		if err != nil || r2.Created || r2.FolderID != res.FolderID {
			t.Fatalf("应复用同名文件夹：%+v %v", r2, err)
		}
	}
	if err := svc.SetEpisodeNo(ctx, ws, ep2, owner, &no2); err != nil {
		t.Fatal(err)
	}

	// 角色按名字合并：黑狗只改外观，音色保留；黄狗新增。
	if _, err := svc.UpdateSeriesForProject(ctx, ws, ep2, owner, canvasapp.SeriesProjectUpdate{
		Characters: []repo.SeriesCharacter{{Name: "黑狗", Appearance: "黑色短毛太行犬，左耳缺一角"}, {Name: "黄狗", Appearance: "黄色"}},
	}); err != nil {
		t.Fatal(err)
	}
	s, err := svc.GetSeries(ctx, ws, res.FolderID, owner)
	if err != nil {
		t.Fatal(err)
	}
	if !s.IsSeries || s.Memory != memory || len(s.Characters) != 2 {
		t.Fatalf("系列设定不对：%+v", s)
	}
	if s.Characters[0].Name != "黑狗" || s.Characters[0].Voice != "低沉" || !strings.Contains(s.Characters[0].Appearance, "缺一角") {
		t.Errorf("同名只覆盖给了值的字段：%+v", s.Characters[0])
	}
	// 分集：集号升序，没有集号的排最后。
	if len(s.Episodes) != 3 || s.Episodes[0].ID != ep1 || s.Episodes[1].ID != ep2 || s.Episodes[2].ID != special {
		t.Errorf("分集顺序应为 第1集、第2集、无集号：%+v", s.Episodes)
	}

	// 智能体读到的系列设定：属于系列的项目有，系列外的没有。
	ctxText := svc.SeriesContext(ctx, ws, ep2)
	for _, want := range []string{"《太行犬》的第 2 集", "黑色短毛太行犬，左耳缺一角", "黄狗：黄色", memory} {
		if !strings.Contains(ctxText, want) {
			t.Errorf("系列设定里应有 %q：\n%s", want, ctxText)
		}
	}
	outside := mustInsert(t, r, next, ws, "不在系列里")
	if got := svc.SeriesContext(ctx, ws, outside); got != "" {
		t.Errorf("不在系列的项目不该有系列设定：%q", got)
	}
	// 跨工作区读不到。
	if _, err := svc.GetSeries(ctx, ws+1, res.FolderID, owner); err == nil {
		t.Error("别的工作区不该读到这个系列")
	}
	// 只读角色不能改。
	if _, err := svc.UpdateSeriesForProject(ctx, ws, ep1, collab.RoleViewer, canvasapp.SeriesProjectUpdate{Memory: &memory}); err == nil {
		t.Error("viewer 不该能改系列设定")
	}
}

func TestSeries_角色校验与整表替换(t *testing.T) {
	r, _, next := setup(t)
	svc := canvasapp.New(r, next)
	svc.SetMediaLookup(fakeSeriesMedia{})
	ctx := context.Background()
	f, err := svc.CreateFolder(ctx, ws, collab.RoleOwner, "短剧")
	if err != nil {
		t.Fatal(err)
	}
	// 重名、没名字、超长都被拒，且不改动已有角色。
	good := []repo.SeriesCharacter{{Name: "甲", Appearance: "a"}, {Name: "乙", RefMediaIDs: []string{"123"}}}
	if err := svc.ReplaceSeriesCharacters(ctx, ws, f.ID, collab.RoleOwner, good); err != nil {
		t.Fatal(err)
	}
	// 角色参考图是资产：被引用的图能被「删除保护」查到（计算式，当场查表）。
	if ids, err := r.SeriesMediaReferences(ctx, 123); err != nil || len(ids) != 1 {
		t.Fatalf("参考图 123 应被 1 个角色引用：%v %v", ids, err)
	}
	if ids, err := r.SeriesMediaReferences(ctx, 124); err != nil || len(ids) != 0 {
		t.Fatalf("参考图 124 没人引用：%v %v", ids, err)
	}
	for name, bad := range map[string][]repo.SeriesCharacter{
		"重名":         {{Name: "甲"}, {Name: "甲"}},
		"没名字":        {{Name: "  "}},
		"参考图非法":      {{Name: "丙", RefMediaIDs: []string{"abc"}}},
		"参考图不是本工作区的": {{Name: "丙", RefMediaIDs: []string{"900"}}},
		"参考图不是图片":    {{Name: "丙", RefMediaIDs: []string{"901"}}},
		"外观超长":       {{Name: "丁", Appearance: strings.Repeat("字", 501)}},
	} {
		if err := svc.ReplaceSeriesCharacters(ctx, ws, f.ID, collab.RoleOwner, bad); err == nil {
			t.Errorf("%s应被拒", name)
		}
	}
	s, err := svc.GetSeries(ctx, ws, f.ID, collab.RoleOwner)
	if err != nil || len(s.Characters) != 2 || s.Characters[1].RefMediaIDs[0] != "123" {
		t.Fatalf("被拒的提交不该改动已有角色：%+v %v", s.Characters, err)
	}
	// 记忆超过 1500 字被拒。
	long := strings.Repeat("字", canvasapp.SeriesMemoryMax+1)
	if err := svc.UpdateSeries(ctx, ws, f.ID, collab.RoleOwner, repo.SeriesPatch{Memory: &long}); err == nil {
		t.Error("记忆超限应被拒")
	}
	// 删文件夹时角色卡跟着删（外键级联），项目落回未分类。
	if err := svc.DeleteFolder(ctx, ws, f.ID, collab.RoleOwner); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.GetSeries(ctx, ws, f.ID, collab.RoleOwner); err == nil {
		t.Error("文件夹删除后系列应不存在")
	}
}

func TestSeries_JoinSeries_领下一个集号且幂等(t *testing.T) {
	r, _, next := setup(t)
	svc := canvasapp.New(r, next)
	ctx := context.Background()
	owner := collab.RoleOwner

	a := mustInsert(t, r, next, ws, "甲")
	b := mustInsert(t, r, next, ws, "乙")
	f, err := svc.CreateFolder(ctx, ws, owner, "连续剧")
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.JoinSeries(ctx, ws, a, f.ID, owner); err != nil {
		t.Fatal(err)
	}
	if err := svc.JoinSeries(ctx, ws, a, f.ID, owner); err != nil { // 幂等重放不跳号
		t.Fatal(err)
	}
	if err := svc.JoinSeries(ctx, ws, b, f.ID, owner); err != nil {
		t.Fatal(err)
	}
	s, err := svc.GetSeries(ctx, ws, f.ID, owner)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Episodes) != 2 || s.Episodes[0].EpisodeNo == nil || *s.Episodes[0].EpisodeNo != 1 ||
		s.Episodes[1].EpisodeNo == nil || *s.Episodes[1].EpisodeNo != 2 {
		t.Fatalf("集号应为 1、2：%+v", s.Episodes)
	}
	if err := svc.JoinSeries(ctx, ws, a, 999999, owner); err == nil {
		t.Fatal("不存在的系列应报错")
	}
	if err := svc.JoinSeries(ctx, ws, a, f.ID, collab.RoleViewer); err == nil {
		t.Fatal("只读角色不能加入系列")
	}
}

// fakeSeriesMedia：123 / 124 是本工作区的图片，900 是别的工作区的图片，901 是本工作区的视频。
type fakeSeriesMedia struct{}

func (fakeSeriesMedia) LookupInWorkspace(_ context.Context, _ int64, id int64) (canvasapp.MediaInfo, error) {
	switch id {
	case 123, 124:
		return canvasapp.MediaInfo{WorkspaceID: ws, Kind: "image"}, nil
	case 900:
		return canvasapp.MediaInfo{WorkspaceID: ws + 1, Kind: "image"}, nil
	case 901:
		return canvasapp.MediaInfo{WorkspaceID: ws, Kind: "video"}, nil
	}
	return canvasapp.MediaInfo{}, errors.New("not found")
}
