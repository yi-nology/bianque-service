package automation

// 手工会话终态报告卡（闭环第一公里，2026-09-19）：反查不到 automation 的会话此前终态
// 完全静默（notifyOutcome 标记防重扫）——现走 manualOutcome 缝。推/静默语义：
// failed/timed_out/succeeded 推（succeeded 与自动化侧「成功静默」有意不同）；
// cancelled 静默；needs_review 读会话行持久化标记；outcome_notified_at 幂等。

import (
	"context"
	"strings"
	"testing"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"github.com/oekit/gormx/tenant"
)

func TestManualSessionOutcomePush(t *testing.T) {
	f := NewAutoFixture(t)
	ctx := context.Background()
	if err := f.db.AutoMigrate(&model.CaseStep{}); err != nil {
		t.Fatal(err)
	}
	type card struct {
		id, title, entry, status, reason string
		review                           bool
	}
	var cards []card
	f.svc.SetManualOutcomeHook(func(sessionID, title, entry, status, reason string, needsReview bool) error {
		cards = append(cards, card{sessionID, title, entry, status, reason, needsReview})
		return nil
	})

	seed := func(id, status string, review bool) {
		t.Helper()
		if err := f.db.Create(&model.Session{SessionID: id, Status: status,
			Title: "内存告警排查", Entry: "incident", NeedsReview: review, Host: "h"}).Error; err != nil {
			t.Fatal(err)
		}
	}
	seed("m-fail", "failed", false)
	seed("m-ok", "succeeded", false)
	seed("m-cancel", "cancelled", false)
	seed("m-review", "succeeded", true)

	push := func(id, status string) {
		t.Helper()
		f.svc.NotifySessionOutcome(ctx, id, map[string]any{"status": status})
	}
	push("m-fail", "failed")
	push("m-ok", "succeeded")
	push("m-cancel", "cancelled")
	push("m-review", "succeeded")

	if len(cards) != 3 {
		t.Fatalf("手工会话应推 3 张卡（cancelled 静默）: %+v", cards)
	}
	byID := map[string]card{}
	for _, c := range cards {
		byID[c.id] = c
	}
	if c := byID["m-fail"]; c.status != "failed" || c.entry != "incident" || c.title != "内存告警排查" {
		t.Fatalf("failed 卡字段错: %+v", c)
	}
	if c := byID["m-ok"]; c.review || !strings.Contains(c.reason, "正常收敛") {
		t.Fatalf("succeeded 卡错: %+v", c)
	}
	if c := byID["m-review"]; !c.review || !strings.Contains(c.reason, "需人工复核") {
		t.Fatalf("needs_review 未上卡: %+v", c)
	}

	// 幂等锚点在扫描兜底侧（实时路径按设计允许重复事件重推一次）：首推已标记
	// outcome_notified_at，sweep 不得对同一会话再出卡。
	if n := f.svc.SweepUnnotifiedOutcomes(ctx, time.Now()); n != 0 {
		t.Fatalf("已标记会话不应被 sweep 重推（处理数 %d）", n)
	}
	if len(cards) != 3 {
		t.Fatalf("sweep 不应增推: %+v", cards)
	}
}

// 自动化会话不受手工卡影响：有 run 关联仍走 outcomeHook（成功无复核静默语义不变）。
func TestManualHookDoesNotShadowAutomation(t *testing.T) {
	f := NewAutoFixture(t)
	ctx := context.Background()
	var autoPushed, manualPushed int
	f.svc.SetOutcomeHook(func(a *model.Automation, sessionID, status, reason string, needsReview bool) error {
		autoPushed++
		return nil
	})
	f.svc.SetManualOutcomeHook(func(sessionID, title, entry, status, reason string, needsReview bool) error {
		manualPushed++
		return nil
	})

	a := &model.Automation{ID: "auto-manual-shadow", Enabled: true, Status: "active",
		TriggerType: "cron", CronExpr: "0 9 * * *"}
	if err := f.db.Create(a).Error; err != nil {
		t.Fatal(err)
	}
	sess := &model.Session{SessionID: "sess-auto-shadow", Status: "failed", Host: "h"}
	if err := f.db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}
	if err := f.db.Create(&model.AutomationRun{AutomationID: a.ID,
		FireTS: time.Now().Unix(), Status: "created", SessionID: sess.SessionID}).Error; err != nil {
		t.Fatal(err)
	}

	f.svc.NotifySessionOutcome(ctx, sess.SessionID, map[string]any{"status": "failed"})
	if autoPushed != 1 || manualPushed != 0 {
		t.Fatalf("自动化会话应走 outcomeHook（auto=%d manual=%d）", autoPushed, manualPushed)
	}
}

// 跨租户实时终态（2026-12-05 深测）：实时入口由后台总线订阅调用，ctx 无身份。
// creator 强制谓词把裸 ctx 归一成 default 桶，admin 手工会话行读不到 ⇒ 终态卡
// 实时路径恒 record not found（扫描兜底因显式 WithoutScope 能补，但 FR-11 定时化
// 建议同读不到）。入口语义=跨用户治理面，必须显式逃生。
func TestManualSessionOutcomeCrossTenantRealtime(t *testing.T) {
	f := NewAutoFixture(t)
	repo.EnableCreatorScope(f.db)
	ctx := context.Background()

	var gotTitle string
	f.svc.SetManualOutcomeHook(func(_, title, _, _, _ string, _ bool) error {
		gotTitle = title
		return nil
	})
	// 行归属 admin（生产手工会话的 creator=JWT sub），而实时入口 ctx 无租户声明。
	if err := f.db.WithContext(tenant.NewContext(ctx, "admin")).Create(&model.Session{
		SessionID: "m-tenant", Status: "failed", Title: "告警排查", Entry: "incident", Host: "h", Creator: "admin",
	}).Error; err != nil {
		t.Fatal(err)
	}
	f.svc.NotifySessionOutcome(ctx, "m-tenant", map[string]any{"status": "failed"})
	if gotTitle != "告警排查" {
		t.Fatalf("跨归属实时终态卡未送达（title=%q）：入口 ctx 未脱租户谓词", gotTitle)
	}
}
