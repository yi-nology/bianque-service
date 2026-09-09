package llm

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
)

// mockReply 单条 mock 回复内容（可用 SetMockReply 覆写；mu 保护——e2e 与单测并发场景）。
// BQ_MOCK_PLAN env：mock 模式下的固定方案报告（A16 真执行链路验收夹具——
// 方案文本固定后，审批/黑名单/真执行全部走真实路径）。
var (
	mu        sync.RWMutex
	mockReply = mockPlanFromEnv()
)

func mockPlanFromEnv() string {
	if plan := os.Getenv("BQ_MOCK_PLAN"); plan != "" {
		return plan
	}
	return defaultReply()
}

// SetMockReply 覆写 mock 回复（测试用；并发安全）。
func SetMockReply(format string, args ...any) {
	mu.Lock()
	defer mu.Unlock()
	mockReply = fmt.Sprintf(format, args...)
}

// ResetMockReply 恢复默认 mock 回复。
func ResetMockReply() {
	mu.Lock()
	defer mu.Unlock()
	mockReply = defaultReply()
}

func defaultReply() string {
	return fmt.Sprintf(
		`{"agent_name":"mock-agent","domain":"mock","symptom":"检测对象：localhost（本机）。mock。",` +
			`"conclusion":"mock 模式占位结论：未见异常（数据点 pid=1 count=0）",` +
			`"evidence":[{"tool":"mock","snippet":"mock snapshot ts=2026-09-07 err=0 pid=1","interpretation":"占位证据"}],` +
			`"recommendation":{"action":"none","steps":[],"requires_execution":false,"requires_approval":false},` +
			`"confidence":"high","summary":"mock 模式固定回复","scope":"in"}`)
}

// MockChatModel 测试桩：实现 eino model.BaseChatModel。
// ⚠️ agentkit 已知坑：模型测试桩必须同时实现 Generate 与 Stream 双方法（v0.7.0 审查结论）。
type MockChatModel struct {
	// Reply 依最后一次用户输入生成回复；nil 时返回默认合规报告。
	Reply func(lastUser string) string
}

// NewMockChatModel 构造默认 mock（回复固定合规报告 JSON）。
func NewMockChatModel() *MockChatModel {
	return &MockChatModel{Reply: func(string) string { return MockReplyText() }}
}

// Generate 实现 BaseChatModel.Generate。
func (m *MockChatModel) Generate(ctx context.Context, input []*schema.Message, opts ...model.Option) (*schema.Message, error) {
	return &schema.Message{Role: schema.Assistant, Content: m.render(input)}, nil
}

// Stream 实现 BaseChatModel.Stream（单条消息管道——桩必须提供，缺失会让 agentkit 内部路径失真）。
func (m *MockChatModel) Stream(ctx context.Context, input []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	msg := &schema.Message{Role: schema.Assistant, Content: m.render(input)}
	sr, sw := schema.Pipe[*schema.Message](1)
	sw.Send(msg, nil)
	sw.Close()
	return sr, nil
}

func (m *MockChatModel) render(input []*schema.Message) string {
	if m.Reply != nil {
		last := ""
		for _, msg := range input {
			if msg.Role == schema.User {
				last = msg.Content
			}
		}
		return m.Reply(last)
	}
	return MockReplyText()
}

// WithViolationReply 返回一个恒定回复违规 JSON 的 mock（协议拦截测试用）。
func WithViolationReply() *MockChatModel {
	return &MockChatModel{Reply: func(string) string {
		return `{"agent_name":"bad","confidence":"high","recommendation":{"action":"kill_and_restart","requires_approval":false}}`
	}}
}

// WithProseReply 返回恒定散文回复的 mock（降级路径测试用）。
func WithProseReply() *MockChatModel {
	return &MockChatModel{Reply: func(string) string {
		return "结论是系统正常。以上。" + strings.Repeat(" ", 0)
	}}
}

// MockReplyText 返回当前 mock 回复文本（测试组装自定义 Reply 时复用默认内容；并发安全）。
func MockReplyText() string {
	mu.RLock()
	defer mu.RUnlock()
	return mockReply
}
