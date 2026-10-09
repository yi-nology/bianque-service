package runner

// 批次二百五十八 extra_body 选择逻辑单测：thinking=on/off 各命中对应 map、auto/空
// 不注入、judge 链不劫持、未配 map 不注入、空 map 不注入。只测 modelOptionsFor 判据
// （真正下钻由 agentkit v0.14.5 契约测试 TestModelOptionsReachesWire 钉死，不重复）。

import (
	"testing"

	"github.com/cloudwego/eino-ext/components/model/openai"

	"git.enjoye.top/enjoydream/bianque/internal/llm"
)

func TestModelOptionsFor(t *testing.T) {
	r := (&Runner{}).WithExtraBody(
		map[string]any{"thinking": map[string]any{"type": "enabled"}},
		map[string]any{"thinking": map[string]any{"type": "disabled"}},
	)
	if got := r.modelOptionsFor("specialists/io", "on"); len(got) != 1 {
		t.Fatalf("on 档应注入一条 Option: %d", len(got))
	}
	if got := r.modelOptionsFor("specialists/io", "off"); len(got) != 1 {
		t.Fatalf("off 档应注入: %d", len(got))
	}
	// auto/空档零注入。
	if got := r.modelOptionsFor("specialists/io", "auto"); got != nil {
		t.Fatalf("auto 档不应注入: %v", got)
	}
	if got := r.modelOptionsFor("specialists/io", ""); got != nil {
		t.Fatalf("空档不应注入: %v", got)
	}
	// judge 链恒不劫持（on 档亦然）。
	if got := r.modelOptionsFor(llm.JudgeSlug, "on"); got != nil {
		t.Fatalf("judge 链不应注入: %v", got)
	}
	// 未 WithExtraBody（零值 Runner）：两 map nil → 不注入。
	empty := &Runner{}
	if got := empty.modelOptionsFor("specialists/io", "on"); got != nil {
		t.Fatalf("未配置 map 不应注入: %v", got)
	}
	// 空 map（配置了但长度 0）同样不注入（WithExtraFields 空体会产生无意义请求体）。
	blank := (&Runner{}).WithExtraBody(map[string]any{}, map[string]any{})
	if got := blank.modelOptionsFor("specialists/io", "on"); got != nil {
		t.Fatalf("空 map 不应注入: %v", got)
	}
	_ = openai.WithExtraFields // 确认依赖面可达（编译期锚定 eino-ext openai）
}
