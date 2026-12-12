package service

// 团队域 + 会话/凭证作用域单测（批次九十四，G2b）：团队 CRUD/成员/删除断联守卫；
// 会话 canView 团队分支/列表过滤/SetSessionTeam 守卫；凭证三档 List 过滤。
// 红线回归面：匿名与 isolation 关形态零漂移（无团队数据时全数退回既有语义）。

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/credentials"
	"git.enjoye.top/enjoydream/bianque/internal/service/credential"
	identity "git.enjoye.top/enjoydream/bianque/internal/service/identity"
	session "git.enjoye.top/enjoydream/bianque/internal/service/session"
	"github.com/glebarez/sqlite"
	"github.com/oekit/gormx/tenant"
	"gorm.io/gorm"

	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/servicetest"
	"github.com/yi-nology/goagent-kernel/eventbus"
)

func TestTeamLifecycle(t *testing.T) {
	db := servicetest.OpenIsoDB(t)
	if err := db.AutoMigrate(&model.Team{}, &model.TeamMember{}, &model.User{}, &model.Session{}); err != nil {
		t.Fatal(err)
	}
	svc := NewTeamSvc(db)
	ctx := context.Background()
	for _, u := range []string{"alice", "bob"} {
		if err := servicetest.CreateLocalUser(ctx, db, u); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := svc.Create(ctx, "team-a", "平台组", "boss"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Create(ctx, "team-a", "x", "boss"); err == nil {
		t.Fatal("slug 重复应拒")
	}
	if _, err := svc.Create(ctx, "Bad_Slug", "", "boss"); err == nil {
		t.Fatal("非法 slug 应拒")
	}
	if err := svc.AddMember(ctx, "team-a", "alice", model.TeamRoleMember); err != nil {
		t.Fatal(err)
	}
	if err := svc.AddMember(ctx, "team-a", "ghost", model.TeamRoleMember); err == nil {
		t.Fatal("不存在账号应拒")
	}
	if err := svc.AddMember(ctx, "team-a", "alice", model.TeamRoleMember); err == nil {
		t.Fatal("重复加应拒")
	}
	if !svc.IsMember(ctx, "team-a", "alice") || svc.IsMember(ctx, "team-a", "bob") {
		t.Fatal("成员判定错")
	}
	// 非空团队拒删；移除成员后可删
	if err := svc.Delete(ctx, "team-a"); err == nil {
		t.Fatal("非空团队应拒删")
	}
	if err := svc.RemoveMember(ctx, "team-a", "alice"); err != nil {
		t.Fatal(err)
	}
	if err := svc.Delete(ctx, "team-a"); err != nil {
		t.Fatalf("清空后应可删: %v", err)
	}
	if _, err := svc.Get(ctx, "team-a"); err == nil {
		t.Fatal("删除后应 404")
	}
}

func TestSessionTeamScope(t *testing.T) {
	db := servicetest.OpenIsoDB(t)
	if err := db.AutoMigrate(&model.Team{}, &model.TeamMember{}, &model.User{}); err != nil {
		t.Fatal(err)
	}
	teams := NewTeamSvc(db)
	sessions := newIsoSvcOn(t, db, true, nil)
	sessions.SetTeams(teams)
	ctx := context.Background()
	for _, u := range []string{"alice", "bob", "carol"} {
		if err := servicetest.CreateLocalUser(ctx, db, u); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := teams.Create(ctx, "team-a", "平台组", "boss"); err != nil {
		t.Fatal(err)
	}
	_ = teams.AddMember(ctx, "team-a", "alice", model.TeamRoleMember)
	_ = teams.AddMember(ctx, "team-a", "bob", model.TeamRoleMember)

	// alice 建会话挂团队（属主+成员 ✓）
	sess, err := sessions.Create(ctx, "incident", "排查", "h1", "", "", "", "", "alice", vAlice)
	if err != nil {
		t.Fatal(err)
	}
	if err := sessions.SetSessionTeam(ctx, sess.SessionID, "team-a", vAlice); err != nil {
		t.Fatalf("属主挂团队应通过: %v", err)
	}
	// 可见性：同队 bob 可见（读），队外 carol 不可见，admin 恒可见
	vCarol := identity.Viewer{Identity: "carol", Role: bianqueauth.RoleUser, IP: "1.1.1.3"}
	if ok, _ := sessions.CanView(ctx, sess.SessionID, vBob); !ok {
		t.Fatal("同队成员应可见")
	}
	if ok, _ := sessions.CanView(ctx, sess.SessionID, vCarol); ok {
		t.Fatal("队外成员不可见")
	}
	if ok, _ := sessions.CanView(ctx, sess.SessionID, vAdmin); !ok {
		t.Fatal("admin 恒可见")
	}
	// 驾驶面放开（团队共驾一期）：同队 bob 可共驾（CanDrive），破坏面/归属面
	// 仍限属主/admin（CanManage：摘团队/删除/分享管理不放）——共驾≠拆船。
	if ok, _ := sessions.CanDrive(ctx, sess.SessionID, vBob); !ok {
		t.Fatal("同队成员应可共驾（CanDrive）")
	}
	if ok, _ := sessions.CanManage(ctx, sess.SessionID, vBob); ok {
		t.Fatal("破坏面仍限属主/admin（CanManage 不放开）")
	}
	if ok, _ := sessions.CanDrive(ctx, sess.SessionID, vCarol); ok {
		t.Fatal("队外成员不可共驾")
	}
	if ok, _ := sessions.CanDrive(ctx, sess.SessionID, vAnon); ok {
		t.Fatal("匿名不可共驾（分享/匿名仍只读）")
	}
	// 非 admin 挂不存在/非所属团队拒
	if err := sessions.SetSessionTeam(ctx, sess.SessionID, "nope", vAlice); err == nil {
		t.Fatal("不存在团队应拒")
	}
	if err := sessions.SetSessionTeam(ctx, sess.SessionID, "team-a", vBob); err == nil {
		t.Fatal("bob 对该会话非属主（同队仅豁免读），挂团队应拒")
	}
	// 列表过滤：alice（成员+属主）见 1 条；carol 0 条；关 isolation=全量
	if ls, _ := sessions.ListSummaries(ctx, 10, vAlice); len(ls) != 1 {
		t.Fatalf("属主列表应 1 条，得 %d", len(ls))
	}
	if ls, _ := sessions.ListSummaries(ctx, 10, vCarol); len(ls) != 0 {
		t.Fatalf("队外列表应 0 条，得 %d", len(ls))
	}
	if ls, _ := sessions.ListSummaries(ctx, 10, vAdmin); len(ls) != 1 {
		t.Fatalf("admin 列表应 1 条，得 %d", len(ls))
	}
	sessions.SetIsolation(false)
	if ls, _ := sessions.ListSummaries(ctx, 10, vCarol); len(ls) != 1 {
		t.Fatalf("isolation 关=全量（旧语义），得 %d", len(ls))
	}
	// 匿名零漂移：无团队命中的匿名 viewer 不可见团会话（既有归属语义不因团队面松动）
	sessions.SetIsolation(true)
	if ok, _ := sessions.CanView(ctx, sess.SessionID, vAnon); ok {
		t.Fatal("匿名不应因团队面可见")
	}
}

func TestCredentialScopeFilter(t *testing.T) {
	svc, db, _ := newCredSvc(t)
	if err := db.AutoMigrate(&model.Team{}, &model.TeamMember{}, &model.User{}); err != nil {
		t.Fatal(err)
	}
	teams := NewTeamSvc(db)
	svc.SetTeams(teams)
	ctx := context.Background()
	operator := "boss"
	for _, u := range []string{"alice", "bob", operator} {
		if err := servicetest.CreateLocalUser(ctx, db, u); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := teams.Create(ctx, "team-a", "平台组", "boss"); err != nil {
		t.Fatal(err)
	}
	if err := teams.AddMember(ctx, "team-a", "alice", model.TeamRoleMember); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ name, scope, team string }{
		{"cred-global", "global", ""},
		{"cred-team", "team", "team-a"},
		{"cred-user", "user", ""},
	} {
		if _, err := svc.Create(ctx, "ssh", c.name,
			map[string]string{"address": "10.0.0.9", "username": "ops"}, nil,
			operator, c.scope, c.team, adminViewerOf()); err != nil {
			t.Fatalf("%s 创建失败: %v", c.name, err)
		}
	}
	// admin 全量
	if rows, _ := svc.List(ctx, vAdmin); len(rows) != 3 {
		t.Fatalf("admin 应 3 条，得 %d", len(rows))
	}
	// alice（team-a 成员）：global + team 档；user 档是 boss 的 → 2 条
	alice := identity.Viewer{Identity: "alice", Role: bianqueauth.RoleUser, IP: "1.1.1.1"}
	rows, _ := svc.List(ctx, alice)
	if len(rows) != 2 || !strings.Contains(rows[0].Name+rows[1].Name, "cred-team") {
		t.Fatalf("alice 应 2 条（global+team），得 %d", len(rows))
	}
	// bob（无团队）：仅 global
	if rows, _ := svc.List(ctx, vBob); len(rows) != 1 {
		t.Fatalf("bob 应 1 条（global），得 %d", len(rows))
	}
	// 匿名：仅 global
	if rows, _ := svc.List(ctx, vAnon); len(rows) != 1 {
		t.Fatalf("匿名应 1 条（global），得 %d", len(rows))
	}
	// team 档校验：不存在团队拒
	if _, err := svc.Create(ctx, "ssh", "cred-bad", map[string]string{"address": "10.0.0.9", "username": "ops"}, nil, operator, "team", "nope", adminViewerOf()); err == nil {
		t.Fatal("scope=team 指向不存在团队应拒")
	}
	// 作用域迁移：user → global（admin）
	if _, err := svc.UpdateScope(ctx, "cred-user", "global", "", operator, adminViewerOf()); err != nil {
		t.Fatal(err)
	}
	if rows, _ := svc.List(ctx, vBob); len(rows) != 2 {
		t.Fatalf("迁移后 bob 应 2 条，得 %d", len(rows))
	}
}

// TestTeamOwnerRole 团队长角色（批次一百一十四）：owner 判定双源（角色行 ∪ 建团者
// 兜底）、owner 行与创建者不可移除、角色入队。
func TestTeamOwnerRole(t *testing.T) {
	db := servicetest.OpenIsoDB(t)
	if err := db.AutoMigrate(&model.Team{}, &model.TeamMember{}, &model.User{}); err != nil {
		t.Fatal(err)
	}
	svc := NewTeamSvc(db)
	ctx := context.Background()
	for _, u := range []string{"boss2", "carol2", "dave2"} {
		if err := servicetest.CreateLocalUser(ctx, db, u); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := svc.Create(ctx, "team-o", "拥有者组", "boss2"); err != nil {
		t.Fatal(err)
	}
	// 建团者兜底（无成员行也判 owner）
	if !svc.IsOwner(ctx, "team-o", "boss2") {
		t.Fatal("建团者应判 owner")
	}
	if svc.IsOwner(ctx, "team-o", "carol2") {
		t.Fatal("普通成员不应判 owner")
	}
	// 角色入队 + owner 判定
	if err := svc.AddMember(ctx, "team-o", "carol2", model.TeamRoleMember); err != nil {
		t.Fatal(err)
	}
	if err := repo.AddTeamMemberRole(ctx, db, "team-o", "dave2", "owner", "manual"); err != nil {
		t.Fatal(err)
	}
	if !svc.IsOwner(ctx, "team-o", "dave2") {
		t.Fatal("owner 角色行应判 owner")
	}
	owners := svc.Owners(ctx, "team-o")
	if len(owners) != 2 { // CreatedBy(boss2) ∪ dave2
		t.Fatalf("owners 应为建团者+owner 行两条: %v", owners)
	}
	// owner 行不可移除；创建者不可移除（即便无行）
	if err := svc.RemoveMember(ctx, "team-o", "dave2"); err == nil {
		t.Fatal("owner 行不可移除")
	}
	if err := svc.RemoveMember(ctx, "team-o", "boss2"); err == nil {
		t.Fatal("创建者不可移除")
	}
	if err := svc.RemoveMember(ctx, "team-o", "carol2"); err != nil {
		t.Fatalf("普通成员应可移除: %v", err)
	}
}

// TestSyncUserGroups OIDC groups→team 同步（批次一百一十七）：映射入队/前缀过滤/
// 自动建团/只增不删（手工授予与成员不受影响）/未配置零行为。
func TestSyncUserGroups(t *testing.T) {
	db := servicetest.OpenIsoDB(t)
	if err := db.AutoMigrate(&model.Team{}, &model.TeamMember{}, &model.User{}); err != nil {
		t.Fatal(err)
	}
	svc := NewTeamSvc(db)
	ctx := context.Background()
	for _, u := range []string{"oidc-u1", "oidc-u2"} {
		if err := servicetest.CreateLocalUser(ctx, db, u); err != nil {
			t.Fatal(err)
		}
	}
	// 未配置=零行为
	svc.SyncUserGroups(ctx, "oidc-u1", []string{"sre"})
	if svc.IsMember(ctx, "sre", "oidc-u1") {
		t.Fatal("未配置同步不应入队")
	}
	// 配置开 + 自动建团 + 前缀过滤
	svc.SyncConfigure(true, "team-", true, false)
	svc.SyncUserGroups(ctx, "oidc-u1", []string{"team-sre", "misc", "team-dev ops"})
	if !svc.IsMember(ctx, "team-sre", "oidc-u1") {
		t.Fatal("team-sre 应自动建并入队")
	}
	if !svc.IsMember(ctx, "team-dev-ops", "oidc-u1") {
		t.Fatal("空格 group 应 slug 化入队（team-dev-ops）")
	}
	if svc.IsMember(ctx, "misc", "oidc-u1") || svc.IsMember(ctx, "misc", "oidc-u2") {
		t.Fatal("前缀外 group 不采纳")
	}
	// 二次登录幂等（只增不删、不重复报错）
	svc.SyncUserGroups(ctx, "oidc-u1", []string{"team-sre"})
	// 手工加另一成员不受同步影响
	if err := svc.AddMember(ctx, "team-sre", "oidc-u2", model.TeamRoleMember); err != nil {
		t.Fatal(err)
	}
	svc.SyncUserGroups(ctx, "oidc-u1", []string{"team-sre"})
	if !svc.IsMember(ctx, "team-sre", "oidc-u2") {
		t.Fatal("手工成员不应被同步移除")
	}
	// auto_create 关：未知团队不入队
	svc.SyncConfigure(true, "", false, false)
	svc.SyncUserGroups(ctx, "oidc-u2", []string{"unknown-crew"})
	if svc.IsMember(ctx, "unknown-crew", "oidc-u2") {
		t.Fatal("auto_create 关不应自动建团")
	}
}

// TestTransferOwnership 所有权转让（批次一百一十九）：非 owner 拒/转让后锚点随迁/
// owner 行重排/旧主人降 member 保持可见。
func TestTransferOwnership(t *testing.T) {
	db := servicetest.OpenIsoDB(t)
	if err := db.AutoMigrate(&model.Team{}, &model.TeamMember{}, &model.User{}, &model.Session{}); err != nil {
		t.Fatal(err)
	}
	svc := NewTeamSvc(db)
	ctx := context.Background()
	for _, u := range []string{"tboss", "tnew"} {
		if err := servicetest.CreateLocalUser(ctx, db, u); err != nil {
			t.Fatal(err)
		}
	}
	admin := identity.Viewer{Identity: "tboss", Role: bianqueauth.RoleAdmin}
	_ = admin
	if _, err := svc.Create(ctx, "team-tr", "转让组", "tboss"); err != nil {
		t.Fatal(err)
	}
	if err := svc.AddMember(ctx, "team-tr", "tnew", model.TeamRoleMember); err != nil {
		t.Fatal(err)
	}
	// 非 owner 非 admin 拒（tnew 以 user 角色发起）
	if err := svc.TransferOwnership(ctx, "team-tr", "tboss", identity.Viewer{Identity: "tnew", Role: bianqueauth.RoleUser}); err == nil {
		t.Fatal("非 owner 应拒")
	}
	// 转让给非成员：拒
	if err := svc.TransferOwnership(ctx, "team-tr", "ghost-x", identity.Viewer{Identity: "tboss", Role: bianqueauth.RoleAdmin}); err == nil {
		t.Fatal("非成员应拒")
	}
	// 正常转让（owner=建团者兜底）
	if err := svc.TransferOwnership(ctx, "team-tr", "tnew", identity.Viewer{Identity: "tboss", Role: bianqueauth.RoleAdmin}); err != nil {
		t.Fatalf("转让: %v", err)
	}
	row, _ := repo.GetTeam(ctx, db, "team-tr")
	if row.CreatedBy != "tnew" {
		t.Fatalf("锚点应随迁: %s", row.CreatedBy)
	}
	if !svc.IsOwner(ctx, "team-tr", "tnew") || svc.IsOwner(ctx, "team-tr", "tboss") {
		t.Fatal("owner 应切换")
	}
	// 旧主人降 member 但仍在队（可见性连续）
	if !svc.IsMember(ctx, "team-tr", "tboss") {
		t.Fatal("旧主人应保留成员身份")
	}
	// 新主人可再转让（回转验证 owner 权完整）
	if err := svc.TransferOwnership(ctx, "team-tr", "tboss", identity.Viewer{Identity: "tnew", Role: bianqueauth.RoleUser}); err != nil {
		t.Fatalf("新主人应可转让: %v", err)
	}
	if svc.IsOwner(ctx, "team-tr", "tnew") {
		t.Fatal("回转后 tnew 应失 owner")
	}
}

// TestTeamSessionQuota 团队每日挂团配额（批次一百二十）：admin 不限/成员达上限 429/
// 摘团不计数。
func TestTeamSessionQuota(t *testing.T) {
	db := servicetest.OpenIsoDB(t)
	if err := db.AutoMigrate(&model.Team{}, &model.TeamMember{}, &model.User{}, &model.Session{}); err != nil {
		t.Fatal(err)
	}
	svc := session.NewSessionSvc(db, scheduler.New(scheduler.Deps{DB: db, Bus: eventbus.New()}), nil)
	svc.SetTeams(NewTeamSvc(db))
	svc.SetTeamSessionQuota(2)
	teams := NewTeamSvc(db)
	ctx := context.Background()
	if _, err := teams.Create(ctx, "team-q", "配额组", "qb"); err != nil {
		t.Fatal(err)
	}
	for _, u := range []string{"qb", "qm"} {
		if err := servicetest.CreateLocalUser(ctx, db, u); err != nil {
			t.Fatal(err)
		}
	}
	if err := teams.AddMember(ctx, "team-q", "qm", model.TeamRoleMember); err != nil {
		t.Fatal(err)
	}
	admin := identity.Viewer{Identity: "qb", Role: bianqueauth.RoleAdmin}
	member := identity.Viewer{Identity: "qm", Role: bianqueauth.RoleUser}
	mk := func() string {
		sess, err := svc.Create(ctx, "query", "配额探针", "", "", "", "", "", "qm", identity.Viewer{})
		if err != nil {
			t.Fatal(err)
		}
		return sess.SessionID
	}
	if err := svc.SetSessionTeam(ctx, mk(), "team-q", admin); err != nil {
		t.Fatalf("admin 挂团应不限: %v", err)
	}
	if err := svc.SetSessionTeam(ctx, mk(), "team-q", admin); err != nil {
		t.Fatal(err)
	}
	// 成员第 3 挂：429
	if err := svc.SetSessionTeam(ctx, mk(), "team-q", member); err == nil {
		t.Fatal("成员第 3 挂应 429")
	} else if !strings.Contains(err.Error(), "上限") {
		t.Fatalf("应报上限: %v", err)
	}
	// 摘团不计 Richtung：摘后再挂仍 429（当日计数只增）
	if err := svc.SetSessionTeam(ctx, mk(), "", admin); err != nil {
		t.Fatal(err)
	}
	_ = mk()
	if err := svc.SetSessionTeam(ctx, mk(), "team-q", member); err == nil {
		t.Fatal("摘团不应返还额度")
	}
}

// TestCredentialUsageAllowed 执行面作用域闸判定单源（批次二百四十一）：global 恒放行
// （存量实例零感知）；team 档须会话挂同队（未挂团/异队/机器未落团均拒）；user 档须
// 会话创建者本人（机器会话 creator 是机器身份，非属主拒）。
func TestCredentialUsageAllowed(t *testing.T) {
	cases := []struct {
		name                         string
		scope, credTeam, credCreator string
		sessionTeam, sessionCreator  string
		want                         bool
	}{
		{"global 恒放行", "global", "", "", "", "", true},
		{"存量空 scope 同 global", "", "", "", "", "", true},
		{"team 同队会话放行", "team", "ops", "boss", "ops", "alice", true},
		{"team 异队拒", "team", "ops", "boss", "net", "alice", false},
		{"team 未挂团拒", "team", "ops", "boss", "", "alice", false},
		{"user 属主会话放行", "user", "", "alice", "", "alice", true},
		{"user 他人会话拒", "user", "", "alice", "ops", "bob", false},
		{"user 机器会话拒", "user", "", "alice", "", "automation:3", false},
	}
	for _, c := range cases {
		if got := CredentialUsageAllowed(c.scope, c.credTeam, c.credCreator, c.sessionTeam, c.sessionCreator); got != c.want {
			t.Fatalf("%s: got %v want %v", c.name, got, c.want)
		}
	}
}

// TestCredentialScopeTeamWriteGate 写面下放的服务层第二道防御（批次二百四十一）：
// 本队成员可建 team 档；异队/无团队身份拒（handler 分档守卫漏改时兜底）；user 档
// 登录用户自建属主=操作者。
func TestCredentialScopeTeamWriteGate(t *testing.T) {
	svc, db, _ := newCredSvc(t)
	if err := db.AutoMigrate(&model.Team{}, &model.TeamMember{}, &model.User{}); err != nil {
		t.Fatal(err)
	}
	teams := NewTeamSvc(db)
	svc.SetTeams(teams)
	ctx := context.Background()
	for _, u := range []string{"boss", "alice", "bob"} {
		if err := servicetest.CreateLocalUser(ctx, db, u); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := teams.Create(ctx, "team-a", "平台组", "boss"); err != nil {
		t.Fatal(err)
	}
	if err := teams.AddMember(ctx, "team-a", "alice", model.TeamRoleMember); err != nil {
		t.Fatal(err)
	}
	member := identity.Viewer{Identity: "alice", Role: bianqueauth.RoleUser, IP: "1.1.1.1"}
	outsider := identity.Viewer{Identity: "bob", Role: bianqueauth.RoleUser, IP: "1.1.1.2"}
	fields := map[string]string{"address": "10.0.0.9", "username": "ops"}

	if _, err := svc.Create(ctx, "ssh", "cred-m1", fields, nil, "alice", "team", "team-a", member); err != nil {
		t.Fatalf("本队成员建 team 档应放行: %v", err)
	}
	if _, err := svc.Create(ctx, "ssh", "cred-m2", fields, nil, "bob", "team", "team-a", outsider); err == nil {
		t.Fatal("异队身份建 team 档应拒")
	}
	if _, err := svc.Create(ctx, "ssh", "cred-m3", fields, nil, "alice", "user", "", member); err != nil {
		t.Fatalf("登录用户建 user 档应放行: %v", err)
	}
	if row, err := svc.Create(ctx, "ssh", "cred-m4", fields, nil, "alice", "user", "", member); err != nil || row.Creator != "alice" {
		t.Fatalf("user 档属主应为操作者: %v %v", row, err)
	}
	// 测试授权：成员可测本队档；bob 不可
	if err := svc.TestAllowed(ctx, "cred-m1", member); err != nil {
		t.Fatalf("本队成员测 team 档应放行: %v", err)
	}
	if err := svc.TestAllowed(ctx, "cred-m1", outsider); err == nil {
		t.Fatal("异队身份测 team 档应拒")
	}
	if err := svc.TestAllowed(ctx, "cred-m3", member); err != nil {
		t.Fatalf("属主测 user 档应放行: %v", err)
	}
}

// TestTeamInstructionUpdate 团队人设更新语义（批次二百四十三）：name 空保留现名
// （支持人设单独更新）；instruction nil=不变更、空串=清除、非空=落库。
func TestTeamInstructionUpdate(t *testing.T) {
	db := servicetest.OpenIsoDB(t)
	if err := db.AutoMigrate(&model.Team{}, &model.TeamMember{}, &model.User{}); err != nil {
		t.Fatal(err)
	}
	teams := NewTeamSvc(db)
	ctx := context.Background()
	if _, err := teams.Create(ctx, "team-i", "人设组", "boss"); err != nil {
		t.Fatal(err)
	}
	empty := ""
	set := "面向 SRE 值班；产线操作先给回滚方案。"
	if _, err := teams.Update(ctx, "team-i", "", &set); err != nil {
		t.Fatal(err)
	}
	if got, _ := teams.Get(ctx, "team-i"); got.Instruction != set || got.Name != "人设组" {
		t.Fatalf("人设应落库且名称保留: %+v", got)
	}
	if _, err := teams.Update(ctx, "team-i", "新名", nil); err != nil {
		t.Fatal(err)
	}
	if got, _ := teams.Get(ctx, "team-i"); got.Instruction != set || got.Name != "新名" {
		t.Fatalf("instruction nil 不应变更: %+v", got)
	}
	if _, err := teams.Update(ctx, "team-i", "", &empty); err != nil {
		t.Fatal(err)
	}
	if got, _ := teams.Get(ctx, "team-i"); got.Instruction != "" {
		t.Fatalf("空串应清除人设: %+v", got)
	}
}

// TestTeamMemberRoleAdmin 角色细化（批次二百四十五）：SetMemberRole 词表闸/owner 行
// 保护/幂等；IsTeamAdmin 判定；AddTeamMemberRole source 落列。
func TestTeamMemberRoleAdmin(t *testing.T) {
	db := servicetest.OpenIsoDB(t)
	if err := db.AutoMigrate(&model.Team{}, &model.TeamMember{}, &model.User{}); err != nil {
		t.Fatal(err)
	}
	teams := NewTeamSvc(db)
	ctx := context.Background()
	if _, err := teams.Create(ctx, "team-r", "角色组", "boss"); err != nil {
		t.Fatal(err)
	}
	for _, u := range []string{"alice", "bob"} {
		if err := servicetest.CreateLocalUser(ctx, db, u); err != nil {
			t.Fatal(err)
		}
		if err := teams.AddMember(ctx, "team-r", u, model.TeamRoleMember); err != nil {
			t.Fatal(err)
		}
	}
	if err := teams.SetMemberRole(ctx, "team-r", "alice", model.TeamRoleAdmin); err != nil {
		t.Fatalf("member→admin 应放行: %v", err)
	}
	if !teams.IsTeamAdmin(ctx, "team-r", "alice") {
		t.Fatal("alice 应为团队管理员")
	}
	if err := teams.SetMemberRole(ctx, "team-r", "bob", "owner"); err == nil {
		t.Fatal("owner 词表应拒（走转让通道）")
	}
	if err := teams.SetMemberRole(ctx, "team-r", "boss", model.TeamRoleMember); err == nil {
		t.Fatal("owner 行拒改")
	}
	if err := teams.SetMemberRole(ctx, "team-r", "alice", model.TeamRoleAdmin); err != nil {
		t.Fatalf("同角色幂等应静默: %v", err)
	}
	if err := teams.SetMemberRole(ctx, "team-r", "ghost", model.TeamRoleMember); err == nil {
		t.Fatal("非成员应 404 语义拒")
	}
	if err := teams.SetMemberRole(ctx, "team-r", "alice", model.TeamRoleMember); err != nil {
		t.Fatalf("admin→member 回退应放行: %v", err)
	}
	if role, err := repo.MemberRole(ctx, db, "team-r", "alice"); err != nil || role != model.TeamRoleMember {
		t.Fatalf("回退应落库: %v %v", role, err)
	}
}

// TestOIDCTeamSyncPrune 双向回收（批次二百四十五）：prune 开启时 oidc 来源成员按登录
// groups 差集移除；manual 来源与 owner 行恒豁免；prune 缺省关=只增不删（存量语义）。
func TestOIDCTeamSyncPrune(t *testing.T) {
	db := servicetest.OpenIsoDB(t)
	if err := db.AutoMigrate(&model.Team{}, &model.TeamMember{}, &model.User{}); err != nil {
		t.Fatal(err)
	}
	teams := NewTeamSvc(db)
	ctx := context.Background()
	for _, u := range []string{"carol"} {
		if err := servicetest.CreateLocalUser(ctx, db, u); err != nil {
			t.Fatal(err)
		}
	}
	teams.SyncConfigure(true, "", true, false)
	teams.SyncUserGroups(ctx, "carol", []string{"ops-a", "ops-b"})
	if !teams.IsMember(ctx, "ops-a", "carol") || !teams.IsMember(ctx, "ops-b", "carol") {
		t.Fatal("同步入队应落两队")
	}
	// 手工行 + owner 行豁免样本
	if err := teams.AddMember(ctx, "ops-a", "carol", model.TeamRoleMember); err == nil {
		t.Fatal("重复入队应冲突拒")
	}
	teams.SyncUserGroups(ctx, "carol", []string{"ops-a"}) // prune 关：离队行保留
	if !teams.IsMember(ctx, "ops-b", "carol") {
		t.Fatal("prune 关（缺省）只增不删")
	}
	teams.SyncConfigure(true, "", true, true)
	teams.SyncUserGroups(ctx, "carol", []string{"ops-a"}) // prune 开：ops-b 回收
	if teams.IsMember(ctx, "ops-b", "carol") {
		t.Fatal("prune 开应回收离队 oidc 行")
	}
	if !teams.IsMember(ctx, "ops-a", "carol") {
		t.Fatal("在队行不应误删")
	}
}

// TestCreatorMemberRowLifecycle 创建者成员行收口（批次二百四十六，生产实弹边角）：
// AddMember 对创建者前置拒绝（不再产生死行）；历史死行（fixture 直插）RemoveMember
// 可移——团队从此可清空可删；owner 行仍不可移。
func TestCreatorMemberRowLifecycle(t *testing.T) {
	db := servicetest.OpenIsoDB(t)
	if err := db.AutoMigrate(&model.Team{}, &model.TeamMember{}, &model.User{}); err != nil {
		t.Fatal(err)
	}
	teams := NewTeamSvc(db)
	ctx := context.Background()
	for _, u := range []string{"boss", "alice"} {
		if err := servicetest.CreateLocalUser(ctx, db, u); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := teams.Create(ctx, "team-c", "收口组", "boss"); err != nil {
		t.Fatal(err)
	}
	// 前置拒绝：创建者不可入队
	if err := teams.AddMember(ctx, "team-c", "boss", model.TeamRoleMember); err == nil {
		t.Fatal("创建者入队应前置拒绝")
	}
	// 历史死行（旧语义产物，fixture 直插模拟）：可移
	if err := repo.AddTeamMemberRole(ctx, db, "team-c", "boss", model.TeamRoleMember, model.TeamMemberSourceManual); err != nil {
		t.Fatal(err)
	}
	if err := teams.RemoveMember(ctx, "team-c", "boss"); err != nil {
		t.Fatalf("创建者普通成员死行应可移: %v", err)
	}
	// owner 行仍不可移
	if err := repo.AddTeamMemberRole(ctx, db, "team-c", "boss", model.TeamRoleOwner, model.TeamMemberSourceManual); err != nil {
		t.Fatal(err)
	}
	if err := teams.RemoveMember(ctx, "team-c", "boss"); err == nil {
		t.Fatal("创建者 owner 行不可移")
	}
	if err := teams.RemoveMember(ctx, "team-c", "boss"); err == nil {
		t.Fatal("owner 行二次移除仍应拒")
	}
	// 清理链：删 owner 行走转让外的直删不允许——直插行用 repo 清，验证空队可删
	if err := db.Where(&model.TeamMember{TeamSlug: "team-c"}).Delete(&model.TeamMember{}).Error; err != nil {
		t.Fatal(err)
	}
	if err := teams.Delete(ctx, "team-c"); err != nil {
		t.Fatalf("空队应可删: %v", err)
	}
}

// TestMySlugsUnion 我的团队候选并集（批次二百四十七）：建团者不入成员表——自建队
// 须出现在 MySlugs（KB 建档/凭证团队选择/用量切片候选面单源）。
func TestMySlugsUnion(t *testing.T) {
	db := servicetest.OpenIsoDB(t)
	if err := db.AutoMigrate(&model.Team{}, &model.TeamMember{}, &model.User{}); err != nil {
		t.Fatal(err)
	}
	teams := NewTeamSvc(db)
	ctx := context.Background()
	for _, u := range []string{"founder", "alice"} {
		if err := servicetest.CreateLocalUser(ctx, db, u); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := teams.Create(ctx, "team-owned", "自建队", "founder"); err != nil {
		t.Fatal(err)
	}
	if err := teams.AddMember(ctx, "team-owned", "alice", model.TeamRoleMember); err != nil {
		t.Fatal(err)
	}
	owned := teams.MySlugs(ctx, "founder")
	if len(owned) != 1 || owned[0] != "team-owned" {
		t.Fatalf("建团者应见自建队: %v", owned)
	}
	member := teams.MySlugs(ctx, "alice")
	if len(member) != 1 || member[0] != "team-owned" {
		t.Fatalf("成员应见所在队: %v", member)
	}
	// 去重：建团者同时入成员行不双计
	if err := teams.AddMember(ctx, "team-owned", "founder", model.TeamRoleMember); err == nil {
		t.Fatal("创建者入队应前置拒绝（246）")
	}
}

// TestCredentialTeamScopeOwnerWrite 凭证团队档写面 owner 口径（批次二百四十七）：
// 建团者不入成员表但 IsOwner——与 KB 团队档写面同口径可建本队凭证。
func TestCredentialTeamScopeOwnerWrite(t *testing.T) {
	svc, db, _ := newCredSvc(t)
	if err := db.AutoMigrate(&model.Team{}, &model.TeamMember{}, &model.User{}); err != nil {
		t.Fatal(err)
	}
	teams := NewTeamSvc(db)
	svc.SetTeams(teams)
	ctx := context.Background()
	for _, u := range []string{"founder2"} {
		if err := servicetest.CreateLocalUser(ctx, db, u); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := teams.Create(ctx, "team-f2", "自建凭证队", "founder2"); err != nil {
		t.Fatal(err)
	}
	founder := identity.Viewer{Identity: "founder2", Role: bianqueauth.RoleUser, IP: "1.1.1.3"}
	row, err := svc.Create(ctx, "ssh", "cred-f2", map[string]string{"address": "10.0.0.9", "username": "ops"}, nil, "founder2", "team", "team-f2", founder)
	if err != nil {
		t.Fatalf("建团者（非成员行）建本队凭证应放行: %v", err)
	}
	if row.TeamID != "team-f2" {
		t.Fatalf("team 归属应落: %+v", row)
	}
}

// TestTeamAddMemberRole 入队即定档（批次二百四十九）：member 缺省/admin 直插/
// owner 词表拒/非法词表拒。
func TestTeamAddMemberRole(t *testing.T) {
	db := servicetest.OpenIsoDB(t)
	if err := db.AutoMigrate(&model.Team{}, &model.TeamMember{}, &model.User{}); err != nil {
		t.Fatal(err)
	}
	teams := NewTeamSvc(db)
	ctx := context.Background()
	for _, u := range []string{"boss", "alice", "bob"} {
		if err := servicetest.CreateLocalUser(ctx, db, u); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := teams.Create(ctx, "team-ar", "定档组", "boss"); err != nil {
		t.Fatal(err)
	}
	if err := teams.AddMember(ctx, "team-ar", "alice", ""); err != nil {
		t.Fatalf("空 role 应缺省 member: %v", err)
	}
	if role, _ := repo.MemberRole(ctx, db, "team-ar", "alice"); role != model.TeamRoleMember {
		t.Fatalf("缺省应 member: %v", role)
	}
	if err := teams.AddMember(ctx, "team-ar", "bob", model.TeamRoleAdmin); err != nil {
		t.Fatalf("admin 直插应放行: %v", err)
	}
	if role, _ := repo.MemberRole(ctx, db, "team-ar", "bob"); role != model.TeamRoleAdmin {
		t.Fatalf("admin 应落库: %v", role)
	}
	if err := teams.AddMember(ctx, "team-ar", "boss", model.TeamRoleAdmin); err == nil {
		t.Fatal("创建者入队仍应前置拒绝（246）")
	}
	if err := teams.AddMember(ctx, "team-ar", "carol", model.TeamRoleOwner); err == nil {
		t.Fatal("owner 词表应拒（走转让）")
	}
}

// TestUserListForPicker 用户名册（批次二百四十九）：停用账号不回、按用户名序。
func TestUserListForPicker(t *testing.T) {
	db := servicetest.OpenIsoDB(t)
	if err := db.AutoMigrate(&model.User{}); err != nil {
		t.Fatal(err)
	}
	svc := NewUserSvc(db, 0)
	ctx := context.Background()
	disabled := time.Now()
	for _, u := range []model.User{
		{Username: "zoe", Role: "user"},
		{Username: "alice", Role: "admin"},
		{Username: "gone", Role: "user", DisabledAt: &disabled},
	} {
		if err := db.Create(&u).Error; err != nil {
			t.Fatal(err)
		}
	}
	rows, err := svc.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].Username != "alice" || rows[1].Username != "zoe" {
		t.Fatalf("应 2 条按序且停用不回: %+v", rows)
	}
}

func adminViewerOf() identity.Viewer {
	return identity.Viewer{Identity: "tester", Role: bianqueauth.RoleAdmin}
}

func newIsoSvcOn(t *testing.T, db *gorm.DB, isolation bool, quota func(identity.Viewer) error) *session.SessionSvc {
	t.Helper()
	s := session.NewSessionSvc(db, scheduler.New(scheduler.Deps{DB: db, Bus: eventbus.New()}), nil)
	s.SetIsolation(isolation)
	if quota != nil {
		s.SetQuotaGate(quota)
	}
	return s
}

// vAlice 测试用 alice 视角（与 session 包的同名夹具同源：alice 是 team-a 成员）。
var vAlice = identity.Viewer{Identity: "alice", Role: bianqueauth.RoleUser, IP: "1.1.1.1"}

var vBob = identity.Viewer{Identity: "bob", Role: bianqueauth.RoleUser, IP: "2.2.2.2"}

var vAdmin = identity.Viewer{Identity: "boss", Role: bianqueauth.RoleAdmin}
var vAnon = identity.Viewer{Identity: "anon:c1", Role: bianqueauth.RoleAnonymous, IP: "2.2.2.2"}

func newCredSvc(t *testing.T) (*credential.CredentialSvc, *gorm.DB, *eventbus.Bus) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "t.db")))
	if err != nil {
		t.Fatalf("sqlite: %v", err)
	}
	if err := db.AutoMigrate(&model.Credential{}, &model.Event{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	reg, errs := credentials.NewRegistry()
	if len(errs) != 0 {
		t.Fatalf("registry: %v", errs)
	}
	key, err := credentials.LoadMasterKey(strings.Repeat("ab", 32), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	bus := eventbus.New()
	store := credentials.NewStore(db, key, reg)
	return credential.NewCredentialSvc(db, bus, reg, store, key, nil), db, bus
}

// TestTeamShareByIDUnderCreatorScope（2026-12-12 43 实弹回归钉）：挂真实 creator
// 谓词（EnableCreatorScope=run.go 服务装配面同款）+ 按身份 scoped ctx——同队成员的
// by-ID 读写不得被谓词拦成 404 / 静默 0 行。此前本文件夹具不挂谓词 ⇒ 假绿：43 实弹
// 列表（ListSummaries 豁免）可见、详情却 404「不存在」，共驾形同虚设。
// 会话域入口统一 WithoutScope 逃生（internal/service/session 包注）由本测试钉住；
// 队外 404 由守卫判定承担（MarkRead 断言防枚举口径，批735）。
func TestTeamShareByIDUnderCreatorScope(t *testing.T) {
	db := servicetest.OpenIsoDB(t)
	if err := db.AutoMigrate(&model.Team{}, &model.TeamMember{}, &model.User{}); err != nil {
		t.Fatal(err)
	}
	repo.EnableCreatorScope(db)
	teams := NewTeamSvc(db)
	sessions := newIsoSvcOn(t, db, true, nil)
	sessions.SetTeams(teams)
	base := context.Background()
	for _, u := range []string{"alice", "bob", "carol"} {
		if err := servicetest.CreateLocalUser(base, db, u); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := teams.Create(base, "team-t", "平台组", "boss"); err != nil {
		t.Fatal(err)
	}
	_ = teams.AddMember(base, "team-t", "alice", model.TeamRoleMember)
	_ = teams.AddMember(base, "team-t", "bob", model.TeamRoleMember)

	// alice（scoped）建会话并挂团队
	aliceCtx := tenant.NewContext(base, "alice")
	sess, err := sessions.Create(aliceCtx, "incident", "排查", "h1", "", "", "", "", "alice", vAlice)
	if err != nil {
		t.Fatalf("建会话: %v", err)
	}
	if err := sessions.SetSessionTeam(aliceCtx, sess.SessionID, "team-t", vAlice); err != nil {
		t.Fatalf("挂团队: %v", err)
	}

	// 同队 bob（scoped=生产谓词形态）：by-ID 读 + 驾驶面写全通
	bobCtx := tenant.NewContext(base, "bob")
	if ok, err := sessions.CanView(bobCtx, sess.SessionID, vBob); err != nil || !ok {
		t.Fatalf("同队 by-ID 应可见（谓词不得拦守卫面）: ok=%v err=%v", ok, err)
	}
	if got, _, err := sessions.Get(bobCtx, sess.SessionID); err != nil || got == nil {
		t.Fatalf("同队详情应可读: err=%v", err)
	}
	if _, err := sessions.Rename(bobCtx, sess.SessionID, "同队改名"); err != nil {
		t.Fatalf("同队驾驶面写应通过（谓词不得静默 0 行）: %v", err)
	}

	// 队外 carol（scoped）：守卫判定不可见；MarkRead 落防枚举 404（批735 口径）
	vCarol := identity.Viewer{Identity: "carol", Role: bianqueauth.RoleUser, IP: "1.1.1.3"}
	carolCtx := tenant.NewContext(base, "carol")
	if ok, err := sessions.CanView(carolCtx, sess.SessionID, vCarol); err != nil || ok {
		t.Fatalf("队外应不可见: ok=%v err=%v", ok, err)
	}
	if err := sessions.MarkRead(carolCtx, sess.SessionID, vCarol); err == nil || !repo.IsNotFound(err) {
		t.Fatalf("队外 MarkRead 应防枚举 404: err=%v", err)
	}
}
