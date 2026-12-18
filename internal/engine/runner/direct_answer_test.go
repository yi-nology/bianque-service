package runner

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"

	"git.enjoye.top/enjoydream/bianque/internal/llm"
)

type directCaptureModel struct {
	got     []*schema.Message
	content string
	err     error
}

func (m *directCaptureModel) Generate(_ context.Context, input []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	m.got = input
	if m.err != nil {
		return nil, m.err
	}
	return &schema.Message{Role: schema.Assistant, Content: m.content}, nil
}

func (m *directCaptureModel) Stream(_ context.Context, _ []*schema.Message, _ ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	return nil, errors.New("not used")
}

func TestAnswerDirectSystemUserAndCustomInstruction(t *testing.T) {
	m := &directCaptureModel{content: "  Kubernetes 是一个容器编排平台。  "}
	r := NewRunner(nil, nil, llm.NewStaticRouter(m))
	got, modelName, err := r.AnswerDirect(context.Background(), DirectAnswerRequest{
		AgentSlug:         "platform/generalist",
		CaseID:            "case-1",
		SessionID:         "sess-1",
		CustomInstruction: "回答用中文，保持简洁",
		SystemPrompt:      "你是知识问答助手。",
		Query:             "什么是 Kubernetes？",
	})
	if err != nil {
		t.Fatalf("AnswerDirect: %v", err)
	}
	if got != "Kubernetes 是一个容器编排平台。" {
		t.Fatalf("answer=%q", got)
	}
	if modelName == "" {
		t.Fatal("modelName 不应为空")
	}
	if len(m.got) != 2 {
		t.Fatalf("应发 system+user 两条消息: %d", len(m.got))
	}
	if m.got[0].Role != schema.System || !strings.Contains(m.got[0].Content, "你是知识问答助手。") ||
		!strings.Contains(m.got[0].Content, "回答用中文，保持简洁") {
		t.Fatalf("system 消息缺提示词或会话设定: %+v", m.got[0])
	}
	if m.got[1].Role != schema.User || m.got[1].Content != "什么是 Kubernetes？" {
		t.Fatalf("user 消息不符: %+v", m.got[1])
	}
}

func TestAnswerDirectEmptyAndError(t *testing.T) {
	r := NewRunner(nil, nil, llm.NewStaticRouter(&directCaptureModel{content: "   "}))
	if _, _, err := r.AnswerDirect(context.Background(), DirectAnswerRequest{SystemPrompt: "s", Query: "q"}); err == nil ||
		!strings.Contains(err.Error(), "返回为空") {
		t.Fatalf("空回复应报错: %v", err)
	}
	r = NewRunner(nil, nil, llm.NewStaticRouter(&directCaptureModel{err: errors.New("boom")}))
	if _, _, err := r.AnswerDirect(context.Background(), DirectAnswerRequest{SystemPrompt: "s", Query: "q"}); err == nil ||
		!strings.Contains(err.Error(), "直答模型调用失败") {
		t.Fatalf("模型错误应包装返回: %v", err)
	}
	if _, _, err := NewRunner(nil, nil, nil).AnswerDirect(context.Background(), DirectAnswerRequest{}); err == nil {
		t.Fatal("未装配模型应报错")
	}
}
