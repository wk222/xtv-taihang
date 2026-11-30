package domain

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

const councilModelCode = "taihang_council"

// ValidationIssue 表示一条画布工作流确定性校验问题。
type ValidationIssue struct {
	Severity string `json:"severity"` // "error" | "warning"
	Code     string `json:"code"`
	NodeID   string `json:"nodeId,omitempty"`
	Title    string `json:"title,omitempty"`
	Message  string `json:"message"`
}

// CanvasValidationReport 是建图后的确定性校验报告（缺口 B）。
type CanvasValidationReport struct {
	OK         bool              `json:"ok"`
	NodeCount  int               `json:"nodeCount"`
	EdgeCount  int               `json:"edgeCount"`
	VideoCount int               `json:"videoCount"`
	Errors     []ValidationIssue `json:"errors"`
	Warnings   []ValidationIssue `json:"warnings"`
}

// ValidateCanvasOptions 控制画布校验的附加约束。
type ValidateCanvasOptions struct {
	// RequireCouncil 为 true 时，要求每个视频节点上游必须有评审会节点（默认 true）。
	RequireCouncil *bool
	// RequireTimelineForMulti 为 true 时，多镜头（>=2 个视频节点）要求全部连入 smartcut 时间线（默认 true）。
	RequireTimelineForMulti *bool
}

type rawNode struct {
	id     string
	typ    string
	title  string
	params map[string]any
}

type rawEdge struct {
	source string
	target string
	order  int
}

// ValidateCanvasWorkflow 对画布 JSON 执行确定性工作流校验（不依赖 LLM，不碰库）。
func ValidateCanvasWorkflow(canvasRaw json.RawMessage, opts ...ValidateCanvasOptions) CanvasValidationReport {
	reqCouncil := true
	reqTimeline := true
	if len(opts) > 0 {
		if opts[0].RequireCouncil != nil {
			reqCouncil = *opts[0].RequireCouncil
		}
		if opts[0].RequireTimelineForMulti != nil {
			reqTimeline = *opts[0].RequireTimelineForMulti
		}
	}

	report := CanvasValidationReport{
		OK:       true,
		Errors:   []ValidationIssue{},
		Warnings: []ValidationIssue{},
	}

	if len(canvasRaw) == 0 {
		report.addError("empty_canvas", "", "", "画布为空，尚未建立任何工作流节点")
		return report
	}

	var tree struct {
		Nodes []map[string]any `json:"nodes"`
		Edges []map[string]any `json:"edges"`
	}
	if err := json.Unmarshal(canvasRaw, &tree); err != nil {
		report.addError("invalid_canvas", "", "", "画布 JSON 解析失败")
		return report
	}

	nodes := make(map[string]rawNode, len(tree.Nodes))
	nodeList := make([]rawNode, 0, len(tree.Nodes))
	var videoNodes []rawNode
	var smartcutIDs []string

	for _, n := range tree.Nodes {
		id, _ := n["id"].(string)
		typ, _ := n["type"].(string)
		title, _ := n["title"].(string)
		if id == "" || typ == "" || typ == "frame" {
			continue
		}
		params, _ := n["params"].(map[string]any)
		if params == nil {
			params = map[string]any{}
		}
		rn := rawNode{id: id, typ: typ, title: title, params: params}
		nodes[id] = rn
		nodeList = append(nodeList, rn)
		if typ == string(KindVideo) {
			videoNodes = append(videoNodes, rn)
		}
		if typ == string(KindSmartcut) {
			smartcutIDs = append(smartcutIDs, id)
		}
	}

	inEdges := make(map[string][]rawEdge, len(nodes))
	outEdges := make(map[string][]rawEdge, len(nodes))
	for _, e := range tree.Edges {
		src, _ := e["source"].(string)
		dst, _ := e["target"].(string)
		if src == "" || dst == "" {
			continue
		}
		if _, ok := nodes[src]; !ok {
			continue
		}
		if _, ok := nodes[dst]; !ok {
			continue
		}
		ord := intVal(e["order"])
		re := rawEdge{source: src, target: dst, order: ord}
		outEdges[src] = append(outEdges[src], re)
		inEdges[dst] = append(inEdges[dst], re)
	}

	report.NodeCount = len(nodeList)
	report.EdgeCount = len(tree.Edges)
	report.VideoCount = len(videoNodes)

	if len(nodeList) == 0 {
		report.addError("empty_canvas", "", "", "画布没有任何有效工作流节点")
		return report
	}
	if len(videoNodes) == 0 {
		report.addWarning("no_video_node", "", "", "画布上还没有视频节点")
	}

	for _, vn := range videoNodes {
		hasPrompt := strings.TrimSpace(strVal(vn.params["prompt"])) != ""
		hasTextUpstream := false
		hasCouncilUpstream := false
		imageUpstreamCount := 0

		// 沿入边向上游 BFS（防止跳过中间文本节点漏判评审会）。
		visited := map[string]bool{vn.id: true}
		queue := make([]string, 0, len(inEdges[vn.id]))
		for _, e := range inEdges[vn.id] {
			queue = append(queue, e.source)
		}
		for len(queue) > 0 {
			curID := queue[0]
			queue = queue[1:]
			if visited[curID] {
				continue
			}
			visited[curID] = true
			up, ok := nodes[curID]
			if !ok {
				continue
			}
			switch up.typ {
			case string(KindText):
				hasTextUpstream = true
				if isCouncilNode(up) {
					hasCouncilUpstream = true
				}
			case string(KindImage), string(KindDirector):
				imageUpstreamCount++
			}
			for _, pe := range inEdges[curID] {
				if !visited[pe.source] {
					queue = append(queue, pe.source)
				}
			}
		}

		if !hasPrompt && !hasTextUpstream {
			report.addError("missing_prompt", vn.id, vn.title, "视频节点既没有上游文本提示词连线，也未填写 params.prompt")
		}
		if reqCouncil && !hasCouncilUpstream {
			report.addError("missing_council", vn.id, vn.title, "视频节点上游缺少评审会（taihang_council）文本节点，未走先评审后提交链路")
		}

		mode := strings.TrimSpace(strVal(vn.params["mode"]))
		switch mode {
		case "first_frame", "img2video":
			if imageUpstreamCount < 1 {
				report.addError("missing_first_frame", vn.id, vn.title, "视频节点模式为首帧生视频，但上游未连接首帧图片节点")
			}
		case "first_last_frame":
			if imageUpstreamCount < 2 {
				report.addError("missing_last_frame", vn.id, vn.title, fmt.Sprintf("视频节点模式为首尾帧生视频，需要 2 张图片输入，当前只有 %d 张", imageUpstreamCount))
			}
		}

		dur := numVal(vn.params["duration"])
		durSec := numVal(vn.params["durationSec"])
		if dur <= 0 && durSec <= 0 {
			report.addWarning("missing_duration", vn.id, vn.title, "视频节点未配置 params.duration")
		} else if dur > 0 && durSec > 0 && dur != durSec {
			report.addError("duration_mismatch", vn.id, vn.title, fmt.Sprintf("params.duration (%g) 与 durationSec (%g) 不一致", dur, durSec))
		}

		model := strings.ToLower(strings.TrimSpace(firstNonEmpty(strVal(vn.params["model"]), strVal(vn.params["modelCode"]))))
		effectiveDur := dur
		if effectiveDur <= 0 {
			effectiveDur = durSec
		}
		if strings.Contains(model, "muse") && effectiveDur > 10 {
			report.addError("duration_exceeds_model_limit", vn.id, vn.title, fmt.Sprintf("Muse 模型单条视频上限 10 秒，当前设置 %g 秒", effectiveDur))
		}

		if reqTimeline && len(videoNodes) >= 2 {
			if len(smartcutIDs) == 0 || !canReachAny(vn.id, smartcutIDs, outEdges) {
				report.addError("missing_timeline_edge", vn.id, vn.title, "多镜头场景下，该视频节点未连入下游智能剪辑时间线（smartcut）")
			}
		}
	}

	// 检查孤立的评审会/图片节点，提醒连线遗漏。
	for _, n := range nodeList {
		if n.typ == "document" || n.typ == "smartcut" {
			continue
		}
		if len(inEdges[n.id]) == 0 && len(outEdges[n.id]) == 0 && len(nodeList) > 1 {
			report.addWarning("orphan_node", n.id, n.title, fmt.Sprintf("节点「%s」(%s) 与其他节点没有任何连线", firstNonEmpty(n.title, n.id), n.typ))
		}
	}

	return report
}

func (r *CanvasValidationReport) addError(code, nodeID, title, msg string) {
	r.OK = false
	r.Errors = append(r.Errors, ValidationIssue{
		Severity: "error", Code: code, NodeID: nodeID, Title: title, Message: msg,
	})
}

func (r *CanvasValidationReport) addWarning(code, nodeID, title, msg string) {
	r.Warnings = append(r.Warnings, ValidationIssue{
		Severity: "warning", Code: code, NodeID: nodeID, Title: title, Message: msg,
	})
}

func isCouncilNode(n rawNode) bool {
	return strVal(n.params["model"]) == councilModelCode || strVal(n.params["modelCode"]) == councilModelCode
}

func canReachAny(start string, targets []string, out map[string][]rawEdge) bool {
	want := make(map[string]bool, len(targets))
	for _, t := range targets {
		want[t] = true
	}
	visited := map[string]bool{start: true}
	queue := []string{start}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, e := range out[cur] {
			if want[e.target] {
				return true
			}
			if !visited[e.target] {
				visited[e.target] = true
				queue = append(queue, e.target)
			}
		}
	}
	return false
}

func strVal(v any) string {
	s, _ := v.(string)
	return s
}

func intVal(v any) int {
	return int(numVal(v))
}

func numVal(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case int:
		return float64(x)
	case int64:
		return float64(x)
	case json.Number:
		f, _ := x.Float64()
		return f
	case string:
		f, _ := strconv.ParseFloat(strings.TrimSpace(x), 64)
		return f
	default:
		return 0
	}
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
