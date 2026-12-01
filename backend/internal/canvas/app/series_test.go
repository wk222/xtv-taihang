package app

import (
	"strings"
	"testing"

	"github.com/li904338203/xtv/backend/internal/canvas/repo"
)

func TestSeriesContextText_角色逐字列出且提示复用(t *testing.T) {
	no := 2
	got := SeriesContextText(repo.ProjectSeries{
		Series: repo.Series{Name: "太行犬", Logline: "四条狗的一天", Memory: "全片无人，写实",
			Bible: "第1集 开口",
			Characters: []repo.SeriesCharacter{
				{Name: "黑狗", Appearance: "黑色短毛太行犬，耳尖直立", Voice: "低沉", RefMediaIDs: []string{"1", "2"}},
				{Name: "花狗"},
			}},
		EpisodeNo: &no,
	})
	for _, want := range []string{"《太行犬》的第 2 集", "一句话梗概：四条狗的一天", "黑狗：黑色短毛太行犬，耳尖直立",
		"音色：低沉", "参考图 2 张，mediaId：1、2", "referenceId", "花狗：（还没有写固定外观）", "逐字写进每一镜", "全片无人，写实",
		"第1集 开口", "series_update"} {
		if !strings.Contains(got, want) {
			t.Errorf("系列设定里应有 %q，实际：\n%s", want, got)
		}
	}
}

func TestSeriesContextText_圣经过长被截断(t *testing.T) {
	long := strings.Repeat("字", seriesBibleInContext+500)
	got := SeriesContextText(repo.ProjectSeries{Series: repo.Series{Name: "长篇", Bible: long}})
	if strings.Count(got, "字") != seriesBibleInContext || !strings.Contains(got, "圣经过长") {
		t.Errorf("圣经应截到 %d 字并说明，实际含 %d 个字", seriesBibleInContext, strings.Count(got, "字"))
	}
}

func TestMergeCharacters_同名只覆盖非空字段(t *testing.T) {
	cur := []repo.SeriesCharacter{
		{ID: 7, Name: "黑狗", Appearance: "旧外观", Voice: "低沉", RefMediaIDs: []string{"9"}},
		{ID: 8, Name: "黄狗", Appearance: "黄色"},
	}
	got := mergeCharacters(cur, []repo.SeriesCharacter{
		{Name: "黑狗", Appearance: "新外观"},
		{Name: "白狗", Appearance: "白色"},
	})
	if len(got) != 3 {
		t.Fatalf("应有 3 个角色（改 1、增 1、保留 1），实际 %d", len(got))
	}
	if got[0].Appearance != "新外观" || got[0].Voice != "低沉" || got[0].ID != 7 || len(got[0].RefMediaIDs) != 1 {
		t.Errorf("同名角色应只覆盖给了值的字段并保留 ID / 参考图：%+v", got[0])
	}
	if got[1].Name != "黄狗" || got[2].Name != "白狗" {
		t.Errorf("没提到的角色保持原样、新角色追加在后：%+v", got)
	}
}
