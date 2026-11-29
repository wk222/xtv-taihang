package domain

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// 黄金样本：testdata/lint_cases.json 是输入（手写边界用例 + 固定种子的随机拼接），
// testdata/lint_golden.json 是 kennel-studio 里**原版 Python prompt_lint.lint_prompt** 对同一批输入的输出。
// Go 移植版必须逐条一致（命中的规则、顺序、提示语一字不差）。
//
// 重新生成（只在改规则、改样本时；Go 测试与部署都不依赖 Python）：
//
//	pwsh taihang/scripts/golden/gen_lint_cases.ps1   # 写 lint_cases.json
//	python taihang/scripts/golden/gen_lint_golden.py # 用原版实现写 lint_golden.json
func TestLint_黄金样本与原版Python逐条一致(t *testing.T) {
	var cases []struct{ Name, Text string }
	var golden []struct {
		Name string
		Hits [][2]string
	}
	readJSON(t, "testdata/lint_cases.json", &cases)
	readJSON(t, "testdata/lint_golden.json", &golden)
	if len(cases) != len(golden) || len(cases) < 400 {
		t.Fatalf("样本数对不上或太少：cases=%d golden=%d", len(cases), len(golden))
	}
	withHits, without := 0, 0
	for i, c := range cases {
		if golden[i].Name != c.Name {
			t.Fatalf("第 %d 条名字对不上：%q vs %q（样本与答案不是同一批？）", i, c.Name, golden[i].Name)
		}
		got := Lint(c.Text)
		want := golden[i].Hits
		if len(got) != len(want) {
			t.Errorf("%s：命中条数 got %d want %d\n  got  %v\n  want %v", c.Name, len(got), len(want), got, want)
			continue
		}
		for j := range got {
			if got[j].Code != want[j][0] || got[j].Detail != want[j][1] {
				t.Errorf("%s 第 %d 条不一致：\n  got  [%s] %s\n  want [%s] %s",
					c.Name, j, got[j].Code, got[j].Detail, want[j][0], want[j][1])
			}
		}
		if len(want) > 0 {
			withHits++
		} else {
			without++
		}
	}
	// 样本两头都要有：全是命中的样本测不出"误报"。
	if without < 10 || withHits < 100 {
		t.Errorf("样本分布失衡：无命中 %d 条、有命中 %d 条", without, withHits)
	}
}

func readJSON(t *testing.T, path string, v any) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, v); err != nil {
		t.Fatalf("%s 解析失败：%v", path, err)
	}
}

func codesOf(hits []Hit) []string {
	out := make([]string, 0, len(hits))
	for _, h := range hits {
		out = append(out, h.Code)
	}
	return out
}

func TestLint_好提示词没有命中(t *testing.T) {
	text := "无字幕、无文字、无水印，画面干净。镜头一：低机位，四脚着地的老陆站在台阶下，缓慢推近。" +
		"旁白音色低沉，说话者嘴巴持续明显开合对口型。结尾定格在牌匾特写。无字幕。"
	if hits := Lint(text); len(hits) != 0 {
		t.Fatalf("好提示词不该有命中：%v", hits)
	}
}

func TestLint_空文本不检查(t *testing.T) {
	for _, s := range []string{"", "   ", "\n\t", "\u3000\u00a0"} {
		if hits := Lint(s); len(hits) != 0 {
			t.Errorf("%q 不该有命中：%v", s, hits)
		}
	}
}

func TestLint_各条规则单独命中(t *testing.T) {
	cases := []struct {
		name, text string
		want       []string
	}{
		{"引号台词", "无字幕。他说「你好吗」。无字幕", []string{"dialogue_in_quotes"}},
		{"只有开头没有结尾", "不要字幕。" + strings.Repeat("狗", 300), []string{"no_subtitle_rule_missing"}},
		{"悬空肯定语气", "无字幕。狗探头。无字幕", []string{"hang_pose_risk"}},
		{"悬空被否定", "无字幕。不要探头。无字幕", nil},
		{"用了音频没写口型", "无字幕。参考音频1。无字幕", []string{"lipsync_not_demanded"}},
		{"用了音频写了口型", "无字幕。参考音频1，嘴巴持续开合。无字幕", nil},
		{"全角数字也算音频编号", "无字幕。音频１。无字幕", []string{"lipsync_not_demanded"}},
	}
	for _, c := range cases {
		got := codesOf(Lint(c.text))
		if strings.Join(got, ",") != strings.Join(c.want, ",") {
			t.Errorf("%s：got %v want %v", c.name, got, c.want)
		}
	}
}

func TestLint_按码点计数而不是按字节或UTF16(t *testing.T) {
	// 219 个 emoji（每个 4 字节、2 个 UTF-16 单元）+「无字幕」：开头 220 个码点里只有「无」，字幕声明落在窗外 → 开头缺；
	// 结尾窗口（160 个码点）里有 → 结尾不缺。按字节或 UTF-16 切会得到相反的结论。
	text := strings.Repeat("😀", 219) + "无字幕"
	hits := Lint(text)
	var head, tail int
	for _, h := range hits {
		if h.Code == "no_subtitle_rule_missing" {
			if strings.HasPrefix(h.Detail, "开头") {
				head++
			}
			if strings.HasPrefix(h.Detail, "结尾") {
				tail++
			}
		}
	}
	if head != 1 || tail != 0 {
		t.Fatalf("开头缺应为 1、结尾缺应为 0，实际 %d / %d：%v", head, tail, hits)
	}
}

func TestBuildReport_按严重度分流(t *testing.T) {
	hits := []Hit{{"a", "甲"}, {"b", "乙"}}
	enforce := BuildReport(hits, "enforce")
	if len(enforce.Errors) != 2 || len(enforce.Warnings) != 0 || enforce.OK() {
		t.Fatalf("enforce 应全是错误：%+v", enforce)
	}
	warn := BuildReport(hits, "warn")
	if len(warn.Errors) != 0 || len(warn.Warnings) != 2 || !warn.OK() {
		t.Fatalf("warn 应全是警告且不拦：%+v", warn)
	}
	off := LintPlan("狗探头", "off")
	if len(off.Errors) != 0 || len(off.Warnings) != 0 {
		t.Fatalf("off 不该有任何结果：%+v", off)
	}
	// 不认识的模式按最严处理：宁可拦、不可漏。
	if r := BuildReport(hits, "乱写"); len(r.Errors) != 2 {
		t.Fatalf("未知模式应按 enforce：%+v", r)
	}
	// 空报告也要是空数组而不是 nil：前端与闸门记录都按数组读。
	empty := BuildReport(nil, "enforce")
	b, _ := json.Marshal(empty)
	if string(b) != `{"errors":[],"warnings":[]}` {
		t.Fatalf("空报告的 JSON 形状不对：%s", b)
	}
}
