package desktop

import (
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/li904338203/xtv/backend/internal/transport/errcode"
	"github.com/li904338203/xtv/backend/internal/transport/httpx"
)

// 【太行二开】外部智能体网关：受限的「通用接口」工具 xtv_api。
//
// 为什么不一个接口一个工具：脚本 / 分镜、分组、时间线 / 渲染、智能剪辑、导演台一共几十个接口，
// 每个都写一个工具要维护几十份参数说明，而且它们本来就有自己的校验与错误信息。这里只做一件事：
// **白名单转发**——方法 + 路径必须命中下面表里的某一行，才交给整个路由（走本机身份与各接口自己的校验）。
//
// 白名单是唯一的「允许清单」：工具说明里的接口列表、校验、测试都从它出。
// 没列进来的一律拒绝，尤其是：批准 / 驳回、闸门策略、设置、管理端、直接提交生成（用 xtv_generate）、
// 项目与画布写入（用 xtv_canvas_apply）。新增接口时在这里加一行，并在测试里补一条。
//
// ⚠️ 其中有的接口会花「模型调用」的钱（智能剪辑规划 / 翻译、脚本生成）或产出视频任务（导演台构建）：
// 视频类仍然走付费闸门停在「等待批准」；文本类按各自模型的批准策略。工具风险定为 medium。

// extAPIEntry：一条允许的接口。Path 里 {id} 表示数字 ID，{kind} 表示小写字母 / 下划线。
type extAPIEntry struct {
	Method string
	Path   string
	Note   string
	re     *regexp.Regexp
}

var extAPIAllow = buildExtAPIAllow([]extAPIEntry{
	// 脚本与分镜
	{Method: "POST", Path: "/scripts", Note: "新建脚本"},
	{Method: "GET", Path: "/scripts/{id}", Note: "读脚本（含分镜）"},
	{Method: "PATCH", Path: "/scripts/{id}", Note: "改脚本"},
	{Method: "GET", Path: "/scripts/{id}/llm-calls", Note: "脚本的模型调用记录"},
	{Method: "GET", Path: "/projects/{id}/nodes/{id}/script", Note: "按画布节点找脚本"},
	{Method: "POST", Path: "/scripts/{id}/shots", Note: "加分镜"},
	{Method: "PUT", Path: "/scripts/{id}/shots/{id}", Note: "改分镜"},
	{Method: "DELETE", Path: "/scripts/{id}/shots/{id}", Note: "删分镜"},
	{Method: "POST", Path: "/scripts/{id}/shots/{id}/duplicate", Note: "复制分镜"},
	{Method: "POST", Path: "/scripts/{id}/shots/{id}/move", Note: "移动分镜"},
	{Method: "PUT", Path: "/scripts/{id}/shots/order", Note: "分镜重排"},
	{Method: "GET", Path: "/scripts/{id}/prompts", Note: "各分镜的提示词"},
	{Method: "PUT", Path: "/scripts/{id}/shots/{id}/prompts/{kind}", Note: "改某分镜某类提示词"},
	{Method: "GET", Path: "/scripts/{id}/export", Note: "导出脚本"},
	// 脚本素材（角色 / 场景 / 道具）
	{Method: "GET", Path: "/scripts/{id}/assets", Note: "脚本的素材列表"},
	{Method: "POST", Path: "/scripts/{id}/assets/reconcile", Note: "按分镜内容对账素材"},
	{Method: "POST", Path: "/scripts/{id}/shots/{id}/assets/{id}", Note: "把素材挂到分镜"},
	{Method: "PUT", Path: "/script-assets/{id}", Note: "改素材"},
	{Method: "PUT", Path: "/script-assets/{id}/media", Note: "给素材挂图片 / 视频"},
	{Method: "GET", Path: "/script-assets", Note: "素材库"},
	// 分组（批量生成）
	{Method: "POST", Path: "/scripts/{id}/groups", Note: "建生成分组"},
	{Method: "GET", Path: "/scripts/{id}/groups", Note: "脚本的分组列表"},
	{Method: "GET", Path: "/groups/{id}", Note: "读分组"},
	{Method: "GET", Path: "/projects/{id}/nodes/{id}/group", Note: "按画布节点找分组"},
	{Method: "PUT", Path: "/groups/{id}/items/{id}", Note: "改分组里的一项"},
	{Method: "POST", Path: "/groups/{id}/cancel", Note: "取消分组"},
	{Method: "POST", Path: "/groups/{id}/ungroup", Note: "解散分组"},
	// 时间线与渲染
	{Method: "POST", Path: "/timelines", Note: "新建时间线"},
	{Method: "GET", Path: "/timelines", Note: "时间线列表（query: projectId）"},
	{Method: "GET", Path: "/timelines/{id}", Note: "读时间线"},
	{Method: "PATCH", Path: "/timelines/{id}", Note: "改时间线基本信息"},
	{Method: "POST", Path: "/timelines/{id}/assemble", Note: "按画布 / 脚本自动装配时间线"},
	{Method: "PUT", Path: "/timelines/{id}/subtitles", Note: "保存字幕"},
	{Method: "PUT", Path: "/timelines/{id}/content", Note: "保存整份时间线内容"},
	{Method: "GET", Path: "/timelines/{id}/snapshots", Note: "历史快照"},
	{Method: "POST", Path: "/timelines/{id}/snapshots/{id}/restore", Note: "恢复快照"},
	{Method: "PATCH", Path: "/timelines/{id}/tracks/{id}", Note: "改轨道"},
	{Method: "POST", Path: "/timelines/{id}/tracks/{id}/clips", Note: "加片段"},
	{Method: "PATCH", Path: "/timelines/{id}/tracks/{id}/clips/{id}", Note: "改片段"},
	{Method: "DELETE", Path: "/timelines/{id}/tracks/{id}/clips/{id}", Note: "删片段"},
	{Method: "PATCH", Path: "/timelines/{id}/tracks/{id}/clips/{id}/trim", Note: "裁剪片段"},
	{Method: "POST", Path: "/timelines/{id}/tracks/{id}/clips/{id}/split", Note: "切开片段"},
	{Method: "PATCH", Path: "/timelines/{id}/tracks/{id}/clips/{id}/move", Note: "移动片段"},
	{Method: "POST", Path: "/timelines/{id}/renders", Note: "开始渲染（成片导出）"},
	{Method: "GET", Path: "/timelines/{id}/renders", Note: "渲染列表"},
	{Method: "GET", Path: "/renders/{id}", Note: "读渲染任务"},
	{Method: "POST", Path: "/renders/{id}/cancel", Note: "取消渲染"},
	// 智能剪辑
	{Method: "GET", Path: "/smartcut/config", Note: "智能剪辑配置"},
	{Method: "GET", Path: "/projects/{id}/smartcuts", Note: "项目的智能剪辑列表"},
	{Method: "POST", Path: "/projects/{id}/smartcuts", Note: "新建智能剪辑"},
	{Method: "POST", Path: "/projects/{id}/smartcuts/{id}/sync", Note: "同步画布素材"},
	{Method: "GET", Path: "/projects/{id}/smartcuts/{id}/inputs", Note: "可用输入素材"},
	{Method: "POST", Path: "/projects/{id}/smartcuts/{id}/plan", Note: "让模型出剪辑方案（会调模型）"},
	{Method: "POST", Path: "/projects/{id}/smartcuts/{id}/plan/{id}/apply", Note: "应用某次方案"},
	{Method: "POST", Path: "/projects/{id}/smartcuts/{id}/edit", Note: "按指令改剪辑（会调模型）"},
	{Method: "POST", Path: "/projects/{id}/smartcuts/{id}/translate", Note: "翻译字幕（会调模型）"},
	{Method: "GET", Path: "/projects/{id}/smartcuts/{id}/generations", Note: "该剪辑关联的生成"},
	{Method: "GET", Path: "/projects/{id}/smartcuts/{id}/clips/{id}/origin", Note: "片段来源"},
	// 导演台
	{Method: "GET", Path: "/director/build-config", Note: "导演台构建配置"},
	{Method: "POST", Path: "/projects/{id}/director-scenes/{id}/build", Note: "按导演场景构建画布 / 生成（视频仍过闸门）"},
})

func buildExtAPIAllow(in []extAPIEntry) []extAPIEntry {
	rep := strings.NewReplacer("{id}", `\d+`, "{kind}", `[a-z_]+`)
	for i := range in {
		in[i].re = regexp.MustCompile("^" + rep.Replace(in[i].Path) + "$")
	}
	return in
}

// extAPIMatch 判断「方法 + 规整后的路径」是否在白名单里。
func extAPIMatch(method, path string) bool {
	for _, e := range extAPIAllow {
		if e.Method == method && e.re.MatchString(path) {
			return true
		}
	}
	return false
}

// extAPIPath 规整并校验路径：必须以 / 开头；可带 /api/v1 前缀；不许查询串、编码、`..`、`//`、控制字符。
func extAPIPath(raw string) (string, bool) {
	p := strings.TrimSpace(raw)
	p = strings.TrimPrefix(p, "/api/v1")
	if !strings.HasPrefix(p, "/") || len(p) > 200 {
		return "", false
	}
	if strings.ContainsAny(p, "?#%\\") || strings.Contains(p, "..") || strings.Contains(p, "//") {
		return "", false
	}
	for _, c := range p {
		if c < 0x21 || c > 0x7e {
			return "", false
		}
	}
	return strings.TrimRight(p, "/"), true
}

func extAPIDescription() string {
	var b strings.Builder
	b.WriteString("调用 xtv 的脚本 / 分镜、分组、时间线与渲染、智能剪辑、导演台接口（白名单，其他一律拒绝）。" +
		"method + path 必须命中下表某一行（path 里的数字用真实 ID；查询参数放 query 对象，请求体放 body 对象）。" +
		"画布增改请用 xtv_canvas_apply，提交生成请用 xtv_generate；这里没有批准 / 设置 / 管理类接口。" +
		"视频类的产出仍会停在「等待批准」，不要重复提交。允许的接口：")
	for _, e := range extAPIAllow {
		b.WriteString("\n")
		b.WriteString(e.Method + " " + e.Path + " — " + e.Note)
	}
	return b.String()
}

func extAPITool() extTool {
	return extTool{Name: "api", Risk: "medium", Mutating: true,
		Description: extAPIDescription(),
		Params: obj(map[string]any{
			"method":         map[string]any{"type": "string", "enum": []string{"GET", "POST", "PUT", "PATCH", "DELETE"}},
			"path":           str("接口路径，如 /scripts/123/shots；不带查询串，不带域名"),
			"query":          map[string]any{"type": "object", "description": "查询参数（值为字符串 / 数字），可选"},
			"body":           map[string]any{"type": "object", "description": "请求体（JSON 对象），可选"},
			"idempotencyKey": str("幂等键（可选）：会作为 Idempotency-Key 请求头"),
		}, "method", "path"),
		run: (*extGateway).apiProxy,
	}
}

func (g *extGateway) apiProxy(r *http.Request, a json.RawMessage) (any, error) {
	var in struct {
		Method         string          `json:"method"`
		Path           string          `json:"path"`
		Query          map[string]any  `json:"query"`
		Body           json.RawMessage `json:"body"`
		IdempotencyKey string          `json:"idempotencyKey"`
	}
	if err := json.Unmarshal(a, &in); err != nil {
		return nil, httpx.Errf(errcode.InvalidArgument, "参数不是合法的对象")
	}
	method := strings.ToUpper(strings.TrimSpace(in.Method))
	path, ok := extAPIPath(in.Path)
	if !ok {
		return nil, httpx.Errf(errcode.InvalidArgument, "path 不合法：要以 / 开头，不能带查询串、编码、.. 或域名")
	}
	if !extAPIMatch(method, path) {
		return nil, httpx.Errf(errcode.PermissionDenied, "这个接口不在允许清单里："+method+" "+path+"（见工具说明里的接口列表）")
	}
	target := path
	if len(in.Query) > 0 {
		keys := make([]string, 0, len(in.Query))
		for k := range in.Query {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		q := url.Values{}
		for _, k := range keys {
			switch v := in.Query[k].(type) {
			case string:
				q.Set(k, v)
			case float64:
				q.Set(k, strconv.FormatFloat(v, 'f', -1, 64))
			case bool:
				if v {
					q.Set(k, "true")
				} else {
					q.Set(k, "false")
				}
			default:
				return nil, httpx.Errf(errcode.InvalidArgument, "query."+k+" 只能是字符串、数字或布尔")
			}
		}
		target += "?" + q.Encode()
	}
	var body []byte
	if (method != http.MethodGet && method != http.MethodDelete) || (len(in.Body) > 0 && string(in.Body) != "null") {
		body = in.Body
		if len(body) == 0 || string(body) == "null" {
			body = []byte("{}")
		}
	}
	var hdr []string
	if in.IdempotencyKey != "" {
		hdr = []string{"Idempotency-Key", in.IdempotencyKey}
	}
	return g.forward(r, method, target, body, hdr...)
}
