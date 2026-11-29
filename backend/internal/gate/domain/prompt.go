package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// ResolvedInput 是任务输入快照（inputs_snapshot）里的一条，只取闸门要用的字段。
//
// ⚠️ 这里单独定义一份而不是 import 画布域的类型（同 provider/app/job.go 的做法）：
// 域之间按 JSON 形状约定，不直接依赖对方的内部结构。形状变了由集成测试炸出来。
type ResolvedInput struct {
	Kind         string `json:"kind"`
	Order        int    `json:"order"`
	Role         string `json:"role,omitempty"`
	Text         string `json:"text,omitempty"`
	MediaID      int64  `json:"mediaId,omitempty"`
	MediaKind    string `json:"mediaKind,omitempty"`
	GenerationID int64  `json:"generationId,omitempty"`
	ReferenceID  int64  `json:"referenceId,omitempty"`
	MaterialCode string `json:"materialCode,omitempty"`
	VoiceCode    string `json:"voiceCode,omitempty"`
	SourceNodeID string `json:"sourceNodeId,omitempty"`
	RangeMs      []int  `json:"rangeMs,omitempty"`
}

// ParseInputs 解析输入快照。解不开返回 nil（闸门不因此拒绝受理 —— 提示词与哈希会少这一部分，
// 但输入解析本身是受理在前面已经做过并校验过的）。
func ParseInputs(raw json.RawMessage) []ResolvedInput {
	if len(raw) == 0 {
		return nil
	}
	var out []ResolvedInput
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Order < out[j].Order })
	return out
}

// EffectivePrompt 拼出真正发给上游的提示词：上游文本（按连线顺序）→ 本节点 prompt 参数 → 素材词。
//
// 口径与 provider/app 的 composeInputs 一致（那里是协议层的唯一拼接处）；这里只用于给人看
// 与算哈希，真正提交时仍由 Provider 自己拼，所以两边只要"同一内容得到同一串"即可。
func EffectivePrompt(inputs []ResolvedInput, params json.RawMessage, suffix string) string {
	var parts []string
	for _, in := range inputs {
		if in.Kind == "text" {
			if t := strings.TrimSpace(in.Text); t != "" {
				parts = append(parts, t)
			}
		}
	}
	if own := strings.TrimSpace(ParamString(params, "prompt")); own != "" {
		parts = append(parts, own)
	}
	if s := strings.TrimSpace(suffix); s != "" {
		parts = append(parts, s)
	}
	return strings.Join(parts, "\n")
}

// ParamString 从参数 JSON 里取一个字符串字段。
func ParamString(raw json.RawMessage, key string) string {
	if len(raw) == 0 {
		return ""
	}
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return ""
	}
	s, _ := m[key].(string)
	return s
}

// MediaIDs 收集输入里引用的媒体对象 ID（去重，升序），供查校验和。
func MediaIDs(inputs []ResolvedInput) []int64 {
	seen := map[int64]bool{}
	var out []int64
	for _, in := range inputs {
		if in.MediaID != 0 && !seen[in.MediaID] {
			seen[in.MediaID] = true
			out = append(out, in.MediaID)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// Identities 把输入变成参与哈希的内容身份。
//
// 文本输入已经在有效提示词里，这里不再重复算；媒体取校验和（取不到退化成媒体 ID）；
// 其余（音色、素材、没有媒体的上游产出）取各自的稳定编码。
func Identities(inputs []ResolvedInput, checksums map[int64]string) []InputIdentity {
	var out []InputIdentity
	for _, in := range inputs {
		x := InputIdentity{Order: in.Order, Kind: in.Kind, Role: in.Role, RangeMs: in.RangeMs}
		switch {
		case in.Kind == "text":
			continue
		case in.MediaID != 0:
			if sum := checksums[in.MediaID]; sum != "" {
				x.Ref = "sum:" + sum
			} else {
				x.Ref = "media:" + strconv.FormatInt(in.MediaID, 10)
			}
		case in.VoiceCode != "":
			x.Ref = "voice:" + in.VoiceCode
		case in.MaterialCode != "":
			x.Ref = "material:" + in.MaterialCode
		case strings.TrimSpace(in.Text) != "":
			sum := sha256.Sum256([]byte(NormalizeText(in.Text)))
			x.Ref = "txt:" + hex.EncodeToString(sum[:])
		case in.GenerationID != 0:
			x.Ref = "gen:" + strconv.FormatInt(in.GenerationID, 10)
		case in.ReferenceID != 0:
			x.Ref = "ref:" + strconv.FormatInt(in.ReferenceID, 10)
		default:
			continue
		}
		out = append(out, x)
	}
	return out
}

// BriefInput 是给批准页看的输入摘要（不含大段文本）。
type BriefInput struct {
	Order        int    `json:"order"`
	Kind         string `json:"kind"`
	Role         string `json:"role,omitempty"`
	MediaID      string `json:"mediaId,omitempty"`
	MediaKind    string `json:"mediaKind,omitempty"`
	GenerationID string `json:"generationId,omitempty"`
	SourceNodeID string `json:"sourceNodeId,omitempty"`
	TextPreview  string `json:"textPreview,omitempty"`
	RangeMs      []int  `json:"rangeMs,omitempty"`
}

// Brief 生成输入摘要。ID 一律转成字符串（对外 ID 都是字符串，防 JS 精度丢失）。
func Brief(inputs []ResolvedInput) []BriefInput {
	out := make([]BriefInput, 0, len(inputs))
	for _, in := range inputs {
		b := BriefInput{Order: in.Order, Kind: in.Kind, Role: in.Role, MediaKind: in.MediaKind,
			SourceNodeID: in.SourceNodeID, RangeMs: in.RangeMs}
		if in.MediaID != 0 {
			b.MediaID = strconv.FormatInt(in.MediaID, 10)
		}
		if in.GenerationID != 0 {
			b.GenerationID = strconv.FormatInt(in.GenerationID, 10)
		}
		b.TextPreview = preview(in.Text, 80)
		out = append(out, b)
	}
	return out
}

func preview(s string, max int) string {
	s = NormalizeText(s)
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	r := []rune(s)
	return string(r[:max]) + "…"
}
