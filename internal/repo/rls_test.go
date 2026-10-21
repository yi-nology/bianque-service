package repo

import (
	"context"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// openRLSSQLite 开一个内存 SQLite（RLS 在该方言上不存在 ⇒ 全部路径必须空操作）。
func openRLSSQLite(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	return db
}

// 契约：SQLite 上 RLS 全链路是**空操作**（不是报错、不是半吊子）。
//
// 本仓默认驱动是 SQLite ⇒ 任何在 SQLite 上"顺手实现一半"的租户隔离都会
// 造成双方言语义漂移（SQLite 生效、PG 不生效 = 最坏的漂移方向）。
func TestTenantRLSIsNoopOnSQLite(t *testing.T) {
	db := openRLSSQLite(t)
	ctx := context.Background()

	tables, err := TenantScopedTables(ctx, db)
	if err != nil {
		t.Fatalf("SQLite 上发现租户表应为空操作，err=%v", err)
	}
	if len(tables) != 0 {
		t.Fatalf("SQLite 上不应发现租户表: %v", tables)
	}

	installed, err := InstallTenantPolicies(ctx, db)
	if err != nil {
		t.Fatalf("SQLite 上安装策略应为空操作，err=%v", err)
	}
	if len(installed) != 0 {
		t.Fatalf("SQLite 上不应安装策略: %v", installed)
	}

	if err := SetTenantContext(ctx, db, TenantContext{UserID: "u1"}); err != nil {
		t.Fatalf("SQLite 上设置上下文应为空操作，err=%v", err)
	}

	st, err := InspectTenantRLS(ctx, db)
	if err != nil {
		t.Fatalf("SQLite 上读取现状应为空操作，err=%v", err)
	}
	if st.Supported {
		t.Fatal("SQLite 不支持行级安全，Supported 应为 false")
	}
	if st.Effective {
		t.Fatal("SQLite 上不存在生效的行级安全，Effective 应为 false")
	}
	if !strings.Contains(st.Verdict, "PostgreSQL") {
		t.Fatalf("SQLite 结论应点明方言，got=%q", st.Verdict)
	}
}

// 契约：**剧场检测**的判定链——任一环节缺失都必须判「不生效」并给出理由。
//
// 这是「以为有防护、其实没有」的照妖镜：角色绕过 / 策略没装 / 没启用 /
// 没 FORCE / 有表未登记 —— 任一为真都等于没防护。
func TestRLSVerdictDetectsTheater(t *testing.T) {
	all := []string{"bq_session", "bq_credential"}
	cases := []struct {
		name      string
		st        TenantRLSStatus
		effective bool
		mustSay   string
	}{
		{
			name: "角色是超级用户",
			st: TenantRLSStatus{
				Role: "postgres", RoleSuperuser: true,
				RegisteredTables: all, PoliciesInstalled: all,
				EnabledTables: all, ForcedTables: all,
			},
			effective: false,
			mustSay:   "永远绕过",
		},
		{
			name: "角色带 BYPASSRLS",
			st: TenantRLSStatus{
				Role: "app", RoleBypassRLS: true,
				RegisteredTables: all, PoliciesInstalled: all,
				EnabledTables: all, ForcedTables: all,
			},
			effective: false,
			mustSay:   "永远绕过",
		},
		{
			name: "有含 team_id 但未登记的表",
			st: TenantRLSStatus{
				Role:               "app",
				ScopedTables:       []string{"bq_session", "bq_new_table"},
				RegisteredTables:   all,
				UnregisteredTables: []string{"bq_new_table"},
				PoliciesInstalled:  all,
				EnabledTables:      all,
				ForcedTables:       all,
			},
			effective: false,
			mustSay:   "未登记",
		},
		{
			name: "策略未装齐",
			st: TenantRLSStatus{
				Role:              "app",
				RegisteredTables:  all,
				PoliciesInstalled: []string{"bq_session"},
				PoliciesMissing:   []string{"bq_credential"},
				EnabledTables:     all,
				ForcedTables:      all,
			},
			effective: false,
			mustSay:   "未装齐",
		},
		{
			name: "RLS 未启用",
			st: TenantRLSStatus{
				Role:              "app",
				RegisteredTables:  all,
				PoliciesInstalled: all,
			},
			effective: false,
			mustSay:   "尚未启用",
		},
		{
			name: "只启用了部分表",
			st: TenantRLSStatus{
				Role:              "app",
				RegisteredTables:  all,
				PoliciesInstalled: all,
				EnabledTables:     []string{"bq_session"},
				ForcedTables:      []string{"bq_session"},
			},
			effective: false,
			mustSay:   "只启用了部分表",
		},
		{
			name: "未 FORCE（表 owner 仍绕过）",
			st: TenantRLSStatus{
				Role:              "app",
				RegisteredTables:  all,
				PoliciesInstalled: all,
				EnabledTables:     all,
				ForcedTables:      []string{"bq_session"},
			},
			effective: false,
			mustSay:   "FORCE",
		},
		{
			name: "全部就位",
			st: TenantRLSStatus{
				Role:              "app",
				RegisteredTables:  all,
				PoliciesInstalled: all,
				EnabledTables:     all,
				ForcedTables:      all,
			},
			effective: true,
			mustSay:   "策略生效",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			eff, verdict := rlsVerdict(c.st)
			if eff != c.effective {
				t.Fatalf("生效判定=%v，期望 %v（结论：%s）", eff, c.effective, verdict)
			}
			if !strings.Contains(verdict, c.mustSay) {
				t.Fatalf("结论未点明「%s」：%s", c.mustSay, verdict)
			}
		})
	}
}
