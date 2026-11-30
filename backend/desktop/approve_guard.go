package desktop

import (
	"crypto/subtle"
	"net/http"
	"os"
	"strings"

	"github.com/li904338203/xtv/backend/internal/transport/errcode"
	"github.com/li904338203/xtv/backend/internal/transport/httpx"
)

// 【太行二开】批准口令：把"花钱的决定"和"改花钱规则"锁在只有人知道的口令后面。
//
// 背景：桌面版 API 只走 Wails 资源服务，没有 TCP 监听，外部智能体够不着。但无窗口后端（headless）
// 监听本机端口，供 AgentGo 等外部智能体调用——同一个端口上，批准 / 驳回 / 改闸门策略 / 改设置
// 也都是开放的，外部智能体如果直接发 HTTP 就能自己批准自己的花费。网关清单里没有批准工具只是
// "不替它登记"，挡不住它自己拼请求。
//
// 做法：环境变量 XTV_APPROVE_SECRET 非空时，下面这些写操作必须带请求头 X-Xtv-Approve-Secret：
//   - POST /api/v1/generations/{id}/approve、/reject
//   - /api/v1/gate/ 下的所有写操作（策略的增删改）
//   - PUT /api/v1/settings（里面有预算、过期、评审会等闸门相关的键）
//
// 口令只由启动无窗口后端的人设置，不出现在任何网关清单、技能或工具参数里；转发类工具只带
// Authorization 与 X-Workspace-Id 两个头，所以外部智能体即使在工具参数里塞口令也到不了这里。
// 不设口令（桌面版、测试、没有外部智能体的场合）时完全不拦，行为与以前一致。
//
// ⚠️ 边界：口令防的是"拿不到口令的外部智能体"。同一台机器上能读你环境变量 / 进程内存的程序，
// 以及能直接改数据库的程序，它防不住——那是操作系统账户层面的事。

const approveSecretHeader = "X-Xtv-Approve-Secret"

// approveGuardFromEnv 读 XTV_APPROVE_SECRET 构造中间件；没设就是空操作。
func approveGuardFromEnv() func(http.Handler) http.Handler {
	return newApproveGuard(os.Getenv("XTV_APPROVE_SECRET"))
}

func newApproveGuard(secret string) func(http.Handler) http.Handler {
	if secret == "" {
		return func(next http.Handler) http.Handler { return next }
	}
	want := []byte(secret)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if needsApproveSecret(r.Method, r.URL.Path) {
				got := []byte(r.Header.Get(approveSecretHeader))
				if subtle.ConstantTimeCompare(got, want) != 1 {
					httpx.Fail(w, r, httpx.Errf(errcode.PermissionDenied,
						"这个操作要批准口令（请求头 "+approveSecretHeader+"）。口令由启动后端的人设置，不能由智能体代填"))
					return
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}

// needsApproveSecret 判断一个请求是不是"花钱的决定 / 改花钱规则"。读操作一律放行。
func needsApproveSecret(method, path string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return false
	}
	p := strings.TrimRight(path, "/")
	const base = "/api/v1"
	if !strings.HasPrefix(p, base) {
		return false
	}
	p = p[len(base):]
	switch {
	case p == "/settings", p == "/gate", strings.HasPrefix(p, "/gate/"):
		return true
	case strings.HasPrefix(p, "/generations/"):
		return strings.HasSuffix(p, "/approve") || strings.HasSuffix(p, "/reject")
	}
	return false
}
