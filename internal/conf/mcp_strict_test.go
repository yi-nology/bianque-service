package conf

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// TestMCPServerUnknownKeyRejected 严格校验（批次五十六，对标 ZCode 未知键拒载）：
// 拼错/废弃键启动即拒，不再静默忽略成「看似生效实则缺省」。
func TestMCPServerUnknownKeyRejected(t *testing.T) {
	var c Config
	src := `
mode: standalone
storage:
  mode: sqlite
mcp:
  servers:
    k8sgpt:
      enabled: true
      url: "http://127.0.0.1:18089"
      concurrrency: serial # 拼写错误键
`
	if err := yaml.Unmarshal([]byte(src), &c); err == nil {
		t.Fatal("未知键应拒载")
	} else if !strings.Contains(err.Error(), "未知配置键") {
		t.Fatalf("错误应指明未知键，得: %v", err)
	}
}

// TestMCPServerConcurrencyValidation 并发档合法值校验（解析期拒载）。
func TestMCPServerConcurrencyValidation(t *testing.T) {
	ok := `
mode: standalone
storage:
  mode: sqlite
mcp:
  concurrency: annotations
  servers:
    a:
      url: "http://x"
      concurrency: concurrent
    b:
      url: "http://y"
      concurrency: default
`
	var c Config
	if err := yaml.Unmarshal([]byte(ok), &c); err != nil {
		t.Fatalf("合法档位应通过: %v", err)
	}
	bad := `
mode: standalone
storage:
  mode: sqlite
mcp:
  servers:
    a:
      url: "http://x"
      concurrency: parallel
`
	if err := yaml.Unmarshal([]byte(bad), &c); err == nil {
		t.Fatal("非法档位应拒载")
	}
}

// TestEffectiveMCPConcurrency 档位解析：per-server 覆盖全局、default 跟全局、缺省 serial。
func TestEffectiveMCPConcurrency(t *testing.T) {
	servers := map[string]MCPServer{
		"a": {Concurrency: "concurrent"},
		"b": {Concurrency: "default"},
	}
	cases := []struct {
		server, global, want string
	}{
		{"a", "serial", "concurrent"},       // per-server 覆盖
		{"b", "annotations", "annotations"}, // default 跟全局
		{"c", "", "serial"},                 // 无配置回落 serial
		{"c", "annotations", "annotations"}, // 全局生效
	}
	for _, tc := range cases {
		if got := EffectiveMCPConcurrency(servers, tc.global, tc.server); got != tc.want {
			t.Errorf("EffectiveMCPConcurrency(%s, global=%s) = %q, want %q", tc.server, tc.global, got, tc.want)
		}
	}
}
