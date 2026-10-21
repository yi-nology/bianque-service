// team_sync_test.go — OIDC groups→team 同步（批次一百一十七/二百四十五）与所有权转让
// （批次一百一十九）单测：slug 化规则、同步的过滤/建队/入队三态、prune 双向回收的
// 三条安全阀、转让的守卫链与角色重排。
package identity

import (
	"context"
	"strings"
	"testing"

	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/audit"
)

// TestGroupSlug group 名 → 合法 team slug 的折叠规则：非法字符折叠连字符、小写化、
// 超长截断 32、折叠后空=丢弃。
func TestGroupSlug(t *testing.T) {
	cases := []struct{ in, want string }{
		{"Dev Team", "dev-team"},
		{"OPS", "ops"},
		{"a--b", "a-b"},
		{"--x--", "x"},
		{"Team_2024", "team-2024"},
		{"", ""},
		{"   ", ""},
		{"!!!", ""},
		{"grp:dev", "grp-dev"},
	}
	for _, c := range cases {
		if got := groupSlug(c.in); got != c.want {
			t.Fatalf("groupSlug(%q) = %q, want %q", c.in, got, c.want)
		}
	}
	// 超长截断到 32（slug 上限）。
	long := strings.Repeat("a", 40)
	if got := groupSlug(long); len(got) != 32 {
		t.Fatalf("超长应截断 32, got %d", len(got))
	}
}

// TestSyncUserGroupsDisabled 同步缺省关：未配置时不建队、不入队、也不回收成员。
func TestSyncUserGroupsDisabled(t *testing.T) {
	svc, db := newTeamSvc(t)
	ctx := context.Background()
	seedTeamUsers(t, db, "alice")
	// 预置一个 oidc 来源成员行（prune 若误生效会被回收）。
	if err := repo.AddTeamMemberRole(ctx, db, "old-team", "alice", model.TeamRoleMember, model.TeamMemberSourceOidc); err != nil {
		t.Fatal(err)
	}
	svc.SyncUserGroups(ctx, "alice", []string{"dev-team"})
	if n := countTeams(t, db); n != 0 {
		t.Fatalf("未启用同步不应建队, got %d", n)
	}
	if svc.IsMember(ctx, "dev-team", "alice") {
		t.Fatal("未启用同步不应入队")
	}
	if !svc.IsMember(ctx, "old-team", "alice") {
		t.Fatal("未启用同步不应回收成员")
	}
	// 空 username / 空 groups → 零行为。
	svc.SyncUserGroups(ctx, "", []string{"dev-team"})
	svc.SyncUserGroups(ctx, "alice", nil)
	if n := countTeams(t, db); n != 0 {
		t.Fatalf("零行为后不应有队, got %d", n)
	}
}

// TestSyncUserGroupsAutoCreate 自动建队 + 入队：只增不删、来源=oidc、角色=member、
// 建团者=oidc-sync；前缀只做过滤（slug 仍含前缀）。
func TestSyncUserGroupsAutoCreate(t *testing.T) {
	svc, db := newTeamSvc(t)
	ctx := context.Background()
	seedTeamUsers(t, db, "alice")

	// 前缀过滤：只有带前缀的组入队。
	svc.SyncConfigure(true, "grp:", true, false)
	svc.SyncUserGroups(ctx, "alice", []string{"grp:dev", "other-team"})
	if !svc.IsMember(ctx, "grp-dev", "alice") {
		t.Fatalf("带前缀组应入队（slug=整组名 slug 化）: %v", svc.MySlugs(ctx, "alice"))
	}
	if svc.IsMember(ctx, "other-team", "alice") {
		t.Fatal("无前缀组应被过滤")
	}
	// 建队者=oidc-sync、队名=原始 group 名。
	tm, err := repo.GetTeam(ctx, db, "grp-dev")
	if err != nil {
		t.Fatalf("应自动建队: %v", err)
	}
	if tm.CreatedBy != "oidc-sync" {
		t.Fatalf("建团者应 oidc-sync, got %q", tm.CreatedBy)
	}
	if tm.Name != "grp:dev" {
		t.Fatalf("队名应为原始 group 名, got %q", tm.Name)
	}
	// 成员行：来源=oidc、角色=member。
	var m model.TeamMember
	if err := db.Where(&model.TeamMember{TeamSlug: "grp-dev", Username: "alice"}).First(&m).Error; err != nil {
		t.Fatal(err)
	}
	if m.Source != model.TeamMemberSourceOidc || m.Role != model.TeamRoleMember {
		t.Fatalf("成员行来源/角色不符: %+v", m)
	}
	// 幂等：重复同步不重复入队。
	svc.SyncUserGroups(ctx, "alice", []string{"grp:dev"})
	var rows int64
	db.Model(&model.TeamMember{}).Where("username = ?", "alice").Count(&rows)
	if rows != 1 {
		t.Fatalf("重复同步不应重复入队, got %d 行", rows)
	}
	// 空组名跳过。
	svc.SyncUserGroups(ctx, "alice", []string{"  "})
	if n := countTeams(t, db); n != 1 {
		t.Fatalf("空组名不应建队, got %d", n)
	}
}

// TestSyncUserGroupsNoAutoCreate autoCreate 关：队不存在则跳过（不入队）；队已存在
// 则照常入队。
func TestSyncUserGroupsNoAutoCreate(t *testing.T) {
	svc, db := newTeamSvc(t)
	ctx := context.Background()
	seedTeamUsers(t, db, "alice", "bob")
	if _, err := svc.Create(ctx, "known", "K", "alice"); err != nil {
		t.Fatal(err)
	}
	svc.SyncConfigure(true, "", false, false)
	svc.SyncUserGroups(ctx, "bob", []string{"unknown-team", "known"})
	if svc.IsMember(ctx, "unknown-team", "bob") {
		t.Fatal("autoCreate 关时未知队不入队")
	}
	if !svc.IsMember(ctx, "known", "bob") {
		t.Fatal("已存在的队应照常入队")
	}
	if n := countTeams(t, db); n != 1 {
		t.Fatalf("autoCreate 关不应建队, got %d", n)
	}
}

// TestSyncUserGroupsPrune 双向回收三条安全阀：oidc 来源且不在本次 groups 全集者被
// 回收；manual 来源永不回收；owner 角色行永不回收。
func TestSyncUserGroupsPrune(t *testing.T) {
	svc, db := newTeamSvc(t)
	ctx := context.Background()
	seedTeamUsers(t, db, "alice")
	svc.SyncConfigure(true, "", true, true)

	// 首次同步建两队。
	svc.SyncUserGroups(ctx, "alice", []string{"team-a", "team-b"})
	if !svc.IsMember(ctx, "team-a", "alice") || !svc.IsMember(ctx, "team-b", "alice") {
		t.Fatal("首次同步应入两队")
	}
	// 预置 manual 来源行与 owner 角色行（均不在本次 groups 内）。
	if err := repo.AddTeamMemberRole(ctx, db, "manual-team", "alice", model.TeamRoleMember, model.TeamMemberSourceManual); err != nil {
		t.Fatal(err)
	}
	if err := repo.AddTeamMemberRole(ctx, db, "owner-team", "alice", model.TeamRoleOwner, model.TeamMemberSourceOidc); err != nil {
		t.Fatal(err)
	}
	// 二次同步只剩 team-a → team-b 的 oidc 行被回收（空组名同步跳过）。
	svc.SyncUserGroups(ctx, "alice", []string{"team-a", "  "})
	if svc.IsMember(ctx, "team-b", "alice") {
		t.Fatal("离队的 oidc 来源成员应被回收")
	}
	if !svc.IsMember(ctx, "team-a", "alice") {
		t.Fatal("仍在 groups 内的成员应保留")
	}
	if !svc.IsMember(ctx, "manual-team", "alice") {
		t.Fatal("manual 来源成员永不回收")
	}
	if !svc.IsMember(ctx, "owner-team", "alice") {
		t.Fatal("owner 角色行永不回收")
	}
	// prune 关 → 不回收。
	svc2, db2 := newTeamSvc(t)
	seedTeamUsers(t, db2, "alice")
	svc2.SyncConfigure(true, "", true, false)
	svc2.SyncUserGroups(ctx, "alice", []string{"team-a", "team-b"})
	svc2.SyncUserGroups(ctx, "alice", []string{"team-a"})
	if !svc2.IsMember(ctx, "team-b", "alice") {
		t.Fatal("prune 关不应回收离队成员")
	}
}

// TestSyncUserGroupsInvalidSlugSkipped 同步建队时 slug 非法（如单字符组名 slug 化后
// 不足 2 位，不满足 team slug 词表）→ 建队失败即跳过该组（不中断整轮同步，也不入队）。
func TestSyncUserGroupsInvalidSlugSkipped(t *testing.T) {
	svc, db := newTeamSvc(t)
	ctx := context.Background()
	seedTeamUsers(t, db, "alice")
	svc.SyncConfigure(true, "", true, false)
	// "x" → slug "x"（1 位，非法）→ 建队被拒 → 跳过。
	svc.SyncUserGroups(ctx, "alice", []string{"x", "team-ok"})
	if n := countTeams(t, db); n != 1 {
		t.Fatalf("非法 slug 组不应建队, got %d 队", n)
	}
	if svc.IsMember(ctx, "x", "alice") {
		t.Fatal("非法 slug 组不应入队")
	}
	if !svc.IsMember(ctx, "team-ok", "alice") {
		t.Fatal("同轮中的合法组应照常入队（单组失败不阻断整轮）")
	}
}

// TestTransferOwnershipWhenNewOwnerAlreadyOwner 新主人本身已有 owner 角色行时，
// 角色重排不得把新主人降级（只有其余 owner 行降 member）。
func TestTransferOwnershipWhenNewOwnerAlreadyOwner(t *testing.T) {
	svc, db := newTeamSvc(t)
	ctx := context.Background()
	seedTeamUsers(t, db, "alice", "bob")
	adminV := Viewer{Identity: "root", Role: bianqueauth.RoleAdmin}
	if _, err := svc.Create(ctx, "alpha", "A", "alice"); err != nil {
		t.Fatal(err)
	}
	if err := svc.AddMember(ctx, "alpha", "bob", model.TeamRoleMember); err != nil {
		t.Fatal(err)
	}
	// bob 的成员行升 owner；alice 另加一条 owner 行。
	if err := repo.SetTeamMemberRole(ctx, db, "alpha", "bob", model.TeamRoleOwner); err != nil {
		t.Fatal(err)
	}
	if err := repo.AddTeamMemberRole(ctx, db, "alpha", "alice", model.TeamRoleOwner, model.TeamMemberSourceManual); err != nil {
		t.Fatal(err)
	}
	if err := svc.TransferOwnership(ctx, "alpha", "bob", adminV); err != nil {
		t.Fatalf("转让失败: %v", err)
	}
	bobRole, err := repo.MemberRole(ctx, db, "alpha", "bob")
	if err != nil || bobRole != model.TeamRoleOwner {
		t.Fatalf("新主人应保持 owner, got %q err=%v", bobRole, err)
	}
	aliceRole, err := repo.MemberRole(ctx, db, "alpha", "alice")
	if err != nil || aliceRole != model.TeamRoleMember {
		t.Fatalf("其余 owner 行应降 member, got %q err=%v", aliceRole, err)
	}
	tm, err := repo.GetTeam(ctx, db, "alpha")
	if err != nil || tm.CreatedBy != "bob" {
		t.Fatalf("建团者锚点应随迁, got %q err=%v", tm.CreatedBy, err)
	}
}

// TestTransferOwnershipGuards 转让守卫链：团队不存在 404、非 admin 非团队长 403、
// 新主人空 400、账号不存在 400、已是团队长 400、非成员 400（转让不隐式拉人）。
func TestTransferOwnershipGuards(t *testing.T) {
	svc, db := newTeamSvc(t)
	ctx := context.Background()
	seedTeamUsers(t, db, "alice", "bob", "carol")
	if _, err := svc.Create(ctx, "alpha", "A", "alice"); err != nil {
		t.Fatal(err)
	}
	if err := svc.AddMember(ctx, "alpha", "bob", model.TeamRoleMember); err != nil {
		t.Fatal(err)
	}
	adminV := Viewer{Identity: "root", Role: bianqueauth.RoleAdmin}
	ownerV := Viewer{Identity: "alice", Role: bianqueauth.RoleUser}

	if err := svc.TransferOwnership(ctx, "ghost", "bob", adminV); err == nil || httpStatus(t, err) != 404 {
		t.Fatalf("团队不存在应 404, got %v", err)
	}
	err := svc.TransferOwnership(ctx, "alpha", "bob", Viewer{Identity: "carol", Role: bianqueauth.RoleUser})
	if err == nil || httpStatus(t, err) != 403 {
		t.Fatalf("非 admin 非团队长应 403, got %v", err)
	}
	if err := svc.TransferOwnership(ctx, "alpha", "  ", adminV); err == nil || httpStatus(t, err) != 400 {
		t.Fatalf("新主人空应 400, got %v", err)
	}
	if err := svc.TransferOwnership(ctx, "alpha", "ghost", adminV); err == nil || httpStatus(t, err) != 400 {
		t.Fatalf("账号不存在应 400, got %v", err)
	}
	if err := svc.TransferOwnership(ctx, "alpha", "alice", adminV); err == nil || httpStatus(t, err) != 400 {
		t.Fatalf("已是团队长应 400, got %v", err)
	}
	if err := svc.TransferOwnership(ctx, "alpha", "carol", adminV); err == nil || httpStatus(t, err) != 400 {
		t.Fatalf("非成员应 400（转让不隐式拉人）, got %v", err)
	}
	// 团队长（非 admin）可发起转让。
	if err := svc.TransferOwnership(ctx, "alpha", "bob", ownerV); err != nil {
		t.Fatalf("团队长应可发起转让: %v", err)
	}
}

// TestTransferOwnershipEffect 转让生效语义：created_by 锚点随迁、新主人升 owner、
// 旧主人（无成员行）补 member 行保持可见性、旧 owner 角色行降 member。
func TestTransferOwnershipEffect(t *testing.T) {
	svc, db := newTeamSvc(t)
	ctx := context.Background()
	seedTeamUsers(t, db, "alice", "bob", "carol")
	auditSvc := audit.NewAuditSvc(db, 0, audit.AuditForwardConfig{})
	svc.SetAudit(auditSvc)
	adminV := Viewer{Identity: "root", Role: bianqueauth.RoleAdmin}

	if _, err := svc.Create(ctx, "alpha", "A", "alice"); err != nil {
		t.Fatal(err)
	}
	if err := svc.AddMember(ctx, "alpha", "bob", model.TeamRoleMember); err != nil {
		t.Fatal(err)
	}
	if err := svc.TransferOwnership(ctx, "alpha", "bob", adminV); err != nil {
		t.Fatalf("转让失败: %v", err)
	}
	// created_by 锚点随迁。
	tm, err := repo.GetTeam(ctx, db, "alpha")
	if err != nil {
		t.Fatal(err)
	}
	if tm.CreatedBy != "bob" {
		t.Fatalf("建团者应随迁到新主人, got %q", tm.CreatedBy)
	}
	// 新主人行升 owner。
	role, err := repo.MemberRole(ctx, db, "alpha", "bob")
	if err != nil || role != model.TeamRoleOwner {
		t.Fatalf("新主人应升 owner, got %q err=%v", role, err)
	}
	// 旧主人无成员行 → 补 member 行（可见性连续，不静默失联）。
	oldRole, err := repo.MemberRole(ctx, db, "alpha", "alice")
	if err != nil || oldRole != model.TeamRoleMember {
		t.Fatalf("旧主人应补 member 行, got %q err=%v", oldRole, err)
	}
	// IsOwner 锚点随迁：bob 真、alice 假。
	if !svc.IsOwner(ctx, "alpha", "bob") {
		t.Fatal("新主人应判为团队长")
	}
	if svc.IsOwner(ctx, "alpha", "alice") {
		t.Fatal("旧主人不应再判为团队长")
	}
	// 审计留痕：team.member.role + transfer_ownership 标记。
	rows, err := auditSvc.List(ctx, repo.AuditLogFilter{ActionPrefix: "team.member.role"})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("转让应留痕 1 条, got %d", len(rows))
	}
	if !strings.Contains(string(rows[0].Detail), `"transfer_ownership":true`) {
		t.Fatalf("留痕应含转让标记: %s", rows[0].Detail)
	}

	// 旧主人有显式 owner 行 → 转让后降 member。
	if _, err := svc.Create(ctx, "beta", "B", "alice"); err != nil {
		t.Fatal(err)
	}
	if err := svc.AddMember(ctx, "beta", "bob", model.TeamRoleMember); err != nil {
		t.Fatal(err)
	}
	if err := repo.AddTeamMemberRole(ctx, db, "beta", "alice", model.TeamRoleOwner, model.TeamMemberSourceManual); err != nil {
		t.Fatal(err)
	}
	if err := svc.TransferOwnership(ctx, "beta", "bob", adminV); err != nil {
		t.Fatalf("转让失败: %v", err)
	}
	oldRole, err = repo.MemberRole(ctx, db, "beta", "alice")
	if err != nil || oldRole != model.TeamRoleMember {
		t.Fatalf("旧 owner 行应降 member, got %q err=%v", oldRole, err)
	}
	newRole, err := repo.MemberRole(ctx, db, "beta", "bob")
	if err != nil || newRole != model.TeamRoleOwner {
		t.Fatalf("新主人应升 owner, got %q err=%v", newRole, err)
	}
}
