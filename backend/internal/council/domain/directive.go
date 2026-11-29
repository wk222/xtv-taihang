package domain

import (
	"strconv"
	"strings"
)

// Directive 是正文里的一行会商指令，用来临时改这一次会的参数：
//
//	@会商 轮数=2 模型=ds4 评审=编剧,导演
//
// 指令行可以写在节点自己的提示词里，也可以写在任何一个上游文本节点里；解析后整行从输入里去掉
// （它是给系统看的，不是评审的内容）。不认识的键忽略，写错的值忽略（用设置里的默认）。
type Directive struct {
	Found   bool
	Rounds  int
	Model   string
	Critics []string
}

const directiveMark = "会商"

// ParseDirective 取出并去掉全部会商指令行；多行指令后面的覆盖前面的。
func ParseDirective(text string) (string, Directive) {
	var d Directive
	lines := strings.Split(text, "\n")
	kept := make([]string, 0, len(lines))
	for _, line := range lines {
		rest, ok := directiveBody(line)
		if !ok {
			kept = append(kept, line)
			continue
		}
		d.Found = true
		for _, tok := range strings.FieldsFunc(rest, func(r rune) bool { return r == ' ' || r == '\t' || r == '　' }) {
			k, v, ok := splitKV(tok)
			if !ok {
				continue
			}
			switch k {
			case "轮数", "轮":
				if n, err := strconv.Atoi(v); err == nil && n > 0 {
					d.Rounds = n
				}
			case "模型":
				d.Model = v
			case "评审", "角色":
				d.Critics = ParseCritics(v)
			}
		}
	}
	return strings.Join(kept, "\n"), d
}

// directiveBody 判断一行是不是指令行（行首是 @会商 / ＠会商），是就返回后面的参数部分。
func directiveBody(line string) (string, bool) {
	t := strings.TrimSpace(line)
	for _, at := range []string{"@", "＠"} {
		if rest, ok := strings.CutPrefix(t, at+directiveMark); ok {
			return rest, true
		}
	}
	return "", false
}

func splitKV(tok string) (k, v string, ok bool) {
	i := strings.IndexAny(tok, "=＝:：")
	if i <= 0 {
		return "", "", false
	}
	// 取到的分隔符可能是多字节字符（＝ ： 各占 3 字节），按符号本身的长度跳过。
	sep := []rune(tok[i:])[0]
	k = strings.TrimSpace(tok[:i])
	v = strings.TrimSpace(tok[i+len(string(sep)):])
	return k, v, k != "" && v != ""
}

// Apply 把指令叠到配置上（指令里写了的才覆盖）。
func (d Directive) Apply(c Config) Config {
	if d.Rounds > 0 {
		c.Rounds = min(d.Rounds, MaxRounds)
	}
	if d.Model != "" {
		c.Model = d.Model
	}
	if len(d.Critics) > 0 {
		c.Critics = d.Critics
	}
	return c
}
