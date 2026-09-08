// Package console 控制台页面（Phase③ D1）：优先伺服 React 构建产物（web/dist，
// 由 main 包以 embedded_console 构建标签注入）；缺省回退单文件初版页（无 node 环境
// 仍可编译运行，D1 产物打包见 Makefile console-build/release-standalone）。
package console

import (
	"context"
	"embed"
	"io/fs"
	"strings"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/app/server"
)

//go:embed index.html
var indexFS embed.FS

// Register 挂 /console 页面；dist 非 nil 时同时伺服 /assets/*（vite 产物）。
func Register(h *server.Hertz, dist fs.FS) {
	h.GET("/console", func(ctx context.Context, c *app.RequestContext) {
		if dist != nil {
			if data, err := fs.ReadFile(dist, "index.html"); err == nil {
				c.Data(200, "text/html; charset=utf-8", data)
				return
			}
		}
		data, _ := indexFS.ReadFile("index.html")
		c.Data(200, "text/html; charset=utf-8", data)
	})
	if dist == nil {
		return
	}
	h.GET("/assets/:file", func(ctx context.Context, c *app.RequestContext) {
		name := c.Param("file")
		// vite 产物形如 assets/<hash>.<ext>；含 .. 或 / 一律拒绝（路径穿越，同 DONE_CHECKLIST §3.5 语义）
		if name == "" || strings.Contains(name, "..") || strings.Contains(name, "/") {
			c.SetStatusCode(400)
			return
		}
		data, err := fs.ReadFile(dist, "assets/"+name)
		if err != nil {
			c.SetStatusCode(404)
			return
		}
		c.Data(200, contentType(name), data)
	})
}

func contentType(name string) string {
	switch {
	case strings.HasSuffix(name, ".js"):
		return "text/javascript; charset=utf-8"
	case strings.HasSuffix(name, ".css"):
		return "text/css; charset=utf-8"
	case strings.HasSuffix(name, ".svg"):
		return "image/svg+xml"
	case strings.HasSuffix(name, ".woff2"):
		return "font/woff2"
	default:
		return "application/octet-stream"
	}
}
