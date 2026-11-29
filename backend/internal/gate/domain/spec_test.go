package domain

import (
	"encoding/json"
	"strings"
	"testing"
)

func params(s string) json.RawMessage { return json.RawMessage(s) }

// 规格里的计价数量与时长：按什么单位计价、没传时长怎么办，直接决定卡片上写几秒。
func TestBuildSpec_时长与计价数量(t *testing.T) {
	cases := []struct {
		name         string
		in           SpecInput
		wantDuration int
		wantCount    int
		wantUnits    int64
	}{
		{"视频按秒 10 秒", SpecInput{ResultType: "video", PriceUnit: "per_second", FenPerUnit: 6, Count: 1, DurationSec: 10}, 10, 1, 10},
		{"按秒不乘条数", SpecInput{ResultType: "video", PriceUnit: "per_second", FenPerUnit: 6, Count: 3, DurationSec: 10}, 10, 3, 10},
		{"视频没传时长按默认 5 秒", SpecInput{ResultType: "video", PriceUnit: "per_second", FenPerUnit: 6, Count: 1}, 5, 1, 5},
		{"视频按次计价没传时长也写默认 5 秒", SpecInput{ResultType: "video", PriceUnit: "per_time", FenPerUnit: 100, Count: 1}, 5, 1, 1},
		{"视频按次计价传了时长", SpecInput{ResultType: "video", PriceUnit: "per_time", FenPerUnit: 100, Count: 1, DurationSec: 8}, 8, 1, 1},
		{"非视频按秒计价没传时长也写默认 5 秒（与算式里的 5 一致）", SpecInput{ResultType: "audio", PriceUnit: "per_second", FenPerUnit: 3, Count: 1}, 5, 1, 5},
		{"图片按张乘张数", SpecInput{ResultType: "image", PriceUnit: "per_image", FenPerUnit: 20, Count: 4}, 0, 4, 4},
		{"图片没有时长概念", SpecInput{ResultType: "image", PriceUnit: "per_image", FenPerUnit: 20, Count: 1, DurationSec: 0}, 0, 1, 1},
		{"条数为 0 当 1", SpecInput{ResultType: "image", PriceUnit: "per_image", FenPerUnit: 20, Count: 0}, 0, 1, 1},
		{"条数为负当 1", SpecInput{ResultType: "image", PriceUnit: "per_image", FenPerUnit: 20, Count: -3}, 0, 1, 1},
		{"负时长按没传算", SpecInput{ResultType: "video", PriceUnit: "per_second", FenPerUnit: 6, Count: 1, DurationSec: -2}, 5, 1, 5},
		{"按千字向上取整", SpecInput{ResultType: "text", PriceUnit: "per_kchar", FenPerUnit: 10, Count: 1, PromptRunes: 2001}, 0, 1, 3},
		{"按千字至少 1", SpecInput{ResultType: "text", PriceUnit: "per_kchar", FenPerUnit: 10, Count: 1}, 0, 1, 1},
		{"没设单价也算数量", SpecInput{ResultType: "video", PriceUnit: "per_second", FenPerUnit: 0, Count: 1, DurationSec: 10}, 10, 1, 10},
	}
	for _, c := range cases {
		got := BuildSpec(c.in)
		if got.DurationSec != c.wantDuration || got.Count != c.wantCount || got.Units != c.wantUnits {
			t.Errorf("%s：期望 时长 %d / 条数 %d / 数量 %d，实际 %+v", c.name, c.wantDuration, c.wantCount, c.wantUnits, got)
		}
		if got.PriceUnit != c.in.PriceUnit {
			t.Errorf("%s：计价单位应原样带出 %q，实际 %q", c.name, c.in.PriceUnit, got.PriceUnit)
		}
	}
}

// 没设单价（0 或负数）：FenPerUnit 一律是 0，卡片据此不写算式，只提示「未设单价」。
func TestBuildSpec_单价不会是负数(t *testing.T) {
	for _, per := range []int64{0, -1, -1 << 40} {
		if got := BuildSpec(SpecInput{PriceUnit: "per_second", FenPerUnit: per, Count: 1}); got.FenPerUnit != 0 {
			t.Errorf("单价 %d：应记为 0，实际 %d", per, got.FenPerUnit)
		}
	}
	if got := BuildSpec(SpecInput{PriceUnit: "per_second", FenPerUnit: 35, Count: 1}); got.FenPerUnit != 35 {
		t.Errorf("正常单价应原样记录，实际 %d", got.FenPerUnit)
	}
}

// 卡片上的算式「数量 × 单价」必须等于总价 —— 两处都从 EstimateUnits 来，这里把全部计价单位 × 各种输入排一遍。
// 不能只测几个手挑的点：一个单位漏了分支，卡片会写出和总价对不上的算式，批准的人反而更糊涂。
func TestBuildSpec_算式与估价一致(t *testing.T) {
	units := []string{"per_second", "per_image", "per_time", "per_kchar", ""}
	prices := []int64{0, 1, 6, 35, 100, 99999}
	counts := []int{-1, 0, 1, 2, 7}
	durations := []int{-3, 0, 1, 5, 10, 60}
	runes := []int{0, 1, 999, 1000, 1001, 5000}
	checked := 0
	for _, unit := range units {
		for _, per := range prices {
			for _, count := range counts {
				for _, dur := range durations {
					for _, r := range runes {
						spec := BuildSpec(SpecInput{ResultType: "video", PriceUnit: unit, FenPerUnit: per, Count: count, DurationSec: dur, PromptRunes: r})
						est := EstimateFen(unit, per, count, dur, r)
						want := spec.Units * spec.FenPerUnit
						if per <= 0 {
							want = 0 // 没设单价：估价为 0，算式不成立（卡片不写算式）
						}
						if est != want {
							t.Fatalf("单位 %q 单价 %d 条数 %d 时长 %d 字数 %d：估价 %d ≠ 数量 %d × 单价 %d",
								unit, per, count, dur, r, est, spec.Units, spec.FenPerUnit)
						}
						checked++
					}
				}
			}
		}
	}
	if checked < 5000 {
		t.Fatalf("组合数异常（%d），测试没有真的排满", checked)
	}
}

// 封顶：数量 × 单价会溢出时估价封顶，算式不再成立 —— 要让卡片能识别出来（数量 × 单价 ≠ 估价）而不是写出一个假算式。
func TestBuildSpec_封顶时算式不成立(t *testing.T) {
	in := SpecInput{ResultType: "video", PriceUnit: "per_second", FenPerUnit: 1 << 50, Count: 1, DurationSec: 1 << 30}
	spec := BuildSpec(in)
	est := EstimateFen(in.PriceUnit, in.FenPerUnit, in.Count, in.DurationSec, 0)
	if est != maxFen {
		t.Fatalf("应封顶为 %d，实际 %d", maxFen, est)
	}
	// 用除法判断「乘积超过封顶值」，不靠 int64 乘法（会回绕，回绕的结果碰巧是什么都不能当证据）。
	if spec.Units <= maxFen/spec.FenPerUnit {
		t.Fatalf("数量 %d × 单价 %d 没超过封顶值，这个用例没有构成封顶", spec.Units, spec.FenPerUnit)
	}
}

// 画幅 / 清晰度 / 音频取自用户参数：键名与上游适配器的口径一致，顶层优先于嵌套的 size.*。
func TestBuildSpec_参数里的画幅清晰度音频(t *testing.T) {
	yes, no := true, false
	cases := []struct {
		name       string
		raw        json.RawMessage
		wantAspect string
		wantRes    string
		wantAudio  *bool
	}{
		{"没有参数", nil, "", "", nil},
		{"空对象", params(`{}`), "", "", nil},
		{"空白参数", params(`   `), "", "", nil},
		{"不是 JSON", params(`not json`), "", "", nil},
		{"不是对象", params(`[1,2]`), "", "", nil},
		{"下划线键", params(`{"aspect_ratio":"9:16","resolution":"720p","audio":true}`), "9:16", "720p", &yes},
		{"驼峰画幅键", params(`{"aspectRatio":"16:9"}`), "16:9", "", nil},
		{"size 嵌套", params(`{"size":{"ratio":"1:1","clarity":"1080p","audio":false}}`), "1:1", "1080p", &no},
		{"顶层优先于嵌套", params(`{"aspect_ratio":"9:16","size":{"ratio":"1:1","clarity":"480p"},"resolution":"720p"}`), "9:16", "720p", nil},
		{"下划线键优先于驼峰键", params(`{"aspect_ratio":"9:16","aspectRatio":"16:9"}`), "9:16", "", nil},
		{"空串回退到下一个来源", params(`{"aspect_ratio":"  ","aspectRatio":"3:4"}`), "3:4", "", nil},
		{"首尾空白去掉", params(`{"aspect_ratio":"  9:16 "}`), "9:16", "", nil},
		{"类型不对的忽略", params(`{"aspect_ratio":916,"resolution":["720p"],"audio":"yes"}`), "", "", nil},
		{"size 不是对象", params(`{"size":"big"}`), "", "", nil},
		{"audio=false 也要记下", params(`{"audio":false}`), "", "", &no},
		{"顶层 audio 优先", params(`{"audio":true,"size":{"audio":false}}`), "", "", &yes},
		{"别的参数不进规格", params(`{"prompt":"x","seed":7}`), "", "", nil},
	}
	for _, c := range cases {
		got := BuildSpec(SpecInput{ResultType: "video", PriceUnit: "per_second", FenPerUnit: 1, Count: 1, DurationSec: 5, Params: c.raw})
		if got.AspectRatio != c.wantAspect || got.Resolution != c.wantRes {
			t.Errorf("%s：期望 画幅 %q / 清晰度 %q，实际 %q / %q", c.name, c.wantAspect, c.wantRes, got.AspectRatio, got.Resolution)
		}
		if !sameBool(got.Audio, c.wantAudio) {
			t.Errorf("%s：音频期望 %s，实际 %s", c.name, showBool(c.wantAudio), showBool(got.Audio))
		}
	}
}

func TestBuildSpec_参数文本超长按码点截断(t *testing.T) {
	long := strings.Repeat("宽", maxSpecText+10)
	got := BuildSpec(SpecInput{Params: params(`{"aspect_ratio":"` + long + `"}`)})
	if n := len([]rune(got.AspectRatio)); n != maxSpecText {
		t.Fatalf("应截到 %d 个字，实际 %d", maxSpecText, n)
	}
	// 截在字边界上：结果仍是合法 UTF-8，不会出现半个汉字。
	if strings.ToValidUTF8(got.AspectRatio, "�") != got.AspectRatio {
		t.Fatal("截断后不是合法 UTF-8")
	}
}

// 序列化口径：可选项没有就不出现（卡片据此判断「参数里没写」），必有项总是出现（含 0）。
func TestSpec_JSON口径(t *testing.T) {
	b, err := json.Marshal(BuildSpec(SpecInput{ResultType: "image", PriceUnit: "per_image", FenPerUnit: 20, Count: 2}))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"durationSec", "count", "priceUnit", "units", "fenPerUnit"} {
		if _, ok := m[k]; !ok {
			t.Errorf("必有项 %s 缺失：%s", k, b)
		}
	}
	for _, k := range []string{"aspectRatio", "resolution", "audio"} {
		if _, ok := m[k]; ok {
			t.Errorf("参数里没有的可选项 %s 不该出现：%s", k, b)
		}
	}
	// 存进库再读回来是同一份（受理时存、详情时读）。
	var back Spec
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	if back.Count != 2 || back.Units != 2 || back.FenPerUnit != 20 || back.PriceUnit != "per_image" {
		t.Errorf("往返后不一致：%+v", back)
	}
}

func sameBool(a, b *bool) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

func showBool(p *bool) string {
	if p == nil {
		return "未设置"
	}
	if *p {
		return "true"
	}
	return "false"
}
