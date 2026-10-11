package runner

// 批次二百五十七 resolveModelChain 选链测试：cred: 档案命中=凭证链、judge 治理链
// 不劫持、解析/装配失败=回落 Resolve 缺省链、byo 未注入=悬空前缀走 Resolve 回落
// （252 语义保持）。路由器用 NewStaticRouter 桩区分归因名。

import (
	"context"
	"errors"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/conf"
	"git.enjoye.top/enjoydream/bianque/internal/llm"
)

func chainRunner(t *testing.T, resolver BYOResolver) *Runner {
	t.Helper()
	r := NewRunner(nil, nil, llm.NewStaticRouter(llm.NewMockChatModel()))
	if resolver != nil {
		r.WithBYO(resolver, llm.NewBYOCache(conf.LLMConfig{}), nil)
	}
	return r
}

func TestResolveModelChainBYO(t *testing.T) {
	ctx := context.Background()
	ok := func(context.Context, string, string) (BYOSpec, error) {
		return BYOSpec{Key: "k1", Spec: llm.RoleSpec{BaseURL: "http://127.0.0.1:1/v1", APIKey: "x", Model: "byo-m"}}, nil
	}
	r := chainRunner(t, ok)
	// cred: 命中=BYO 链（归因名 byo-m 非 static）。
	_, name, _ := r.resolveModelChain(ctx, "specialists/io", "", "cred:my-gpt", "sess-1")
	if name != "byo-m" {
		t.Fatalf("cred: 档案应走凭证链: %s", name)
	}
	// judge 治理链不劫持。
	_, name, _ = r.resolveModelChain(ctx, llm.JudgeSlug, "", "cred:my-gpt", "sess-1")
	if name != "static" {
		t.Fatalf("judge 不应随选模漂移: %s", name)
	}
	// 解析失败=回落缺省链（不炸）。
	failR := chainRunner(t, func(context.Context, string, string) (BYOSpec, error) {
		return BYOSpec{}, errors.New("凭证不存在")
	})
	_, name, _ = failR.resolveModelChain(ctx, "specialists/io", "", "cred:ghost", "sess-1")
	if name != "static" {
		t.Fatalf("解析失败应回落缺省链: %s", name)
	}
	// byo 未注入（站点未启用面）：cred: 值走 Resolve 悬空回落缺省链。
	plain := chainRunner(t, nil)
	_, name, _ = plain.resolveModelChain(ctx, "specialists/io", "", "cred:whatever", "sess-1")
	if name != "static" {
		t.Fatalf("未装配面应回落: %s", name)
	}
	// 非前缀档案=既有路径（无 cred 语义）。
	_, name, _ = r.resolveModelChain(ctx, "specialists/io", "off", "", "sess-1")
	if name != "static" {
		t.Fatalf("空档案应走 Resolve: %s", name)
	}
}
