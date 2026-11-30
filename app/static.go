package app

import (
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"
)

// assetMIME 固定前端产物常见扩展名的 Content-Type。
// Go 在 Windows 上会读注册表里的 MIME 表覆盖内置表，装过某些软件的机器 .js 会变成 text/plain，
// 而模块脚本在 MIME 不对时被浏览器直接拒绝（页面空白、没有任何报错）。
var assetMIME = map[string]string{
	".js":    "text/javascript; charset=utf-8",
	".mjs":   "text/javascript; charset=utf-8",
	".css":   "text/css; charset=utf-8",
	".json":  "application/json; charset=utf-8",
	".svg":   "image/svg+xml",
	".wasm":  "application/wasm",
	".woff2": "font/woff2",
	".html":  "text/html; charset=utf-8",
}

// StaticWithSPA 是桌面版的前端资源处理器：产物里有这个文件就按文件返回，没有就交给 SPAFallback。
//
// Wails v2 的 AssetServer 自带「先找静态文件」这一层；v3 的 Assets.Handler 就是全部，
// 静态文件要自己提供，否则只有 index.html 能打开、脚本与样式全是 404。
func StaticWithSPA(assets fs.FS) http.Handler {
	for ext, typ := range assetMIME {
		_ = mime.AddExtensionType(ext, typ)
	}
	files := http.FileServerFS(assets)
	spa := SPAFallback(assets)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if name == "index.html" {
			r = r.Clone(r.Context())
			r.URL.Path = "/"
		} else if name != "" {
			if st, err := fs.Stat(assets, name); err == nil && !st.IsDir() {
				files.ServeHTTP(w, r)
				return
			}
		}
		spa.ServeHTTP(w, r)
	})
}
