// ticket_source_svc_test.go — 工单双向取单单测（批次一百零二）：CRUD 纪律、取单
// 闭环三腿（水位 JQL 拼装/链路去重/终态回写）、凭证解密目标、停用源跳过。
// 批次一百零四叠加团队作用域：成员建管本队源、读过滤、取单产出会话随入口落团。
// netguard 回环拒语义不放开：搜索与回写均走缝注入（SetSearchFn/SetPostFn）。
package ticket

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"github.com/yi-nology/agent-harness/eventbus"

	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/credentials"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/identity"
	servicetest "git.enjoye.top/enjoydream/bianque/internal/service/servicetest"
	"git.enjoye.top/enjoydream/bianque/internal/service/session"
)

func newTicketSourceSvc(t *testing.T) (*TicketSourceSvc, *session.SessionSvc, *credentials.Store, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&model.Session{}, &model.SessionInput{}, &model.SessionTarget{},
		&model.Event{}, &model.Credential{}, &model.TicketSource{}, &model.TicketLink{},
		&model.Team{}, &model.TeamMember{}, &model.User{}); err != nil {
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
	sessions := session.NewSessionSvc(db, scheduler.New(contract.Deps{DB: db, Bus: eventbus.New()}), nil)
	svc := NewTicketSourceSvc(db, sessions, store)
	svc.SetTeams(identity.NewTeamSvc(db))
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

// adminViewerOf 测试特权视图（批次一百零四前这些路径由 string operator 表达 admin）。
func adminViewerOf() identity.Viewer {
	return identity.Viewer{Identity: "tester", Role: bianqueauth.RoleAdmin}
}

func TestTicketSourceCRUD(t *testing.T) {
	svc, _, store, _ := newTicketSourceSvc(t)
	mustJiraCred(t, store)
	ctx := context.Background()
	admin := identity.Viewer{Identity: "tester", Role: bianqueauth.RoleAdmin}

	in := TicketSourceInput{Slug: "ops-jira", CredentialRef: "jr1", JQL: `project=OPS AND type=Bug`}
	row, err := svc.Create(ctx, in, admin)
	if err != nil || row.Slug != "ops-jira" || !row.Enabled {
		t.Fatalf("create: row=%+v err=%v", row, err)
	}
	// 缺省值：entry=query、间隔 300
	if row.Entry != "query" || row.PollIntervalSec != 300 {
		t.Fatalf("缺省值错: %+v", row)
	}
	// slug 唯一
	if _, err := svc.Create(ctx, in, admin); err == nil {
		t.Fatal("重名应拒")
	}
	// slug 界限
	if _, err := svc.Create(ctx, TicketSourceInput{Slug: "x", CredentialRef: "jr1"}, admin); err == nil {
		t.Fatal("过短 slug 应拒")
	}
	// 凭证深校验：不存在/类型不符
	if _, err := svc.Create(ctx, TicketSourceInput{Slug: "no-cred", CredentialRef: "ghost"}, admin); err == nil {
		t.Fatal("凭证不存在应拒")
	}
	if _, err := store.Create(ctx, "ssh", "host1", map[string]string{"address": "h", "username": "u"}, nil, "", "", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Create(ctx, TicketSourceInput{Slug: "bad-type", CredentialRef: "host1"}, admin); err == nil {
		t.Fatal("非 jira 类型凭证应拒")
	}
	// 启停
	if err := svc.UpdateEnabled(ctx, "ops-jira", false, admin); err != nil {
		t.Fatal(err)
	}
	rows, _ := svc.List(ctx, admin)
	if len(rows) != 1 || rows[0].Enabled {
		t.Fatalf("启停未落库: %+v", rows)
	}
	// 更新可变字段
	up, err := svc.Update(ctx, "ops-jira", TicketSourceInput{Slug: "ops-jira", CredentialRef: "jr1",
		JQL: `project=OPS AND type=Incident`, Project: "OPS", PollIntervalSec: 120}, admin)
	if err != nil || up.JQL != `project=OPS AND type=Incident` || up.PollIntervalSec != 120 || up.Project != "OPS" {
		t.Fatalf("update: %+v err=%v", up, err)
	}
	// 删除（链路行保留由 e2e 验证；此处验源行消失）
	ok, err := svc.Delete(ctx, "ops-jira", admin)
	if err != nil || !ok {
		t.Fatalf("delete: ok=%v err=%v", ok, err)
	}
	if err := svc.UpdateEnabled(ctx, "ops-jira", true, admin); err == nil {
		t.Fatal("删后启停应 404")
	}
}

// TestTicketSourceTeamScope 团队作用域（批次一百零四）：成员建本队源/全局仅 admin/
// 读过滤/取单产出会话随入口落团。
func TestTicketSourceTeamScope(t *testing.T) {
	svc, _, store, db := newTicketSourceSvc(t)
	mustJiraCred(t, store)
	ctx := context.Background()
	admin := identity.Viewer{Identity: "boss", Role: bianqueauth.RoleAdmin}
	alice := identity.Viewer{Identity: "alice", Role: bianqueauth.RoleUser}
	teams := identity.NewTeamSvc(db)
	if _, err := teams.Create(ctx, "sre", "SRE", "boss"); err != nil {
		t.Fatal(err)
	}
	if err := servicetest.CreateLocalUser(ctx, db, "alice"); err != nil {
		t.Fatal(err)
	}
	if err := teams.AddMember(ctx, "sre", "alice", model.TeamRoleMember); err != nil {
		t.Fatal(err)
	}
	// 成员建全局源：拒
	if _, err := svc.Create(ctx, TicketSourceInput{Slug: "g-src", CredentialRef: "jr1"}, alice); err == nil {
		t.Fatal("成员建全局源应拒")
	}
	// 成员挂他队：拒
	if _, err := svc.Create(ctx, TicketSourceInput{Slug: "x-src", CredentialRef: "jr1", TeamID: "dev"}, alice); err == nil {
		t.Fatal("成员挂他队应拒")
	}
	// 成员建本队源：过；admin 建全局源对照
	if _, err := svc.Create(ctx, TicketSourceInput{Slug: "sre-src", CredentialRef: "jr1", TeamID: "sre"}, alice); err != nil {
		t.Fatalf("成员建本队源: %v", err)
	}
	if _, err := svc.Create(ctx, TicketSourceInput{Slug: "glb-src", CredentialRef: "jr1"}, admin); err != nil {
		t.Fatalf("admin 建全局源: %v", err)
	}
	// 读过滤：admin 全量；成员=全局+本队
	got, err := svc.List(ctx, alice)
	if err != nil || len(got) != 2 {
		t.Fatalf("成员应见全局+本队两源: %+v %v", got, err)
	}
	got, _ = svc.List(ctx, admin)
	if len(got) != 2 {
		t.Fatalf("admin 应见两源: %+v", got)
	}
	// 成员改他队（全局）源：拒
	if _, err := svc.Update(ctx, "glb-src", TicketSourceInput{Slug: "glb-src", CredentialRef: "jr1"}, alice); err == nil {
		t.Fatal("成员改全局源应拒")
	}
	// 取单产出会话随入口落团
	svc.SetSearchFn(func(context.Context, TicketTarget, string, int) ([]JiraIssue, error) {
		return []JiraIssue{{Key: "SRE-1", Summary: "节点 NotReady", Status: "Open"}}, nil
	})
	if err := svc.PollSources(ctx); err != nil {
		t.Fatal(err)
	}
	var sess model.Session
	if err := db.Where("creator = ?", "ticket:sre-src").First(&sess).Error; err != nil {
		t.Fatalf("取单会话未建: %v", err)
	}
	if sess.TeamID != "sre" {
		t.Fatalf("取单会话应落团队 sre: %+v", sess.TeamID)
	}
	var glb model.Session
	if err := db.Where("creator = ?", "ticket:glb-src").First(&glb).Error; err != nil {
		t.Fatal(err)
	}
	if glb.TeamID != "" {
		t.Fatalf("全局源产出会话不挂团: %+v", glb.TeamID)
	}
}

func TestTicketPollClosedLoop(t *testing.T) {
	svc, _, store, db := newTicketSourceSvc(t)
	mustJiraCred(t, store)
	ctx := context.Background()

	if _, err := svc.Create(ctx, TicketSourceInput{Slug: "ops-jira", CredentialRef: "jr1",
		JQL: `project=OPS AND type=Bug`, PollIntervalSec: 300}, adminViewerOf()); err != nil {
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
	if _, err := svc.Create(ctx, TicketSourceInput{Slug: "off-src", CredentialRef: "jr1", Enabled: &dis}, adminViewerOf()); err != nil {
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
	if _, err := svc.Create(ctx, TicketSourceInput{Slug: "boom-src", CredentialRef: "jr1"}, adminViewerOf()); err != nil {
		t.Fatal(err)
	}
	svc.SetSearchFn(func(context.Context, TicketTarget, string, int) ([]JiraIssue, error) {
		return []JiraIssue{{Key: "OPS-9", Summary: strings.Repeat("长", session.MaxInputLen+10), Status: "Open"}}, nil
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
		JQL: "project=OPS", PollIntervalSec: 60}, adminViewerOf()); err != nil {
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
