package mcpclient

import (
	"testing"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/conf"
)

// selfcheck:false（第三方 MCP 二进制如 k8sgpt serve --mcp 无 selfcheck 子命令）：
// 预过滤后该 server 不参与 mcp-tools 检查——全量被过滤时不产生 checker 错误。
// 过滤点在 main 装配（DoSelfcheck 谓词），此处验证谓词语义与 refresh 对过滤后集合的行为。
func TestDoSelfcheckPredicate(t *testing.T) {
	on := true
	off := false
	cases := map[string]struct {
		cfg  conf.MCPServer
		want bool
	}{
		"nil 缺省参与":      {cfg: conf.MCPServer{Command: []string{"/bin/echo"}}, want: true},
		"显式 true 参与":    {cfg: conf.MCPServer{Command: []string{"/bin/echo"}, Selfcheck: &on}, want: true},
		"显式 false 跳过":   {cfg: conf.MCPServer{Command: []string{"/bin/echo"}, Selfcheck: &off}, want: false},
		"url 模式不参与检查本身": {cfg: conf.MCPServer{URL: "http://x", Selfcheck: &on}, want: true},
	}
	for name, c := range cases {
		if got := c.cfg.DoSelfcheck(); got != c.want {
			t.Fatalf("%s: DoSelfcheck=%v want %v", name, got, c.want)
		}
	}
}

// 过滤后的集合传入 SelfcheckHealth（与 main 装配点同一谓词预过滤）：
// selfcheck:false 全量被过滤时 refresh 零执行、返回 nil——不判死 /health。
func TestSelfcheckHealthSkipsDisabled(t *testing.T) {
	off := false
	cfgs := map[string]conf.MCPServer{
		"k8sgpt":  {Command: []string{"/nonexistent-binary"}, Selfcheck: &off},
		"ask-ops": {Command: []string{"/bin/echo"}},
	}
	filtered := make(map[string]conf.MCPServer, len(cfgs))
	for name, c := range cfgs {
		if c.DoSelfcheck() {
			filtered[name] = c
		}
	}
	if len(filtered) != 1 {
		t.Fatalf("预过滤应只保留 ask-ops: %d", len(filtered))
	}
	h := SelfcheckHealth(filtered, time.Minute, time.Now)
	if err := h(t.Context()); err != nil {
		t.Fatalf("selfcheck:false 的 server 不应产生健康问题: %v", err)
	}
}
