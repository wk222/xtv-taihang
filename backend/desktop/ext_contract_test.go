package desktop

// 外部智能体网关的路由是给 AgentGo 之类的机器客户端用的，前端不调，也就不进 OpenAPI 契约。
// 用 init 往契约测试的白名单里登记，免得去改上游的 contract_test.go。
func init() {
	const why = "外部智能体网关（太行二开）：机器客户端用，前端不调，清单由 /ext/tools/manifest 自描述"
	for _, route := range []string{
		"GET /ext/tools/manifest",
		"POST /ext/tools/{}",
		"GET /ext/skills",
		"GET /ext/skills/{}/SKILL.md",
		"GET /projects/{}/validate-canvas",
	} {
		notInContract[route] = why
	}
}
