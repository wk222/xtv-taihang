package desktop

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"

	"github.com/go-chi/chi/v5"

	canvasapp "github.com/li904338203/xtv/backend/internal/canvas/app"
	canvasdomain "github.com/li904338203/xtv/backend/internal/canvas/domain"
	"github.com/li904338203/xtv/backend/internal/transport/errcode"
	"github.com/li904338203/xtv/backend/internal/transport/httpx"
)

// 【太行二开】外部智能体工具网关（给 AgentGo 之类的外部智能体用）。
//
// 做什么：把「建项目 / 读画布 / 改画布 / 估价 / 提交生成 / 查进度」这几件事收成一组 `xtv_*` 工具，
// 一个接口 `POST /api/v1/ext/tools/{name}` 执行，一个接口 `GET /api/v1/ext/tools/manifest` 吐出
// AgentGo 能直接读的 `tools.json`（HTTP 声明式工具）。工具表只有这一份：清单和执行都从它出，不会两边漂。
//
// 为什么不是把 xtv 的智能体循环换成 AgentGo 的：xtv 的循环绑着付费闸门、挂起恢复、计划卡这些界面语义，
// AgentGo 当大脑时只需要「手」——这些手就是下面这些工具。
//
// 安全边界不变：
//   - 提交生成走 `POST /generations`（与画布按钮同一入口），付费闸门照常拦下：视频停在「等待批准」，
//     批准只在界面里点，这里没有批准工具。
//   - 画布写入以 MCP 操作者落账（节点上记 origin.kind=mcp），和站内 Agent、人手改的节点互不可改。
//   - AgentGo 声明工具的 URL 是写死的（模型只给参数），所以项目 ID 放在参数里，不放在路径里。

const (
	extToolPrefix = "xtv_"
	// extGrantID 是本机外部客户端的固定授权号。canvas 域只把它当逻辑外键、不读 mcp_* 表（迁移 00052）。
	extGrantID     = 1
	extClientName  = "AgentGo"
	extMaxBodySize = 1 << 20
)

type extTool struct {
	Name        string
	Description string
	Risk        string // 与 AgentGo 的风险词汇一致：low / medium / high
	Mutating    bool
	Params      map[string]any
	run         func(g *extGateway, r *http.Request, args json.RawMessage) (any, error)
}

type extGateway struct {
	canvas *canvasapp.Service
	router http.Handler // 整个路由（含本机身份中间件）：转发类工具复用既有接口，不另写业务
	userID int64
	wsID   int64
	tools  []extTool
}

func newExtGateway(canvas *canvasapp.Service, ws, user int64) *extGateway {
	g := &extGateway{canvas: canvas, userID: user, wsID: ws}
	g.tools = extToolTable()
	return g
}

func obj(props map[string]any, required ...string) map[string]any {
	m := map[string]any{"type": "object", "properties": props}
	if len(required) > 0 {
		m["required"] = required
	}
	return m
}

func str(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }

func extToolTable() []extTool {
	pid := str("项目 ID（xtv_list_projects 或 xtv_create_project 返回的 id）")
	return []extTool{
		{Name: "list_projects", Risk: "low",
			Description: "列出画布项目（最近的在前）。",
			Params:      obj(map[string]any{"limit": map[string]any{"type": "integer", "description": "条数，默认 20"}}),
			run: func(g *extGateway, r *http.Request, a json.RawMessage) (any, error) {
				var in struct {
					Limit int `json:"limit"`
				}
				_ = json.Unmarshal(a, &in)
				if in.Limit <= 0 || in.Limit > 100 {
					in.Limit = 20
				}
				return g.forward(r, http.MethodGet, "/projects?limit="+itoa(int64(in.Limit)), nil)
			}},
		{Name: "create_project", Risk: "medium", Mutating: true,
			Description: "新建一个空画布项目，返回项目 id。",
			Params:      obj(map[string]any{"name": str("项目名")}, "name"),
			run: func(g *extGateway, r *http.Request, a json.RawMessage) (any, error) {
				return g.forward(r, http.MethodPost, "/projects", a)
			}},
		{Name: "read_canvas", Risk: "low",
			Description: "读取项目画布：节点、连线与各节点参数。改画布前先读一遍，新建节点会得到服务端分配的 id。",
			Params:      obj(map[string]any{"projectId": pid}, "projectId"),
			run: func(g *extGateway, r *http.Request, a json.RawMessage) (any, error) {
				id, err := extProjectID(a)
				if err != nil {
					return nil, err
				}
				return g.forward(r, http.MethodGet, "/projects/"+id, nil)
			}},
		{Name: "validate_canvas", Risk: "low",
			Description: "对画布做确定性工作流校验（缺口 B）：检查评审会连线、首尾帧输入、时长匹配与多镜头入时间线。",
			Params:      obj(map[string]any{"projectId": pid}, "projectId"),
			run: func(g *extGateway, r *http.Request, a json.RawMessage) (any, error) {
				id, err := extProjectID(a)
				if err != nil {
					return nil, err
				}
				return g.forward(r, http.MethodGet, "/projects/"+id+"/validate-canvas", nil)
			}},
		{Name: "canvas_apply", Risk: "medium", Mutating: true,
			Description: "按操作修改画布：add_node / update_node / move_node / add_edge / add_frame / set_frame_members。" +
				"新节点 id 由服务端分配并在结果里返回；同批后续操作可用 ref:xxx 引用本批新建的节点。" +
				"只能修改自己（本工具）新建且用户没动过的节点，其他节点请在旁边新建。不能删除节点。",
			Params: obj(map[string]any{
				"projectId": pid,
				"ops": map[string]any{"type": "array", "minItems": 1, "maxItems": 200, "description": "操作数组，每项至少有 kind",
					"items": map[string]any{"type": "object", "properties": map[string]any{
						"kind": map[string]any{"type": "string",
							"enum": []string{"add_node", "update_node", "move_node", "add_edge", "add_frame", "set_frame_members"}},
						"nodeId":   str("被操作的节点 ID，或本批的 ref:xxx"),
						"ref":      str("给本批新建的节点起名，形如 ref:xxx"),
						"node":     map[string]any{"type": "object", "description": "add_node：{type, title, params}"},
						"patch":    map[string]any{"type": "object", "description": "update_node：只允许 title 与 params（merge patch）"},
						"edge":     map[string]any{"type": "object", "description": "add_edge：{source, target, order}"},
						"frame":    map[string]any{"type": "object", "description": "add_frame / set_frame_members"},
						"position": map[string]any{"type": "object"},
					}, "required": []string{"kind"}}},
			}, "projectId", "ops"),
			run: (*extGateway).canvasApply},
		{Name: "estimate", Risk: "low",
			Description: "给一次生成估价（不提交、不花钱）。参数同 xtv_generate。",
			Params:      generateParams(pid),
			run: func(g *extGateway, r *http.Request, a json.RawMessage) (any, error) {
				return g.forward(r, http.MethodPost, "/generations/estimate", a)
			}},
		{Name: "generate", Risk: "high", Mutating: true,
			Description: "对画布上的一个节点提交生成。视频会停在「等待批准」（status=awaiting_approval），" +
				"由用户在界面里核对并批准才会真正提交上游、产生费用：你没有批准的工具，不要重复提交同样的生成。" +
				"视频必须同时给 durationSec 和 params.duration，两者是同一个数。" +
				"提交后用 xtv_generation_status 查进度，不要高频轮询。",
			Params: generateParams(pid),
			run: func(g *extGateway, r *http.Request, a json.RawMessage) (any, error) {
				return g.forward(r, http.MethodPost, "/generations", a)
			}},
		{Name: "generation_status", Risk: "low",
			Description: "查一次生成的状态与产出（awaiting_approval / queued / running / succeeded / failed / canceled）。",
			Params:      obj(map[string]any{"generationId": str("xtv_generate 返回的 id")}, "generationId"),
			run: func(g *extGateway, r *http.Request, a json.RawMessage) (any, error) {
				var in struct {
					GenerationID string `json:"generationId"`
				}
				if err := json.Unmarshal(a, &in); err != nil || !isDigits(in.GenerationID) {
					return nil, httpx.Errf(errcode.InvalidArgument, "generationId 必须是数字字符串")
				}
				return g.forward(r, http.MethodGet, "/generations/"+in.GenerationID, nil)
			}},
		{Name: "qc_inspect", Risk: "high", Mutating: true,
			Description: "对已出片视频运行产后质检（抽帧联系表 + 物理机检 + 视觉打分），并在多候选中标出最佳推荐。视觉打分可能调用付费模型；它不是视频生成本身，但仍要按会产生模型费用对待。",
			Params: obj(map[string]any{
				"generationId": str("xtv_generate 返回的 id"),
				"visionModel":  str("可选：指定视觉评分模型 code"),
			}, "generationId"),
			run: func(g *extGateway, r *http.Request, a json.RawMessage) (any, error) {
				var in struct {
					GenerationID string `json:"generationId"`
					VisionModel  string `json:"visionModel"`
				}
				if err := json.Unmarshal(a, &in); err != nil || !isDigits(in.GenerationID) {
					return nil, httpx.Errf(errcode.InvalidArgument, "generationId 必须是数字字符串")
				}
				body, _ := json.Marshal(map[string]string{"visionModel": in.VisionModel})
				return g.forward(r, http.MethodPost, "/generations/"+in.GenerationID+"/qc/inspect", body)
			}},
		{Name: "qc_detail", Risk: "low",
			Description: "查看某次出片的质检结果、视觉评分、推荐候选与人工审片状态。",
			Params:      obj(map[string]any{"generationId": str("xtv_generate 返回的 id")}, "generationId"),
			run: func(g *extGateway, r *http.Request, a json.RawMessage) (any, error) {
				var in struct {
					GenerationID string `json:"generationId"`
				}
				if err := json.Unmarshal(a, &in); err != nil || !isDigits(in.GenerationID) {
					return nil, httpx.Errf(errcode.InvalidArgument, "generationId 必须是数字字符串")
				}
				return g.forward(r, http.MethodGet, "/generations/"+in.GenerationID+"/qc", nil)
			}},
		extAPITool(), // 脚本 / 分组 / 时间线 / 智能剪辑 / 导演台：白名单转发（ext_tools_api.go）
	}
}

func generateParams(pid map[string]any) map[string]any {
	return obj(map[string]any{
		"projectId":      pid,
		"nodeId":         str("要生成的画布节点 id（先用 xtv_canvas_apply 建好）"),
		"operation":      str("操作码，例如 text2video / text2image / text2text"),
		"modelCode":      str("模型代号"),
		"durationSec":    map[string]any{"type": "integer", "description": "视频时长（秒）；与 params.duration 必须相同"},
		"count":          map[string]any{"type": "integer", "description": "张数，默认 1"},
		"text":           str("提示词"),
		"params":         map[string]any{"type": "object", "description": "模型参数，如 aspect_ratio、duration"},
		"inputs":         map[string]any{"type": "object", "description": "输入引用"},
		"idempotencyKey": str("幂等键（可选）：同一键重复提交只受理一次"),
	}, "projectId", "nodeId", "operation", "modelCode")
}

// ---------------------------------------------------------------- 执行

func (g *extGateway) find(name string) (extTool, bool) {
	name = strings.TrimPrefix(name, extToolPrefix)
	for _, t := range g.tools {
		if t.Name == name {
			return t, true
		}
	}
	return extTool{}, false
}

func (g *extGateway) canvasApply(r *http.Request, a json.RawMessage) (any, error) {
	var in struct {
		ProjectID string            `json:"projectId"`
		Ops       []canvasdomain.Op `json:"ops"`
		BatchID   string            `json:"batchId"`
	}
	if err := json.Unmarshal(a, &in); err != nil {
		return nil, httpx.Errf(errcode.InvalidArgument, "参数不是合法的对象")
	}
	pid, ok := parseID(in.ProjectID)
	if !ok {
		return nil, httpx.Errf(errcode.InvalidArgument, "projectId 必须是数字字符串")
	}
	if len(in.Ops) == 0 {
		return nil, httpx.Errf(errcode.InvalidArgument, "ops 不能为空")
	}
	batch := in.BatchID
	if batch == "" {
		batch = "ext:" + randHex(8)
	}
	res, err := g.canvas.ApplyOps(r.Context(), canvasapp.ApplyOpsInput{
		WorkspaceID: g.wsID, ProjectID: pid, BatchID: batch, Ops: in.Ops,
		Actor: canvasdomain.Actor{Kind: canvasdomain.ActorMCP, UserID: g.userID, GrantID: extGrantID, ClientName: extClientName},
	})
	if errors.Is(err, canvasdomain.ErrNotOwned) {
		return nil, httpx.Errf(errcode.InvalidArgument, "该节点不是你新建的或用户已改过，不能改它；请在旁边新建一个节点")
	}
	if err != nil {
		return nil, err
	}
	ids := res.NodeIDs
	if ids == nil {
		ids = []string{}
	}
	return map[string]any{"nodeIds": ids, "fromVersion": res.FromVersion, "toVersion": res.ToVersion, "replayed": res.Replayed}, nil
}

// forward 把请求交给整个路由（走本机身份中间件与各接口自己的校验），成功返回解出的 JSON，失败还原成 httpx 错误。
func (g *extGateway) forward(r *http.Request, method, path string, body []byte, extraHeaders ...string) (any, error) {
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	// ⚠️ 必须清掉 chi 的路由上下文：chi 看到请求里已有路由上下文就沿用它（上一次匹配剩下的路径），
	// 转发出去的请求会一律 404。
	ctx := context.WithValue(context.WithoutCancel(r.Context()), chi.RouteCtxKey, nil)
	req := httptest.NewRequest(method, "/api/v1"+path, rd).WithContext(ctx)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
		// 幂等键走头：从参数里挑出来
		var k struct {
			Key string `json:"idempotencyKey"`
		}
		if json.Unmarshal(body, &k) == nil && k.Key != "" {
			req.Header.Set("Idempotency-Key", k.Key)
		}
	}
	for i := 0; i+1 < len(extraHeaders); i += 2 {
		req.Header.Set(extraHeaders[i], extraHeaders[i+1])
	}
	for _, h := range []string{"Authorization", "X-Workspace-Id"} {
		if v := r.Header.Get(h); v != "" {
			req.Header.Set(h, v)
		}
	}
	rec := httptest.NewRecorder()
	g.router.ServeHTTP(rec, req)
	raw := rec.Body.Bytes()
	if rec.Code < 200 || rec.Code >= 300 {
		return nil, &extHTTPError{status: rec.Code, body: strings.TrimSpace(string(raw))}
	}
	var out any
	if len(bytes.TrimSpace(raw)) == 0 {
		return map[string]any{"ok": true}, nil
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return string(raw), nil
	}
	return out, nil
}

type extHTTPError struct {
	status int
	body   string
}

func (e *extHTTPError) Error() string { return e.body }

func extProjectID(a json.RawMessage) (string, error) {
	var in struct {
		ProjectID string `json:"projectId"`
	}
	if err := json.Unmarshal(a, &in); err != nil || !isDigits(in.ProjectID) {
		return "", httpx.Errf(errcode.InvalidArgument, "projectId 必须是数字字符串")
	}
	return in.ProjectID, nil
}

func isDigits(s string) bool {
	if s == "" || len(s) > 20 {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

func parseID(s string) (int64, bool) {
	if !isDigits(s) {
		return 0, false
	}
	var v int64
	for _, c := range s {
		v = v*10 + int64(c-'0')
		if v < 0 {
			return 0, false
		}
	}
	return v, v > 0
}

func randHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// ---------------------------------------------------------------- 路由与清单

func (g *extGateway) mount(r chi.Router) {
	r.Get("/ext/tools/manifest", g.manifest)
	r.Post("/ext/tools/{name}", g.exec)
	mountExtSkills(r)
}

func (g *extGateway) exec(w http.ResponseWriter, r *http.Request) {
	t, ok := g.find(chi.URLParam(r, "name"))
	if !ok {
		httpx.Fail(w, r, httpx.Errf(errcode.NotFound, "没有这个工具"))
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, extMaxBodySize))
	if err != nil {
		httpx.Fail(w, r, httpx.Errf(errcode.InvalidArgument, "读取请求体失败"))
		return
	}
	if len(bytes.TrimSpace(body)) == 0 {
		body = []byte("{}")
	}
	out, err := t.run(g, r, body)
	var he *extHTTPError
	if errors.As(err, &he) {
		// 被转发接口的错误原样带回（状态码 + 正文），AgentGo 会把它读给模型：409 = 已有同样的生成在等批准，等。
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(he.status)
		_, _ = io.WriteString(w, he.body)
		return
	}
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	writeJSON(w, out)
}

// manifest 吐出 AgentGo 的 tools.json（HTTP 声明式工具）。base 默认取请求的主机，可用 ?base= 覆盖。
func (g *extGateway) manifest(w http.ResponseWriter, r *http.Request) {
	base := strings.TrimRight(r.URL.Query().Get("base"), "/")
	if base == "" {
		base = "http://" + r.Host
	}
	if u, err := url.Parse(base); err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		httpx.Fail(w, r, httpx.Errf(errcode.InvalidArgument, "base 必须是 http(s) 地址"))
		return
	}
	writeJSON(w, g.manifestFor(base))
}

func (g *extGateway) manifestFor(base string) map[string]any {
	tools := make([]map[string]any, 0, len(g.tools))
	for _, t := range g.tools {
		timeout := 30
		switch t.Name {
		case "generate":
			timeout = 60 // 受理时要报价、落节点、过闸门
		case "api":
			timeout = 300 // 智能剪辑规划 / 翻译、脚本生成要同步调模型（AgentGo 的上限是 5 分钟）
		}
		tools = append(tools, map[string]any{
			"name": extToolPrefix + t.Name, "description": t.Description, "parameters": t.Params,
			"backend": "http", "risk": t.Risk, "mutating": t.Mutating,
			"http": map[string]any{
				"url": base + "/api/v1/ext/tools/" + t.Name, "method": "POST",
				"timeout_seconds": timeout, "max_response_bytes": extMaxBodySize / 4,
			},
			"note": "由 xtv 生成（GET /api/v1/ext/tools/manifest），不要手改",
		})
	}
	return map[string]any{"version": 1, "tools": tools}
}
