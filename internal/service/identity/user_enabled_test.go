// 账号启停判据（批次四百三十八）：企业级账号生命周期闭环。
//
// 覆盖三条：
//  1. **控制面存在**（此前只有执行面：disabled_at 列存在且登录面强制执行，却无任何
//     写路径 ⇒ 停用不可达）；
//  2. **守卫链**：不可停用自己 / 最后一个未停用 admin 不可停用 / 目标不存在；
//  3. **存量 token 即时作废**：角色对账把停用账号收敛成 auth.RoleDisabled
//     （不等 JWT TTL）；分享 token（claim=anonymous）不受停用态影响。
package identity

import (
	"context"
	"strings"
	"testing"

	"gorm.io/gorm"

	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/audit"
	"git.enjoye.top/enjoydream/bianque/internal/service/servicetest"
)

// newLifecycleSvc 建测试用 UserSvc（迁移表 + 审计面）。
func newLifecycleSvc(t *testing.T) (*UserSvc, *gorm.DB) {
	t.Helper()
	db := servicetest.OpenIsoDB(t)
	if err := db.AutoMigrate(&model.User{}, &model.AuditLog{}, &model.Setting{}); err != nil {
		t.Fatal(err)
	}
	auditSvc := audit.NewAuditSvc(db, 0, audit.AuditForwardConfig{})
	return NewUserSvc(db, 0).SetAudit(auditSvc), db
}

func TestSetEnabledGuards(t *testing.T) {
	svc, db := newLifecycleSvc(t)
	ctx := context.Background()
	for _, u := range []string{"root", "alice"} {
		if err := servicetest.CreateLocalUser(ctx, db, u); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Model(&model.User{}).Where("username = ?", "root").
		Update("role", bianqueauth.RoleAdmin).Error; err != nil {
		t.Fatal(err)
	}

	// 目标不存在。
	if _, err := svc.SetEnabled(ctx, "root", "ghost", false); err == nil {
		t.Fatal("不存在账号应拒")
	}
	// 不可停用自己。
	if _, err := svc.SetEnabled(ctx, "root", "root", false); err == nil ||
		!strings.Contains(err.Error(), "自己") {
		t.Fatalf("自停应拒: %v", err)
	}
	// 最后一个 admin 不可停用（root 是唯一 admin）。
	if _, err := svc.SetEnabled(ctx, "alice", "root", false); err == nil ||
		!strings.Contains(err.Error(), "最后一个管理员") {
		t.Fatalf("最后 admin 停用应拒: %v", err)
	}
	// 正常路径：停用 alice。
	u, err := svc.SetEnabled(ctx, "root", "alice", false)
	if err != nil {
		t.Fatalf("停用应成功: %v", err)
	}
	if u.DisabledAt == nil {
		t.Fatal("停用后 DisabledAt 应非空")
	}
	// 落库面（不只看返回值）。
	row, err := repo.GetUserByUsername(ctx, db, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if row.DisabledAt == nil {
		t.Fatal("停用应落库（disabled_at 非空）")
	}
	// 恢复启用：disabled_at 必须被**清空**（GORM Update(nil) 会跳过该列——这是本判据
	// 的存在理由：判据钉的是「真的清了」，不是「返回体说清了」）。
	if _, err := svc.SetEnabled(ctx, "root", "alice", true); err != nil {
		t.Fatalf("启用应成功: %v", err)
	}
	row, err = repo.GetUserByUsername(ctx, db, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if row.DisabledAt != nil {
		t.Fatal("启用后 disabled_at 应被清空")
	}
}

func TestSetEnabledAuditTrail(t *testing.T) {
	svc, db := newLifecycleSvc(t)
	ctx := context.Background()
	if err := servicetest.CreateLocalUser(ctx, db, "alice"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SetEnabled(ctx, "root", "alice", false); err != nil {
		t.Fatalf("停用应成功: %v", err)
	}
	var n int64
	if err := db.Model(&model.AuditLog{}).Where("action = ?", audit.AuditUserDisable).Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	if n == 0 {
		t.Fatal("停用必须留痕（账号生命周期是审计面）")
	}
}

// TestResolveRoleDisabledConverges 停用账号的存量 token 即时作废。
func TestResolveRoleDisabledConverges(t *testing.T) {
	svc, db := newLifecycleSvc(t)
	ctx := context.Background()
	if err := servicetest.CreateLocalUser(ctx, db, "alice"); err != nil {
		t.Fatal(err)
	}
	// 未停用：按 DB 角色对账。
	if got := svc.ResolveRole("alice", bianqueauth.RoleUser); got != bianqueauth.RoleUser {
		t.Fatalf("未停用账号应按 DB 角色: %s", got)
	}
	// 停用后：收敛成停用档（矩阵里无该档 ⇒ 无任何能力 ⇒ 中间件 401）。
	if _, err := svc.SetEnabled(ctx, "root", "alice", false); err != nil {
		t.Fatal(err)
	}
	if got := svc.ResolveRole("alice", bianqueauth.RoleUser); got != bianqueauth.RoleDisabled {
		t.Fatalf("停用账号应收敛成停用档: %s", got)
	}
	// 停用档无任何能力（矩阵查表恒 false）。
	for _, p := range []bianqueauth.Permission{
		bianqueauth.PermPlatformRead, bianqueauth.PermSessionWrite,
		bianqueauth.PermAdminManage, bianqueauth.PermUserManage,
	} {
		if bianqueauth.Can(bianqueauth.RoleDisabled, p) {
			t.Fatalf("停用档不应持有 %s", p)
		}
	}
	// 写面闸对停用档生效（不被匿名豁免带过）。
	if !bianqueauth.WriteBlocked(bianqueauth.RoleDisabled) {
		t.Fatal("停用档写面应被拦")
	}
	// 分享 token（claim=anonymous）不受账号停用态影响——分享链接是 URL 凭据，不是身份。
	if got := svc.ResolveRole("alice", bianqueauth.RoleAnonymous); got != bianqueauth.RoleAnonymous {
		t.Fatalf("匿名 claim 应收敛为匿名: %s", got)
	}
}

// TestResolveRoleCacheIsolatesClaimRole 缓存键必须含 claimRole（批次四百三十八）。
//
// ⭐ 缺陷本体：角色对账缓存此前按**用户名单键** ⇒ 缓存命中直接返回缓存值、
// **跳过全部规则** ⇒ 同一账号的「浏览器登录 token（claim=admin）」与「分享 token /
// CLI -mint token（claim=anonymous）」共用一条缓存 ⇒ 后者拿到前者的 DB 角色 ⇒
// **DB 角色被用来把匿名 claim 往上抬**（恰是「claim 说匿名 ⇒ 终态匿名」要防的形态）。
//
// 判据打**真实形态**：同名 admin 账号 + 匿名 claim 的分享 token ⇒ 终态必须匿名。
func TestResolveRoleCacheIsolatesClaimRole(t *testing.T) {
	svc, db := newLifecycleSvc(t)
	ctx := context.Background()
	if err := servicetest.CreateLocalUser(ctx, db, "share-reader"); err != nil {
		t.Fatal(err)
	}
	// 该账号是 admin（安全评测里的 worst case：恰好存在一个同名 admin 账号）。
	if err := db.Model(&model.User{}).Where("username = ?", "share-reader").
		Update("role", bianqueauth.RoleAdmin).Error; err != nil {
		t.Fatal(err)
	}
	// 先用 admin claim 走一遍（把缓存填上）。
	if got := svc.ResolveRole("share-reader", bianqueauth.RoleAdmin); got != bianqueauth.RoleAdmin {
		t.Fatalf("admin claim 应得 admin: %s", got)
	}
	// 再用匿名 claim（分享 token 形态）⇒ 必须仍是匿名（不得被缓存里的 admin 抬上去）。
	if got := svc.ResolveRole("share-reader", bianqueauth.RoleAnonymous); got != bianqueauth.RoleAnonymous {
		t.Fatalf("匿名 claim 不得被缓存升格（DB 角色只用于把 claim 往下压）: %s", got)
	}
}

// TestListIncludesDisabled 名册含停用账号（账号生命周期闭环的前提：看得见才能恢复）。
func TestListIncludesDisabled(t *testing.T) {
	svc, db := newLifecycleSvc(t)
	ctx := context.Background()
	if err := servicetest.CreateLocalUser(ctx, db, "alice"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SetEnabled(ctx, "root", "alice", false); err != nil {
		t.Fatal(err)
	}
	// 管理台用全量名册（含停用）——ListPage{IncludeDisabled} 分面。
	rows, _, err := svc.ListPage(ctx, UserQuery{IncludeDisabled: true, Page: 1, PageSize: 200})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, r := range rows {
		if r.Username == "alice" {
			found = true
			if r.DisabledAt == nil {
				t.Fatal("名册行的停用态应可见")
			}
		}
	}
	if !found {
		t.Fatal("名册应含停用账号（否则管理台无从恢复）")
	}
	// 活跃名册（成员选择器数据源）仍不含停用账号——两个消费面需求相反 ⇒ 分面。
	active, err := svc.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range active {
		if r.Username == "alice" {
			t.Fatal("活跃名册不应含停用账号（成员选择器语义）")
		}
	}
}
