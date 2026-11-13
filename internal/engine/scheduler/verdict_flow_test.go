package scheduler_test

// 故障链接线·结论合议会话级测试（spec 2026-09-15-verdict-judge-design Task 8）：
// ① 合议触发与综合输出：多专家低置信分裂 → verdict_judged 事件 + 合议校准置信度；
// ② 门关（JudgeEnabled 零值）链路照常收敛、无任何合议环节；
// ③ fail-open：合议 agent 被停用（experts 启停页同路径）→ 派发拒绝 → skip_error 留痕，
//    链路按现状聚合输出、会话照常 succeeded。

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/dispatch"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/adjudicate"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/llm"
	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// newJudgeFixture 通用夹具 + 合议门开（缺省 fault_chain 流，可变参指定其余流键——
// conf flows 键 ∈ fault_chain|pack_chain|patrol|healthcheck）。contract.Deps() 返回快照，
// 改合议三字段后 Swap 回去（与 TestStepTimeoutForcesFailure 同路径）。
func newJudgeFixture(t *testing.T, flows ...string) fixture {
	t.Helper()
	f := newFixture(t, time.Minute)
	deps := f.sched.Deps()
	deps.JudgeEnabled = true
	if len(flows) == 0 {
		flows = []string{adjudicate.FlowFaultChain}
	}
	jf := make(map[string]bool, len(flows))
	for _, fl := range flows {
		jf[fl] = true
	}
	deps.JudgeFlows = jf
	f.sched.Swap(deps)
	return f
}

// disableJudgePlug 在 f.sched 现有 contract.Deps 快照上重建 Plugboard 停用 verdict-judge
// （照 experts 启停页同路径：all=登记 slug 全集，disabled=被禁集合）。
func disableJudgePlug(f fixture) contract.Deps {
	deps := f.sched.Deps()
	deps.Plug = agents.NewPlugboard(deps.Reg.Slugs(), map[string]bool{adjudicate.JudgeSlug: false})
	return deps
}

func countSessionEvents(t *testing.T, f fixture, sessionID, typ string) int64 {
	t.Helper()
	var n int64
	f.db.Model(&model.Event{}).Where("session_id = ? AND type = ?", sessionID, typ).Count(&n)
	return n
}

func TestFaultChainJudgeRunsAndSummarizes(t *testing.T) {
	f := newJudgeFixture(t)
	sess := &model.Session{SessionID: "sess-judge-" + randHex(4), CaseID: "0915-vj1",
		Entry: "incident", Host: "localhost", Status: "created"}
	if err := f.db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}
	// 专项指令带【专项诊断】标记（Task 8 Step3 注入）→ mock 走 BQ_MOCK_SPECIALIST_LOW 分支：
	// 四个专项子环节低置信（含诚实信号「证据不足」），与日志时间线 high 报告构成置信度分裂触发门。
	t.Setenv("BQ_MOCK_SPECIALIST_LOW", "1")
	mustAdmit(t, f.db, sess.SessionID, "服务器负载异常波动，帮我看看是什么问题")
	status, err := f.sched.HandleTask(context.Background(), sess)
	if err != nil || status != "succeeded" {
		t.Fatalf("故障链应成功: %s %v", status, err)
	}
	var ev model.Event
	if err := f.db.Where("session_id = ? AND type = ?", sess.SessionID, "verdict_judged").
		Order("id DESC").First(&ev).Error; err != nil {
		t.Fatal("verdict_judged 事件缺失（合议未运行）")
	}
	if !strings.Contains(string(ev.Payload), `"trigger"`) {
		t.Fatalf("事件应带触发原因: %s", ev.Payload)
	}
	// 最终报告置信度=合议校准值（default verdict reply → medium；低值报告自述证据不足
	// 属诚实信号，上调一级合规）。
	if !strings.Contains(string(ev.Payload), `"confidence":"medium"`) {
		t.Fatalf("事件置信度应为合议校准值: %s", ev.Payload)
	}
}

func TestFaultChainJudgeFailOpen(t *testing.T) {
	// 合议环节失败 fail-open：把 verdict-judge 停用 → RunAgentStep 派发拒绝 →
	// runVerdictJudge 走 skip_error，链路按现状聚合输出、会话照常收敛。
	f := newJudgeFixture(t)
	f.sched.Swap(disableJudgePlug(f))
	sess := &model.Session{SessionID: "sess-judgefail-" + randHex(4), CaseID: "0915-vj4",
		Entry: "incident", Host: "localhost", Status: "created"}
	if err := f.db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}
	t.Setenv("BQ_MOCK_SPECIALIST_LOW", "1")
	mustAdmit(t, f.db, sess.SessionID, "服务器负载异常波动，帮我看看是什么问题")
	if status, err := f.sched.HandleTask(context.Background(), sess); err != nil || status != "succeeded" {
		t.Fatalf("fail-open 下故障链应照常收敛: %s %v", status, err)
	}
	if n := countSessionEvents(t, f, sess.SessionID, "verdict_judged"); n != 1 {
		t.Fatalf("skip_error 应留一条 skipped 合议事件, got %d", n)
	}
}

func TestFaultChainJudgeDisabledIsByteIdentical(t *testing.T) {
	f := newFixture(t, time.Minute) // JudgeEnabled=false（零值）
	sess := &model.Session{SessionID: "sess-judgeoff-" + randHex(4), CaseID: "0915-vj2",
		Entry: "incident", Host: "localhost", Status: "created"}
	if err := f.db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}
	t.Setenv("BQ_MOCK_SPECIALIST_LOW", "1")
	mustAdmit(t, f.db, sess.SessionID, "服务器负载异常波动，帮我看看是什么问题")
	if status, err := f.sched.HandleTask(context.Background(), sess); err != nil || status != "succeeded" {
		t.Fatalf("门关时故障链应照常: %s %v", status, err)
	}
	if n := countSessionEvents(t, f, sess.SessionID, "verdict_judged"); n != 0 {
		t.Fatalf("门关时不得有合议环节, got %d", n)
	}
}

// TestPatrolJudgeOnConflict Task 9：巡检链合议接线（spec §5 patrol 流）。夹具 AnalyzerFirst
// 为零值 false → 巡检走存量全量路径（逐域 LLM fanout），【专项诊断】前缀（patrolDomains
// 注入）+ BQ_MOCK_SPECIALIST_LOW 使四个专项域报告 low、ask-ops 采集 high → 置信度分裂
// 触发门 → 恰一次合议，会话照常 succeeded。patrol 无执行建议链路：合议只落裁决+置信度，
// 无门禁效果。
func TestPatrolJudgeOnConflict(t *testing.T) {
	f := newJudgeFixture(t, "patrol")
	sess := &model.Session{SessionID: "sess-vjp-" + randHex(4), CaseID: "0915-vj3",
		Entry: "patrol", Host: "localhost", Status: "created"}
	if err := f.db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}
	t.Setenv("BQ_MOCK_SPECIALIST_LOW", "1") // 专项域解释报告 low → 触发门 low/split
	mustAdmit(t, f.db, sess.SessionID, "做一次全身体检")
	if status, err := f.sched.HandleTask(context.Background(), sess); err != nil || status != "succeeded" {
		t.Fatalf("巡检应成功: %s %v", status, err)
	}
	if n := countSessionEvents(t, f, sess.SessionID, "verdict_judged"); n != 1 {
		t.Fatalf("巡检合议应触发一次, got %d", n)
	}
}

// TestFaultChainJudgeRejectBlocksApproval I3(a) 终审修复：「专家建议→合议 reject→只读收尾」
// 的会话级因果链（此前全仓缺失——mockSpecialistReply 恒 action=none，触不到 reject 门禁）。
// 模型句柄走 newSchedWithMock 先例（scheduler_test.go:504 的 Reply 钩子同型，此处无需门控
// 时序，直接在 MockChatModel 上设 Reply）：按标记分派——【专项诊断】→带执行建议的 low 专家
// 报告（kill_and_restart + requires_approval/execution，agent_name=mock-agent、summary 含
// 「证据不足」诚实信号）；【结论合议】→钉值裁决 verdicts:[{agent:"mock-agent",stance:"reject"}]、
// confidence=low。wantPlan=false 输入下若无否决将自动进方案提审，reject 后应只读收尾。
func TestFaultChainJudgeRejectBlocksApproval(t *testing.T) {
	f := newFixture(t, time.Minute)
	m := llm.NewMockChatModel()
	m.Reply = func(lastUser string) string {
		switch {
		case strings.Contains(lastUser, "【结论合议】"):
			return `{"agent_name":"workflow/verdict-judge","domain":"故障诊断",` +
				`"symptom":"检测对象：合议输入。","conclusion":"合议结论：执行建议与采集证据冲突，不予采信",` +
				`"verdicts":[{"agent":"mock-agent","stance":"reject","reason":"与证据冲突"}],` +
				`"confidence":"low","summary":"合议否决：建议来源报告未被采信","scope":"in"}`
		case strings.Contains(lastUser, "【专项诊断】"):
			return `{"agent_name":"mock-agent","domain":"mock","symptom":"检测对象：localhost（本机）。mock。",` +
				`"conclusion":"mock 专项占位结论：该域采集证据不足，无法定论",` +
				`"evidence":[{"tool":"mock","snippet":"mock snapshot ts=2026-09-07 err=0 pid=1","interpretation":"占位证据"}],` +
				`"recommendation":{"action":"kill_and_restart","steps":["systemctl restart mock-app"],` +
				`"requires_execution":true,"requires_approval":true},` +
				`"confidence":"low","summary":"该域采集证据不足，无法定论（mock 低置信夹具）","scope":"in"}`
		}
		return llm.MockReplyText() // 日志时间线/根因环节：默认 high 无建议报告
	}
	sched := f.newSchedWithMock(t, m)
	deps := sched.Deps() // newSchedWithModel 重建的调度器无合议配置，补开门（同 newJudgeFixture 路径）
	deps.JudgeEnabled = true
	deps.JudgeFlows = map[string]bool{adjudicate.FlowFaultChain: true}
	sched.Swap(deps)

	sess := &model.Session{SessionID: "sess-vjrej-" + randHex(4), CaseID: "0915-vj5",
		Entry: "incident", Host: "localhost", Status: "created"}
	if err := f.db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}
	mustAdmit(t, f.db, sess.SessionID, "服务器负载异常波动，帮我看看是什么问题")
	if status, err := sched.HandleTask(context.Background(), sess); err != nil || status != "succeeded" {
		t.Fatalf("合议否决后会话应只读收尾成功: %s %v", status, err)
	}
	// ① 无审批提审：reject 门禁阻塞自动进方案（合议唯一「牙齿」）。
	if n := countSessionEvents(t, f, sess.SessionID, "approval_requested"); n != 0 {
		t.Fatalf("合议 reject 必须阻塞自动提审, approval_requested=%d", n)
	}
	// ② 合议裁决在案。
	if n := countSessionEvents(t, f, sess.SessionID, "verdict_judged"); n != 1 {
		t.Fatalf("合议裁决事件缺失, got %d", n)
	}
	// ③ 终报含否决留痕（Summary 注记进 Markdown 渲染的小结行）。
	row, _, err := f.sessions.Get(context.Background(), sess.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(row.FinalReport, "【合议否决】") {
		t.Fatalf("FinalReport 应含否决留痕: %s", row.FinalReport)
	}
}

// —— pack_chain 合议接线（spec §9 四链全量的覆盖缺口：pack_chain 是唯一 reject 门禁 +
// wantPlan 衔接都活跃却无回归防护的链路，评审 2026-09-15）——

// perfChainDefs 测试链：入口 workflow/perf-tuning（seed 注册 agent——Guard 边齐、
// packKnownChains 白名单成员），Chains 表拦截其原直派语义（平台化编排链数据化的真实
// 装配路径）。步骤经其 dispatch_allow 边指向两名叶子专家：带【专项诊断】标记的走
// mockSpecialistReply 低置信分支，无标记的走默认 high 报告——构成置信度分裂触发合议门。
func perfChainDefs() map[string]*agents.ChainDef {
	return map[string]*agents.ChainDef{
		"workflow/perf-tuning": {
			// v3 图模型（spec 2026-10-22 §5.9：v2 树执行面已退役）。
			Slug: "workflow/perf-tuning", Name: "性能调优链",
			Graph: &agents.GraphDef{
				Version: agents.GraphVersion,
				Nodes: []agents.GraphNode{
					{ID: "n1", Type: agents.GraphNodeAgent, Agent: "specialists/memory-analysis", Instruction: "【专项诊断】针对 {{input}} 做内存域专项检查"},
					{ID: "n2", Type: agents.GraphNodeAgent, Agent: "specialists/io-analysis", Instruction: "对 {{input}} 做 IO 域协查"},
				},
				Edges: []agents.GraphEdge{{From: "n1", To: "n2"}},
			},
		},
	}
}

// grantPackChain 测试链装配：链顶补 verdict-judge 派发边（生产装载期由 packs 加载器
// autoGrantVerdictJudge 同款授权）+ Chains 表注入。Guard 在构建期物化 allow 矩阵
// （agentkit dispatch），补边后必须重建 Guard，否则合议环节被拓扑拒绝、fail-open 成
// skip_error 假绿。
func grantPackChain(sched *scheduler.Scheduler, chains map[string]*agents.ChainDef) {
	deps := sched.Deps()
	for slug := range chains {
		if def, ok := deps.Reg.Get(slug); ok && !slices.Contains(def.DispatchAllow, agents.JudgeWorkflowSlug) {
			def.DispatchAllow = append(def.DispatchAllow, agents.JudgeWorkflowSlug)
		}
	}
	deps.Guard = dispatch.NewGuard(deps.Reg, 5)
	deps.Chains = chains
	sched.Swap(deps)
}

// ① 合议触发与留痕：链步骤置信度分裂 → verdict_judged（flow=pack_chain）+ 校准置信度。
func TestPackChainJudgeRunsAndSummarizes(t *testing.T) {
	f := newJudgeFixture(t, "pack_chain")
	grantPackChain(f.sched, perfChainDefs())
	sess := &model.Session{SessionID: "sess-pcj-" + randHex(4), CaseID: "0915-pcj1",
		Entry: "incident", Host: "localhost", Status: "created"}
	if err := f.db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}
	t.Setenv("BQ_MOCK_SPECIALIST_LOW", "1")
	mustAdmit(t, f.db, sess.SessionID, "系统吞吐量明显下降，像是性能瓶颈")
	status, err := f.sched.HandleTask(context.Background(), sess)
	if err != nil || status != "succeeded" {
		t.Fatalf("包链应成功: %s %v", status, err)
	}
	var ev model.Event
	if err := f.db.Where("session_id = ? AND type = ?", sess.SessionID, "verdict_judged").
		Order("id DESC").First(&ev).Error; err != nil {
		t.Fatal("verdict_judged 事件缺失（pack_chain 合议未运行）")
	}
	if !strings.Contains(string(ev.Payload), `"flow":"pack_chain"`) {
		t.Fatalf("事件应标记 pack_chain 流: %s", ev.Payload)
	}
	if strings.Contains(string(ev.Payload), `"skipped"`) {
		t.Fatalf("合议环节被跳过（fail-open 假绿，多半是链顶缺 verdict-judge 派发边）: %s", ev.Payload)
	}
	if !strings.Contains(string(ev.Payload), `"confidence":"medium"`) {
		t.Fatalf("事件置信度应为合议校准值: %s", ev.Payload)
	}
}

// ② reject 门禁：链步骤带执行建议 → 合议 reject 来源报告 → 无 approval_requested、
// 只读收尾 + 否决留痕（与 fault_chain 同语义；pack_chain 的 recSource 取链内报告）。
func TestPackChainJudgeRejectBlocksApproval(t *testing.T) {
	f := newFixture(t, time.Minute)
	m := llm.NewMockChatModel()
	m.Reply = func(lastUser string) string {
		switch {
		case strings.Contains(lastUser, "【结论合议】"):
			return `{"agent_name":"workflow/verdict-judge","domain":"故障诊断",` +
				`"symptom":"检测对象：合议输入。","conclusion":"合议结论：执行建议与采集证据冲突，不予采信",` +
				`"verdicts":[{"agent":"mock-agent","stance":"reject","reason":"与证据冲突"}],` +
				`"confidence":"low","summary":"合议否决：建议来源报告未被采信","scope":"in"}`
		case strings.Contains(lastUser, "【专项诊断】"):
			return `{"agent_name":"mock-agent","domain":"mock","symptom":"检测对象：localhost（本机）。mock。",` +
				`"conclusion":"mock 专项占位结论：该域采集证据不足，无法定论",` +
				`"evidence":[{"tool":"mock","snippet":"mock snapshot ts=2026-09-07 err=0 pid=1","interpretation":"占位证据"}],` +
				`"recommendation":{"action":"kill_and_restart","steps":["systemctl restart mock-app"],` +
				`"requires_execution":true,"requires_approval":true},` +
				`"confidence":"low","summary":"该域采集证据不足，无法定论（mock 低置信夹具）","scope":"in"}`
		}
		return llm.MockReplyText()
	}
	sched := f.newSchedWithMock(t, m)
	deps := sched.Deps()
	deps.JudgeEnabled = true
	deps.JudgeFlows = map[string]bool{"pack_chain": true}
	sched.Swap(deps)
	grantPackChain(sched, perfChainDefs())

	sess := &model.Session{SessionID: "sess-pcjrej-" + randHex(4), CaseID: "0915-pcj2",
		Entry: "incident", Host: "localhost", Status: "created"}
	if err := f.db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}
	mustAdmit(t, f.db, sess.SessionID, "系统吞吐量明显下降，像是性能瓶颈")
	if status, err := sched.HandleTask(context.Background(), sess); err != nil || status != "succeeded" {
		t.Fatalf("合议否决后包链应只读收尾成功: %s %v", status, err)
	}
	if n := countSessionEvents(t, f, sess.SessionID, "approval_requested"); n != 0 {
		t.Fatalf("合议 reject 必须阻塞自动提审, approval_requested=%d", n)
	}
	if n := countSessionEvents(t, f, sess.SessionID, "verdict_judged"); n != 1 {
		t.Fatalf("合议裁决事件缺失, got %d", n)
	}
	row, _, err := f.sessions.Get(context.Background(), sess.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(row.FinalReport, "【合议否决】") {
		t.Fatalf("FinalReport 应含否决留痕: %s", row.FinalReport)
	}
}
