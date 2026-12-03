package publish

// 事件发布面 真实单测（内部测试包：直接调未导出/包内符号，避免外部测试包
// 触发「import 兄弟子包」门禁）。
//
// 覆盖面：脱敏（凭据 + PII 价值面）→ 落库 → 总线广播 → Hub 直投三出口同源；
// 落库失败的丢弃计数与不广播；环节收口 / 旁路 / 工具面审计三个出口；
// 操作审计门的装配透传与缺省兜底。
//
// 纪律：每条断言钉一段真实行为（载荷形态、落库行、广播帧、计数、错误文案、
// 跳过/降级分支）；不改生产代码。

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"github.com/oagentkit/toolgate/policy"
	"github.com/oekit/pkg/pii"
	"github.com/yi-nology/goagent-kernel/eventbus"
)

// ── 测试替身 ────────────────────────────────────────────────────────────────

// fakeCore 发布簇的宿主替身：contract.Base（装配 + 日志）+ Dropped 计数。
type fakeCore struct {
	deps *contract.Deps

	mu      sync.Mutex
	logs    []string
	warns   []string
	dropped int64
}

func (f *fakeCore) Deps() *contract.Deps { return f.deps }

func (f *fakeCore) Logf(format string, args ...any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logs = append(f.logs, fmt.Sprintf(format, args...))
}

func (f *fakeCore) LogWarn(format string, args ...any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.warns = append(f.warns, fmt.Sprintf(format, args...))
}

// Dropped 丢事件累计并自增 1（与宿主语义同构：返回自增后的值）。
func (f *fakeCore) Dropped() int64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.dropped++
	return f.dropped
}

func (f *fakeCore) droppedCount() int64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.dropped
}

func (f *fakeCore) logDump() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return strings.Join(f.logs, "\n")
}

// ── 夹具 ────────────────────────────────────────────────────────────────────

// openMem SQLite 内存库（双方言仓库里 SQLite 是必跑路径）。
func openMem(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := repo.Migrate(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	return db
}

// pinPIIPolicy 固定 PII 全局策略（脱敏形态依赖它：缺省即开 + 三面全开 + mask）。
// 宿主在装配期注入策略，单测不能靠「当前进程恰好是缺省值」来断言形态。
func pinPIIPolicy(t *testing.T) {
	t.Helper()
	pii.SetEnabled(true)
	pii.SetSurfaces(pii.SurfaceAll)
	if err := pii.SetStrategy(pii.StrategyMask); err != nil {
		t.Fatal(err)
	}
}

// newPublisher 装配发布簇（withHub 决定是否装 Hub——nil Hub 是合法的未装配态）。
func newPublisher(t *testing.T, withHub bool) (*Publisher, *fakeCore, *gorm.DB, *eventbus.Bus, *eventbus.Hub) {
	t.Helper()
	db := openMem(t)
	bus := eventbus.New()
	var hub *eventbus.Hub
	if withHub {
		hub = eventbus.NewHub()
	}
	core := &fakeCore{deps: &contract.Deps{DB: db, Bus: bus, Hub: hub}}
	return New(core), core, db, bus, hub
}

// recvEvent 等一个事件（超时即失败）。
func recvEvent(t *testing.T, ch <-chan eventbus.Event) eventbus.Event {
	t.Helper()
	select {
	case ev := <-ch:
		return ev
	case <-time.After(5 * time.Second):
		t.Fatal("等待事件超时")
		return eventbus.Event{}
	}
}

// noEvent 断言在窗口内没有事件（用于「不广播」这类负向断言）。
func noEvent(t *testing.T, ch <-chan eventbus.Event) {
	t.Helper()
	select {
	case ev := <-ch:
		t.Fatalf("不应有事件，收到: type=%s level=%s payload=%v", ev.Type, ev.Level, ev.Payload)
	case <-time.After(300 * time.Millisecond):
	}
}

// oneEvent 按会话与类型取唯一一条落库事件。
func oneEvent(t *testing.T, db *gorm.DB, sessionID, typ string) model.Event {
	t.Helper()
	var row model.Event
	if err := db.Where("session_id = ? AND type = ?", sessionID, typ).
		Order("id ASC").First(&row).Error; err != nil {
		t.Fatal(err)
	}
	return row
}

// payloadOf 解出落库事件的载荷。
func payloadOf(t *testing.T, row model.Event) map[string]any {
	t.Helper()
	out := map[string]any{}
	if err := json.Unmarshal(row.Payload, &out); err != nil {
		t.Fatalf("事件载荷不是 JSON 对象: %v (raw=%s)", err, string(row.Payload))
	}
	return out
}

// ── 脱敏面 ──────────────────────────────────────────────────────────────────

// TestPubRedactsCredentialsAndPIIBeforeStoringAndBroadcasting 脱敏必须在落库与广播
// 之前生效：凭据形态（键值对/连接串/Bearer）与手机号值都被遮蔽，非敏感值不误伤。
func TestPubRedactsCredentialsAndPIIBeforeStoringAndBroadcasting(t *testing.T) {
	pinPIIPolicy(t)
	p, _, db, bus, _ := newPublisher(t, true)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch, unsub := bus.Subscribe(ctx)
	defer unsub()

	payload := map[string]any{
		"auth":  "password: hunter2secret",
		"dsn":   "postgres://admin:s3cret@10.0.0.1:5432/app",
		"phone": "我的手机号是 13812345678",
		"keep":  "普通文本",
	}
	p.Pub("s1", "c1", nil, eventbus.EventToolCall, "info", payload)

	// guardx v0.18.0 起 `auth` 进结构化凭证词表（guardx#45）⇒ 键内值**整值**打码
	//（此前值面 kv 规则留下 "password=****" 残形）。整值打码是该版本承诺语义且更严，
	// 期望值随迁；明文 hunter2secret 不得出现的不变量在下方的兜底门里钉着。
	want := map[string]string{
		// auth 命中 guardx 凭证词键表（credentialSuffixGeneral）⇒ **整值打码**
		// ——guardx「双模式与可配掩码」起的公开契约（凭证词键整值、可配掩码体，
		// 空串回落 "****"）。旧期望 password=****（保键形部分打码）是 guardx
		// 地板随迁（b3d37ed1）之前的形态，已随上游契约演进作废（bianque#9：
		// 探针实测 v0.29.0 对本 fixture 输出 auth→"****"，安全面是加强方向）。
		"auth":  "****",
		"dsn":   "postgres://admin:****@10.0.0.1:5432/app",
		"phone": "我的手机号是 138****5678",
		"keep":  "普通文本",
	}

	row := oneEvent(t, db, "s1", eventbus.EventToolCall)
	stored := payloadOf(t, row)
	for k, v := range want {
		if stored[k] != v {
			t.Fatalf("落库载荷 %q = %v，want %q（整行载荷: %v）", k, stored[k], v, stored)
		}
	}
	if strings.Contains(string(row.Payload), "hunter2secret") ||
		strings.Contains(string(row.Payload), "s3cret") ||
		strings.Contains(string(row.Payload), "13812345678") {
		t.Fatalf("落库载荷仍含明文敏感值: %s", string(row.Payload))
	}

	ev := recvEvent(t, ch)
	for k, v := range want {
		if ev.Payload[k] != v {
			t.Fatalf("广播载荷 %q = %v，want %q", k, ev.Payload[k], v)
		}
	}

	// 脱敏在副本上做：不回写调用方载荷（调用方可能还要用它做别的处置）。
	if payload["auth"] != "password: hunter2secret" {
		t.Fatalf("脱敏不得回写调用方载荷，got %v", payload["auth"])
	}
}

// TestPubStoresBroadcastsAndDeliversToHub 正常路径：bq_event 落一行、总线广播、
// Hub 直投——三出口同源且事件 ID 来自落库自增号。
func TestPubStoresBroadcastsAndDeliversToHub(t *testing.T) {
	p, _, db, bus, hub := newPublisher(t, true)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	busCh, unsubBus := bus.Subscribe(ctx)
	defer unsubBus()
	hubCh, unsubHub := hub.Subscribe("s1")
	defer unsubHub()

	stepID := uint64(42)
	p.Pub("s1", "c1", &stepID, eventbus.EventToolCall, "warn", map[string]any{"tool": "kubectl"})

	row := oneEvent(t, db, "s1", eventbus.EventToolCall)
	if row.Level != "warn" {
		t.Fatalf("落库 level = %q，want warn", row.Level)
	}
	if row.CaseID != "c1" {
		t.Fatalf("落库 case_id = %q，want c1", row.CaseID)
	}
	if row.StepID == nil || *row.StepID != stepID {
		t.Fatalf("落库 step_id = %v，want %d", row.StepID, stepID)
	}
	if got := payloadOf(t, row)["tool"]; got != "kubectl" {
		t.Fatalf("落库载荷 tool = %v，want kubectl", got)
	}

	ev := recvEvent(t, busCh)
	if ev.Type != eventbus.EventToolCall || ev.Level != "warn" {
		t.Fatalf("广播事件 = %s/%s，want %s/warn", ev.Type, ev.Level, eventbus.EventToolCall)
	}
	if ev.ID != row.ID {
		t.Fatalf("广播事件 ID = %d，want 落库自增号 %d", ev.ID, row.ID)
	}
	if ev.Payload["tool"] != "kubectl" {
		t.Fatalf("广播载荷 tool = %v，want kubectl", ev.Payload["tool"])
	}

	hev := recvEvent(t, hubCh)
	if hev.Type != eventbus.EventToolCall || hev.SessionID != "s1" {
		t.Fatalf("Hub 直投事件 = %s/%s，want %s/s1", hev.Type, hev.SessionID, eventbus.EventToolCall)
	}
}

// TestPubWithoutHubSkipsDirectDelivery Hub 未装配（nil）时不 panic、落库与广播照旧。
func TestPubWithoutHubSkipsDirectDelivery(t *testing.T) {
	p, _, db, bus, _ := newPublisher(t, false)
	if p.c.Deps().Hub != nil {
		t.Fatal("本用例的前提是 Hub 未装配")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch, unsub := bus.Subscribe(ctx)
	defer unsub()

	p.Pub("s1", "c1", nil, eventbus.EventToolCall, "info", map[string]any{"tool": "kubectl"})

	row := oneEvent(t, db, "s1", eventbus.EventToolCall)
	if row.Type != eventbus.EventToolCall {
		t.Fatalf("落库 type = %q，want %q", row.Type, eventbus.EventToolCall)
	}
	ev := recvEvent(t, ch)
	if ev.Type != eventbus.EventToolCall {
		t.Fatalf("广播 type = %q，want %q", ev.Type, eventbus.EventToolCall)
	}
}

// TestPubDropsEventWhenStoreFails 落库失败 ⇒ 丢弃计数自增 + 留痕 + **不广播**
// （广播出去但库里没有的事件会在 SSE 回放时凭空消失）。
func TestPubDropsEventWhenStoreFails(t *testing.T) {
	p, core, db, bus, _ := newPublisher(t, true)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch, unsub := bus.Subscribe(ctx)
	defer unsub()

	if err := db.Exec("DROP TABLE bq_event").Error; err != nil {
		t.Fatal(err)
	}
	p.Pub("s1", "c1", nil, eventbus.EventToolCall, "info", map[string]any{"tool": "kubectl"})

	if n := core.droppedCount(); n != 1 {
		t.Fatalf("丢事件计数 = %d，want 1", n)
	}
	logs := core.logDump()
	if !strings.Contains(logs, "事件落库失败") {
		t.Fatalf("落库失败须留痕：%q", logs)
	}
	if !strings.Contains(logs, "累计 1") {
		t.Fatalf("留痕须带累计丢弃数：%q", logs)
	}
	noEvent(t, ch)
}

// ── 三个出口 ────────────────────────────────────────────────────────────────

// TestStepFinishedEmitsStepFinishedEvent 环节收口事件：type=step_finished、level=info、
// 载荷 {agent, status}、step_id 非空。
func TestStepFinishedEmitsStepFinishedEvent(t *testing.T) {
	p, _, db, bus, _ := newPublisher(t, true)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch, unsub := bus.Subscribe(ctx)
	defer unsub()

	p.StepFinished("s1", "c1", 7, "k8s-diag", "succeeded")

	row := oneEvent(t, db, "s1", eventbus.EventStepFinished)
	if row.Level != "info" {
		t.Fatalf("level = %q，want info", row.Level)
	}
	if row.StepID == nil || *row.StepID != 7 {
		t.Fatalf("step_id = %v，want 7", row.StepID)
	}
	payload := payloadOf(t, row)
	if payload["agent"] != "k8s-diag" || payload["status"] != "succeeded" {
		t.Fatalf("载荷 = %v，want agent=k8s-diag status=succeeded", payload)
	}
	ev := recvEvent(t, ch)
	if ev.Type != eventbus.EventStepFinished {
		t.Fatalf("广播 type = %q，want %q", ev.Type, eventbus.EventStepFinished)
	}
}

// TestPublishSidePathSharesStoreAndBroadcast 旁路出口与主出口同路径（落库 + 广播）。
func TestPublishSidePathSharesStoreAndBroadcast(t *testing.T) {
	p, _, db, bus, _ := newPublisher(t, true)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch, unsub := bus.Subscribe(ctx)
	defer unsub()

	p.Publish("s2", "c2", nil, eventbus.EventToolPairingLeak, "warn",
		map[string]any{"reason": "declared_not_executed"})

	row := oneEvent(t, db, "s2", eventbus.EventToolPairingLeak)
	if row.Level != "warn" {
		t.Fatalf("level = %q，want warn", row.Level)
	}
	if got := payloadOf(t, row)["reason"]; got != "declared_not_executed" {
		t.Fatalf("载荷 reason = %v，want declared_not_executed", got)
	}
	ev := recvEvent(t, ch)
	if ev.Type != eventbus.EventToolPairingLeak {
		t.Fatalf("广播 type = %q，want %q", ev.Type, eventbus.EventToolPairingLeak)
	}
}

// TestPublishOperationAuditedEmitsAuditPayload 工具面审计事件：载荷含
// op_type/tool/mode/verdict/decider/rule_id/reason（审计可答「谁裁的、依据什么」）。
func TestPublishOperationAuditedEmitsAuditPayload(t *testing.T) {
	p, _, db, bus, _ := newPublisher(t, true)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch, unsub := bus.Subscribe(ctx)
	defer unsub()

	dec := policy.Decision{
		Verdict: policy.VerdictNeedHuman,
		Decider: policy.DeciderRule,
		RuleID:  "mutating_tool_guard",
		Reason:  "命中变异动词段",
	}
	p.PublishOperationAudited("s3", "c3", 9, "kubectl", dec, policy.ModeAuto)

	row := oneEvent(t, db, "s3", eventbus.EventOperationAudited)
	if row.Level != "info" {
		t.Fatalf("level = %q，want info", row.Level)
	}
	if row.StepID == nil || *row.StepID != 9 {
		t.Fatalf("step_id = %v，want 9", row.StepID)
	}
	payload := payloadOf(t, row)
	want := map[string]string{
		"op_type": "tool_call",
		"tool":    "kubectl",
		"mode":    string(policy.ModeAuto),
		"verdict": string(policy.VerdictNeedHuman),
		"decider": string(policy.DeciderRule),
		"rule_id": "mutating_tool_guard",
		"reason":  "命中变异动词段",
	}
	for k, v := range want {
		if payload[k] != v {
			t.Fatalf("载荷 %q = %v，want %q（整行载荷: %v）", k, payload[k], v, payload)
		}
	}
	ev := recvEvent(t, ch)
	if ev.Type != eventbus.EventOperationAudited {
		t.Fatalf("广播 type = %q，want %q", ev.Type, eventbus.EventOperationAudited)
	}
}

// ── 操作审计门 ──────────────────────────────────────────────────────────────

// TestGateReturnsConfiguredPolicyGate 已装配的审计门原样透传（同一个指针）。
func TestGateReturnsConfiguredPolicyGate(t *testing.T) {
	p, core, _, _, _ := newPublisher(t, true)
	g := policy.NewGate(nil, nil)
	core.deps.PolicyGate = g
	if got := p.Gate(); got != g {
		t.Fatalf("Gate() = %p，want 装配的同一个指针 %p", got, g)
	}
}

// TestGateFallsBackToConfirmSemantics 未装配审计门 ⇒ 返回非 nil 的兜底门，
// 语义为 confirm（缺省变更前人工审批）。
func TestGateFallsBackToConfirmSemantics(t *testing.T) {
	p, core, _, _, _ := newPublisher(t, true)
	core.deps.PolicyGate = nil
	g := p.Gate()
	if g == nil {
		t.Fatal("兜底门不得为 nil（调用方直接解引用）")
	}
	dec := g.Decide(context.Background(), policy.Op{
		Type: policy.OpPlanSubmit, Mode: policy.ModeConfirm, Risk: 1,
	})
	if dec.Verdict != policy.VerdictNeedHuman {
		t.Fatalf("兜底门裁决 = %q，want %q（confirm 语义：变更前人工审批）",
			dec.Verdict, policy.VerdictNeedHuman)
	}
	if dec.RuleID != "confirm_default" {
		t.Fatalf("兜底门裁决依据 = %q，want confirm_default", dec.RuleID)
	}
	if !strings.Contains(dec.Reason, "confirm 模式") {
		t.Fatalf("兜底门裁决理由须点明 confirm 模式：%q", dec.Reason)
	}
}

// TestPubRedactsSensitiveKeyNamesWithoutDamagingUsageFields 键名面（第二层纵深，
// 批次三百七十六）：值模式打不到的 **map 裸值形态**（{"password":"x"}）由键名面兜住；
// 而**计量字段不得被误伤**（prompt_tokens / total_tokens 原样留存）——
// 子串匹配「token」会把它们全打成 ****，那是比漏打更坏的数据损坏（用量数据被毁）。
func TestPubRedactsSensitiveKeyNamesWithoutDamagingUsageFields(t *testing.T) {
	pinPIIPolicy(t)
	p, _, db, bus, _ := newPublisher(t, true)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch, unsub := bus.Subscribe(ctx)
	defer unsub()

	payload := map[string]any{
		"password":      "hunter2secret",
		"auth_token":    "at-abcdef123456",
		"prompt_tokens": 1234,
		"total_tokens":  1801,
		"keep":          "普通文本",
	}
	p.Pub("s-keyname", "c1", nil, eventbus.EventToolCall, "info", payload)

	row := oneEvent(t, db, "s-keyname", eventbus.EventToolCall)
	stored := payloadOf(t, row)
	for _, k := range []string{"password", "auth_token"} {
		if stored[k] != "****" {
			t.Fatalf("敏感键 %q 应整值打码: %v", k, stored[k])
		}
	}
	if strings.Contains(string(row.Payload), "hunter2secret") ||
		strings.Contains(string(row.Payload), "at-abcdef123456") {
		t.Fatalf("凭据明文进了落库载荷: %s", string(row.Payload))
	}
	// 计量字段必须原样留存（JSON 往返后是 float64）
	if stored["prompt_tokens"] != float64(1234) {
		t.Fatalf("计量字段 prompt_tokens 被误伤: %v", stored["prompt_tokens"])
	}
	if stored["total_tokens"] != float64(1801) {
		t.Fatalf("计量字段 total_tokens 被误伤: %v", stored["total_tokens"])
	}
	if stored["keep"] != "普通文本" {
		t.Fatalf("非敏感值被改: %v", stored["keep"])
	}
	// 广播出去的载荷同样脱敏（三个出口同源）
	ev := recvEvent(t, ch)
	bp := ev.Payload
	if bp["password"] != "****" || bp["auth_token"] != "****" {
		t.Fatalf("广播载荷未脱敏: %v", bp)
	}
	// 不回写调用方载荷
	if payload["password"] != "hunter2secret" {
		t.Fatalf("调用方载荷被就地改写: %v", payload["password"])
	}
}
