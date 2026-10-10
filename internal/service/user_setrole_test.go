// SetRole 守卫链单测（批次二百六十七）：词表/目标存在/不可改自己/最后一个 admin
// 不可降级/成功路径落库+审计留痕。
package service

import (
	"context"
	"strings"
	"testing"

	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

func TestSetRoleGuards(t *testing.T) {
	db := openIsoDB(t)
	if err := db.AutoMigrate(&model.User{}, &model.AuditLog{}, &model.Setting{}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	audit := NewAuditSvc(db, 0, AuditForwardConfig{})
	svc := NewUserSvc(db, 0).SetAudit(audit)

	for _, u := range []string{"root", "alice"} {
		if err := createLocalUser(ctx, db, u); err != nil { // 建的是 user 档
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
