// Package console 控制台页面（Phase③ D1）：优先伺服 React 构建产物（cmd/bianque/web/dist，
// 由 cmd/bianque 包以 embedded_console 构建标签注入）；缺省回退单文件初版页（无 node 环境
// 仍可编译运行，D1 产物打包见 Makefile console-build/release-standalone）。
package console

import (
	"bytes"
	"compress/gzip"
	"context"
	"embed"
	"io/fs"
	"strings"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/app/server"
	"github.com/cloudwego/hertz/pkg/protocol"
	"github.com/oekit/pkg/cache"
	"github.com/oekit/pkg/pathx"
)

//go:embed index.html
var indexFS embed.FS

// gzipCache 文本类资产的一次性压缩缓存（key=文件名）：静态内容压缩结果恒定，
// 首请求压缩后复用，规避每请求 gzip 的 CPU 开销（自挖优化 2026-09-12）。
// 单飞去重：并发首访同一资产只压一次，其余请求共享同一压缩结果。
//
// TTL=0 ⇒ 永不过期，且不引入后台清扫 goroutine（与原 sync.Map 无常驻协程一致）。
var gzipCache = cache.NewSingleFlightCache(cache.NewLocalCache[[]byte](cache.LocalConfig[[]byte]{
	NullTTL: -1, // 压缩失败走 err 分支本就不写 null marker；显式禁用空值缓存，杜绝「查不到」被误当缓存事实
}))

// Register 挂 /console 页面；dist 非 nil 时同时伺服 /assets/*（vite 产物）。
func Register(h *server.Hertz, dist fs.FS) {
	h.GET("/console", func(ctx context.Context, c *app.RequestContext) {
		// 壳页面禁缓存：index.html 引用带 hash 的资产，旧壳会指向已不存在的构建产物
		//（浏览器启发式缓存旧壳 → 白屏/旧版，实弹 2026-09-10）。
		c.Header("Cache-Control", "no-cache")
		// 一次性清陈年缓存（批次二百追加一）：no-cache 只管新响应，修复前被启发式缓存
		// 且无验证器的旧壳浏览器永远不回来校验——钉死在回填/SSE-drain 等新能力缺失的
		// 古董包上（2026-10-07 实弹：用户多轮时间线退化裸骨架态）。cookie 闸保证每
		// 浏览器只清一次（每次访问都清会把 immutable 资产缓存也打掉，白耗带宽）。
		if len(c.Cookie("bq_shell_purged")) == 0 {
			c.Header("Clear-Site-Data", `"cache"`)
			c.SetCookie("bq_shell_purged", "1", 365*24*3600, "/", "", protocol.CookieSameSiteLaxMode, false, true)
		}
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
		// vite 产物形如 assets/<hash>.<ext>；单段文件名判定单源 = pathx.IsSafeFileName
		// （拒绝分隔符/.. /盘符，路径穿越同 DONE_CHECKLIST §3.5 语义）。
		if !pathx.IsSafeFileName(name) {
			c.SetStatusCode(400)
			return
		}
		data, err := fs.ReadFile(dist, "assets/"+name)
		if err != nil {
			c.SetStatusCode(404)
			return
		}
		// 文件名含内容 hash：可永久缓存（发布新版本即换文件名，壳页面负责指向新资产）。
		c.Header("Cache-Control", "public, max-age=31536000, immutable")
		payload := data
		if acceptsGzip(c) && compressible(name) {
			cached, cerr := gzipCache.GetOrLoadWithSource(ctx, name, func(_ context.Context, _ string) (*[]byte, error) {
				var buf bytes.Buffer
				zw := gzip.NewWriter(&buf)
				_, _ = zw.Write(data)
				_ = zw.Close()
				payload := buf.Bytes()
				return &payload, nil
			})
			if cerr != nil || cached == nil {
				// 压缩不可用：退回原始字节，且不打 Content-Encoding（否则客户端会按 gzip 解原始字节）。
				payload = data
			} else {
				payload = *cached
				c.Header("Content-Encoding", "gzip")
				c.Header("Vary", "Accept-Encoding")
			}
		}
		c.Data(200, contentType(name), payload)
	})
}

// acceptsGzip 客户端是否声明接受 gzip。
func acceptsGzip(c *app.RequestContext) bool {
	return strings.Contains(string(c.GetHeader("Accept-Encoding")), "gzip")
}

// compressible 文本类资产才值得压缩（woff2/图片本身已压缩）。
func compressible(name string) bool {
	return strings.HasSuffix(name, ".js") || strings.HasSuffix(name, ".css") ||
		strings.HasSuffix(name, ".svg") || strings.HasSuffix(name, ".html")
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
