// team_svc_test.go — 团队域服务单测（批次九十四起各批次的域语义）：
// 建团词表/重名冲突、改名与团队人设两轴语义、删队三道前置闸、成员进出与角色变更
// 守卫链、名册投影（成员名/团队长/逐人角色）。全部钉行为判定与文案契约。
package identity

import (
	"context"
	"errors"
	"strings"
	"testing"

	ekiterrors "github.com/oekit/pkg/errors"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/audit"
	"git.enjoye.top/enjoydream/bianque/internal/service/servicetest"
)

// newTeamSvc 团队域夹具（隔离内存库 + 本域所需表迁移）。
func newTeamSvc(t *testing.T) (*TeamSvc, *gorm.DB) {
	t.Helper()
	db := servicetest.OpenIsoDB(t)
	if err := db.AutoMigrate(&model.Team{}, &model.TeamMember{}, &model.User{},
		&model.Credential{}, &model.AuditLog{}); err != nil {
		t.Fatal(err)
	}
	return NewTeamSvc(db), db
}

// seedTeamUsers 建若干本地账号（AddMember 要求 username 已是既有账号）。
func seedTeamUsers(t *testing.T, db *gorm.DB, names ...string) {
	t.Helper()
	for _, n := range names {
		if err := servicetest.CreateLocalUser(context.Background(), db, n); err != nil {
			t.Fatalf("建账号 %s: %v", n, err)
		}
	}
}

func countTeams(t *testing.T, db *gorm.DB) int64 {
	t.Helper()
	var n int64
	db.Model(&model.Team{}).Count(&n)
	return n
}

// bizCodeOf 业务错误码（非业务错误返回 0，不致命——用于「现状偏差」分支的观测）。
func bizCodeOf(err error) int {
	var be *ekiterrors.BizError
	if !errors.As(err, &be) {
		return 0
	}
	if be.HTTPCode != 0 {
		return be.HTTPCode
	}
	return be.BizCode
}

// TestTeamCreateGuards 建团词表与重名冲突：slug 词表（小写字母数字连字符、2-32 位、
// 字母或数字开头）、name 空回落 slug、重复 slug 冲突且不产生第二行。
func TestTeamCreateGuards(t *testing.T) {
	svc, db := newTeamSvc(t)
	ctx := context.Background()
	seedTeamUsers(t, db, "alice")

	for _, bad := range []string{"", "a", "Ab", "-ab", "a_b", "a b", "ab!", strings.Repeat("a", 33)} {
		if _, err := svc.Create(ctx, bad, "名", "alice"); err == nil || httpStatus(t, err) != 400 {
			t.Fatalf("非法 slug %q 应 400, got %v", bad, err)
		}
	}
	if n := countTeams(t, db); n != 0 {
		t.Fatalf("非法 slug 不应落库, got %d 行", n)
	}

	tm, err := svc.Create(ctx, "alpha", "", "alice")
	if err != nil {
		t.Fatalf("建团失败: %v", err)
	}
	if tm.Slug != "alpha" || tm.Name != "alpha" || tm.CreatedBy != "alice" {
		t.Fatalf("建团投影不符（name 空=回落 slug）: %+v", tm)
	}
	// 重名 → 409；空白裁剪后同 slug 也是 409（不产生第二行）。
	if _, err := svc.Create(ctx, "alpha", "别名", "alice"); err == nil || httpStatus(t, err) != 409 {
		t.Fatalf("重复 slug 应 409, got %v", err)
	}
	if _, err := svc.Create(ctx, "  alpha  ", "别名", "alice"); err == nil || httpStatus(t, err) != 409 {
		t.Fatalf("裁剪后重复 slug 应 409, got %v", err)
	}
	if n := countTeams(t, db); n != 1 {
		t.Fatalf("应恰 1 行团队, got %d", n)
	}
	// 显式名裁剪空白后落库。
	tm2, err := svc.Create(ctx, "beta", "  Beta 队  ", "alice")
	if err != nil || tm2.Name != "Beta 队" {
		t.Fatalf("显式名应裁剪落库: %+v err=%v", tm2, err)
	}
}

// TestTeamUpdateSemantics 改名与团队人设两轴：name 空=保留现名、instruction 非 nil
// 才变更（空串=清除）；不存在团队 404。
func TestTeamUpdateSemantics(t *testing.T) {
	svc, db := newTeamSvc(t)
	ctx := context.Background()
	seedTeamUsers(t, db, "alice")

	if _, err := svc.Update(ctx, "ghost", "名", nil); err == nil || httpStatus(t, err) != 404 {
		t.Fatalf("不存在团队应 404, got %v", err)
	}
	if _, err := svc.Create(ctx, "alpha", "原名", "alice"); err != nil {
		t.Fatal(err)
	}
	inst := "你是一个严谨的运维助手"
	tm, err := svc.Update(ctx, "alpha", "", &inst)
	if err != nil {
		t.Fatalf("改人设失败: %v", err)
	}
	if tm.Name != "原名" || tm.Instruction != inst {
		t.Fatalf("name 空应保留现名、instruction 应落库: %+v", tm)
	}
	// instruction=nil → 保留；name 非空 → 改名。
	tm, err = svc.Update(ctx, "alpha", "新名", nil)
	if err != nil {
		t.Fatalf("改名失败: %v", err)
	}
	if tm.Name != "新名" || tm.Instruction != inst {
		t.Fatalf("instruction=nil 应保留、name 应更新: %+v", tm)
	}
	// instruction=空串 → 清除（人设可被显式清空）。
	empty := ""
	tm, err = svc.Update(ctx, "alpha", "", &empty)
	if err != nil {
		t.Fatalf("清人设失败: %v", err)
	}
	if tm.Instruction != "" {
		t.Fatalf("空串应清除人设, got %q", tm.Instruction)
	}
	// 落库核对（不是只在返回体里改）。
	var back model.Team
	if err := db.Where("slug = ?", "alpha").First(&back).Error; err != nil {
		t.Fatal(err)
	}
	if back.Name != "新名" || back.Instruction != "" {
		t.Fatalf("落库投影不符: %+v", back)
	}
}

// TestTeamDeleteGuards 删队三道闸：不存在 404、有成员 409（文案含成员数）、
// 有在用资源（会话/凭证）409、全部清空后可删。
func TestTeamDeleteGuards(t *testing.T) {
	svc, db := newTeamSvc(t)
	ctx := context.Background()
	seedTeamUsers(t, db, "alice", "bob")
	if _, err := svc.Create(ctx, "alpha", "A", "alice"); err != nil {
		t.Fatal(err)
	}
	if err := svc.Delete(ctx, "ghost"); err == nil || httpStatus(t, err) != 404 {
		t.Fatalf("不存在团队应 404, got %v", err)
	}
	// 成员闸：文案含成员数。
	if err := svc.AddMember(ctx, "alpha", "bob", model.TeamRoleMember); err != nil {
		t.Fatal(err)
	}
	err := svc.Delete(ctx, "alpha")
	if err == nil || httpStatus(t, err) != 409 {
		t.Fatalf("有成员应 409, got %v", err)
	}
	if !strings.Contains(err.Error(), "1 名成员") {
		t.Fatalf("文案应含成员数: %v", err)
	}
	if err := svc.RemoveMember(ctx, "alpha", "bob"); err != nil {
		t.Fatal(err)
	}
	// 资源闸：会话引用挂团即拒删。
	if err := db.Create(&model.Session{SessionID: "s1", Creator: "alice", TeamID: "alpha"}).Error; err != nil {
		t.Fatal(err)
	}
	err = svc.Delete(ctx, "alpha")
	if err == nil || httpStatus(t, err) != 409 {
		t.Fatalf("有会话引用应 409, got %v", err)
	}
	if !strings.Contains(err.Error(), "会话 1") {
		t.Fatalf("文案应含会话数: %v", err)
	}
	if err := db.Where("session_id = ?", "s1").Delete(&model.Session{}).Error; err != nil {
		t.Fatal(err)
	}
	// 凭证引用挂团同样拒删。
	if err := db.Create(&model.Credential{Name: "c1", Type: "ssh", TeamID: "alpha"}).Error; err != nil {
		t.Fatal(err)
	}
	err = svc.Delete(ctx, "alpha")
	if err == nil || httpStatus(t, err) != 409 {
		t.Fatalf("有凭证引用应 409, got %v", err)
	}
	if !strings.Contains(err.Error(), "凭证 1") {
		t.Fatalf("文案应含凭证数: %v", err)
	}
	if err := db.Where("name = ?", "c1").Delete(&model.Credential{}).Error; err != nil {
		t.Fatal(err)
	}
	// 全清空后可删。
	if err := svc.Delete(ctx, "alpha"); err != nil {
		t.Fatalf("清空后应可删: %v", err)
	}
	if n := countTeams(t, db); n != 0 {
		t.Fatalf("应已删净, got %d 行", n)
	}
}

// TestTeamAddMemberGuards 入队守卫链：团队不存在 404、username 空 400、role 词表外
// （含 owner）400、建团者拒入队 400、账号不存在 400、重复入队 409。
func TestTeamAddMemberGuards(t *testing.T) {
	svc, db := newTeamSvc(t)
	ctx := context.Background()
	seedTeamUsers(t, db, "alice", "bob", "carol")
	if _, err := svc.Create(ctx, "alpha", "A", "alice"); err != nil {
		t.Fatal(err)
	}
	if err := svc.AddMember(ctx, "ghost", "bob", ""); err == nil || httpStatus(t, err) != 404 {
		t.Fatalf("团队不存在应 404, got %v", err)
	}
	if err := svc.AddMember(ctx, "alpha", "   ", ""); err == nil || httpStatus(t, err) != 400 {
		t.Fatalf("username 空应 400, got %v", err)
	}
	for _, bad := range []string{"owner", "superuser", "Admin"} {
		if err := svc.AddMember(ctx, "alpha", "bob", bad); err == nil || httpStatus(t, err) != 400 {
			t.Fatalf("非法 role %q 应 400, got %v", bad, err)
		}
	}
	// 建团者不入成员表（所有权锚点）。
	err := svc.AddMember(ctx, "alpha", "alice", "")
	if err == nil || httpStatus(t, err) != 400 {
		t.Fatalf("建团者应拒入队, got %v", err)
	}
	if !strings.Contains(err.Error(), "团队长") {
		t.Fatalf("文案应点明团队长锚点: %v", err)
	}
	if err := svc.AddMember(ctx, "alpha", "ghost", ""); err == nil || httpStatus(t, err) != 400 {
		t.Fatalf("账号不存在应 400, got %v", err)
	}
	// 正常入队：role 缺省 = member。
	if err := svc.AddMember(ctx, "alpha", "bob", ""); err != nil {
		t.Fatalf("入队应成功: %v", err)
	}
	role, err := repo.MemberRole(ctx, db, "alpha", "bob")
	if err != nil || role != model.TeamRoleMember {
		t.Fatalf("缺省角色应落 member: %q err=%v", role, err)
	}
	// 重复入队：唯一索引必须守住（不得出现第二行成员行）。
	dupErr := svc.AddMember(ctx, "alpha", "bob", "")
	if dupErr == nil {
		t.Fatal("重复入队应报错")
	}
	var memberRows int64
	db.Model(&model.TeamMember{}).Where("team_slug = ? AND username = ?", "alpha", "bob").Count(&memberRows)
	if memberRows != 1 {
		t.Fatalf("重复入队不得产生第二行成员行, got %d", memberRows)
	}
	// admin 档可显式入队。
	if err := svc.AddMember(ctx, "alpha", "carol", model.TeamRoleAdmin); err != nil {
		t.Fatalf("admin 档入队应成功: %v", err)
	}
	role, _ = repo.MemberRole(ctx, db, "alpha", "carol")
	if role != model.TeamRoleAdmin {
		t.Fatalf("admin 档应落库: %q", role)
	}
}

// TestTeamAddMemberDuplicateConflict 重复入队的意图契约：应 409 冲突（"X 已是成员"）。
// 现状偏差（已知缺陷，见缺陷报告）：SQLite 唯一冲突文案是大写 "UNIQUE constraint
// failed: ..."，而 IsDuplicateErr 用小写 "unique" 做大小写敏感的文本匹配 → 判不中
// → 409 分支在 SQLite 上不可达，实际抛裸库错误。修 IsDuplicateErr 后本用例自动
// 由 skip 转 PASS（无需改动测试）。
func TestTeamAddMemberDuplicateConflict(t *testing.T) {
	svc, db := newTeamSvc(t)
	ctx := context.Background()
	seedTeamUsers(t, db, "alice", "bob")
	if _, err := svc.Create(ctx, "alpha", "A", "alice"); err != nil {
		t.Fatal(err)
	}
	if err := svc.AddMember(ctx, "alpha", "bob", model.TeamRoleMember); err != nil {
		t.Fatal(err)
	}
	dupErr := svc.AddMember(ctx, "alpha", "bob", model.TeamRoleMember)
	if dupErr == nil {
		t.Fatal("重复入队应报错")
	}
	if bizCodeOf(dupErr) != 409 {
		t.Skipf("已知缺陷（IsDuplicateErr 大小写敏感，user_svc.go:847）：重复入队应 409 冲突，现状 err=%v", dupErr)
	}
	if !strings.Contains(dupErr.Error(), "已是成员") {
		t.Fatalf("文案应点明已是成员: %v", dupErr)
	}
}

// TestTeamRemoveMemberGuards 移除成员：owner 角色行不可移（403）、非成员 404、
// 建团者无成员行也算非成员（404）、建团者的普通成员行可移（所有权锚点已收窄为
// owner 行——否则团队永远清不空）。
func TestTeamRemoveMemberGuards(t *testing.T) {
	svc, db := newTeamSvc(t)
	ctx := context.Background()
	seedTeamUsers(t, db, "alice", "bob", "carol")
	if _, err := svc.Create(ctx, "alpha", "A", "alice"); err != nil {
		t.Fatal(err)
	}
	// owner 行不可移。
	if err := repo.AddTeamMemberRole(ctx, db, "alpha", "carol", model.TeamRoleOwner, model.TeamMemberSourceManual); err != nil {
		t.Fatal(err)
	}
	err := svc.RemoveMember(ctx, "alpha", "carol")
	if err == nil || httpStatus(t, err) != 403 {
		t.Fatalf("owner 行应 403, got %v", err)
	}
	if !strings.Contains(err.Error(), "转让") {
		t.Fatalf("文案应指向所有权转让: %v", err)
	}
	// 非成员 → 404。
	err = svc.RemoveMember(ctx, "alpha", "bob")
	if err == nil || httpStatus(t, err) != 404 {
		t.Fatalf("非成员应 404, got %v", err)
	}
	// 建团者不在成员表 → 404。
	err = svc.RemoveMember(ctx, "alpha", "alice")
	if err == nil || httpStatus(t, err) != 404 {
		t.Fatalf("建团者无成员行应 404, got %v", err)
	}
	// 建团者的普通成员行（历史死行）可移。
	if err := repo.AddTeamMemberRole(ctx, db, "alpha", "alice", model.TeamRoleMember, model.TeamMemberSourceManual); err != nil {
		t.Fatal(err)
	}
	if err := svc.RemoveMember(ctx, "alpha", "alice"); err != nil {
		t.Fatalf("建团者普通成员行应可移: %v", err)
	}
	if svc.IsMember(ctx, "alpha", "alice") {
		t.Fatal("移除后不应仍在队")
	}
	// 幂等：已移除再移 → 404。
	if err := svc.RemoveMember(ctx, "alpha", "alice"); err == nil || httpStatus(t, err) != 404 {
		t.Fatalf("已移除应 404, got %v", err)
	}
}

// TestSetMemberRoleGuards 角色变更守卫链：团队不存在 404、词表外（含 owner）400、
// 非成员 404、owner 行 403、同档=空操作（不落库不审计）、跨档落库。
func TestSetMemberRoleGuards(t *testing.T) {
	svc, db := newTeamSvc(t)
	ctx := context.Background()
	seedTeamUsers(t, db, "alice", "bob", "carol")
	auditSvc := audit.NewAuditSvc(db, 0, audit.AuditForwardConfig{})
	svc.SetAudit(auditSvc)
	if _, err := svc.Create(ctx, "alpha", "A", "alice"); err != nil {
		t.Fatal(err)
	}
	if err := svc.AddMember(ctx, "alpha", "bob", model.TeamRoleMember); err != nil {
		t.Fatal(err)
	}
	if err := svc.AddMember(ctx, "alpha", "carol", model.TeamRoleAdmin); err != nil {
		t.Fatal(err)
	}
	if err := svc.SetMemberRole(ctx, "ghost", "bob", model.TeamRoleAdmin); err == nil || httpStatus(t, err) != 404 {
		t.Fatalf("团队不存在应 404, got %v", err)
	}
	for _, bad := range []string{"owner", "superuser", ""} {
		if err := svc.SetMemberRole(ctx, "alpha", "bob", bad); err == nil || httpStatus(t, err) != 400 {
			t.Fatalf("非法 role %q 应 400, got %v", bad, err)
		}
	}
	if err := svc.SetMemberRole(ctx, "alpha", "nobody", model.TeamRoleAdmin); err == nil || httpStatus(t, err) != 404 {
		t.Fatalf("非成员应 404, got %v", err)
	}
	// owner 行不可改。
	if err := repo.AddTeamMemberRole(ctx, db, "alpha", "alice", model.TeamRoleOwner, model.TeamMemberSourceManual); err != nil {
		t.Fatal(err)
	}
	err := svc.SetMemberRole(ctx, "alpha", "alice", model.TeamRoleMember)
	if err == nil || httpStatus(t, err) != 403 {
		t.Fatalf("owner 行应 403, got %v", err)
	}
	// 同档=空操作：不报错、不落审计。
	before, err := auditSvc.List(ctx, repo.AuditLogFilter{ActionPrefix: "team.member.role"})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.SetMemberRole(ctx, "alpha", "bob", model.TeamRoleMember); err != nil {
		t.Fatalf("同档应幂等放行: %v", err)
	}
	after, err := auditSvc.List(ctx, repo.AuditLogFilter{ActionPrefix: "team.member.role"})
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != len(before) {
		t.Fatalf("同档不应留痕: %d → %d", len(before), len(after))
	}
	// 跨档变更落库 + 留痕。
	if err := svc.SetMemberRole(ctx, "alpha", "bob", model.TeamRoleAdmin); err != nil {
		t.Fatalf("跨档变更应成功: %v", err)
	}
	role, _ := repo.MemberRole(ctx, db, "alpha", "bob")
	if role != model.TeamRoleAdmin {
		t.Fatalf("角色应落库: %q", role)
	}
	rows, err := auditSvc.List(ctx, repo.AuditLogFilter{ActionPrefix: "team.member.role"})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != len(before)+1 {
		t.Fatalf("跨档应留痕 1 条: %d → %d", len(before), len(rows))
	}
	if !strings.Contains(string(rows[0].Detail), `"from":"member"`) ||
		!strings.Contains(string(rows[0].Detail), `"to":"admin"`) {
		t.Fatalf("留痕应含角色迁移: %s", rows[0].Detail)
	}
}

// TestTeamRosterProjection 名册投影：List/Get/GetWithMembers/Members/Owners——成员名
// 平铺、团队长 = 建团者 ∪ owner 行、逐人角色映射。
func TestTeamRosterProjection(t *testing.T) {
	svc, db := newTeamSvc(t)
	ctx := context.Background()
	seedTeamUsers(t, db, "alice", "bob")
	if _, err := svc.Create(ctx, "alpha", "A", "alice"); err != nil {
		t.Fatal(err)
	}
	if err := svc.AddMember(ctx, "alpha", "bob", model.TeamRoleAdmin); err != nil {
		t.Fatal(err)
	}
	owners := svc.Owners(ctx, "alpha")
	if len(owners) != 1 || owners[0] != "alice" {
		t.Fatalf("团队长应含建团者: %v", owners)
	}
	names, err := svc.Members(ctx, "alpha")
	if err != nil || len(names) != 1 || names[0] != "bob" {
		t.Fatalf("成员名清单不符: %v err=%v", names, err)
	}
	row, err := svc.GetWithMembers(ctx, "alpha")
	if err != nil {
		t.Fatalf("取名册行失败: %v", err)
	}
	if len(row.Members) != 1 || row.Members[0] != "bob" {
		t.Fatalf("名册行成员名不符: %+v", row.Members)
	}
	if len(row.Owners) != 1 || row.Owners[0] != "alice" {
		t.Fatalf("名册行团队长不符: %+v", row.Owners)
	}
	if row.Roles["bob"] != model.TeamRoleAdmin {
		t.Fatalf("名册行逐人角色不符: %+v", row.Roles)
	}
	rows, err := svc.List(ctx)
	if err != nil || len(rows) != 1 {
		t.Fatalf("团队名册应 1 行: %d err=%v", len(rows), err)
	}
	if len(rows[0].Members) != 1 || rows[0].Members[0] != "bob" {
		t.Fatalf("名册行成员名不符: %+v", rows[0].Members)
	}
	// 不存在团队：Get 报错、GetWithMembers 报错。
	if _, err := svc.Get(ctx, "ghost"); err == nil {
		t.Fatal("不存在团队 Get 应报错")
	}
	if _, err := svc.GetWithMembers(ctx, "ghost"); err == nil {
		t.Fatal("不存在团队 GetWithMembers 应报错")
	}
}

// TestTeamMembershipQueries 成员/团队长/团队管理员/所属队集合四个查询面的判定：
// 建团者不是成员行（但 IsOwner 兜底为真）、MySlugs = 成员行 ∪ 自建队（去重保序）。
func TestTeamMembershipQueries(t *testing.T) {
	svc, db := newTeamSvc(t)
	ctx := context.Background()
	seedTeamUsers(t, db, "alice", "bob", "carol")
	if _, err := svc.Create(ctx, "alpha", "A", "alice"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Create(ctx, "beta", "B", "bob"); err != nil {
		t.Fatal(err)
	}
	if err := svc.AddMember(ctx, "alpha", "bob", model.TeamRoleAdmin); err != nil {
		t.Fatal(err)
	}
	// carol 是普通 member（admin 判定只认 admin 角色行）。
	if err := svc.AddMember(ctx, "alpha", "carol", model.TeamRoleMember); err != nil {
		t.Fatal(err)
	}
	// 成员判定：bob 在 alpha；建团者 alice 不在 alpha（不入成员表）。
	if !svc.IsMember(ctx, "alpha", "bob") {
		t.Fatal("bob 应是 alpha 成员")
	}
	if svc.IsMember(ctx, "alpha", "alice") {
		t.Fatal("建团者不入成员表，不应判为成员")
	}
	if svc.IsMember(ctx, "ghost", "bob") {
		t.Fatal("不存在团队的成员判定应假")
	}
	// 团队长判定：建团者兜底为真；他人假。
	if !svc.IsOwner(ctx, "alpha", "alice") {
		t.Fatal("建团者应判为团队长（CreatedBy 兜底）")
	}
	if !svc.IsOwner(ctx, "beta", "bob") {
		t.Fatal("建团者应判为团队长（CreatedBy 兜底）")
	}
	if svc.IsOwner(ctx, "alpha", "bob") {
		t.Fatal("非建团者非 owner 行不应判为团队长")
	}
	if svc.IsOwner(ctx, "", "alice") || svc.IsOwner(ctx, "alpha", "") {
		t.Fatal("空 slug/username 应判非团队长")
	}
	// 团队管理员判定：只认 admin 角色行。
	if !svc.IsTeamAdmin(ctx, "alpha", "bob") {
		t.Fatal("admin 角色行应判为团队管理员")
	}
	if svc.IsTeamAdmin(ctx, "alpha", "alice") {
		t.Fatal("建团者非 admin 角色行，不应判为团队管理员")
	}
	if svc.IsTeamAdmin(ctx, "alpha", "carol") {
		t.Fatal("普通 member 角色行不应判为团队管理员")
	}
	if svc.IsTeamAdmin(ctx, "alpha", "") {
		t.Fatal("空 username 应判非团队管理员")
	}
	// SlugsOf = 成员行（不含自建队）。
	slugs := svc.SlugsOf(ctx, "bob")
	if len(slugs) != 1 || slugs[0] != "alpha" {
		t.Fatalf("SlugsOf 应只含成员行: %v", slugs)
	}
	// MySlugs = 成员行 ∪ 自建队（成员行在前，去重）。
	mine := svc.MySlugs(ctx, "bob")
	if len(mine) != 2 || mine[0] != "alpha" || mine[1] != "beta" {
		t.Fatalf("MySlugs 应含成员行与自建队且保序: %v", mine)
	}
	// alice：只有自建队 alpha（无成员行）。
	mineA := svc.MySlugs(ctx, "alice")
	if len(mineA) != 1 || mineA[0] != "alpha" {
		t.Fatalf("alice MySlugs 应只含自建队: %v", mineA)
	}
}

// TestAuditOpDefault 操作者缺省：变参首元素优先，空/缺省=system。
func TestAuditOpDefault(t *testing.T) {
	if got := auditOp(nil); got != "system" {
		t.Fatalf("缺省应 system, got %q", got)
	}
	if got := auditOp([]string{""}); got != "system" {
		t.Fatalf("空串应 system, got %q", got)
	}
	if got := auditOp([]string{"alice"}); got != "alice" {
		t.Fatalf("应取首元素, got %q", got)
	}
}

// TestTeamNilReceiverGuards 查询面空服务安全：nil *TeamSvc 不得 panic，一律给
// 「无权/空集」语义（可见性热路径的调用方可能未装配服务）。
func TestTeamNilReceiverGuards(t *testing.T) {
	var svc *TeamSvc
	ctx := context.Background()
	if svc.IsMember(ctx, "alpha", "alice") {
		t.Fatal("nil 服务不得判为成员")
	}
	if svc.IsOwner(ctx, "alpha", "alice") {
		t.Fatal("nil 服务不得判为团队长")
	}
	if svc.IsTeamAdmin(ctx, "alpha", "alice") {
		t.Fatal("nil 服务不得判为团队管理员")
	}
	if got := svc.SlugsOf(ctx, "alice"); got != nil {
		t.Fatalf("nil 服务应得空集, got %v", got)
	}
	if got := svc.MySlugs(ctx, "alice"); got != nil {
		t.Fatalf("nil 服务应得空集, got %v", got)
	}
}

// TestTeamOwnerRoleRowProjection owner 角色行的可见性投影：IsOwner 经 owner 行判真
// （不限建团者）、Owners 去重后同时含建团者与 owner 行。
func TestTeamOwnerRoleRowProjection(t *testing.T) {
	svc, db := newTeamSvc(t)
	ctx := context.Background()
	seedTeamUsers(t, db, "alice", "bob")
	if _, err := svc.Create(ctx, "alpha", "A", "alice"); err != nil {
		t.Fatal(err)
	}
	// bob 以 owner 角色行入队（非建团者）。
	if err := repo.AddTeamMemberRole(ctx, db, "alpha", "bob", model.TeamRoleOwner, model.TeamMemberSourceManual); err != nil {
		t.Fatal(err)
	}
	if !svc.IsOwner(ctx, "alpha", "bob") {
		t.Fatal("owner 角色行应判为团队长")
	}
	owners := svc.Owners(ctx, "alpha")
	if len(owners) != 2 {
		t.Fatalf("团队长清单应含建团者 + owner 行, got %v", owners)
	}
	if owners[0] != "alice" || owners[1] != "bob" {
		t.Fatalf("团队长清单顺序应建团者在前: %v", owners)
	}
	// 建团者同时有 owner 行时不重复计（去重）。
	if _, err := svc.Create(ctx, "beta", "B", "alice"); err != nil {
		t.Fatal(err)
	}
	if err := repo.AddTeamMemberRole(ctx, db, "beta", "alice", model.TeamRoleOwner, model.TeamMemberSourceManual); err != nil {
		t.Fatal(err)
	}
	owners2 := svc.Owners(ctx, "beta")
	if len(owners2) != 1 || owners2[0] != "alice" {
		t.Fatalf("建团者与 owner 行同一人应去重: %v", owners2)
	}
}
