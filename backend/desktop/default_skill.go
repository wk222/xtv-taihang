package desktop

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
)

// 【太行二开】新建 Agent 会话时默认带上技能 taihang_base（太行创作规则）。
//
// 上游建会话只认请求里的 skillCode，没带就是没有技能，模型对「有哪些技能、提示词机检怎么写、参数怎么写」一无所知。
// 这里在 HTTP 层补一个默认值：只对「通用场景、没指定技能」的建会话请求生效；用户选了技能或营销场景一律不动。
// 不改上游文件：只在已登记的 assemble.go 里 r.Use 一行。

const createSessionPath = "/api/v1/agent/sessions"
const maxCreateSessionBody = 1 << 20

func defaultSkillMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && strings.TrimSuffix(r.URL.Path, "/") == createSessionPath && r.Body != nil {
			raw, err := io.ReadAll(io.LimitReader(r.Body, maxCreateSessionBody+1))
			_ = r.Body.Close()
			if err == nil && len(raw) <= maxCreateSessionBody {
				raw = withDefaultSkill(raw)
			}
			r.Body = io.NopCloser(bytes.NewReader(raw))
			r.ContentLength = int64(len(raw))
		}
		next.ServeHTTP(w, r)
	})
}

// withDefaultSkill 给建会话请求体补 skillCode；解析不了或不该补时原样返回。
func withDefaultSkill(raw []byte) []byte {
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil || m == nil {
		return raw
	}
	if code := jsonString(m["skillCode"]); code != "" {
		return raw
	}
	if scene := jsonString(m["scene"]); scene != "" && scene != "general" {
		return raw
	}
	m["skillCode"], _ = json.Marshal(baseSkillCode)
	out, err := json.Marshal(m)
	if err != nil {
		return raw
	}
	return out
}

func jsonString(v json.RawMessage) string {
	var s string
	if len(v) == 0 || json.Unmarshal(v, &s) != nil {
		return ""
	}
	return strings.TrimSpace(s)
}
