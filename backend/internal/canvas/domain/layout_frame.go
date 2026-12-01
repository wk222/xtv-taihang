package domain

import (
	"encoding/json"
	"math"
)

// 画框相对成员包围盒的留白：左右下各 framePad，上边多留一截放标题。
const (
	framePad    = 60.0
	frameTopPad = 90.0
)

// FitFramesBatch 让本批 add_frame 的画框真正「包住」它的成员：
// 位置 = 成员包围盒左上角外扩留白，尺寸 = 包围盒外扩留白后的宽高。
//
// 为什么要有它：模型只能给出成员列表，给不出（也不该猜）坐标；而成员的最终位置是
// AutoPlaceBatch 排出来的，所以必须在排版**之后**按真实位置拟合。不拟合的话画框
// 落在默认尺寸 640x400 的任意位置，成员一个都没被框进去，看起来就是一块空色块。
//
// 规则：
//   - 只处理 add_frame；成员可以是真实 ID（读现有画布）或 `ref:xxx`（本批新建节点）；
//   - 一个能解析到位置的成员都没有时保持原样；
//   - 纯函数，同 AutoPlaceBatch 不改动 domain.Apply（共享 fixture 逐字节兼容）。
func FitFramesBatch(canvas json.RawMessage, ops []Op) []Op {
	hasFrame := false
	for _, op := range ops {
		if op.Kind == OpAddFrame {
			hasFrame = true
			break
		}
	}
	if !hasFrame {
		return ops
	}

	_, byID := existingLayoutBoxes(canvas)
	byRef := map[string]layoutBox{}
	out := make([]Op, len(ops))
	copy(out, ops)

	for i, op := range ops {
		switch op.Kind {
		case OpAddNode:
			if op.Ref == "" {
				continue
			}
			if b, ok := batchNodeBox(op); ok {
				byRef[op.Ref] = b
			}
		case OpAddFrame:
			fitOneFrame(&out[i], byID, byRef)
		}
	}
	return out
}

// batchNodeBox 取本批 add_node 的最终包围盒（位置以 op.Position 为准，其次节点自带 position）。
func batchNodeBox(op Op) (layoutBox, bool) {
	var raw map[string]any
	if err := json.Unmarshal(op.Node, &raw); err != nil {
		return layoutBox{}, false
	}
	var px, py float64
	if op.Position != nil {
		px, py = op.Position.X, op.Position.Y
	} else if p, ok := raw["position"].(map[string]any); ok {
		x, okX := asFloat(p["x"])
		y, okY := asFloat(p["y"])
		if !okX || !okY {
			return layoutBox{}, false
		}
		px, py = x, y
	} else {
		return layoutBox{}, false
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
	return layoutBox{x: px, y: py, w: w, h: h}, true
}

func fitOneFrame(op *Op, byID, byRef map[string]layoutBox) {
	var frame map[string]any
	if err := json.Unmarshal(op.Frame, &frame); err != nil {
		return
	}
	members, _ := frame["members"].([]any)
	minX, minY := math.MaxFloat64, math.MaxFloat64
	maxX, maxY := -math.MaxFloat64, -math.MaxFloat64
	found := 0
	for _, m := range members {
		key, _ := m.(string)
		b, ok := byRef[key]
		if !ok {
			b, ok = byID[key]
		}
		if !ok {
			continue
		}
		found++
		minX, minY = math.Min(minX, b.x), math.Min(minY, b.y)
		maxX, maxY = math.Max(maxX, b.x+b.w), math.Max(maxY, b.y+b.h)
	}
	if found == 0 {
		return
	}
	pos := Point{X: math.Round(minX - framePad), Y: math.Round(minY - frameTopPad)}
	frame["size"] = map[string]any{
		"w": math.Round(maxX - minX + 2*framePad),
		"h": math.Round(maxY - minY + frameTopPad + framePad),
	}
	raw, err := json.Marshal(frame)
	if err != nil {
		return
	}
	op.Frame = raw
	op.Position = &pos
}
