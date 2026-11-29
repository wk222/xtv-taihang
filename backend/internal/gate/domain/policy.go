package domain

import (
	"math"
	"sort"
	"unicode/utf8"
)

// 闸门的决定。
const (
	DecisionApproved = "approved"
	DecisionRejected = "rejected"
	DecisionExpired  = "expired"
)

// 批准时可以对「机检有错 / 没过评审会」明确放行的项。
const (
	OverrideLint    = "lint"
	OverrideCouncil = "council"
)

// CouncilReady 是评审会"通过"的结论词。
const CouncilReady = "READY"

// Config 是全局闸门配置（来自设置表，批准、受理时现读，不缓存）。
type Config struct {
	// Enabled 为 false 时闸门整体关闭：受理与执行与上游完全一致。
	Enabled bool
	// DailyBudgetFen 今日预算上限（分），0 = 不限。
	DailyBudgetFen int64
	// ExpireHours 等待批准多久后自动取消。
	ExpireHours int
}

// ModelPolicy 是模型级策略（表 gate_model_policy；没有行 = 全部取默认）。
type ModelPolicy struct {
	// Approve：nil = 按默认（视频要批准）；true = 一定要批准；false = 免批准（免费通道）。
	Approve *bool
	// FenPerUnit 每个计价单位多少分（单位随报价：按秒 / 按张 / 按次 / 按千字）。
	FenPerUnit int64
	// RequireCouncil 批准前必须过评审会（没过就要在批准时明确放行 "council"）。
	RequireCouncil bool
}

// RequiresApproval 这次生成要不要先等人批准。
//
// 默认规则（用户决定，2026-11-29）：**所有视频生成都要批准**；免费通道在策略里标 `approve=false`；
// 图片 / 文本 / 音频默认不要，想管的在策略里标 `approve=true`。
func (c Config) RequiresApproval(p ModelPolicy, resultType string) bool {
	if !c.Enabled {
		return false
	}
	if p.Approve != nil {
		return *p.Approve
	}
	return resultType == "video"
}

// 计价单位（与目录域 catalog/domain.Unit 的取值一致；这里不 import 目录域）。
const (
	unitPerSecond = "per_second"
	unitPerKChar  = "per_kchar"

	defaultDurationSec = 5 // 与 catalog/domain.DefaultDurationSec 一致：按秒计价缺省 5 秒
	maxFen             = int64(1_000_000_000_000)
)

// EstimateFen 估算这次生成花多少钱（分）。口径与积分计价（catalog/domain.CalcCredits）一致：
// 按秒只看时长不乘张数；按千字按提示词码点数向上取整、至少 1；其余按张数 / 次数。
// 结果封顶，避免溢出。
func EstimateFen(unit string, fenPerUnit int64, count, durationSec, promptRunes int) int64 {
	if fenPerUnit <= 0 {
		return 0
	}
	units := EstimateUnits(unit, count, durationSec, promptRunes)
	if units > maxFen/fenPerUnit {
		return maxFen
	}
	return fenPerUnit * units
}

// EstimateUnits 算计价数量：估价里被单价乘的那个数。估价（EstimateFen）与审批卡上的计价算式（Spec.Units）
// 都用它，保证卡上写的「5 秒 × ¥0.06 = ¥0.30」与总价一致。
func EstimateUnits(unit string, count, durationSec, promptRunes int) int64 {
	units := int64(count)
	if units < 1 {
		units = 1
	}
	switch unit {
	case unitPerSecond:
		units = int64(durationSec)
		if units <= 0 {
			units = defaultDurationSec
		}
	case unitPerKChar:
		units = int64(math.Ceil(float64(promptRunes) / 1000.0))
		if units < 1 {
			units = 1
		}
	}
	return units
}

// PromptRunes 提示词的码点数（按千字计价用；不是字节数）。
func PromptRunes(s string) int { return utf8.RuneCountInString(s) }

// RequiredOverrides 批准这条记录需要对哪些项明确放行。
//
//   - lint：机检结果里有 error 级问题；
//   - council：策略要求过评审会，而结论不是 READY（含"没开过评审会"）。
func RequiredOverrides(lintErrors int, requireCouncil bool, councilVerdict string) []string {
	var out []string
	if lintErrors > 0 {
		out = append(out, OverrideLint)
	}
	if requireCouncil && councilVerdict != CouncilReady {
		out = append(out, OverrideCouncil)
	}
	return out
}

// MissingOverrides 返回 required 里没有被 given 覆盖的项（升序、去重）。
func MissingOverrides(required, given []string) []string {
	have := map[string]bool{}
	for _, g := range given {
		have[g] = true
	}
	seen := map[string]bool{}
	var missing []string
	for _, r := range required {
		if !have[r] && !seen[r] {
			seen[r] = true
			missing = append(missing, r)
		}
	}
	sort.Strings(missing)
	return missing
}

// KnownOverride 判断放行项是不是认识的（未知项一律拒绝，免得拼错一个词就"放行"了点什么）。
func KnownOverride(s string) bool { return s == OverrideLint || s == OverrideCouncil }
