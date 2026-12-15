// 回归测试（内部包——toolsFor 未导出）：MCP 运行时禁用的过滤必须走局部变量，
// 严禁回写 Registry 共享的 AgentDef（此前 def.Tools = filtered 曾致禁用一次后
// 共享定义被永久截短，重新启用也无法恢复，且并发 Run 数据竞争）。
package runner

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"

	"git.enjoye.top/enjoydream/bianque/internal/llm"
	"github.com/oagentkit/agent/agentrun"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
)

func testRunnerForTools(t *testing.T) *Runner {
	t.Helper()
	out, err := agents.LoadExperts(agents.SeedFS(), 5)
	reg := out.Reg
	if err != nil {
		t.Fatal(err)
	}
	return NewRunner(reg, nil, nil) // pool=nil：MCP spec 被过滤后仅返回内置工具
}

// TestToolsForDoesNotMutateSharedDef 禁用 server 过滤不回写共享 def；恢复后工具授予完整。
func TestToolsForDoesNotMutateSharedDef(t *testing.T) {
	r := testRunnerForTools(t)
	def, ok := r.reg.Get("specialists/io-analysis")
	if !ok {
		t.Fatal("io-analysis 未注册")
	}
	before := len(def.Tools)
	if before == 0 {
		t.Fatal("夹具应含 MCP 工具授予")
	}
	// 禁用其依赖的 server 再过滤。
	r.WithMCPDisabled(map[string]bool{"ask-ops": true})
	if _, _, _, err := r.toolsFor(context.Background(), def, RunRequest{}); err != nil {
		t.Fatal(err)
	}
	if got := len(def.Tools); got != before {
		t.Fatalf("共享 def 被突变: before=%d after=%d", before, got)
	}
	// 解禁后再过滤：授予完整（过滤无叠加效应）。
	r.WithMCPDisabled(nil)
	if _, _, _, err := r.toolsFor(context.Background(), def, RunRequest{}); err != nil {
		t.Fatal(err)
	}
	if got := len(def.Tools); got != before {
		t.Fatalf("解禁后 def 仍被截短: %d != %d", got, before)
	}
	// 并发 Run 形态的竞态烟测（-race 下验证无共享写）。
	r.WithMCPDisabled(map[string]bool{"ask-ops": true})
	done := make(chan struct{})
	for i := 0; i < 8; i++ {
		go func() {
			defer func() { done <- struct{}{} }()
			for j := 0; j < 20; j++ {
				_, _, _, _ = r.toolsFor(context.Background(), def, RunRequest{})
			}
		}()
	}
	for i := 0; i < 8; i++ {
		<-done
	}
	if got := len(def.Tools); got != before {
		t.Fatalf("并发后 def 被突变: %d != %d", got, before)
	}
}

// TestMutatingTool 变更类工具判定（重试守卫的数据面，内核已沉淀 agentrun v0.9.4）：
// 执行/重启/写入类命中；只读采集与技能加载不命中——守卫语义偏保守，歧义按变更处理
// （副作用双跑的代价更高）。bianque 侧留存断言，锁住库语义与调用面的契约。
func TestMutatingTool(t *testing.T) {
	cases := map[string]bool{
		"shell_execute":            true,
		"restart_service":          true,
		"kill_process":             true,
		"write_file":               true,
		"systemctl_reboot":         true,
		"get_performance_snapshot": false,
		"search_knowledge":         false,
		"use_skill":                false,
		"script_validate":          false,
	}
	for name, want := range cases {
		if got := agentrun.IsMutatingTool(name); got != want {
			t.Fatalf("IsMutatingTool(%q) = %v, 期望 %v", name, got, want)
		}
	}
}

// TestWithTimeoutForExpires 超时包装按时长生效；零值回落缺省 2m 不误伤快调用。
func TestWithTimeoutForExpires(t *testing.T) {
	// ⚠️ 工具延迟必须**远大于**超时（这里 500ms vs 10ms）：
	// `fakeSlowTool` 用 `select { <-ctx.Done(); <-time.After(delay) }`，
	// 而 Go 的 select 在**多个 case 同时就绪时随机选** ⇒ 若进程在高负载下被挂起，
	// 恢复时两个定时器**都已到期** ⇒ 偶发选中「完成」分支（err == nil）
	// ⇒ 用例在 CI 上**随机红**（实测：`make cover-gate` 高负载下必红「10ms 超时未生效」，
	// 低负载单跑 5 轮全绿）。把延迟拉到 500ms ⇒ 两个定时器不会同时就绪 ⇒ 确定性。
	slow := fakeSlowTool{delay: 500 * time.Millisecond}
	inv := WithTimeoutFor(10*time.Millisecond, slow)
	if _, err := inv.InvokableRun(context.Background(), "{}"); err == nil {
		t.Fatal("10ms 超时未生效")
	}
	// 零值回落默认：不应立刻超时
	ok := WithTimeoutFor(0, fakeSlowTool{delay: 1 * time.Millisecond})
	if _, err := ok.InvokableRun(context.Background(), "{}"); err != nil {
		t.Fatalf("零值超时应回落默认(2m): %v", err)
	}
}

// TestRunnerToolTimeoutGetter ToolTimeout getter 与 WithToolTimeout 注入语义一致：
// 零值→0；正值原样透出；≤0 不落字段（保持 0，由 WithTimeoutFor 回落缺省 120s）。
func TestRunnerToolTimeoutGetter(t *testing.T) {
	if got := NewRunner(nil, nil, nil).ToolTimeout(); got != 0 {
		t.Fatalf("零值 Runner.ToolTimeout() = %v, want 0", got)
	}
	r := NewRunner(nil, nil, nil).WithToolTimeout(5 * time.Minute)
	if got := r.ToolTimeout(); got != 5*time.Minute {
		t.Fatalf("WithToolTimeout(5m) 后 ToolTimeout() = %v, want 5m", got)
	}
	if got := NewRunner(nil, nil, nil).WithToolTimeout(-1 * time.Second).ToolTimeout(); got != 0 {
		t.Fatalf("WithToolTimeout(-1s) 不应落字段, ToolTimeout() = %v, want 0", got)
	}
}

// fakeSlowTool 最小可调用工具（若包内已有等价 fake 则复用）。
type fakeSlowTool struct{ delay time.Duration }

func (f fakeSlowTool) Info(ctx context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{Name: "fake_slow"}, nil
}
func (f fakeSlowTool) InvokableRun(ctx context.Context, args string, _ ...tool.Option) (string, error) {
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case <-time.After(f.delay):
		return "ok", nil
	}
}

// retryQuery 必须携带完整原 query：agentrun.RunWithEventsAndRetry 的 retryQuery 是
// **替换**语义而非追加——丢 q 会让重试轮只剩提示语（金标准 r1 实锤：合议 3/7 丢输入、
// 员工直派丢工单同根因）。本测试钉住该契约，防再次回归为「纯文案」。
func TestRetryQueryCarriesOriginalQuery(t *testing.T) {
	q := "【结论合议】以下是专家报告 JSON 数组：[{...}]（工单：内存占用 95%）"
	got := retryQuery(q)
	if !strings.HasPrefix(got, q) {
		t.Fatalf("重试 query 必须以完整原 query 开头（agentrun 重试为替换语义），got 前 80 字符: %.80s", got)
	}
	if !strings.Contains(got, "统一报告 schema") {
		t.Fatal("重试 query 缺重试提示语")
	}
}

// flakyOnceModel 首次 Generate 返回错误、其后透传的模型桩：驱动 agentrun 内部重试路径，
// 捕获每一轮实际送入模型的末条 user 消息。⚠ 必须同时实现 Generate 与 Stream（agentkit
// 已知坑：桩缺 Stream 会让内部路径失真）。
type flakyOnceModel struct {
	calls   atomic.Int32
	lastIn  []string // 每轮最后一条 user 消息内容
	inner   model.BaseChatModel
	failGen bool // 首次 Generate 失败
	failStr bool // 首次 Stream 失败
}

func (f *flakyOnceModel) record(input []*schema.Message) string {
	last := ""
	for _, m := range input {
		if m.Role == schema.User {
			last = m.Content
		}
	}
	f.lastIn = append(f.lastIn, last)
	return last
}

func (f *flakyOnceModel) Generate(ctx context.Context, input []*schema.Message, opts ...model.Option) (*schema.Message, error) {
	f.record(input)
	if f.calls.Add(1) == 1 && f.failGen {
		return nil, fmt.Errorf("模拟首轮 LLM 故障")
	}
	return f.inner.Generate(ctx, input, opts...)
}

func (f *flakyOnceModel) Stream(ctx context.Context, input []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	f.record(input)
	if f.calls.Add(1) == 1 && f.failStr {
		return nil, fmt.Errorf("模拟首轮 LLM 故障")
	}
	return f.inner.Stream(ctx, input, opts...)
}

// TestRetryRoundCarriesOriginalQuery 端到端钉住重试链路：首轮运行失败 → agentrun
// 以 retryQuery **替换**原 query 重跑——修复前 retryQuery 丢 q，重试轮只剩提示语
// （金标准 r1 实锤：合议 3/7 丢输入）。断言第二轮模型输入含完整原任务材料。
func TestRetryRoundCarriesOriginalQuery(t *testing.T) {
	orig := "【结论合议】专家报告 JSON 数组：[{\"agent\":\"memory\",\"conclusion\":\"异常\"}]（工单：内存占用 95%）"
	fm := &flakyOnceModel{inner: llm.NewMockChatModel(), failStr: true} // 开流后 adk 走 Stream：首轮故障注入到流路径
	out, err := agentrun.Run(context.Background(), agentrun.Config{
		Name: "t-verdict", Instruction: "你是测试 agent，直接输出 {\"agent_name\":\"t\"}",
		Model: fm,
	}, orig, agentrun.WithRetry(retryQuery(orig)))
	if err != nil {
		t.Fatalf("重试后应成功: %v", err)
	}
	if out == "" {
		t.Fatal("重试轮应产出输出")
	}
	if len(fm.lastIn) < 2 {
		t.Fatalf("应有两轮模型调用，实际 %d", len(fm.lastIn))
	}
	retryIn := fm.lastIn[len(fm.lastIn)-1]
	if !strings.Contains(retryIn, "内存占用 95%") || !strings.Contains(retryIn, "【结论合议】") {
		t.Fatalf("重试轮输入丢失原任务材料（修复回归！）: %.120s", retryIn)
	}
	if !strings.Contains(retryIn, "统一报告 schema") {
		t.Fatalf("重试轮输入缺重试提示语: %.120s", retryIn)
	}
}

// 重试守卫只读豁免回归（2026-10-07 生产实弹）：run_readonly_commands 类「run*」只读
// 执行器被动词段启发式判成变更类，首轮合法调用即挡死协议级重试（memory/network
// 报告校验失败后用户拿错误串收场）。注解显式只读的工具不得置位 tracker。
func TestSideEffectObserverReadonlyExempt(t *testing.T) {
	var tracker agentrun.SideEffectTracker
	readonly := map[string]bool{"run_readonly_commands": true, "run_analyzers": true}
	var forwarded []string
	onEvent := func(ev agentrun.Event) {
		if ev.Type == agentrun.EventToolCall {
			forwarded = append(forwarded, ev.Tool)
		}
	}
	obs := sideEffectObserver(&tracker, onEvent, readonly)

	// 只读工具：透传但不置位。
	obs(agentrun.Event{Type: agentrun.EventToolCall, Tool: "run_readonly_commands"})
	if tracker.Called() {
		t.Fatal("run_readonly_commands 不应计为变更类")
	}
	obs(agentrun.Event{Type: agentrun.EventToolCall, Tool: "run_analyzers"})
	if tracker.Called() {
		t.Fatal("run_analyzers 不应计为变更类")
	}
	// 未豁免的变更类工具照常置位。
	obs(agentrun.Event{Type: agentrun.EventToolCall, Tool: "execute_script"})
	if !tracker.Called() {
		t.Fatal("execute_script 应计为变更类")
	}
	// 事件全量透传（豁免不截断观测面）。
	if len(forwarded) != 3 {
		t.Fatalf("事件应全量透传 3 条，实际 %d: %v", len(forwarded), forwarded)
	}
}

// agentkit 层重试守卫放行判定（2026-10-08 评测实弹）：agentrun 内部 tracker 是纯名字
// 启发式、不经 sideEffectObserver 的只读过滤（91aa180 只覆盖了 bianque 侧一层）——
// run_readonly_commands 首轮合法调用即被 agentrun 守卫判变更挡死重试。修法=纯只读
// 工具集置 RetryAfterMutation；本 helper 是该判定的内核。
func TestStepToolsetMutating(t *testing.T) {
	ro := map[string]bool{"run_readonly_commands": true}
	// 注解只读豁免：纯只读工具集 → 无变更类（放行 agentrun 重试）。
	roSet := []tool.BaseTool{roFixedName{name: "run_readonly_commands"}, roFixedName{name: "get_system_inventory"}}
	if stepToolsetMutating(roSet, ro) {
		t.Fatal("注解只读工具集不应判含变更类")
	}
	// 编排面白名单豁免（无注解）：run_analyzers 不判变更。
	wl := []tool.BaseTool{roFixedName{name: "run_analyzers"}}
	if stepToolsetMutating(wl, nil) {
		t.Fatal("编排面白名单工具不应判含变更类")
	}
	// 真变更类在列 → 守卫保持。
	mix := []tool.BaseTool{roFixedName{name: "run_readonly_commands"}, roFixedName{name: "execute_script"}}
	if !stepToolsetMutating(mix, ro) {
		t.Fatal("含 execute_script 的工具集应判含变更类")
	}
	// 同名工具但无任何豁免 → 名字启发式照常判变更（守卫保持）。
	bare := []tool.BaseTool{roFixedName{name: "run_readonly_commands"}}
	if !stepToolsetMutating(bare, nil) {
		t.Fatal("无豁免时名字启发式应照常判变更")
	}
}

type roFixedName struct{ name string }

func (f roFixedName) Info(_ context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{Name: f.name}, nil
}

func (f roFixedName) InvokableRun(_ context.Context, _ string, _ ...tool.Option) (string, error) {
	return "", nil
}

// r6 实弹根修：readonlyTools 按双形态建键后，模型经别名用裸名/暴露名调只读工具
// 都不再被动词启发式误判变更类（此前裸名查表 MISS ⇒ tracker 置位 ⇒ 协议重试被拒）。
func TestSideEffectObserverReadonlyExemptDualForm(t *testing.T) {
	var tracker agentrun.SideEffectTracker
	readonly := map[string]bool{}
	markReadonlyTool(readonly, "ask-ops.run_readonly_commands")
	var forwarded []string
	obs := sideEffectObserver(&tracker, func(ev agentrun.Event) {
		if ev.Type == agentrun.EventToolCall {
			forwarded = append(forwarded, ev.Tool)
		}
	}, readonly)
	obs(agentrun.Event{Type: agentrun.EventToolCall, Tool: "run_readonly_commands"})
	obs(agentrun.Event{Type: agentrun.EventToolCall, Tool: "ask-ops.run_readonly_commands"})
	if tracker.Called() {
		t.Fatal("裸名/暴露名只读调用都不应计为变更类")
	}
	if len(forwarded) != 2 {
		t.Fatalf("事件应全量透传 2 条，实际 %d", len(forwarded))
	}
	obs(agentrun.Event{Type: agentrun.EventToolCall, Tool: "run_approved_command"})
	if !tracker.Called() {
		t.Fatal("run_approved_command 应计为变更类")
	}
}
