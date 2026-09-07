// Package console 轻量控制台（Phase③ D1 初版：单文件 embed 页面；Vue3 完整版后续）。
package console

import (
	"context"
	"embed"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/app/server"
)

//go:embed index.html
var indexFS embed.FS

// Register 挂 /console 页面。
func Register(h *server.Hertz) {
	data, err := indexFS.ReadFile("index.html")
	if err != nil {
		return
	}
	h.GET("/console", func(ctx context.Context, c *app.RequestContext) {
		c.Data(200, "text/html; charset=utf-8", data)
	})
}
