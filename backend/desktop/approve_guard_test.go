package desktop

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestNeedsApproveSecret(t *testing.T) {
	cases := []struct {
		method, path string
		want         bool
	}{
		{"POST", "/api/v1/generations/123/approve", true},
		{"POST", "/api/v1/generations/123/reject", true},
		{"POST", "/api/v1/generations/123/approve/", true},
		{"PUT", "/api/v1/gate/policies/m1", true},
		{"DELETE", "/api/v1/gate/policies/m1", true},
		{"PUT", "/api/v1/settings", true},
		{"PUT", "/api/v1/settings/", true},
		// 读操作一律放行
		{"GET", "/api/v1/gate/pending", false},
		{"GET", "/api/v1/gate/config", false},
		{"GET", "/api/v1/settings", false},
		{"GET", "/api/v1/generations/123/gate", false},
		// 发起生成、建项目、写画布不归口令管（闸门自己会把视频停在等待批准）
		{"POST", "/api/v1/generations", false},
		{"POST", "/api/v1/generations/estimate", false},
		{"POST", "/api/v1/projects", false},
		{"POST", "/api/v1/ext/tools/xtv_generate", false},
		{"POST", "/api/v1/settings/storage/test", false},
		// 不在 /api/v1 下的不管
		{"POST", "/generations/1/approve", false},
	}
	for _, c := range cases {
		if got := needsApproveSecret(c.method, c.path); got != c.want {
			t.Errorf("%s %s：期望 %v，实际 %v", c.method, c.path, c.want, got)
		}
	}
}

func TestApproveGuard_口令中间件(t *testing.T) {
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	do := func(h http.Handler, method, path, secret string) int {
		req := httptest.NewRequest(method, path, nil)
		if secret != "" {
			req.Header.Set(approveSecretHeader, secret)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}

	// 没设口令：空操作，什么都不拦。
	off := newApproveGuard("")(ok)
	if c := do(off, "POST", "/api/v1/generations/1/approve", ""); c != http.StatusNoContent {
		t.Errorf("未设口令不应拦截，实际 %d", c)
	}

	on := newApproveGuard("s3cret-口令")(ok)
	for _, tc := range []struct {
		name, method, path, secret string
		want                       int
	}{
		{"没带口令批准", "POST", "/api/v1/generations/1/approve", "", http.StatusForbidden},
		{"口令错批准", "POST", "/api/v1/generations/1/approve", "wrong", http.StatusForbidden},
		{"口令前缀不算", "POST", "/api/v1/generations/1/approve", "s3cret", http.StatusForbidden},
		{"口令对批准", "POST", "/api/v1/generations/1/approve", "s3cret-口令", http.StatusNoContent},
		{"没带口令改策略", "PUT", "/api/v1/gate/policies/m", "", http.StatusForbidden},
		{"没带口令改设置", "PUT", "/api/v1/settings", "", http.StatusForbidden},
		{"读待批准不要口令", "GET", "/api/v1/gate/pending", "", http.StatusNoContent},
		{"提交生成不要口令", "POST", "/api/v1/generations", "", http.StatusNoContent},
	} {
		if got := do(on, tc.method, tc.path, tc.secret); got != tc.want {
			t.Errorf("%s：期望 %d，实际 %d", tc.name, tc.want, got)
		}
	}
}

// 整条路由：设了 XTV_APPROVE_SECRET 的真实运行时，写操作被拦在处理器之前，读操作不受影响。
func TestApproveGuard_真实路由(t *testing.T) {
	t.Setenv("XTV_APPROVE_SECRET", "e2e-secret")
	rt, call := gateBootAt(t, t.TempDir())
	defer rt.Close(context.Background())

	for _, tc := range []struct{ method, path string }{
		{http.MethodPost, "/api/v1/generations/1/approve"},
		{http.MethodPost, "/api/v1/generations/1/reject"},
		{http.MethodPut, "/api/v1/gate/policies/ext_video"},
		{http.MethodPut, "/api/v1/settings"},
	} {
		code, out := call(tc.method, tc.path, map[string]any{"contentHash": "x"})
		if code != http.StatusForbidden {
			t.Errorf("%s %s 没口令应 403，实际 %d %v", tc.method, tc.path, code, out)
		}
		code, _ = call(tc.method, tc.path, map[string]any{"contentHash": "x"}, approveSecretHeader, "e2e-secret")
		if code == http.StatusForbidden {
			t.Errorf("%s %s 口令对了不该再是 403", tc.method, tc.path)
		}
	}
	if code, out := call(http.MethodGet, "/api/v1/gate/pending", nil); code != http.StatusOK {
		t.Errorf("读待批准不该要口令，实际 %d %v", code, out)
	}
	// 外部网关里没有批准工具：就算在工具参数里塞口令，也到不了批准。
	if code, _ := call(http.MethodPost, "/api/v1/ext/tools/xtv_approve", map[string]any{"secret": "e2e-secret"}); code != http.StatusNotFound {
		t.Errorf("没有批准工具，应 404，实际 %d", code)
	}
}
