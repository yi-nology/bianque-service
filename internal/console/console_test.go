package console

import (
	"testing"
	"testing/fstest"

	"github.com/cloudwego/hertz/pkg/app/server"
	"github.com/cloudwego/hertz/pkg/common/ut"
	"github.com/cloudwego/hertz/pkg/route"
)

// newTestEngine 构造带 fake dist 产物的测试路由（/console 与 /assets/*）。
func newTestEngine(t *testing.T) *route.Engine {
	t.Helper()
	dist := fstest.MapFS{
		"index.html":       {Data: []byte("<html>console</html>")},
		"assets/app.js":    {Data: []byte("console.log('x')")},
		"assets/app.css":   {Data: []byte("body{}")},
		"assets/logo.svg":  {Data: []byte("<svg/>")},
		"assets/app.woff2": {Data: []byte("wof2")},
		"secret.txt":       {Data: []byte("top-secret")},
	}
	h := server.New()
	Register(h, dist)
	return h.Engine // ut.PerformRequest 需要 *route.Engine（Hertz 的路由引擎字段）
}

// T1 路径穿越拒绝：任何穿越形态不得以 200 读到文件。双层防御——hertz 路由清洗
// 把多段/.. 形态落在 404（到不了 handler），handler 内守卫（拒 .. 与 /）兜住
// 单段形态；本测试钉住"绝不 200"这一安全语义（此前无测试覆盖）。
func TestAssetsTraversalRejected(t *testing.T) {
	h := newTestEngine(t)
	for _, path := range []string{
		"/assets/..%2F..%2Fetc%2Fpasswd", // 编码穿越（路由清洗 → 404）
		"/assets/%2e%2e%2fsecret.txt",    // 编码 ..
		"/assets/../secret.txt",          // 原样 ..
		"/assets/a/b.js",                 // 子目录（:file 不匹配多段）
	} {
		resp := ut.PerformRequest(h, "GET", path, nil)
		if resp.Code == 200 {
			t.Fatalf("%s 穿越形态不得放行 200, got %d body=%q", path, resp.Code, resp.Body.String())
		}
	}
}

// T2 白名单产物可读 + Content-Type 正确；未知文件 404；.. 字面量 400。
func TestAssetsServeAndTypes(t *testing.T) {
	h := newTestEngine(t)
	cases := []struct {
		path  string
		ctype string
	}{
		{"/assets/app.js", "text/javascript; charset=utf-8"},
		{"/assets/app.css", "text/css; charset=utf-8"},
		{"/assets/logo.svg", "image/svg+xml"},
		{"/assets/app.woff2", "font/woff2"},
		{"/assets/unknown.bin", "application/octet-stream"},
	}
	for _, tc := range cases {
		resp := ut.PerformRequest(h, "GET", tc.path, nil)
		if tc.path == "/assets/unknown.bin" {
			if resp.Code != 404 {
				t.Fatalf("%s 应 404, got %d", tc.path, resp.Code)
			}
			continue
		}
		if resp.Code != 200 {
			t.Fatalf("%s 应 200, got %d", tc.path, resp.Code)
		}
		if got := string(resp.Header().Get("Content-Type")); got != tc.ctype {
			t.Fatalf("%s Content-Type 应 %q, got %q", tc.path, tc.ctype, got)
		}
	}
	// 字面量 .. 形态一律拒绝（路由清洗后 404，不落 200 即可）
	if resp := ut.PerformRequest(h, "GET", "/assets/..", nil); resp.Code == 200 {
		t.Fatalf("/assets/.. 不应放行, got %d", resp.Code)
	}
}

// T3 /console 页面可读 dist 的 index.html。
func TestConsolePageServed(t *testing.T) {
	h := newTestEngine(t)
	resp := ut.PerformRequest(h, "GET", "/console", nil)
	if resp.Code != 200 {
		t.Fatalf("/console 应 200, got %d", resp.Code)
	}
	if body := resp.Body.String(); body != "<html>console</html>" {
		t.Fatalf("应伺服 dist index.html, got %q", body)
	}
}
