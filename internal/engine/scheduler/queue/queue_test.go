package queue

// 排队输入消费面 + 自动续跑预算 真实单测（内部测试包：直接调未导出函数，
// 避免外部测试包触发「import 兄弟子包」门禁）。
//
// 覆盖面：预算判定四分支 / 收敛文案 / 排队结算与事件 / 预算尽收敛终态迁移
// （含他路收敛的零行分支）/ 被中断环节清单与工具产出抢救 / 跨副本取消监视。
//
// 纪律：每条断言钉一段真实行为（返回值语义、分支选择、事件载荷、终态迁移、
// 错误文案、跳过/降级分支）；不改生产代码。

import (
	"context"
	"errors"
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
	"github.com/yi-nology/goagent-kernel/eventbus"
	"github.com/yi-nology/goagent-kernel/protocol"
)

// ── 测试替身 ────────────────────────────────────────────────────────────────

// pubCall 记录一次事件发布调用（类型/级别/载荷）。
type pubCall struct {
	sessionID string
	caseID    string
	typ       string
	level     string
	payload   map[string]any
}

// fakePublisher 事件出口替身：只覆写 Pub（队列簇唯一的发布出口），
// 其余方法走嵌入的 nil 接口——一旦被调用即 panic（=「不该走到这条路」的信号）。
type fakePublisher struct {
	contract.Publisher

	mu   sync.Mutex
	pubs []pubCall
}

func (f *fakePublisher) Pub(sessionID, caseID string, stepID *uint64, typ, level string, payload map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pubs = append(f.pubs, pubCall{
		sessionID: sessionID, caseID: caseID, typ: typ, level: level, payload: payload,
	})
}

func (f *fakePublisher) snapshot() []pubCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]pubCall, len(f.pubs))
	copy(out, f.pubs)
	return out
}

// find 首个匹配类型的发布调用（未命中返回 false）。
func (f *fakePublisher) find(typ string) (pubCall, bool) {
	for _, p := range f.snapshot() {
		if p.typ == typ {
			return p, true
		}
	}
	return pubCall{}, false
}

// cancelCall 一次协作式取消请求。
type cancelCall struct {
	sessionID string
	cause     error
}

// fakeCore 宿主替身：实现 queue.Core（contract.PublisherAware + CancelCause）。
type fakeCore struct {
	deps *contract.Deps
	pub  *fakePublisher

	mu      sync.Mutex
	logs    []string
	warns   []string
	cancels []cancelCall

	cancelCh chan cancelCall
}

func newFakeCore(db *gorm.DB) *fakeCore {
	return &fakeCore{
		deps:     &contract.Deps{DB: db},
		pub:      &fakePublisher{},
		cancelCh: make(chan cancelCall, 8),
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

func (f *fakeCore) CancelCause(sessionID string, cause error) bool {
	f.mu.Lock()
	f.cancels = append(f.cancels, cancelCall{sessionID: sessionID, cause: cause})
	f.mu.Unlock()
	select {
	case f.cancelCh <- cancelCall{sessionID: sessionID, cause: cause}:
	default:
	}
	return true
}

func (f *fakeCore) cancelSnapshot() []cancelCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]cancelCall, len(f.cancels))
	copy(out, f.cancels)
	return out
}

func (f *fakeCore) logDump() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return strings.Join(f.logs, "\n")
}

func (f *fakeCore) warnDump() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return strings.Join(f.warns, "\n")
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

// openNoTableDB 一个**没有建表**的库（模拟落库面故障：表不存在 ⇒ 写面报错）。
func openNoTableDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	return db
}

// newSession 落一条会话行。
func newSession(t *testing.T, db *gorm.DB, id, status string) *model.Session {
	t.Helper()
	s := &model.Session{SessionID: id, CaseID: "case-" + id, Entry: "incident", Status: status}
	if err := repo.CreateSession(context.Background(), db, s); err != nil {
		t.Fatal(err)
	}
	return s
}

// admitInput 准入一条排队输入。
func admitInput(t *testing.T, db *gorm.DB, sessionID, content string) {
	t.Helper()
	if err := repo.AdmitSessionInput(context.Background(), db,
		&model.SessionInput{SessionID: sessionID, Content: content}); err != nil {
		t.Fatal(err)
	}
}

// insertEvent 落一条事件（返回自增 ID）。
func insertEvent(t *testing.T, db *gorm.DB, sessionID, typ string, stepID *uint64, payload any) uint64 {
	t.Helper()
	row := model.Event{
		SessionID: sessionID, Type: typ, Level: "info",
		Payload: repo.MustPayload(payload), CreatedAt: time.Now(),
	}
	if stepID != nil {
		row.StepID = stepID
	}
	if err := repo.InsertEvent(context.Background(), db, &row); err != nil {
		t.Fatal(err)
	}
	return row.ID
}

// getSession 回读会话行。
func getSession(t *testing.T, db *gorm.DB, id string) *model.Session {
	t.Helper()
	s, err := repo.GetSession(context.Background(), db, id)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// admittedInputs 取会话当前仍为 admitted 的排队条目。
func admittedInputs(t *testing.T, db *gorm.DB, sessionID string) []model.SessionInput {
	t.Helper()
	rows, err := repo.ListAdmittedInputs(context.Background(), db, sessionID)
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

// allInputs 取会话全部排队条目（不限状态）。
func allInputs(t *testing.T, db *gorm.DB, sessionID string) []model.SessionInput {
	t.Helper()
	var rows []model.SessionInput
	if err := db.Where("session_id = ?", sessionID).Order("id ASC").Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	return rows
}

// ── 预算判定（纯函数）────────────────────────────────────────────────────────

// TestBudgetStateBranches 预算判定四分支：禁用 / 轮数上限 / token 预算 / 仍在预算内。
// 零值 MaxAutoContinues==0 = 不限（存量行为），不是缺陷。
func TestBudgetStateBranches(t *testing.T) {
	cases := []struct {
		name           string
		maxAuto        int
		tokenBudget    int64
		autoContinues  int
		prompt         int64
		completion     int64
		wantReason     string
		wantContinueOK bool
	}{
		{"负值=禁用自动续跑", -1, 0, 0, 0, 0, "auto_continue_disabled", false},
		{"轮数达上限", 2, 0, 2, 0, 0, "continuation_budget_exhausted", false},
		{"token 预算耗尽", 0, 100, 0, 60, 40, "token_budget_exhausted", false},
		{"零值上限=不限", 0, 0, 99, 0, 0, "", true},
		{"仍在预算内", 5, 1000, 1, 10, 20, "", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			core := newFakeCore(nil)
			core.deps.MaxAutoContinues = c.maxAuto
			core.deps.SessionTokenBudget = c.tokenBudget
			q := New(core)
			sess := &model.Session{
				AutoContinues:    c.autoContinues,
				PromptTokens:     c.prompt,
				CompletionTokens: c.completion,
			}
			reason, ok := q.BudgetState(sess)
			if reason != c.wantReason || ok != c.wantContinueOK {
				t.Fatalf("BudgetState = (%q, %v)，want (%q, %v)", reason, ok, c.wantReason, c.wantContinueOK)
			}
		})
	}
}

// TestBudgetExhaustReasonText 收敛报告的人话原因：三档各自有各自的文案，
// 未知取值落到默认档（轮数上限那一档）。
func TestBudgetExhaustReasonText(t *testing.T) {
	disabled := budgetExhaustReasonText("auto_continue_disabled")
	token := budgetExhaustReasonText("token_budget_exhausted")
	rounds := budgetExhaustReasonText("continuation_budget_exhausted")
	unknown := budgetExhaustReasonText("some_future_reason")

	if unknown != rounds {
		t.Fatalf("未知原因应落到默认档（=轮数上限档）：%q != %q", unknown, rounds)
	}
	if disabled == token || token == rounds || disabled == rounds {
		t.Fatalf("三档文案必须互不相同：%q / %q / %q", disabled, token, rounds)
	}
	if !strings.Contains(disabled, "禁用") || !strings.Contains(disabled, "max_auto_continues") {
		t.Fatalf("禁用档文案须点出禁用与配置项：%q", disabled)
	}
	if !strings.Contains(token, "token") || !strings.Contains(token, "session_token_budget") {
		t.Fatalf("token 档文案须点出 token 预算配置项：%q", token)
	}
	if !strings.Contains(rounds, "上限") {
		t.Fatalf("轮数档文案须点出轮数上限：%q", rounds)
	}
}

// TestSettleReasonForBudget 预算尽时的排队结算原因：禁用走专有原因，其余走会话失败。
func TestSettleReasonForBudget(t *testing.T) {
	if got := settleReasonForBudget("auto_continue_disabled"); got != repo.InputReasonBudgetDisabled {
		t.Fatalf("禁用续跑的结算原因 = %q，want %q", got, repo.InputReasonBudgetDisabled)
	}
	if got := settleReasonForBudget("token_budget_exhausted"); got != repo.InputReasonSessionFailed {
		t.Fatalf("token 预算尽的结算原因 = %q，want %q", got, repo.InputReasonSessionFailed)
	}
	if got := settleReasonForBudget("continuation_budget_exhausted"); got != repo.InputReasonSessionFailed {
		t.Fatalf("轮数预算尽的结算原因 = %q，want %q", got, repo.InputReasonSessionFailed)
	}
}

// TestQueuePreviewText 预览串：逐条 TrimSpace + 截断 + 「 ｜ 」连接；空列表 ⇒ 空串。
func TestQueuePreviewText(t *testing.T) {
	if got := queuePreviewText(nil, 80); got != "" {
		t.Fatalf("空列表的预览串 = %q，want 空串", got)
	}
	rows := []model.SessionInput{
		{Content: "  第一条  "},
		{Content: "第二条内容很长很长很长"},
	}
	got := queuePreviewText(rows, 5)
	want := "第一条 ｜ 第二条内容…"
	if got != want {
		t.Fatalf("预览串 = %q，want %q", got, want)
	}
}

// ── 排队读取面 ──────────────────────────────────────────────────────────────

// TestQueuedInputsReturnsOnlyAdmitted 排队读取只回 admitted 条目（结算过的不再算排队）。
func TestQueuedInputsReturnsOnlyAdmitted(t *testing.T) {
	db := openMem(t)
	core := newFakeCore(db)
	q := New(core)
	ctx := context.Background()

	admitInput(t, db, "s1", "甲")
	if n, err := repo.SettleSessionInputs(ctx, db, "s1", repo.InputConsumed, repo.InputReasonSessionResumed); err != nil || n != 1 {
		t.Fatalf("结算前置化失败: n=%d err=%v", n, err)
	}
	admitInput(t, db, "s1", "乙")
	admitInput(t, db, "s2", "别会话")

	rows := q.QueuedInputs(ctx, "s1")
	if len(rows) != 1 || rows[0].Content != "乙" {
		t.Fatalf("排队读取 = %+v，want 仅剩「乙」一条", rows)
	}
}

// TestQueuedInputsReadFailureWarnsAndTreatsAsEmpty 读失败必须留告警并按「无排队」返回
// （读失败被伪装成不存在会让成功收尾漏续跑——这条告警是契约的一部分）。
func TestQueuedInputsReadFailureWarnsAndTreatsAsEmpty(t *testing.T) {
	db := openMem(t)
	core := newFakeCore(db)
	q := New(core)
	ctx := context.Background()

	if err := db.Exec("DROP TABLE bq_session_input").Error; err != nil {
		t.Fatal(err)
	}
	rows := q.QueuedInputs(ctx, "s1")
	if rows != nil {
		t.Fatalf("读失败应按无排队返回 nil，got %+v", rows)
	}
	warns := core.warnDump()
	if !strings.Contains(warns, "QueuedInputs 回读失败") || !strings.Contains(warns, "s1") {
		t.Fatalf("读失败须留告警（含会话 ID），got %q", warns)
	}
}

// ── 排队结算与事件 ──────────────────────────────────────────────────────────

// TestAbandonQueueWithoutQueuedSendsNoEvent 无排队 ⇒ 直接返回、不发事件。
func TestAbandonQueueWithoutQueuedSendsNoEvent(t *testing.T) {
	db := openMem(t)
	core := newFakeCore(db)
	q := New(core)
	sess := newSession(t, db, "s1", model.SessionRunning)

	q.AbandonQueue(context.Background(), db, sess, repo.InputReasonSessionFailed)
	if n := len(core.pub.snapshot()); n != 0 {
		t.Fatalf("无排队不应发事件，got %d 条: %+v", n, core.pub.snapshot())
	}
}

// TestAbandonQueueSettleFailureLogsAndSendsNoEvent 结算出错 ⇒ 记日志且不发事件
// （事件是「排队已明示结算」的凭据，结算没成就不能发）。
func TestAbandonQueueSettleFailureLogsAndSendsNoEvent(t *testing.T) {
	db := openMem(t)
	core := newFakeCore(db)
	q := New(core)
	ctx := context.Background()
	sess := newSession(t, db, "s1", model.SessionRunning)
	admitInput(t, db, "s1", "甲")

	// 结算面用一张没有 bq_session_input 表的库 ⇒ 写失败；
	// 读取面（deps.DB）仍正常 ⇒ 读得到排队条目。
	broken := openNoTableDB(t)
	q.AbandonQueue(ctx, broken, sess, repo.InputReasonSessionFailed)

	if n := len(core.pub.snapshot()); n != 0 {
		t.Fatalf("结算失败不应发事件，got %d 条: %+v", n, core.pub.snapshot())
	}
	logs := core.logDump()
	if !strings.Contains(logs, "排队结算失败") || !strings.Contains(logs, "s1") {
		t.Fatalf("结算失败须留日志（含会话 ID），got %q", logs)
	}
}

// TestAbandonQueueSettlesRowsAndPublishesEvent 成功结算 ⇒ 条目落 discarded + 发
// queue_abandoned 事件（载荷含 reason / count / previews）。
func TestAbandonQueueSettlesRowsAndPublishesEvent(t *testing.T) {
	db := openMem(t)
	core := newFakeCore(db)
	q := New(core)
	ctx := context.Background()
	sess := newSession(t, db, "s1", model.SessionRunning)
	admitInput(t, db, "s1", "甲")
	admitInput(t, db, "s1", "乙")

	q.AbandonQueue(ctx, db, sess, repo.InputReasonSessionFailed)

	rows := allInputs(t, db, "s1")
	if len(rows) != 2 {
		t.Fatalf("排队条目数 = %d，want 2", len(rows))
	}
	for _, r := range rows {
		if r.Status != repo.InputDiscarded {
			t.Fatalf("条目 %d 状态 = %q，want %q", r.ID, r.Status, repo.InputDiscarded)
		}
		if r.Reason != repo.InputReasonSessionFailed {
			t.Fatalf("条目 %d 结算原因 = %q，want %q", r.ID, r.Reason, repo.InputReasonSessionFailed)
		}
	}
	ev, ok := core.pub.find(eventbus.EventQueueAbandoned)
	if !ok {
		t.Fatalf("未发 queue_abandoned 事件：%+v", core.pub.snapshot())
	}
	if ev.level != "warn" {
		t.Fatalf("queue_abandoned 级别 = %q，want warn", ev.level)
	}
	if ev.sessionID != "s1" || ev.caseID != sess.CaseID {
		t.Fatalf("事件归属 = %q/%q，want %q/%q", ev.sessionID, ev.caseID, "s1", sess.CaseID)
	}
	if ev.payload["reason"] != repo.InputReasonSessionFailed {
		t.Fatalf("事件 reason = %v，want %q", ev.payload["reason"], repo.InputReasonSessionFailed)
	}
	if n, ok := ev.payload["count"].(int64); !ok || n != 2 {
		t.Fatalf("事件 count = %v，want 2", ev.payload["count"])
	}
	if ev.payload["previews"] != "甲 ｜ 乙" {
		t.Fatalf("事件 previews = %v，want %q", ev.payload["previews"], "甲 ｜ 乙")
	}
}

// ── 预算尽收敛（终态迁移面）─────────────────────────────────────────────────

// TestFinalizeBudgetExhaustedKeepsProtocolProjection 有本轮产物时：终报含协议渲染
// 内容 + 协议投影非空 + 终态 succeeded + needs_review + 排队明示结算 + 发终态事件。
func TestFinalizeBudgetExhaustedKeepsProtocolProjection(t *testing.T) {
	db := openMem(t)
	core := newFakeCore(db)
	q := New(core)
	ctx := context.Background()
	sess := newSession(t, db, "s1", model.SessionRunning)
	admitInput(t, db, "s1", "甲")

	final := &protocol.Report{AgentName: "diag-bot", Conclusion: "根因是磁盘写满"}
	got, err := q.FinalizeBudgetExhausted(ctx, db, sess, final, "continuation_budget_exhausted")
	if err != nil {
		t.Fatalf("预算收敛不应报错: %v", err)
	}
	if got != model.SessionSucceeded {
		t.Fatalf("终态 = %q，want %q", got, model.SessionSucceeded)
	}

	row := getSession(t, db, "s1")
	if row.Status != model.SessionSucceeded {
		t.Fatalf("库内终态 = %q，want %q", row.Status, model.SessionSucceeded)
	}
	if !row.NeedsReview {
		t.Fatal("预算收敛后须置 needs_review（结果可信但排队输入未被消费）")
	}
	if !strings.Contains(row.FinalReport, "## diag-bot") ||
		!strings.Contains(row.FinalReport, "根因是磁盘写满") {
		t.Fatalf("终报正文须含协议渲染内容：%q", row.FinalReport)
	}
	if !strings.Contains(row.FinalReport, "会话已收敛（自动续跑预算尽）") {
		t.Fatalf("终报正文须含预算收敛文案头：%q", row.FinalReport)
	}
	if row.FinalReportJSON == "" {
		t.Fatal("有本轮产物时协议投影不得为空")
	}
	if !strings.Contains(row.FinalReportJSON, "diag-bot") {
		t.Fatalf("协议投影须含本轮产物：%q", row.FinalReportJSON)
	}

	// 排队被明示结算（预算尽 ⇒ 不悬挂）。
	rows := allInputs(t, db, "s1")
	if len(rows) != 1 || rows[0].Status != repo.InputDiscarded ||
		rows[0].Reason != repo.InputReasonSessionFailed {
		t.Fatalf("排队未被明示结算: %+v", rows)
	}

	ev, ok := core.pub.find(eventbus.EventSessionFinished)
	if !ok {
		t.Fatalf("未发 session_finished 事件：%+v", core.pub.snapshot())
	}
	if ev.level != "warn" {
		t.Fatalf("session_finished 级别 = %q，want warn", ev.level)
	}
	if ev.payload["status"] != model.SessionSucceeded {
		t.Fatalf("事件 status = %v，want %q", ev.payload["status"], model.SessionSucceeded)
	}
	if ev.payload["needs_review"] != true {
		t.Fatalf("事件 needs_review = %v，want true", ev.payload["needs_review"])
	}
	if ev.payload["budget_exhausted"] != "continuation_budget_exhausted" {
		t.Fatalf("事件 budget_exhausted = %v，want continuation_budget_exhausted", ev.payload["budget_exhausted"])
	}
	if n, ok := ev.payload["queued"].(int); !ok || n != 1 {
		t.Fatalf("事件 queued = %v，want 1", ev.payload["queued"])
	}
}

// TestFinalizeBudgetExhaustedNilFinalClearsProjection 无本轮产物时走文案轮：
// 协议投影被清空（不留上一轮的机器面），正文只有收敛文案。
func TestFinalizeBudgetExhaustedNilFinalClearsProjection(t *testing.T) {
	db := openMem(t)
	core := newFakeCore(db)
	q := New(core)
	ctx := context.Background()
	sess := newSession(t, db, "s1", model.SessionRunning)

	// 预置一份非空投影：文案轮必须把它清掉。
	old := `{"agent_name":"上一轮"}`
	if err := repo.SetSessionFinal(ctx, db, "s1", "上一轮终报", &old); err != nil {
		t.Fatal(err)
	}

	got, err := q.FinalizeBudgetExhausted(ctx, db, sess, nil, "token_budget_exhausted")
	if err != nil {
		t.Fatalf("预算收敛不应报错: %v", err)
	}
	if got != model.SessionSucceeded {
		t.Fatalf("终态 = %q，want %q", got, model.SessionSucceeded)
	}
	row := getSession(t, db, "s1")
	if row.FinalReportJSON != "" {
		t.Fatalf("文案轮必须清空协议投影，got %q", row.FinalReportJSON)
	}
	if !strings.Contains(row.FinalReport, "会话累计 token 已达预算") {
		t.Fatalf("终报正文须含预算原因文案：%q", row.FinalReport)
	}
	if strings.Contains(row.FinalReport, "上一轮终报") {
		t.Fatalf("终报正文须被本轮文案覆盖：%q", row.FinalReport)
	}
}

// TestFinalizeBudgetExhaustedStatusWriteFailureLeavesTrace 终态落库失败 ⇒ 留痕，
// 且回读同样失败时报错（不臆造终态）。
func TestFinalizeBudgetExhaustedStatusWriteFailureLeavesTrace(t *testing.T) {
	db := openMem(t)
	core := newFakeCore(db)
	q := New(core)
	ctx := context.Background()
	sess := newSession(t, db, "s1", model.SessionRunning)
	// 砸掉 bq_session 表：终态迁移写面与回读面同时失败。
	if err := db.Exec("DROP TABLE bq_session").Error; err != nil {
		t.Fatal(err)
	}
	got, err := q.FinalizeBudgetExhausted(ctx, db, sess, nil, "continuation_budget_exhausted")
	if err == nil {
		t.Fatalf("终态落库与回读都失败时须报错，got status=%q err=nil", got)
	}
	if got != "" {
		t.Fatalf("失败时不得返回臆造终态，got %q", got)
	}
	if !strings.Contains(core.logDump(), "预算收敛终态落库失败") {
		t.Fatalf("终态落库失败须留痕：%q", core.logDump())
	}
}

// TestFinalizeBudgetExhaustedRacedStatusUsesDBTruth 终态迁移零行（被他路收敛）：
// 不谎报——按库内现终态补发事件（载荷含 status 与 raced）并返回库内终态。
func TestFinalizeBudgetExhaustedRacedStatusUsesDBTruth(t *testing.T) {
	db := openMem(t)
	core := newFakeCore(db)
	q := New(core)
	ctx := context.Background()
	// 已是终态：running→succeeded 的条件迁移必然零行。
	sess := newSession(t, db, "s1", model.SessionFailed)
	admitInput(t, db, "s1", "甲")

	got, err := q.FinalizeBudgetExhausted(ctx, db, sess, nil, "continuation_budget_exhausted")
	if err != nil {
		t.Fatalf("零行分支应回读库内终态而非报错: %v", err)
	}
	if got != model.SessionFailed {
		t.Fatalf("返回终态 = %q，want 库内现终态 %q", got, model.SessionFailed)
	}
	row := getSession(t, db, "s1")
	if row.Status != model.SessionFailed {
		t.Fatalf("库内终态被改写了 = %q，want %q", row.Status, model.SessionFailed)
	}
	if row.NeedsReview {
		t.Fatal("零行分支不得置 needs_review（收敛动作整体没生效）")
	}
	// 排队未被结算（收敛动作整体没生效）。
	if rows := admittedInputs(t, db, "s1"); len(rows) != 1 {
		t.Fatalf("零行分支不应结算排队，got %+v", rows)
	}
	ev, ok := core.pub.find(eventbus.EventSessionFinished)
	if !ok {
		t.Fatalf("零行分支仍须补发 session_finished：%+v", core.pub.snapshot())
	}
	if ev.payload["status"] != model.SessionFailed {
		t.Fatalf("事件 status = %v，want 库内现终态 %q", ev.payload["status"], model.SessionFailed)
	}
	if ev.payload["raced"] != true {
		t.Fatalf("事件 raced = %v，want true", ev.payload["raced"])
	}
	if _, has := ev.payload["needs_review"]; has {
		t.Fatalf("零行分支事件不应带 needs_review：%+v", ev.payload)
	}
}

// TestFinalizeBudgetExhaustedRacedAndReadbackFailsReturnsError 零行且回读也失败 ⇒ 报错
// （回读失败时不得臆造终态）。
func TestFinalizeBudgetExhaustedRacedAndReadbackFailsReturnsError(t *testing.T) {
	db := openMem(t)
	core := newFakeCore(db)
	q := New(core)
	ctx := context.Background()
	// 会话行不存在 ⇒ 条件迁移零行 + 回读 404。
	sess := &model.Session{SessionID: "ghost", CaseID: "case-ghost"}

	got, err := q.FinalizeBudgetExhausted(ctx, db, sess, nil, "continuation_budget_exhausted")
	if err == nil {
		t.Fatalf("回读失败须报错，got status=%q err=nil", got)
	}
	if got != "" {
		t.Fatalf("回读失败时不得返回臆造终态，got %q", got)
	}
	if !strings.Contains(err.Error(), "ghost") {
		t.Fatalf("错误文案须含会话 ID，got %q", err.Error())
	}
}

// ── 被中断环节清单 ──────────────────────────────────────────────────────────

// newInterruptedFixture 造三个环节：interrupted / running / succeeded。
func newInterruptedFixture(t *testing.T, db *gorm.DB) (*model.CaseStep, *model.CaseStep, *model.CaseStep) {
	t.Helper()
	ctx := context.Background()
	sess := newSession(t, db, "s1", model.SessionRunning)
	mk := func(seq int, slug, status, errText string) *model.CaseStep {
		st := &model.CaseStep{
			SessionID: "s1", CaseID: sess.CaseID, Seq: seq, AgentSlug: slug,
			StepType: "readonly", Status: status, Error: errText,
		}
		if err := repo.CreateStep(ctx, db, st); err != nil {
			t.Fatal(err)
		}
		return st
	}
	return mk(1, "k8s-diag", contract.StepInterrupted, "kubectl 超时"),
		mk(2, "net-diag", contract.StepRunning, ""),
		mk(3, "done-diag", contract.StepSucceeded, "")
}

// TestInterruptedStepsNoteListsOnlyInterruptedByDefault 缺省只列 interrupted 环节
// （running 环节是恢复收敛路径才关心的差集）。
func TestInterruptedStepsNoteListsOnlyInterruptedByDefault(t *testing.T) {
	db := openMem(t)
	core := newFakeCore(db)
	q := New(core)
	newInterruptedFixture(t, db)

	note := q.InterruptedStepsNote(context.Background(), db, "s1", false)
	if !strings.Contains(note, "k8s-diag") {
		t.Fatalf("清单须含 interrupted 环节：%q", note)
	}
	if !strings.Contains(note, "kubectl 超时") {
		t.Fatalf("清单须含环节错误详情：%q", note)
	}
	if strings.Contains(note, "net-diag") {
		t.Fatalf("缺省不应列 running 环节：%q", note)
	}
	if strings.Contains(note, "done-diag") {
		t.Fatalf("缺省不应列 succeeded 环节：%q", note)
	}
}

// TestInterruptedStepsNoteIncludeRunningAlsoListsRunning includeRunning=true 时
// 额外列 running 环节（恢复收敛路径的差集：只认 interrupted 会漏列）。
func TestInterruptedStepsNoteIncludeRunningAlsoListsRunning(t *testing.T) {
	db := openMem(t)
	core := newFakeCore(db)
	q := New(core)
	newInterruptedFixture(t, db)

	note := q.InterruptedStepsNote(context.Background(), db, "s1", true)
	if !strings.Contains(note, "k8s-diag") {
		t.Fatalf("清单须含 interrupted 环节：%q", note)
	}
	if !strings.Contains(note, "net-diag") {
		t.Fatalf("includeRunning=true 须额外列 running 环节：%q", note)
	}
	if strings.Contains(note, "done-diag") {
		t.Fatalf("succeeded 环节任何时候都不该进清单：%q", note)
	}
	// 错误详情为空 ⇒ 文案用「无产出」。
	if !strings.Contains(note, "无产出") {
		t.Fatalf("空错误详情须用「无产出」文案：%q", note)
	}
}

// TestInterruptedStepsNoteAppendsToolTrail 中断前有工具调用 ⇒ 追加调用次数与末次产出片段。
func TestInterruptedStepsNoteAppendsToolTrail(t *testing.T) {
	db := openMem(t)
	core := newFakeCore(db)
	q := New(core)
	ctx := context.Background()
	step, _, _ := newInterruptedFixture(t, db)

	insertEvent(t, db, "s1", eventbus.EventToolResult, &step.ID,
		map[string]any{"tool": "kubectl", "result": "pods ok"})
	insertEvent(t, db, "s1", eventbus.EventToolResult, &step.ID,
		map[string]any{"tool": "kubectl", "result": "node not ready"})

	note := q.InterruptedStepsNote(ctx, db, "s1", false)
	if !strings.Contains(note, "中断前已完成 2 次工具调用，末次产出：") {
		t.Fatalf("清单须点名中断前的工具调用次数：%q", note)
	}
	if !strings.Contains(note, "· kubectl=pods ok") {
		t.Fatalf("清单须列末次产出片段：%q", note)
	}
	if !strings.Contains(note, "· kubectl=node not ready") {
		t.Fatalf("清单须列末次产出片段：%q", note)
	}
}

// TestInterruptedStepsNoteEmptyWhenNothingInterrupted 无中断环节 ⇒ 空串。
func TestInterruptedStepsNoteEmptyWhenNothingInterrupted(t *testing.T) {
	db := openMem(t)
	core := newFakeCore(db)
	q := New(core)
	ctx := context.Background()
	newSession(t, db, "s1", model.SessionRunning)
	st := &model.CaseStep{SessionID: "s1", Seq: 1, AgentSlug: "done-diag",
		StepType: "readonly", Status: contract.StepSucceeded}
	if err := repo.CreateStep(ctx, db, st); err != nil {
		t.Fatal(err)
	}
	if note := q.InterruptedStepsNote(ctx, db, "s1", true); note != "" {
		t.Fatalf("无中断环节时清单 = %q，want 空串", note)
	}
}

// TestInterruptedStepsNoteEmptyWhenStepListFails 环节列表读失败 ⇒ 空串（降级不阻塞收敛）。
func TestInterruptedStepsNoteEmptyWhenStepListFails(t *testing.T) {
	db := openMem(t)
	core := newFakeCore(db)
	q := New(core)
	if err := db.Exec("DROP TABLE bq_case_step").Error; err != nil {
		t.Fatal(err)
	}
	if note := q.InterruptedStepsNote(context.Background(), db, "s1", true); note != "" {
		t.Fatalf("读失败时清单 = %q，want 空串", note)
	}
}

// TestInterruptedToolTrailCountsAndCaps 工具产出抢救：按 step_id 计次、
// 结果片段截断、每环节只留末尾 N 条、无 step_id 的事件跳过、
// 载荷 JSON 非法时计次但不产条目。
func TestInterruptedToolTrailCountsAndCaps(t *testing.T) {
	db := openMem(t)
	ctx := context.Background()
	sid := uint64(7)
	other := uint64(9)

	// 无 step_id ⇒ 整条跳过（不计次、不进 trail）。
	insertEvent(t, db, "s1", eventbus.EventToolResult, nil,
		map[string]any{"tool": "x", "result": "y"})
	// 5 条有效产出。
	for i := 1; i <= 5; i++ {
		insertEvent(t, db, "s1", eventbus.EventToolResult, &sid,
			map[string]any{"tool": fmt.Sprintf("t%d", i), "result": fmt.Sprintf("r%d", i)})
	}
	// 载荷非法 JSON ⇒ 计次但不产条目。
	insertEvent(t, db, "s1", eventbus.EventToolResult, &sid, "not-json")
	// tool 为空 ⇒ 计次但不产条目。
	insertEvent(t, db, "s1", eventbus.EventToolResult, &sid,
		map[string]any{"tool": "", "result": "r"})
	// 另一个环节。
	insertEvent(t, db, "s1", eventbus.EventToolResult, &other,
		map[string]any{"tool": "other", "result": "o"})

	counts, trail := interruptedToolTrail(ctx, db, "s1")
	if counts[sid] != 7 {
		t.Fatalf("环节 %d 的调用次数 = %d，want 7（5 有效 + 1 坏载荷 + 1 空 tool）", sid, counts[sid])
	}
	if counts[other] != 1 {
		t.Fatalf("环节 %d 的调用次数 = %d，want 1", other, counts[other])
	}
	if len(trail[sid]) != contract.MaxInterruptedTools {
		t.Fatalf("产出条目数 = %d，want 每环节至多 %d 条", len(trail[sid]), contract.MaxInterruptedTools)
	}
	if trail[sid][0] != "t3=r3" || trail[sid][2] != "t5=r5" {
		t.Fatalf("产出条目须保留末尾至多 N 条，got %v", trail[sid])
	}
	if len(trail[other]) != 1 || trail[other][0] != "other=o" {
		t.Fatalf("另一环节的产出条目 = %v，want [other=o]", trail[other])
	}
}

// TestInterruptedToolTrailDegradesOnEventReadFailure 事件读取失败 ⇒ 降级为空
// （清单退回「无产出」文案，不阻塞收敛）。
func TestInterruptedToolTrailDegradesOnEventReadFailure(t *testing.T) {
	db := openMem(t)
	if err := db.Exec("DROP TABLE bq_event").Error; err != nil {
		t.Fatal(err)
	}
	counts, trail := interruptedToolTrail(context.Background(), db, "s1")
	if len(counts) != 0 || len(trail) != 0 {
		t.Fatalf("读失败应降级为空，got counts=%v trail=%v", counts, trail)
	}
}

// ── 跨副本取消监视 ──────────────────────────────────────────────────────────

// TestWatchOnceCancelsRequestedSessions 取消控制事件扫描：只处理
// session_cancel_requested、空 session_id 跳过、其余按 ErrUserCancelled 协作中止、
// 游标推进（已处理的不重复处理）。
func TestWatchOnceCancelsRequestedSessions(t *testing.T) {
	db := openMem(t)
	core := newFakeCore(db)
	q := New(core)
	ctx := context.Background()

	id1 := insertEvent(t, db, "s1", eventbus.EventSessionCancelRequested, nil, map[string]any{"reason": "user"})
	id2 := insertEvent(t, db, "", eventbus.EventSessionCancelRequested, nil, map[string]any{})
	id3 := insertEvent(t, db, "s2", eventbus.EventSessionCancelRequested, nil, map[string]any{})
	// 别的类型事件：不在扫描面内。
	insertEvent(t, db, "s3", eventbus.EventUserInput, nil, map[string]any{"text": "hi"})

	var last uint64
	q.watchOnce(ctx, &last)
	if last != id3 {
		t.Fatalf("游标 = %d，want 推进到最后一条取消事件 ID %d", last, id3)
	}
	if id1 == 0 || id2 == 0 {
		t.Fatalf("事件 ID 异常: %d %d", id1, id2)
	}
	cancels := core.cancelSnapshot()
	if len(cancels) != 2 {
		t.Fatalf("取消次数 = %d，want 2（空 session_id 的那条被跳过）: %+v", len(cancels), cancels)
	}
	for _, c := range cancels {
		if !errors.Is(c.cause, contract.ErrUserCancelled) {
			t.Fatalf("取消原因 = %v，want %v", c.cause, contract.ErrUserCancelled)
		}
	}
	if cancels[0].sessionID != "s1" || cancels[1].sessionID != "s2" {
		t.Fatalf("取消的会话 = %+v，want s1 与 s2", cancels)
	}

	// 第二次扫描：游标已到位 ⇒ 不重复取消。
	q.watchOnce(ctx, &last)
	if n := len(core.cancelSnapshot()); n != 2 {
		t.Fatalf("二次扫描后取消次数 = %d，want 2（append-only 幂等）", n)
	}
}

// TestWatchOnceDegradesOnEventReadFailure 取消事件读取失败 ⇒ 直接返回
// （不发起取消、不推进游标——读失败不等于「没有待取消事件」的既成事实）。
func TestWatchOnceDegradesOnEventReadFailure(t *testing.T) {
	db := openMem(t)
	core := newFakeCore(db)
	q := New(core)
	if err := db.Exec("DROP TABLE bq_event").Error; err != nil {
		t.Fatal(err)
	}
	var last uint64
	q.watchOnce(context.Background(), &last)
	if last != 0 {
		t.Fatalf("读失败不应推进游标，last=%d", last)
	}
	if n := len(core.cancelSnapshot()); n != 0 {
		t.Fatalf("读失败不应发起取消，got %d 次", n)
	}
}

// TestWatchCancelRequestsStopsOnContextCancel 监视循环在 ctx 取消后必须退出
// （否则副本关停时挂住）。
func TestWatchCancelRequestsStopsOnContextCancel(t *testing.T) {
	db := openMem(t)
	core := newFakeCore(db)
	q := New(core)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	insertEvent(t, db, "s1", eventbus.EventSessionCancelRequested, nil, map[string]any{})

	done := make(chan struct{})
	go func() {
		q.WatchCancelRequests(ctx, 5*time.Millisecond)
		close(done)
	}()

	select {
	case c := <-core.cancelCh:
		if c.sessionID != "s1" {
			t.Fatalf("监视器取消的会话 = %q，want s1", c.sessionID)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("监视器未在 interval 内消费取消事件")
	}

	cancel()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("ctx 取消后 WatchCancelRequests 未退出")
	}
}
