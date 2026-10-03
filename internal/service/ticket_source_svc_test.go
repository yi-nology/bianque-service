// ticket_source_svc_test.go — 工单双向取单单测（批次一百零二）：CRUD 纪律、取单
// 闭环三腿（水位 JQL 拼装/链路去重/终态回写）、凭证解密目标、停用源跳过。
// netguard 回环拒语义不放开：搜索与回写均走缝注入（SetSearchFn/SetPostFn）。
package service

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/credentials"
	"git.enjoye.top/enjoydream/bianque/internal/engine/eventbus"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

func newTicketSourceSvc(t *testing.T) (*TicketSourceSvc, *SessionSvc, *credentials.Store, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&model.Session{}, &model.SessionInput{}, &model.SessionTarget{},
		&model.Event{}, &model.Credential{}, &model.TicketSource{}, &model.TicketLink{}); err != nil {
		t.Fatal(err)
	}
	reg, errs := credentials.NewRegistry()
	if len(errs) != 0 {
		t.Fatalf("registry: %v", errs)
	}
	key, err := credentials.LoadMasterKey(strings.Repeat("ab", 32), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	store := credentials.NewStore(db, key, reg)
	sessions := NewSessionSvc(db, scheduler.New(scheduler.Deps{DB: db, Bus: eventbus.New()}), nil)
	svc := NewTicketSourceSvc(db, sessions, store)
	return svc, sessions, store, db
}

func mustJiraCred(t *testing.T, store *credentials.Store) {
	t.Helper()
	if _, err := store.Create(context.Background(), "jira", "jr1", map[string]string{
		"base_url": "https://jira.example.com", "username": "ops@example.com",
		"api_token": "tok-1"}, nil, "", "", "tester"); err != nil {
		t.Fatalf("建 jira 凭证: %v", err)
	}
}

func TestTicketSourceCRUD(t *testing.T) {
	svc, _, store, _ := newTicketSourceSvc(t)
	mustJiraCred(t, store)
	ctx := context.Background()

	in := TicketSourceInput{Slug: "ops-jira", CredentialRef: "jr1", JQL: `project=OPS AND type=Bug`}
	row, err := svc.Create(ctx, in, "tester")
	if err != nil || row.Slug != "ops-jira" || !row.Enabled {
		t.Fatalf("create: row=%+v err=%v", row, err)
	}
	// 缺省值：entry=query、间隔 300
	if row.Entry != "query" || row.PollIntervalSec != 300 {
		t.Fatalf("缺省值错: %+v", row)
	}
	// slug 唯一
	if _, err := svc.Create(ctx, in, "tester"); err == nil {
		t.Fatal("重名应拒")
	}
	// slug 界限
	if _, err := svc.Create(ctx, TicketSourceInput{Slug: "x", CredentialRef: "jr1"}, "t"); err == nil {
		t.Fatal("过短 slug 应拒")
	}
	// 凭证深校验：不存在/类型不符
	if _, err := svc.Create(ctx, TicketSourceInput{Slug: "no-cred", CredentialRef: "ghost"}, "t"); err == nil {
		t.Fatal("凭证不存在应拒")
	}
	if _, err := store.Create(ctx, "ssh", "host1", map[string]string{"address": "h", "username": "u"}, nil, "", "", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Create(ctx, TicketSourceInput{Slug: "bad-type", CredentialRef: "host1"}, "t"); err == nil {
		t.Fatal("非 jira 类型凭证应拒")
	}
	// 启停
	if err := svc.UpdateEnabled(ctx, "ops-jira", false); err != nil {
		t.Fatal(err)
	}
	rows, _ := svc.List(ctx)
	if len(rows) != 1 || rows[0].Enabled {
		t.Fatalf("启停未落库: %+v", rows)
	}
	// 更新可变字段
	up, err := svc.Update(ctx, "ops-jira", TicketSourceInput{Slug: "ops-jira", CredentialRef: "jr1",
		JQL: `project=OPS AND type=Incident`, Project: "OPS", PollIntervalSec: 120})
	if err != nil || up.JQL != `project=OPS AND type=Incident` || up.PollIntervalSec != 120 || up.Project != "OPS" {
		t.Fatalf("update: %+v err=%v", up, err)
	}
	// 删除（链路行保留由 e2e 验证；此处验源行消失）
	ok, err := svc.Delete(ctx, "ops-jira")
	if err != nil || !ok {
		t.Fatalf("delete: ok=%v err=%v", ok, err)
	}
	if err := svc.UpdateEnabled(ctx, "ops-jira", true); err == nil {
		t.Fatal("删后启停应 404")
	}
}

func TestTicketPollClosedLoop(t *testing.T) {
	svc, _, store, db := newTicketSourceSvc(t)
	mustJiraCred(t, store)
	ctx := context.Background()

	if _, err := svc.Create(ctx, TicketSourceInput{Slug: "ops-jira", CredentialRef: "jr1",
		JQL: `project=OPS AND type=Bug`, PollIntervalSec: 300}, "tester"); err != nil {
		t.Fatal(err)
	}

	var gotJQL string
	var gotTarget TicketTarget
	svc.SetSearchFn(func(_ context.Context, tgt TicketTarget, jql string, _ int) ([]JiraIssue, error) {
		gotJQL, gotTarget = jql, tgt
		return []JiraIssue{{Key: "OPS-1", Summary: "网关 5xx 激增", Status: "Open"},
			{Key: "OPS-2", Summary: "磁盘水位 92%", Status: "Open"}}, nil
	})
	var posted []TicketPayload
	svc.SetPostFn(func(_ context.Context, _ TicketTarget, p TicketPayload) (string, error) {
		posted = append(posted, p)
		return "https://jira.example.com/browse/OPS-1#comment", nil
	})

	// ① 首轮：两工单 → 两会话+两 running 链路；JQL 带水位；目标=凭证解密形态
	if err := svc.PollSources(ctx); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(gotJQL, `project=OPS AND type=Bug`) || !strings.Contains(gotJQL, `created >= "`) {
		t.Fatalf("JQL 水位拼装错: %s", gotJQL)
	}
	if gotTarget.BaseURL != "https://jira.example.com" || gotTarget.Cred != "ops@example.com:tok-1" {
		t.Fatalf("凭证解密目标错: %+v", gotTarget)
	}
	if len(posted) != 0 {
		t.Fatalf("首轮回写不应发生: %+v", posted)
	}
	var links []model.TicketLink
	if err := db.Order("id").Find(&links).Error; err != nil || len(links) != 2 {
		t.Fatalf("链路行: n=%d err=%v", len(links), err)
	}
	if links[0].IssueKey != "OPS-1" || links[0].Status != "running" || links[0].SessionID == "" {
		t.Fatalf("链路形态错: %+v", links[0])
	}
	var nSess int64
	db.Model(&model.Session{}).Where("creator LIKE ?", "ticket:ops-jira").Count(&nSess)
	if nSess != 2 {
		t.Fatalf("取单建会话数: %d", nSess)
	}

	// ② 去重：同轮重复 poll 不重复建会话
	if err := svc.PollSources(ctx); err != nil {
		t.Fatal(err)
	}
	db.Model(&model.Session{}).Count(&nSess)
	if nSess != 2 {
		t.Fatalf("去重失败: %d", nSess)
	}

	// ③ 终态回写：OPS-1 会话置 succeeded → 下一轮评论回写 → 链路 commented
	if err := db.Model(&model.Session{}).Where("session_id = ?", links[0].SessionID).
		Updates(map[string]any{"status": model.SessionSucceeded, "final_report": "根因：连接池打满。"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := svc.PollSources(ctx); err != nil {
		t.Fatal(err)
	}
	if len(posted) != 1 || posted[0].SessionID != links[0].SessionID ||
		!strings.Contains(posted[0].Summary, "连接池打满") {
		t.Fatalf("回写载荷错: %+v", posted)
	}
	var l1 model.TicketLink
	db.Where("id = ?", links[0].ID).First(&l1)
	if l1.Status != "commented" {
		t.Fatalf("回写后状态: %s", l1.Status)
	}

	// ④ 回写失败 → 链路 failed 留痕，下轮可重试
	svc.SetPostFn(func(_ context.Context, _ TicketTarget, _ TicketPayload) (string, error) {
		return "", context.DeadlineExceeded
	})
	if err := db.Model(&model.TicketLink{}).Where("id = ?", links[0].ID).
		Update("status", "running").Error; err != nil {
		t.Fatal(err)
	}
	_ = svc.PollSources(ctx)
	db.Where("id = ?", links[0].ID).First(&l1)
	if l1.Status != "failed" || l1.Error == "" {
		t.Fatalf("回写失败留痕: %+v", l1)
	}
}

func TestTicketPollDisabledAndCreateFail(t *testing.T) {
	svc, _, store, db := newTicketSourceSvc(t)
	mustJiraCred(t, store)
	ctx := context.Background()
	dis := false
	if _, err := svc.Create(ctx, TicketSourceInput{Slug: "off-src", CredentialRef: "jr1", Enabled: &dis}, "t"); err != nil {
		t.Fatal(err)
	}
	called := false
	svc.SetSearchFn(func(context.Context, TicketTarget, string, int) ([]JiraIssue, error) {
		called = true
		return nil, nil
	})
	if err := svc.PollSources(ctx); err != nil {
		t.Fatal(err)
	}
	if called {
		t.Fatal("停用源不应参与轮询")
	}

	// 建会话失败（input 超长）→ 链路 failed 留痕不炸轮询
	if _, err := svc.Create(ctx, TicketSourceInput{Slug: "boom-src", CredentialRef: "jr1"}, "t"); err != nil {
		t.Fatal(err)
	}
	svc.SetSearchFn(func(context.Context, TicketTarget, string, int) ([]JiraIssue, error) {
		return []JiraIssue{{Key: "OPS-9", Summary: strings.Repeat("长", maxInputLen+10), Status: "Open"}}, nil
	})
	if err := svc.PollSources(ctx); err != nil {
		t.Fatal(err)
	}
	var l model.TicketLink
	if err := db.Where("source_slug = ? AND issue_key = ?", "boom-src", "OPS-9").First(&l).Error; err != nil {
		t.Fatal(err)
	}
	if l.Status != "failed" || l.SessionID != "" {
		t.Fatalf("建会话失败留痕: %+v", l)
	}
}

func TestTicketPollWatermarkFirstRun(t *testing.T) {
	svc, _, store, _ := newTicketSourceSvc(t)
	mustJiraCred(t, store)
	ctx := context.Background()
	if _, err := svc.Create(ctx, TicketSourceInput{Slug: "wm-src", CredentialRef: "jr1",
		JQL: "project=OPS", PollIntervalSec: 60}, "t"); err != nil {
		t.Fatal(err)
	}
	var gotJQL string
	svc.SetSearchFn(func(_ context.Context, _ TicketTarget, jql string, max int) ([]JiraIssue, error) {
		gotJQL = jql
		if max != 20 {
			t.Fatalf("取单上限: %d", max)
		}
		return nil, nil
	})
	before := time.Now()
	_ = svc.PollSources(ctx)
	// 首跑：LastPollAt 未记 → cutoff=now-60s，不回放历史工单风暴
	if !strings.Contains(gotJQL, `created >= "`) {
		t.Fatalf("首跑应拼水位: %s", gotJQL)
	}
	// 轮询水位已记 → 下一轮 cutoff=上次轮询时刻
	row, _ := repo.GetTicketSource(ctx, svc.db, "wm-src")
	if row.LastPollAt == nil || row.LastPollAt.Before(before) {
		t.Fatalf("轮询水位未记: %+v", row.LastPollAt)
	}
}
