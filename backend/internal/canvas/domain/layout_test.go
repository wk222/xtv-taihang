package domain

import (
	"encoding/json"
	"math"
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
	// 契约是包围盒不重叠（纵向或横向分开都算），不是必须竖排：
	// 行优先落位后两个节点可能同排，此时横向间距天然满足不重叠。
	params := map[string]any{"aspect_ratio": "9:16"}
	dw, dh := DefaultNodeSize("video", params)
	h := math.Max(float64(dh), estimatedRenderedHeight("video", params))
	dx := math.Abs(placed[1].Position.X - placed[0].Position.X)
	dy := math.Abs(placed[1].Position.Y - placed[0].Position.Y)
	if dx < float64(dw) && dy < h {
		t.Fatalf("竖屏 9:16 节点生成出图后会重叠：dx=%.0f dy=%.0f（宽 %.0f 高 %.0f）", dx, dy, float64(dw), h)
	}
}

func TestAutoPlaceBatch_无边节点行优先排开不竖成一列(t *testing.T) {
	// 逐条生成/批建无连线节点是画布主流场景：旧兜底全部开新行，视觉上竖成一字长蛇。
	ops := []Op{
		{Kind: OpAddNode, Ref: "ref:a", Node: json.RawMessage(`{"type":"video","title":"A"}`)},
		{Kind: OpAddNode, Ref: "ref:b", Node: json.RawMessage(`{"type":"video","title":"B"}`)},
		{Kind: OpAddNode, Ref: "ref:c", Node: json.RawMessage(`{"type":"video","title":"C"}`)},
		{Kind: OpAddNode, Ref: "ref:d", Node: json.RawMessage(`{"type":"video","title":"D"}`)},
		{Kind: OpAddNode, Ref: "ref:e", Node: json.RawMessage(`{"type":"video","title":"E"}`)},
		{Kind: OpAddNode, Ref: "ref:f", Node: json.RawMessage(`{"type":"video","title":"F"}`)},
	}
	placed := AutoPlaceBatch(nil, ops)
	xs := map[float64]bool{}
	ys := map[float64]bool{}
	for i, op := range placed {
		if op.Position == nil {
			t.Fatalf("第 %d 个节点没分到坐标", i)
		}
		xs[op.Position.X] = true
		ys[op.Position.Y] = true
	}
	if len(xs) < 2 {
		t.Fatalf("6 个无边节点不该竖成一列（全在同一个 x）：%v", xs)
	}
	if len(ys) > 2 {
		t.Fatalf("6 个节点两行内应当排完（5 列行优先），实际跨了 %d 行", len(ys))
	}
	// 同行相邻：第 2 个节点在第 1 个右边，而不是下边。
	if placed[1].Position.X <= placed[0].Position.X {
		t.Fatalf("第 2 个节点应当横向排开：x=%v vs %v", placed[1].Position.X, placed[0].Position.X)
	}
}
