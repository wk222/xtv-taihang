package domain

import (
	"bytes"
	"encoding/json"
	"strings"
	"unicode/utf8"
)

// Spec 是一次生成「到底要什么」的规格与计价算式：批准的人据此看懂这笔钱买的是什么
// （几秒、几条、什么画幅），以及总价是怎么算出来的。
//
// 受理时由服务端算好并存进闸门记录，之后**不重算**：批准的是当时看到的那一版，
// 事后改了单价或模型配置，这张卡上的数字也不会变。
//
// 不变量：`Units × FenPerUnit` 恰好等于同一次受理算出的估价（`EstimateFen`）——
// 两处都用 `EstimateUnits`，不各算各的（封顶、未设单价时除外：未设单价时估价为 0、FenPerUnit 为 0）。
type Spec struct {
	// DurationSec 受理采用的时长（秒）。视频没传时长时是默认值 5（与上游默认一致）；没有时长概念的类型为 0。
	DurationSec int `json:"durationSec"`
	// Count 张数 / 条数 / 次数，至少 1。0 只会出现在旧记录（本字段加入之前受理的）上。
	Count int `json:"count"`
	// PriceUnit 报价的计价单位：per_second / per_image / per_time / per_kchar；没有报价为空。
	PriceUnit string `json:"priceUnit"`
	// Units 计价数量：按秒 = 秒数；按千字 = 千字数（向上取整、至少 1）；其余 = 张数 / 次数。
	Units int64 `json:"units"`
	// FenPerUnit 本次采用的单价（分 / 计价单位）；0 = 没设单价（估价为 0）。
	FenPerUnit int64 `json:"fenPerUnit"`
	// AspectRatio / Resolution / Audio 来自用户参数；参数里没有就缺省，不替上游编一个默认值。
	AspectRatio string `json:"aspectRatio,omitempty"`
	Resolution  string `json:"resolution,omitempty"`
	Audio       *bool  `json:"audio,omitempty"`
}

// SpecInput 是算规格所需的事实（与估价共用同一组输入）。
type SpecInput struct {
	ResultType  string
	PriceUnit   string
	FenPerUnit  int64
	Count       int
	DurationSec int
	PromptRunes int
	Params      json.RawMessage
}

// maxSpecText 画幅 / 清晰度文本的长度上限（码点）。参数是用户填的，卡片上不展示任意长的东西。
const maxSpecText = 32

// BuildSpec 算一次受理的规格。
func BuildSpec(in SpecInput) Spec {
	count := in.Count
	if count < 1 {
		count = 1
	}
	duration := in.DurationSec
	if duration < 0 {
		duration = 0
	}
	// 视频没传时长：上游按默认 5 秒生成，按秒计价也按 5 秒算 —— 卡片上要写出这个 5，而不是写「没有」。
	if duration == 0 && (in.ResultType == "video" || in.PriceUnit == unitPerSecond) {
		duration = defaultDurationSec
	}
	aspect, resolution, audio := paramFacts(in.Params)
	return Spec{
		DurationSec: duration,
		Count:       count,
		PriceUnit:   in.PriceUnit,
		Units:       EstimateUnits(in.PriceUnit, count, in.DurationSec, in.PromptRunes),
		FenPerUnit:  max(in.FenPerUnit, 0),
		AspectRatio: aspect,
		Resolution:  resolution,
		Audio:       audio,
	}
}

// paramFacts 从用户参数里取画幅、清晰度、是否带音频。
// 键名与上游适配器读参数的口径一致（顶层 `aspect_ratio` / `aspectRatio` / `resolution` / `audio`，
// 或前端「尺寸」控件的嵌套 `size.ratio` / `size.clarity` / `size.audio`），顶层优先。
func paramFacts(raw json.RawMessage) (aspect, resolution string, audio *bool) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return "", "", nil
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return "", "", nil
	}
	size, _ := m["size"].(map[string]any) // 为 nil 时下面的取值都得到零值
	aspect = firstText(m["aspect_ratio"], m["aspectRatio"], size["ratio"])
	resolution = firstText(m["resolution"], size["clarity"])
	if b, ok := m["audio"].(bool); ok {
		audio = &b
	} else if b, ok := size["audio"].(bool); ok {
		audio = &b
	}
	return aspect, resolution, audio
}

// firstText 取第一个非空的字符串值（去首尾空白，超长按码点截断）。
func firstText(values ...any) string {
	for _, v := range values {
		s, _ := v.(string)
		if s = strings.TrimSpace(s); s != "" {
			if utf8.RuneCountInString(s) > maxSpecText {
				s = string([]rune(s)[:maxSpecText])
			}
			return s
		}
	}
	return ""
}
