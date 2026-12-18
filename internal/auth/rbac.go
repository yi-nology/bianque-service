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

import (
	gxrbac "github.com/oagentkit/guardx/rbac"
)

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
	//
	// ⚠️ **伞只给「天然跨域」的端点**（如一键诊断包 = 会话/事件/工具/主机跨域聚合）。
	// 单域端点必须声明**自己的域能力词**——否则「谁能改技能库」「谁能读诊断包」
	// 全部塌缩成一句「admin 能」，安全评审就问不出更细的问题。批次四百四十补齐
	// 30 个管理面端点的域能力词后，伞在 handler 层的使用被**例外清单**钉死
	// （internal/tooling/rbaccheck 的 umbrella 判据）：新增端点用伞必须登记理由。
	PermAdminManage Permission = "admin.manage"

	// PermConsoleTerminal 控制台**页面终端**面（批次四百五十五）：在浏览器里操作
	// 一条本机 PTY 会话（扁鹊服务端 shell）。
	// 持档：admin。⚠️ 单列一条而不是复用 PermAdminManage：终端面给的是**服务端
	// shell 权限**——比「读设置/装插件」重一个量级（拿到它等于在服务端拿到一个
	// 受限 shell）。若并进管理伞，将来「谁能改技能库」与「谁能拿服务端 shell」
	// 就塌缩成同一句话，安全评审问不出更细的问题。
	PermConsoleTerminal Permission = "console.terminal"

	// PermConsoleWorkspace 控制台**工作区**面（批次四百五十五）：浏览会话诊断
	// 目标主机的文件系统（目录列举 + 文件只读）。
	// 持档：admin|user（**不含 viewer**）。
	//
	// ⭐ 为什么单列一条而不是并进 PermPlatformRead：并进去的话，「谁能看平台
	// 数据」与「谁能看目标机文件」塌缩成同一句话，安全评审问不出更细的问题。
	// 为什么不给 viewer：viewer 的语义是「只看平台数据，不碰运维对象」——
	// 主机文件浏览属于探查运维对象。
	//
	// ⚠️ 本能力是**只读**能力（浏览/读文件），不列入写类能力词表。
	PermConsoleWorkspace Permission = "console.workspace"

	// ── 域能力（批次四百四十：把剩余 30 个管理面端点按域接到精确能力词）──
	//
	// 为什么分域：矩阵的价值是**单源可审计**——安全评审要能问出「谁能改技能库 /
	// 谁能改 MCP 启停 / 谁能读诊断包 / 谁能跑评测」，而不是只得到一句「admin 能」。
	// 全部 admin 专属域**今天同档**（admin），但**词必须分开**——分词是「将来可
	// 下放单域」（如给平台运维 skill.manage 而非全 admin）的前提。
	//
	// 读面分两类：**平台读**（PermPlatformRead，登录档可见）与**管理面读**
	// （settings.read / feedback.read / webhook.read / team.read / diagnostics.read，
	// admin 专属）。其余读面（团队过滤/凭证可见性/隔离面）由资源归属判定承担，
	// 不入矩阵——矩阵重复表达只会制造第二个事实源。
	//
	// 「manage」= 该域的**管理面**（含其读面，与 PermUserManage 同款约定）；
	// 「read」= 纯读面（该域只读，不含任何变更动作）。

	// PermExpertManage 专家管理面（启停/技能绑定/全量重载/新建）。持档：admin。
	PermExpertManage Permission = "expert.manage"
	// PermPackManage 领域包管理面（新建包：写 experts/<name>/pack.yaml + 触发全量重载）。
	// 持档：admin。⚠️ **单列一条而不是复用 PermExpertManage**：领域包是**独立资产类型**
	// （内容单源在 hub 仓、专家只是包里的一个成员），把"谁能建包"与"谁能改专家"塌缩成
	// 同一句话，安全评审问不出"这个人在资产面上到底能造什么"。
	PermPackManage Permission = "pack.manage"
	// PermSkillManage 技能管理面（模式/内容/生成）。持档：admin。
	PermSkillManage Permission = "skill.manage"
	// PermMcpManage MCP 管理面（server 清单/启停/治理/探针）。持档：admin。
	PermMcpManage Permission = "mcp.manage"
	// PermMemoryManage 记忆管理面（事实卡裁决/画像生成/画像笔记）。持档：admin。
	PermMemoryManage Permission = "memory.manage"
	// PermEvalManage 评测管理面（运行集增删查/取消）。持档：admin。
	PermEvalManage Permission = "eval.manage"
	// PermRunnerManage 执行机器管理面（Runner 登记/改配/删除/名册）。持档：admin。
	// ⚠️ 单列一条而不是复用 PermProbeExecute：Runner 是**执行供给侧**（谁提供算力），
	// 探针是**对目标发起动作**——安全评审要能分开问「谁能扩缩执行面」与「谁能实调目标」。
	PermRunnerManage Permission = "runner.manage"
	// PermSandboxManage 沙箱管理面（状态/活跃会话/自检/回收/销毁）。持档：admin。
	// ⚠️ 与 PermRunnerManage 分开：Runner 是算力供给侧登记，沙箱是隔离执行环境
	//（自检会真实起会话/跑命令/销毁）——安全评审须能分开问「谁能碰沙箱运行时」。
	PermSandboxManage Permission = "sandbox.manage"
	// PermRsiManage RSI 改进任务管理面（提议/推进/发布/回滚）。持档：admin。
	// ⚠️ 单列一条而不是复用 PermEvalManage：评测是**度量入口**，RSI 是**按度量改资产**
	// （推进到发布/回滚会改变线上行为）——两者不同性质，评审要能分开授权。
	PermRsiManage Permission = "rsi.manage"
	// PermKnowledgeManage 知识文档管理面（文档 CRUD/审核批准写回/驳回）。持档：admin。
	// ⚠️ 与 PermMemoryManage 分开：知识是**共享语料**（会进检索面影响所有会话），
	// 记忆是**按主体的事实卡**——污染面不同，评审要能分开问。
	PermKnowledgeManage Permission = "knowledge.manage"
	// PermLoopbackManage IM 回环自测面（注入/出箱读）。持档：admin。
	PermLoopbackManage Permission = "loopback.manage"
	// PermCredentialOAuth 凭证 OAuth 授权发起面（第三方 IdP 授权 URL 的签发）。
	// 持档：admin。⚠️ 与 PermCredentialManage 分开：授权发起=对外发起一次
	// 第三方授权流（会产出在途授权 URL），与「改删启停凭证条目」不同性质。
	PermCredentialOAuth Permission = "credential.oauth"
	// PermProbeExecute 实调探针面（对真实主机/链节点发起真实执行并取回输出）。
	// 持档：admin。⚠️ 单列一条：探针**会对真实系统产生动作**（批次一百六十的
	// 安全评测据此把「试调」提到 admin 面）——与「读」不同级，不能混进读面词。
	PermProbeExecute Permission = "probe.execute"
	// PermSettingsRead 设置读面（LLM 配置/治理阈值/模型策略）。持档：admin。
	// ⚠️ 与 PermSettingsWrite 分开：读设置面会看到**模型凭据形态的配置**
	// （base_url/模型名/供应商），与「改设置」不同性质。
	PermSettingsRead Permission = "settings.read"
	// PermFeedbackRead 反馈读面（诊断质量反馈）。持档：admin。
	PermFeedbackRead Permission = "feedback.read"
	// PermFeedbackTriage 反馈治理面（status/assignee/备注；0.11.0 LoopForge triage 对齐）。持档：admin。
	PermFeedbackTriage Permission = "feedback.triage"
	// PermWebhookRead 事件源读面（webhook 事件记录）。持档：admin。
	PermWebhookRead Permission = "webhook.read"
	// PermTeamRead 团队名册读面（全团队列表）。持档：admin。
	PermTeamRead Permission = "team.read"
	// PermDiagnosticsRead 售后诊断包读面（跨域快照）。持档：admin。
	// ⚠️ 诊断包含主机/工具/会话信息 ⇒ 敏感度高于普通读面，故单列。
	PermDiagnosticsRead Permission = "diagnostics.read"
	// PermReportRead 运营报表读面（效能/成本/档位分布聚合）。持档：admin。
	// ⚠️ 与 PermSettingsRead 分开：设置读面是**配置形态**，报表是**全平台行为聚合**
	// （含各 creator/token/成本）——数据敏感面不同，评审要能分开授权。
	PermReportRead Permission = "report.read"
	// PermAssetScopeSelf 本人可用面（批次六百二十六）：按用户启停插件的**自助收窄**。
	// 持档：admin/user。⚠️ 单列而不是复用 expert/mcp/plugin manage：本能力只作用于
	// **自己的可用面**、只做减法（不能越权打开管理员关掉的东西）——与"改全局资产"
	// 不同性质，安全评审要能分开问。
	PermAssetScopeSelf Permission = "asset_scope.self"
	// PermAssetScopeManage 用户可用面天花板（管理员按用户设禁用集）。持档：admin。
	// ⚠️ 与 PermUserManage 分开：它改的是"这个用户能看到哪些插件"，不是账号本身。
	PermAssetScopeManage Permission = "asset_scope.manage"
)

// allPermissions 词表全集（钉测遍历用；新增权限必须入集）。
var allPermissions = []Permission{
	PermPlatformRead, PermSessionWrite, PermApprovalDecide, PermSettingsWrite,
	PermCredentialWrite, PermCredentialManage, PermTeamManage, PermUserManage,
	PermPluginManage, PermAuditRead, PermAdminManage,
	// 域能力（批次四百四十）
	PermExpertManage, PermSkillManage, PermPackManage, PermMcpManage, PermMemoryManage,
	PermEvalManage, PermLoopbackManage, PermCredentialOAuth, PermProbeExecute,
	PermRunnerManage, PermSandboxManage, PermRsiManage, PermKnowledgeManage,
	PermSettingsRead, PermFeedbackRead, PermFeedbackTriage, PermWebhookRead, PermTeamRead,
	PermDiagnosticsRead, PermReportRead,
	PermAssetScopeSelf, PermAssetScopeManage,
	// 控制台终端面（批次四百五十五）：admin 专属（服务端 shell 权限）。
	PermConsoleTerminal,
	// 控制台工作区面（批次四百五十五）：admin|user（主机文件只读浏览）。
	PermConsoleWorkspace,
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
	// 域能力里的**变更面**（批次四百四十）；「read」类不在本表
	// ——只读档的判定=能力集不含本表任一项 ⇒ 写面全禁。
	PermExpertManage, PermSkillManage, PermPackManage, PermMcpManage, PermMemoryManage,
	PermEvalManage, PermLoopbackManage, PermCredentialOAuth, PermProbeExecute,
	PermFeedbackTriage,
	// 沙箱管理面（自检起会话/销毁会话，按定义是写类能力）。
	PermSandboxManage,
	// 用户资产作用域（批次六百二十六）：两层写面都是"变更我的/他人的可用面"。
	PermAssetScopeSelf, PermAssetScopeManage,
	// 控制台终端面（批次四百五十五）：shell 权限**按定义就是写类能力**——
	// 不入本表的话，「只读档 = 能力集不含任一写类能力」这条派生式就漏了它
	// （将来若有档位只持 terminal，会被判成只读档）。
	PermConsoleTerminal,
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
// 矩阵内核单源 = oagentkit/guardx/rbac.Matrix（guardx#175 下沉，批次五百六十九收编：
// fail-closed 查表 / 只读档由写面推导 / 规范序列化快照全在上游，且带契约测试）。
// 本文件只保留**词表与产品语义**（Permission 类型、角色常量、匿名档写面豁免）。
var rolePermissions = gxrbac.Matrix{
	RoleAdmin: matrixOf(allPermissions...),
	RoleUser: matrixOf(
		PermPlatformRead, PermSessionWrite, PermApprovalDecide, PermCredentialWrite,
		PermAssetScopeSelf,
		PermTeamManage,
		// 控制台工作区面（批次四百五十五）：主机文件只读浏览（admin 独占的 shell 面不给）。
		PermConsoleWorkspace,
	),
	RoleViewer:    matrixOf(PermPlatformRead),
	RoleAnonymous: matrixOf(PermSessionWrite),
}

// matrixOf 把类型化能力词表转成上游 Matrix 的行形态（字符串键空间）。
func matrixOf(perms ...Permission) []string {
	out := make([]string, len(perms))
	for i, p := range perms {
		out[i] = string(p)
	}
	return out
}

// writeFaceMap 写类能力词的集合视图（上游 ReadOnly 的入参形态；每次调用重建一次，
// 词表是编译期常量，成本可忽略）。
func writeFaceMap() map[string]bool {
	m := make(map[string]bool, len(writePermissions))
	for _, p := range writePermissions {
		m[string(p)] = true
	}
	return m
}

// Can 矩阵查表（未知角色按 anonymous 收敛——roleOf 同款宁紧勿松纪律）。
// 查表内核 = 上游 Matrix.Can（fail-closed：矩阵外没有能力）。
func Can(role string, p Permission) bool {
	return rolePermissions.Can(role, string(p))
}

// LintMatrix 矩阵自检（批次五百九十一）：机制 = 上游 rbac.Matrix.Lint，
// 事实（消费点/角色词表/层级）由宿主注入——上游不知道我们的能力词在哪被消费、
// 角色叫什么，这三件都是宿主资产。
//
// 门禁侧（internal/tooling/rbaccheck）只做「Finding → 违反」的渲染映射，
// 不再各自维护单调性/词表闭合的判定实现。
func LintMatrix(opts gxrbac.LintOptions) []gxrbac.Finding {
	return rolePermissions.Lint(opts)
}

// PermissionsOf 角色能力全集（观测/钉测面；返回副本防外部改写单源）。
func PermissionsOf(role string) []Permission {
	src := rolePermissions[role]
	out := make([]Permission, len(src))
	for i, p := range src {
		out[i] = Permission(p)
	}
	return out
}

// HasWriteCapability 角色是否持有任一写类能力（只读档判定面；矩阵派生）。
// 推导内核 = 上游 Matrix.ReadOnly 的取反（判据方向：writing face 声明决定只读，
// nil/空写面集合 ⇒ 一律只读——fail-closed 与上游同向）。
func HasWriteCapability(role string) bool {
	return !rolePermissions.ReadOnly(role, writeFaceMap())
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

// MatrixSnapshot 角色→能力矩阵只读快照（门禁与安全评审消费面；**不暴露矩阵本体**，
// 防外部改写单源）。
//
// 用途：让 internal/tooling/rbaccheck 门禁直接消费**本包的事实源**，而不是在门禁
// 里复刻一份矩阵（复刻 = 第二个事实源 = 漂移）。批次四百三十八。
func MatrixSnapshot() map[string][]Permission {
	out := make(map[string][]Permission, len(rolePermissions))
	for role, perms := range rolePermissions {
		cp := make([]Permission, len(perms))
		for i, p := range perms {
			cp[i] = Permission(p)
		}
		out[role] = cp
	}
	return out
}
