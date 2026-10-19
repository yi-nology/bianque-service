// SetRole 守卫链单测（批次二百六十七）：词表/目标存在/不可改自己/最后一个 admin
// 不可降级/成功路径落库+审计留痕。
package identity

import (
	"context"
	audit "git.enjoye.top/enjoydream/bianque/internal/service/audit"
	"strings"
	"testing"
	"time"

	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/servicetest"
)

func TestSetRoleGuards(t *testing.T) {
	db := servicetest.OpenIsoDB(t)
	if err := db.AutoMigrate(&model.User{}, &model.AuditLog{}, &model.Setting{}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	audit := audit.NewAuditSvc(db, 0, audit.AuditForwardConfig{})
	svc := NewUserSvc(db, 0).SetAudit(audit)

	for _, u := range []string{"root", "alice"} {
		if err := servicetest.CreateLocalUser(ctx, db, u); err != nil { // 建的是 user 档
			t.Fatal(err)
		}
	}
	if err := db.Model(&model.User{}).Where("username = ?", "root").
		Update("role", bianqueauth.RoleAdmin).Error; err != nil {
		t.Fatal(err)
	}

	// 词表外拒（含大小写与 anonymous）。
	for _, bad := range []string{"owner", "ANONYMOUS", "", "Admin"} {
		if _, err := svc.SetRole(ctx, "root", "alice", bad); err == nil {
			t.Fatalf("非法角色 %q 应拒", bad)
		}
	}
	// 目标不存在。
	if _, err := svc.SetRole(ctx, "root", "ghost", bianqueauth.RoleViewer); err == nil {
		t.Fatal("不存在账号应拒")
	}
	// 不可改自己。
	if _, err := svc.SetRole(ctx, "root", "root", bianqueauth.RoleUser); err == nil ||
		!strings.Contains(err.Error(), "自己") {
		t.Fatalf("自改应拒: %v", err)
	}
	// 最后一个 admin 不可降级（root 是唯一 admin；服务层守卫与发起者角色无关——
	// admin-only 由 handler requireAdmin 承担，此处验业务守卫本身）。
	if _, err := svc.SetRole(ctx, "alice", "root", bianqueauth.RoleViewer); err == nil ||
		!strings.Contains(err.Error(), "最后一个管理员") {
		t.Fatalf("最后 admin 降级应拒: %v", err)
	}
	// 正常路径：alice → viewer。
	u, err := svc.SetRole(ctx, "root", "alice", bianqueauth.RoleViewer)
	if err != nil || u.Role != bianqueauth.RoleViewer {
		t.Fatalf("降级 viewer 应成功: %v", err)
	}
	var back model.User
	if err := db.Where("username = ?", "alice").First(&back).Error; err != nil || back.Role != "viewer" {
		t.Fatalf("角色应落库: %+v", back)
	}
	// alice 升 admin 后出现第二个 admin，root 降级放行（守卫只护「最后一个」）。
	if _, err := svc.SetRole(ctx, "root", "alice", bianqueauth.RoleAdmin); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SetRole(ctx, "alice", "root", bianqueauth.RoleUser); err != nil {
		t.Fatalf("双 admin 下降级应放行: %v", err)
	}

	// 审计留痕：每次成功变更一条 user.role.set（共 3 次成功）。
	rows, err := audit.List(ctx, repo.AuditLogFilter{ActionPrefix: "user.role."})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 3 {
		t.Fatalf("应留痕 3 次成功变更: %d", len(rows))
	}
	if rows[0].Actor != "alice" || rows[0].ResourceID != "root" {
		t.Fatalf("末次归因应 alice→root: %+v", rows[0])
	}
	if !strings.Contains(string(rows[0].Detail), `"to":"user"`) {
		t.Fatalf("detail 应含目标角色: %s", rows[0].Detail)
	}
}

// TestResolveRoleReconcile 角色对账单测（批次二百七十二 即时吊销面）：DB 覆盖 claim/
// SetRole 即时失效/删号收敛 anonymous/DB 故障 fail-open/TTL 过期重查。
func TestResolveRoleReconcile(t *testing.T) {
	db := servicetest.OpenIsoDB(t)
	if err := db.AutoMigrate(&model.User{}, &model.Setting{}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	svc := NewUserSvc(db, 0)
	if err := servicetest.CreateLocalUser(ctx, db, "alice"); err != nil {
		t.Fatal(err)
	}

	// DB=真相源覆盖 claim（claim=user 但 DB=user；再改 DB 判覆盖方向）。
	if got := svc.ResolveRole("alice", "user"); got != "user" {
		t.Fatalf("同档应返回 DB 角色: %s", got)
	}
	// 缓存命中面：删 DB 行后仍回缓存（TTL 内）——随后 SetRole 路径验失效。
	if err := db.Model(&model.User{}).Where("username = ?", "alice").
		Update("role", bianqueauth.RoleViewer).Error; err != nil {
		t.Fatal(err)
	}
	if got := svc.ResolveRole("alice", "user"); got != "user" {
		t.Fatalf("TTL 内应命中缓存（claim 快照）: %s", got)
	}
	// SetRole 失效缓存：下一次请求即按新角色（即时吊销核心断言——claim=user 被 viewer 覆盖）。
	svc.SetAudit(audit.NewAuditSvc(db, 0, audit.AuditForwardConfig{}))
	if _, err := svc.SetRole(ctx, "admin", "alice", bianqueauth.RoleViewer); err != nil {
		t.Fatal(err)
	}
	if got := svc.ResolveRole("alice", "user"); got != "viewer" {
		t.Fatalf("SetRole 后应即时覆盖 claim: %s", got)
	}

	// 删号（墓碑+erased 匿名化改名）：收敛 anonymous，旧 token 即刻失效（删除权闭环）。
	if err := repo.AppendErasedUser(ctx, db, "alice"); err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&model.User{}).Where("username = ?", "alice").
		Update("username", "erased-1").Error; err != nil {
		t.Fatal(err)
	}
	svc.roleMu.Lock()
	delete(svc.roleCache, "alice")
	svc.roleMu.Unlock()
	if got := svc.ResolveRole("alice", "user"); got != bianqueauth.RoleAnonymous {
		t.Fatalf("墓碑命中应收敛 anonymous: %s", got)
	}
	// 从未有行（CLI -mint 签发的运维 token 形态，A24 实弹）：claim fail-open 不误杀。
	if got := svc.ResolveRole("e2e-operator", "admin"); got != "admin" {
		t.Fatalf("未存在身份应按 claim fail-open: %s", got)
	}

	// TTL 过期重查：调小 TTL 直接测缓存过期路径（包级变量仅测试缩放）。
	if err := servicetest.CreateLocalUser(ctx, db, "bob"); err != nil {
		t.Fatal(err)
	}
	if got := svc.ResolveRole("bob", "user"); got != "user" {
		t.Fatal("bob 首查应中")
	}
	roleCacheTTL = time.Nanosecond
	defer func() { roleCacheTTL = 30 * time.Second }()
	time.Sleep(2 * time.Millisecond)
	if err := db.Model(&model.User{}).Where("username = ?", "bob").
		Update("role", bianqueauth.RoleViewer).Error; err != nil {
		t.Fatal(err)
	}
	if got := svc.ResolveRole("bob", "user"); got != "viewer" {
		t.Fatalf("TTL 过期应重查 DB: %s", got)
	}
}
