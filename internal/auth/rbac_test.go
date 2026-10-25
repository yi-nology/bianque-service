// rbac 权限矩阵钉测（批次二百六十七）：单调性（admin ⊇ user ⊇ viewer）、缺省拒绝、
// 词表校验、roleOf 收编 viewer。矩阵是安全评审的对照物——改动必须过本钉测。
//
// ⚠️ **批次四百三十八：矩阵从「装饰性单源」接上执行体**，判据随之从「角色→权限集合」
// 升级为「**写类能力集**」与「**只读档推导**」：
//   - viewer 不再是「零能力」而是「零**写类**能力」（它持 platform.read 只读面）——
//     只读档的定义是「能力集不含任何写类能力」，这正是矩阵可推导的形态；
//   - anonymous 不再是「零能力」而是「仅建会话能力」（隔离面产品语义的真实事实）。
package auth

import (
	"testing"

	"github.com/golang-jwt/jwt/v4"
)

// writePermsOf 角色持有的写类能力集（测试侧复刻矩阵口径的只读视图）。
func writePermsOf(role string) []Permission {
	var out []Permission
	for _, p := range PermissionsOf(role) {
		for _, w := range writePermissions {
			if p == w {
				out = append(out, p)
				break
			}
		}
	}
	return out
}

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
	// viewer=只读档的存在意义：**零写类能力**（持读面能力——只读不是「什么都不能看」）。
	if got := writePermsOf(RoleViewer); len(got) != 0 {
		t.Fatalf("viewer 应零写类能力: %v", got)
	}
	if !Can(RoleViewer, PermPlatformRead) {
		t.Fatal("viewer 应持平台读面能力（只读档≠无能力）")
	}
	// admin=全集。
	if got := PermissionsOf(RoleAdmin); len(got) != len(perms) {
		t.Fatalf("admin 应全集: %d != %d", len(got), len(perms))
	}
	// user=业务写面三件 + 平台读面 + 建团；管理写面（设置/凭证管辖/用户/插件/审计）不入。
	for _, p := range []Permission{PermSessionWrite, PermApprovalDecide, PermCredentialWrite, PermPlatformRead, PermTeamManage} {
		if !Can(RoleUser, p) {
			t.Fatalf("user 应有 %s", p)
		}
	}
	for _, p := range []Permission{PermSettingsWrite, PermCredentialManage, PermUserManage, PermPluginManage, PermAuditRead} {
		if Can(RoleUser, p) {
			t.Fatalf("user 不应有管理面 %s", p)
		}
	}
	// 域能力（批次四百四十）：全部 admin 专属——「分域」是为了让安全评审能逐域回答
	// 「谁能改技能库 / 谁能读诊断包」，**不是**为了下放（今天全 admin 专属）。
	// ⚠️ 将来若要把某域下放给 user 档，只改矩阵这一处即可，**不改 handler**。
	for _, p := range []Permission{
		PermExpertManage, PermSkillManage, PermMcpManage, PermMemoryManage,
		PermEvalManage, PermLoopbackManage, PermCredentialOAuth, PermProbeExecute,
		PermSettingsRead, PermFeedbackRead, PermWebhookRead, PermTeamRead,
		PermDiagnosticsRead,
	} {
		if !Can(RoleAdmin, p) {
			t.Fatalf("admin 应有域能力 %s", p)
		}
		if Can(RoleUser, p) || Can(RoleViewer, p) || Can(RoleAnonymous, p) {
			t.Fatalf("域能力 %s 今天应 admin 专属", p)
		}
	}
}

// TestRBACWriteClassSubset 写类词表是全集的子集，且每条写类能力至少被一个角色持有
// （无人持有 = 该能力词永远不生效 = 装饰词）。
func TestRBACWriteClassSubset(t *testing.T) {
	inAll := map[Permission]bool{}
	for _, p := range allPermissions {
		inAll[p] = true
	}
	for _, w := range writePermissions {
		if !inAll[w] {
			t.Fatalf("写类能力 %s 不在 allPermissions（全集与写类词表漂移）", w)
		}
		held := false
		for _, role := range []string{RoleAdmin, RoleUser, RoleViewer, RoleAnonymous} {
			if Can(role, w) {
				held = true
				break
			}
		}
		if !held {
			t.Fatalf("写类能力 %s 无任何角色持有（装饰词）", w)
		}
	}
	// 全集里的每条能力都必须有人持有（含读类）。
	for _, p := range allPermissions {
		held := false
		for _, role := range []string{RoleAdmin, RoleUser, RoleViewer, RoleAnonymous} {
			if Can(role, p) {
				held = true
				break
			}
		}
		if !held {
			t.Fatalf("能力 %s 无任何角色持有（装饰词）", p)
		}
	}
}

// TestWriteBlocked 只读档写面全禁（矩阵派生，非硬编码 role==viewer）。
func TestWriteBlocked(t *testing.T) {
	if !WriteBlocked(RoleViewer) {
		t.Fatal("viewer 写面应全禁")
	}
	if WriteBlocked(RoleAdmin) || WriteBlocked(RoleUser) {
		t.Fatal("admin/user 不应有写面阻断")
	}
	// 匿名档豁免（其写面由 anon 配额闸治理）——但它只持建会话一项能力。
	if WriteBlocked(RoleAnonymous) {
		t.Fatal("匿名档不应被只读写闸拦（隔离面产品语义）")
	}
	// 未知角色 = 零能力 ⇒ 按只读档处理（fail-closed）。
	if !WriteBlocked("ghost") {
		t.Fatal("未知角色应按只读档处理（宁紧勿松）")
	}
	// ⚠️ **空角色 = 匿名档**（批次四百三十八）：鉴权关闭且请求不带 Bearer 时，中间件
	// 根本不注入角色上下文 ⇒ 取值空串 ⇒ 它就是匿名档 ⇒ 匿名提问（建会话）不得被
	// 只读闸误杀（否则隔离面的产品语义回归）。
	if WriteBlocked("") {
		t.Fatal("空角色（鉴权关闭态的匿名档）不应被只读写闸拦")
	}
	if HasWriteCapability(RoleViewer) {
		t.Fatal("viewer 不应有写类能力")
	}
}

func TestRBACDefaultDeny(t *testing.T) {
	// 未知角色按 anonymous 收敛（宁紧勿松）。
	if Can("ghost", PermSessionWrite) || Can("", PermAuditRead) {
		t.Fatal("未知/空角色应全拒")
	}
	// anonymous：零**读面**能力（平台读面须登录），但持建会话能力（隔离面产品语义——
	// 匿名提问=建会话是既有事实，矩阵必须陈述事实而非记成空集）。
	if Can(RoleAnonymous, PermPlatformRead) || Can(RoleAnonymous, PermAuditRead) {
		t.Fatal("anonymous 不应有读面能力")
	}
	if !Can(RoleAnonymous, PermSessionWrite) {
		t.Fatal("anonymous 应持建会话能力（矩阵陈述事实）")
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

func TestResolveRoleOverride(t *testing.T) {
	// nil 覆盖：claim 原语义（零开销）。
	a := &Authenticator{}
	if got := a.resolveRole("alice", RoleUser); got != RoleUser {
		t.Fatalf("nil 覆盖应原样: %s", got)
	}
	// 覆盖钩子：claim=user 被 DB 视角 viewer 改写（批272 即时吊销核心链路）。
	a.SetRoleOverride(func(username, claimRole string) string {
		if username == "alice" {
			return RoleViewer
		}
		return claimRole
	})
	if got := a.resolveRole("alice", RoleUser); got != RoleViewer {
		t.Fatalf("覆盖应生效: %s", got)
	}
	if got := a.resolveRole("bob", RoleUser); got != RoleUser {
		t.Fatalf("未命中应保持 claim: %s", got)
	}
	// 空 sub（匿名）不触发覆盖。
	a.SetRoleOverride(func(string, string) string { return RoleAdmin })
	if got := a.resolveRole("", RoleAnonymous); got != RoleAnonymous {
		t.Fatalf("匿名不应触发覆盖: %s", got)
	}
}
