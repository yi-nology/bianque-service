package automation

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"github.com/oagentkit/goagent-kernel/eventbus"
)

// suggestFixture 内存库 + 空总线位（bus=nil 时建议静默跳过——测试用真事件断言则注入 nil bus 不可行，
// 改为 bus 断言走 repo 侧事件落库验证；Broadcast 面由前端 SSE 集成路径覆盖）。
func suggestFixture(t *testing.T) *AutomationSvc {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"))
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	sqlDB.SetMaxOpenConns(1) // :memory: 每连接独立库
	if err := db.AutoMigrate(&model.Automation{}, &model.AutomationRun{}, &model.Event{}, &model.Session{}); err != nil {
		t.Fatal(err)
	}
	// 建议路径以总线存在为前提（生产恒有）；测试用真总线，断言走落库事件
	return NewAutomationSvc(db, eventbus.New(), nil, nil)
}

func patrolSession(status, host string) *model.Session {
	if host == "" {
		host = "localhost"
	}
	return &model.Session{SessionID: "sess-sug", CaseID: "case-sug", Entry: "patrol", Status: status, Host: host, Title: "执行例行巡检"}
}

func seedUserInput(t *testing.T, db *gorm.DB, sessionID, text string) {
	t.Helper()
	ev := model.Event{SessionID: sessionID, Type: eventbus.EventUserInput, Payload: repo.MustPayload(map[string]any{"text": text})}
	if err := db.Create(&ev).Error; err != nil {
		t.Fatal(err)
	}
}

func suggestedCount(t *testing.T, db *gorm.DB, sessionID string) int64 {
	t.Helper()
	var n int64
	if err := db.Model(&model.Event{}).Where("session_id = ? AND type = ?", sessionID, eventbus.EventAutomationSuggested).Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	return n
}

// 巡检成功 + 无同质规则 → 建议落库，草稿携带原文/入口/目标机/cron 提示。
func TestSuggestEmittedForSuccessfulPatrol(t *testing.T) {
	f := suggestFixture(t)
	sess := patrolSession("succeeded", "")
	seedUserInput(t, f.db, sess.SessionID, "执行例行巡检并输出负载结论")
	if !f.MaybeSuggestAutomation(context.Background(), sess) {
		t.Fatal("巡检成功应发出建议")
	}
	if suggestedCount(t, f.db, sess.SessionID) != 1 {
		t.Fatal("应恰好一条建议事件")
	}
	// 幂等：同会话重放不再发
	if f.MaybeSuggestAutomation(context.Background(), sess) {
		t.Fatal("同会话第二次不应再建议")
	}
	if suggestedCount(t, f.db, sess.SessionID) != 1 {
		t.Fatal("建议事件应保持一条")
	}
}

// 已有同质启用中规则（host 空/localhost 视为同义）→ 不再建议。
func TestSuggestSuppressedWhenSimilarExists(t *testing.T) {
	f := suggestFixture(t)
	sess := patrolSession("succeeded", "")
	seedUserInput(t, f.db, sess.SessionID, "执行例行巡检并输出负载结论")
	if err := f.db.Create(&model.Automation{
		ID: "auto-x", Title: "已存在", Enabled: true, Status: "active",
		TriggerType: "cron", CronExpr: "0 9 * * *", Entry: "patrol",
		Input: "执行例行巡检并输出负载结论", Host: "", // 空=localhost，应与会话 localhost 视为同质
	}).Error; err != nil {
		t.Fatal(err)
	}
	if f.MaybeSuggestAutomation(context.Background(), sess) {
		t.Fatal("已有同质规则不应建议")
	}
}

// 非巡检入口 / 非成功终态 → 不建议。
func TestSuggestSkipsNonPatrolOrUnsuccessful(t *testing.T) {
	f := suggestFixture(t)
	for _, sess := range []*model.Session{
		patrolSession("failed", ""),
		{SessionID: "s2", Entry: "incident", Status: "succeeded", Host: "localhost", Title: "x"},
		{SessionID: "s3", Entry: "query", Status: "succeeded", Host: "localhost", Title: "y"},
	} {
		if f.MaybeSuggestAutomation(context.Background(), sess) {
			t.Fatalf("不应建议: entry=%s status=%s", sess.Entry, sess.Status)
		}
	}
	if n := suggestedCount(t, f.db, ""); n != 0 {
		t.Fatal("不应有任何建议事件")
	}
}

// 建议草稿的输入取第一条 user_input 原文（而非 Title 截断）。
func TestSuggestDraftUsesOriginalInput(t *testing.T) {
	f := suggestFixture(t)
	sess := patrolSession("succeeded", "host-01")
	full := "执行例行巡检：负载、磁盘、内存、安全日志全量核查并输出结论"
	seedUserInput(t, f.db, sess.SessionID, full)
	f.MaybeSuggestAutomation(context.Background(), sess)
	evs, err := repo.ListEventsByType(context.Background(), f.db, sess.SessionID, eventbus.EventAutomationSuggested, 1)
	if err != nil || len(evs) != 1 {
		t.Fatalf("建议事件缺失: %v %d", err, len(evs))
	}
	var draft struct {
		Input string `json:"input"`
		Host  string `json:"host"`
		Entry string `json:"entry"`
	}
	if err := jsonUnmarshalCheck(evs[0].Payload, &draft); err != nil {
		t.Fatal(err)
	}
	if draft.Input != full || draft.Host != "host-01" || draft.Entry != "patrol" {
		t.Fatalf("草稿字段不符: %+v", draft)
	}
}

func jsonUnmarshalCheck(raw json.RawMessage, v any) error { return json.Unmarshal(raw, v) }

// ─── FR-12 终态推送 ───

type outcomeRecorder struct {
	calls []string // "sessionID|status|reason|needsReview"
}

// 自动化触发会话 failed → 推送；succeeded/cancelled → 静默；手工会话 failed → 静默。
func TestNotifySessionOutcomeMatrix(t *testing.T) {
	f := suggestFixture(t)
	rec := &outcomeRecorder{}
	f.SetOutcomeHook(func(a *model.Automation, sessionID, status, reason string, needsReview bool) error {
		rec.calls = append(rec.calls, sessionID+"|"+status+"|"+reason)
		return nil
	})
	// 一条自动化 + 它触发的一拍（run created → 会话）
	if err := f.db.Create(&model.Automation{ID: "auto-1", Title: "巡检定时", Enabled: true, Status: "active",
		TriggerType: "cron", CronExpr: "0 9 * * *", Entry: "patrol", Input: "x"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := f.db.Create(&model.AutomationRun{AutomationID: "auto-1", FireTS: 100, Status: "created", SessionID: "sess-auto-failed"}).Error; err != nil {
		t.Fatal(err)
	}
	// 失败路径的 payload 不带 status（scheduler 实际形态）：应回读会话行取权威终态
	if err := f.db.Create(&model.Session{SessionID: "sess-auto-failed", Status: "failed", Entry: "patrol"}).Error; err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		sessionID string
		payload   map[string]any
		want      bool
		note      string
	}{
		{"sess-auto-failed", map[string]any{"error": "审批超时未批准，会话按失败收敛（deny by default）"}, true, "payload 缺 status 应回读会话行"},
		{"sess-auto-failed", map[string]any{"status": "failed", "error": "LLM 超时"}, true, "自动化会话 failed 应推送"},
		{"sess-auto-failed", map[string]any{"status": "timed_out"}, true, "自动化会话 timed_out 应推送"},
		{"sess-auto-failed", map[string]any{"status": "succeeded", "needs_review": true}, true, "needs_review 应推送"},
		{"sess-auto-failed", map[string]any{"status": "succeeded"}, false, "成功不打扰"},
		{"sess-auto-failed", map[string]any{"status": "cancelled"}, false, "用户取消静默"},
		{"sess-manual", map[string]any{"status": "failed"}, false, "手工会话失败不推送（无 run 关联）"},
	}
	for _, tc := range cases {
		before := len(rec.calls)
		f.NotifySessionOutcome(context.Background(), tc.sessionID, tc.payload)
		got := len(rec.calls) > before
		if got != tc.want {
			t.Errorf("%s: 期望 %v 实际 %v", tc.note, tc.want, got)
		}
	}
	// 推送内容：失败原因透传（第 1 条=payload 缺 status 回读路径，第 2 条=带 status）
	if len(rec.calls) < 2 || rec.calls[0] != "sess-auto-failed|failed|审批超时未批准，会话按失败收敛（deny by default）" || rec.calls[1] != "sess-auto-failed|failed|LLM 超时" {
		t.Fatalf("推送内容不符: %+v", rec.calls)
	}
}
