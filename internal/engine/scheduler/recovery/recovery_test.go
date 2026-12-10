package recovery

// 恢复面真实单测（内部测试包：直接调未导出方法，避免 go 路由的 goroutine 竞态）。
//
// 覆盖面：协作式取消注册表 / panic 就地收敛 / 审批中断恢复（deny by default +
// 批准重入）/ running 搁浅回收（本副本事件静默 + 他副本心跳租约）/ 启动孤儿对账 /
// 悬挂环节结算。
//
// 纪律：每个断言钉一段真实行为（终态、终报文案、事件载荷、状态迁移、跳过分支），
// 不断言常量等于自身；不改生产代码。

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"git.enjoye.top/enjoydream/bianque/internal/engine/events"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"github.com/oagentkit/toolgate/policy"
	"github.com/yi-nology/goagent-kernel/eventbus"
	"github.com/yi-nology/goagent-kernel/protocol"
)

// ── 测试替身 ────────────────────────────────────────────────────────────────

// pubCall 记录一次 Pub 调用（事件类型/级别/载荷）。
type pubCall struct {
	typ     string
	level   string
	payload map[string]any
}

// fakePublisher 事件出口替身：只覆写 Pub / StepFinished，其余方法走嵌入接口——
// 未覆写的方法一旦被调用即 panic（=「不该走到这条路」的信号）。
type fakePublisher struct {
	contract.Publisher

	mu           sync.Mutex
	pubs         []pubCall
	stepFinished []string
}

func (f *fakePublisher) Pub(sessionID, caseID string, stepID *uint64, typ, level string, payload map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pubs = append(f.pubs, pubCall{typ: typ, level: level, payload: payload})
}

func (f *fakePublisher) PubEvent(sessionID, caseID string, stepID *uint64, ev events.Event) {
	f.Pub(sessionID, caseID, stepID, ev.Type, ev.Level, ev.Payload)
}

func (f *fakePublisher) StepFinished(sessionID, caseID string, stepID uint64, agent, status string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stepFinished = append(f.stepFinished, agent+"/"+status)
}

// snapshot 事件快照（恢复路径的异步分支会并发写，故取副本）。
func (f *fakePublisher) snapshot() []pubCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]pubCall, len(f.pubs))
	copy(out, f.pubs)
	return out
}

// find 首个匹配事件类型的调用（未命中返回零值 + false）。
func (f *fakePublisher) find(typ string) (pubCall, bool) {
	for _, p := range f.snapshot() {
		if p.typ == typ {
			return p, true
		}
	}
	return pubCall{}, false
}

func (f *fakePublisher) countType(typ string) int {
	n := 0
	for _, p := range f.snapshot() {
		if p.typ == typ {
			n++
		}
	}
	return n
}

// fakeGate 审批闸门替身：只覆写 AwaitDecision（恢复重入取凭据的唯一入口）。
type fakeGate struct {
	contract.ApprovalGate

	status string
	token  string
	note   string
	err    error
	calls  int
}

func (f *fakeGate) AwaitDecision(ctx context.Context, approvalID string) (string, string, string, error) {
	f.calls++
	return f.status, f.token, f.note, f.err
}

// fakePlanner 规划面替身：只覆写 ExecuteAndVerify / FinalizePlanOnly。
type fakePlanner struct {
	contract.Planner

	final      *protocol.Report
	execErr    error
	execCalls  int
	planCalls  int
	gotPlanID  uint64
	gotToken   string
	onExecute  func(ctx context.Context)
	onPlanOnly func()
}

func (f *fakePlanner) ExecuteAndVerify(ctx context.Context, sess *model.Session, planStepID uint64,
	approvalID string, plan *protocol.Report, token string) (*protocol.Report, error) {
	f.execCalls++
	f.gotPlanID = planStepID
	f.gotToken = token
	if f.onExecute != nil {
		f.onExecute(ctx)
	}
	if f.execErr != nil {
		return nil, f.execErr
	}
	return f.final, nil
}

func (f *fakePlanner) FinalizePlanOnly(plan *protocol.Report) *protocol.Report {
	f.planCalls++
	if f.onPlanOnly != nil {
		f.onPlanOnly()
	}
	return f.final
}

// fakeFinalizer 收尾面替身：只覆写 FinalizeCancelled / FinalizeSteered。
type fakeFinalizer struct {
	contract.Finalizer

	cancelledCalls int
	steeredCalls   int
	cancelledExtra map[string]any
}

func (f *fakeFinalizer) FinalizeCancelled(db *gorm.DB, sess *model.Session, extra map[string]any) {
	f.cancelledCalls++
	f.cancelledExtra = extra
}

func (f *fakeFinalizer) FinalizeSteered(ctx context.Context, db *gorm.DB, sess *model.Session) (string, error) {
	f.steeredCalls++
	return "", nil
}

// fakeQueue 队列面替身：只覆写 InterruptedStepsNote（中断说明写进终报正文）。
type fakeQueue struct {
	contract.Queue

	note  string
	calls int
	// budgetOK 自动续跑预算判定（缺省 true；批695 续跑路径用，存量路径不调）。
	budgetOK bool
}

func (f *fakeQueue) InterruptedStepsNote(ctx context.Context, db *gorm.DB, sessionID string, includeRunning bool) string {
	f.calls++
	return f.note
}

func (f *fakeQueue) BudgetState(*model.Session) (string, bool) {
	if f.budgetOK {
		return "", true
	}
	return "continuation_budget_exhausted", false
}

// fakeCore 宿主面替身：实现 recovery.Core 全部方法。
type fakeCore struct {
	deps    *contract.Deps
	pub     *fakePublisher
	planner *fakePlanner
	fin     *fakeFinalizer
	queue   *fakeQueue
	booted  time.Time

	mu    sync.Mutex
	logs  []string
	warns []string
}

func newFakeCore(db *gorm.DB) *fakeCore {
	return &fakeCore{
		deps:    &contract.Deps{DB: db, InstanceID: "replica-a"},
		pub:     &fakePublisher{},
		planner: &fakePlanner{},
		fin:     &fakeFinalizer{},
		queue:   &fakeQueue{budgetOK: true},
		booted:  time.Now(),
	}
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

func (f *fakeCore) Publisher() contract.Publisher { return f.pub }
func (f *fakeCore) Planner() contract.Planner     { return f.planner }
func (f *fakeCore) Finalizer() contract.Finalizer { return f.fin }
func (f *fakeCore) Queue() contract.Queue         { return f.queue }
func (f *fakeCore) BootedAt() time.Time           { return f.booted }

// logDump 日志全文（断言「恢复收敛结算悬挂环节」等日志路径）。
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

func getSession(t *testing.T, db *gorm.DB, id string) *model.Session {
	t.Helper()
	s, err := repo.GetSession(context.Background(), db, id)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func getStep(t *testing.T, db *gorm.DB, id uint64) *model.CaseStep {
	t.Helper()
	s, err := repo.GetStep(context.Background(), db, id)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// waitFor 轮询等待条件成立（恢复路径的异步分支用）。
func waitFor(t *testing.T, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("等待条件超时")
}

// approvalFixture 造「waiting_approval 会话 + 审批环节行 + 审批单」三件套
// （审批单入库，供 RecoverApproved 扫描路径消费）。
func approvalFixture(t *testing.T, db *gorm.DB, sessionID, status string, decidedAgo time.Duration) (*model.Session, *model.Approval, *model.CaseStep) {
	t.Helper()
	ctx := context.Background()
	sess := &model.Session{
		SessionID: sessionID, CaseID: "case-" + sessionID, Entry: "incident",
		Status: model.SessionWaitingApproval,
	}
	if err := repo.CreateSession(ctx, db, sess); err != nil {
		t.Fatal(err)
	}
	step := &model.CaseStep{
		CaseID: sess.CaseID, SessionID: sessionID, Seq: 1,
		AgentSlug: "compliance/change-control", StepType: "approval",
		Status: contract.StepWaitingApproval,
	}
	if err := repo.CreateStep(ctx, db, step); err != nil {
		t.Fatal(err)
	}
	decided := time.Now().Add(-decidedAgo)
	a := &model.Approval{
		ApprovalID: "ap-" + sessionID, CaseID: sess.CaseID, SessionID: sessionID, StepID: step.ID,
		PlanReport: json.RawMessage(`{"conclusion":"恢复方案"}`), PlanHash: "hash-" + sessionID,
		RequestType: "restart", RiskLevel: 2, Status: status,
		ExpiresAt: decided, DecidedAt: &decided,
	}
	if err := repo.CreateApproval(ctx, db, a); err != nil {
		t.Fatal(err)
	}
	return sess, a, step
}

// resumeFixture 造「waiting_approval 会话 + 方案环节 + 审批环节（挂父方案环节）」，
// 审批单只在内存里构造（resumeApproved 直接收单据，不回库读）。
func resumeFixture(t *testing.T, db *gorm.DB, sessionID, policyMode string,
	planReport json.RawMessage) (*model.Session, *model.Approval, *model.CaseStep, *model.CaseStep) {
	t.Helper()
	ctx := context.Background()
	sess := &model.Session{
		SessionID: sessionID, CaseID: "case-" + sessionID, Entry: "incident",
		Status: model.SessionWaitingApproval, PolicyMode: policyMode,
	}
	if err := repo.CreateSession(ctx, db, sess); err != nil {
		t.Fatal(err)
	}
	planStep := &model.CaseStep{
		CaseID: sess.CaseID, SessionID: sessionID, Seq: 1,
		AgentSlug: "workflow/heal-plan", StepType: "plan", Status: "succeeded",
	}
	if err := repo.CreateStep(ctx, db, planStep); err != nil {
		t.Fatal(err)
	}
	apStep := &model.CaseStep{
		CaseID: sess.CaseID, SessionID: sessionID, ParentStepID: &planStep.ID, Seq: 2,
		AgentSlug: "compliance/change-control", StepType: "approval", Status: contract.StepWaitingApproval,
	}
	if err := repo.CreateStep(ctx, db, apStep); err != nil {
		t.Fatal(err)
	}
	a := &model.Approval{
		ApprovalID: "ap-" + sessionID, CaseID: sess.CaseID, SessionID: sessionID, StepID: apStep.ID,
		PlanReport: planReport, Status: model.ApprovalApproved,
		ExpiresAt: time.Now().Add(-time.Hour),
	}
	return sess, a, apStep, planStep
}

// ── 1. 取消注册表 ───────────────────────────────────────────────────────────

func TestCancelRegistryRegisterUnregister(t *testing.T) {
	core := newFakeCore(nil)
	r := &Recovery{c: core}

	if r.Cancel("sess-absent") {
		t.Fatal("未注册会话不应可取消")
	}
	if got := r.ActiveTurns(); got != 0 {
		t.Fatalf("空注册表计数应为 0: %d", got)
	}

	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	cleanup := r.TrackCancel("sess-1", cancel)

	if got := r.ActiveTurns(); got != 1 {
		t.Fatalf("注册后计数应为 1: %d", got)
	}
	if !r.Cancel("sess-1") {
		t.Fatal("已注册会话应可取消")
	}
	if got := context.Cause(ctx); !errors.Is(got, contract.ErrUserCancelled) {
		t.Fatalf("Cancel 的 cause 应为 ErrUserCancelled: %v", got)
	}

	cleanup()
	if got := r.ActiveTurns(); got != 0 {
		t.Fatalf("注销后计数应回到 0: %d", got)
	}
	if r.Cancel("sess-1") {
		t.Fatal("注销后不应再可取消")
	}
}

func TestCancelCauseUsesCustomReason(t *testing.T) {
	core := newFakeCore(nil)
	r := &Recovery{c: core}
	custom := errors.New("自定义中止原因")

	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	r.TrackCancel("sess-2", cancel)

	if !r.CancelCause("sess-2", custom) {
		t.Fatal("已注册会话应可取消")
	}
	if got := context.Cause(ctx); !errors.Is(got, custom) {
		t.Fatalf("cause 应为自定义原因: %v", got)
	}
}

func TestCancelAllTurnsCancelsEveryRegisteredTurn(t *testing.T) {
	core := newFakeCore(nil)
	r := &Recovery{c: core}
	ctx1, cancel1 := context.WithCancelCause(context.Background())
	defer cancel1(nil)
	ctx2, cancel2 := context.WithCancelCause(context.Background())
	defer cancel2(nil)
	r.TrackCancel("sess-a", cancel1)
	r.TrackCancel("sess-b", cancel2)

	cause := errors.New("排水收刀")
	r.CancelAllTurns(cause)

	for i, c := range []context.Context{ctx1, ctx2} {
		if got := context.Cause(c); !errors.Is(got, cause) {
			t.Fatalf("第 %d 个在途轮 cause 应为收刀原因: %v", i+1, got)
		}
	}
	// 批量取消只触发回调，不清注册表（注销由句柄持有方的 cleanup 负责）。
	if got := r.ActiveTurns(); got != 2 {
		t.Fatalf("批量取消后计数应仍为 2: %d", got)
	}
}

func TestTurnsFacadeCountsAndCancels(t *testing.T) {
	core := newFakeCore(nil)
	r := &Recovery{c: core}
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	r.TrackCancel("sess-f", cancel)

	turns := Turns{R: r}
	if got := turns.Active(); got != 1 {
		t.Fatalf("Turns.Active 应为 1: %d", got)
	}
	cause := errors.New("停机排水")
	turns.CancelAll(cause)
	if got := context.Cause(ctx); !errors.Is(got, cause) {
		t.Fatalf("Turns.CancelAll 应透传 cause: %v", got)
	}
}

// ── 2. panic 就地收敛 ───────────────────────────────────────────────────────

func TestRecoverPanicConvergesSessionToFailed(t *testing.T) {
	db := openMem(t)
	ctx := context.Background()
	core := newFakeCore(db)
	r := NewRecovery(core)
	sess := &model.Session{
		SessionID: "sess-panic", CaseID: "case-panic", Entry: "incident", Status: model.SessionRunning,
	}
	if err := repo.CreateSession(ctx, db, sess); err != nil {
		t.Fatal(err)
	}

	func() {
		defer r.RecoverPanic(ctx, sess)
		panic("编排内部炸了")
	}()

	got := getSession(t, db, "sess-panic")
	if got.Status != model.SessionFailed {
		t.Fatalf("panic 后会话应落 failed: %s", got.Status)
	}
	want := "## 会话失败\n\n编排内部错误(panic): 编排内部炸了"
	if got.FinalReport != want {
		t.Fatalf("终报文案不符:\n got=%q\nwant=%q", got.FinalReport, want)
	}

	te, ok := core.pub.find(eventbus.EventTurnEnded)
	if !ok {
		t.Fatal("panic 应发布 turn_ended")
	}
	if te.level != "error" {
		t.Fatalf("turn_ended 级别应为 error: %s", te.level)
	}
	if te.payload["closed_by"] != "panic" {
		t.Fatalf("turn_ended closed_by 应为 panic: %v", te.payload["closed_by"])
	}
	if te.payload["status"] != model.SessionFailed {
		t.Fatalf("turn_ended status 应为 failed: %v", te.payload["status"])
	}
	if errText, _ := te.payload["error"].(string); !strings.Contains(errText, "编排内部错误(panic)") {
		t.Fatalf("turn_ended error 应含 panic 说明: %v", te.payload["error"])
	}

	sf, ok := core.pub.find(eventbus.EventSessionFinished)
	if !ok {
		t.Fatal("panic 应发布 session_finished")
	}
	if sf.level != "error" {
		t.Fatalf("session_finished 级别应为 error: %s", sf.level)
	}
	if errText, _ := sf.payload["error"].(string); !strings.Contains(errText, "编排内部错误(panic)") {
		t.Fatalf("session_finished error 应含 panic 说明: %v", sf.payload["error"])
	}
}

func TestRecoverPanicWithoutPanicIsNoop(t *testing.T) {
	db := openMem(t)
	ctx := context.Background()
	core := newFakeCore(db)
	r := NewRecovery(core)
	sess := &model.Session{
		SessionID: "sess-nopanic", CaseID: "case-nopanic", Entry: "incident", Status: model.SessionRunning,
	}
	if err := repo.CreateSession(ctx, db, sess); err != nil {
		t.Fatal(err)
	}

	// 非 panic 展开时调用：recover() 返回 nil → 整条路径 no-op。
	r.RecoverPanic(ctx, sess)

	got := getSession(t, db, "sess-nopanic")
	if got.Status != model.SessionRunning {
		t.Fatalf("无 panic 时不应改状态: %s", got.Status)
	}
	if got.FinalReport != "" {
		t.Fatalf("无 panic 时不应写终报: %q", got.FinalReport)
	}
	if n := len(core.pub.snapshot()); n != 0 {
		t.Fatalf("无 panic 时不应发事件: %d", n)
	}
}

// ── 3. 审批中断恢复 ─────────────────────────────────────────────────────────

func TestRecoverApprovedDenyByDefaultConvergesToFailed(t *testing.T) {
	cases := []struct {
		name     string
		status   string
		wantStep string
	}{
		{"过期", model.ApprovalExpired, contract.StepExpired},
		{"驳回", model.ApprovalRejected, contract.StepRejected},
		{"取消", model.ApprovalCancelled, contract.StepCancelled},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			db := openMem(t)
			ctx := context.Background()
			core := newFakeCore(db)
			r := NewRecovery(core)
			sess, _, step := approvalFixture(t, db, "sess-"+tc.status, tc.status, time.Hour)

			if err := r.RecoverApproved(ctx); err != nil {
				t.Fatal(err)
			}

			got := getSession(t, db, sess.SessionID)
			if got.Status != model.SessionFailed {
				t.Fatalf("审批终态会话应收敛为 failed: %s", got.Status)
			}
			if !strings.Contains(got.FinalReport, "deny by default") {
				t.Fatalf("终报应写明 deny by default: %q", got.FinalReport)
			}
			if !strings.Contains(got.FinalReport, tc.status) {
				t.Fatalf("终报应写明审批终态 %s: %q", tc.status, got.FinalReport)
			}
			if gotStep := getStep(t, db, step.ID); gotStep.Status != tc.wantStep {
				t.Fatalf("审批环节应迁到 %s: %s", tc.wantStep, gotStep.Status)
			}
			te, ok := core.pub.find(eventbus.EventTurnEnded)
			if !ok {
				t.Fatal("收敛应发布 turn_ended")
			}
			if te.level != "error" {
				t.Fatalf("turn_ended 级别应为 error: %s", te.level)
			}
			if te.payload["closed_by"] != "recovery" {
				t.Fatalf("turn_ended closed_by 应为 recovery: %v", te.payload["closed_by"])
			}
		})
	}
}

func TestRecoverApprovedSkipsNonActionableSessions(t *testing.T) {
	t.Run("待批跳过", func(t *testing.T) {
		db := openMem(t)
		ctx := context.Background()
		core := newFakeCore(db)
		r := NewRecovery(core)
		sess, _, _ := approvalFixture(t, db, "sess-pending", model.ApprovalPending, time.Hour)

		if err := r.RecoverApproved(ctx); err != nil {
			t.Fatal(err)
		}
		got := getSession(t, db, sess.SessionID)
		if got.Status != model.SessionWaitingApproval {
			t.Fatalf("待批审批不应被收敛: %s", got.Status)
		}
		if n := core.pub.countType(eventbus.EventTurnEnded); n != 0 {
			t.Fatalf("待批审批不应发 turn_ended: %d", n)
		}
	})

	t.Run("宽限期内跳过", func(t *testing.T) {
		db := openMem(t)
		ctx := context.Background()
		core := newFakeCore(db)
		r := NewRecovery(core)
		// 决策时间距今 5s < 30s 宽限期 → 活流程可能仍在处理，不介入。
		sess, _, _ := approvalFixture(t, db, "sess-grace", model.ApprovalExpired, 5*time.Second)

		if err := r.RecoverApproved(ctx); err != nil {
			t.Fatal(err)
		}
		got := getSession(t, db, sess.SessionID)
		if got.Status != model.SessionWaitingApproval {
			t.Fatalf("宽限期内不应被收敛: %s", got.Status)
		}
	})

	t.Run("凭据已核销跳过", func(t *testing.T) {
		db := openMem(t)
		ctx := context.Background()
		core := newFakeCore(db)
		r := NewRecovery(core)
		sess, a, _ := approvalFixture(t, db, "sess-used", model.ApprovalApproved, time.Hour)
		used := time.Now().Add(-time.Minute)
		if err := db.Model(&model.Approval{}).Where("approval_id = ?", a.ApprovalID).
			Update("token_used_at", used).Error; err != nil {
			t.Fatal(err)
		}

		if err := r.RecoverApproved(ctx); err != nil {
			t.Fatal(err)
		}
		got := getSession(t, db, sess.SessionID)
		if got.Status != model.SessionWaitingApproval {
			t.Fatalf("token 已核销不应自动重跑: %s", got.Status)
		}
		if core.planner.execCalls != 0 {
			t.Fatalf("token 已核销不应触达执行面: %d", core.planner.execCalls)
		}
	})

	t.Run("审批单缺失跳过", func(t *testing.T) {
		db := openMem(t)
		ctx := context.Background()
		core := newFakeCore(db)
		r := NewRecovery(core)
		sess := &model.Session{
			SessionID: "sess-noappr", CaseID: "case-noappr", Entry: "incident",
			Status: model.SessionWaitingApproval,
		}
		if err := repo.CreateSession(ctx, db, sess); err != nil {
			t.Fatal(err)
		}

		if err := r.RecoverApproved(ctx); err != nil {
			t.Fatal(err)
		}
		got := getSession(t, db, sess.SessionID)
		if got.Status != model.SessionWaitingApproval {
			t.Fatalf("无审批单不应被收敛: %s", got.Status)
		}
	})
}

func TestRecoverApprovedResumesApprovedSessionAsynchronously(t *testing.T) {
	db := openMem(t)
	ctx := context.Background()
	core := newFakeCore(db)
	core.deps.Gate = &fakeGate{status: model.ApprovalApproved, token: "tok-1"}
	core.planner.final = &protocol.Report{Conclusion: "恢复执行完成"}
	r := NewRecovery(core)
	sess, a, step := approvalFixture(t, db, "sess-resume", model.ApprovalApproved, time.Hour)

	if err := r.RecoverApproved(ctx); err != nil {
		t.Fatal(err)
	}

	// approved + token 未核销 → 异步重入执行尾段（等收尾事件落定）。
	waitFor(t, 10*time.Second, func() bool {
		return core.pub.countType(eventbus.EventSessionFinished) > 0
	})

	got := getSession(t, db, sess.SessionID)
	if got.Status != model.SessionSucceeded {
		t.Fatalf("批准重入成功后应收敛为 succeeded: %s", got.Status)
	}
	if got.FinalReportJSON == "" {
		t.Fatal("恢复成功应双写 final_report_json")
	}
	if gotStep := getStep(t, db, step.ID); gotStep.Status != contract.StepApproved {
		t.Fatalf("审批环节应补账为 approved: %s", gotStep.Status)
	}
	ad, ok := core.pub.find(eventbus.EventApprovalDecided)
	if !ok {
		t.Fatal("恢复重入应补发 approval_decided")
	}
	if ad.payload["by"] != "recovery" {
		t.Fatalf("approval_decided by 应为 recovery: %v", ad.payload["by"])
	}
	if ad.payload["approval_id"] != a.ApprovalID {
		t.Fatalf("approval_decided 应带审批单号: %v", ad.payload["approval_id"])
	}
	if ad.payload["status"] != model.ApprovalApproved {
		t.Fatalf("approval_decided status 应为 approved: %v", ad.payload["status"])
	}
	if len(core.pub.stepFinished) != 1 {
		t.Fatalf("恢复重入应补一条 step_finished: %v", core.pub.stepFinished)
	}
	if core.planner.execCalls != 1 {
		t.Fatalf("恢复重入应执行一次: %d", core.planner.execCalls)
	}
}

// ── 4. 批准重入（resumeApproved 直接调用） ───────────────────────────────────

func TestResumeApprovedAbortsWhenSessionAlreadyClaimed(t *testing.T) {
	db := openMem(t)
	ctx := context.Background()
	core := newFakeCore(db)
	r := NewRecovery(core)
	sess, a, apStep, _ := resumeFixture(t, db, "sess-claimed", "", json.RawMessage(`{"conclusion":"x"}`))

	// 他方已把会话迁走：认领（waiting_approval→running）零行 → 直接返回。
	ok, err := repo.UpdateSessionStatus(ctx, db, sess.SessionID, model.SessionWaitingApproval, model.SessionRunning)
	if err != nil || !ok {
		t.Fatalf("预置状态迁移失败: ok=%v err=%v", ok, err)
	}

	r.resumeApproved(ctx, db, sess, a)

	if n := len(core.pub.snapshot()); n != 0 {
		t.Fatalf("认领失败不应发事件: %d", n)
	}
	if core.planner.execCalls != 0 || core.planner.planCalls != 0 {
		t.Fatalf("认领失败不应触达执行面: exec=%d plan=%d", core.planner.execCalls, core.planner.planCalls)
	}
	if gotStep := getStep(t, db, apStep.ID); gotStep.Status != contract.StepWaitingApproval {
		t.Fatalf("认领失败不应迁移审批环节: %s", gotStep.Status)
	}
	got := getSession(t, db, sess.SessionID)
	if got.Status != model.SessionRunning {
		t.Fatalf("认领失败不应改会话状态: %s", got.Status)
	}
}

func TestResumeApprovedFailsWhenPlanSnapshotUnparsable(t *testing.T) {
	db := openMem(t)
	ctx := context.Background()
	core := newFakeCore(db)
	r := NewRecovery(core)
	sess, a, apStep, _ := resumeFixture(t, db, "sess-badplan", "", json.RawMessage(`{不是合法 JSON`))

	r.resumeApproved(ctx, db, sess, a)

	got := getSession(t, db, sess.SessionID)
	if got.Status != model.SessionFailed {
		t.Fatalf("方案快照解析失败应收敛为 failed: %s", got.Status)
	}
	if !strings.Contains(got.FinalReport, "恢复失败：方案快照解析") {
		t.Fatalf("终报应写明方案快照解析失败: %q", got.FinalReport)
	}
	// 审批环节补账发生在解析之前 → 环节已迁到 approved。
	if gotStep := getStep(t, db, apStep.ID); gotStep.Status != contract.StepApproved {
		t.Fatalf("审批环节应先补账为 approved: %s", gotStep.Status)
	}
	te, ok := core.pub.find(eventbus.EventTurnEnded)
	if !ok {
		t.Fatal("失败收敛应发布 turn_ended")
	}
	if te.payload["closed_by"] != "recovery" {
		t.Fatalf("turn_ended closed_by 应为 recovery: %v", te.payload["closed_by"])
	}
	if errText, _ := te.payload["error"].(string); !strings.Contains(errText, "恢复失败：方案快照解析") {
		t.Fatalf("turn_ended error 应写明解析失败: %v", te.payload["error"])
	}
}

func TestResumeApprovedPlanModeDoesNotExecute(t *testing.T) {
	db := openMem(t)
	ctx := context.Background()
	core := newFakeCore(db)
	core.planner.final = &protocol.Report{Conclusion: "只出计划不执行"}
	r := NewRecovery(core)
	sess, a, _, _ := resumeFixture(t, db, "sess-planmode", string(policy.ModePlan), json.RawMessage(`{"conclusion":"方案"}`))

	r.resumeApproved(ctx, db, sess, a)

	if core.planner.execCalls != 0 {
		t.Fatalf("plan 模式不得执行: exec=%d", core.planner.execCalls)
	}
	if core.planner.planCalls != 1 {
		t.Fatalf("plan 模式应走 FinalizePlanOnly: %d", core.planner.planCalls)
	}
	got := getSession(t, db, sess.SessionID)
	if got.Status != model.SessionSucceeded {
		t.Fatalf("plan 模式恢复应收敛为 succeeded: %s", got.Status)
	}
	if !strings.Contains(got.FinalReport, "只出计划不执行") {
		t.Fatalf("终报应含方案结论: %q", got.FinalReport)
	}
	if got.FinalReportJSON == "" {
		t.Fatal("plan 模式恢复应双写 final_report_json")
	}
	var machine map[string]any
	if err := json.Unmarshal([]byte(got.FinalReportJSON), &machine); err != nil {
		t.Fatalf("final_report_json 应为合法 JSON: %v", err)
	}
	te, ok := core.pub.find(eventbus.EventTurnEnded)
	if !ok {
		t.Fatal("成功收尾应发布 turn_ended")
	}
	if te.level != "info" {
		t.Fatalf("成功收尾 turn_ended 级别应为 info: %s", te.level)
	}
	if te.payload["closed_by"] != "recovery" {
		t.Fatalf("turn_ended closed_by 应为 recovery: %v", te.payload["closed_by"])
	}
}

func TestResumeApprovedFailsWhenGateCredentialUnavailable(t *testing.T) {
	cases := []struct {
		name       string
		gate       *fakeGate
		wantSubstr string
	}{
		{"闸门报错", &fakeGate{err: errors.New("审批单已过期")}, "恢复失败：审批凭据不可用"},
		{"状态非批准", &fakeGate{status: model.ApprovalExpired}, "status=expired"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			db := openMem(t)
			ctx := context.Background()
			core := newFakeCore(db)
			core.deps.Gate = tc.gate
			core.planner.final = &protocol.Report{Conclusion: "不该执行"}
			r := NewRecovery(core)
			sess, a, _, _ := resumeFixture(t, db, "sess-nocred", "", json.RawMessage(`{"conclusion":"x"}`))

			r.resumeApproved(ctx, db, sess, a)

			if core.planner.execCalls != 0 {
				t.Fatalf("凭据不可用不得执行: %d", core.planner.execCalls)
			}
			got := getSession(t, db, sess.SessionID)
			if got.Status != model.SessionFailed {
				t.Fatalf("凭据不可用应收敛为 failed: %s", got.Status)
			}
			if !strings.Contains(got.FinalReport, "恢复失败：审批凭据不可用") {
				t.Fatalf("终报应写明凭据不可用: %q", got.FinalReport)
			}
			if !strings.Contains(got.FinalReport, tc.wantSubstr) {
				t.Fatalf("终报应含 %s: %q", tc.wantSubstr, got.FinalReport)
			}
		})
	}
}

func TestResumeApprovedExecutesAndSucceeds(t *testing.T) {
	db := openMem(t)
	ctx := context.Background()
	core := newFakeCore(db)
	core.deps.Gate = &fakeGate{status: model.ApprovalApproved, token: "tok-1"}
	core.planner.final = &protocol.Report{Conclusion: "恢复执行完成"}
	r := NewRecovery(core)
	sess, a, _, planStep := resumeFixture(t, db, "sess-exec", "", json.RawMessage(`{"conclusion":"方案"}`))

	r.resumeApproved(ctx, db, sess, a)

	if core.planner.execCalls != 1 {
		t.Fatalf("应执行一次: %d", core.planner.execCalls)
	}
	if core.planner.gotPlanID != planStep.ID {
		t.Fatalf("执行应挂父方案环节: got=%d want=%d", core.planner.gotPlanID, planStep.ID)
	}
	if core.planner.gotToken != "tok-1" {
		t.Fatalf("执行凭据应来自闸门: %q", core.planner.gotToken)
	}
	got := getSession(t, db, sess.SessionID)
	if got.Status != model.SessionSucceeded {
		t.Fatalf("执行成功应收敛为 succeeded: %s", got.Status)
	}
	if !strings.Contains(got.FinalReport, "恢复执行完成") {
		t.Fatalf("终报应含执行结论: %q", got.FinalReport)
	}
	if got.FinalReportJSON == "" {
		t.Fatal("执行成功应双写 final_report_json")
	}
	sf, ok := core.pub.find(eventbus.EventSessionFinished)
	if !ok {
		t.Fatal("成功收尾应发布 session_finished")
	}
	if sf.level != "info" {
		t.Fatalf("session_finished 级别应为 info: %s", sf.level)
	}
}

func TestResumeApprovedUserCancelFallsBackToFinalizer(t *testing.T) {
	db := openMem(t)
	ctx := context.Background()
	core := newFakeCore(db)
	core.deps.Gate = &fakeGate{status: model.ApprovalApproved, token: "tok-1"}
	core.planner.execErr = errors.New("执行被用户取消")
	r := NewRecovery(core)
	sess, a, _, _ := resumeFixture(t, db, "sess-usercancel", "", json.RawMessage(`{"conclusion":"x"}`))
	// 执行段内用户取消（走协作式取消注册表，与生产同路径）。
	core.planner.onExecute = func(context.Context) { r.Cancel(sess.SessionID) }

	r.resumeApproved(ctx, db, sess, a)

	if core.fin.cancelledCalls != 1 {
		t.Fatalf("用户取消应走 FinalizeCancelled: %d", core.fin.cancelledCalls)
	}
	if core.fin.steeredCalls != 0 {
		t.Fatalf("用户取消不应走 FinalizeSteered: %d", core.fin.steeredCalls)
	}
	if errText, _ := core.fin.cancelledExtra["error"].(string); !strings.Contains(errText, "执行被用户取消") {
		t.Fatalf("取消收尾应带执行错误: %v", core.fin.cancelledExtra)
	}
	got := getSession(t, db, sess.SessionID)
	if got.Status != model.SessionRunning {
		t.Fatalf("取消路径由收尾面落终态，恢复面不应另写: %s", got.Status)
	}
}

func TestResumeApprovedSteeredFallsBackToFinalizer(t *testing.T) {
	db := openMem(t)
	ctx := context.Background()
	core := newFakeCore(db)
	core.deps.Gate = &fakeGate{status: model.ApprovalApproved, token: "tok-1"}
	core.planner.execErr = errors.New("执行被接管")
	r := NewRecovery(core)
	sess, a, _, _ := resumeFixture(t, db, "sess-steered", "", json.RawMessage(`{"conclusion":"x"}`))
	core.planner.onExecute = func(context.Context) { r.CancelCause(sess.SessionID, contract.ErrSteered) }

	r.resumeApproved(ctx, db, sess, a)

	if core.fin.steeredCalls != 1 {
		t.Fatalf("接管应走 FinalizeSteered: %d", core.fin.steeredCalls)
	}
	if core.fin.cancelledCalls != 0 {
		t.Fatalf("接管不应走 FinalizeCancelled: %d", core.fin.cancelledCalls)
	}
	got := getSession(t, db, sess.SessionID)
	if got.Status != model.SessionRunning {
		t.Fatalf("接管路径由收尾面落终态，恢复面不应另写: %s", got.Status)
	}
}

func TestResumeApprovedShutdownKeepsSessionRunning(t *testing.T) {
	db := openMem(t)
	core := newFakeCore(db)
	core.deps.Gate = &fakeGate{status: model.ApprovalApproved, token: "tok-1"}
	core.planner.execErr = errors.New("执行被停机打断")
	// 脱钩关闭（drain_timeout<0）：轮 ctx 随根 ctx 取消 —— 停机语义。
	core.deps.DrainTimeout = -1
	r := NewRecovery(core)
	sess, a, _, _ := resumeFixture(t, db, "sess-shutdown", "", json.RawMessage(`{"conclusion":"x"}`))

	rootCtx, cancelRoot := context.WithCancel(context.Background())
	defer cancelRoot()
	core.planner.onExecute = func(context.Context) { cancelRoot() }

	r.resumeApproved(rootCtx, db, sess, a)

	got := getSession(t, db, sess.SessionID)
	if got.Status != model.SessionRunning {
		t.Fatalf("停机不落终态（留给恢复循环按事件静默收敛）: %s", got.Status)
	}
	if core.fin.cancelledCalls != 0 || core.fin.steeredCalls != 0 {
		t.Fatalf("停机不应触达收尾面: cancel=%d steer=%d", core.fin.cancelledCalls, core.fin.steeredCalls)
	}
	if n := core.pub.countType(eventbus.EventTurnEnded); n != 0 {
		t.Fatalf("停机不应发 turn_ended: %d", n)
	}
}

func TestResumeApprovedOtherErrorFailsSession(t *testing.T) {
	db := openMem(t)
	ctx := context.Background()
	core := newFakeCore(db)
	core.deps.Gate = &fakeGate{status: model.ApprovalApproved, token: "tok-1"}
	core.planner.execErr = errors.New("执行炸了")
	r := NewRecovery(core)
	sess, a, _, _ := resumeFixture(t, db, "sess-execerr", "", json.RawMessage(`{"conclusion":"x"}`))

	r.resumeApproved(ctx, db, sess, a)

	got := getSession(t, db, sess.SessionID)
	if got.Status != model.SessionFailed {
		t.Fatalf("普通执行错误应收敛为 failed: %s", got.Status)
	}
	if !strings.Contains(got.FinalReport, "执行炸了") {
		t.Fatalf("终报应带执行错误: %q", got.FinalReport)
	}
	te, ok := core.pub.find(eventbus.EventTurnEnded)
	if !ok {
		t.Fatal("失败收敛应发布 turn_ended")
	}
	if te.level != "error" {
		t.Fatalf("turn_ended 级别应为 error: %s", te.level)
	}
}

// ── 5. running 搁浅回收 ─────────────────────────────────────────────────────

func TestRecoverInterruptedReclaimsStalledSelfSession(t *testing.T) {
	db := openMem(t)
	ctx := context.Background()
	core := newFakeCore(db)
	core.queue.note = "\n\n中断环节说明"
	r := NewRecovery(core)
	sess := &model.Session{
		SessionID: "sess-self", CaseID: "case-self", Entry: "incident",
		Status: model.SessionRunning, Owner: "replica-a", CreatedAt: time.Now().Add(-time.Hour),
	}
	if err := repo.CreateSession(ctx, db, sess); err != nil {
		t.Fatal(err)
	}
	step := &model.CaseStep{
		CaseID: sess.CaseID, SessionID: sess.SessionID, Seq: 1,
		AgentSlug: "workflow/heal-execute", StepType: "execute", Status: "running",
	}
	if err := repo.CreateStep(ctx, db, step); err != nil {
		t.Fatal(err)
	}
	if err := repo.AdmitSessionInput(ctx, db, &model.SessionInput{
		SessionID: sess.SessionID, Content: "排队输入",
	}); err != nil {
		t.Fatal(err)
	}

	if err := r.RecoverInterrupted(ctx); err != nil {
		t.Fatal(err)
	}

	got := getSession(t, db, sess.SessionID)
	if got.Status != model.SessionFailed {
		t.Fatalf("搁浅会话应收敛为 failed: %s", got.Status)
	}
	if !strings.Contains(got.FinalReport, "deny by default") {
		t.Fatalf("终报应写明 deny by default: %q", got.FinalReport)
	}
	if !strings.Contains(got.FinalReport, "中断环节说明") {
		t.Fatalf("终报应含队列面给的中断说明: %q", got.FinalReport)
	}
	if core.queue.calls != 1 {
		t.Fatalf("回收应向队列面取中断说明: %d", core.queue.calls)
	}
	te, ok := core.pub.find(eventbus.EventTurnEnded)
	if !ok {
		t.Fatal("回收应发布 turn_ended")
	}
	if te.level != "error" {
		t.Fatalf("turn_ended 级别应为 error: %s", te.level)
	}
	if te.payload["closed_by"] != "recovery" {
		t.Fatalf("turn_ended closed_by 应为 recovery: %v", te.payload["closed_by"])
	}
	sf, ok := core.pub.find(eventbus.EventSessionFinished)
	if !ok {
		t.Fatal("回收应发布 session_finished")
	}
	if errText, _ := sf.payload["error"].(string); !strings.Contains(errText, "by=recovery") {
		t.Fatalf("session_finished 应带恢复路径标识: %v", sf.payload["error"])
	}
	// 悬挂环节结算：running 环节行收 failed。
	if gotStep := getStep(t, db, step.ID); gotStep.Status != "failed" {
		t.Fatalf("悬挂环节应结算为 failed: %s", gotStep.Status)
	}
	// 排队输入明示结算（不跨中断存活）。
	var in model.SessionInput
	if err := db.Where("session_id = ?", sess.SessionID).First(&in).Error; err != nil {
		t.Fatal(err)
	}
	if in.Status != repo.InputDiscarded || in.Reason != repo.InputReasonSessionResumed {
		t.Fatalf("排队输入应结算为 discarded/session_resumed: %+v", in)
	}
}

func TestRecoverInterruptedSkipsSessionWithRecentEvents(t *testing.T) {
	db := openMem(t)
	ctx := context.Background()
	core := newFakeCore(db)
	r := NewRecovery(core)
	sess := &model.Session{
		SessionID: "sess-fresh", CaseID: "case-fresh", Entry: "incident",
		Status: model.SessionRunning, Owner: "replica-a", CreatedAt: time.Now().Add(-time.Hour),
	}
	if err := repo.CreateSession(ctx, db, sess); err != nil {
		t.Fatal(err)
	}
	if err := repo.InsertEvent(ctx, db, &model.Event{
		SessionID: sess.SessionID, Type: "step_started", Level: "info",
		Payload: []byte("{}"), CreatedAt: time.Now().Add(-time.Minute),
	}); err != nil {
		t.Fatal(err)
	}

	if err := r.RecoverInterrupted(ctx); err != nil {
		t.Fatal(err)
	}

	got := getSession(t, db, sess.SessionID)
	if got.Status != model.SessionRunning {
		t.Fatalf("近期有事件的会话不应被回收: %s", got.Status)
	}
	if n := core.pub.countType(eventbus.EventTurnEnded); n != 0 {
		t.Fatalf("跳过路径不应发 turn_ended: %d", n)
	}
}

func TestRecoverInterruptedHonorsStallOverride(t *testing.T) {
	db := openMem(t)
	ctx := context.Background()
	core := newFakeCore(db)
	// 阈值下调到 1m：2 分钟前的事件即判静默超阈（缺省 10m 时会跳过）。
	core.deps.RecoverStall = time.Minute
	r := NewRecovery(core)
	sess := &model.Session{
		SessionID: "sess-stall", CaseID: "case-stall", Entry: "incident",
		Status: model.SessionRunning, Owner: "replica-a", CreatedAt: time.Now().Add(-time.Hour),
	}
	if err := repo.CreateSession(ctx, db, sess); err != nil {
		t.Fatal(err)
	}
	if err := repo.InsertEvent(ctx, db, &model.Event{
		SessionID: sess.SessionID, Type: "step_started", Level: "info",
		Payload: []byte("{}"), CreatedAt: time.Now().Add(-2 * time.Minute),
	}); err != nil {
		t.Fatal(err)
	}

	if err := r.RecoverInterrupted(ctx); err != nil {
		t.Fatal(err)
	}

	got := getSession(t, db, sess.SessionID)
	if got.Status != model.SessionFailed {
		t.Fatalf("阈值下调后超阈会话应被回收: %s", got.Status)
	}
}

func TestRecoverInterruptedSkipsFreshHeartbeatOwner(t *testing.T) {
	db := openMem(t)
	ctx := context.Background()
	core := newFakeCore(db)
	r := NewRecovery(core)
	sess := &model.Session{
		SessionID: "sess-other", CaseID: "case-other", Entry: "incident",
		Status: model.SessionRunning, Owner: "replica-b", CreatedAt: time.Now().Add(-time.Hour),
	}
	if err := repo.CreateSession(ctx, db, sess); err != nil {
		t.Fatal(err)
	}
	// 他副本心跳新鲜 → 免检（哪怕事件静默已久也不收）。
	if err := repo.BeatInstance(ctx, db, "replica-b", time.Now()); err != nil {
		t.Fatal(err)
	}

	if err := r.RecoverInterrupted(ctx); err != nil {
		t.Fatal(err)
	}

	got := getSession(t, db, sess.SessionID)
	if got.Status != model.SessionRunning {
		t.Fatalf("心跳新鲜的他副本会话不应被回收: %s", got.Status)
	}
	if n := core.pub.countType(eventbus.EventTurnEnded); n != 0 {
		t.Fatalf("免检路径不应发 turn_ended: %d", n)
	}
}

func TestRecoverInterruptedReclaimsDeadLeaseOwner(t *testing.T) {
	db := openMem(t)
	ctx := context.Background()
	core := newFakeCore(db)
	r := NewRecovery(core)
	sess := &model.Session{
		SessionID: "sess-deadlease", CaseID: "case-deadlease", Entry: "incident",
		Status: model.SessionRunning, Owner: "replica-b", CreatedAt: time.Now().Add(-time.Hour),
	}
	if err := repo.CreateSession(ctx, db, sess); err != nil {
		t.Fatal(err)
	}
	// 事件是新的 —— 唯一回收理由是租约过期（不等事件静默）。
	if err := repo.InsertEvent(ctx, db, &model.Event{
		SessionID: sess.SessionID, Type: "step_started", Level: "info",
		Payload: []byte("{}"), CreatedAt: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	if err := repo.BeatInstance(ctx, db, "replica-b", time.Now().Add(-5*time.Minute)); err != nil {
		t.Fatal(err)
	}

	if err := r.RecoverInterrupted(ctx); err != nil {
		t.Fatal(err)
	}

	got := getSession(t, db, sess.SessionID)
	if got.Status != model.SessionFailed {
		t.Fatalf("租约过期副本的会话应被回收: %s", got.Status)
	}
	if !strings.Contains(got.FinalReport, "心跳丢失超过") {
		t.Fatalf("终报应写明心跳丢失: %q", got.FinalReport)
	}
	te, ok := core.pub.find(eventbus.EventTurnEnded)
	if !ok {
		t.Fatal("回收应发布 turn_ended")
	}
	if te.payload["closed_by"] != "recovery:dead-lease" {
		t.Fatalf("closed_by 应为 recovery:dead-lease: %v", te.payload["closed_by"])
	}
}

func TestRecoverInterruptedReclaimsDeadOwnerWithoutHeartbeat(t *testing.T) {
	db := openMem(t)
	ctx := context.Background()
	core := newFakeCore(db)
	// 他副本死主阈值下调到 1m（缺省 30m）。
	core.deps.RecoverDeadOwner = time.Minute
	r := NewRecovery(core)
	sess := &model.Session{
		SessionID: "sess-deadowner", CaseID: "case-deadowner", Entry: "incident",
		Status: model.SessionRunning, Owner: "replica-b", CreatedAt: time.Now().Add(-5 * time.Minute),
	}
	if err := repo.CreateSession(ctx, db, sess); err != nil {
		t.Fatal(err)
	}

	if err := r.RecoverInterrupted(ctx); err != nil {
		t.Fatal(err)
	}

	got := getSession(t, db, sess.SessionID)
	if got.Status != model.SessionFailed {
		t.Fatalf("无心跳行且静默超阈的他副本会话应被回收: %s", got.Status)
	}
	te, ok := core.pub.find(eventbus.EventTurnEnded)
	if !ok {
		t.Fatal("回收应发布 turn_ended")
	}
	if te.payload["closed_by"] != "recovery:dead-owner" {
		t.Fatalf("closed_by 应为 recovery:dead-owner: %v", te.payload["closed_by"])
	}
}

func TestRecoverInterruptedSkipsDeadOwnerWithinDefaultThreshold(t *testing.T) {
	db := openMem(t)
	ctx := context.Background()
	core := newFakeCore(db) // 缺省阈值 30m
	r := NewRecovery(core)
	sess := &model.Session{
		SessionID: "sess-quiet", CaseID: "case-quiet", Entry: "incident",
		Status: model.SessionRunning, Owner: "replica-b", CreatedAt: time.Now().Add(-5 * time.Minute),
	}
	if err := repo.CreateSession(ctx, db, sess); err != nil {
		t.Fatal(err)
	}

	if err := r.RecoverInterrupted(ctx); err != nil {
		t.Fatal(err)
	}

	got := getSession(t, db, sess.SessionID)
	if got.Status != model.SessionRunning {
		t.Fatalf("缺省 30m 阈值内不应回收: %s", got.Status)
	}
}

// ── 6. 启动孤儿对账 ─────────────────────────────────────────────────────────

func TestRecoverBootOrphansDisabledByGrace(t *testing.T) {
	db := openMem(t)
	ctx := context.Background()
	core := newFakeCore(db)
	core.deps.RecoverBootGrace = -1 // 显式关闭启动对账
	r := NewRecovery(core)
	sess := &model.Session{
		SessionID: "sess-bootoff", CaseID: "case-bootoff", Entry: "incident",
		Status: model.SessionRunning, Owner: "replica-a", CreatedAt: time.Now().Add(-time.Hour),
	}
	if err := repo.CreateSession(ctx, db, sess); err != nil {
		t.Fatal(err)
	}

	if err := r.RecoverBootOrphans(ctx); err != nil {
		t.Fatal(err)
	}

	got := getSession(t, db, sess.SessionID)
	if got.Status != model.SessionRunning {
		t.Fatalf("启动对账关闭时不应回收: %s", got.Status)
	}
	if n := core.pub.countType(eventbus.EventTurnEnded); n != 0 {
		t.Fatalf("关闭路径不应发 turn_ended: %d", n)
	}
}

func TestRecoverBootOrphansNoopWithoutBootAnchor(t *testing.T) {
	db := openMem(t)
	ctx := context.Background()
	core := newFakeCore(db)
	core.booted = time.Time{} // 零值锚点（直构 Scheduler 路径）
	r := NewRecovery(core)
	sess := &model.Session{
		SessionID: "sess-noboot", CaseID: "case-noboot", Entry: "incident",
		Status: model.SessionRunning, Owner: "replica-a", CreatedAt: time.Now().Add(-time.Hour),
	}
	if err := repo.CreateSession(ctx, db, sess); err != nil {
		t.Fatal(err)
	}

	if err := r.RecoverBootOrphans(ctx); err != nil {
		t.Fatal(err)
	}

	got := getSession(t, db, sess.SessionID)
	if got.Status != model.SessionRunning {
		t.Fatalf("零锚点不应触发全量回收: %s", got.Status)
	}
	if n := core.pub.countType(eventbus.EventTurnEnded); n != 0 {
		t.Fatalf("零锚点不应发 turn_ended: %d", n)
	}
}

func TestRecoverBootOrphansReclaimsSessionOlderThanBoot(t *testing.T) {
	db := openMem(t)
	ctx := context.Background()
	core := newFakeCore(db)
	core.booted = time.Now().Add(-time.Minute) // 进程启动锚点
	r := NewRecovery(core)
	sess := &model.Session{
		SessionID: "sess-boot", CaseID: "case-boot", Entry: "incident",
		Status: model.SessionRunning, Owner: "replica-a", CreatedAt: time.Now().Add(-time.Hour),
	}
	if err := repo.CreateSession(ctx, db, sess); err != nil {
		t.Fatal(err)
	}

	if err := r.RecoverBootOrphans(ctx); err != nil {
		t.Fatal(err)
	}

	got := getSession(t, db, sess.SessionID)
	if got.Status != model.SessionFailed {
		t.Fatalf("启动锚点前的孤儿应收敛为 failed: %s", got.Status)
	}
	if !strings.Contains(got.FinalReport, "启动对账回收") {
		t.Fatalf("终报应写明启动对账回收: %q", got.FinalReport)
	}
	te, ok := core.pub.find(eventbus.EventTurnEnded)
	if !ok {
		t.Fatal("回收应发布 turn_ended")
	}
	if te.payload["closed_by"] != "boot-reconcile" {
		t.Fatalf("closed_by 应为 boot-reconcile: %v", te.payload["closed_by"])
	}
}

func TestRecoverBootOrphansSkipsSessionAfterBoot(t *testing.T) {
	db := openMem(t)
	ctx := context.Background()
	core := newFakeCore(db)
	core.booted = time.Now().Add(-time.Minute)
	r := NewRecovery(core)
	// 创建时间晚于启动锚点 → 本进程/同标识存活进程仍在推进，天然免检。
	sess := &model.Session{
		SessionID: "sess-bootlive", CaseID: "case-bootlive", Entry: "incident",
		Status: model.SessionRunning, Owner: "replica-a",
	}
	if err := repo.CreateSession(ctx, db, sess); err != nil {
		t.Fatal(err)
	}

	if err := r.RecoverBootOrphans(ctx); err != nil {
		t.Fatal(err)
	}

	got := getSession(t, db, sess.SessionID)
	if got.Status != model.SessionRunning {
		t.Fatalf("启动锚点后的会话不应被回收: %s", got.Status)
	}
}

func TestRecoverBootOrphansSkipsOtherOwner(t *testing.T) {
	db := openMem(t)
	ctx := context.Background()
	core := newFakeCore(db)
	core.booted = time.Now().Add(-time.Minute)
	r := NewRecovery(core)
	sess := &model.Session{
		SessionID: "sess-bootother", CaseID: "case-bootother", Entry: "incident",
		Status: model.SessionRunning, Owner: "replica-b", CreatedAt: time.Now().Add(-time.Hour),
	}
	if err := repo.CreateSession(ctx, db, sess); err != nil {
		t.Fatal(err)
	}

	if err := r.RecoverBootOrphans(ctx); err != nil {
		t.Fatal(err)
	}

	got := getSession(t, db, sess.SessionID)
	if got.Status != model.SessionRunning {
		t.Fatalf("他副本名下的会话不该由启动对账回收: %s", got.Status)
	}
}

// ── 7. 悬挂环节结算 ─────────────────────────────────────────────────────────

func TestSettleOrphanRunningStepsFailsRunningRows(t *testing.T) {
	db := openMem(t)
	ctx := context.Background()
	core := newFakeCore(db)
	r := NewRecovery(core)
	sess := &model.Session{
		SessionID: "sess-orphanstep", CaseID: "case-orphanstep", Entry: "incident",
		Status: model.SessionRunning,
	}
	if err := repo.CreateSession(ctx, db, sess); err != nil {
		t.Fatal(err)
	}
	step := &model.CaseStep{
		CaseID: sess.CaseID, SessionID: sess.SessionID, Seq: 1,
		AgentSlug: "workflow/heal-execute", StepType: "execute", Status: "running",
	}
	if err := repo.CreateStep(ctx, db, step); err != nil {
		t.Fatal(err)
	}

	r.settleOrphanRunningSteps(ctx, sess, orphanStepSettledFailedNote)

	gotStep := getStep(t, db, step.ID)
	if gotStep.Status != "failed" {
		t.Fatalf("悬挂环节应结算为 failed: %s", gotStep.Status)
	}
	if !strings.Contains(gotStep.Error, "会话已按失败收敛") {
		t.Fatalf("环节失败原因应写明收敛语义: %q", gotStep.Error)
	}
	if !strings.Contains(core.logDump(), "收敛 1 行") {
		t.Fatalf("应留痕收敛行数: %s", core.logDump())
	}
}

// ── 8. 租约阈值覆盖、竞态放弃与错误传播 ────────────────────────────────────

func TestRecoverInterruptedHonorsLeaseTTLOverride(t *testing.T) {
	db := openMem(t)
	ctx := context.Background()
	core := newFakeCore(db)
	// 租约缺省 60s（+30s 宽限 = 90s 窗口）；下调到 30s 后窗口收窄到 60s。
	core.deps.LeaseTTL = 30 * time.Second
	r := NewRecovery(core)
	sess := &model.Session{
		SessionID: "sess-lease", CaseID: "case-lease", Entry: "incident",
		Status: model.SessionRunning, Owner: "replica-b", CreatedAt: time.Now().Add(-time.Hour),
	}
	if err := repo.CreateSession(ctx, db, sess); err != nil {
		t.Fatal(err)
	}
	// 心跳 75s 前：缺省窗口（90s）内算新鲜，自定义窗口（60s）外算租约过期。
	if err := repo.BeatInstance(ctx, db, "replica-b", time.Now().Add(-75*time.Second)); err != nil {
		t.Fatal(err)
	}

	if err := r.RecoverInterrupted(ctx); err != nil {
		t.Fatal(err)
	}

	got := getSession(t, db, sess.SessionID)
	if got.Status != model.SessionFailed {
		t.Fatalf("租约窗口收窄后应判租约过期并回收: %s", got.Status)
	}
	if !strings.Contains(got.FinalReport, "心跳丢失超过") {
		t.Fatalf("终报应写明心跳丢失: %q", got.FinalReport)
	}
	te, ok := core.pub.find(eventbus.EventTurnEnded)
	if !ok {
		t.Fatal("回收应发布 turn_ended")
	}
	if te.payload["closed_by"] != "recovery:dead-lease" {
		t.Fatalf("closed_by 应为 recovery:dead-lease: %v", te.payload["closed_by"])
	}
}

func TestRecoverInterruptedLeaseTTLNegativeFallsBackToEventSilence(t *testing.T) {
	db := openMem(t)
	ctx := context.Background()
	core := newFakeCore(db)
	// 租约关闭（负值）→ 不读心跳面，回落纯事件静默判定。
	core.deps.LeaseTTL = -1
	core.deps.RecoverDeadOwner = time.Minute
	r := NewRecovery(core)
	sess := &model.Session{
		SessionID: "sess-nolease", CaseID: "case-nolease", Entry: "incident",
		Status: model.SessionRunning, Owner: "replica-b", CreatedAt: time.Now().Add(-5 * time.Minute),
	}
	if err := repo.CreateSession(ctx, db, sess); err != nil {
		t.Fatal(err)
	}
	// 心跳行存在但租约判定已关闭 → 不按心跳免检。
	if err := repo.BeatInstance(ctx, db, "replica-b", time.Now()); err != nil {
		t.Fatal(err)
	}

	if err := r.RecoverInterrupted(ctx); err != nil {
		t.Fatal(err)
	}

	got := getSession(t, db, sess.SessionID)
	if got.Status != model.SessionFailed {
		t.Fatalf("租约关闭时应按事件静默回收: %s", got.Status)
	}
	te, ok := core.pub.find(eventbus.EventTurnEnded)
	if !ok {
		t.Fatal("回收应发布 turn_ended")
	}
	if te.payload["closed_by"] != "recovery:dead-owner" {
		t.Fatalf("closed_by 应为 recovery:dead-owner: %v", te.payload["closed_by"])
	}
}

func TestRecoverInterruptedSkipsSessionWhenEventSurfaceUnreadable(t *testing.T) {
	db := openMem(t)
	ctx := context.Background()
	core := newFakeCore(db)
	r := NewRecovery(core)
	sess := &model.Session{
		SessionID: "sess-badevent", CaseID: "case-badevent", Entry: "incident",
		Status: model.SessionRunning, Owner: "replica-a", CreatedAt: time.Now().Add(-time.Hour),
	}
	if err := repo.CreateSession(ctx, db, sess); err != nil {
		t.Fatal(err)
	}
	// 事件时间列写入不可解析值 → LastEventAt 读失败。
	if err := db.Exec(
		"INSERT INTO bq_event (session_id, type, level, payload, created_at) VALUES (?, ?, ?, ?, ?)",
		sess.SessionID, "step_started", "info", "{}", "not-a-timestamp").Error; err != nil {
		t.Fatal(err)
	}

	if err := r.RecoverInterrupted(ctx); err != nil {
		t.Fatal(err)
	}

	got := getSession(t, db, sess.SessionID)
	if got.Status != model.SessionRunning {
		t.Fatalf("事件面读失败时应跳过该会话（不误收）: %s", got.Status)
	}
	if n := core.pub.countType(eventbus.EventTurnEnded); n != 0 {
		t.Fatalf("事件面读失败不应发 turn_ended: %d", n)
	}
}

func TestReclaimInterruptedAbortsWhenAlreadyFinalized(t *testing.T) {
	db := openMem(t)
	ctx := context.Background()
	core := newFakeCore(db)
	r := NewRecovery(core)
	// 他方已把会话收敛为终态 → 条件迁移零行，本副本放弃（不重复发事件）。
	sess := &model.Session{
		SessionID: "sess-done", CaseID: "case-done", Entry: "incident",
		Status: model.SessionFailed, CreatedAt: time.Now().Add(-time.Hour),
	}
	if err := repo.CreateSession(ctx, db, sess); err != nil {
		t.Fatal(err)
	}
	// 他方留下的终报（winner 文案）：本副本放弃收敛时**不得覆写**它
	// （批次三百七十四 P3-c 缺陷修复的回归面：终报写此前在 CAS 之外）。
	if err := repo.SetSessionFinal(ctx, db, sess.SessionID, "## 会话失败\n\nWINNER 文案", nil); err != nil {
		t.Fatal(err)
	}

	ok := r.reclaimInterrupted(ctx, sess, "编排中断", "recovery")

	if ok {
		t.Fatal("会话已非 running 时应放弃收敛")
	}
	if n := core.pub.countType(eventbus.EventTurnEnded); n != 0 {
		t.Fatalf("放弃收敛不应发 turn_ended: %d", n)
	}
	if n := core.pub.countType(eventbus.EventSessionFinished); n != 0 {
		t.Fatalf("放弃收敛不应发 session_finished: %d", n)
	}
	got := getSession(t, db, sess.SessionID)
	if got.Status != model.SessionFailed {
		t.Fatalf("放弃收敛不应改状态: %s", got.Status)
	}
	if got.FinalReport != "## 会话失败\n\nWINNER 文案" {
		t.Fatalf("放弃收敛不得覆写他方终报: %q", got.FinalReport)
	}
}

func TestRecoverPathsSurfaceListErrors(t *testing.T) {
	cases := []struct {
		name string
		run  func(r *Recovery) error
	}{
		{"审批恢复", func(r *Recovery) error { return r.RecoverApproved(context.Background()) }},
		{"搁浅回收", func(r *Recovery) error { return r.RecoverInterrupted(context.Background()) }},
		{"启动对账", func(r *Recovery) error { return r.RecoverBootOrphans(context.Background()) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			db := openMem(t)
			core := newFakeCore(db)
			r := NewRecovery(core)
			// 观测面不可读 → 恢复循环须把错误抛给调用方（不静默吞）。
			sqlDB, err := db.DB()
			if err != nil {
				t.Fatal(err)
			}
			if err := sqlDB.Close(); err != nil {
				t.Fatal(err)
			}
			if err := tc.run(r); err == nil {
				t.Fatal("列表读失败应返回错误")
			}
		})
	}
}

func TestSettleOrphanRunningStepsLogsFailureWithoutPanic(t *testing.T) {
	db := openMem(t)
	ctx := context.Background()
	core := newFakeCore(db)
	r := NewRecovery(core)
	sess := &model.Session{
		SessionID: "sess-stepfail", CaseID: "case-stepfail", Entry: "incident",
		Status: model.SessionRunning,
	}
	if err := repo.CreateSession(ctx, db, sess); err != nil {
		t.Fatal(err)
	}
	// 环节表不可读 → 结算失败只留痕不炸（恢复循环不能因观测面抖动停摆）。
	if err := db.Migrator().DropTable(&model.CaseStep{}); err != nil {
		t.Fatal(err)
	}

	r.settleOrphanRunningSteps(ctx, sess, orphanStepSettledFailedNote)

	if !strings.Contains(core.logDump(), "恢复收敛结算悬挂环节失败") {
		t.Fatalf("结算失败应留痕: %s", core.logDump())
	}
}

func TestRecoverInterruptedFallsBackWhenHeartbeatSurfaceUnreadable(t *testing.T) {
	db := openMem(t)
	ctx := context.Background()
	core := newFakeCore(db)
	core.deps.RecoverDeadOwner = time.Minute
	r := NewRecovery(core)
	sess := &model.Session{
		SessionID: "sess-nobeat", CaseID: "case-nobeat", Entry: "incident",
		Status: model.SessionRunning, Owner: "replica-b", CreatedAt: time.Now().Add(-5 * time.Minute),
	}
	if err := repo.CreateSession(ctx, db, sess); err != nil {
		t.Fatal(err)
	}
	// 先打新鲜心跳（正常路径下会免检），再让心跳面不可读。
	if err := repo.BeatInstance(ctx, db, "replica-b", time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrator().DropTable(&model.InstanceHeartbeat{}); err != nil {
		t.Fatal(err)
	}

	if err := r.RecoverInterrupted(ctx); err != nil {
		t.Fatal(err)
	}

	got := getSession(t, db, sess.SessionID)
	if got.Status != model.SessionFailed {
		t.Fatalf("心跳面读失败应回落事件静默判定: %s", got.Status)
	}
	te, ok := core.pub.find(eventbus.EventTurnEnded)
	if !ok {
		t.Fatal("回收应发布 turn_ended")
	}
	if te.payload["closed_by"] != "recovery:dead-owner" {
		t.Fatalf("心跳面读失败的回落路径 closed_by 应为 recovery:dead-owner: %v", te.payload["closed_by"])
	}
}

func TestRecoverBootOrphansSkipsSessionWhenEventSurfaceUnreadable(t *testing.T) {
	db := openMem(t)
	ctx := context.Background()
	core := newFakeCore(db)
	core.booted = time.Now().Add(-time.Minute)
	r := NewRecovery(core)
	sess := &model.Session{
		SessionID: "sess-bootbadevent", CaseID: "case-bootbadevent", Entry: "incident",
		Status: model.SessionRunning, Owner: "replica-a", CreatedAt: time.Now().Add(-time.Hour),
	}
	if err := repo.CreateSession(ctx, db, sess); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(
		"INSERT INTO bq_event (session_id, type, level, payload, created_at) VALUES (?, ?, ?, ?, ?)",
		sess.SessionID, "step_started", "info", "{}", "not-a-timestamp").Error; err != nil {
		t.Fatal(err)
	}

	if err := r.RecoverBootOrphans(ctx); err != nil {
		t.Fatal(err)
	}

	got := getSession(t, db, sess.SessionID)
	if got.Status != model.SessionRunning {
		t.Fatalf("事件面读失败时应跳过该会话（不误收）: %s", got.Status)
	}
	if n := core.pub.countType(eventbus.EventTurnEnded); n != 0 {
		t.Fatalf("事件面读失败不应发 turn_ended: %d", n)
	}
}

func TestResumeApprovedLogsFinalizeFailure(t *testing.T) {
	db := openMem(t)
	ctx := context.Background()
	core := newFakeCore(db)
	core.planner.final = &protocol.Report{Conclusion: "只出计划不执行"}
	r := NewRecovery(core)
	sess, a, _, _ := resumeFixture(t, db, "sess-finalfail", string(policy.ModePlan), json.RawMessage(`{"conclusion":"x"}`))
	// 收尾写终态时会话表不可读 → 留痕不炸（恢复循环不因单点写失败停摆）。
	core.planner.onPlanOnly = func() {
		if err := db.Migrator().DropTable(&model.Session{}); err != nil {
			t.Errorf("drop bq_session 失败: %v", err)
		}
	}

	r.resumeApproved(ctx, db, sess, a)

	if !strings.Contains(core.logDump(), "恢复收尾终态落库失败") {
		t.Fatalf("终态落库失败应留痕: %s", core.logDump())
	}
	// 收尾失败仍应发轮括号关闭事件（审计面不丢）。
	if n := core.pub.countType(eventbus.EventTurnEnded); n != 1 {
		t.Fatalf("收尾失败仍应发 turn_ended: %d", n)
	}
}

// TestRecoverInterruptedResumesWhenEnabled 中断自动续跑（批695，缺省关的开关打开时）：
// running → created + 注入续跑说明 + 保留排队输入 + 只发 turn_ended（不发 session_finished）。
func TestRecoverInterruptedResumesWhenEnabled(t *testing.T) {
	db := openMem(t)
	ctx := context.Background()
	core := newFakeCore(db)
	core.deps.ResumeInterrupted = true
	r := NewRecovery(core)
	sess := &model.Session{
		SessionID: "sess-resume", CaseID: "case-resume", Entry: "incident",
		Status: model.SessionRunning, Owner: "replica-a", CreatedAt: time.Now().Add(-time.Hour),
	}
	if err := repo.CreateSession(ctx, db, sess); err != nil {
		t.Fatal(err)
	}
	step := &model.CaseStep{
		CaseID: sess.CaseID, SessionID: sess.SessionID, Seq: 1,
		AgentSlug: "workflow/heal-execute", StepType: "execute", Status: "running",
	}
	if err := repo.CreateStep(ctx, db, step); err != nil {
		t.Fatal(err)
	}
	if err := repo.AdmitSessionInput(ctx, db, &model.SessionInput{
		SessionID: sess.SessionID, Content: "排队输入",
	}); err != nil {
		t.Fatal(err)
	}

	if err := r.RecoverInterrupted(ctx); err != nil {
		t.Fatal(err)
	}

	got := getSession(t, db, sess.SessionID)
	if got.Status != model.SessionCreated {
		t.Fatalf("续跑应把会话放回 created，got %s", got.Status)
	}
	if got.AutoContinues != 1 {
		t.Fatalf("续跑应计一次自动续跑（预算闸判据），got %d", got.AutoContinues)
	}
	// 排队输入保留（不结算）+ 续跑说明新增：两条 admitted。
	var inputs []model.SessionInput
	if err := db.Where("session_id = ? AND status = ?", sess.SessionID, repo.InputAdmitted).
		Order("id ASC").Find(&inputs).Error; err != nil {
		t.Fatal(err)
	}
	if len(inputs) != 2 {
		t.Fatalf("应保留原排队输入并补一条续跑说明（共 2 条），got %d", len(inputs))
	}
	if !strings.Contains(inputs[1].Content, "进程中断") {
		t.Fatalf("续跑说明文案不符: %q", inputs[1].Content)
	}
	// 悬挂环节仍按失败收账（本环节不重放）。
	if gotStep := getStep(t, db, step.ID); gotStep.Status != "failed" {
		t.Fatalf("悬挂环节应结算为 failed: %s", gotStep.Status)
	}
	te, ok := core.pub.find(eventbus.EventTurnEnded)
	if !ok {
		t.Fatal("应发布 turn_ended")
	}
	if te.level != "warn" || te.payload["resumed"] != true || te.payload["closed_by"] != "recovery" {
		t.Fatalf("turn_ended 口径不符: level=%s payload=%v", te.level, te.payload)
	}
	if _, ok := core.pub.find(eventbus.EventSessionFinished); ok {
		t.Fatal("续跑不得发 session_finished（会话没有终态）")
	}
}

// TestRecoverInterruptedFallsBackOnBudgetExhausted 续跑开关开着但预算耗尽：
// 回落失败收敛（收敛兜底不能被续跑吃掉）。
func TestRecoverInterruptedFallsBackOnBudgetExhausted(t *testing.T) {
	db := openMem(t)
	ctx := context.Background()
	core := newFakeCore(db)
	core.deps.ResumeInterrupted = true
	core.queue.budgetOK = false
	r := NewRecovery(core)
	sess := &model.Session{
		SessionID: "sess-budget", CaseID: "case-budget", Entry: "incident",
		Status: model.SessionRunning, Owner: "replica-a", CreatedAt: time.Now().Add(-time.Hour),
	}
	if err := repo.CreateSession(ctx, db, sess); err != nil {
		t.Fatal(err)
	}
	if err := r.RecoverInterrupted(ctx); err != nil {
		t.Fatal(err)
	}
	got := getSession(t, db, sess.SessionID)
	if got.Status != model.SessionFailed {
		t.Fatalf("预算耗尽应回落失败收敛，got %s", got.Status)
	}
	if _, ok := core.pub.find(eventbus.EventSessionFinished); !ok {
		t.Fatal("回落路径应发 session_finished（终态事件不能丢）")
	}
}

// TestResumeInterruptedReleasesOwner 续跑必须清 owner：死副本名下的会话按 owner 条件
// 只归那个 instance_id 认领，副本切换后不清 owner 会永远没人接（stuck in created）。
func TestResumeInterruptedReleasesOwner(t *testing.T) {
	db := openMem(t)
	ctx := context.Background()
	core := newFakeCore(db)
	core.deps.ResumeInterrupted = true
	r := NewRecovery(core)
	sess := &model.Session{
		SessionID: "sess-owner", CaseID: "case-owner", Entry: "incident",
		Status: model.SessionRunning, Owner: "replica-dead", CreatedAt: time.Now().Add(-time.Hour),
	}
	if err := repo.CreateSession(ctx, db, sess); err != nil {
		t.Fatal(err)
	}
	if err := r.RecoverInterrupted(ctx); err != nil {
		t.Fatal(err)
	}
	got := getSession(t, db, sess.SessionID)
	if got.Status != model.SessionCreated {
		t.Fatalf("应续跑回 created，got %s", got.Status)
	}
	if got.Owner != "" {
		t.Fatalf("续跑必须清 owner（否则他副本认领不到），got %q", got.Owner)
	}
}

// TestRecoverDeadPausedConvergesOrSkips 暂停会话的死主回收（补 #28 面）：
// paused + 他副本租约过期 ⇒ 回收为 failed 并写明「暂停期间心跳丢失」；
// 新鲜心跳 / 本副本 / 空 owner 三路显式跳过（skip 分支与回收分支成对钉住）。
func TestRecoverDeadPausedConvergesOrSkips(t *testing.T) {
	db := openMem(t)
	ctx := context.Background()
	core := newFakeCore(db)
	r := NewRecovery(core)

	dead := &model.Session{
		SessionID: "sess-deadpaused", CaseID: "case-dp", Entry: "incident",
		Status: model.SessionPaused, Owner: "replica-b", CreatedAt: time.Now().Add(-time.Hour),
	}
	fresh := &model.Session{
		SessionID: "sess-freshpaused", CaseID: "case-dp", Entry: "incident",
		Status: model.SessionPaused, Owner: "replica-fresh", CreatedAt: time.Now().Add(-time.Hour),
	}
	self := &model.Session{
		SessionID: "sess-selfpaused", CaseID: "case-dp", Entry: "incident",
		Status: model.SessionPaused, Owner: core.deps.InstanceID, CreatedAt: time.Now().Add(-time.Hour),
	}
	orphan := &model.Session{
		SessionID: "sess-orphanpaused", CaseID: "case-dp", Entry: "incident",
		Status: model.SessionPaused, Owner: "", CreatedAt: time.Now().Add(-time.Hour),
	}
	for _, s := range []*model.Session{dead, fresh, self, orphan} {
		if err := repo.CreateSession(ctx, db, s); err != nil {
			t.Fatal(err)
		}
	}
	// dead 的 owner 心跳过期；fresh 的 owner 心跳新鲜。
	if err := repo.BeatInstance(ctx, db, "replica-b", time.Now().Add(-5*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := repo.BeatInstance(ctx, db, "replica-fresh", time.Now()); err != nil {
		t.Fatal(err)
	}

	if err := r.RecoverInterrupted(ctx); err != nil {
		t.Fatal(err)
	}

	got := getSession(t, db, dead.SessionID)
	if got.Status != model.SessionFailed {
		t.Fatalf("暂停期死主会话应被回收: %s", got.Status)
	}
	if !strings.Contains(got.FinalReport, "暂停期间") {
		t.Fatalf("终报应写明暂停期回收语义: %q", got.FinalReport)
	}
	for _, keep := range []string{fresh.SessionID, self.SessionID, orphan.SessionID} {
		s := getSession(t, db, keep)
		if s.Status != model.SessionPaused {
			t.Fatalf("%s 应保持 paused（skip 分支）: %s", keep, s.Status)
		}
	}
}

// TestRecoverBootOrphansReclaimsPreBootOnly 启动孤儿对账双分支：启动锚点前的
// 最后事件 ⇒ 回收（boot-reconcile）；锚点后有事件推进 ⇒ 免检（存活进程推进面）。
func TestRecoverBootOrphansReclaimsPreBootOnly(t *testing.T) {
	db := openMem(t)
	ctx := context.Background()
	core := newFakeCore(db)
	core.deps.RecoverBootGrace = 0 // 缺省宽限：last < bootedAt 即孤儿
	r := NewRecovery(core)         // 启动锚点在此刻定格

	self := core.deps.InstanceID
	// 孤儿：本副本名下 running，最后事件早于启动锚点（重启前的旧事件）。
	orphan := &model.Session{
		SessionID: "sess-boot-orphan", CaseID: "case-boot", Entry: "incident",
		Status: model.SessionRunning, Owner: self, CreatedAt: time.Now().Add(-time.Hour),
	}
	alive := &model.Session{
		SessionID: "sess-boot-alive", CaseID: "case-boot", Entry: "incident",
		Status: model.SessionRunning, Owner: self, CreatedAt: time.Now().Add(-time.Hour),
	}
	for _, s := range []*model.Session{orphan, alive} {
		if err := repo.CreateSession(ctx, db, s); err != nil {
			t.Fatal(err)
		}
	}
	// 孤儿的最后事件 = 重启前；alive 的最后事件 = 启动锚点之后（活进程推进）。
	if err := repo.InsertEvent(ctx, db, &model.Event{
		SessionID: orphan.SessionID, Type: "step_started", Level: "info",
		Payload: []byte("{}"), CreatedAt: time.Now().Add(-time.Hour),
	}); err != nil {
		t.Fatal(err)
	}
	if err := repo.InsertEvent(ctx, db, &model.Event{
		SessionID: alive.SessionID, Type: "step_started", Level: "info",
		Payload: []byte("{}"), CreatedAt: time.Now().Add(time.Minute),
	}); err != nil {
		t.Fatal(err)
	}

	if err := r.RecoverBootOrphans(ctx); err != nil {
		t.Fatal(err)
	}

	got := getSession(t, db, orphan.SessionID)
	if got.Status != model.SessionFailed {
		t.Fatalf("锚点前孤儿的会话应被回收: %s", got.Status)
	}
	if !strings.Contains(got.FinalReport, "发版重启孤儿") {
		t.Fatalf("终报应写明启动对账: %q", got.FinalReport)
	}
	kept := getSession(t, db, alive.SessionID)
	if kept.Status != model.SessionRunning {
		t.Fatalf("锚点后有推进的会话应免检: %s", kept.Status)
	}
}
