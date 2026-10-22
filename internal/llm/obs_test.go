// obs.go 单测：UsageHandler 的判定逻辑是整个用量链最容易回归的地方——
// 杂散 OnEnd 去重（无 RunInfo 跳过）、归因门槛（无会话跳过）、ResponseMeta.Usage 兜底
// （compose 图节点只透传 Message）、轮次计数、起点时间不被嵌套 OnStart 覆盖。
// 用 eino callbacks 的手动触发接口（OnStart/OnEnd）直驱 handler，不经真实模型。
package llm

import (
	"context"
	"testing"

	"github.com/cloudwego/eino/callbacks"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
)

// driveStart/driveEnd 手动触发 handler 时机（模拟 eino 对 ChatModel 调用的回调序列）。
func driveStart(h callbacks.Handler, ctx context.Context) context.Context {
	return h.OnStart(ctx, &callbacks.RunInfo{Type: "TestModel", Component: "ChatModel"}, nil)
}

func driveEnd(h callbacks.Handler, ctx context.Context, out *model.CallbackOutput) {
	h.OnEnd(ctx, &callbacks.RunInfo{Type: "TestModel", Component: "ChatModel"}, out)
}

// msgOut 构造组件自报用量的回调输出（真实 OpenAI 链路形态）。
func msgOut(prompt, completion int) *model.CallbackOutput {
	return &model.CallbackOutput{
		Message: &schema.Message{Role: schema.Assistant, Content: "out"},
		TokenUsage: &model.TokenUsage{
			PromptTokens: prompt, CompletionTokens: completion, TotalTokens: prompt + completion,
		},
	}
}

func withAttributed(t *testing.T, stepID uint64) context.Context {
	t.Helper()
	ctx := context.Background()
	ctx = WithAttribution(ctx, Attribution{SessionID: "s1", CaseID: "c1", StepID: &stepID, Agent: "platform/ask-ops", Model: "m1"})
	return WithCallCounter(ctx)
}

func TestUsageHandler_BasicAttribution(t *testing.T) {
	var records []UsageRecord
	h := NewUsageHandler(func(r UsageRecord) { records = append(records, r) })

	ctx := withAttributed(t, 7)
	ctx = driveStart(h, ctx)
	driveEnd(h, ctx, msgOut(100, 20))

	if len(records) != 1 {
		t.Fatalf("应产出 1 条用量记录: got %d", len(records))
	}
	r := records[0]
	if r.SessionID != "s1" || r.Agent != "platform/ask-ops" || r.Model != "m1" {
		t.Errorf("归因字段不符: %+v", r)
	}
	if r.StepID == nil || *r.StepID != 7 {
		t.Errorf("StepID 应为 7: %v", r.StepID)
	}
	if r.PromptTokens != 100 || r.CompletionTokens != 20 || r.TotalTokens != 120 {
		t.Errorf("用量数字不符: %+v", r)
	}
	if r.Iteration != 1 {
		t.Errorf("首次调用 iteration 应为 1: %d", r.Iteration)
	}
	if r.FinishReason != "" {
		t.Errorf("无 ResponseMeta 时 FinishReason 应为空: %q", r.FinishReason)
	}
}

func TestUsageHandler_SkipsStrayOnEnd(t *testing.T) {
	// adk/compose 嵌套包装会对同一次调用触发无 RunInfo 的杂散 OnEnd（实弹抓到过 token 双计）
	var n int
	h := NewUsageHandler(func(UsageRecord) { n++ })

	ctx := withAttributed(t, 1)
	ctx = driveStart(h, ctx)
	driveEnd(h, ctx, msgOut(10, 5))                   // 带	RunInfo：计
	h.OnEnd(ctx, nil, msgOut(10, 5))                  // 杂散：跳过
	h.OnEnd(context.Background(), nil, msgOut(10, 5)) // 无归因且无 RunInfo：跳过

	if n != 1 {
		t.Fatalf("杂散 OnEnd 必须去重: got %d 条记录", n)
	}
}

func TestUsageHandler_SkipsUnattributedAndNoUsage(t *testing.T) {
	var n int
	h := NewUsageHandler(func(UsageRecord) { n++ })

	// 无归因 ctx（admin 探测等）：静默跳过
	ctx := driveStart(h, context.Background())
	driveEnd(h, ctx, msgOut(10, 5))
	if n != 0 {
		t.Fatalf("无归因调用不应产记录: got %d", n)
	}

	// 有归因但无 TokenUsage 且 Message 无 ResponseMeta.Usage（mock 之外的桩）：跳过
	ctx2 := withAttributed(t, 1)
	ctx2 = driveStart(h, ctx2)
	h.OnEnd(ctx2, &callbacks.RunInfo{Type: "T"}, &model.CallbackOutput{Message: &schema.Message{}})
	if n != 0 {
		t.Fatalf("无用量输出不应产记录: got %d", n)
	}
}

func TestUsageHandler_ResponseMetaFallback(t *testing.T) {
	// compose 图节点对裸 ChatModel 只构造 Message（TokenUsage nil）——从 ResponseMeta.Usage 兜底
	var recs []UsageRecord
	h := NewUsageHandler(func(r UsageRecord) { recs = append(recs, r) })

	ctx := withAttributed(t, 1)
	ctx = driveStart(h, ctx)
	driveEnd(h, ctx, &model.CallbackOutput{
		Message: &schema.Message{
			Role:    schema.Assistant,
			Content: "out",
			ResponseMeta: &schema.ResponseMeta{
				FinishReason: "stop",
				Usage: &schema.TokenUsage{
					PromptTokens: 50, CompletionTokens: 10, TotalTokens: 60,
					PromptTokenDetails:      schema.PromptTokenDetails{CachedTokens: 30},
					CompletionTokensDetails: schema.CompletionTokensDetails{ReasoningTokens: 4},
				},
			},
		},
	})

	if len(recs) != 1 {
		t.Fatalf("兜底路径应产出记录: got %d", len(recs))
	}
	r := recs[0]
	if r.PromptTokens != 50 || r.CompletionTokens != 10 {
		t.Errorf("兜底用量不符: %+v", r)
	}
	if r.CachedTokens != 30 || r.ReasoningTokens != 4 {
		t.Errorf("缓存/推理 token 明细不符: %+v", r)
	}
	if r.FinishReason != "stop" {
		t.Errorf("FinishReason 应取 ResponseMeta: %q", r.FinishReason)
	}
}

func TestUsageHandler_IterationAndStartNotOverwritten(t *testing.T) {
	// 多轮调用 iteration 递增；嵌套 OnStart（adk 包装二次触发）不得覆盖起点
	var recs []UsageRecord
	h := NewUsageHandler(func(r UsageRecord) { recs = append(recs, r) })

	ctx := withAttributed(t, 1)
	ctx = driveStart(h, ctx) // 第 1 轮起点
	driveEnd(h, ctx, msgOut(10, 1))
	ctx2 := driveStart(h, ctx) // 第 2 轮 OnStart：同 ctx 链已有起点，不覆盖也不重置轮次
	driveEnd(h, ctx2, msgOut(10, 1))

	if len(recs) != 2 {
		t.Fatalf("两次调用应两条记录: got %d", len(recs))
	}
	if recs[0].Iteration != 1 || recs[1].Iteration != 2 {
		t.Fatalf("iteration 应递增: %d, %d", recs[0].Iteration, recs[1].Iteration)
	}
}

// TestUsageHandler_ModelFallbackToComponentType 归因**未带**模型名时，
// 模型口径回退到组件类型标识（eino RunInfo.Type）。
//
// 口径理由：归因带的是实际模型名（定价用），缺省时无定价依据，
// 回退组件标识与旧实现同语义。
func TestUsageHandler_ModelFallbackToComponentType(t *testing.T) {
	var recs []UsageRecord
	h := NewUsageHandler(func(r UsageRecord) { recs = append(recs, r) })

	// 只注 SessionID，不注 Model（等价于环节外调用/旁路）。
	ctx := WithAttribution(context.Background(), Attribution{SessionID: "s1"})
	ctx = driveStart(h, ctx)
	driveEnd(h, ctx, msgOut(10, 1))

	if len(recs) != 1 {
		t.Fatalf("应产出 1 条记录: got %d", len(recs))
	}
	if recs[0].Model != "TestModel" {
		t.Fatalf("缺省模型口径应回退组件类型标识 TestModel，实际 %q", recs[0].Model)
	}
}

// TestUsageHandler_ModelBackfillAfterInjection 模型名回填（WithAttributionModel）
// 必须在采集侧生效——上游归因标签是**注入时的拷贝**，回填若不重新注入，
// 采集侧读到的仍是回填前的空模型名 → 定价回退到组件标识（恒算不出价）。
//
// 这条是「委派后语义没漂」的钉子：桥接层最容易在这里悄悄丢字段。
func TestUsageHandler_ModelBackfillAfterInjection(t *testing.T) {
	var recs []UsageRecord
	h := NewUsageHandler(func(r UsageRecord) { recs = append(recs, r) })

	// 先注归因骨架（无模型名），选链完成后回填模型名。
	ctx := WithAttribution(context.Background(), Attribution{SessionID: "s1", Agent: "platform/ask-ops"})
	ctx = WithAttributionModel(ctx, "deepseek-chat")
	ctx = driveStart(h, ctx)
	driveEnd(h, ctx, msgOut(10, 1))

	if len(recs) != 1 {
		t.Fatalf("应产出 1 条记录: got %d", len(recs))
	}
	if recs[0].Model != "deepseek-chat" {
		t.Fatalf("回填后的模型名应生效，实际 %q（回填未过桥？标签是注入时的拷贝）", recs[0].Model)
	}
}
