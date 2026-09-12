package mcpclient

import (
	"strings"
	"testing"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/conf"
)

func TestBuildServerConfigStdio(t *testing.T) {
	sc, err := BuildServerConfig("ask-ops", conf.MCPServer{
		Command: []string{"python", "-m", "srv"}, CWD: "/opt/tools",
		Env: []string{"FOO=1"}, Timeout: conf.Duration(time.Minute),
	}, []string{"TOKEN=x"})
	if err != nil {
		t.Fatalf("stdio 装配失败: %v", err)
	}
	// CWD 经 shellQuote 单引号包裹（防注入，与参数同款转义）。
	if len(sc.Command) != 3 || !strings.Contains(sc.Command[2], "cd '/opt/tools'") {
		t.Fatalf("CWD 包装缺失: %v", sc.Command)
	}
	if sc.URL != "" || len(sc.Env) != 2 {
		t.Fatalf("env 合并不符: %+v", sc)
	}
}

func TestBuildServerConfigURLHeaders(t *testing.T) {
	t.Setenv("TEST_MCP_TOKEN", "sekret-1")
	sc, err := BuildServerConfig("remote", conf.MCPServer{
		URL:     "https://mcp.example.com/mcp",
		Headers: map[string]string{"Authorization": "Bearer ${TEST_MCP_TOKEN}", "X-Empty": "$UNSET_VAR_XYZ"},
		Timeout: conf.Duration(30 * time.Second),
	}, nil)
	if err != nil {
		t.Fatalf("url 装配失败: %v", err)
	}
	if sc.Headers["Authorization"] != "Bearer sekret-1" {
		t.Fatalf("$ENV 展开失败: %v", sc.Headers)
	}
	if _, ok := sc.Headers["X-Empty"]; ok {
		t.Fatal("空展开的 header 应被丢弃")
	}
}

func TestBuildServerConfigRejects(t *testing.T) {
	if _, err := BuildServerConfig("both", conf.MCPServer{Command: []string{"a"}, URL: "http://x"}, nil); err == nil {
		t.Fatal("command+url 并存应报错")
	}
	if _, err := BuildServerConfig("none", conf.MCPServer{}, nil); err == nil {
		t.Fatal("都缺应报错")
	}
	if _, err := BuildServerConfig("cred", conf.MCPServer{URL: "http://x", Credentials: []string{"ssh:*"}}, []string{"K=V"}); err == nil {
		t.Fatal("url 模式带凭证注入应报错")
	}
}
