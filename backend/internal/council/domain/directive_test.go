package domain

import (
	"reflect"
	"testing"
	"time"
)

func TestParseDirective(t *testing.T) {
	text := "第一段\n@会商 轮数=2 模型=ds4 评审=导演\n第二段"
	clean, d := ParseDirective(text)
	if clean != "第一段\n第二段" {
		t.Errorf("指令行应整行去掉：%q", clean)
	}
	want := Directive{Found: true, Rounds: 2, Model: "ds4", Critics: []string{"导演"}}
	if !reflect.DeepEqual(d, want) {
		t.Errorf("got %+v want %+v", d, want)
	}
}

func TestParseDirective_容错(t *testing.T) {
	cases := []struct {
		name, in  string
		wantClean string
		want      Directive
	}{
		{"没有指令", "普通正文\n第二行", "普通正文\n第二行", Directive{}},
		{"全角艾特与全角等号", "＠会商 轮数＝3", "", Directive{Found: true, Rounds: 3}},
		{"冒号分隔", "@会商 轮数：4 模型:abc", "", Directive{Found: true, Rounds: 4, Model: "abc"}},
		{"只写会商不带参数", "@会商", "", Directive{Found: true}},
		{"写错的值忽略", "@会商 轮数=abc 轮数=0 模型=", "", Directive{Found: true}},
		{"不认识的键忽略", "@会商 颜色=红 轮数=2", "", Directive{Found: true, Rounds: 2}},
		{"后面的覆盖前面的", "@会商 轮数=2\n@会商 轮数=4", "", Directive{Found: true, Rounds: 4}},
		{"行首缩进也认", "  \t@会商 轮数=2", "", Directive{Found: true, Rounds: 2}},
		{"正文中间的 @会商 不是指令", "请 @会商 一下", "请 @会商 一下", Directive{}},
		{"全角空格分隔", "@会商　轮数=2　模型=x", "", Directive{Found: true, Rounds: 2, Model: "x"}},
	}
	for _, c := range cases {
		clean, d := ParseDirective(c.in)
		if clean != c.wantClean || !reflect.DeepEqual(d, c.want) {
			t.Errorf("%s：clean=%q d=%+v；要 %q %+v", c.name, clean, d, c.wantClean, c.want)
		}
	}
}

func TestDirective_Apply(t *testing.T) {
	base := NewConfig("m1", 3, "编剧,导演", 2, "enforce")
	got := Directive{Found: true, Rounds: 9, Model: "m2", Critics: []string{"导演"}}.Apply(base)
	if got.Rounds != MaxRounds || got.Model != "m2" || !reflect.DeepEqual(got.Critics, []string{"导演"}) {
		t.Errorf("指令应覆盖并把轮数收进上限：%+v", got)
	}
	if got.MaxParallel != 2 || got.LintMode != "enforce" {
		t.Errorf("指令没写的不该动：%+v", got)
	}
	if same := (Directive{}).Apply(base); !reflect.DeepEqual(same, base) {
		t.Errorf("空指令不改配置：%+v", same)
	}
}

func TestNewConfig_收边界(t *testing.T) {
	c := NewConfig("  ds4 ", 0, "", 0, "乱写")
	if c.Model != "ds4" || c.Rounds != DefaultRounds || c.MaxParallel != DefaultMaxParallel ||
		c.LintMode != LintEnforce || len(c.Critics) != 3 {
		t.Errorf("缺省值不对：%+v", c)
	}
	c = NewConfig("m", 99, "编剧", 99, "WARN")
	if c.Rounds != MaxRounds || c.MaxParallel != MaxMaxParallel || c.LintMode != LintWarn {
		t.Errorf("越界应收进边界：%+v", c)
	}
}

func TestRun_Plan与PlanHash(t *testing.T) {
	now := time.Now()
	run := Run{Input: "输入"}
	if run.Plan() != "输入" {
		t.Error("没有完成的轮次时方案是输入")
	}
	run.Rounds = []Round{
		{Index: 1, PlanIn: "输入", Revision: &Revision{Text: "改一版"}, FinishedAt: &now},
		{Index: 2, PlanIn: "改一版"}, // 没结束：续跑时不算数
	}
	if run.Plan() != "改一版" {
		t.Errorf("方案应取最后一个完整轮次的产出：%q", run.Plan())
	}
	if PlanHash("  a \n") != PlanHash("a") || PlanHash("a") == PlanHash("b") || len(PlanHash("a")) != 12 {
		t.Error("方案哈希要忽略首尾空白、区分内容、长 12 位")
	}
}
