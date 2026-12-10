package contract

// 契约面单测（批次三百七十三 · P3-b 覆盖率补齐第一包）：
//
// scheduler/contract 是编排面**唯一的跨包边界**——scheduler 拆 14 簇时的破环点。
// 它的判据面全是纯函数/纯值（模式归一、槽位投影、决策树 winner 降级、调度上下文
// 注入、审批状态映射、执行耗时预算、轮 ctx 脱钩），零 IO 零并发——最该被钉住，
// 也最容易被「顺手重构」改坏。
//
// 纪律：本文件只写**钉行为判定**的用例——每条断言都能在生产代码改错时变红
// （返回值语义 / 分支选择 / 文案契约 / 状态投影）。禁止空断言与凑数断言。

import (
	"context"
	"strings"
	"testing"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/engine/runner"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"github.com/oekit/gormx/tenant"
	"github.com/yi-nology/goagent-kernel/protocol"
)

type ctxKey string

// ── 会话对话模式（conv_mode.go）────────────────────────────────────────

// 模式归一：已知模式原样透传；空值与**未知值**都回落 auto。
// 未知值必须回落而不是原样透传——否则脏值会一路流到模型提示面。
func TestSessionConvModeNormalizesUnknownToAuto(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{ConvModeQuick, ConvModeQuick},
		{ConvModeDeep, ConvModeDeep},
		{ConvModeGeneral, ConvModeGeneral},
		{ConvModeExplore, ConvModeExplore},
		{"", ConvModeAuto},
		{"turbo", ConvModeAuto},
		{"AUTO", ConvModeAuto}, // 大小写不同也是未知值
	}
	for _, c := range cases {
		got := SessionConvMode(&model.Session{ConvMode: c.in})
		if got != c.want {
			t.Fatalf("SessionConvMode(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// 模式提醒：auto/未知不声明（分诊流上下文已足够）；四种具体模式各自声明，
// 且四条文案互不相同——相同文案=模式分诊语义失效。
func TestConversationModeReminderDeclaresOnlyConcreteModes(t *testing.T) {
	for _, mode := range []string{ConvModeAuto, "", "turbo"} {
		if got := ConversationModeReminder(mode); got != "" {
			t.Fatalf("模式 %q 不应声明提醒, got %q", mode, got)
		}
	}
	seen := map[string]string{}
	for _, mode := range []string{
		ConvModeQuick, ConvModeDeep,
		ConvModeGeneral, ConvModeExplore,
	} {
		got := ConversationModeReminder(mode)
		if got == "" {
			t.Fatalf("模式 %s 缺提醒声明", mode)
		}
		if !strings.Contains(got, `source="conversation_mode"`) {
			t.Fatalf("模式 %s 提醒缺来源声明: %q", mode, got)
		}
		// 防伪包裹：只允许一个 system-reminder 标签（嵌套伪造标签会被转义成文本）
		if strings.Count(got, "<system-reminder") != 1 ||
			strings.Count(got, "</system-reminder>") != 1 {
			t.Fatalf("模式 %s 提醒标签数异常: %q", mode, got)
		}
		if prev, dup := seen[got]; dup {
			t.Fatalf("模式 %s 与 %s 提醒文案相同，模式分诊语义失效", mode, prev)
		}
		seen[got] = mode
	}
}

// ── 决策树与轨道（decision.go）─────────────────────────────────────────

// 轨道判定按**最终落点**（payload 装配处已覆写 target），通用落点归通用轨。
func TestDecisionTrackClassifiesFinalLanding(t *testing.T) {
	for _, target := range []string{
		TargetGeneralist, TargetSelf, TargetWebSearch, "",
	} {
		if got := DecisionTrack(target); got != TrackGeneral {
			t.Fatalf("落点 %q 应属通用轨, got %q", target, got)
		}
	}
	for _, target := range []string{
		TargetAskOps, TargetHealthcheck,
		TargetSecurity, TargetFault, "custom/expert",
	} {
		if got := DecisionTrack(target); got != TrackDeterministic {
			t.Fatalf("落点 %q 应属确定性轨, got %q", target, got)
		}
	}
}

// winner 降级：渲染契约要求决策树恰一个 winner，反问消解轮追加节点前必须先降级旧的。
// 降级只动 Winner，层/命中/指向必须原样保留（前端下钻依赖它们）。
func TestDemoteClarifyWinnersClearsEveryWinner(t *testing.T) {
	dec := &Decision{Trace: []TraceNode{
		{Layer: "keyword", Hit: true, Winner: true, Target: "ask-ops"},
		{Layer: "llm", Hit: true, Winner: true, Target: "generalist"},
		{Layer: "fallback", Hit: false},
	}}
	DemoteClarifyWinners(dec)
	for i, n := range dec.Trace {
		if n.Winner {
			t.Fatalf("节点 %d 仍带 winner: %+v", i, n)
		}
	}
	got := dec.Trace[0]
	if got.Layer != "keyword" || !got.Hit || got.Target != "ask-ops" {
		t.Fatalf("降级误改其它字段: %+v", got)
	}
	// 空 trace 不应 panic
	DemoteClarifyWinners(&Decision{})
}

// ── 槽位（slots.go）────────────────────────────────────────────────────

// 槽位投影：缺席 ≠ 否定（除非值为 "false"）；别的槽位不得污染 plan 投影。
func TestSlotsPlanTrueDistinguishesAbsentFromFalse(t *testing.T) {
	if (Slots{}).PlanTrue() {
		t.Fatal("槽位缺席时 PlanTrue 应为 false")
	}
	if (Slots{SlotPlan: Slot{Value: "false"}}).PlanTrue() {
		t.Fatal("值 false 时 PlanTrue 应为 false")
	}
	if !(Slots{SlotPlan: Slot{Value: "true"}}).PlanTrue() {
		t.Fatal("值 true 时 PlanTrue 应为 true")
	}
	if (Slots{SlotTask: Slot{Value: "true"}}).PlanTrue() {
		t.Fatal("task 槽位不得污染 plan 投影")
	}
}

func TestSlotsTaskNatureReadsTaskSlotOnly(t *testing.T) {
	s := WithSlot(nil, SlotTask,
		Slot{Value: TaskNatureAssess, Source: "keyword"})
	if got := s.TaskNature(); got != TaskNatureAssess {
		t.Fatalf("TaskNature = %q, want %q", got, TaskNatureAssess)
	}
	if got := (Slots{}).TaskNature(); got != "" {
		t.Fatalf("槽位缺席时 TaskNature 应为空串, got %q", got)
	}
}

// 槽位写入是跨簇唯一入口：nil map 惰性初始化、同键覆盖、异键并存。
func TestWithSlotLazilyInitializesAndOverwrites(t *testing.T) {
	var nilSlots Slots
	out := WithSlot(nilSlots, SlotPlan, Slot{Value: "true", Source: "rule"})
	if out == nil {
		t.Fatal("nil map 未惰性初始化")
	}
	if out[SlotPlan].Value != "true" || out[SlotPlan].Source != "rule" {
		t.Fatalf("槽位写入失真: %+v", out[SlotPlan])
	}
	out2 := WithSlot(out, SlotTask, Slot{Value: TaskNatureExecute})
	if out2[SlotPlan].Value != "true" {
		t.Fatal("新增槽位丢了旧槽位")
	}
	if out2[SlotTask].Value != TaskNatureExecute {
		t.Fatal("新槽位未写入")
	}
	out3 := WithSlot(out2, SlotPlan, Slot{Value: "false"})
	if out3[SlotPlan].Value != "false" {
		t.Fatal("同键未覆盖")
	}
	if out3[SlotTask].Value != TaskNatureExecute {
		t.Fatal("覆盖时丢了其它槽位")
	}
}

// ── 链运行态与环节选项（state.go）───────────────────────────────────────

// 序号自增是链内序号的单源：返回值与状态字段必须一致。
func TestChainRunStateNextSeqIsSingleCounter(t *testing.T) {
	st := &ChainRunState{}
	if got := st.NextSeq(); got != 1 {
		t.Fatalf("首次 NextSeq = %d, want 1", got)
	}
	if got := st.NextSeq(); got != 2 {
		t.Fatalf("二次 NextSeq = %d, want 2", got)
	}
	if st.Seq != 2 {
		t.Fatalf("Seq 未同步: %d", st.Seq)
	}
}

// 追加是链内 artifacts 的唯一写入口：追加而非覆盖，且 Last 指向最新一份。
func TestChainRunStateAppendKeepsHistoryAndLast(t *testing.T) {
	st := &ChainRunState{}
	r1 := &protocol.Report{AgentName: "ask-ops", Conclusion: "一"}
	st.Append(r1)
	if len(st.Chain) != 1 {
		t.Fatalf("首次追加后 Chain 长度 = %d, want 1", len(st.Chain))
	}
	if st.Last != r1 {
		t.Fatal("Last 未指向刚追加的报告")
	}
	r2 := &protocol.Report{AgentName: "generalist", Conclusion: "二"}
	st.Append(r2)
	if len(st.Chain) != 2 {
		t.Fatalf("二次追加后 Chain 长度 = %d, want 2", len(st.Chain))
	}
	if st.Chain[0].AgentName != "ask-ops" {
		t.Fatal("追加覆盖了历史产出")
	}
	if st.Last != r2 {
		t.Fatal("Last 未推进到最新报告")
	}
}

// 读面访问器（wf 并行波次的并发语义）：ChainView 是**调用时刻**的值快照——
// 后续 Append 不改变已取视图；视图元素与内部切片互不别名（值拷贝，不是切片头
// 共享）；LastReport 与 Append 写入的指针一致，空状态为 nil。
func TestChainRunStateAccessorsSnapshotAndLast(t *testing.T) {
	st := &ChainRunState{}
	if got := st.LastReport(); got != nil {
		t.Fatalf("空状态 LastReport 应为 nil, got %+v", got)
	}
	if got := st.ChainView(); len(got) != 0 {
		t.Fatalf("空状态 ChainView 应为空, got %d", len(got))
	}

	st.Append(&protocol.Report{AgentName: "a", Conclusion: "一"})
	view := st.ChainView()
	if len(view) != 1 || view[0].AgentName != "a" {
		t.Fatalf("快照内容失真: %+v", view)
	}
	st.Append(&protocol.Report{AgentName: "b", Conclusion: "二"})
	if len(view) != 1 {
		t.Fatalf("已取快照被后续 Append 改写: len=%d", len(view))
	}
	if got := st.LastReport(); got == nil || got.AgentName != "b" {
		t.Fatalf("LastReport 未推进到最新报告: %+v", got)
	}
	view[0].Conclusion = "外部改写"
	if st.Chain[0].Conclusion != "一" {
		t.Fatal("快照与内部切片别名共享（值拷贝失效）")
	}
}

// 环节选项构造器互不覆盖——三个字段由三条独立的 StepOpt 写入。
func TestStepOptsBuildersSetOnlyTheirOwnField(t *testing.T) {
	var o StepOpts
	WithPinnedSkills([]string{"k8s-audit", "log-parse"})(&o)
	if len(o.PinnedSkills) != 2 || o.PinnedSkills[0] != "k8s-audit" {
		t.Fatalf("钉扎技能写入失真: %+v", o.PinnedSkills)
	}
	WithArtifactsView("evidence")(&o)
	if o.ArtifactsView != "evidence" {
		t.Fatalf("视图档位写入失真: %q", o.ArtifactsView)
	}
	WithStepLabel("采集")(&o)
	if o.Label != "采集" {
		t.Fatalf("语义标签写入失真: %q", o.Label)
	}
	// 后写的构造器不得抹掉先写的字段
	if len(o.PinnedSkills) != 2 || o.ArtifactsView != "evidence" {
		t.Fatalf("构造器互相覆盖: %+v", o)
	}
}

// ── 共享工具（tools.go）────────────────────────────────────────────────

// 轮 ctx 脱钩：取消传播切断但**值保留**——值保留是取证/追踪的前提，
// 切断传播是「编排 ctx 已死时终态写入不被连坐」的前提。
func TestDetachTurnCtxCutsCancellationButKeepsValues(t *testing.T) {
	base := context.WithValue(context.Background(), ctxKey("trace"), "t-1")
	parent, cancel := context.WithCancel(base)
	detached := DetachTurnCtx(parent, 0)
	cancel()
	if parent.Err() == nil {
		t.Fatal("父 ctx 应已取消")
	}
	if detached.Err() != nil {
		t.Fatalf("脱钩 ctx 不应随父取消: %v", detached.Err())
	}
	if v, _ := detached.Value(ctxKey("trace")).(string); v != "t-1" {
		t.Fatalf("脱钩应保留 ctx 值, got %v", detached.Value(ctxKey("trace")))
	}
}

// budget<0 = 未脱钩（存量语义）：原样返回，父取消仍连坐。
func TestDetachTurnCtxNegativeBudgetKeepsParentCoupling(t *testing.T) {
	parent, cancel := context.WithCancel(context.Background())
	defer cancel()
	kept := DetachTurnCtx(parent, -1)
	cancel()
	if kept.Err() == nil {
		t.Fatal("budget<0 应原样返回（未脱钩），父取消应连坐")
	}
}

// 脱离编排生命周期的短超时写入上下文：有上限、独立于编排 ctx、cancel 生效。
func TestDetachedCtxIsIndependentBoundedContext(t *testing.T) {
	ctx, cancel := DetachedCtx()
	if ctx.Err() != nil {
		t.Fatalf("新建 detached ctx 不应已取消: %v", ctx.Err())
	}
	dl, ok := ctx.Deadline()
	if !ok {
		t.Fatal("detached ctx 应带超时上限")
	}
	if d := time.Until(dl); d <= 0 || d > 5*time.Second {
		t.Fatalf("超时上限应在 5s 内, got %v", d)
	}
	cancel()
	if ctx.Err() != context.Canceled {
		t.Fatalf("cancel 后 ctx.Err() = %v, want %v", ctx.Err(), context.Canceled)
	}
}

// 终态落库专用上下文（比 DetachedCtx 宽裕的 30s 预算）：有上限、独立、cancel 生效，
// 且必须带 tenant.WithoutScope 标记——编排 detached 写面按 sessionID 定位目标，
// 裸 ctx 会落 default 桶（批734 实弹：终态/恢复写面被静默拦成 0 行）。
func TestDetachedFinalizeCtxIsWiderAndTenantSkipped(t *testing.T) {
	ctx, cancel := DetachedFinalizeCtx()
	defer cancel()
	if ctx.Err() != nil {
		t.Fatalf("新建 finalize ctx 不应已取消: %v", ctx.Err())
	}
	if !tenant.ScopeSkipped(ctx) {
		t.Fatal("finalize ctx 必须标记 tenant.WithoutScope（否则写面落 default 桶）")
	}
	dl, ok := ctx.Deadline()
	if !ok {
		t.Fatal("finalize ctx 应带超时上限")
	}
	if d := time.Until(dl); d <= 5*time.Second || d > 30*time.Second {
		t.Fatalf("超时上限应宽于 DetachedCtx 且不超过 30s, got %v", d)
	}
	cancel()
	if ctx.Err() != context.Canceled {
		t.Fatalf("cancel 后 ctx.Err() = %v, want %v", ctx.Err(), context.Canceled)
	}
}

// 审批状态 → 环节终态映射：四种终态各有归属；**未知/空一律 failed**
// （兜底方向是失败，不是"停在等待"——否则环节行永久滞留 running）。
func TestApprovalToStepMapsTerminalStatus(t *testing.T) {
	cases := map[string]string{
		"approved":  StepApproved,
		"rejected":  StepRejected,
		"expired":   StepExpired,
		"cancelled": StepCancelled,
		"":          StepFailed,
		"pending":   StepFailed,
		"weird":     StepFailed,
	}
	for in, want := range cases {
		if got := ApprovalToStep(in); got != want {
			t.Fatalf("ApprovalToStep(%q) = %q, want %q", in, got, want)
		}
	}
}

// 执行器短名：去路径前缀，报错文案用；无路径时原样。
func TestExecutorShortNameStripsPath(t *testing.T) {
	cases := map[string]string{
		"/usr/local/bin/ssh": "ssh",
		"a/b/c":              "c",
		"ssh":                "ssh",
		"":                   "",
	}
	for in, want := range cases {
		if got := ExecutorShortName(in); got != want {
			t.Fatalf("ExecutorShortName(%q) = %q, want %q", in, got, want)
		}
	}
}

// 引导卡标题投影：nil 卡 → nil（调用方按 nil 跳过）；候选类型 → 标题列表。
func TestGuideTitlesProjectsTypeTitles(t *testing.T) {
	if got := GuideTitles(nil); got != nil {
		t.Fatalf("nil 卡应返回 nil, got %v", got)
	}
	got := GuideTitles(&GuideCard{Types: []GuideType{
		{Name: "http_api", Title: "HTTP API"},
		{Name: "ssh_key", Title: "SSH 密钥"},
	}})
	if len(got) != 2 || got[0] != "HTTP API" || got[1] != "SSH 密钥" {
		t.Fatalf("标题投影失真: %v", got)
	}
	if empty := GuideTitles(&GuideCard{}); len(empty) != 0 {
		t.Fatalf("无候选类型应为空, got %v", empty)
	}
}

// 调度上下文：目标优先级（集群 > 主机 > 本机）、槽位投影、方案意图投影，
// 以及恒在的禁复述纪律头。
func TestDispatchContextNoteProjectsDecisionFacts(t *testing.T) {
	clusterNote := DispatchContextNote(&model.Session{Cluster: "106"}, Decision{})
	if !strings.Contains(clusterNote, "诊断目标: K8s 集群 106") {
		t.Fatalf("集群目标投影缺失: %q", clusterNote)
	}
	hostNote := DispatchContextNote(&model.Session{Host: "10.0.0.1"}, Decision{})
	if !strings.Contains(hostNote, "诊断目标: 10.0.0.1") {
		t.Fatalf("主机目标投影缺失: %q", hostNote)
	}
	localNote := DispatchContextNote(&model.Session{}, Decision{})
	if !strings.Contains(localNote, "诊断目标: 本机") {
		t.Fatalf("本机目标投影缺失: %q", localNote)
	}
	// 集群与主机互斥：集群在场时不得被主机覆盖
	both := DispatchContextNote(&model.Session{Cluster: "106", Host: "10.0.0.1"}, Decision{})
	if !strings.Contains(both, "诊断目标: K8s 集群 106") {
		t.Fatalf("集群优先于主机: %q", both)
	}

	dec := Decision{Slots: Slots{
		SlotTarget:   Slot{Value: "host", Source: "keyword"},
		SlotStandard: Slot{Value: "cpu", Source: "keyword-hard"},
	}}
	note := DispatchContextNote(&model.Session{}, dec)
	if !strings.Contains(note, "目标类型: 远程主机（keyword）") {
		t.Fatalf("目标类型投影缺失: %q", note)
	}
	if !strings.Contains(note, "症状维度: cpu（keyword-hard）") {
		t.Fatalf("症状维度投影缺失: %q", note)
	}
	planDec := Decision{Slots: Slots{
		SlotPlan: Slot{Value: "true"},
	}}
	if !strings.Contains(DispatchContextNote(&model.Session{}, planDec), "方案意图: 是") {
		t.Fatalf("方案意图投影缺失")
	}
	// 无槽位时不得出现空的槽位行
	empty := DispatchContextNote(&model.Session{}, Decision{})
	if strings.Contains(empty, "目标类型:") || strings.Contains(empty, "症状维度:") ||
		strings.Contains(empty, "方案意图:") {
		t.Fatalf("无槽位时不得投影空行: %q", empty)
	}
	// 槽位在场但值为空 = 未判，不得投影出空的类型行
	blank := DispatchContextNote(&model.Session{}, Decision{
		Slots: Slots{SlotTarget: Slot{Value: "", Source: "keyword"}},
	})
	if strings.Contains(blank, "目标类型:") {
		t.Fatalf("空值槽位不得投影类型行: %q", blank)
	}
	// 禁复述纪律头恒在（模型曾把这段原文复述进报告）
	for _, n := range []string{clusterNote, hostNote, localNote, note, empty, blank} {
		if !strings.Contains(n, "禁止原样复述进报告") {
			t.Fatalf("缺禁复述纪律头: %q", n)
		}
	}
}

// 执行耗时预算：有 runner 读工具超时档；无 runner 返回 0（不限）。
func TestExecTimeoutReadsRunnerBudget(t *testing.T) {
	if got := ExecTimeout(&Deps{}); got != 0 {
		t.Fatalf("无 runner 时应为 0, got %v", got)
	}
	r := runner.NewRunner(nil, nil, nil).WithToolTimeout(90 * time.Second)
	if got := ExecTimeout(&Deps{Runner: r}); got != 90*time.Second {
		t.Fatalf("ExecTimeout = %v, want 90s", got)
	}
}
