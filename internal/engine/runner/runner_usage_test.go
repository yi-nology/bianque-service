package runner

// 流式用量面（agentkit v0.10.36 OnUsage → WithUsageSink）单测：mock 模型自带
// ResponseMeta.Usage，收流 concat 后应逐轮回调 sink；归因取 RunRequest，iteration
// 自 1 递增。非流式 callbacks 面板不经此（两路互斥由 agentkit 侧语义保证）。

import (
	"context"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/llm"
)

func TestRunOnUsageSink(t *testing.T) {
	out, err := agents.LoadExperts(agents.SeedFS(), 5)
	reg := out.Reg
	if err != nil {
		t.Fatal(err)
	}
	var recs []llm.UsageRecord
	r := NewRunner(reg, nil, llm.NewStaticRouter(llm.NewMockChatModel())).
		WithUsageSink(func(rec llm.UsageRecord) { recs = append(recs, rec) })

	req := RunRequest{
		AgentSlug:   "specialists/io-analysis",
		SessionID:   "s-usage",
		CaseID:      "c-usage",
		Instruction: "直接给出结论。",
	}
	if _, rerr := r.Run(context.Background(), req); rerr != nil {
		t.Fatalf("Run 应收敛: %v", rerr)
	}
	if len(recs) == 0 {
		t.Fatal("应有用量记录回调")
	}
	first := recs[0]
	if first.SessionID != "s-usage" || first.CaseID != "c-usage" {
		t.Fatalf("归因不符: %+v", first)
	}
	if first.Agent != "specialists/io-analysis" {
		t.Fatalf("agent 归因不符: %+v", first)
	}
	if first.Iteration != 1 {
		t.Fatalf("iteration 应自 1 起: %+v", first)
	}
	if first.TotalTokens <= 0 || first.PromptTokens <= 0 {
		t.Fatalf("mock 用量应为正: %+v", first)
	}
}

// 2026-12-21 双计回归：ctx 带 llm.WithCallbacksUsage 标记（组合根 setupObservability
// 已挂 callbacks 的 llm.NewUsageHandler）时，loop 事件映射器不得再发 usage 片段
// ——否则同一笔物理调用 callbacks + 映射器各记一条（实弹 3 次调用 6 条 llm_usage，
// session 汇总列与 turn_token_budget 同被翻倍）。
func TestRunUsageMapperSilentWhenCallbacksActive(t *testing.T) {
	out, err := agents.LoadExperts(agents.SeedFS(), 5)
	if err != nil {
		t.Fatal(err)
	}
	var recs []llm.UsageRecord
	r := NewRunner(out.Reg, nil, llm.NewStaticRouter(llm.NewMockChatModel())).
		WithUsageSink(func(rec llm.UsageRecord) { recs = append(recs, rec) })
	req := RunRequest{
		AgentSlug:   "specialists/io-analysis",
		SessionID:   "s-usage-single",
		CaseID:      "c-usage-single",
		Instruction: "直接给出结论。",
	}
	ctx := llm.WithCallbacksUsage(context.Background())
	if _, rerr := r.Run(ctx, req); rerr != nil {
		t.Fatalf("Run 应收敛: %v", rerr)
	}
	if len(recs) != 0 {
		t.Fatalf("callbacks 标记在场时 loop 映射器不得再发 usage（会双计），got %d 条", len(recs))
	}
}
