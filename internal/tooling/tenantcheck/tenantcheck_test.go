package tenantcheck

import (
	"os"
	"path/filepath"
	"testing"
)

// fixtureRepo 造一个最小仓（internal/model），供 RLS 登记面判据测试用。
//
// 判定是**纯语法**的（go/ast），不编译 ⇒ 夹具代码不必能编译通过。
func fixtureRepo(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	writeFixture(t, root, "internal/model/m.go", `package model

// Session 带团队维度的会话模型（租户类型的判据：含 TeamID 字段）。
type Session struct {
	SessionID string
	TeamID    string
}

// Plain 不带团队维度，不是租户类型。
type Plain struct {
	ID string
}

// TableName 表名（登记核对的权威源，不猜 gorm 的复数化规则）。
func (Session) TableName() string { return "bq_session" }
`)
	return root
}

func writeFixture(t *testing.T, root, rel, content string) {
	t.Helper()
	full := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// rulesOf 取报告里的规则号集合。
func rulesOf(rep Report) []string {
	out := make([]string, 0, len(rep.Violations))
	for _, v := range rep.Violations {
		out = append(out, v.Rule)
	}
	return out
}

func hasRule(rep Report, rule string) bool {
	for _, r := range rulesOf(rep) {
		if r == rule {
			return true
		}
	}
	return false
}

// TestCheckFlagsUnregisteredTenantTable 租户模型未在策略注册表登记 ⇒ 红。
//
// 这条是 RLS 纵深防御的**覆盖面门禁**：漏登记 = 该表没有第二道网。
func TestCheckFlagsUnregisteredTenantTable(t *testing.T) {
	root := fixtureRepo(t)
	writeFixture(t, root, "internal/model/extra.go", `package model

// Extra 带团队维度但**未在 tenantpolicy 注册**的模型。
type Extra struct {
	ID     string
	TeamID string
}

func (Extra) TableName() string { return "bq_extra_unregistered" }
`)
	rep, err := Check(root)
	if err != nil {
		t.Fatal(err)
	}
	if !hasRule(rep, RulePolicyMissing) {
		t.Fatalf("未登记的租户模型应报 %s，实际 %v", RulePolicyMissing, rulesOf(rep))
	}
}

// TestCheckAcceptsRegisteredTenantTable 已登记的租户模型 ⇒ 不报登记缺口。
func TestCheckAcceptsRegisteredTenantTable(t *testing.T) {
	root := fixtureRepo(t)
	rep, err := Check(root)
	if err != nil {
		t.Fatal(err)
	}
	if hasRule(rep, RulePolicyMissing) {
		t.Fatalf("已登记的租户模型不应报 %s，实际 %v", RulePolicyMissing, rulesOf(rep))
	}
	if rep.TenantTableCount != 1 {
		t.Fatalf("租户表推导数应为 1，实际 %d（推导失效会让判据面静默缩小）", rep.TenantTableCount)
	}
}

// TestCheckFlagsMissingTableName 租户模型没有 TableName() ⇒ 红。
//
// 理由：无法确定它对应哪张表 ⇒ 登记核对会**静默漏掉**它（一条看不见的缺口 = 没有缺口）。
func TestCheckFlagsMissingTableName(t *testing.T) {
	root := fixtureRepo(t)
	writeFixture(t, root, "internal/model/extra.go", `package model

// NoName 带团队维度却没有 TableName() 的模型。
type NoName struct {
	ID     string
	TeamID string
}
`)
	rep, err := Check(root)
	if err != nil {
		t.Fatal(err)
	}
	if !hasRule(rep, RuleTableNameMissing) {
		t.Fatalf("缺 TableName 的租户模型应报 %s，实际 %v", RuleTableNameMissing, rulesOf(rep))
	}
}

// TestCheckPolicyDriftFlagsStaleRegistration 登记项在模型面已不存在 ⇒ 红。
func TestCheckPolicyDriftFlagsStaleRegistration(t *testing.T) {
	root := fixtureRepo(t)
	// 夹具只建了 bq_session ⇒ 注册表里其余表都算漂移（本用例只断言"有漂移"）。
	viols, err := CheckPolicyDrift(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(viols) == 0 {
		t.Fatal("模型面缺表时登记漂移必须报出")
	}
	for _, v := range viols {
		if v.Rule != RulePolicyDrift {
			t.Fatalf("规则号应为 %s，实际 %s", RulePolicyDrift, v.Rule)
		}
	}
}
