package automation

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// FR-11/12 通知扫描兜底：实时入口建在有损总线上（丢帧即静默漏推），扫描对「已终态但
// 未标记」的会话补推，幂等锚点 bq_session.outcome_notified_at。
func TestSweepUnnotifiedOutcomes(t *testing.T) {
	f := NewAutoFixture(t)
	ctx := context.Background()
	if err := f.db.AutoMigrate(&model.CaseStep{}); err != nil {
		t.Fatal(err)
	}
	var pushed []string
	f.svc.SetOutcomeHook(func(a *model.Automation, sessionID, status, reason string, needsReview bool) error {
		pushed = append(pushed, sessionID+"|"+status+"|"+reason)
		return nil
	})

	a := &model.Automation{ID: "auto-n1", Enabled: true, Status: "active",
		TriggerType: "cron", CronExpr: "0 9 * * *"}
	if err := f.db.Create(a).Error; err != nil {
		t.Fatal(err)
	}
	linkSeq := 0
	link := func(sessionID string) {
		linkSeq++
		if err := f.db.Create(&model.AutomationRun{AutomationID: a.ID,
			FireTS: time.Now().Add(time.Duration(linkSeq) * time.Minute).Unix(),
			Status: "created", SessionID: sessionID}).Error; err != nil {
			t.Fatal(err)
		}
	}

	// 场景1：自动化会话 failed 且从未走过实时路径（总线丢帧形态）→ 扫描补推。
	sessFail := &model.Session{SessionID: "sess-sweep-fail", Status: "failed", Host: "h"}
	if err := f.db.Create(sessFail).Error; err != nil {
		t.Fatal(err)
	}
	link(sessFail.SessionID)
	// 场景2：succeeded 但存在 failed 环节 → needs_review 推送（reason 带失败环节名）。
	sessReview := &model.Session{SessionID: "sess-sweep-review", Status: "succeeded", Host: "h"}
	if err := f.db.Create(sessReview).Error; err != nil {
		t.Fatal(err)
	}
	link(sessReview.SessionID)
	if err := f.db.Create(&model.CaseStep{SessionID: sessReview.SessionID,
		AgentSlug: "memory", Status: "failed"}).Error; err != nil {
		t.Fatal(err)
	}
	// 场景3：手工会话 failed（无 run 关联）→ 静默但标记，不得重扫。
	sessManual := &model.Session{SessionID: "sess-sweep-manual", Status: "failed", Host: "h"}
	if err := f.db.Create(sessManual).Error; err != nil {
		t.Fatal(err)
	}

	if n := f.svc.SweepUnnotifiedOutcomes(ctx, time.Now()); n != 3 {
		t.Fatalf("应处理 3 条终态会话, got %d", n)
	}
	if len(pushed) != 2 {
		t.Fatalf("应恰好推送 2 条（手工会话静默）: %v", pushed)
	}
	joined := strings.Join(pushed, "\n")
	if !strings.Contains(joined, "sess-sweep-fail|failed|") {
		t.Fatalf("failed 会话应被补推: %v", pushed)
	}
	if !strings.Contains(joined, "sess-sweep-review|succeeded|") ||
		!strings.Contains(joined, "失败环节：memory") {
		t.Fatalf("needs_review 推送应带失败环节名: %v", pushed)
	}
	// 标记落库：第二轮扫描不再重推。
	if n := f.svc.SweepUnnotifiedOutcomes(ctx, time.Now()); n != 0 {
		t.Fatalf("标记后不得重推, got %d", n)
	}
	if len(pushed) != 2 {
		t.Fatalf("第二轮不得新增推送: %v", pushed)
	}
}

// 实时路径判定完成即标记（含按设计静默的分支），扫描兜底不得对已推会话重推。
func TestNotifyOutcomeMarksProcessed(t *testing.T) {
	f := NewAutoFixture(t)
	ctx := context.Background()
	var pushes int
	f.svc.SetOutcomeHook(func(a *model.Automation, sessionID, status, reason string, needsReview bool) error {
		pushes++
		return nil
	})
	a := &model.Automation{ID: "auto-n2", Enabled: true, Status: "active",
		TriggerType: "cron", CronExpr: "0 9 * * *"}
	if err := f.db.Create(a).Error; err != nil {
		t.Fatal(err)
	}
	sess := &model.Session{SessionID: "sess-live", Status: "failed", Host: "h"}
	if err := f.db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}
	if err := f.db.Create(&model.AutomationRun{AutomationID: a.ID,
		FireTS: time.Now().Unix(), Status: "created", SessionID: sess.SessionID}).Error; err != nil {
		t.Fatal(err)
	}
	// 实时推送一次。
	f.svc.NotifySessionOutcome(ctx, sess.SessionID, map[string]any{"status": "failed", "error": "boom"})
	if pushes != 1 {
		t.Fatalf("应推送一次, got %d", pushes)
	}
	// 已标记 → 扫描兜底不重推。
	if n := f.svc.SweepUnnotifiedOutcomes(ctx, time.Now()); n != 0 {
		t.Fatalf("已标记会话不得被兜底重推, got %d", n)
	}
	if pushes != 1 {
		t.Fatalf("兜底不得重推, got %d", pushes)
	}
}

// 发送失败不得落标记（批次五百三十二）：hook 返回错误即「未送达」，会话留在扫描集里等
// 下一轮——否则 webhook 抖动窗口内这张卡被标成「已处理」，补推扫帚再也看不见它。
func TestNotifyOutcomeKeepsUnmarkedOnHookFailure(t *testing.T) {
	f := NewAutoFixture(t)
	ctx := context.Background()
	var pushes int
	fail := true
	f.svc.SetOutcomeHook(func(a *model.Automation, sessionID, status, reason string, needsReview bool) error {
		pushes++
		if fail {
			return errors.New("webhook 500")
		}
		return nil
	})
	a := &model.Automation{ID: "auto-fail", Enabled: true, Status: "active",
		TriggerType: "cron", CronExpr: "0 9 * * *"}
	if err := f.db.Create(a).Error; err != nil {
		t.Fatal(err)
	}
	sess := &model.Session{SessionID: "sess-hook-fail", Status: "failed", Host: "h"}
	if err := f.db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}
	if err := f.db.Create(&model.AutomationRun{AutomationID: a.ID,
		FireTS: time.Now().Unix(), Status: "created", SessionID: sess.SessionID}).Error; err != nil {
		t.Fatal(err)
	}

	f.svc.NotifySessionOutcome(ctx, sess.SessionID, map[string]any{"status": "failed", "error": "boom"})
	if pushes != 1 {
		t.Fatalf("应尝试推送一次, got %d", pushes)
	}
	var row model.Session
	if err := f.db.Where("session_id = ?", sess.SessionID).First(&row).Error; err != nil {
		t.Fatal(err)
	}
	if row.OutcomeNotifiedAt != nil {
		t.Fatal("送达失败不得落 outcome_notified_at（否则补推永远看不到这张卡）")
	}

	// 恢复：下一轮扫描必须补推并落标记，此后幂等不再推。
	fail = false
	if n := f.svc.SweepUnnotifiedOutcomes(ctx, time.Now()); n != 1 {
		t.Fatalf("恢复后扫描应补推 1 条, got %d", n)
	}
	if pushes != 2 {
		t.Fatalf("恢复后应再推一次, got %d", pushes)
	}
	if err := f.db.Where("session_id = ?", sess.SessionID).First(&row).Error; err != nil {
		t.Fatal(err)
	}
	if row.OutcomeNotifiedAt == nil {
		t.Fatal("送达后应落 outcome_notified_at")
	}
	if n := f.svc.SweepUnnotifiedOutcomes(ctx, time.Now()); n != 0 {
		t.Fatalf("已标记后扫描应 0, got %d", n)
	}
}
