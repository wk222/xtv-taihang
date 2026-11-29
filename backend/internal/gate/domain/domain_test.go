package domain

import (
	"encoding/json"
	"reflect"
	"regexp"
	"testing"
)

func base() HashInput {
	return HashInput{
		ModelCode: "seedance", OperationCode: "text2video",
		Prompt: "太行山下，四只狗 并排坐着",
		Params: json.RawMessage(`{"duration":10,"aspect_ratio":"9:16","seed":42}`),
		Inputs: []InputIdentity{
			{Order: 1, Kind: "reference", Role: "first_frame", Ref: "sum:aaa"},
		},
	}
}

// 哈希是 64 位小写十六进制（列宽 varchar(64)）。
func TestContentHash_形态(t *testing.T) {
	h := ContentHash(base())
	if !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(h) {
		t.Fatalf("哈希形态不对：%q", h)
	}
	if h != ContentHash(base()) {
		t.Fatal("同样的输入必须得到同样的哈希")
	}
}

// I4：不改变语义的差异不改变哈希。
func TestContentHash_非语义差异不影响(t *testing.T) {
	want := ContentHash(base())
	cases := map[string]func(in *HashInput){
		"提示词两端与中间的空白、换行、全角空格": func(in *HashInput) { in.Prompt = "  太行山下，四只狗\n\n　并排坐着 \t" },
		"参数键顺序": func(in *HashInput) { in.Params = json.RawMessage(`{"seed":42,"aspect_ratio":"9:16","duration":10}`) },
		"空值参数": func(in *HashInput) {
			in.Params = json.RawMessage(`{"duration":10,"aspect_ratio":"9:16","seed":42,"camera":"","tags":[],"x":null,"y":{}}`)
		},
		"私有键与易变键": func(in *HashInput) {
			in.Params = json.RawMessage(`{"duration":10,"aspect_ratio":"9:16","seed":42,"_snapshot":{"a":1},"requestId":"r-1","timestamp":1}`)
		},
		"prompt 参数已在有效提示词里": func(in *HashInput) {
			in.Params = json.RawMessage(`{"prompt":"太行山下，四只狗 并排坐着","duration":10,"aspect_ratio":"9:16","seed":42}`)
		},
		"同一张图换了媒体 ID": func(in *HashInput) {
			in.Inputs = []InputIdentity{{Order: 1, Kind: "reference", Role: "first_frame", Ref: "sum:aaa"}}
		},
		"张数 0 与 1 等价": func(in *HashInput) { in.Count = 1 },
	}
	for name, mutate := range cases {
		in := base()
		mutate(&in)
		if got := ContentHash(in); got != want {
			t.Errorf("%s：不应改变哈希", name)
		}
	}
}

// I4：改变语义的差异一定改变哈希。
func TestContentHash_语义差异必须改变(t *testing.T) {
	want := ContentHash(base())
	cases := map[string]func(in *HashInput){
		"提示词改一个字": func(in *HashInput) { in.Prompt = "太行山下，四只狗并排坐着。" },
		"换参考图": func(in *HashInput) {
			in.Inputs = []InputIdentity{{Order: 1, Kind: "reference", Role: "first_frame", Ref: "sum:bbb"}}
		},
		"参考图角色": func(in *HashInput) { in.Inputs[0].Role = "last_frame" },
		"多一张参考图": func(in *HashInput) {
			in.Inputs = append(in.Inputs, InputIdentity{Order: 2, Kind: "reference", Ref: "sum:ccc"})
		},
		"时长":   func(in *HashInput) { in.Params = json.RawMessage(`{"duration":5,"aspect_ratio":"9:16","seed":42}`) },
		"画幅":   func(in *HashInput) { in.Params = json.RawMessage(`{"duration":10,"aspect_ratio":"16:9","seed":42}`) },
		"随机种子": func(in *HashInput) { in.Params = json.RawMessage(`{"duration":10,"aspect_ratio":"9:16","seed":43}`) },
		"模型":   func(in *HashInput) { in.ModelCode = "kling" },
		"操作":   func(in *HashInput) { in.OperationCode = "img2video" },
		"零值是有意义的": func(in *HashInput) {
			in.Params = json.RawMessage(`{"duration":10,"aspect_ratio":"9:16","seed":0}`)
		},
		"false 是有意义的": func(in *HashInput) {
			in.Params = json.RawMessage(`{"duration":10,"aspect_ratio":"9:16","seed":42,"audio":false}`)
		},
		"区间":       func(in *HashInput) { in.Inputs[0].RangeMs = []int{0, 3000} },
		"受理单独收的时长": func(in *HashInput) { in.DurationSec = 10 },
		"张数":       func(in *HashInput) { in.Count = 4 },
	}
	for name, mutate := range cases {
		in := base()
		mutate(&in)
		if got := ContentHash(in); got == want {
			t.Errorf("%s：必须改变哈希", name)
		}
	}
}

// 输入顺序有意义（首尾帧、参考图锚定顺序），但 Order 的绝对值没有。
func TestContentHash_输入顺序(t *testing.T) {
	a := InputIdentity{Order: 1, Kind: "reference", Ref: "sum:a"}
	b := InputIdentity{Order: 2, Kind: "reference", Ref: "sum:b"}
	h1 := ContentHash(HashInput{ModelCode: "m", Inputs: []InputIdentity{a, b}})
	// 切片里的先后不重要，按 Order 排。
	h2 := ContentHash(HashInput{ModelCode: "m", Inputs: []InputIdentity{b, a}})
	if h1 != h2 {
		t.Error("同样的 Order 排布，切片先后不应影响哈希")
	}
	// 交换两张图的 Order = 交换了顺序，必须变。
	a2, b2 := a, b
	a2.Order, b2.Order = 2, 1
	if h3 := ContentHash(HashInput{ModelCode: "m", Inputs: []InputIdentity{a2, b2}}); h3 == h1 {
		t.Error("交换两张参考图的顺序必须改变哈希")
	}
}

// 分隔符：相邻字段拼起来相同但切分不同，不能撞。
func TestContentHash_字段边界(t *testing.T) {
	h1 := ContentHash(HashInput{ModelCode: "ab", OperationCode: "c"})
	h2 := ContentHash(HashInput{ModelCode: "a", OperationCode: "bc"})
	if h1 == h2 {
		t.Error("字段边界必须参与哈希")
	}
}

// 解不开的参数不 panic，并且同样的字节得到同样的结果。
func TestCanonicalParams_坏JSON(t *testing.T) {
	if got := CanonicalParams(json.RawMessage(`{bad`)); got != "{bad" {
		t.Errorf("坏 JSON 应退化为归一化文本，实际 %q", got)
	}
	if got := CanonicalParams(nil); got != "" {
		t.Errorf("空参数应为空串，实际 %q", got)
	}
	if got := CanonicalParams(json.RawMessage(`{"a":"","b":null}`)); got != "" {
		t.Errorf("全是空值应等价于没有参数，实际 %q", got)
	}
}

func TestEffectivePrompt(t *testing.T) {
	inputs := ParseInputs(json.RawMessage(`[
		{"kind":"reference","order":3,"mediaId":9},
		{"kind":"text","order":2,"text":"  第二段  "},
		{"kind":"text","order":1,"text":"第一段"}]`))
	got := EffectivePrompt(inputs, json.RawMessage(`{"prompt":" 自己的词 "}`), " 素材词 ")
	if want := "第一段\n第二段\n自己的词\n素材词"; got != want {
		t.Errorf("拼接顺序应为 上游文本(按连线顺序)→自身 prompt→素材词，得到 %q", got)
	}
	if got := EffectivePrompt(nil, nil, ""); got != "" {
		t.Errorf("什么都没有应为空串，实际 %q", got)
	}
}

func TestIdentities与MediaIDs(t *testing.T) {
	inputs := ParseInputs(json.RawMessage(`[
		{"kind":"text","order":1,"text":"文字不重复算"},
		{"kind":"reference","order":2,"mediaId":7,"role":"first_frame"},
		{"kind":"reference","order":3,"mediaId":8},
		{"kind":"voice","order":4,"voiceCode":"v1"},
		{"kind":"generation","order":5,"generationId":99,"text":"上游文本产出"}]`))
	ids := Identities(inputs, map[int64]string{7: "sumA"})
	var refs []string
	for _, x := range ids {
		refs = append(refs, x.Ref)
	}
	want := []string{"sum:sumA", "media:8", "voice:v1"}
	if len(refs) != 4 || !reflect.DeepEqual(refs[:3], want) || refs[3][:4] != "txt:" {
		t.Errorf("内容身份不对：%v", refs)
	}
	if got := MediaIDs(inputs); !reflect.DeepEqual(got, []int64{7, 8}) {
		t.Errorf("媒体 ID 应去重升序，实际 %v", got)
	}
}

func TestBrief把ID转成字符串(t *testing.T) {
	b := Brief(ParseInputs(json.RawMessage(`[{"kind":"reference","order":1,"mediaId":9007199254740993}]`)))
	if len(b) != 1 || b[0].MediaID != "9007199254740993" {
		t.Errorf("ID 必须是字符串（防 JS 精度丢失），实际 %+v", b)
	}
}
