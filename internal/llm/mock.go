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

// forceApprovalEnv 读取 BQ_MOCK_FORCE_APPROVAL 夹具档位：非空=强制审批。
// 返回 request_type 与对应风险档说明。
func forceApprovalEnv() (requestType, riskText string) {
	if os.Getenv("BQ_MOCK_FORCE_APPROVAL") == "4" {
		return "delete", "high"
	}
	return "restart", "medium"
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
	// BQ_MOCK_FORCE_APPROVAL 强制审批夹具（huginn 黑盒矩阵 2026-09-19 T1）：默认占位回复
	// requires_execution=false，审批闸门链（提审→风险评估→决策→执行→验证）在 mock 部署上
	// 黑盒不可达，只能测负例。置位后 mock 回复携带可执行、需审批的方案，故障链/包链即确定
	// 性衔接治理闭环。档位：1=restart（风险 2：人工决策/策略代批/超时 deny 可测）；
	// 4=delete（风险 4：L4 双确认短语与永不代批可测）。BQ_MOCK_PLAN 显式方案优先于本开关。
	if os.Getenv("BQ_MOCK_FORCE_APPROVAL") != "" {
		requestType, riskText := forceApprovalEnv()
		return fmt.Sprintf(
			`{"agent_name":"mock-agent","domain":"mock","symptom":"检测对象：localhost（本机）。mock。",`+
				`"conclusion":"mock 占位结论：发现异常进程占满 CPU，建议重启目标服务恢复",`+
				`"evidence":[{"tool":"mock","snippet":"mock top: cpu=132.5%% cmd=mock-heavy pid=1 ts=10:00","interpretation":"占位证据"}],`+
				`"recommendation":{"action":"kill_and_restart","steps":["echo bianque-mock-approval-drill"],`+
				`"requires_execution":true,"requires_approval":true},`+
				`"request_type":"%s","risk":"%s",`+
				// heal-plan 是 approval_subject：可执行动作必须 decision=pending_approval
				//（runner.go 审批铁律运行时强化，缺了方案环节直接校验失败）。
				`"decision":"pending_approval",`+
				`"rollback":"审批演练步骤为无害 echo，无需回退；生产同类变更按服务重启幂等处理",`+
				`"rollback_steps":["echo bianque-mock-rollback"],`+
				`"confidence":"high","summary":"mock 强制审批夹具（BQ_MOCK_FORCE_APPROVAL）：可执行方案待审批","scope":"in"}`,
			requestType, riskText)
	}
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
			`{"type":"bar","title":"TOP5 进程 CPU 占用","unit":"%%","series":[{"label":"cpu%%","points":[{"t":"mysqld","v":132.5},{"t":"node","v":88.2},{"t":"python","v":54.1},{"t":"nginx","v":12.7},{"t":"sshd","v":3.2}]}]},` +
			// 拓扑图样例：部署/依赖关系渲染（节点状态色 + 分层列排 + 状态边），数据为固定占位。
			`{"type":"topo","title":"服务部署拓扑","nodes":[` +
			`{"id":"lb","label":"Nginx","status":"ok","group":"接入层"},` +
			`{"id":"app1","label":"app-01","status":"warn","group":"应用层"},` +
			`{"id":"app2","label":"app-02","status":"ok","group":"应用层"},` +
			`{"id":"db","label":"MySQL","status":"down","group":"数据层"},` +
			`{"id":"cache","label":"Redis","status":"ok","group":"数据层"}],` +
			`"edges":[{"from":"lb","to":"app1"},{"from":"lb","to":"app2"},{"from":"app1","to":"db","label":"3306"},{"from":"app2","to":"db"},{"from":"app2","to":"cache","label":"6379"}]},` +
			// 时间线样例：故障演进/事件时序渲染（状态点 + 时间列 + 描述），数据为固定占位。
			`{"type":"timeline","title":"故障演进（示例）","events":[` +
			`{"time":"14:02","label":"网关 5xx 突增","status":"down","desc":"错误率 0.1%%→7%%"},` +
			`{"time":"14:05","label":"上游连接池耗尽","status":"warn"},` +
			`{"time":"14:20","label":"滚动重启恢复","status":"ok"}]}]` +
			`,"confidence":"high","summary":"mock 模式固定回复","scope":"in"}`)
}

// MockChatModel 测试桩：实现 eino model.BaseChatModel。
// ⚠️ agentkit 已知坑：模型测试桩必须同时实现 Generate 与 Stream 双方法（v0.7.0 审查结论）。
type MockChatModel struct {
	// Reply 依最后一次用户输入生成回复；nil 时返回默认合规报告。
	Reply func(lastUser string) string
}

// NewMockChatModel 构造默认 mock。Reply 保持 nil：让 render 默认路径接管——无标记输入
// 返回 MockReplyText()（与旧工厂 Reply 行为逐字节相同），带【结论合议】/【专项诊断】
// 标记的输入走 env 夹具分派。⚠️ 不要在此设置非 nil Reply：那会短路标记嗅探，让分派在
// 生产装配（router.go mock 分支返回本工厂产品）的 e2e 二进制里沦为死代码。
func NewMockChatModel() *MockChatModel {
	return &MockChatModel{}
}

// mockDelayMs mock 响应延时（BQ_LLM_MOCK_DELAY_MS 毫秒，缺省 0）：热身后 mock 轮次仅
// 数百毫秒，e2e 的「运行中接管/停止」需要一个可稳定捕捉的 running 窗口——本延时只拉长
// mock 响应，不改变任何语义；真实模式不经过本文件。
// 每次调用直读环境变量，不缓存：测试进程内各测试 t.Setenv 不同值，Once 缓存会让先跑的
// 测试把延时钉死（实弹：A3 先跑缓存 0，后续 deadline 测试的 2s 夹具整体失效）。getenv
// 纳秒级，mock 路径无热路径可言。
func mockDelayMs() time.Duration {
	ms, _ := strconv.Atoi(os.Getenv("BQ_LLM_MOCK_DELAY_MS"))
	if ms <= 0 {
		return 0
	}
	return time.Duration(ms) * time.Millisecond
}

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

// WithTools 实现 ToolCallingChatModel 绑定面（批715 回落删除前置）：mock 不
// 真消费绑定表——Generate 按脚本直出报告（无 tool_calls ⇒ loop 直接终答），
// 但 loop 路径装配要求绑定面存在（isToolCallingModel）。返回自身，与 loopMock
// 桩同款。
func (m *MockChatModel) WithTools(_ []*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	return m, nil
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

// lastUserContent 取末条 user 消息内容（无 user 消息返回空串）；reply 与 render 共用。
func lastUserContent(input []*schema.Message) string {
	last := ""
	for _, msg := range input {
		if msg.Role == schema.User {
			last = msg.Content
		}
	}
	return last
}

// reply 构造回复消息：内容之外附带模拟用量（chars/4 估算，对齐 agentkit client 缺失 usage 时的
// 兜底口径）与仿真思考（agentrun 仅在消息携带 ReasoningContent 时发布 reasoning 事件，
// 缺失会让 mock 模式下控制台"思维流"永远空态），让 llm_usage 与思维流在演示模式同样有数据。
func (m *MockChatModel) reply(input []*schema.Message) *schema.Message {
	last := lastUserContent(input)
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
		return m.Reply(lastUserContent(input))
	}
	last := lastUserContent(input)
	if strings.Contains(last, "【结论合议】") {
		return mockVerdictReply()
	}
	if strings.Contains(last, "【目标核验】") {
		return mockGoalVerifyReply()
	}
	if strings.Contains(last, "【历史压缩】") {
		return mockCompactReply()
	}
	if strings.Contains(last, "【专项诊断】") {
		return mockSpecialistReply()
	}
	return MockReplyText()
}

// mockCompactReply 历史压缩固定回复（批次三十六）：BQ_MOCK_COMPACT 覆写摘要正文
// （e2e 断言下一轮 prompt 携带该摘要），缺省=内置固定折叠摘要。
func mockCompactReply() string {
	summary := "【压缩摘要】近几轮诊断已确认：负载问题定位于 stress 看门狗进程（CPU 峰值 92%），相关检查与告警闭环已完成；内存与磁盘复核未做。"
	if v := os.Getenv("BQ_MOCK_COMPACT"); v != "" {
		summary = v
	}
	return `{"agent_name":"workflow/verdict-judge","domain":"历史压缩",` +
		`"symptom":"检测对象：跨轮诊断历史。","conclusion":"历史已折叠为结构化摘要",` +
		`"confidence":"high","summary":"` + summary + `","scope":"in"}`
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
		return "结论是系统正常。以上。"
	}}
}

// MockReplyText 返回当前 mock 回复文本（测试组装自定义 Reply 时复用默认内容；并发安全）。
func MockReplyText() string {
	mu.RLock()
	defer mu.RUnlock()
	return mockReply
}

// mockVerdictReply 合议固定回复：BQ_MOCK_VERDICT 覆写（e2e 精确钉裁决/置信度），
// 缺省=内置全采信 medium（保底可触发、可断言）。
func mockVerdictReply() string {
	if v := os.Getenv("BQ_MOCK_VERDICT"); v != "" {
		return v
	}
	return `{"agent_name":"workflow/verdict-judge","domain":"故障诊断",` +
		`"symptom":"检测对象：合议输入。","conclusion":"合议结论：采信多数专家结论，未见互相矛盾的定论",` +
		`"confidence":"medium","summary":"合议完成：各专家结论证据自洽，综合置信度 medium",` +
		`"scope":"in"}`
}

// mockGoalVerifyReply 目标核验固定回复（P3-2）：BQ_MOCK_GOAL_VERIFIED env 控制裁决——
// 未设/空=未达成（e2e 走续跑分支可断言）；"1"=已达成（goal_completed 收敛可断言）。
// 未达成分支的 summary 带下一步建议行（extractNextAction 解析契约）。
func mockGoalVerifyReply() string {
	if os.Getenv("BQ_MOCK_GOAL_VERIFIED") == "1" {
		return `{"agent_name":"workflow/verdict-judge","domain":"目标核验",` +
			`"symptom":"检测对象：会话目标。","conclusion":"目标已达成：报告中证据满足目标要求",` +
			`"confidence":"high","summary":"目标已达成","scope":"in"}`
	}
	return `{"agent_name":"workflow/verdict-judge","domain":"目标核验",` +
		`"symptom":"检测对象：会话目标。","conclusion":"目标未达成：报告证据不足以支撑目标闭环",` +
		`"confidence":"low","summary":"目标未达成，尚缺关键验证项。\n下一步建议：补充采集负载与内存证据后复核",` +
		`"scope":"in"}`
}

// mockSpecialistReply 专项低置信变体：BQ_MOCK_SPECIALIST_LOW=1 时【专项诊断】输入
// 返回 low 报告（触发门夹具）。summary 必须含「证据不足」类诚实信号措辞——合议校准
// 规则的上调依据检测（judge.go honestSignalRe）依赖它，缺了会把 e2e 断言的 medium 回退成 low。
func mockSpecialistReply() string {
	if os.Getenv("BQ_MOCK_SPECIALIST_LOW") != "1" {
		return MockReplyText()
	}
	return `{"agent_name":"mock-agent","domain":"mock","symptom":"检测对象：localhost（本机）。mock。",` +
		`"conclusion":"mock 专项占位结论：该域采集证据不足，无法定论",` +
		`"evidence":[{"tool":"mock","snippet":"mock snapshot ts=2026-09-07 err=0 pid=1","interpretation":"占位证据"}],` +
		`"recommendation":{"action":"none","steps":[],"requires_execution":false,"requires_approval":false},` +
		`"confidence":"low","summary":"该域采集证据不足，无法定论（mock 低置信夹具）","scope":"in"}`
}
