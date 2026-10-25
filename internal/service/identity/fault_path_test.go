// fault_path_test.go — 基础设施故障面的语义钉子：DB 故障**不得**被伪装成业务错误
// （账号不存在 404 / 口令错误 401 / 资源冲突 409）。这类分支平时被 happy path 盖住，
// 是「错误分类」最容易被悄悄改坏的地方——用删表注入故障，逐条钉住错误面。
package identity

import (
	"context"
	"errors"
	"testing"
	"time"

	ekiterrors "github.com/oekit/pkg/errors"

	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/service/audit"
	"git.enjoye.top/enjoydream/bianque/internal/service/servicetest"
)

// assertNotBizCode 断言错误不是某档业务错误（裸库错误即「非业务错误」）。
func assertNotBizCode(t *testing.T, err error, code int, what string) {
	t.Helper()
	if err == nil {
		t.Fatalf("%s: 应报错, got nil", what)
	}
	var be *ekiterrors.BizError
	if errors.As(err, &be) {
		t.Fatalf("%s: DB 故障不应被伪装成业务错误 %d, got %v", what, code, err)
	}
}

// TestLoginDBFaultNotUnauthorized 登录查库失败 ≠ 401（不得暗示"用户名或密码错误"，
// 否则会误导用户改口令并掩盖真实故障）。
func TestLoginDBFaultNotUnauthorized(t *testing.T) {
	db := openUserSvcDBFull(t)
	svc := NewUserSvc(db, time.Hour)
	if err := db.Migrator().DropTable(&model.User{}); err != nil {
		t.Fatal(err)
	}
	_, err := svc.Login(context.Background(), "alice", "pass1234", "", "1.2.3.4")
	assertNotBizCode(t, err, 401, "登录查库故障")
}

// TestSetRoleDBFaultNotNotFound 角色变更查库失败 ≠ 404「账号不存在」。
func TestSetRoleDBFaultNotNotFound(t *testing.T) {
	db := openUserSvcDBFull(t)
	ctx := context.Background()
	svc := NewUserSvc(db, time.Hour)
	if err := db.Migrator().DropTable(&model.User{}); err != nil {
		t.Fatal(err)
	}
	_, err := svc.SetRole(ctx, "root", "alice", bianqueauth.RoleViewer)
	assertNotBizCode(t, err, 404, "角色变更查库故障")
}

// TestExportEraseDBFaultNotNotFound 数据主体导出/删除查库失败 ≠ 404。
func TestExportEraseDBFaultNotNotFound(t *testing.T) {
	db := openUserSvcDBFull(t)
	ctx := context.Background()
	svc := NewUserSvc(db, time.Hour)
	adminV := Viewer{Identity: "root", Role: bianqueauth.RoleAdmin}
	if err := db.Migrator().DropTable(&model.User{}); err != nil {
		t.Fatal(err)
	}
	_, err := svc.ExportUserData(ctx, adminV, "alice")
	assertNotBizCode(t, err, 404, "导出查库故障")
	_, _, err = svc.EraseUserData(ctx, adminV, "alice")
	assertNotBizCode(t, err, 404, "删除查库故障")
}

// TestInviteRepoFault 建码/作废的持久化失败必须冒泡（不得静默成功）。
func TestInviteRepoFault(t *testing.T) {
	db := openUserSvcDBFull(t)
	ctx := context.Background()
	svc := NewUserSvc(db, time.Hour)
	if err := db.Migrator().DropTable(&model.InviteCode{}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CreateInvite(ctx, "boss"); err == nil {
		t.Fatal("建码落库失败应报错")
	}
	if err := svc.RevokeInvite(ctx, "some-code", "boss"); err == nil {
		t.Fatal("作废落库失败应报错")
	}
}

// TestTeamMembersRepoFault 成员表故障：成员列举必须冒泡错误（不得静默返回空名单
// ——那会让管理面显示"该队无成员"的假象）；团队长判定在同类故障下收敛为「否」。
func TestTeamMembersRepoFault(t *testing.T) {
	svc, db := newTeamSvc(t)
	ctx := context.Background()
	seedTeamUsers(t, db, "alice", "bob")
	if _, err := svc.Create(ctx, "alpha", "A", "alice"); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrator().DropTable(&model.TeamMember{}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Members(ctx, "alpha"); err == nil {
		t.Fatal("成员列举故障应冒泡错误")
	}
	// 非建团者的团队长判定依赖成员表 → 故障时收敛为「否」。
	if svc.IsOwner(ctx, "alpha", "bob") {
		t.Fatal("成员表故障时团队长判定应收敛为否")
	}
	// 建团者锚点在 bq_team 列上（不依赖成员表）→ 仍应判真。
	if !svc.IsOwner(ctx, "alpha", "alice") {
		t.Fatal("建团者锚点不依赖成员表，不应受故障影响")
	}
}

// TestTeamListRepoFault 团队名册列举故障必须冒泡。
func TestTeamListRepoFault(t *testing.T) {
	svc, db := newTeamSvc(t)
	if err := db.Migrator().DropTable(&model.Team{}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.List(context.Background()); err == nil {
		t.Fatal("名册列举故障应冒泡错误")
	}
}

// TestTeamRemoveMemberRepoFault 移除成员的持久化故障必须冒泡（不得报成 404
// 「不是成员」——那会让管理面误以为该成员已不在队）。
func TestTeamRemoveMemberRepoFault(t *testing.T) {
	svc, db := newTeamSvc(t)
	ctx := context.Background()
	seedTeamUsers(t, db, "alice", "bob")
	if _, err := svc.Create(ctx, "alpha", "A", "alice"); err != nil {
		t.Fatal(err)
	}
	if err := svc.AddMember(ctx, "alpha", "bob", model.TeamRoleMember); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrator().DropTable(&model.TeamMember{}); err != nil {
		t.Fatal(err)
	}
	// 建团者分支（CreatedBy 命中）。
	err := svc.RemoveMember(ctx, "alpha", "alice")
	assertNotBizCode(t, err, 404, "移除成员故障（建团者分支）")
	// 普通成员分支。
	err = svc.RemoveMember(ctx, "alpha", "bob")
	assertNotBizCode(t, err, 404, "移除成员故障（普通成员分支）")
}

// TestTeamDeleteRepoFault 删队的成员列举故障必须冒泡（不得放行删除）。
func TestTeamDeleteRepoFault(t *testing.T) {
	svc, db := newTeamSvc(t)
	ctx := context.Background()
	seedTeamUsers(t, db, "alice")
	if _, err := svc.Create(ctx, "alpha", "A", "alice"); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrator().DropTable(&model.TeamMember{}); err != nil {
		t.Fatal(err)
	}
	if err := svc.Delete(ctx, "alpha"); err == nil {
		t.Fatal("删队时成员列举故障应冒泡（不得放行删除）")
	}
	var n int64
	db.Model(&model.Team{}).Count(&n)
	if n != 1 {
		t.Fatalf("故障后不应误删团队, got %d 行", n)
	}
}

// TestQuotaReadFaultPropagates 配额读取故障必须冒泡（不得静默当成"还有额度"）。
func TestQuotaReadFaultPropagates(t *testing.T) {
	db := openUserSvcDBFull(t)
	ctx := context.Background()
	svc := NewUserSvc(db, time.Hour).SetQuotas(2, 0, 0, 0)
	if err := db.Migrator().DropTable(&model.QuotaUsage{}); err != nil {
		t.Fatal(err)
	}
	// Me 的剩余额度读取故障 → 报错。
	if _, err := svc.Me(ctx, Viewer{Identity: "anon:c1", Role: bianqueauth.RoleAnonymous}); err == nil {
		t.Fatal("剩余额度读取故障应冒泡")
	}
	// 提问扣额的 CAS 故障 → 报错（不得当成额度用尽或放行）。
	err := svc.CheckQuestionQuota(ctx, Viewer{Identity: "anon:c1", Role: bianqueauth.RoleAnonymous})
	if err == nil {
		t.Fatal("配额扣减故障应冒泡")
	}
	if bizCodeOf(err) == 429 {
		t.Fatalf("配额扣减故障不应被当成额度用尽: %v", err)
	}
}

// TestAuditFaultDoesNotBlockBusiness 审计面故障（表缺失）不得阻断业务主链路：
// 留痕是副作用面，写不进去也不该把业务判成失败。
func TestAuditFaultDoesNotBlockBusiness(t *testing.T) {
	db := openUserSvcDBFull(t)
	ctx := context.Background()
	svc := NewUserSvc(db, time.Hour).SetAudit(audit.NewAuditSvc(db, 0, audit.AuditForwardConfig{}))
	// 审计表缺失 → 留痕写不进去。
	if err := db.Migrator().DropTable(&model.AuditLog{}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CreateInvite(ctx, "boss"); err != nil {
		t.Fatalf("审计面故障不应阻断建码: %v", err)
	}
	if err := svc.RevokeInvite(ctx, "x", "boss"); err != nil {
		t.Fatalf("审计面故障不应阻断作废: %v", err)
	}
}

// TestRegisterGateFaults 注册链三道闸的故障面：IP 限频 CAS 故障、账号查询故障、
// 邀请码核销故障——都必须是裸错误（不得被伪装成 400「邀请码无效」或 409 重名）。
func TestRegisterGateFaults(t *testing.T) {
	ctx := context.Background()

	// ① IP 限频 CAS 故障（配额表缺失）。
	db := openUserSvcDBFull(t)
	svc := NewUserSvc(db, time.Hour).SetQuotas(0, 0, 0, 5)
	if err := db.Migrator().DropTable(&model.QuotaUsage{}); err != nil {
		t.Fatal(err)
	}
	_, err := svc.Register(ctx, "alice", "pass1234", "some-code", "", "1.2.3.4")
	assertNotBizCode(t, err, 400, "注册 IP 限频故障")

	// ② 账号查询故障（用户表缺失）——限频层关掉（0=不限，不落库）。
	db2 := openUserSvcDBFull(t)
	svc2 := NewUserSvc(db2, time.Hour)
	if err := db2.Migrator().DropTable(&model.User{}); err != nil {
		t.Fatal(err)
	}
	_, err = svc2.Register(ctx, "alice", "pass1234", "some-code", "", "1.2.3.4")
	assertNotBizCode(t, err, 409, "注册账号查询故障")

	// ③ 邀请码核销故障（邀请码表缺失）——建号已成功，核销报错须冒泡（不得报成
	// 「邀请码无效」——那会把 DB 故障说成用户的码有问题）。
	db3 := openUserSvcDBFull(t)
	svc3 := NewUserSvc(db3, time.Hour)
	if err := db3.Migrator().DropTable(&model.InviteCode{}); err != nil {
		t.Fatal(err)
	}
	_, err = svc3.Register(ctx, "alice", "pass1234", "some-code", "", "1.2.3.4")
	assertNotBizCode(t, err, 400, "注册邀请码核销故障")
}

// TestQuotaConsumeFaults 配额扣减的故障面：匿名 IP 层、登录用户层——故障须冒泡，
// 不得被当成「额度用尽」(429)。
func TestQuotaConsumeFaults(t *testing.T) {
	ctx := context.Background()
	// 匿名 IP 层（身份层不限 → 直接落到 IP 层）。
	db := openUserSvcDBFull(t)
	svc := NewUserSvc(db, time.Hour).SetQuotas(0, 5, 0, 0)
	if err := db.Migrator().DropTable(&model.QuotaUsage{}); err != nil {
		t.Fatal(err)
	}
	err := svc.CheckQuestionQuota(ctx, Viewer{Identity: "anon:c1", Role: bianqueauth.RoleAnonymous, IP: "7.7.7.7"})
	assertNotBizCode(t, err, 429, "匿名 IP 层配额扣减故障")

	// 登录用户层。
	db2 := openUserSvcDBFull(t)
	svc2 := NewUserSvc(db2, time.Hour).SetQuotas(0, 0, 5, 0)
	if err := db2.Migrator().DropTable(&model.QuotaUsage{}); err != nil {
		t.Fatal(err)
	}
	err = svc2.CheckQuestionQuota(ctx, Viewer{Identity: "alice", Role: bianqueauth.RoleUser})
	assertNotBizCode(t, err, 429, "登录用户层配额扣减故障")

	// 匿名剩余额度的 IP 层读取故障。
	db3 := openUserSvcDBFull(t)
	svc3 := NewUserSvc(db3, time.Hour).SetQuotas(5, 5, 0, 0)
	if err := db3.Migrator().DropTable(&model.QuotaUsage{}); err != nil {
		t.Fatal(err)
	}
	_, err = svc3.Me(ctx, Viewer{Identity: "anon:c1", Role: bianqueauth.RoleAnonymous, IP: "7.7.7.7"})
	if err == nil {
		t.Fatal("剩余额度读取故障应冒泡")
	}
}

// TestSeedAndOidcLookupFaults 播种计数故障与 OIDC 账号查询故障须冒泡（不得被
// 读成「空库需播种」或「账号不存在」）。
func TestSeedAndOidcLookupFaults(t *testing.T) {
	ctx := context.Background()
	// 播种计数故障。
	db := openUserSvcDBFull(t)
	svc := NewUserSvc(db, time.Hour).SetSeed("boss", "seedpass")
	if err := db.Migrator().DropTable(&model.User{}); err != nil {
		t.Fatal(err)
	}
	if err := svc.SeedAdmin(ctx); err == nil {
		t.Fatal("播种计数故障应冒泡")
	}
	// OIDC 账号查询故障。
	db2 := openUserSvcDBFull(t)
	svc2 := NewUserSvc(db2, time.Hour)
	if err := db2.Migrator().DropTable(&model.User{}); err != nil {
		t.Fatal(err)
	}
	_, err := svc2.LoginOidc(ctx, "sub-1", "alice", "")
	assertNotBizCode(t, err, 401, "OIDC 账号查询故障")
}

// TestEraseAttachmentPathFault 删除时取附件路径失败须冒泡（不得跳过附件清理
// 静默删号——那会留下归属不明的磁盘残留）。
func TestEraseAttachmentPathFault(t *testing.T) {
	db := openUserSvcDBFull(t)
	ctx := context.Background()
	if err := db.AutoMigrate(&model.Attachment{}); err != nil {
		t.Fatal(err)
	}
	if err := servicetest.CreateLocalUser(ctx, db, "alice"); err != nil {
		t.Fatal(err)
	}
	svc := NewUserSvc(db, time.Hour)
	adminV := Viewer{Identity: "root", Role: bianqueauth.RoleAdmin}
	if err := db.Migrator().DropTable(&model.Attachment{}); err != nil {
		t.Fatal(err)
	}
	_, _, err := svc.EraseUserData(ctx, adminV, "alice")
	assertNotBizCode(t, err, 404, "删除取附件路径故障")
}
