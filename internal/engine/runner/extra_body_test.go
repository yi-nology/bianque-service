package runner

// 批次二百五十八 extra_body 选择逻辑单测：thinking=on/off 各命中对应 map、auto/空
// 不注入、judge 链不劫持、未配 map 不注入、空 map 不注入。只测 modelOptionsFor 判据
// （真正下钻由 agentkit v0.14.5 契约测试 TestModelOptionsReachesWire 钉死，不重复）。
// 批718 追加 temperature 维：>0 恒注入（agent.yaml 死配置面接线）、judge 恒不下发、
// 内容经 eino GetCommonOptions 落到 Options.Temperature（不是只数切片长度）。

import (
	"testing"

	"github.com/cloudwego/eino-ext/components/model/openai"
	einomodel "github.com/cloudwego/eino/components/model"

	"git.enjoye.top/enjoydream/bianque/internal/llm"
)

func TestModelOptionsFor(t *testing.T) {
	r := (&Runner{}).WithExtraBody(
		map[string]any{"thinking": map[string]any{"type": "enabled"}},
		map[string]any{"thinking": map[string]any{"type": "disabled"}},
	)
	if got := r.modelOptionsFor("specialists/io", "on", 0); len(got) != 1 {
		t.Fatalf("on 档应注入一条 Option: %d", len(got))
	}
	if got := r.modelOptionsFor("specialists/io", "off", 0); len(got) != 1 {
		t.Fatalf("off 档应注入: %d", len(got))
	}
	// auto/空档零注入。
	if got := r.modelOptionsFor("specialists/io", "auto", 0); got != nil {
		t.Fatalf("auto 档不应注入: %v", got)
	}
	if got := r.modelOptionsFor("specialists/io", "", 0); got != nil {
		t.Fatalf("空档不应注入: %v", got)
	}
	// judge 链恒不劫持（on 档+配了 temperature 亦然——合议质量不漂移）。
	if got := r.modelOptionsFor(llm.JudgeSlug, "on", 0.3); got != nil {
		t.Fatalf("judge 链不应注入: %v", got)
	}
	// 未 WithExtraBody（零值 Runner）：两 map nil → 不注入。
	empty := &Runner{}
	if got := empty.modelOptionsFor("specialists/io", "on", 0); got != nil {
		t.Fatalf("未配置 map 不应注入: %v", got)
	}
	// 空 map（配置了但长度 0）同样不注入（WithExtraFields 空体会产生无意义请求体）。
	blank := (&Runner{}).WithExtraBody(map[string]any{}, map[string]any{})
	if got := blank.modelOptionsFor("specialists/io", "on", 0); got != nil {
		t.Fatalf("空 map 不应注入: %v", got)
	}
	_ = openai.WithExtraFields // 确认依赖面可达（编译期锚定 eino-ext openai）
}

// TestModelOptionsTemperature 批718：agent.yaml temperature → eino WithTemperature。
// 内容断言经导出面 GetCommonOptions 真应用（不只数长度——长度对但内容错是这类
// 接线最常见的假绿）。
func TestModelOptionsTemperature(t *testing.T) {
	r := &Runner{}
	// temperature>0 单独成 Option（思考档 auto/未配 extra_body 也注入——温度与档位独立）。
	got := r.modelOptionsFor("specialists/io", "auto", 0.2)
	if len(got) != 1 {
		t.Fatalf("temperature 应单独注入一条 Option: %d", len(got))
	}
	cfg := einomodel.GetCommonOptions(nil, got...)
	if cfg.Temperature == nil || *cfg.Temperature != 0.2 {
		t.Fatalf("Options.Temperature 应为 0.2: %v", cfg.Temperature)
	}
	// 与 extra_body 并存：on 档 + 温度 = 两条。
	r = (&Runner{}).WithExtraBody(map[string]any{"thinking": map[string]any{"type": "enabled"}}, nil)
	got = r.modelOptionsFor("specialists/io", "on", 0.1)
	if len(got) != 2 {
		t.Fatalf("on 档+温度应两条 Option: %d", len(got))
	}
	cfg = einomodel.GetCommonOptions(nil, got...)
	if cfg.Temperature == nil || *cfg.Temperature != 0.1 {
		t.Fatalf("并存时温度仍应生效: %v", cfg.Temperature)
	}
	// temperature=0（缺省/未配）不注入（与旧行为同形——零值不改请求）。
	if got := r.modelOptionsFor("specialists/io", "on", 0); len(got) != 1 {
		t.Fatalf("temperature=0 不应追加 Option: %d", len(got))
	}
}
