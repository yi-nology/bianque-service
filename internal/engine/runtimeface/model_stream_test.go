package runtimeface

import (
	"context"
	"errors"
	"testing"

	einomodel "github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"

	"github.com/yi-nology/goagent-runtime/chat"
)

// fakeStreamModel 流式桩：chunks 逐片入 Pipe；failStream=true 时流建立即报错
// （回落整段用例）；generateCalled 记录是否走了整段路径。
type fakeStreamModel struct {
	chunks         []*schema.Message
	failStream     bool
	generateCalled bool
	optsSeen       int // 每次 Generate/Stream 调用透传的 per-call Option 数
}

func (f *fakeStreamModel) Generate(_ context.Context, _ []*schema.Message, opts ...einomodel.Option) (*schema.Message, error) {
	f.generateCalled = true
	f.optsSeen = len(opts)
	return &schema.Message{Role: schema.Assistant, Content: "你好"}, nil
}

func (f *fakeStreamModel) Stream(_ context.Context, _ []*schema.Message, opts ...einomodel.Option) (*schema.StreamReader[*schema.Message], error) {
	f.optsSeen = len(opts)
	if f.failStream {
		return nil, errors.New("fakeStreamModel: 流不可用")
	}
	sr, sw := schema.Pipe[*schema.Message](len(f.chunks) + 1)
	for _, c := range f.chunks {
		sw.Send(c, nil)
	}
	sw.Close()
	return sr, nil
}

// TestChatStreamsDeltasViaOnDelta 流式主用例（面2，批669）：OnDelta 非 nil
// 时优先走流式——分片（reasoning/text/usage）按序回调，响应由框架归并器拼出
// （Content 与整段语义一致），不走 Generate。
func TestChatStreamsDeltasViaOnDelta(t *testing.T) {
	last := 0
	m := &fakeStreamModel{chunks: []*schema.Message{
		{Role: schema.Assistant, ReasoningContent: "想一想"},
		{Role: schema.Assistant, Content: "你"},
		{Role: schema.Assistant, Content: "好",
			ResponseMeta: &schema.ResponseMeta{Usage: &schema.TokenUsage{
				PromptTokens: 11, CompletionTokens: 7, TotalTokens: 18}}},
	}}
	var kinds []string
	var usageGot *chat.Usage
	resp, err := NewEinoModel(m).Chat(context.Background(), chat.ChatRequest{
		Messages: []chat.Message{{Role: chat.RoleUser, Content: "hi"}},
		OnDelta: func(d chat.Delta) {
			kinds = append(kinds, d.Kind)
			if d.Kind == chat.DeltaKindUsage {
				last++
				usageGot = d.Usage
			}
		},
	})
	if err != nil {
		t.Fatalf("Chat 失败: %v", err)
	}
	if m.generateCalled {
		t.Fatal("流式成功时不应回落整段 Generate")
	}
	if resp.Content != "你好" {
		t.Fatalf("归并响应应与非流式同语义，got %q", resp.Content)
	}
	want := []string{chat.DeltaKindReasoning, chat.DeltaKindText, chat.DeltaKindText, chat.DeltaKindUsage}
	if len(kinds) != len(want) {
		t.Fatalf("增量序列应 %v，got %v", want, kinds)
	}
	for i := range want {
		if kinds[i] != want[i] {
			t.Fatalf("增量序列应 %v，got %v", want, kinds)
		}
	}
	if usageGot == nil || usageGot.PromptTokens != 11 || usageGot.CompletionTokens != 7 || usageGot.TotalTokens != 18 {
		t.Fatalf("usage 应原样透传，got %+v", usageGot)
	}
	if last != 1 {
		t.Fatalf("usage 应只在流末尾发一次，got %d", last)
	}
}

// TestChatFallsBackToGenerateOnStreamUnavailable 流建立失败回落整段：
// OnDelta 未被回调过（零双发），响应照常产出。
func TestChatFallsBackToGenerateOnStreamUnavailable(t *testing.T) {
	m := &fakeStreamModel{failStream: true}
	var deltas int
	resp, err := NewEinoModel(m).Chat(context.Background(), chat.ChatRequest{
		Messages: []chat.Message{{Role: chat.RoleUser, Content: "hi"}},
		OnDelta:  func(chat.Delta) { deltas++ },
	})
	if err != nil {
		t.Fatalf("回落整段应成功: %v", err)
	}
	if !m.generateCalled {
		t.Fatal("流建立失败应回落整段 Generate")
	}
	if deltas != 0 {
		t.Fatalf("回落路径不得回调 OnDelta（零双发），got %d 片", deltas)
	}
	if resp.Content != "你好" {
		t.Fatalf("回落响应内容错: %q", resp.Content)
	}
}

// TestChatPropagatesMidStreamError 流中途失败如实上抛（已回调过分片，
// 回落整段会双发——不回落）。
func TestChatPropagatesMidStreamError(t *testing.T) {
	// 用真实 Pipe 注入中途错误：Send(item, err) 的错误在 Recv 处上抛。
	m := &midStreamErrorModel{}
	var deltas int
	_, err := NewEinoModel(m).Chat(context.Background(), chat.ChatRequest{
		Messages: []chat.Message{{Role: chat.RoleUser, Content: "hi"}},
		OnDelta:  func(chat.Delta) { deltas++ },
	})
	if err == nil {
		t.Fatal("流中途错误必须上抛")
	}
	if m.generateCalled {
		t.Fatal("流中途失败不得回落整段（分片已回调，回落会双发）")
	}
	if deltas != 1 {
		t.Fatalf("中途失败前应已回调 1 片，got %d", deltas)
	}
}

// midStreamErrorModel 首片成功、第二片带错误的流式桩。
type midStreamErrorModel struct {
	generateCalled bool
}

func (m *midStreamErrorModel) Generate(_ context.Context, _ []*schema.Message, _ ...einomodel.Option) (*schema.Message, error) {
	m.generateCalled = true
	return &schema.Message{Role: schema.Assistant, Content: "不应到达"}, nil
}

func (m *midStreamErrorModel) Stream(_ context.Context, _ []*schema.Message, _ ...einomodel.Option) (*schema.StreamReader[*schema.Message], error) {
	sr, sw := schema.Pipe[*schema.Message](2)
	sw.Send(&schema.Message{Role: schema.Assistant, Content: "第一片"}, nil)
	sw.Send(nil, errors.New("流中途炸了"))
	sw.Close()
	return sr, nil
}

// TestEinoModelForwardsModelOptions per-call Option 透传（批670 parity）：
// NewEinoModelWith 附带的选项逐调用透传到模型的 Generate/Stream。
func TestEinoModelForwardsModelOptions(t *testing.T) {
	m := &fakeStreamModel{}
	_, err := NewEinoModelWith(m, []einomodel.Option{einomodel.WithTemperature(0.7)}).Chat(
		context.Background(), chat.ChatRequest{
			Messages: []chat.Message{{Role: chat.RoleUser, Content: "hi"}},
			OnDelta:  func(chat.Delta) {},
		})
	if err != nil {
		t.Fatalf("Chat 失败: %v", err)
	}
	if m.optsSeen != 1 {
		t.Fatalf("per-call Option 应透传（应 1 个），got %d", m.optsSeen)
	}
	// 零选项路径：NewEinoModel 不带选项，optsSeen=0。
	m2 := &fakeStreamModel{}
	_, _ = NewEinoModel(m2).Chat(context.Background(), chat.ChatRequest{
		Messages: []chat.Message{{Role: chat.RoleUser, Content: "hi"}},
		OnDelta:  func(chat.Delta) {},
	})
	if m2.optsSeen != 0 {
		t.Fatalf("零选项路径不得注入（应 0），got %d", m2.optsSeen)
	}
}
