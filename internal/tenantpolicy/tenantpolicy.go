// Package tenantpolicy 租户可见性策略注册表 —— PostgreSQL 行级安全（RLS）的单一真源。
//
// **为什么必须有这个包**（批次三百八十三，P0 纵深防御第一步）：本仓的租户列
// `team_id` 是**字符串**（团队 slug = bq_team.slug），不是数字；更关键的是
// **空串在不同表里语义不同**，且**模型注释与读面代码不一致**：
//
//   - bq_session：空 = **个人私有**（仅 creator 可见）——列表过滤
//     `creator = ? OR team_id IN ?`（repo/repo_session.go:356）
//   - bq_memory_atom：空 = **global**（全员可召回）——但它的团队维度来自
//     **会话**（sess.TeamID）而非查看者所属团队
//   - bq_chain_template / bq_eval_set / bq_alert_route / bq_webhook_source /
//     bq_automation / bq_im_channel / bq_ticket_source：空 = **全局行**，
//     读面 `identity.TeamRowVisible` = `teamID == "" || mine[teamID]`
//     ⇒ **空行对所有登录成员可见**（模型注释写的「空=全局仅 admin」说的是
//     **写面**语义 `EntryTeamWriteAllowed`，不是读面）
//   - bq_credential：可见性主判据是 **scope 三档**，team_id 仅在 scope=team 时有意义
//
// ⇒ **均匀策略在本仓 schema 上是灾难性的**：在 bq_session 上套
// "team_id = ” OR team_id = 本团" 会让**全体用户的个人会话互相可见**
// （个人会话的 team_id 恒为空）。照抄 PostgREST 式均匀 RLS 会把个人私有面变公共面。
//
// 因此本包**逐表登记可见性形状**（Shape），由形状渲染成 PG 的 USING 表达式。
// 形状集合是**闭集**——渲染器只认已定义形状，拼不出更宽松的表达式；表清单是
// **手写登记**，由 architecture-check 的 tenant_gate 登记面三条（模型 ↔
// docs/tenant_tables.txt）与 manifest_sync_test（清单 ↔ 本注册表）反向核对
// （含 TeamID 字段的模型必须在本表命中，否则门禁红）。
//
// **v1 范围：只覆盖读面**（策略为 FOR SELECT）。理由不是省事，是三条实测约束：
//
//  1. **写面语义与读面不同构**（写面「全局行仅 admin」读面「全局行人人可见」），
//     用读面表达式做 WITH CHECK 会让**成员写不了本队全局行**（把应用层放开的
//     面收窄 ⇒ 制造新故障）；而放开的写面在应用层已有守卫（EntryTeamWriteAllowed）。
//  2. **RETURNING 面**：PG 对带 RETURNING 的写命令套用 SELECT 策略 ⇒ 读面策略
//     会影响 `Create`/`Updates` 的回读（后台任务更新他人会话时回读被滤 ⇒ 行数
//     变 0 ⇒ 静默行为变化）。
//  3. **上下文尚未逐调用点传播**（未设 GUC ⇒ fail-closed ⇒ 读不到行）。
//
// ⇒ 写面纵深防御是**独立一批**；启用（enable）也不在任何部署里自动发生——
// 必须先完成上下文传播，否则启用即读空。
package tenantpolicy

import (
	"fmt"

	ekiterrors "github.com/oekit/pkg/errors"
)

// Shape 租户可见性形状（闭集）。每种形状对应本仓一类**读面**可见性规则。
type Shape int

const (
	// ShapeMemberOrGlobal 读面：全局行（team_id = ''）人人可见；挂团行仅本队成员可见。
	// 覆盖入口平面七表（链模板 / 评测集 / 告警路由 / webhook 源 / 自动化 /
	//	// IM 通道 / 工单源）——它们的读面逐字同款 `TeamRowVisible`。
	ShapeMemberOrGlobal Shape = iota + 1

	// ShapeSession 读面：本人恒可见；挂团行本队成员可见；**活跃分享豁免**
	// （bq_session_share 未撤销行 ⇒ 分享链接对任何身份可读）。
	ShapeSession Shape = iota + 1

	// ShapeSessionTeam 读面：全局行人人可见；挂团行限**当前会话的团队**
	// （记忆召回的团队维度来自会话行 sess.TeamID，不是查看者所属团队）。
	ShapeSessionTeam Shape = iota + 1

	// ShapeCredentialScope 读面：scope 三档（global 全见 / team 限本队成员 /
	// user 限 creator）。team_id 仅在 scope=team 时有意义。
	ShapeCredentialScope Shape = iota + 1

	// ShapeOwnerOrTeam 读面：本人恒可见；挂团行本队成员可见。=ShapeSession 去掉
	// 分享豁免（需求无分享语义）。首住户 bq_requirement（M1b 需求域）。
	ShapeOwnerOrTeam Shape = iota + 1

	// ShapeAdminOnly 读面：仅管理员可见（目录型全局登记面）。
	// 首住户 bq_runner（M3-A 执行机器：管理面 admin-only，心跳是机器通道不落身份桶；
	// 表带 owner/team_id 描述字段但不构成「本人/本队可读」语义）。
	ShapeAdminOnly Shape = iota + 1
)

// String 形状的可读名（CLI 报告与门禁报错用）。
func (s Shape) String() string {
	switch s {
	case ShapeMemberOrGlobal:
		return "member-or-global"
	case ShapeSession:
		return "session"
	case ShapeSessionTeam:
		return "session-team"
	case ShapeCredentialScope:
		return "credential-scope"
	case ShapeOwnerOrTeam:
		return "owner-or-team"
	case ShapeAdminOnly:
		return "admin-only"
	default:
		return fmt.Sprintf("unknown(%d)", int(s))
	}
}

// GUC 名（PG 会话级自定义变量）。由 repo 层在**事务内** SET LOCAL 写入。
//
// ⚠️ **空值写空串、不省略**：读取侧一律经 NULLIF(..., ”) 归一
// （见 sqlTeam 等）——`current_setting(x, true)` 在 GUC 未设置时返回 NULL、
// 设成空串时返回 ”，**两种形态都得收敛成同一个"无上下文"**。PG 对
// 「本会话从未设置过的自定义 GUC」返回 NULL 还是 ” 随版本与触碰历史而变
// （一旦被 SET 过再 RESET，值是 ” 而非 NULL）⇒ 依赖它做判定 = 依赖一个
// 不可靠前提。
const (
	// GUCTeam 当前**会话的团队** slug（记忆面用；其他面用成员关系判定）。
	GUCTeam = "app.team_id"
	// GUCUser 当前身份（username / creator）。
	GUCUser = "app.user_id"
	// GUCAdmin 当前是否 admin（值 "on" / "off"）。未设置 = 非 admin。
	GUCAdmin = "app.is_admin"
	// GUCShareToken 当前活跃分享令牌（分享链接读会话用）。
	GUCShareToken = "app.share_token"
)

// SQL 片段：读取 GUC 并把「无上下文」归一成 NULL（比较恒不真 ⇒ fail-closed）。
const (
	sqlTeam  = "NULLIF(current_setting('" + GUCTeam + "', true), '')"
	sqlUser  = "NULLIF(current_setting('" + GUCUser + "', true), '')"
	sqlAdmin = "current_setting('" + GUCAdmin + "', true)"
	sqlShare = "NULLIF(current_setting('" + GUCShareToken + "', true), '')"
)

// memberExists 挂团行的成员关系子查询（镜像应用层 `mine[teamID]`）。
//
// 成员源 = bq_team_member（repo/repo_team.go:106-114 TeamSlugsOf）⇒ 策略
// **复现应用层行为**，含其「建团者无成员行 ⇒ 看不到本队资源」的后果
// （TeamSvc.Create 不插成员行）。该表**不含 team_id 列** ⇒ 不在租户表面内
// ⇒ 不会被 RLS 自身过滤 ⇒ 子查询看得见全部成员行。
func memberExists(table string) string {
	return fmt.Sprintf(
		"EXISTS (SELECT 1 FROM bq_team_member m WHERE m.team_slug = %s.team_id AND m.username = %s)",
		table, sqlUser)
}

// Policy 一张表的 RLS 读面策略。
type Policy struct {
	// Table 表名（PG 小写表名）。
	Table string
	// Shape 可见性形状。
	Shape Shape
}

// registry 逐表形状登记（**手写登记 = 需门禁反向核对**，见 manifest_sync_test.go）。
//
// 语义来源逐条对应**应用层真实过滤**（不是模型注释——注释在「空串」上写的是
// 写面语义，与读面不一致）：
//
//	bq_session         creator=我 OR team_id IN 我队 + 活跃分享豁免 → Session
//	bq_memory_atom     team_id IN ('', **会话的** team)            → SessionTeam
//	bq_memory_subject_page 同上（画像按队分页，注入面与事实卡**同一口径**）
//	bq_chain_template  TeamRowVisible：空恒可见 / 挂团限成员       → MemberOrGlobal
//	bq_eval_set        同上                                        → MemberOrGlobal
//	bq_alert_route     同上                                        → MemberOrGlobal
//	bq_webhook_source  同上                                        → MemberOrGlobal
//	bq_automation      同上                                        → MemberOrGlobal
//	bq_im_channel      同上                                        → MemberOrGlobal
//	bq_ticket_source   同上                                        → MemberOrGlobal
//	bq_credential      scope 三档                                  → CredentialScope
var registry = []Policy{
	{Table: "bq_session", Shape: ShapeSession},
	{Table: "bq_memory_atom", Shape: ShapeSessionTeam},
	// 画像页（批次三百八十九按队分页）：**与事实卡同一口径** ✓ ——
	// 注入面同时取这两张表 ✓ ⇒ 两面口径必须一致 ✓，
	// 否则画像会把事实卡那面挡住的队事实带进来 ✓（跨队泄漏 ✓）。
	{Table: "bq_memory_subject_page", Shape: ShapeSessionTeam},
	{Table: "bq_chain_template", Shape: ShapeMemberOrGlobal},
	{Table: "bq_eval_set", Shape: ShapeMemberOrGlobal},
	{Table: "bq_alert_route", Shape: ShapeMemberOrGlobal},
	{Table: "bq_webhook_source", Shape: ShapeMemberOrGlobal},
	{Table: "bq_automation", Shape: ShapeMemberOrGlobal},
	{Table: "bq_im_channel", Shape: ShapeMemberOrGlobal},
	{Table: "bq_ticket_source", Shape: ShapeMemberOrGlobal},
	{Table: "bq_credential", Shape: ShapeCredentialScope},
	{Table: "bq_requirement", Shape: ShapeOwnerOrTeam},
	// 需求自动派发触发配置（LoopForge「LOOP 触发」对齐）：全局行人人可见、团队行限本队成员。
	{Table: "bq_requirement_trigger", Shape: ShapeMemberOrGlobal},
	// 0.23 项目空间：creator 自有 + team_id 共享（可见性形状同需求域）。
	{Table: "bq_project", Shape: ShapeOwnerOrTeam},
	// M3-A 执行机器：管理面 admin-only（app 层 service 守卫 + RLS 双保险）。
	{Table: "bq_runner", Shape: ShapeAdminOnly},
}

// Policies 返回登记的全部策略（副本，调用方不得改）。
func Policies() []Policy {
	out := make([]Policy, len(registry))
	copy(out, registry)
	return out
}

// Tables 返回登记的全部表名（副本）。
func Tables() []string {
	out := make([]string, 0, len(registry))
	for _, p := range registry {
		out = append(out, p.Table)
	}
	return out
}

// UsingExpr 渲染某表某形状的 USING 表达式（读面）。
//
// ⚠️ 外层列一律**用表名限定**（`bq_session.team_id`）：策略里的 EXISTS 子查询
// 也有 team_id 之类列，不限定会按 PG 的名字解析规则先绑内层表 ⇒ 取错列。
func UsingExpr(table string, s Shape) (string, error) {
	switch s {
	case ShapeMemberOrGlobal:
		// 全局行（team_id = ''）人人可见；挂团行本队成员可见。
		return fmt.Sprintf("(%s = 'on' OR %s.team_id = '' OR %s)",
			sqlAdmin, table, memberExists(table)), nil
	case ShapeSession:
		// 本人恒可见（个人会话的 team_id 恒为空——**不写 team_id = '' 分支**，
		// 那正是「全体个人会话互相可见」的泄漏形态）；挂团行本队成员可见；
		// 活跃分享豁免（分享链接对任何身份可读）。
		//
		// ⚠️ 分享行的关联键是**业务会话 ID**（bq_session_share.session_id 是
		// varchar 的 SessionID），**不是主键 id**（bigint）——写错会得到
		// "operator does not exist: character varying = bigint"（真 PG 实弹）。
		return fmt.Sprintf(
			"(%s = 'on' OR %s.creator = %s OR %s OR EXISTS ("+
				"SELECT 1 FROM bq_session_share sh WHERE sh.session_id = %s.session_id "+
				"AND sh.revoked_at IS NULL AND sh.token = %s))",
			sqlAdmin, table, sqlUser, memberExists(table), table, sqlShare), nil
	case ShapeSessionTeam:
		// 全局行人人可见；挂团行限**当前会话的团队**。
		return fmt.Sprintf("(%s = 'on' OR %s.team_id = '' OR %s.team_id = %s)",
			sqlAdmin, table, table, sqlTeam), nil
	case ShapeCredentialScope:
		// scope 三档：global 全见 / team 限本队成员 / user 限 creator。
		// ⚠️ scope=team 的 team_id 由规整入口保证非空（normalizeScope）。
		return fmt.Sprintf(
			"(%s = 'on' OR %s.scope = 'global' "+
				"OR (%s.scope = 'team' AND %s) "+
				"OR (%s.scope = 'user' AND %s.creator = %s))",
			sqlAdmin, table, table, memberExists(table), table, table, sqlUser), nil
	case ShapeOwnerOrTeam:
		// 本人恒可见 + 挂团行本队成员可见（无分享豁免）。
		return fmt.Sprintf("(%s = 'on' OR %s.creator = %s OR %s)",
			sqlAdmin, table, sqlUser, memberExists(table)), nil
	case ShapeAdminOnly:
		// 目录型全局登记面：仅管理员可读；写面由应用层 admin 守卫管辖。
		return fmt.Sprintf("(%s = 'on')", sqlAdmin), nil
	default:
		return "", ekiterrors.Newf("未定义的租户可见性形状: %d（表 %s）", int(s), table)
	}
}

// PolicyName 读面策略名（同一表重复安装时按名覆盖，幂等）。
func PolicyName(table string) string { return table + "_tenant_isolation" }

// 写面策略名（三个命令各一条——**PG 的策略名按表唯一**，不能共用一条 FOR ALL）。
//
// ⚠️ **PG 的实测规则（本批踩到，务必记住）**：RLS 启用后，**某命令若没有任何
// 适用策略，该命令被直接拒绝**（不是"不受限"）。⇒ 只装一条 FOR SELECT 策略
// ⇒ INSERT/UPDATE/DELETE **全部被拒**（实测报错 "new row violates row-level
// security policy"）。所以"v1 只做读面"必须**显式**给写命令各装一条
// 放行策略，否则启用即把应用打瘫。
const (
	// WriteOpenExpr 写面放行表达式：写面治理仍由应用层负责
	// （EntryTeamWriteAllowed / normalizeScope 等），v1 的 RLS **不收窄写面**。
	WriteOpenExpr = "true"
)

// PolicyNameInsert 写面放行策略名（INSERT）。
func PolicyNameInsert(table string) string { return table + "_tenant_insert_open" }

// PolicyNameUpdate 写面放行策略名（UPDATE）。
func PolicyNameUpdate(table string) string { return table + "_tenant_update_open" }

// PolicyNameDelete 写面放行策略名（DELETE）。
func PolicyNameDelete(table string) string { return table + "_tenant_delete_open" }

// QuoteIdent PG 标识符引号（表名来自登记常量，仍走引号转义防注入）。
func QuoteIdent(name string) string {
	out := make([]byte, 0, len(name)+2)
	out = append(out, '"')
	for i := 0; i < len(name); i++ {
		if name[i] == '"' {
			out = append(out, '"')
		}
		out = append(out, name[i])
	}
	out = append(out, '"')
	return string(out)
}
