// Package web 操作界面：纯静态网页，没有后台
package web

import (
	"embed"
	"net/http"
	"strings"
)

//go:embed *.html *.js *.css *.svg *.png *.webmanifest vendor
var files embed.FS

// Handler 不允许加载任何外部脚本，也不允许被别的网站嵌进去
func Handler() http.Handler {
	f := http.FileServerFS(files)
	return http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self' 'wasm-unsafe-eval'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; connect-src 'self' https: wss: http://localhost:* ws://localhost:* http://127.0.0.1:* ws://127.0.0.1:*; manifest-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cache-Control", "no-cache")
		if strings.HasPrefix(q.URL.Path, "/vendor/") {
			h.Set("Cache-Control", "max-age=86400")
		}
		f.ServeHTTP(w, q)
	})
}
