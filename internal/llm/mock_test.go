package llm

import (
	"context"
	"io"
	"strings"
	"testing"

	"github.com/cloudwego/eino/schema"
)

// mock 模型必须携带思考内容（ReasoningContent）：agentrun 仅在消息含该字段时发布
// reasoning 事件——缺失会让 mock 演示模式下控制台"思维流"永远停在空态（实弹 2026-09-09）。
func TestMockCarriesReasoningContent(t *testing.T) {
	m := NewMockChatModel()
	ctx := context.Background()
	in := []*schema.Message{{Role: schema.User, Content: "目标机：localhost\n案例：c1 / 会话：s1\n委派指令：健康自检两步"}}

	gen, err := m.Generate(ctx, in)
	if err != nil {
		t.Fatalf("Generate 失败: %v", err)
	}
	if strings.TrimSpace(gen.ReasoningContent) == "" {
		t.Fatal("Generate 返回消息缺少 ReasoningContent，mock 模式思维流将无数据")
	}
	// 思考内容不得污染正文（正文只允许协议 JSON / 指定回复）
	if strings.Contains(gen.Content, "【任务解析】") {
		t.Fatalf("思考内容泄漏进正文: %.80s", gen.Content)
	}

	sr, err := m.Stream(ctx, in)
	if err != nil {
		t.Fatalf("Stream 失败: %v", err)
	}
	msg, err := sr.Recv()
	if err != nil {
		t.Fatalf("Stream Recv 失败: %v", err)
	}
	if strings.TrimSpace(msg.ReasoningContent) == "" {
		t.Fatal("Stream 返回消息缺少 ReasoningContent")
	}
	if _, err := sr.Recv(); err != io.EOF {
		t.Fatalf("Stream 应在单条消息后收口，got: %v", err)
	}
}

// 连续多次推理的叙事应随轮次递进（全量回放时思维流每条各不相同，演示可信）。
func TestMockReasoningVariesPerCall(t *testing.T) {
	m := NewMockChatModel()
	ctx := context.Background()
	in := []*schema.Message{{Role: schema.User, Content: "委派指令：健康自检两步"}}
	first, err := m.Generate(ctx, in)
	if err != nil {
		t.Fatalf("Generate 失败: %v", err)
	}
	second, err := m.Generate(ctx, in)
	if err != nil {
		t.Fatalf("Generate 失败: %v", err)
	}
	if first.ReasoningContent == second.ReasoningContent {
		t.Fatal("两次推理的 ReasoningContent 完全相同，思维流回放观感失真")
	}
}
