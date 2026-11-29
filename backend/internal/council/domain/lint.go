package domain

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
)

// 提示词机检：把我们踩过的"必然出事"的写法在花钱前拦下。
//
// 移植自 kennel-studio/lib/kennel/prompt_lint.py（纯函数、不联网、不调模型、免费），
// 规则与提示语保持一致，并有一份由那份 Python 实现生成的黄金样本对拍（lint_test.go）。
// 每条规则对应一次真实的翻车：
//
//   - dialogue_in_quotes：提示词里把台词写在引号里，视频模型会把它当屏幕文字画成字幕；
//   - no_subtitle_rule_missing：开头或结尾没有「无字幕」声明，模型会自作主张加字幕；
//   - hang_pose_risk：写了「探头 / 扒着栏杆 / 前爪搭在围栏」之类，狗会悬浮挂在栏杆上；
//   - lipsync_not_demanded：用了参考音频却没要求说话者持续开合嘴，会闭嘴出声。
//
// 规则只按文字判断，不看画面。
//
// ⚠️ 与 Python 原版的两处差异都是为了「行为一致」而不是「写法一致」：
//   - Python 的 str 按**码点**切片，这里一律转成 []rune 再切（含 emoji 等非 BMP 字符不会被劈开）；
//   - Python 的 `\s` / `\d` 是 Unicode 版（全角空格、全角数字也算），RE2 的是 ASCII 版，
//     所以这里显式写成 `[\s\p{Z}…]` / `\p{Nd}`。

// Hit 是一条机检命中。
type Hit struct {
	Code   string
	Detail string
}

const (
	lintHead  = 220 // 开头这么多字内要有「无字幕」声明
	lintTail  = 160 // 结尾这么多字内要再声明一次
	negWindow = 60  // 否定词必须出现在命中词前这么多字内、且在同一分句内才算"被否定"

	// 分句边界：否定词只在同一分句内有效（"、"并列的清单项共用一个否定词）。
	clauseDelims = "。；;！？!?，,\n"
)

var (
	negationRe  = regexp.MustCompile(`不要|不能|不得|不许|禁止|绝不|严禁|避免|没有|无|别|不`)
	subtitleNeg = regexp.MustCompile(`(无|零|没有|不出现|不要|禁止|不能|不得|绝不|严禁|干净)[^。；\n]{0,24}字幕|字幕[^。；\n]{0,12}(禁令|禁止|不出现|一律不)`)
	audioHint   = regexp.MustCompile(`参考音频|音频[\s\p{Z}\x{85}\x{1c}-\x{1f}]*\p{Nd}|旁白音`)
	mouthHint   = regexp.MustCompile(`张嘴|开合|对口型|口型|嘴巴`)

	hangWords = []string{"探头", "扒着", "扒在", "趴在栏", "趴在围栏", "搭在栏", "搭在围栏", "挂在栏", "挂在围栏",
		"前爪搭", "扒栏", "悬空", "悬浮", "漂浮"}

	quoteRes = func() []*regexp.Regexp {
		pairs := [][2]string{{"「", "」"}, {"『", "』"}, {"“", "”"}, {`"`, `"`}, {"‘", "’"}}
		out := make([]*regexp.Regexp, 0, len(pairs))
		for _, p := range pairs {
			l, r := regexp.QuoteMeta(p[0]), regexp.QuoteMeta(p[1])
			out = append(out, regexp.MustCompile(l+`([^`+l+r+`\n]{2,60})`+r))
		}
		return out
	}()
)

// isPySpace 与 Python str.isspace() 同一口径（比 unicode.IsSpace 多 0x1c~0x1f）。
func isPySpace(r rune) bool { return unicode.IsSpace(r) || (r >= 0x1c && r <= 0x1f) }

// hanCount 数汉字（U+4E00~U+9FFF）。
func hanCount(s string) int {
	n := 0
	for _, r := range s {
		if r >= 0x4e00 && r <= 0x9fff {
			n++
		}
	}
	return n
}

func runePrefix(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// quotedDialogue 取出引号里的台词：至少 2 个汉字才算（纯英文数字如 "720p"、图号引用不算）。
func quotedDialogue(text string) []string {
	var out []string
	for _, re := range quoteRes {
		for _, m := range re.FindAllStringSubmatch(text, -1) {
			if hanCount(m[1]) >= 2 {
				out = append(out, m[1])
			}
		}
	}
	return out
}

// negated 命中词是否被否定：只看词前 negWindow 个字里、最后一个分句。
func negated(text []rune, start int) bool {
	before := text[max(0, start-negWindow):start]
	cut := 0
	for i := len(before) - 1; i >= 0; i-- {
		if strings.ContainsRune(clauseDelims, before[i]) {
			cut = i + 1
			break
		}
	}
	return negationRe.MatchString(string(before[cut:]))
}

// hangRisk 找出以肯定语气出现的悬空类词（同一个词只要有一处没被否定就算）。
func hangRisk(text []rune) []string {
	var risky []string
	for _, w := range hangWords {
		wr := []rune(w)
	scan:
		for i := 0; i+len(wr) <= len(text); {
			for j, c := range wr {
				if text[i+j] != c {
					i++
					continue scan
				}
			}
			if !negated(text, i) {
				risky = append(risky, w)
				break
			}
			i += len(wr) // 与 Python finditer 一致：命中后从词尾继续，不重叠
		}
	}
	return risky
}

// Lint 返回命中的规则；空表示通过。
func Lint(text string) []Hit {
	var hits []Hit
	if strings.TrimFunc(text, isPySpace) == "" {
		return hits
	}
	runes := []rune(text)

	if quoted := quotedDialogue(text); len(quoted) > 0 {
		sample := make([]string, 0, 3)
		for _, q := range quoted[:min(3, len(quoted))] {
			sample = append(sample, "「"+runePrefix(q, 12)+"」")
		}
		hits = append(hits, Hit{"dialogue_in_quotes",
			fmt.Sprintf("提示词里有引号台词 %s：视频模型会把它画成字幕。台词只放参考音频里，提示词写「谁对口型」，不要写出内容",
				strings.Join(sample, "、"))})
	}

	if !subtitleNeg.MatchString(string(runes[:min(lintHead, len(runes))])) {
		hits = append(hits, Hit{"no_subtitle_rule_missing",
			fmt.Sprintf("开头 %d 字内没有「无字幕」声明：把禁令放最前面，模型才会优先遵守", lintHead)})
	}
	if !subtitleNeg.MatchString(string(runes[max(0, len(runes)-lintTail):])) {
		hits = append(hits, Hit{"no_subtitle_rule_missing",
			fmt.Sprintf("结尾 %d 字内没有再次声明「无字幕」：首尾各写一次", lintTail)})
	}

	if risky := hangRisk(runes); len(risky) > 0 {
		hits = append(hits, Hit{"hang_pose_risk",
			fmt.Sprintf("出现了肯定语气的「%s」：容易生成狗悬浮挂在栏杆上。改成「四脚着地站在地面」，并明确「不把前爪搭在栏杆上」",
				strings.Join(risky, "、"))})
	}

	if audioHint.MatchString(text) && !mouthHint.MatchString(text) {
		hits = append(hits, Hit{"lipsync_not_demanded",
			"用了参考音频却没写嘴型要求：加上「说话者嘴巴持续明显开合对口型，不能闭嘴出声」"})
	}
	return hits
}

// BuildReport 按严重度把命中分成错误 / 警告。
func BuildReport(hits []Hit, mode string) LintReport {
	rep := LintReport{Errors: []LintIssue{}, Warnings: []LintIssue{}}
	mode = NormalizeLintMode(mode)
	for _, h := range hits {
		is := LintIssue{Code: h.Code, Message: h.Detail}
		switch mode {
		case LintEnforce:
			rep.Errors = append(rep.Errors, is)
		case LintWarn:
			rep.Warnings = append(rep.Warnings, is)
		}
	}
	return rep
}

// LintPlan 机检一份方案并按严重度成报告（引擎与闸门共用）。
func LintPlan(text, mode string) LintReport {
	if NormalizeLintMode(mode) == LintOff {
		return BuildReport(nil, mode)
	}
	return BuildReport(Lint(text), mode)
}
