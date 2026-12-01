package domain

import (
	"encoding/json"
	"testing"
)

func TestFitFramesBatchWrapsMembers(t *testing.T) {
	canvas := json.RawMessage(`{"nodes":[{"id":"doc1","type":"document","position":{"x":100,"y":100},"size":{"w":300,"h":200}}],"edges":[]}`)
	ops := []Op{
		{Kind: OpAddNode, Ref: "ref:a", Node: json.RawMessage(`{"type":"text"}`), Position: &Point{X: 500, Y: 400}},
		{Kind: OpAddNode, Ref: "ref:b", Node: json.RawMessage(`{"type":"text"}`), Position: &Point{X: 1000, Y: 700}},
		{Kind: OpAddFrame, Ref: "ref:f", Frame: json.RawMessage(`{"title":"流程","members":["doc1","ref:a","ref:b"]}`)},
	}
	out := FitFramesBatch(canvas, ops)
	f := out[2]
	if f.Position == nil {
		t.Fatal("画框应被设置位置")
	}
	if f.Position.X != 100-framePad || f.Position.Y != 100-frameTopPad {
		t.Fatalf("画框左上角应在成员包围盒外扩处，实际 %+v", *f.Position)
	}
	var fr struct {
		Size struct{ W, H float64 } `json:"size"`
	}
	if err := json.Unmarshal(f.Frame, &fr); err != nil {
		t.Fatal(err)
	}
	// 右边界：ref:b 右缘 1000+330；下边界：ref:b 底 700+230
	wantW := (1000.0 + 330) - 100 + 2*framePad
	wantH := (700.0 + 230) - 100 + frameTopPad + framePad
	if fr.Size.W != wantW || fr.Size.H != wantH {
		t.Fatalf("尺寸应为 %vx%v，实际 %vx%v", wantW, wantH, fr.Size.W, fr.Size.H)
	}
	// 原操作切片不被改写
	if ops[2].Position != nil {
		t.Fatal("不应修改入参")
	}
}

func TestFitFramesBatchNoResolvableMembersKeepsFrame(t *testing.T) {
	ops := []Op{{Kind: OpAddFrame, Frame: json.RawMessage(`{"title":"空","members":["nope"]}`)}}
	out := FitFramesBatch(nil, ops)
	if out[0].Position != nil {
		t.Fatal("没有可解析成员时不应改动画框")
	}
}
