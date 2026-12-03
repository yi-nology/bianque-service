package common

// 链 notify 的返回值必须等于「这次有没有送到」（批次五百三十三）：此前只要已配置就
// 返回 true，于是 chain_nodes 的降级路径（notify_skipped + 节点 degraded）在真实发送
// 失败时永不触发——节点报成功，卡片根本没出去。

import (
	"net/http"
	"testing"
)

func TestChainNotifyReportsDelivery(t *testing.T) {
	ok, _, _ := captureServer(t, http.StatusOK)
	n := NewNotifier(ok.URL, "raw", "")
	n.SkipOutboundGuard = true
	if !n.ChainNotify("chain-a", "正文") {
		t.Fatal("2xx 应判为已送达")
	}

	bad, _, _ := captureServer(t, http.StatusInternalServerError)
	n2 := NewNotifier(bad.URL, "raw", "")
	n2.SkipOutboundGuard = true
	if n2.ChainNotify("chain-a", "正文") {
		t.Fatal("5xx 必须返回 false（否则链节点报成功而卡片没出去）")
	}

	n3 := NewNotifier("", "raw", "")
	if n3.ChainNotify("chain-a", "正文") {
		t.Fatal("未配置应 false")
	}
	if n3.ChainNotify("chain-a", "   ") {
		t.Fatal("空文案应 false")
	}
}
