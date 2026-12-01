package model

import "testing"

// 批739d 锚点契约钉：spawn 后缀让并行子代理独立快照锚点。
func TestInvocationSpawnScopeFormat(t *testing.T) {
	if got := InvocationScope("sess-x", 0) + InvocationSpawnSep + "sp-1-1"; got != "sess-x#spawn:sp-1-1" {
		t.Fatalf("spawn 后缀格式漂移: %q", got)
	}
}

// 逆运算（基会话提取）对三种形态都必须回到裸会话 ID——GDPR 基会话列与 trace 聚合
// 都消费本函数；旧实现（LastIndex "#step:"）对 spawn 形态原样返回整串=漏删漏聚合。
func TestInvocationBaseSessionSpawn(t *testing.T) {
	cases := map[string]string{
		"sess-x":                   "sess-x",
		"sess-x#step:3":            "sess-x",
		"sess-x#spawn:sp-1-1":      "sess-x",
		"sess-x#step:3#spawn:sp-1": "sess-x",
	}
	for in, want := range cases {
		if got := InvocationBaseSession(in); got != want {
			t.Fatalf("InvocationBaseSession(%q)=%q, want %q", in, got, want)
		}
	}
}

// 无 '#' 的任意外部串原样返回（不猜）。
func TestInvocationBaseSessionPassthrough(t *testing.T) {
	if got := InvocationBaseSession("external-plain-id"); got != "external-plain-id" {
		t.Fatalf("无分隔符应原样返回: %q", got)
	}
}
