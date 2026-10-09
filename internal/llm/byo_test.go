package llm

// 批次二百五十七 用户自带端点链装配测试：BuildSpecChain 档位校验/命名归因 +
// BYOCache 键语义（同键命中缓存、换重装、不可用 spec 不粘滞报错）。构造不发起网络
// 调用（NewOpenAIProvider 仅建 client），离线可测。

import (
	"context"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/conf"
)

func byoSpec(model string) RoleSpec {
	return RoleSpec{BaseURL: "http://127.0.0.1:1/v1", APIKey: "k", Model: model}
}

func TestBuildSpecChain(t *testing.T) {
	if _, _, err := BuildSpecChain(context.Background(), conf.LLMConfig{}, RoleSpec{BaseURL: "x"}); err == nil {
		t.Fatal("缺模型/密钥应拒")
	}
	m, name, err := BuildSpecChain(context.Background(), conf.LLMConfig{}, byoSpec("byo-model"))
	if err != nil || m == nil || name != "byo-model" {
		t.Fatalf("可用档位应成链: %v %v", name, err)
	}
	// fallback 同名=不装 failover 但成功。
	spec := byoSpec("m1")
	spec.FallbackModel = "m1"
	if _, n2, err := BuildSpecChain(context.Background(), conf.LLMConfig{}, spec); err != nil || n2 != "m1" {
		t.Fatalf("同名 fallback 应原样: %s %v", n2, err)
	}
}

func TestBYOCacheSemantics(t *testing.T) {
	c := NewBYOCache(conf.LLMConfig{})
	ctx := context.Background()
	m1, n1, err := c.Chain(ctx, "cred@1@abc", byoSpec("byo-model"))
	if err != nil || n1 != "byo-model" || m1 == nil {
		t.Fatal("首次装链失败")
	}
	m2, _, err := c.Chain(ctx, "cred@1@abc", byoSpec("other-model"))
	if err != nil || m2 != m1 {
		t.Fatal("同键应命中缓存（不重装）")
	}
	m3, n3, err := c.Chain(ctx, "cred@2@def", byoSpec("other-model"))
	if err != nil || m3 == m1 || n3 != "other-model" {
		t.Fatalf("换键应重装: %v %s", err, n3)
	}
	// 不可用 spec：报错且不入缓存（下次仍尝试）。
	if _, _, err := c.Chain(ctx, "bad", RoleSpec{}); err == nil {
		t.Fatal("不可用 spec 应报错")
	}
	c.mu.Lock()
	_, hasBad := c.entries["bad"]
	c.mu.Unlock()
	if hasBad {
		t.Fatal("装配失败不得入缓存")
	}
}
