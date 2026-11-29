// Package domain 是付费闸门的纯规则层：内容哈希、有效提示词、策略与估价、放行项。
//
// 【太行二开】设计见 docs/太行tabtv二开_系统设计_2026-11-29.md §5。
// 这一层不碰数据库、不碰 HTTP，所有"同一件事算出同一个值"的规则都在这里并由单测钉住。
package domain

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
	"strconv"
	"strings"
)

// HashSpec 是哈希口径的版本。改任何一条归一化规则都要升版本号：
// 新旧口径算出的哈希互不相等，同内容"进行中唯一"与"以前成功过"的比对就会失效 ——
// 升版本是有意识地承认这一点，而不是悄悄改规则。
const HashSpec = "taihang-gate/v1"

// volatileKeys 是每次请求都可能不同、但不影响上游产出的参数键。
//
// ⚠️ 宁可少列：列多了会把真正影响产出的参数（比如 seed）从哈希里剔掉，
// 结果是两次**不同**的生成被当成重复拦下；列少了顶多是少拦一次重复。
// 另外以 `_` 开头的键一律视为私有（如 `_snapshot`），不参与。
var volatileKeys = map[string]bool{
	"idempotencyKey": true, "requestId": true, "clientRequestId": true,
	"traceId": true, "nonce": true, "timestamp": true, "clientTs": true,
}

// InputIdentity 是参与哈希的一条输入的"内容身份"。
//
// ⚠️ 媒体取内容校验和而不是媒体 ID：同一张图上传两次得到两个 ID，但上游看到的是同一张图。
type InputIdentity struct {
	Order int
	Kind  string
	Role  string
	// Ref 是内容身份，形如 `sum:<校验和>` / `media:<ID>`（取不到校验和时退化）/ `voice:<码>` / `material:<码>`。
	Ref     string
	RangeMs []int
}

// HashInput 是算内容哈希所需的全部事实。
type HashInput struct {
	ModelCode     string
	OperationCode string
	// Prompt 是有效提示词（上游文本 + 自身 prompt + 素材词，见 EffectivePrompt）。
	Prompt string
	// Params 是用户参数（可含 _snapshot，会被剔掉）。
	Params json.RawMessage
	Inputs []InputIdentity
	// DurationSec / Count 是受理单独收的两个量（不一定在 Params 里）：时长与张数都改变产出与花费，
	// 必须进哈希，否则"5 秒"与"10 秒"会被当成同一件事拦下。Count 小于 1 按 1。
	DurationSec int
	Count       int
}

// ContentHash 算内容哈希（64 位十六进制）。
//
// 口径：规格版本 | 模型 | 操作 | 归一化提示词 | 规范化参数 | 按顺序的输入内容身份。
// 空白差异、参数键顺序、空值、私有键、易变键都不改变哈希；提示词改一个字、换一张参考图、
// 改时长或画幅一定改变哈希。
func ContentHash(in HashInput) string {
	h := sha256.New()
	put := func(parts ...string) {
		for _, p := range parts {
			h.Write([]byte(p))
			h.Write([]byte{0}) // 分隔符：避免 "ab"+"c" 与 "a"+"bc" 拼出同一串
		}
	}
	count := in.Count
	if count < 1 {
		count = 1
	}
	put(HashSpec, in.ModelCode, in.OperationCode, NormalizeText(in.Prompt), CanonicalParams(in.Params),
		strconv.Itoa(in.DurationSec), strconv.Itoa(count))

	ins := append([]InputIdentity(nil), in.Inputs...)
	sort.SliceStable(ins, func(i, j int) bool { return ins[i].Order < ins[j].Order })
	for _, x := range ins {
		put("in", x.Kind, x.Role, x.Ref, rangeKey(x.RangeMs))
	}
	return hex.EncodeToString(h.Sum(nil))
}

func rangeKey(r []int) string {
	if len(r) != 2 {
		return ""
	}
	return strconv.Itoa(r[0]) + "-" + strconv.Itoa(r[1])
}

// NormalizeText 把任意空白（含换行、全角空格）折叠成一个半角空格并去掉两端空白。
func NormalizeText(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// CanonicalParams 把用户参数规范化成稳定的 JSON 文本：
// 去掉私有键 / 易变键 / prompt（已在有效提示词里）/ 空值，键排序，数字保持原文。
func CanonicalParams(raw json.RawMessage) string {
	if len(bytes.TrimSpace(raw)) == 0 {
		return ""
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber() // 数字保持原文：5 与 5.0 不做合并，但前端同一控件每次发的形态一致
	var v any
	if err := dec.Decode(&v); err != nil {
		// 解不开就退化成归一化文本：至少"同样的字节得到同样的哈希"。
		return NormalizeText(string(raw))
	}
	if m, ok := v.(map[string]any); ok {
		for k := range m {
			if strings.HasPrefix(k, "_") || volatileKeys[k] || k == "prompt" {
				delete(m, k)
			}
		}
	}
	v = pruneEmpty(v)
	if isEmpty(v) {
		return ""
	}
	out, err := json.Marshal(v) // map 的键由 encoding/json 排序
	if err != nil {
		return NormalizeText(string(raw))
	}
	return string(out)
}

// pruneEmpty 递归去掉对象里值为空的键（null、空串、空数组、空对象）。
// false 与 0 是有意义的值，保留；数组里的元素**不删**（位置有意义），只递归清理其中的对象。
func pruneEmpty(v any) any {
	switch t := v.(type) {
	case map[string]any:
		for k, x := range t {
			t[k] = pruneEmpty(x)
			if isEmpty(t[k]) {
				delete(t, k)
			}
		}
		return t
	case []any:
		for i, x := range t {
			t[i] = pruneEmpty(x)
		}
		return t
	}
	return v
}

func isEmpty(v any) bool {
	switch t := v.(type) {
	case nil:
		return true
	case string:
		return strings.TrimSpace(t) == ""
	case map[string]any:
		return len(t) == 0
	case []any:
		return len(t) == 0
	}
	return false
}
