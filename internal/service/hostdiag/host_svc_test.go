// HostSvc 单测：信封解析契约与全链降级（pool 缺省不 panic、返回 Available=false）。
package hostdiag

import (
	"context"
	"strings"
	"testing"
)

func TestParseProbeResultDirectForm(t *testing.T) {
	r, ok := parseProbeResult(`{"local":false,"reachable":true,"host":"ubuntu-lab"}`)
	if !ok || !r.Reachable || r.Local {
		t.Fatalf("直接形态应解析: ok=%v %+v", ok, r)
	}
}

func TestParseProbeResultEnvelopeForm(t *testing.T) {
	raw := `{"content":[{"type":"text","text":"{\"local\":true,\"reachable\":true,\"host\":\"localhost\"}"}]}`
	r, ok := parseProbeResult(raw)
	if !ok || !r.Local || !r.Reachable {
		t.Fatalf("信封形态应解析: ok=%v %+v", ok, r)
	}
}

func TestParseProbeResultUnreachableKeepsReason(t *testing.T) {
	r, ok := parseProbeResult(`{"local":false,"reachable":false,"reason":"host x 不可达: 端口 22 连接失败"}`)
	if !ok || r.Reachable || r.Reason == "" {
		t.Fatalf("不可达应保留 reason: ok=%v %+v", ok, r)
	}
}

func TestParseProbeResultGarbage(t *testing.T) {
	if _, ok := parseProbeResult(`不是 JSON`); ok {
		t.Fatal("纯文本应拒绝")
	}
	if _, ok := parseProbeResult(`{"content":[{"type":"text","text":"o玮"}]} `); ok {
		t.Fatal("信封内层非契约 JSON 应拒绝")
	}
}

func TestProbeNilPoolDegrades(t *testing.T) {
	svc := NewHostSvc(nil)
	got := svc.Probe(context.Background(), "ubuntu-lab")
	if got.Available || got.Reachable || got.Reason == "" {
		t.Fatalf("nil pool 应降级 Available=false 带原因: %+v", got)
	}
}

// Host 白名单（与会话入参同标准）：probe 此前完全不校验，任意字符串可驱动服务端
// 向内网任意目标发起探测——同一注入面两套标准的回归用例。
func TestValidHost(t *testing.T) {
	cases := []struct {
		host string
		want bool
	}{
		{"localhost", true},
		{"web-2.prod", true},
		{"10.1.2.3", true},
		{"", true}, // 空 = 本机语义，与会话路径一致
		{"a;rm -rf /", false},
		{"$(whoami)", false},
		{"a b", false},
		{"host\nname", false},
		{"a|b", false},
		{strings.Repeat("a", 300), false},
	}
	for _, tc := range cases {
		if got := ValidHost(tc.host); got != tc.want {
			t.Errorf("ValidHost(%q) = %v, 期望 %v", tc.host, got, tc.want)
		}
	}
}
