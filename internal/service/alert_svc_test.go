package service

// AlertSvc 单测（A2 告警驱动面，spec 2026-09-14-aiops-uplift-design §2）：
// token 鉴权（未配置=403/常量时间比对）、severity→entry 映射、fingerprint 幂等复用、
// 风暴合并窗口（达上限注入最新告警会话）、落库脱敏形态。

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/engine/eventbus"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler"
	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func alertFixture(t *testing.T, token string, mergeMax int) (*AlertSvc, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&model.Session{}, &model.SessionInput{}, &model.SessionTarget{}, &model.Event{}, &model.Alert{}); err != nil {
		t.Fatal(err)
	}
	sessions := NewSessionSvc(db, scheduler.New(scheduler.Deps{DB: db, Bus: eventbus.New()}), nil)
	svc := NewAlertSvc(db, sessions, eventbus.New(), token, time.Minute, mergeMax)
	return svc, db
}

func TestAlertDisabledWithoutToken(t *testing.T) {
	svc, _ := alertFixture(t, "", 10)
	if svc.Enabled() {
		t.Fatal("未配置 token 应禁用")
	}
	if _, err := svc.Webhook(context.Background(), AlertInput{Fingerprint: "fp-1"}); err == nil {
		t.Fatal("禁用态应拒绝")
	}
}

func TestAlertAuthorize(t *testing.T) {
	svc, _ := alertFixture(t, "tok-123", 10)
	if !svc.Authorize("tok-123") {
		t.Fatal("正确 token 应通过")
	}
	if svc.Authorize("tok-124") || svc.Authorize("") {
		t.Fatal("错误/空 token 应拒绝")
	}
}

func TestAlertCreateAndIdempotent(t *testing.T) {
	svc, db := alertFixture(t, "tok", 10)
	ctx := context.Background()
	in := AlertInput{Source: "alertmanager", Fingerprint: "fp-cpu", Severity: "critical",
		Title: "CPUHigh", Labels: map[string]string{"host": "web-1", "job": "node"},
		Annotations: map[string]string{"description": "cpu > 95%"}, StartsAt: "2026-09-14T10:00:00Z"}
	res, err := svc.Webhook(ctx, in)
	if err != nil || res.Deduped || res.Merged {
		t.Fatalf("首条应新建: %+v err=%v", res, err)
	}
	var sess model.Session
	db.Where("session_id=?", res.SessionID).First(&sess)
	if sess.Entry != "incident" || sess.Host != "web-1" {
		t.Fatalf("severity=critical→incident、labels.host→host 判定错: %+v", sess)
	}
	var cnt int64
	db.Model(&model.Alert{}).Where("fingerprint=?", "fp-cpu").Count(&cnt)
	if cnt != 1 {
		t.Fatalf("告警应落 1 条，得 %d", cnt)
	}
	db.Model(&model.Event{}).Where("session_id=? AND type='alert_received'", res.SessionID).Count(&cnt)
	if cnt != 1 {
		t.Fatalf("缺 alert_received 事件，得 %d", cnt)
	}
	// 重发同指纹：复用会话不重开
	res2, err := svc.Webhook(ctx, in)
	if err != nil || !res2.Deduped || res2.SessionID != res.SessionID {
		t.Fatalf("重发应幂等复用: %+v err=%v", res2, err)
	}
	db.Model(&model.Alert{}).Count(&cnt)
	if cnt != 1 {
		t.Fatalf("重发不应新增告警行，得 %d", cnt)
	}
}

func TestAlertStormMerge(t *testing.T) {
	svc, db := alertFixture(t, "tok", 3)
	ctx := context.Background()
	mk := func(i int) AlertInput {
		return AlertInput{Source: "nightingale", Fingerprint: "fp-" + string(rune('a'+i)),
			Severity: "warning", Title: "alert " + string(rune('a'+i)),
			StartsAt: time.Now().UTC().Format(time.RFC3339)}
	}
	for i := 0; i < 3; i++ {
		if _, err := svc.Webhook(ctx, mk(i)); err != nil {
			t.Fatalf("第 %d 条应新建: %v", i, err)
		}
	}
	res, err := svc.Webhook(ctx, mk(3))
	if err != nil || !res.Merged {
		t.Fatalf("第 4 条应命中合并: %+v err=%v", res, err)
	}
	// 注入目标 = 最新告警会话（第 3 条 fp-c）
	var third model.Alert
	db.Where("fingerprint=?", "fp-c").First(&third)
	if res.SessionID != third.SessionID {
		t.Fatalf("应注入最新告警会话 %s，得 %s", third.SessionID, res.SessionID)
	}
	var row model.Alert
	db.Where("fingerprint=?", "fp-d").First(&row)
	if row.Status != "merged" {
		t.Fatalf("合并告警状态应为 merged，得 %s", row.Status)
	}
}

func TestComposeAlertInputTruncates(t *testing.T) {
	in := AlertInput{Severity: "warning", Title: "t", Source: "s", Fingerprint: "f", StartsAt: "now",
		Labels: map[string]string{"host": "h", "k": "v"}, Annotations: map[string]string{"d": "x"}}
	got := composeAlertInput(in)
	if got == "" || json.Valid([]byte(got)) {
		t.Fatalf("应为纯文本形态: %q", got)
	}
}

// 敏感值脱敏必须贯穿两条落库路径（回归：redactMap 曾整表传 RedactValue——它不下探
// map[string]string，静默 no-op，bq_alert 落库未脱敏）：告警行与会话输入同标准打码。
func TestAlertRedactionPersists(t *testing.T) {
	svc, db := alertFixture(t, "tok", 10)
	ctx := context.Background()
	in := AlertInput{Source: "alertmanager", Fingerprint: "fp-sec", Severity: "critical",
		Title:       "连接检查失败 postgres://admin:s3cret@db:5432/app",
		Labels:      map[string]string{"host": "db-1", "dsn": "postgres://admin:s3cret@db:5432/app"},
		Annotations: map[string]string{"runbook": "带 api_key=sk-abc123 重试"},
		StartsAt:    "2026-09-15T10:00:00Z"}
	res, err := svc.Webhook(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	var row model.Alert
	if err := db.Where("fingerprint=?", "fp-sec").First(&row).Error; err != nil {
		t.Fatal(err)
	}
	for _, col := range []string{row.Labels, row.Annotations, row.Title} {
		if strings.Contains(col, "s3cret") || strings.Contains(col, "sk-abc123") {
			t.Fatalf("告警行未脱敏: labels=%s annotations=%s", row.Labels, row.Annotations)
		}
	}
	if !strings.Contains(row.Annotations, "****") {
		t.Fatalf("脱敏后应有打码标记: %s", row.Annotations)
	}
	if got := composeAlertInput(in); strings.Contains(got, "s3cret") || strings.Contains(got, "sk-abc123") {
		t.Fatalf("会话输入未脱敏: %s", got)
	}
	_ = res
}

// 并发同指纹重投只建一个会话（回归：幂等检查与建会话之间无预留——Alertmanager 超时/
// 5xx 重投正是并发形态，曾各建一个会话双编排双审批）。唯一索引先占坑裁定唯一 winner。
func TestAlertConcurrentDuplicate(t *testing.T) {
	svc, db := alertFixture(t, "tok", 100) // 大 mergeMax 排除合并干扰
	ctx := context.Background()
	const n = 8
	var wg sync.WaitGroup
	results := make([]*AlertWebhookResult, n)
	errs := make([]error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i], errs[i] = svc.Webhook(ctx, AlertInput{
				Source: "alertmanager", Fingerprint: "fp-race", Severity: "warning",
				Title: "并发重投", StartsAt: "2026-09-15T10:00:00Z"})
		}(i)
	}
	wg.Wait()
	sessions := map[string]bool{}
	for i := range results {
		if errs[i] != nil {
			t.Fatalf("并发投递不应报错: %v", errs[i])
		}
		if results[i].SessionID == "" {
			t.Fatalf("并发投递应返回会话: %+v", results[i])
		}
		sessions[results[i].SessionID] = true
	}
	if len(sessions) != 1 {
		t.Fatalf("同指纹并发投递应只建 1 个会话，得 %d", len(sessions))
	}
	var cnt int64
	db.Model(&model.Alert{}).Where("fingerprint=?", "fp-race").Count(&cnt)
	if cnt != 1 {
		t.Fatalf("告警应只落 1 行，得 %d", cnt)
	}
}

// severity→entry 映射对齐 spec §2（critical→incident 故障诊断链；warning→query ask-ops
// 分诊）+ critical 旁路风暴合并：warning 桶达上限后 critical 仍独立建会话——异档合并
// 会让 critical 处置语义失效。
func TestAlertSeverityEntryAndCriticalBypass(t *testing.T) {
	svc, db := alertFixture(t, "tok", 1)
	ctx := context.Background()
	warn := AlertInput{Source: "alertmanager", Fingerprint: "fp-w1", Severity: "warning",
		Title: "w", StartsAt: "2026-09-15T10:00:00Z"}
	wres, err := svc.Webhook(ctx, warn)
	if err != nil {
		t.Fatal(err)
	}
	var wsess model.Session
	db.Where("session_id=?", wres.SessionID).First(&wsess)
	if wsess.Entry != "query" {
		t.Fatalf("warning 应走 query（ask-ops 分诊）, got %q", wsess.Entry)
	}
	crit := AlertInput{Source: "alertmanager", Fingerprint: "fp-c1", Severity: "critical",
		Title: "c", StartsAt: "2026-09-15T10:01:00Z"}
	cres, err := svc.Webhook(ctx, crit)
	if err != nil || cres.Merged {
		t.Fatalf("critical 不应被合并（warning 桶已达上限）: %+v err=%v", cres, err)
	}
	var csess model.Session
	db.Where("session_id=?", cres.SessionID).First(&csess)
	if csess.Entry != "incident" {
		t.Fatalf("critical 应走 incident, got %q", csess.Entry)
	}
}
