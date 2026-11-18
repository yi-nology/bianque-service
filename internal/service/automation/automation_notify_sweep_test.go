package automation

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/service/common"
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

// ---- 批次五百三十五：通知补推的「预算 + 轮转」 ----

// 每行一次同步送达（8s 超时）×100 行 = 800s，而扫描周期是 1min；且永远从第一行重来
// 会让后面的行一条也轮不到。判据钉两件事：预算用尽即让出本轮、下轮从停下的位置继续。
//
// 注意夹具的两处刻意设计（批次五百三十三同一教训）：
//
//	① hook **恒失败** ⇒ 会话留在扫描集里，pending 集合跨轮不变（否则首轮那几条被标记后
//	   集合缩水，「恒从 0 开始」与「按游标接着转」取到的都会不同于首轮，断言分辨不出）；
//	② 全部会话都挂 automation run（否则手工会话被静默标记，等于又一次让集合缩水）。
func TestSweepOutcomesBudgetYieldsRoundAndRotates(t *testing.T) {
	f := NewAutoFixture(t)
	ctx := context.Background()
	a := &model.Automation{ID: "auto-budget", Enabled: true, Status: "active",
		TriggerType: "cron", CronExpr: "0 9 * * *"}
	if err := f.db.Create(a).Error; err != nil {
		t.Fatal(err)
	}
	var attempts []string
	f.svc.SetOutcomeHook(func(_ *model.Automation, sessionID, status, reason string, _ bool) error {
		attempts = append(attempts, sessionID)
		time.Sleep(50 * time.Millisecond) // 一行一次同步送达的代价
		return errors.New("webhook 500")
	})
	for i := 1; i <= 5; i++ {
		sid := "sess-budget-" + strconv.Itoa(i)
		if err := f.db.Create(&model.Session{SessionID: sid, Status: "failed", Host: "h"}).Error; err != nil {
			t.Fatal(err)
		}
		if err := f.db.Create(&model.AutomationRun{AutomationID: a.ID,
			FireTS: time.Now().Add(time.Duration(i) * time.Minute).Unix(),
			Status: "created", SessionID: sid}).Error; err != nil {
			t.Fatal(err)
		}
	}
	f.svc.outcomeSweep = common.NewScanRotation(60 * time.Millisecond)

	if n := f.svc.SweepUnnotifiedOutcomes(ctx, time.Now()); n < 1 || n >= 5 {
		t.Fatalf("预算应让出本轮（尝试数 1..4），got %d", n)
	}
	first := append([]string(nil), attempts...)
	// 游标前移的判据落在 Begin 的下一轮起点上（上游 ScanRotation 不暴露 Cursor）。
	if start, _ := f.svc.outcomeSweep.Begin(5, 0); start == 0 {
		t.Fatal("预算用尽后起点应前移（否则头部那几行会被永远重试、后面的行轮不到）")
	}
	if n := f.svc.SweepUnnotifiedOutcomes(ctx, time.Now()); n < 1 {
		t.Fatalf("第二轮应继续尝试，got %d", n)
	}
	second := attempts[len(first):]
	for _, sid := range first {
		if second[0] == sid {
			start, _ := f.svc.outcomeSweep.Begin(5, 0)
			t.Fatalf("第二轮应从停下的位置继续（下一起点 %d），实际重试了首轮已试过的 %s（首轮 %v）",
				start, sid, first)
		}
	}

	// 终局：多轮内必须覆盖全部 5 条（这一条才是「不饿死」的判据）。
	seen := map[string]bool{}
	for _, sid := range attempts {
		seen[sid] = true
	}
	for round := 0; round < 10 && len(seen) < 5; round++ {
		f.svc.SweepUnnotifiedOutcomes(ctx, time.Now())
		seen = map[string]bool{}
		for _, sid := range attempts {
			seen[sid] = true
		}
	}
	if len(seen) != 5 {
		t.Fatalf("轮转应在若干轮内覆盖全部 5 条，实际 %d: %v", len(seen), seen)
	}
}

// 预算常量本身也要有判据：设成 0 会让 Begin 的 deadline 立刻过期 ⇒ 扫描永远一条也不
// 处理（「配置齐即激活」的反面：看起来很勤快，其实空转），设得超过周期则等于没设。
// 周期源：background.go 的 automation-sweep = 1min。
func TestOutcomeSweepBudgetWithinPeriod(t *testing.T) {
	if outcomeSweepBudget <= 0 || outcomeSweepBudget >= time.Minute {
		t.Fatalf("补推预算必须在 (0, 1min) 内（周期 1min），got %v", outcomeSweepBudget)
	}
}

// ---- 批次五百三十七：队列未装配时「没送到」不得被记成「已通知」 ----

// 端到端把两段接起来（不是两段各自成立）：manualOutcome = notifier.SessionFinished，而该
// notifier **未装配队列**（生产降级形态），webhook 500 ⇒ dispatch 返回错误 ⇒ notifyOutcome
// **不落** outcome_notified_at；恢复后扫描必须补推并落标记。
//
// 旧实现（未装配分支 fire-and-forget + 返回 nil）会在这里先把标记落了：卡片丢失、扫帚失明——
// 这正是本批要杀的形态。计数用 atomic：httptest 的 handler 在 server goroutine 里读。
func TestNotifyOutcomeUnmarkedWhenQueueMissingAndDeliveryFails(t *testing.T) {
	f := NewAutoFixture(t)
	ctx := context.Background()
	var code int32 = http.StatusInternalServerError
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.WriteHeader(int(atomic.LoadInt32(&code)))
	}))
	defer srv.Close()
	nt := common.NewNotifier(srv.URL, "raw", "")
	nt.SkipOutboundGuard = true // httptest 是回环地址，出站守卫默认拒回环
	f.svc.SetManualOutcomeHook(func(sessionID, title, entry, status, reason string, needsReview bool) error {
		return nt.SessionFinished(sessionID, "巡检会话", entry, status, reason, needsReview)
	})

	sess := &model.Session{SessionID: "sess-q1", Status: "failed", Host: "h", Title: "磁盘告警"}
	if err := f.db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}
	f.svc.NotifySessionOutcome(ctx, sess.SessionID, map[string]any{"status": "failed", "error": "boom"})

	var row model.Session
	if err := f.db.Where("session_id = ?", sess.SessionID).First(&row).Error; err != nil {
		t.Fatal(err)
	}
	if row.OutcomeNotifiedAt != nil {
		t.Fatal("未送达不得落 outcome_notified_at（旧实现在这里静默落标记，扫帚从此看不见这张卡）")
	}

	// 恢复：下一轮扫描必须补推并落标记，此后幂等不再推。
	atomic.StoreInt32(&code, http.StatusOK)
	if n := f.svc.SweepUnnotifiedOutcomes(ctx, time.Now()); n != 1 {
		t.Fatalf("恢复后扫描应补推 1 条, got %d", n)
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

// ─── 批608 T4:run 台账 outcome 回写 ───
// 判据:automation 会话终态 → 该会话名下 outcome 空 run 行回写(succeeded/failed/needs_review);
// 幂等(二次不覆盖);手工会话(a=nil)不回写。

func TestNotifyOutcomeRecordsRunOutcome(t *testing.T) {
	f := NewAutoFixture(t)
	ctx := context.Background()
	f.svc.SetOutcomeHook(func(_ *model.Automation, _, _, _ string, _ bool) error { return nil })

	a := &model.Automation{ID: "auto-oc1", Enabled: true, Status: "active",
		TriggerType: "cron", CronExpr: "0 9 * * *"}
	if err := f.db.Create(a).Error; err != nil {
		t.Fatal(err)
	}
	sess := &model.Session{SessionID: "sess-oc1", Status: "failed"}
	if err := f.db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}
	if err := f.db.Create(&model.AutomationRun{AutomationID: a.ID,
		FireTS: time.Now().Unix(), Status: "created", SessionID: sess.SessionID}).Error; err != nil {
		t.Fatal(err)
	}

	// failed 终态 → outcome=failed。
	f.svc.NotifySessionOutcome(ctx, sess.SessionID, map[string]any{"status": "failed", "error": "boom"})
	var got model.AutomationRun
	if err := f.db.Where("automation_id = ?", a.ID).Order("id DESC").First(&got).Error; err != nil {
		t.Fatal(err)
	}
	if got.Outcome != model.AutomationRunOutcomeFailed {
		t.Fatalf("failed 终态应回写 outcome=failed: %q", got.Outcome)
	}

	// 幂等:再推一次(模拟重推),outcome 不覆盖。
	f.svc.NotifySessionOutcome(ctx, sess.SessionID, map[string]any{"status": "failed", "error": "boom2"})
	f.db.Where("automation_id = ?", a.ID).Order("id DESC").First(&got)
	if got.Outcome != model.AutomationRunOutcomeFailed {
		t.Fatalf("outcome 应幂等不覆盖: %q", got.Outcome)
	}
}

func TestNotifyOutcomeSucceededAndNeedsReview(t *testing.T) {
	f := NewAutoFixture(t)
	ctx := context.Background()
	f.svc.SetOutcomeHook(func(_ *model.Automation, _, _, _ string, _ bool) error { return nil })

	a := &model.Automation{ID: "auto-oc2", Enabled: true, Status: "active",
		TriggerType: "cron", CronExpr: "0 9 * * *"}
	if err := f.db.Create(a).Error; err != nil {
		t.Fatal(err)
	}
	// 成功无复核 → succeeded。
	s1 := &model.Session{SessionID: "sess-ok", Status: "succeeded"}
	if err := f.db.Create(s1).Error; err != nil {
		t.Fatal(err)
	}
	f.db.Create(&model.AutomationRun{AutomationID: a.ID, FireTS: time.Now().Unix(), Status: "created", SessionID: "sess-ok"})
	f.svc.NotifySessionOutcome(ctx, "sess-ok", map[string]any{"status": "succeeded"})
	// needs_review → needs_review。
	s2 := &model.Session{SessionID: "sess-nr", Status: "succeeded", NeedsReview: true}
	if err := f.db.Create(s2).Error; err != nil {
		t.Fatal(err)
	}
	f.db.Create(&model.AutomationRun{AutomationID: a.ID, FireTS: time.Now().Unix() + 1, Status: "created", SessionID: "sess-nr"})
	f.svc.NotifySessionOutcome(ctx, "sess-nr", map[string]any{"status": "succeeded", "needs_review": true})

	// needs_review 路径会读会话行/判据——断言最终态:sess-ok=succeeded,sess-nr=needs_review。
	assertOutcome := func(sessionID, want string) {
		t.Helper()
		var run model.AutomationRun
		if err := f.db.Where("session_id = ?", sessionID).First(&run).Error; err != nil {
			t.Fatal(err)
		}
		if run.Outcome != want {
			t.Fatalf("session=%s outcome=%q,期望 %q", sessionID, run.Outcome, want)
		}
	}
	assertOutcome("sess-ok", model.AutomationRunOutcomeSucceeded)
	assertOutcome("sess-nr", model.AutomationRunOutcomeNeedsReview)
}

func TestNotifyOutcomeManualSessionNoRunOutcome(t *testing.T) {
	f := NewAutoFixture(t)
	ctx := context.Background()
	f.svc.SetManualOutcomeHook(func(_, _, _, _, _ string, _ bool) error { return nil })
	// 手工会话(无 automation 行):不回写任何 run。
	sess := &model.Session{SessionID: "sess-manual", Status: "failed"}
	if err := f.db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}
	f.svc.NotifySessionOutcome(ctx, sess.SessionID, map[string]any{"status": "failed", "error": "x"})
	// 无 run 行可断言——核心判据是 NotifySessionOutcome 不 panic、手工卡路径正常(a=nil 跳过回写)。
	var cnt int64
	f.db.Model(&model.AutomationRun{}).Where("session_id = ?", "sess-manual").Count(&cnt)
	if cnt != 0 {
		t.Fatalf("手工会话不应产生 run outcome 行: %d", cnt)
	}
}
