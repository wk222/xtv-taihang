package domain

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"
)

const (
	DecisionPending  = "pending"
	DecisionApproved = "approved"
	DecisionRejected = "rejected"

	VisionPass    = "pass"
	VisionWarn    = "warn"
	VisionFail    = "fail"
	VisionSkipped = "skipped"
)

// MachineIssue 是一条物理机检命中的问题。
type MachineIssue struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Record 是单条候选视频产物的质检与人审记录。
type Record struct {
	ID              int64          `json:"id,string"`
	WorkspaceID     int64          `json:"-"`
	GenerationID    int64          `json:"generationId,string"`
	OutputIndex     int            `json:"outputIndex"`
	MediaID         int64          `json:"mediaId,string"`
	SheetMediaID    int64          `json:"sheetMediaId,string"`
	ProbeDurationMS int            `json:"probeDurationMs"`
	ProbeWidth      int            `json:"probeWidth"`
	ProbeHeight     int            `json:"probeHeight"`
	MachineOK       bool           `json:"machineOk"`
	MachineIssues   []MachineIssue `json:"machineIssues"`
	VisionScore     int            `json:"visionScore"`
	VisionVerdict   string         `json:"visionVerdict"`
	VisionSummary   string         `json:"visionSummary"`
	VisionIssues    []string       `json:"visionIssues"`
	Recommended     bool           `json:"recommended"`
	HumanDecision   string         `json:"humanDecision"`
	HumanNote       string         `json:"humanNote"`
	DecidedBy       *int64         `json:"decidedBy,string,omitempty"`
	DecidedAt       *time.Time     `json:"decidedAt,omitempty"`
	CreatedAt       time.Time      `json:"createdAt"`
	UpdatedAt       time.Time      `json:"updatedAt"`
}

// ProbeResult 是 ffprobe + 抽帧采样得到的物理特征。
type ProbeResult struct {
	DurationMS   int
	Width        int
	Height       int
	FrameStdDev  float64 // 采样帧灰度/亮度标准差，过低说明纯黑帧或死画面
	BlackFrames  int
	SampleFrames int
}

// MachineCheckSpec 是预期规格。
type MachineCheckSpec struct {
	ExpectedDurationSec int
	ExpectedAspectRatio string // 如 "9:16" / "16:9" / "1:1"
}

// CheckMachine 对视频物理特征执行确定性机检（无需网络、无需模型）。
func CheckMachine(probe ProbeResult, spec MachineCheckSpec) (bool, []MachineIssue) {
	issues := []MachineIssue{}
	if probe.Width <= 0 || probe.Height <= 0 {
		issues = append(issues, MachineIssue{
			Code: "invalid_dimensions", Message: "无法识别视频画面宽高，文件可能损坏",
		})
	}
	if probe.DurationMS <= 0 {
		issues = append(issues, MachineIssue{
			Code: "missing_duration", Message: "无法读取视频时长",
		})
	} else if spec.ExpectedDurationSec > 0 {
		wantMS := float64(spec.ExpectedDurationSec * 1000)
		diff := math.Abs(float64(probe.DurationMS) - wantMS)
		// 容忍 ±30% 或 ±1.2 秒，避免编码关键帧对齐误差误报。
		if diff > math.Max(1200, wantMS*0.30) {
			issues = append(issues, MachineIssue{
				Code:    "duration_mismatch",
				Message: fmt.Sprintf("实际时长 %.1fs 与预期 %ds 偏差过大", float64(probe.DurationMS)/1000.0, spec.ExpectedDurationSec),
			})
		}
	}
	if probe.Width > 0 && probe.Height > 0 && spec.ExpectedAspectRatio != "" {
		if wantRatio, ok := parseAspectRatio(spec.ExpectedAspectRatio); ok {
			actualRatio := float64(probe.Width) / float64(probe.Height)
			if math.Abs(actualRatio-wantRatio)/wantRatio > 0.18 {
				issues = append(issues, MachineIssue{
					Code:    "aspect_mismatch",
					Message: fmt.Sprintf("画面比例 %d×%d 与预期 %s 不符", probe.Width, probe.Height, spec.ExpectedAspectRatio),
				})
			}
		}
	}
	if probe.SampleFrames > 0 && (probe.BlackFrames == probe.SampleFrames || probe.FrameStdDev < 2.5) {
		issues = append(issues, MachineIssue{
			Code: "blank_or_frozen", Message: "抽帧画面方差极低，疑似黑屏或全静态废片",
		})
	}
	return len(issues) == 0, issues
}

func parseAspectRatio(s string) (float64, bool) {
	parts := strings.Split(strings.TrimSpace(s), ":")
	if len(parts) != 2 {
		return 0, false
	}
	var w, h float64
	if _, err := fmt.Sscan(parts[0], &w); err != nil || w <= 0 {
		return 0, false
	}
	if _, err := fmt.Sscan(parts[1], &h); err != nil || h <= 0 {
		return 0, false
	}
	return w / h, true
}

// VisionSystemPrompt 是视觉质检的系统指令。
const VisionSystemPrompt = "你是严格的短剧成片审片员。输入是一张从视频均匀抽取的 3×2 宫格联系表（按时间从左到右、从上到下排列）。\n" +
	"请对照分镜要求逐项检查：1) 是否出现多余字幕/水印/乱码文字；2) 人物或动物是否悬空、穿模、肢体畸变；" +
	"3) 未配音时是否异常张嘴乱动；4) 角色外观、场景与镜头主体动作是否符合需求；5) 画面连贯性与清晰度。\n" +
	"只输出一个 JSON 对象，不要其它文字：\n" +
	`{"score": 1到10的整数, "verdict": "pass"|"warn"|"fail", "summary": "一句话总评", "issues": ["问题1", ...]}`

// BuildVisionUserPrompt 构造视觉质检的用户消息。
func BuildVisionUserPrompt(brief string) string {
	b := strings.TrimSpace(brief)
	if b == "" {
		b = "（未提供分镜简报，请按通用短剧成片标准：无字幕水印、无悬空穿模、构图稳定清晰进行评估）"
	}
	return "分镜需求与提示词：\n" + b + "\n\n请根据附图（3×2 抽帧联系表）给出评分与质检结论 JSON。"
}

// VisionResult 是视觉模型打分解析结果。
type VisionResult struct {
	Score   int
	Verdict string
	Summary string
	Issues  []string
}

// ParseVisionReply 容错解析视觉模型输出（支持 markdown 围栏和多余前后文）。
func ParseVisionReply(raw string) VisionResult {
	s := strings.TrimSpace(raw)
	if start := strings.Index(s, "{"); start >= 0 {
		if end := strings.LastIndex(s, "}"); end > start {
			s = s[start : end+1]
		}
	}
	var parsed struct {
		Score   float64  `json:"score"`
		Verdict string   `json:"verdict"`
		Summary string   `json:"summary"`
		Issues  []string `json:"issues"`
	}
	if err := json.Unmarshal([]byte(s), &parsed); err != nil {
		return VisionResult{
			Score:   5,
			Verdict: VisionWarn,
			Summary: "视觉模型返回非标准 JSON，请人工看联系表复核",
			Issues:  []string{},
		}
	}
	score := int(math.Round(parsed.Score))
	if score < 1 {
		score = 1
	}
	if score > 10 {
		score = 10
	}
	verdict := strings.ToLower(strings.TrimSpace(parsed.Verdict))
	switch verdict {
	case VisionPass, VisionWarn, VisionFail:
	default:
		if score >= 7 && len(parsed.Issues) == 0 {
			verdict = VisionPass
		} else if score >= 5 {
			verdict = VisionWarn
		} else {
			verdict = VisionFail
		}
	}
	issues := parsed.Issues
	if issues == nil {
		issues = []string{}
	}
	return VisionResult{
		Score:   score,
		Verdict: verdict,
		Summary: strings.TrimSpace(parsed.Summary),
		Issues:  issues,
	}
}

// SelectBestCandidate 在多候选里选出最值得推荐的一条（标 recommended = true）。
// 规则：优先选 machineOK=true；再按 visionScore 降序；同分选 outputIndex 更小的。
func SelectBestCandidate(records []Record) {
	if len(records) == 0 {
		return
	}
	best := 0
	for i := range records {
		records[i].Recommended = false
		if betterCandidate(records[i], records[best]) {
			best = i
		}
	}
	records[best].Recommended = true
}

func betterCandidate(a, b Record) bool {
	if a.MachineOK != b.MachineOK {
		return a.MachineOK
	}
	if a.VisionScore != b.VisionScore {
		return a.VisionScore > b.VisionScore
	}
	return a.OutputIndex < b.OutputIndex
}

// BuildRetryPromptHint 根据退回原因与质检命中项生成可回填到提示词的修正意见。
func BuildRetryPromptHint(rec Record, reason string) string {
	var parts []string
	if strings.TrimSpace(reason) != "" {
		parts = append(parts, "人工退回原因："+strings.TrimSpace(reason))
	}
	for _, mi := range rec.MachineIssues {
		parts = append(parts, "机检["+mi.Code+"]："+mi.Message)
	}
	for _, vi := range rec.VisionIssues {
		if strings.TrimSpace(vi) != "" {
			parts = append(parts, "审片指出："+strings.TrimSpace(vi))
		}
	}
	return strings.Join(parts, "；")
}
