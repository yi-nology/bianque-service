package mcpclient

import (
	"context"
	"errors"
	"testing"

	agentkitmcp "git.enjoye.top/enjoydream/agentkit/mcp"
)

// TestProbeServerStatusUnknown 懒建连未触发的 server：探活走 ErrNotConnected →
// unknown（不算失败，清单页不强拉建连）。
func TestProbeServerStatusUnknown(t *testing.T) {
	pool := agentkitmcp.NewPool(agentkitmcp.ServerConfig{Name: "never", URL: "http://127.0.0.1:1/mcp"})
	st := ProbeServerStatus(context.Background(), pool, "never")
	if st.Status != "unknown" {
		t.Fatalf("未建连应为 unknown，得 %q", st.Status)
	}
	if st.FailureKind != "" || st.LastError != "" {
		t.Fatalf("unknown 不应带失败信息: %+v", st)
	}
	if st.ToolCount != 0 {
		t.Fatalf("未建连目录数应为 0，得 %d", st.ToolCount)
	}
	// pool nil 容错（未装配池的部署形态）
	if st := ProbeServerStatus(context.Background(), nil, "x"); st.Status != "unknown" {
		t.Fatalf("nil 池应 unknown，得 %q", st.Status)
	}
}

// TestClassifyFailure 失败归类关键词分桶（状态面 failure_kind 依据）。
func TestClassifyFailure(t *testing.T) {
	cases := []struct {
		msg  string
		want string
	}{
		{"context deadline exceeded", "timeout"},
		{"dial tcp 127.0.0.1:18089 connect: connection refused", "connection"},
		{"no such host foo.svc", "connection"},
		{"invalid character 'x' unmarshal", "protocol"},
		{"some weird failure", "unknown"},
	}
	for _, tc := range cases {
		if got := ClassifyFailure(errors.New(tc.msg)); got != tc.want {
			t.Errorf("ClassifyFailure(%q) = %q, want %q", tc.msg, got, tc.want)
		}
	}
	if got := ClassifyFailure(nil); got != "" {
		t.Errorf("nil 错误应为空归类，得 %q", got)
	}
}
