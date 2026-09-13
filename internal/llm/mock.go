package llm

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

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
			// charts 演示样例：控制台报告卡片的饼图/折线图/柱状图渲染（数据为固定占位，非真实采集）。
			`"charts":[` +
			`{"type":"pie","title":"磁盘用量分布","unit":"%%","items":[{"label":"/ (sda1)","value":78.2},{"label":"/data (sdb1)","value":45.6},{"label":"/boot (sda2)","value":12.4}]},` +
			`{"type":"line","title":"eth0 流量","unit":"MB/s","series":[` +
			`{"label":"rx","points":[{"t":"10:00","v":12.4},{"t":"10:05","v":18.9},{"t":"10:10","v":15.2},{"t":"10:15","v":22.8},{"t":"10:20","v":31.5},{"t":"10:25","v":27.3}]},` +
			`{"label":"tx","points":[{"t":"10:00","v":3.1},{"t":"10:05","v":4.8},{"t":"10:10","v":4.2},{"t":"10:15","v":6.5},{"t":"10:20","v":9.2},{"t":"10:25","v":8.1}]}` +
			// 闭合 series] + line}；柱状图（类目对比）样例随后，charts] 由下一行收口；
			// 报告对象保持开放，由末行 "scope":"in"} 收口（此前多写一个 } 会把 confidence/summary/scope 挤出对象外）。
			`]},` +
			`{"type":"bar","title":"TOP5 进程 CPU 占用","unit":"%%","series":[{"label":"cpu%%","points":[{"t":"mysqld","v":132.5},{"t":"node","v":88.2},{"t":"python","v":54.1},{"t":"nginx","v":12.7},{"t":"sshd","v":3.2}]}]}]` +
			`,"confidence":"high","summary":"mock 模式固定回复","scope":"in"}`)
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

// mockDelayMs mock 响应延时（BQ_LLM_MOCK_DELAY_MS 毫秒，缺省 0）：热身后 mock 轮次仅
// 数百毫秒，e2e 的「运行中接管/停止」需要一个可稳定捕捉的 running 窗口——本延时只拉长
// mock 响应，不改变任何语义；真实模式不经过本文件。
var mockDelayMs = sync.OnceValue(func() time.Duration {
	ms, _ := strconv.Atoi(os.Getenv("BQ_LLM_MOCK_DELAY_MS"))
	if ms <= 0 {
		return 0
	}
	return time.Duration(ms) * time.Millisecond
})

// waitMockDelay 可中断延时：编排 ctx 取消（用户停止/接管）时立即返回，不拖收敛。
func waitMockDelay(ctx context.Context) error {
	if d := mockDelayMs(); d > 0 {
		select {
		case <-time.After(d):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

// Generate 实现 BaseChatModel.Generate。
func (m *MockChatModel) Generate(ctx context.Context, input []*schema.Message, opts ...model.Option) (*schema.Message, error) {
	if err := waitMockDelay(ctx); err != nil {
		return nil, err
	}
	return m.reply(input), nil
}

// Stream 实现 BaseChatModel.Stream（单条消息管道——桩必须提供，缺失会让 agentkit 内部路径失真）。
func (m *MockChatModel) Stream(ctx context.Context, input []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	if err := waitMockDelay(ctx); err != nil {
		return nil, err
	}
	msg := m.reply(input)
	sr, sw := schema.Pipe[*schema.Message](1)
	sw.Send(msg, nil)
	sw.Close()
	return sr, nil
}

// reply 构造回复消息：内容之外附带模拟用量（chars/4 估算，对齐 agentkit client 缺失 usage 时的
// 兜底口径）与仿真思考（agentrun 仅在消息携带 ReasoningContent 时发布 reasoning 事件，
// 缺失会让 mock 模式下控制台"思维流"永远空态），让 llm_usage 与思维流在演示模式同样有数据。
func (m *MockChatModel) reply(input []*schema.Message) *schema.Message {
	last := ""
	for _, msg := range input {
		if msg.Role == schema.User {
			last = msg.Content
		}
	}
	out := &schema.Message{Role: schema.Assistant, Content: m.render(input), ReasoningContent: mockReasoning(last)}
	prompt := 0
	for _, msg := range input {
		prompt += len(msg.Content)
	}
	out.ResponseMeta = &schema.ResponseMeta{
		FinishReason: "stop",
		Usage: &schema.TokenUsage{
			PromptTokens:     prompt / 4,
			CompletionTokens: len(out.Content) / 4,
			TotalTokens:      (prompt + len(out.Content)) / 4,
		},
	}
	return out
}

// mockRound 仿真思考的递进轮次（进程级；演示叙事各轮不同，非严格语义计数）。
var mockRound atomic.Int64

// mockReasoning 生成仿真思考文本：引用末条用户输入的首行做任务解析，轮次递进。
// 仅演示观感用——正文才是协议解析对象，思考内容不参与。
func mockReasoning(lastUser string) string {
	n := mockRound.Add(1)
	brief := strings.TrimSpace(lastUser)
	if i := strings.IndexAny(brief, "\n"); i > 0 {
		brief = brief[:i]
	}
	r := []rune(brief)
	if len(r) > 80 {
		brief = string(r[:80]) + "…"
	}
	return fmt.Sprintf(
		"【任务解析】%s\n"+
			"【取证路径】结合平台画像选择只读采集：先看负载与内存轮廓，再收敛到可疑子系统；不做改动性操作。\n"+
			"【判据】负载均值是否显著高于核数、内存有无 OOM 痕迹、错误关键字（error/timeout/fail）是否聚集。\n"+
			"【收敛】第 %d 次推理：证据须带具体数据点（snippet ≤200 字符），置信度与数据充分性对齐，按统一报告协议输出。",
		brief, n)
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
