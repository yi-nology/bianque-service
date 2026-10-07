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
