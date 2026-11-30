package domain

import (
	"encoding/json"
	"math"
)

const (
	layoutColGap       = 110.0
	layoutRowGap       = 56.0
	layoutGroupGap     = 90.0
	layoutCollidePad   = 24.0
	layoutMinBoxHeight = 230.0
)

type layoutBox struct {
	x float64
	y float64
	w float64
	h float64
}

// AutoPlaceBatch 为缺少坐标或与现有/同批节点重叠的新建节点分配不重叠的拓扑坐标。
//
// 规则：
//   - 不改动调用方显式指定且不与任何节点重叠的坐标；
//   - 省略坐标、或坐标与现有节点/同批先前节点碰撞时，结合同批 add_edge 关系从左往右分列排布；
//   - 纯函数，不改动 domain.Apply 本身（以保持共享 canvas-ops fixture 的逐字节兼容）。
func AutoPlaceBatch(canvas json.RawMessage, ops []Op) []Op {
	if len(ops) == 0 {
		return ops
	}
	hasAdd := false
	for _, op := range ops {
		if op.Kind == OpAddNode {
			hasAdd = true
			break
		}
	}
	if !hasAdd {
		return ops
	}

	occupied, byID := existingLayoutBoxes(canvas)
	maxBottom := existingBottom(occupied)

	type batchNode struct {
		opIdx       int
		ref         string
		w, h        float64
		hasExplicit bool
		explicit    Point
		preds       []string // nodeID 或 ref:xxx
		succs       []string // nodeID 或 ref:xxx
	}

	var nodes []*batchNode
	byBatchIdx := map[int]*batchNode{}
	byRef := map[string]*batchNode{}

	for i, op := range ops {
		if op.Kind != OpAddNode {
			continue
		}
		var raw map[string]any
		if err := json.Unmarshal(op.Node, &raw); err != nil {
			continue
		}
		typ, _ := raw["type"].(string)
		params, _ := raw["params"].(map[string]any)
		dw, dh := DefaultNodeSize(typ, params)
		w, h := float64(dw), math.Max(float64(dh), estimatedRenderedHeight(typ, params))
		if sz, ok := raw["size"].(map[string]any); ok {
			if sw, ok := asFloat(sz["w"]); ok && sw > 0 {
				w = sw
			}
			if sh, ok := asFloat(sz["h"]); ok && sh > 0 {
				h = math.Max(sh, estimatedRenderedHeight(typ, params))
			}
		}

		bn := &batchNode{
			opIdx: i,
			ref:   op.Ref,
			w:     w,
			h:     h,
		}
		if op.Position != nil {
			bn.hasExplicit = true
			bn.explicit = *op.Position
		} else if p, ok := raw["position"].(map[string]any); ok {
			if px, okX := asFloat(p["x"]); okX {
				if py, okY := asFloat(p["y"]); okY {
					bn.hasExplicit = true
					bn.explicit = Point{X: px, Y: py}
				}
			}
		}

		nodes = append(nodes, bn)
		byBatchIdx[i] = bn
		if op.Ref != "" {
			byRef[op.Ref] = bn
		}
	}

	if len(nodes) == 0 {
		return ops
	}

	// 收集本批 add_edge 的拓扑关系。
	for _, op := range ops {
		if op.Kind != OpAddEdge {
			continue
		}
		var edge map[string]any
		if err := json.Unmarshal(op.Edge, &edge); err != nil {
			continue
		}
		src, _ := edge["source"].(string)
		dst, _ := edge["target"].(string)
		if src == "" || dst == "" || src == dst {
			continue
		}
		if dstNode, ok := byRef[dst]; ok {
			dstNode.preds = append(dstNode.preds, src)
		}
		if srcNode, ok := byRef[src]; ok {
			srcNode.succs = append(srcNode.succs, dst)
		}
	}

	// 拓扑排序（Kahn），保证本批上游先于下游排布；有环或孤立节点按原操作顺序。
	inDeg := make(map[int]int, len(nodes))
	batchAdj := make(map[int][]int, len(nodes))
	for _, bn := range nodes {
		for _, p := range bn.preds {
			if predNode, ok := byRef[p]; ok && predNode.opIdx != bn.opIdx {
				batchAdj[predNode.opIdx] = append(batchAdj[predNode.opIdx], bn.opIdx)
				inDeg[bn.opIdx]++
			}
		}
	}
	var order []int
	seen := make(map[int]bool, len(nodes))
	var queue []int
	for _, bn := range nodes {
		if inDeg[bn.opIdx] == 0 {
			queue = append(queue, bn.opIdx)
			seen[bn.opIdx] = true
		}
	}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		order = append(order, cur)
		for _, nxt := range batchAdj[cur] {
			inDeg[nxt]--
			if inDeg[nxt] <= 0 && !seen[nxt] {
				seen[nxt] = true
				queue = append(queue, nxt)
			}
		}
	}
	for _, bn := range nodes {
		if !seen[bn.opIdx] {
			order = append(order, bn.opIdx)
		}
	}

	placedRef := make(map[string]layoutBox, len(nodes))
	out := make([]Op, len(ops))
	copy(out, ops)

	defaultTop := 0.0
	if len(occupied) > 0 {
		defaultTop = maxBottom + layoutGroupGap
	}

	// 无边节点的行优先游标：横向排满 gridFreeCols 列才换行。
	// 旧兜底是所有无边节点统统 candX=0 开新行，批建一堆无连线节点就竖成一列
	// （与前端 findFreeNodePosition 同策略：SOTA 的行优先填充，和横向数据流同向）。
	const gridFreeCols = 5
	const gridFreeColPitch = 420.0
	const gridFreeRowPitch = 320.0
	freeIdx := 0

	lookupBox := func(refOrID string) (layoutBox, bool) {
		if b, ok := placedRef[refOrID]; ok {
			return b, true
		}
		if b, ok := byID[refOrID]; ok {
			return b, true
		}
		return layoutBox{}, false
	}

	for _, idx := range order {
		bn := byBatchIdx[idx]
		if bn.hasExplicit {
			cand := layoutBox{x: bn.explicit.X, y: bn.explicit.Y, w: bn.w, h: bn.h}
			if !boxCollidesAny(cand, occupied, layoutCollidePad) {
				occupied = append(occupied, cand)
				if bn.ref != "" {
					placedRef[bn.ref] = cand
				}
				continue
			}
		}

		// 计算期望位置：有上游则贴在上游右侧一列；无上游但有已摆好的下游则放左侧；否则放到空闲新行。
		candX := 0.0
		candY := defaultTop
		predCount := 0
		predYSum := 0.0
		maxPredRight := -math.MaxFloat64

		for _, p := range bn.preds {
			if pb, ok := lookupBox(p); ok {
				if right := pb.x + pb.w + layoutColGap; right > maxPredRight {
					maxPredRight = right
				}
				predYSum += pb.y
				predCount++
			}
		}
		if predCount > 0 {
			candX = maxPredRight
			candY = predYSum / float64(predCount)
		} else {
			succCount := 0
			succYSum := 0.0
			minSuccLeft := math.MaxFloat64
			for _, s := range bn.succs {
				if sb, ok := lookupBox(s); ok {
					if left := sb.x - bn.w - layoutColGap; left < minSuccLeft {
						minSuccLeft = left
					}
					succYSum += sb.y
					succCount++
				}
			}
			if succCount > 0 {
				candX = math.Max(0, minSuccLeft)
				candY = succYSum / float64(succCount)
			} else {
				candX = float64(freeIdx%gridFreeCols) * gridFreeColPitch
				candY = defaultTop + float64(freeIdx/gridFreeCols)*gridFreeRowPitch
				freeIdx++
			}
		}

		// 向下避让所有已占区域，确保绝对不重叠。
		cand := resolveCollision(layoutBox{x: candX, y: candY, w: bn.w, h: bn.h}, occupied)
		occupied = append(occupied, cand)
		if bn.ref != "" {
			placedRef[bn.ref] = cand
		}
		pos := Point{X: math.Round(cand.x), Y: math.Round(cand.y)}
		out[idx].Position = &pos
	}

	return out
}

func existingLayoutBoxes(canvas json.RawMessage) ([]layoutBox, map[string]layoutBox) {
	byID := map[string]layoutBox{}
	var boxes []layoutBox
	if len(canvas) == 0 {
		return boxes, byID
	}
	var tree struct {
		Nodes []map[string]any `json:"nodes"`
	}
	if err := json.Unmarshal(canvas, &tree); err != nil {
		return boxes, byID
	}
	for _, n := range tree.Nodes {
		typ, _ := n["type"].(string)
		if typ == FrameNodeType {
			continue
		}
		id, _ := n["id"].(string)
		pos, _ := n["position"].(map[string]any)
		px, okX := asFloat(pos["x"])
		py, okY := asFloat(pos["y"])
		if !okX || !okY {
			continue
		}
		params, _ := n["params"].(map[string]any)
		dw, dh := DefaultNodeSize(typ, params)
		w, h := float64(dw), math.Max(float64(dh), layoutMinBoxHeight)
		if sz, ok := n["size"].(map[string]any); ok {
			if sw, ok := asFloat(sz["w"]); ok && sw > 0 {
				w = sw
			}
			if sh, ok := asFloat(sz["h"]); ok && sh > 0 {
				h = math.Max(sh, layoutMinBoxHeight)
			}
		}
		b := layoutBox{x: px, y: py, w: w, h: h}
		boxes = append(boxes, b)
		if id != "" {
			byID[id] = b
		}
	}
	return boxes, byID
}

func existingBottom(boxes []layoutBox) float64 {
	bottom := 0.0
	for _, b := range boxes {
		if b.y+b.h > bottom {
			bottom = b.y + b.h
		}
	}
	return bottom
}

func boxCollidesAny(cand layoutBox, occupied []layoutBox, pad float64) bool {
	for _, o := range occupied {
		if boxesOverlap(cand, o, pad) {
			return true
		}
	}
	return false
}

func resolveCollision(cand layoutBox, occupied []layoutBox) layoutBox {
	for guard := 0; guard < 500; guard++ {
		var blocker *layoutBox
		for i := range occupied {
			if boxesOverlap(cand, occupied[i], layoutCollidePad) {
				if blocker == nil || occupied[i].y+occupied[i].h > blocker.y+blocker.h {
					blocker = &occupied[i]
				}
			}
		}
		if blocker == nil {
			return cand
		}
		cand.y = blocker.y + blocker.h + layoutRowGap
	}
	return cand
}

func boxesOverlap(a, b layoutBox, pad float64) bool {
	return a.x < b.x+b.w+pad &&
		a.x+a.w+pad > b.x &&
		a.y < b.y+b.h+pad &&
		a.y+a.h+pad > b.y
}

func estimatedRenderedHeight(typ string, params map[string]any) float64 {
	if typ != "video" && typ != "image" {
		return layoutMinBoxHeight
	}
	ratio, _ := params["aspect_ratio"].(string)
	if ratio == "" {
		ratio, _ = params["aspectRatio"].(string)
	}
	switch ratio {
	case "9:16", "9:21":
		return 580
	case "2:3", "3:4", "4:5":
		return 460
	default:
		return layoutMinBoxHeight
	}
}

func asFloat(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case int64:
		return float64(n), true
	case int:
		return float64(n), true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	default:
		return 0, false
	}
}
