package domain

import (
	"encoding/json"
	"testing"
)

func TestAutoPlaceBatch_无坐标与重叠节点自动拓扑分列不重叠(t *testing.T) {
	ops := []Op{
		{Kind: OpAddNode, Ref: "ref:t1", Node: json.RawMessage(`{"type":"text","title":"评审1"}`)},
		{Kind: OpAddNode, Ref: "ref:v1", Node: json.RawMessage(`{"type":"video","title":"镜头1"}`)},
		{Kind: OpAddNode, Ref: "ref:t2", Node: json.RawMessage(`{"type":"text","title":"评审2"}`)},
		{Kind: OpAddNode, Ref: "ref:v2", Node: json.RawMessage(`{"type":"video","title":"镜头2"}`)},
		{Kind: OpAddEdge, Edge: json.RawMessage(`{"source":"ref:t1","target":"ref:v1"}`)},
		{Kind: OpAddEdge, Edge: json.RawMessage(`{"source":"ref:t2","target":"ref:v2"}`)},
	}

	placed := AutoPlaceBatch(nil, ops)
	a, err := Apply(nil, placed, Actor{Kind: ActorAgent, SessionID: 1}, counter("a_l"))
	if err != nil {
		t.Fatal(err)
	}

	boxes, byID := existingLayoutBoxes(a.Doc)
	if len(boxes) != 4 {
		t.Fatalf("期望 4 个节点，得到 %d", len(boxes))
	}
	for i := 0; i < len(boxes); i++ {
		for j := i + 1; j < len(boxes); j++ {
			if boxesOverlap(boxes[i], boxes[j], 10) {
				t.Fatalf("节点 %d (%+v) 与 %d (%+v) 重叠", i, boxes[i], j, boxes[j])
			}
		}
	}
	// 上游文本节点应在下游视频节点左侧。
	t1, v1 := byID["a_l1"], byID["a_l2"]
	if t1.x+t1.w >= v1.x {
		t.Fatalf("期望文本节点在视频节点左侧：t1=%+v, v1=%+v", t1, v1)
	}
}

func TestAutoPlaceBatch_全部传重叠零坐标时自动错开(t *testing.T) {
	existing := json.RawMessage(`{"nodes":[{"id":"n1","type":"image","title":"已有","position":{"x":0,"y":0},"size":{"w":330,"h":180},"params":{}}]}`)
	ops := []Op{
		{Kind: OpAddNode, Ref: "ref:a", Node: json.RawMessage(`{"type":"image","title":"A"}`), Position: &Point{X: 0, Y: 0}},
		{Kind: OpAddNode, Ref: "ref:b", Node: json.RawMessage(`{"type":"image","title":"B"}`), Position: &Point{X: 0, Y: 0}},
	}
	placed := AutoPlaceBatch(existing, ops)
	a, err := Apply(existing, placed, Actor{Kind: ActorMCP, GrantID: 1}, counter("a_m"))
	if err != nil {
		t.Fatal(err)
	}
	boxes, _ := existingLayoutBoxes(a.Doc)
	for i := 0; i < len(boxes); i++ {
		for j := i + 1; j < len(boxes); j++ {
			if boxesOverlap(boxes[i], boxes[j], 10) {
				t.Fatalf("节点 %d (%+v) 与 %d (%+v) 仍重叠", i, boxes[i], j, boxes[j])
			}
		}
	}
}

func TestAutoPlaceBatch_保留不冲突的显式坐标(t *testing.T) {
	ops := []Op{
		{Kind: OpAddNode, Node: json.RawMessage(`{"type":"text","title":"A"}`), Position: &Point{X: 120, Y: 200}},
		{Kind: OpAddNode, Node: json.RawMessage(`{"type":"video","title":"B"}`), Position: &Point{X: 700, Y: 200}},
	}
	placed := AutoPlaceBatch(nil, ops)
	if placed[0].Position.X != 120 || placed[0].Position.Y != 200 {
		t.Fatalf("非冲突显式坐标被改写：%+v", placed[0].Position)
	}
	if placed[1].Position.X != 700 || placed[1].Position.Y != 200 {
		t.Fatalf("非冲突显式坐标被改写：%+v", placed[1].Position)
	}
}

func TestAutoPlaceBatch_竖屏视频节点预留真实渲染高度防重叠(t *testing.T) {
	ops := []Op{
		{Kind: OpAddNode, Ref: "ref:v1", Node: json.RawMessage(`{"type":"video","title":"竖屏1","params":{"aspect_ratio":"9:16"}}`)},
		{Kind: OpAddNode, Ref: "ref:v2", Node: json.RawMessage(`{"type":"video","title":"竖屏2","params":{"aspect_ratio":"9:16"}}`)},
	}
	placed := AutoPlaceBatch(nil, ops)
	if placed[1].Position.Y-placed[0].Position.Y < 580 {
		t.Fatalf("竖屏 9:16 节点纵向间距不足，生成出图后仍会重叠：y0=%.0f y1=%.0f", placed[0].Position.Y, placed[1].Position.Y)
	}
}
