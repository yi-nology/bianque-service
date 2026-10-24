// rbac 全局角色能力矩阵单源（批次二百六十七，企业级 P0；批次四百三十八「声明面
// 接上执行体」）。
//
// 边界声明：本文件只管**全局角色**（admin|user|viewer|anonymous）的能力面；团队
// 维度角色（owner|admin|member）的判定单源在 service.TeamSvc（IsOwner/IsTeamAdmin/
// IsMember），两层正交——全局 viewer 即使身为团队长也不可写（全局闸先行）。
//
// ⚠️ **批次四百三十八：矩阵此前是「装饰性单源」**。本文件声明了 8 条能力词，但
// 生产代码**零消费**（只有 rbac_test.go 引用它）。真实执行面是另外三套并行机制：
// requireAdmin（角色字面量比较）、requireLogin（角色字面量比较）、viewerWriteBlocked
// （档位闸）。⇒ 「安全评审对照本表即可穷举角色能力」这句话此前是**假的**：表与执行面
// 之间没有任何关联，表可以无声漂移——新增一条能力词 ⇒ 零效果；把端点从 admin 面挪走
// ⇒ 表不变 ⇒ 评审看不出来。这正是本仓反复记录的「声明面 ≠ 执行面」族的权限面实例。
//
// 本批把矩阵接上执行体（四处）：
//
//  1. requireAdmin ⇒ Can(role, PermAdminManage)（矩阵派生，行为等价）；
//  2. requireLogin ⇒ Can(role, PermPlatformRead)（同上）；
//  3. Viewer.Admin()/LoggedIn() ⇒ 同上（服务层能力面）；
//  4. viewerWriteBlocked ⇒ WriteBlocked(role)：**只读档由矩阵推导**——能力集不含
//     任何写类权限的档位一律写面全禁（不是硬编码「role==viewer」）；匿名档例外，
//     它的写面由 anon 配额闸治理（见下）。
//
// 并新增 internal/tooling/rbaccheck 门禁钉死「矩阵不得退化为装饰品」：每条能力词
// 必须在生产代码有消费点、矩阵单调、角色词表闭合、写类能力必须有人持有、handler 层
// 不得再出现裸角色比较。
package auth

// RoleViewer 只读账户档（批次二百六十七新增）：可读一切其身份可见的读面，
// 任何写操作（POST/PUT/DELETE，豁免表除外）一律 403。企业「给某组人只读」诉求档。
const RoleViewer = "viewer"

// Permission 能力词表（点分两段；读面 + 写入面动作）。
//
// 读面只有两条：platform.read（登录态可见的平台读面）与 audit.read（审计面查询）。
// 其余读面（团队过滤/凭证可见性/隔离面）由资源归属判定承担，不入矩阵——矩阵重复
// 表达只会制造第二个事实源。
type Permission string

const (
	// PermPlatformRead 平台读面（登录态可见；requireLogin 的执行面）。
	// 持档：admin|user|viewer（viewer 的存在意义就是可读不可写）。
	PermPlatformRead Permission = "platform.read"
	// PermSessionWrite 会话写面（建会话/发消息/取消/挂团）。
	// 持档：admin|user|anonymous。
	//
	// ⚠️ **anonymous 持档是本批的矩阵修正**（批次二百三十八口径复述）：匿名提问
	// = 建会话是 isolation 的既有产品语义，此前矩阵把 anonymous 记成「空集」——
	// 那是对**角色能力**的误述（能力事实上存在，只是配额面另治）。矩阵必须**陈述
	// 事实**：匿名能建会话。写面闸（WriteBlocked）对匿名档显式豁免——匿名的写面由
	// anon 配额闸（identity.AnonIdentity / anon_quota）治理，不在本矩阵。
	PermSessionWrite Permission = "session.write"
	// PermApprovalDecide 审批决策。持档：admin|user（viewer 不决策）。
	PermApprovalDecide Permission = "approval.decide"
	// PermSettingsWrite 设置写面（治理/LLM/模型策略）。持档：admin。
	PermSettingsWrite Permission = "settings.write"
	// PermCredentialWrite 凭证**自建**（scope=user 的个人凭证；team 档的成员判定与
	// global 档的管理判定在服务层，归属面不归本矩阵）。持档：admin|user。
	PermCredentialWrite Permission = "credential.write"
	// PermCredentialManage 凭证**管理面**（改删启停他人凭证/重同步）。
	// 持档：admin。⚠️ 与 PermCredentialWrite 分开是本批新增：自建 ≠ 管辖，
	// 合并成一个词会让「user 可写凭证」被读成「user 可管他人凭证」。
	PermCredentialManage Permission = "credential.manage"
	// PermTeamManage 团队**建**（队内成员增删改归 TeamSvc 的归属判定——那是**队内
	// 角色**维度，与本矩阵正交，见文件头边界声明）。
	// 持档：admin|user。
	//
	// ⚠️ **持档按现实登记**（批次四百三十八）：建团此前是 requireLogin（登录档即可
	// 建团），**不是** admin 专属。旧注释写「全局档」+ admin 独占，是**矩阵与实现
	// 分家**的实例——本批按现实登记（零行为变更），而不是照注释改实现。
	// 「建团是否应收紧为 admin 专属」是产品治理决策（留台账挂账，非本批范围）。
	PermTeamManage Permission = "team.manage"
	// PermUserManage 用户管理面（角色变更/停用/邀请码/名册）。持档：admin。
	PermUserManage Permission = "user.manage"
	// PermPluginManage 插件装卸/启停。持档：admin。
	PermPluginManage Permission = "plugin.manage"
	// PermAuditRead 审计面查询（audit_log/access_log）。持档：admin。
	PermAuditRead Permission = "audit.read"
	// PermAdminManage 管理面伞（requireAdmin 的执行面 = 全部管理面）。
	// 持档：admin。⚠️ 单列一条「伞」而不是让 requireAdmin 比对角色字面量，是为了让
	// 「管理面」也进矩阵——否则矩阵与执行面之间仍然缺一条连线（伞权限是那根线）。
	PermAdminManage Permission = "admin.manage"
)

// allPermissions 词表全集（钉测遍历用；新增权限必须入集）。
var allPermissions = []Permission{
	PermPlatformRead, PermSessionWrite, PermApprovalDecide, PermSettingsWrite,
	PermCredentialWrite, PermCredentialManage, PermTeamManage, PermUserManage,
	PermPluginManage, PermAuditRead, PermAdminManage,
}

// writePermissions 写类能力词表（allPermissions 的子集声明）。
//
// **只读档判定（WriteBlocked）= 能力集不含本表任一项** ⇒ 写面全禁。这让「只读」
// 成为矩阵的**推导结果**而非硬编码档位名——新增一个只读档位时自动继承写面全禁。
//
// ⚠️ 本表与 allPermissions 的关系由钉测守住（写 ⊆ 全集；每条写类能力至少被一个
// 角色持有——否则该能力词永远不生效 = 装饰）。
var writePermissions = []Permission{
	PermSessionWrite, PermApprovalDecide, PermSettingsWrite, PermCredentialWrite,
	PermCredentialManage, PermTeamManage, PermUserManage, PermPluginManage,
	PermAdminManage,
}

// rolePermissions 角色→能力矩阵（单源）。缺省拒绝：未列出的 (role,perm) 一律 false。
//   - admin：全集。
//   - user：业务写面（会话/审批决策/凭证自建）+ 平台读面 + 建团；管理写面（设置/
//     团队队内/用户/插件/审计/凭证管辖）不入。
//   - viewer：仅平台读面（只读档的存在意义）。
//   - anonymous：仅建会话能力（隔离面产品语义；其写面配额由 anon 配额闸治理）。
//
// ⚠️ **单调性**：admin ⊇ user ⊇ viewer（钉测钉死）。anonymous 与 viewer **不可比**
// （匿名有建会话能力而无读面）——这是事实，不是建模失误。
var rolePermissions = map[string][]Permission{
	RoleAdmin: allPermissions,
	RoleUser: {
		PermPlatformRead, PermSessionWrite, PermApprovalDecide, PermCredentialWrite,
		PermTeamManage,
	},
	RoleViewer:    {PermPlatformRead},
	RoleAnonymous: {PermSessionWrite},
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

// HasWriteCapability 角色是否持有任一写类能力（只读档判定面；矩阵派生）。
func HasWriteCapability(role string) bool {
	for _, have := range rolePermissions[role] {
		for _, w := range writePermissions {
			if have == w {
				return true
			}
		}
	}
	return false
}

// WriteBlocked 写面档位闸（矩阵派生；批次四百三十八）。
//
// 语义：**只读档写面全禁**。判定 = 能力集不含任何写类能力（不是硬编码 role==viewer
// ——新增只读档位自动继承）。匿名档豁免：它的写面由 anon 配额闸治理（isolation 的
// 既有产品语义），且匿名档只持建会话一项能力，压根不构成「只读档」。
//
// ⚠️ 本闸是**纵深网**而非唯一闸：端点级的能力判定走 requirePerm/requireAdmin/
// requireLogin（均已矩阵派生）。本闸兜住「尚未逐端点接线的写面」——新增端点漏接线
// 时它仍拦得住只读档。
func WriteBlocked(role string) bool {
	if role == RoleAnonymous || role == "" {
		// 匿名档：写面配额另治（见 PermSessionWrite 注释）。
		// ⚠️ **空角色同匿名档**（批次四百三十八）：鉴权关闭且请求不带 Bearer 时，
		// 中间件**根本不注入角色上下文** ⇒ 取值是空串 ⇒ 它就是匿名档。
		// ⇒ 若空角色不被豁免，匿名提问（建会话）会被只读闸误杀（产品语义回归）。
		return false
	}
	return !HasWriteCapability(role)
}

// ValidGlobalRole 全局角色词表校验（SetRole 写面用；anonymous 不可指派——
// 它是「无身份」的收敛值而非可授予的档位）。
func ValidGlobalRole(role string) bool {
	return role == RoleAdmin || role == RoleUser || role == RoleViewer
}

// AllPermissions 能力词表全集副本（门禁/评审遍历用；副本防外部改写单源）。
func AllPermissions() []Permission {
	out := make([]Permission, len(allPermissions))
	copy(out, allPermissions)
	return out
}

// WritePermissions 写类能力词表副本（只读档判定的依据；门禁遍历用）。
func WritePermissions() []Permission {
	out := make([]Permission, len(writePermissions))
	copy(out, writePermissions)
	return out
}

// MatrixSnapshot 角色→能力矩阵只读快照（门禁与安全评审消费面；**不暴露矩阵本体**，
// 防外部改写单源）。
//
// 用途：让 internal/tooling/rbaccheck 门禁直接消费**本包的事实源**，而不是在门禁
// 里复刻一份矩阵（复刻 = 第二个事实源 = 漂移）。批次四百三十八。
func MatrixSnapshot() map[string][]Permission {
	out := make(map[string][]Permission, len(rolePermissions))
	for role, perms := range rolePermissions {
		cp := make([]Permission, len(perms))
		copy(cp, perms)
		out[role] = cp
	}
	return out
}
