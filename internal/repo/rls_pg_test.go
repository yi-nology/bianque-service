package repo_test

// 租户行级安全（RLS）的**真 PostgreSQL 实证**（批次三百八十三，P0 纵深防御第一步）。
//
// 本文件是 P0 判据的核心：**证明机制真的咬得住**，而不是只证明「代码能编译」。
// 四条实证：
//  1. **跨租户读被阻断**：以非 superuser 角色连接，设 A 团上下文 ⇒ 只看得见 A 团
//     与本人创建的会话，看不见 B 团的。
//  2. **个人私有面没被全局化**：team_id 为空的会话（别人的个人会话）**看不见**
//     ——这正是「均匀策略」会踩塌的那一步（bq_session 绝不写 team_id='' 分支）。
//  3. **未设上下文 = 读不到行**（fail-closed）⇒ 漏设上下文的表现是"读空"，
//     不是"读到别人的"。
//  4. **连接池不残留上下文**：带上下文的事务提交后，同一连接上的普通查询读不到行
//     ⇒ GUC 是事务级的（SET LOCAL），不会顺着连接池漏给下一个借用者。
//
// 角色：**必须非 superuser**——superuser 永远绕过 RLS（容器里的 postgres 就是
// superuser）⇒ 本文件自建一个 NOSUPERUSER 角色并让**它拥有表**（生产形态：
// 应用角色自建表 ⇒ 它是 owner ⇒ 必须 FORCE 才受约束 ⇒ EnableTenantRLS 会 FORCE）。
//
// 隔离：独立 schema（rls_probe）+ 独立角色 ⇒ 不碰公共 schema，不影响仓内其它
// PG 用例。默认跳过（BQ_PG_DSN 未设置时）。

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"testing"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

const (
	rlsProbeRole   = "bq_rls_app"
	rlsProbeSchema = "rls_probe"
	rlsProbePass   = "bq_rls_probe_pw"
)

// rlsProbeModels 探针 schema 里要建的表（= 注册表覆盖的租户表 + 策略引用到的依赖表）。
//
// ⚠️ **这份清单必须与 `internal/tenantpolicy` 的注册表同步**（批次三百八十九漏项的
// 教训）：注册表加了 `bq_memory_subject_page`（画像按队分页）而这里没建 ⇒
// `EnableTenantRLS` 对它执行 `ALTER TABLE … ENABLE ROW LEVEL SECURITY` ⇒
// **「relation does not exist」** ⇒ 真 PG 的 6 条 RLS 用例全红。
//
// 症状像「授权丢了」（PG 对无权访问的表也报 does not exist），但真因是**对象没建**
// ⇒ 排查方向容易被带偏。**清单缺项 = 注册表与探针脱节**，不是权限问题。
func rlsProbeModels() []interface{} {
	return []interface{}{
		&model.Session{}, &model.MemoryAtom{}, &model.MemorySubjectPage{},
		&model.ChainTemplate{}, &model.EvalSet{},
		&model.AlertRoute{}, &model.WebhookSource{}, &model.Automation{},
		&model.ImChannel{}, &model.TicketSource{}, &model.Credential{},
		&model.TeamMember{}, &model.SessionShare{},
	}
}

// rlsAppDSN 从管理 DSN 派生应用角色 DSN（换用户 + 指定 schema）。
func rlsAppDSN(t *testing.T, adminDSN string) string {
	t.Helper()
	u, err := url.Parse(adminDSN)
	if err != nil {
		t.Fatalf("解析 DSN 失败: %v", err)
	}
	u.User = url.UserPassword(rlsProbeRole, rlsProbePass)
	q := u.Query()
	q.Set("search_path", rlsProbeSchema)
	u.RawQuery = q.Encode()
	return u.String()
}

// rlsSetup 备好隔离环境：建角色 + 建 schema + 以应用角色建表 + 装策略 + 启用 RLS。
// 返回应用角色连接（该连接是表的 owner）。
func rlsSetup(t *testing.T, ctx context.Context, adminDSN string) *gorm.DB {
	t.Helper()
	admin, err := openPostgres(adminDSN)
	if err != nil {
		t.Fatalf("连管理 PG 失败: %v", err)
	}
	// 角色：NOSUPERUSER + NOBYPASSRLS（默认即是），可登录。
	if err := admin.Exec(fmt.Sprintf(
		`DO $$ BEGIN
		   IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = '%s') THEN
		     CREATE ROLE %s LOGIN PASSWORD '%s' NOSUPERUSER NOBYPASSRLS NOCREATEDB;
		   END IF;
		 END $$;`, rlsProbeRole, rlsProbeRole, rlsProbePass)).Error; err != nil {
		t.Fatalf("建应用角色失败: %v", err)
	}
	// schema 每次重建（探针专用 ⇒ 可安全 DROP）：否则上一轮的行/成员关系残留，
	// 断言会随执行顺序漂移（"上轮造过的数据这轮还在" ⇒ 判据失去区分力）。
	if err := admin.Exec(fmt.Sprintf(`DROP SCHEMA IF EXISTS %s CASCADE`, rlsProbeSchema)).Error; err != nil {
		t.Fatalf("清探针 schema 失败: %v", err)
	}
	if err := admin.Exec(fmt.Sprintf(
		`CREATE SCHEMA %s AUTHORIZATION %s`, rlsProbeSchema, rlsProbeRole)).Error; err != nil {
		t.Fatalf("建探针 schema 失败: %v", err)
	}

	// 以应用角色连接（它是 schema owner ⇒ 建出来的表它是 owner ⇒ 与生产形态一致）。
	app, err := openPostgres(rlsAppDSN(t, adminDSN))
	if err != nil {
		t.Fatalf("连应用角色失败: %v", err)
	}
	if err := app.AutoMigrate(rlsProbeModels()...); err != nil {
		t.Fatalf("建表失败: %v", err)
	}
	installed, err := repo.InstallTenantPolicies(ctx, app)
	if err != nil {
		t.Fatalf("安装策略失败: %v", err)
	}
	if len(installed) == 0 {
		t.Fatal("策略未安装（注册表与真实表不匹配？）")
	}
	if _, err := repo.EnableTenantRLS(ctx, app); err != nil {
		t.Fatalf("启用 RLS 失败: %v", err)
	}
	return app
}

// rlsSessionIDs 在探针库里造四种会话：本人创建的挂团会话 / 他人创建的挂团会话 /
// 他人创建但我在其团队的会话 / **他人创建的个人会话（team_id 为空）**。
//
// ⚠️ 写入**必须在能看见该行的上下文里**（PG 会把 SELECT 策略套到 RETURNING 上——
// 见 TestPGInsertReturningRequiresVisibleRow）。故每行用其 creator 的身份写入。
func rlsSessionIDs(t *testing.T, ctx context.Context, db *gorm.DB) []string {
	t.Helper()
	ids := []string{"rls-a-mine", "rls-b-other", "rls-c-member", "rls-personal-other"}
	rows := []*model.Session{
		// 本人创建的挂团会话（creator 分支）
		{SessionID: ids[0], CaseID: "c1", Creator: "u-a", TeamID: "team-a", Status: "created"},
		// 异队他人创建的挂团会话（**对 u-a 不可见**：u-a 不是 team-b 成员）
		{SessionID: ids[1], CaseID: "c2", Creator: "u-b", TeamID: "team-b", Status: "created"},
		// 我是 team-c 成员 ⇒ team-c 里他人创建的会话对我可见（成员分支）
		{SessionID: ids[2], CaseID: "c3", Creator: "u-c", TeamID: "team-c", Status: "created"},
		// 他人创建的个人会话（team_id 为空）⇒ 对 u-a 不可见（个人私有面）
		{SessionID: ids[3], CaseID: "c4", Creator: "u-z", TeamID: "", Status: "created"},
	}
	for _, s := range rows {
		if err := rlsInsertAs(t, ctx, db, s.Creator, s); err != nil {
			t.Fatalf("插入会话 %s 失败: %v", s.SessionID, err)
		}
	}
	// 我（u-a）是 team-c 的成员 ⇒ team-c 里他人创建的会话对我可见（成员分支）。
	if err := rlsInsertAs(t, ctx, db, "u-a", &model.TeamMember{
		TeamSlug: "team-c", Username: "u-a", Role: "member",
	}); err != nil {
		t.Fatalf("插入成员行失败: %v", err)
	}
	return ids
}

// rlsInsertAs 以指定身份在租户上下文里插入一行。
func rlsInsertAs(t *testing.T, ctx context.Context, db *gorm.DB, who string, row interface{}) error {
	t.Helper()
	return repo.InTenantContext(ctx, db, repo.TenantContext{UserID: who}, func(tx *gorm.DB) error {
		return tx.Create(row).Error
	})
}

// rlsVisible 返回当前连接可见的会话 ID 集合。
func rlsVisible(t *testing.T, ctx context.Context, db *gorm.DB) map[string]bool {
	t.Helper()
	var got []model.Session
	if err := db.WithContext(ctx).Find(&got).Error; err != nil {
		t.Fatalf("读会话失败: %v", err)
	}
	out := map[string]bool{}
	for _, s := range got {
		out[s.SessionID] = true
	}
	return out
}

// 实证 1~4：跨租户阻断 + 个人私有不泄漏 + fail-closed + 池不残留上下文。
func TestPGTenantRLSBlocksCrossTenantReads(t *testing.T) {
	dsn := testDSN()
	if dsn == "" {
		t.Skip("BQ_PG_DSN 未设置，跳过 PG 行级安全实证")
	}
	ctx := context.Background()
	db := rlsSetup(t, ctx, dsn)
	ids := rlsSessionIDs(t, ctx, db)

	// 实证 1：设 A 团上下文 ⇒ 看得见「本人创建的 team-a 会话」与「我在其团队的
	// team-b 会话」，**看不见** team-b 里他人创建的会话。
	visA := map[string]bool{}
	err := repo.InTenantContext(ctx, db, repo.TenantContext{
		UserID: "u-a", TeamID: "team-a",
	}, func(tx *gorm.DB) error {
		for k, v := range rlsVisible(t, ctx, tx) {
			visA[k] = v
		}
		return nil
	})
	if err != nil {
		t.Fatalf("带上下文读失败: %v", err)
	}
	if !visA[ids[0]] {
		t.Fatalf("本人创建的会话应可见（creator 分支），实得 %v", visA)
	}
	if !visA[ids[2]] {
		t.Fatalf("本队成员创建的会话应可见（成员分支），实得 %v", visA)
	}
	if visA[ids[1]] {
		t.Fatalf("他人创建的异队会话**不得**可见（跨租户泄漏），实得 %v", visA)
	}

	// 实证 2：team_id 为空的**他人个人会话**不得可见（个人私有面没被全局化）。
	if visA[ids[3]] {
		t.Fatalf("他人个人会话不得可见（team_id='' 分支泄漏），实得 %v", visA)
	}

	// 实证 3：未设上下文 ⇒ 读不到行（fail-closed：漏设上下文的表现是"读空"）。
	plain := rlsVisible(t, ctx, db)
	if len(plain) != 0 {
		t.Fatalf("未设上下文应读不到任何行（fail-closed），实得 %d 行: %v", len(plain), plain)
	}

	// 实证 4：连接池不残留上下文——上面的带上下文事务已提交，同一连接上的
	// 普通查询仍读不到行（SET LOCAL 随事务释放，没顺着连接池漏给下一个借用者）。
	after := rlsVisible(t, ctx, db)
	if len(after) != 0 {
		t.Fatalf("带上下文事务提交后，普通查询应仍读不到行（上下文泄漏到连接池），实得 %d 行", len(after))
	}
}

// 实证：admin 恒可见（与应用层前置短路一致）。
func TestPGTenantRLSAdminSeesAll(t *testing.T) {
	dsn := testDSN()
	if dsn == "" {
		t.Skip("BQ_PG_DSN 未设置，跳过 PG 行级安全实证")
	}
	ctx := context.Background()
	db := rlsSetup(t, ctx, dsn)
	ids := rlsSessionIDs(t, ctx, db)

	vis := map[string]bool{}
	err := repo.InTenantContext(ctx, db, repo.TenantContext{
		UserID: "u-admin", IsAdmin: true,
	}, func(tx *gorm.DB) error {
		for k, v := range rlsVisible(t, ctx, tx) {
			vis[k] = v
		}
		return nil
	})
	if err != nil {
		t.Fatalf("带上下文读失败: %v", err)
	}
	for _, id := range ids {
		if !vis[id] {
			t.Fatalf("admin 应看得见 %s，实得 %v", id, vis)
		}
	}
}

// 实证：**剧场检测**对真 PG 生效——superuser 连接必须被判「策略不生效」。
//
// 容器里的 postgres 就是 superuser（永远绕过 RLS）⇒ 这正是生产 compose
// （POSTGRES_USER=bianque ⇒ 官方镜像给的是 superuser）的真实形态。
func TestPGSuperuserIsDetectedAsBypassingRLS(t *testing.T) {
	dsn := testDSN()
	if dsn == "" {
		t.Skip("BQ_PG_DSN 未设置，跳过 PG 行级安全实证")
	}
	ctx := context.Background()
	admin, err := openPostgres(dsn)
	if err != nil {
		t.Fatalf("连 PG 失败: %v", err)
	}
	st, err := repo.InspectTenantRLS(ctx, admin)
	if err != nil {
		t.Fatalf("读取现状失败: %v", err)
	}
	if !st.RoleSuperuser {
		// 管理角色不是 superuser ⇒ 本用例的前提不成立（换个 DSN 跑）。
		t.Skipf("管理角色 %q 不是 superuser，跳过剧场检测用例", st.Role)
	}
	if st.Effective {
		t.Fatal("superuser 连接下策略不可能生效，Effective 应为 false")
	}
	// 启用必须被拒绝（不给"以为有防护其实没有"的机会）。
	if _, err := repo.EnableTenantRLS(ctx, admin); err == nil {
		t.Fatal("superuser 下启用 RLS 必须被拒绝（否则是剧场）")
	}
}

// 实证：应用角色（非 superuser）下，剧场检测判「生效」。
func TestPGAppRoleRLSIsEffective(t *testing.T) {
	dsn := testDSN()
	if dsn == "" {
		t.Skip("BQ_PG_DSN 未设置，跳过 PG 行级安全实证")
	}
	ctx := context.Background()
	db := rlsSetup(t, ctx, dsn)

	st, err := repo.InspectTenantRLS(ctx, db)
	if err != nil {
		t.Fatalf("读取现状失败: %v", err)
	}
	if st.RoleSuperuser || st.RoleBypassRLS {
		t.Fatalf("应用角色不应绕过 RLS: %+v", st)
	}
	if !st.Effective {
		t.Fatalf("应用角色下策略应判生效，结论=%s", st.Verdict)
	}
	if len(st.PoliciesMissing) != 0 {
		t.Fatalf("策略应装齐，缺: %v", st.PoliciesMissing)
	}
	if len(st.ForcedTables) < len(st.EnabledTables) {
		t.Fatalf("启用后应全部 FORCE：enabled=%d forced=%d", len(st.EnabledTables), len(st.ForcedTables))
	}
}

// 实证：策略安装**幂等**（重复安装不报错、结果一致）。
func TestPGInstallTenantPoliciesIsIdempotent(t *testing.T) {
	dsn := testDSN()
	if dsn == "" {
		t.Skip("BQ_PG_DSN 未设置，跳过 PG 行级安全实证")
	}
	ctx := context.Background()
	db := rlsSetup(t, ctx, dsn)

	first, err := repo.InstallTenantPolicies(ctx, db)
	if err != nil {
		t.Fatalf("首次安装失败: %v", err)
	}
	second, err := repo.InstallTenantPolicies(ctx, db)
	if err != nil {
		t.Fatalf("重复安装失败（应幂等）: %v", err)
	}
	if len(first) != len(second) {
		t.Fatalf("两次安装结果不一致: %d vs %d", len(first), len(second))
	}
}

// 实证：库里含 team_id 的表**必须**都在策略注册表里（保护缺口可见）。
//
// 真 PG 上跑 ⇒ 断言的是**真实 schema**（不是登记清单自证）。
func TestPGEveryTenantTableIsRegistered(t *testing.T) {
	dsn := testDSN()
	if dsn == "" {
		t.Skip("BQ_PG_DSN 未设置，跳过 PG 行级安全实证")
	}
	ctx := context.Background()
	db := rlsSetup(t, ctx, dsn)

	scoped, err := repo.TenantScopedTables(ctx, db)
	if err != nil {
		t.Fatalf("发现租户表失败: %v", err)
	}
	if len(scoped) == 0 {
		t.Fatal("探针库里应有含 team_id 的表")
	}
	st, err := repo.InspectTenantRLS(ctx, db)
	if err != nil {
		t.Fatalf("读取现状失败: %v", err)
	}
	if len(st.UnregisteredTables) != 0 {
		t.Fatalf("含 team_id 但未登记的表（无任何保护）: %v", st.UnregisteredTables)
	}
}

// 契约（**真 PG 实弹**：psql 最小复现）——PG 把 **SELECT 策略套到 RETURNING 上**：
// 插入一行但当前身份看不见它 ⇒ `INSERT ... RETURNING` 直接失败
// （"new row violates row-level security policy"）。
//
// ⇒ **「RLS 只做读面」是假象**：GORM 的 Create/Updates 走 RETURNING ⇒ 写面被
// 读面策略**反向耦合**（写入者必须能看见自己写的行）。
// 这条契约把该事实钉住：将来有人按"写面不受 RLS 影响"设计调用点迁移时，
// 用例立刻红。
func TestPGInsertReturningRequiresVisibleRow(t *testing.T) {
	dsn := testDSN()
	if dsn == "" {
		t.Skip("BQ_PG_DSN 未设置，跳过 PG 行级安全实证")
	}
	ctx := context.Background()
	db := rlsSetup(t, ctx, dsn)

	// 身份 u-a 写入 creator=u-b 的行 ⇒ u-a 看不见它 ⇒ RETURNING 失败。
	err := repo.InTenantContext(ctx, db, repo.TenantContext{UserID: "u-a"}, func(tx *gorm.DB) error {
		return tx.Create(&model.Session{
			SessionID: "rls-returning-probe", CaseID: "c9",
			Creator: "u-b", TeamID: "team-b", Status: "created",
		}).Error
	})
	if err == nil {
		t.Fatal("写入看不见的行必须失败（RETURNING 受 SELECT 策略约束）——" +
			"若通过，说明 PG 行为与本仓假设不符，写面耦合的结论要重评")
	}
	if !strings.Contains(err.Error(), "row-level security") {
		t.Fatalf("报错应是行级安全策略所致，实际: %v", err)
	}
}
