// rbac 权限矩阵钉测（批次二百六十七）：单调性（admin ⊇ user ⊇ viewer）、缺省拒绝、
// 词表校验、roleOf 收编 viewer。矩阵是安全评审的对照物——改动必须过本钉测。
package auth

import (
	"testing"

	"github.com/golang-jwt/jwt/v4"
)

func TestRBACMatrixMonotonic(t *testing.T) {
	perms := allPermissions
	has := func(role string, p Permission) bool { return Can(role, p) }
	for _, p := range perms {
		if has(RoleUser, p) && !has(RoleAdmin, p) {
			t.Fatalf("单调性破坏：user 有 %s 而 admin 无", p)
		}
		if has(RoleViewer, p) && !has(RoleUser, p) {
			t.Fatalf("单调性破坏：viewer 有 %s 而 user 无", p)
		}
	}
	// viewer=只读档的存在意义：写面能力空集。
	if got := PermissionsOf(RoleViewer); len(got) != 0 {
		t.Fatalf("viewer 应零能力: %v", got)
	}
	// admin=全集。
	if got := PermissionsOf(RoleAdmin); len(got) != len(perms) {
		t.Fatalf("admin 应全集: %d != %d", len(got), len(perms))
	}
	// user=业务写面三件，管理面五件不入。
	for _, p := range []Permission{PermSessionWrite, PermApprovalDecide, PermCredentialWrite} {
		if !Can(RoleUser, p) {
			t.Fatalf("user 应有 %s", p)
		}
	}
	for _, p := range []Permission{PermSettingsWrite, PermTeamManage, PermUserManage, PermPluginManage, PermAuditRead} {
		if Can(RoleUser, p) {
			t.Fatalf("user 不应有管理面 %s", p)
		}
	}
}

func TestRBACDefaultDeny(t *testing.T) {
	// 未知角色按 anonymous 收敛（宁紧勿松）。
	if Can("ghost", PermSessionWrite) || Can("", PermAuditRead) {
		t.Fatal("未知/空角色应全拒")
	}
	if Can(RoleAnonymous, PermSessionWrite) {
		t.Fatal("anonymous 应零能力")
	}
	// PermissionsOf 返回副本：外部改写不得污染单源。
	got := PermissionsOf(RoleAdmin)
	got[0] = "hacked"
	if Can(RoleAdmin, "hacked") || !Can(RoleAdmin, allPermissions[0]) {
		t.Fatal("矩阵单源被外部改写污染")
	}
}

func TestValidGlobalRole(t *testing.T) {
	for _, r := range []string{RoleAdmin, RoleUser, RoleViewer} {
		if !ValidGlobalRole(r) {
			t.Fatalf("%s 应合法", r)
		}
	}
	for _, r := range []string{RoleAnonymous, "owner", "", "ADMIN"} {
		if ValidGlobalRole(r) {
			t.Fatalf("%s 应拒（anonymous 是不可指派的收敛值；大小写敏感）", r)
		}
	}
}

func TestRoleOfAcceptsViewer(t *testing.T) {
	if got := roleOf(jwt.MapClaims{"role": RoleViewer}, "fb"); got != RoleViewer {
		t.Fatalf("viewer claim 应原样解析: %s", got)
	}
	if got := roleOf(jwt.MapClaims{"role": "ghost"}, "fb"); got != RoleAnonymous {
		t.Fatalf("词表外应收敛 anonymous: %s", got)
	}
}
