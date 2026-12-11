package repo

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/oekit/gormx"
	ekiterrors "github.com/oekit/pkg/errors"

	"git.enjoye.top/enjoydream/bianque/internal/tenantpolicy"
	"gorm.io/gorm"
)

// 租户行级安全（RLS）基座 —— 批次三百八十三（P0 纵深防御第一步）。
//
// **定位**：RLS 是**纵深防御**（不是补现存漏洞）——应用层过滤已被实弹证明会漏
// （§8.21.7 memory_search 跨队泄漏）。本文件提供**机制 + 策略安装 + 启用/停用 +
// 剧场检测**，不自动启用、不改任何既有读写路径。
//
// **三个不可省的约束**（都写进函数契约，不靠自觉）：
//
//  1. **GUC 必须在事务内写**。PG 的 `set_config(name, value, is_local=true)` 在
//     事务块外**静默退化为会话级设置**（只发一条 WARNING，不报错）⇒ 该值留在
//     连接池的连接上 ⇒ **被下一个借用者读到 = 跨租户泄漏**。故本包只导出
//     自带事务的 `InTenantContext` 作为安全入口。
//  2. **未设上下文 = 读不到行**（fail-closed）。策略表达式一律经
//     `NULLIF(current_setting(...), '')` 归一 ⇒ 「未设置」与「空串」两种形态
//     收敛成同一个"无上下文" ⇒ 比较恒不真。
//  3. **启用是显式运维动作**，且在**当前角色会绕过 RLS 时拒绝执行**
//     （superuser / BYPASSRLS / 表 owner 未 FORCE）——否则就是「以为有防护、
//     其实没有」的剧场。

// TenantContext 一次读操作的租户上下文（对应 PG 会话 GUC）。
type TenantContext struct {
	// UserID 当前身份（username / creator）。空 = 无身份上下文。
	UserID string
	// TeamID 当前**会话的**团队 slug（记忆面用；其余面用成员关系判定）。
	TeamID string
	// ShareToken 活跃分享令牌（分享链接读会话用）。
	ShareToken string
	// IsAdmin 当前是否 admin（admin 恒可见，与应用层前置短路一致）。
	IsAdmin bool
}

// TenantRLSStatus 租户 RLS 的现状快照（CLI status 与门禁报告用）。
type TenantRLSStatus struct {
	// Supported 当前方言是否支持 RLS（仅 PG）。
	Supported bool
	// Role 当前连接角色。
	Role string
	// RoleSuperuser 当前角色是否 superuser（**永远绕过 RLS**）。
	RoleSuperuser bool
	// RoleBypassRLS 当前角色是否带 BYPASSRLS 属性。
	RoleBypassRLS bool
	// ScopedTables 库里含 team_id 列的表（真实 schema，非登记清单）。
	ScopedTables []string
	// RegisteredTables 策略注册表登记的表。
	RegisteredTables []string
	// UnregisteredTables 含 team_id 却未登记 ⇒ **无任何策略保护**。
	UnregisteredTables []string
	// PoliciesInstalled 已装策略的表。
	PoliciesInstalled []string
	// PoliciesMissing 应装未装的表。
	PoliciesMissing []string
	// EnabledTables 已启用 RLS 的表。
	EnabledTables []string
	// ForcedTables 已 FORCE 的表（owner 也受策略约束）。
	ForcedTables []string
	// Effective 策略是否**真的会生效**（角色不绕过 + 有策略 + 已启用）。
	Effective bool
	// Verdict 人读结论。
	Verdict string
}

// isPostgres 方言判定（RLS 是 PG 独有特性；SQLite 无等价能力 ⇒ 全部空操作）。
func isPostgres(db *gorm.DB) bool {
	return db != nil && db.Dialector != nil && db.Name() == "postgres"
}

// adminValue admin 标志的 GUC 取值（只认 "on"；其余一律非 admin）。
func adminValue(isAdmin bool) string {
	if isAdmin {
		return "on"
	}
	return ""
}

// SetTenantContext 在**事务内**写入租户上下文 GUC（PG only；SQLite 空操作）。
//
// ⚠️ **必须在事务内调用**（见文件头约束 1）：在事务块外调用会让
// `set_config(..., is_local=true)` 静默退化为会话级设置 ⇒ 污染连接池。
// 安全入口是 `InTenantContext`（自带事务）；直接调用本函数的调用方必须自备
// 事务句柄。
//
// 返回值语义：**空上下文不写 GUC 的「缺省」而是写空串**，读取侧再经
// NULLIF 归一 ⇒ 两种形态行为一致（见 tenantpolicy 包注释）。
func SetTenantContext(ctx context.Context, tx *gorm.DB, tc TenantContext) error {
	if tx == nil {
		return ekiterrors.New("设置租户上下文失败: 事务句柄为空")
	}
	if !isPostgres(tx) {
		return nil
	}
	sets := []struct{ name, value string }{
		{tenantpolicy.GUCTeam, tc.TeamID},
		{tenantpolicy.GUCUser, tc.UserID},
		{tenantpolicy.GUCAdmin, adminValue(tc.IsAdmin)},
		{tenantpolicy.GUCShareToken, tc.ShareToken},
	}
	for _, s := range sets {
		var got string
		if err := tx.WithContext(ctx).Raw("SELECT set_config(?, ?, true)", s.name, s.value).Scan(&got).Error; err != nil {
			return ekiterrors.Wrapf(err, "设置租户上下文 %s 失败", s.name)
		}
	}
	return nil
}

// clearTenantContext 把租户上下文 GUC 清成空串（事务内）。
//
// 兜底用途：若上下文以会话级形态落到了连接上（事务外误调用），提交后该值仍
// 留在连接上 ⇒ 下一个借用者会带着**上一个租户的身份**读数据。提交前清空 ⇒
// 泄漏面退化为「读不到行」（fail-closed）而不是「读到别人的行」（泄漏）。
func clearTenantContext(ctx context.Context, tx *gorm.DB) error {
	if !isPostgres(tx) {
		return nil
	}
	for _, name := range []string{
		tenantpolicy.GUCTeam, tenantpolicy.GUCUser,
		tenantpolicy.GUCAdmin, tenantpolicy.GUCShareToken,
	} {
		var got string
		if err := tx.WithContext(ctx).Raw("SELECT set_config(?, ?, true)", name, "").Scan(&got).Error; err != nil {
			return ekiterrors.Wrapf(err, "清空租户上下文 %s 失败", name)
		}
	}
	return nil
}

// InTenantContext 在**自带事务**的上下文里跑 fn（租户 RLS 的安全入口）。
//
// 事务边界由本函数拥有 ⇒ `set_config(..., is_local=true)` 一定在事务内生效
// ⇒ 提交/回滚时 GUC 自动释放 ⇒ **连接池不残留任何租户痕迹**。
//
// fn 收到的是带租户上下文的事务句柄；fn 内所有查询都受 RLS 策略约束
// （未启用策略时无行为变化）。
func InTenantContext(ctx context.Context, db *gorm.DB, tc TenantContext, fn func(tx *gorm.DB) error) error {
	if db == nil {
		return ekiterrors.New("租户上下文事务失败: 数据库句柄为空")
	}
	return gormx.InTransactionContext(ctx, db, func(tx *gorm.DB) error {
		if err := SetTenantContext(ctx, tx, tc); err != nil {
			return err
		}
		defer func() { _ = clearTenantContext(ctx, tx) }()
		return fn(tx)
	})
}

// TenantScopedTables 列出库里**含 team_id 列**的表（真实 schema，非登记清单）。
//
// 单源 = 真实 schema ⇒ 新表自动入面（登记清单是**策略选择**，不是**表发现**）。
// SQLite 无此能力 ⇒ 返回 (nil, nil)。
func TenantScopedTables(ctx context.Context, db *gorm.DB) ([]string, error) {
	if !isPostgres(db) {
		return nil, nil
	}
	var tables []string
	err := db.WithContext(ctx).Raw(
		`SELECT table_name FROM information_schema.columns
		 WHERE table_schema = current_schema() AND column_name = 'team_id'
		 ORDER BY table_name`).Scan(&tables).Error
	if err != nil {
		return nil, ekiterrors.Wrap(err, "发现租户表失败")
	}
	return tables, nil
}

// tableExists 表是否存在（PG information_schema）。
func rlsTableExists(ctx context.Context, db *gorm.DB, table string) (bool, error) {
	var n int64
	err := db.WithContext(ctx).Raw(
		`SELECT count(*) FROM information_schema.tables
		 WHERE table_schema = current_schema() AND table_name = ?`, table).Scan(&n).Error
	if err != nil {
		return false, ekiterrors.Wrapf(err, "探测表 %s 失败", table)
	}
	return n > 0, nil
}

// InstallTenantPolicies 幂等安装租户策略（PG only）。
//
// **每表四条策略**（读面一条 + 写面三条放行）：
//
//   - SELECT：可见性表达式（**这才是租户隔离的落点**）
//   - INSERT / UPDATE / DELETE：`true` 放行（写面治理仍归应用层，v1 不收窄）
//
// ⚠️ **为什么写面必须显式放行**：PG 的规则是「RLS 启用后，某命令若没有任何
// 适用策略 ⇒ **该命令被拒绝**」（不是"不受限"）。只装一条 FOR SELECT 策略 ⇒
// INSERT/UPDATE/DELETE 全被拒（真 PG 实弹："new row violates row-level security
// policy"）⇒ 启用即把应用打瘫。写面显式放行 ⇒ 启用不改变任何写行为。
//
// 幂等：同名策略走 ALTER POLICY，不存在才 CREATE（不先 DROP 再 CREATE——
// 那会在两条语句之间留一个无保护窗口）。
//
// 返回实际安装/更新的表名列表。
func InstallTenantPolicies(ctx context.Context, db *gorm.DB) ([]string, error) {
	if !isPostgres(db) {
		return nil, nil
	}
	installed := make([]string, 0, len(tenantpolicy.Policies()))
	for _, p := range tenantpolicy.Policies() {
		readExpr, err := tenantpolicy.UsingExpr(p.Table, p.Shape)
		if err != nil {
			return nil, err
		}
		ok, err := rlsTableExists(ctx, db, p.Table)
		if err != nil {
			return nil, err
		}
		if !ok {
			// 表还没建（AutoMigrate 未跑）⇒ 跳过；迁移在 AutoMigrate 之后执行，
			// 正常路径下表必在。跳过不静默吞：status 会把「应装未装」列出来。
			continue
		}
		ident := tenantpolicy.QuoteIdent(p.Table)
		stmts := []struct {
			name string
			sql  string
		}{
			{tenantpolicy.PolicyName(p.Table), fmt.Sprintf(
				"CREATE POLICY %s ON %s FOR SELECT TO PUBLIC USING (%s)",
				tenantpolicy.QuoteIdent(tenantpolicy.PolicyName(p.Table)), ident, readExpr)},
			{tenantpolicy.PolicyNameInsert(p.Table), fmt.Sprintf(
				"CREATE POLICY %s ON %s FOR INSERT TO PUBLIC WITH CHECK (%s)",
				tenantpolicy.QuoteIdent(tenantpolicy.PolicyNameInsert(p.Table)), ident, tenantpolicy.WriteOpenExpr)},
			{tenantpolicy.PolicyNameUpdate(p.Table), fmt.Sprintf(
				"CREATE POLICY %s ON %s FOR UPDATE TO PUBLIC USING (%s) WITH CHECK (%s)",
				tenantpolicy.QuoteIdent(tenantpolicy.PolicyNameUpdate(p.Table)), ident,
				tenantpolicy.WriteOpenExpr, tenantpolicy.WriteOpenExpr)},
			{tenantpolicy.PolicyNameDelete(p.Table), fmt.Sprintf(
				"CREATE POLICY %s ON %s FOR DELETE TO PUBLIC USING (%s)",
				tenantpolicy.QuoteIdent(tenantpolicy.PolicyNameDelete(p.Table)), ident, tenantpolicy.WriteOpenExpr)},
		}
		for _, st := range stmts {
			has, err := rlsPolicyExists(ctx, db, p.Table, st.name)
			if err != nil {
				return nil, err
			}
			stmt := st.sql
			if has {
				// 已存在 ⇒ 改表达式（ALTER POLICY 不能改命令类型，故按命令分别处理）。
				stmt = rlsAlterPolicySQL(p.Table, st.name, readExpr)
			}
			if err := db.WithContext(ctx).Exec(stmt).Error; err != nil {
				return nil, ekiterrors.Wrapf(err, "安装策略 %s 失败", st.name)
			}
		}
		installed = append(installed, p.Table)
	}
	return installed, nil
}

// rlsPolicyExists 策略是否已存在。
func rlsPolicyExists(ctx context.Context, db *gorm.DB, table, policy string) (bool, error) {
	var n int64
	err := db.WithContext(ctx).Raw(
		`SELECT count(*) FROM pg_policies WHERE schemaname = current_schema() AND tablename = ? AND policyname = ?`,
		table, policy).Scan(&n).Error
	if err != nil {
		return false, ekiterrors.Wrapf(err, "探测策略 %s 失败", policy)
	}
	return n > 0, nil
}

// rlsAlterPolicySQL 已存在策略的改写语句（幂等重装走这条）。
func rlsAlterPolicySQL(table, policy, readExpr string) string {
	ident := tenantpolicy.QuoteIdent(table)
	pol := tenantpolicy.QuoteIdent(policy)
	switch policy {
	case tenantpolicy.PolicyName(table):
		return fmt.Sprintf("ALTER POLICY %s ON %s USING (%s)", pol, ident, readExpr)
	case tenantpolicy.PolicyNameInsert(table):
		return fmt.Sprintf("ALTER POLICY %s ON %s WITH CHECK (%s)", pol, ident, tenantpolicy.WriteOpenExpr)
	case tenantpolicy.PolicyNameUpdate(table):
		return fmt.Sprintf("ALTER POLICY %s ON %s USING (%s) WITH CHECK (%s)",
			pol, ident, tenantpolicy.WriteOpenExpr, tenantpolicy.WriteOpenExpr)
	case tenantpolicy.PolicyNameDelete(table):
		return fmt.Sprintf("ALTER POLICY %s ON %s USING (%s)", pol, ident, tenantpolicy.WriteOpenExpr)
	default:
		return fmt.Sprintf("ALTER POLICY %s ON %s USING (%s)", pol, ident, readExpr)
	}
}

// EnableTenantRLS 启用租户表的 RLS（含 FORCE ⇒ 表 owner 也受策略约束）。
//
// **拒绝在会绕过 RLS 的角色下执行**：当前角色是 superuser / 带 BYPASSRLS 时，
// 启用等于「以为有防护、其实策略一条都不生效」⇒ 直接报错，不给假绿。
func EnableTenantRLS(ctx context.Context, db *gorm.DB) ([]string, error) {
	if !isPostgres(db) {
		return nil, nil
	}
	st, err := InspectTenantRLS(ctx, db)
	if err != nil {
		return nil, err
	}
	if st.RoleSuperuser || st.RoleBypassRLS {
		return nil, ekiterrors.Newf(
			"拒绝启用：当前角色 %q %s ⇒ 永远绕过行级安全（启用后策略一条都不生效，"+
				"属'以为有防护其实没有'的剧场）；请改用非 superuser、无 BYPASSRLS 的应用角色",
			st.Role, bypassReason(st))
	}
	enabled := make([]string, 0, len(st.RegisteredTables))
	for _, t := range st.RegisteredTables {
		ident := tenantpolicy.QuoteIdent(t)
		for _, stmt := range []string{
			fmt.Sprintf("ALTER TABLE %s ENABLE ROW LEVEL SECURITY", ident),
			fmt.Sprintf("ALTER TABLE %s FORCE ROW LEVEL SECURITY", ident),
		} {
			if err := db.WithContext(ctx).Exec(stmt).Error; err != nil {
				return nil, ekiterrors.Wrapf(err, "启用 RLS（%s）失败", t)
			}
		}
		enabled = append(enabled, t)
	}
	return enabled, nil
}

// DisableTenantRLS 停用租户表的 RLS（策略保留，enable 可再开）。
func DisableTenantRLS(ctx context.Context, db *gorm.DB) ([]string, error) {
	if !isPostgres(db) {
		return nil, nil
	}
	st, err := InspectTenantRLS(ctx, db)
	if err != nil {
		return nil, err
	}
	disabled := make([]string, 0, len(st.RegisteredTables))
	for _, t := range st.RegisteredTables {
		stmt := fmt.Sprintf("ALTER TABLE %s DISABLE ROW LEVEL SECURITY", tenantpolicy.QuoteIdent(t))
		if err := db.WithContext(ctx).Exec(stmt).Error; err != nil {
			return nil, ekiterrors.Wrapf(err, "停用 RLS（%s）失败", t)
		}
		disabled = append(disabled, t)
	}
	return disabled, nil
}

// bypassReason 角色绕过 RLS 的原因（人读）。
func bypassReason(st TenantRLSStatus) string {
	switch {
	case st.RoleSuperuser:
		return "是超级用户"
	case st.RoleBypassRLS:
		return "带 BYPASSRLS 属性"
	default:
		return "以表 owner 身份连接且未 FORCE"
	}
}

// roleInfo 当前连接角色的属性（探测用）。
type roleInfo struct {
	Role         string
	RolSuperuser bool
	RolBypassRLS bool
}

// rlsTableState 单表的 RLS 开关状态（探测用）。
type rlsTableState struct {
	Relname             string
	Relrowsecurity      bool
	Relforcerowsecurity bool
}

// TenantRLSStatus 采集租户 RLS 现状 + **剧场检测**。
//
// 剧场检测的四问：① 角色会绕过吗（superuser / BYPASSRLS）② 策略装齐了吗
// ③ RLS 启用了吗 ④ FORCE 了吗（owner 也要受约束）——任一为否 ⇒ 策略不生效。
func InspectTenantRLS(ctx context.Context, db *gorm.DB) (TenantRLSStatus, error) {
	st := TenantRLSStatus{}
	if !isPostgres(db) {
		st.Verdict = "当前方言不是 PostgreSQL ⇒ 无行级安全（租户隔离仍由应用层 WHERE 承担）"
		return st, nil
	}
	st.Supported = true
	st.RegisteredTables = tenantpolicy.Tables()

	var ri roleInfo
	if err := db.WithContext(ctx).Raw(
		`SELECT current_user AS role, r.rolsuper AS rol_superuser, r.rolbypassrls AS rol_bypassrls
		 FROM pg_roles r WHERE r.rolname = current_user`).Scan(&ri).Error; err != nil {
		return st, ekiterrors.Wrap(err, "探测当前角色失败")
	}
	st.Role = ri.Role
	st.RoleSuperuser = ri.RolSuperuser
	st.RoleBypassRLS = ri.RolBypassRLS

	scoped, err := TenantScopedTables(ctx, db)
	if err != nil {
		return st, err
	}
	st.ScopedTables = scoped

	// 未登记 = 含 team_id 却无策略保护（**保护缺口，必须可见**）。
	registered := map[string]bool{}
	for _, t := range st.RegisteredTables {
		registered[t] = true
	}
	for _, t := range scoped {
		if !registered[t] {
			st.UnregisteredTables = append(st.UnregisteredTables, t)
		}
	}

	// 策略装没装。
	var installed []string
	if err := db.WithContext(ctx).Raw(
		`SELECT DISTINCT tablename FROM pg_policies WHERE schemaname = current_schema()`).Scan(&installed).Error; err != nil {
		return st, ekiterrors.Wrap(err, "读取策略清单失败")
	}
	have := map[string]bool{}
	for _, t := range installed {
		have[t] = true
	}
	for _, t := range st.RegisteredTables {
		if have[t] {
			st.PoliciesInstalled = append(st.PoliciesInstalled, t)
		} else {
			st.PoliciesMissing = append(st.PoliciesMissing, t)
		}
	}

	// RLS 开关 + FORCE。
	var states []rlsTableState
	if err := db.WithContext(ctx).Raw(
		`SELECT c.relname AS relname, c.relrowsecurity AS relrowsecurity,
		        c.relforcerowsecurity AS relforcerowsecurity
		 FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		 WHERE n.nspname = current_schema() AND c.relkind = 'r'`).Scan(&states).Error; err != nil {
		return st, ekiterrors.Wrap(err, "读取 RLS 开关失败")
	}
	for _, s := range states {
		if !registered[s.Relname] {
			continue
		}
		if s.Relrowsecurity {
			st.EnabledTables = append(st.EnabledTables, s.Relname)
		}
		if s.Relforcerowsecurity {
			st.ForcedTables = append(st.ForcedTables, s.Relname)
		}
	}

	st.Effective, st.Verdict = rlsVerdict(st)
	return st, nil
}

// rlsVerdict 剧场检测结论：策略**是否真的会生效**。
//
// 判定链（任一为否 ⇒ 不生效，理由逐条给出，不给"看起来没事"的模糊结论）：
// 角色绕过 → 策略缺失 → RLS 未启用 → FORCE 缺失 → 才算真的生效。
func rlsVerdict(st TenantRLSStatus) (bool, string) {
	if st.RoleSuperuser || st.RoleBypassRLS {
		return false, fmt.Sprintf("策略不会生效：当前角色 %q %s ⇒ 永远绕过行级安全", st.Role, bypassReason(st))
	}
	if len(st.UnregisteredTables) > 0 {
		return false, fmt.Sprintf("策略不会生效：含 team_id 但未登记的表无保护（%s）", joinNames(st.UnregisteredTables))
	}
	if len(st.PoliciesMissing) > 0 {
		return false, fmt.Sprintf("策略不会生效：策略未装齐（%s）", joinNames(st.PoliciesMissing))
	}
	if len(st.EnabledTables) == 0 {
		return false, "策略不会生效：RLS 尚未启用（启用是显式运维动作）"
	}
	if len(st.EnabledTables) < len(st.RegisteredTables) {
		return false, fmt.Sprintf("策略不会生效：RLS 只启用了部分表（已启用 %d / 登记 %d）",
			len(st.EnabledTables), len(st.RegisteredTables))
	}
	if len(st.ForcedTables) < len(st.EnabledTables) {
		return false, fmt.Sprintf("策略不会生效：部分表未 FORCE（表 owner 仍绕过）——已 FORCE %d / 已启用 %d",
			len(st.ForcedTables), len(st.EnabledTables))
	}
	return true, fmt.Sprintf("策略生效：角色 %q 不绕过，策略已装齐并启用（%d 张表）", st.Role, len(st.EnabledTables))
}

// sortStrings 排序辅助（报告输出稳定）。
func sortStrings(in []string) []string {
	out := append([]string{}, in...)
	sort.Strings(out)
	return out
}

// joinNames 拼名字（报告输出）。
func joinNames(in []string) string { return strings.Join(sortStrings(in), ", ") }
