package app

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestStaticWithSPA(t *testing.T) {
	assets := fstest.MapFS{
		"index.html":      {Data: []byte("<html>spa</html>")},
		"_nuxt/entry.js":  {Data: []byte("export default 1")},
		"_nuxt/entry.css": {Data: []byte("body{}")},
	}
	h := StaticWithSPA(assets)
	get := func(p string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, p, nil))
		return rec
	}

	if rec := get("/_nuxt/entry.js"); rec.Code != 200 || rec.Body.String() != "export default 1" ||
		!strings.HasPrefix(rec.Header().Get("Content-Type"), "text/javascript") {
		t.Fatalf("脚本应按文件返回且 MIME 为 javascript：%d %q %q", rec.Code, rec.Body.String(), rec.Header().Get("Content-Type"))
	}
	if rec := get("/_nuxt/entry.css"); rec.Code != 200 || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/css") {
		t.Fatalf("样式应按文件返回：%d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	for _, p := range []string{"/", "/index.html", "/video/projects", "/_nuxt"} {
		if rec := get(p); rec.Code != 200 || rec.Body.String() != "<html>spa</html>" {
			t.Fatalf("%s 应回 index.html：%d %q", p, rec.Code, rec.Body.String())
		}
	}
	if rec := get("/_nuxt/missing.js"); rec.Code != 404 {
		t.Fatalf("带扩展名且不存在应 404：%d", rec.Code)
	}
}
