// rbac 全局角色权限矩阵单源（批次二百六十七，企业级 P0）。
//
// 边界声明：本文件只管**全局角色**（admin|user|viewer|anonymous）的能力面；团队
// 维度角色（owner|admin|member）的判定单源在 service.TeamSvc（IsOwner/IsTeamAdmin/
// IsMember），两层正交——全局 viewer 即使身为团队长也不可写（全局闸先行）。
//
// 执行面单点：viewer 的写闸挂在 run_http.go 中间件（viewerWriteBlocked 谓词），
// 不逐 handler 埋点（写面端点 50+，逐个埋必然漏）；admin 专属面由 handler 层
// requireAdmin 守卫（既有语义不变）。矩阵的价值=单源可审计：安全评审对照本表
// 即可穷举角色能力，钉测锁死单调性（admin ⊇ user ⊇ viewer）。
package auth

// RoleViewer 只读账户档（批次二百六十七新增）：可读一切其身份可见的读面，
// 任何写操作（POST/PUT/DELETE，豁免表除外）一律 403。企业「给某组人只读」诉求档。
const RoleViewer = "viewer"

// Permission 能力词表（点分两段；写入面动作。读面不入矩阵——requireLogin/
// 隔离面/团队过滤已有单源，矩阵重复表达只会制造两个事实源）。
type Permission string

const (
	PermSessionWrite    Permission = "session.write"     // 建会话/发消息/取消/挂团
	PermApprovalDecide  Permission = "approval.decide"   // 审批决策
	PermSettingsWrite   Permission = "settings.write"    // 设置写面（治理/LLM/模型策略）
	PermCredentialWrite Permission = "credential.write"  // 凭证录入/改删/启停/作用域
	PermTeamManage      Permission = "team.manage"       // 团队建删改（全局档；队内管理另见团队角色）
	PermUserManage      Permission = "user.manage"       // 用户角色变更/邀请码
	PermPluginManage    Permission = "plugin.manage"     // 插件装卸/启停
	PermAuditRead       Permission = "audit.read"        // 审计面查询（access_log/audit_log）
)

// allPermissions 词表全集（钉测遍历用；新增权限必须入集）。
var allPermissions = []Permission{
	PermSessionWrite, PermApprovalDecide, PermSettingsWrite, PermCredentialWrite,
	PermTeamManage, PermUserManage, PermPluginManage, PermAuditRead,
}

// rolePermissions 角色→能力矩阵（单源）。缺省拒绝：未列出的 (role,perm) 一律 false。
//   - admin：全集。
//   - user：业务写面（会话/审批/凭证——凭证 user 档自建系批次二百四十一既有下放）；
//     管理写面（设置/团队/用户/插件/审计）不入。
//   - viewer：空集（只读档的存在意义）。
//   - anonymous：空集（匿名提问走 anon 配额闸而非会话写权限——匿名可建会话是
//     auth.isolation 的既有产品语义，不经本矩阵，见 viewerWriteBlocked 注释）。
var rolePermissions = map[string][]Permission{
	RoleAdmin: allPermissions,
	RoleUser: {
		PermSessionWrite, PermApprovalDecide, PermCredentialWrite,
	},
	RoleViewer:  {},
	RoleAnonymous: {},
}

// Can 矩阵查表（未知角色按 anonymous 收敛——roleOf 同款宁紧勿松纪律）。
func Can(role string, p Permission) bool {
	for _, have := range rolePermissions[role] {
		if have == p {
			return true
		}
	}
	return false
}

// PermissionsOf 角色能力全集（观测/钉测面；返回副本防外部改写单源）。
func PermissionsOf(role string) []Permission {
	src := rolePermissions[role]
	out := make([]Permission, len(src))
	copy(out, src)
	return out
}

// ValidGlobalRole 全局角色词表校验（SetRole 写面用；anonymous 不可指派——
// 它是「无身份」的收敛值而非可授予的档位）。
func ValidGlobalRole(role string) bool {
	return role == RoleAdmin || role == RoleUser || role == RoleViewer
}
