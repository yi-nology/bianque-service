package runner

// agentrun.Usage → llm.UsageRecord 的归因映射单测（批次四百零六）。
//
// # 为什么单独测这个映射
//
// 台账 §8.51~§8.53 记的那条缺陷链：生产里「LLM 调用耗时恒为 0」——
// 根因在上游 `agentrun.Usage` 载荷里**没有 duration 字段**（消费方无从填起），
// 上游 oagentkit/agent **v0.10.5 起补上了** `Usage.DurationMS`。
//
// 但**上游补字段只是���半**：宿主不把它填进 `llm.UsageRecord`，修复照样到不了生产。
// ⇒ 这里把映射抽成纯函数并逐字段钉住：漏一个字段，线上就是「有数但全 0」那种
// **静默劣化**（面板上看不出是「没采到」还是「真的是 0」）。

import (
	"testing"

	"github.com/oagentkit/agent/agentrun"

	"git.enjoye.top/enjoydream/bianque/internal/llm"
)

func TestUsageRecordFromAgentPassesThrough(t *testing.T) {
	stepID := uint64(7)
	att := llm.Attribution{
		SessionID: "s-1",
		CaseID:    "c-1",
		StepID:    &stepID,
		Agent:     "specialists/io-analysis",
		Model:     "mock-model",
	}
	u := agentrun.Usage{
		PromptTokens:     11,
		CachedTokens:     3,
		CompletionTokens: 22,
		ReasoningTokens:  5,
		TotalTokens:      33,
		FinishReason:     "stop",
		DurationMS:       1234,
	}
	rec := usageRecordFromAgent(att, u, 2)

	// 归因面：逐字段透传（错一个就是「用量归错环节」）。
	if rec.SessionID != "s-1" || rec.CaseID != "c-1" || rec.StepID == nil || *rec.StepID != 7 {
		t.Fatalf("归因不符: %+v", rec)
	}
	if rec.Agent != "specialists/io-analysis" || rec.Model != "mock-model" {
		t.Fatalf("agent/model 归因不符: %+v", rec)
	}
	// 用量面。
	if rec.PromptTokens != 11 || rec.CachedTokens != 3 || rec.CompletionTokens != 22 ||
		rec.ReasoningTokens != 5 || rec.TotalTokens != 33 || rec.FinishReason != "stop" {
		t.Fatalf("用量字段未逐字透传: %+v", rec)
	}
	// iteration 自调用方给（1 起）。
	if rec.Iteration != 2 {
		t.Fatalf("iteration 不符: %+v", rec)
	}
	// ★ 本轮销账的那一条：DurationMS 必须透传（上游 v0.10.5 才有这个字段）。
	if rec.DurationMS != 1234 {
		t.Fatalf("DurationMS 未透传（上游补了字段、宿主没填 ⇒ 生产耗时仍恒 0）: %+v", rec)
	}
}

func TestUsageRecordFromAgentZeroDurationKeepsZero(t *testing.T) {
	// 上游未采到耗时时是 0 ⇒ 宿主必须原样透传 0（不能编造一个非 0 值——
	// 「没采到」与「真的是 0」在面板上长得一样，正是这条缺陷难查的原因）。
	rec := usageRecordFromAgent(llm.Attribution{SessionID: "s"}, agentrun.Usage{}, 1)
	if rec.DurationMS != 0 {
		t.Fatalf("未采到耗时应透传 0: %+v", rec)
	}
}
