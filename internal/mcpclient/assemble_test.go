package mcpclient

import (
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
	// 批次四百九十三收编：CWD 走 ServerConfig.Dir（mcpkit v0.11.0/mcpkit#51，
	// cmd.Dir 直通子进程工作目录，不经 shell）——argv 原样不包装，注入面消除。
	// 判据钉两端：Command 字节不变（不经 shell 重解析）+ Dir 精确落 CWD。
	if len(sc.Command) != 3 || sc.Command[0] != "python" {
		t.Fatalf("Command 形态被改变（应原样直透）: %v", sc.Command)
	}
	if sc.Dir != "/opt/tools" {
		t.Fatalf("CWD 未落到 ServerConfig.Dir: %q", sc.Dir)
	}
	if sc.URL != "" || len(sc.Env) != 2 {
		t.Fatalf("env 合并不符: %+v", sc)
	}
}

// 无 CWD 的 stdio：argv 原样直透（不经 shell 直 exec，与迁移前 main.go 行为一致）——
// 参数含空格/引号/$VAR 等不被 sh 重解析分裂或展开。
func TestBuildServerConfigStdioNoCWDDirectExec(t *testing.T) {
	in := []string{"python", "-c", "print(1)"}
	sc, err := BuildServerConfig("x", conf.MCPServer{Command: in}, nil)
	if err != nil {
		t.Fatalf("无 CWD stdio 装配失败: %v", err)
	}
	if len(sc.Command) != len(in) {
		t.Fatalf("无 CWD 应 argv 直透（不经 /bin/sh -c 包装），实际: %v", sc.Command)
	}
	for i := range in {
		if sc.Command[i] != in[i] {
			t.Fatalf("无 CWD 应 argv 逐元素直透，第 %d 段不符: 期望 %q 实际 %q", i, in[i], sc.Command[i])
		}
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
		t.Fatal("url 模式带 env 注入应报错")
	}
	// files-only 物化放行（批次三百四十）：url 模式凭证引用不带 env 注入=合法
	//（staging 文件供宿主 sidecar 消费，如 k8sgpt 集群变体的 kubeconfig）。
	if _, err := BuildServerConfig("cred-files", conf.MCPServer{URL: "http://x", Credentials: []string{"kubeconfig:cluster-b"}}, nil); err != nil {
		t.Fatalf("url 模式 files-only 凭证应放行: %v", err)
	}
}
