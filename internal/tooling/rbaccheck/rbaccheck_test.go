// rbaccheck 门禁判据测试（批次四百三十八）。
//
// 门禁判据的测试纪律与本仓其他门禁一致：**必须包含「坏实现会红」的用例**——
// 只测「好仓是绿的」等于没测（断言写反的用例照样绿，见 AGENTS.md 教训）。
package rbaccheck

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeFile 写文件（自动建父目录）。
func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("建目录 %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("写文件 %s: %v", path, err)
	}
}

// fakeRepo 造一个最小仓（矩阵声明面 + 生产代码 + handler 代码）。
func fakeRepo(t *testing.T, matrixBody string, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "go.mod"), "module fake\n\ngo 1.27\n")
	writeFile(t, filepath.Join(root, matrixFile), matrixBody)
	for rel, body := range files {
		writeFile(t, filepath.Join(root, rel), body)
	}
	return root
}

// hasRule 报告里是否有指定规则的违反。
func hasRule(rep Report, rule string) bool {
	for _, v := range rep.Violations {
		if v.Rule == rule {
			return true
		}
	}
	return false
}

// countRule 指定规则的违反数。
func countRule(rep Report, rule string) int {
	n := 0
	for _, v := range rep.Violations {
		if v.Rule == rule {
			n++
		}
	}
	return n
}

// matrixBody 造一份声明面（含消费点与否由调用方决定）。
const matrixBody = `package auth

type Permission string

const (
	PermAlpha Permission = "alpha"
	PermBeta  Permission = "beta"
)
`

func TestUnconsumedPermissionIsRed(t *testing.T) {
	// PermAlpha 在生产代码有消费点；PermBeta 只在声明面出现 ⇒ 必须红。
	root := fakeRepo(t, matrixBody, map[string]string{
		"internal/service/x.go": `package service

import "fake/internal/auth"

func Use() bool { return auth.Can("admin", auth.PermAlpha) }
`,
	})
	rep, err := Check(root)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if countRule(rep, RuleUnconsumed) != 1 {
		t.Fatalf("应有且仅有 1 条装饰权限违反，实得 %d（%v）", countRule(rep, RuleUnconsumed), rep.Violations)
	}
	if !strings.Contains(rep.Violations[0].Msg, "PermBeta") {
		t.Fatalf("违反信息应点名 PermBeta：%s", rep.Violations[0].Msg)
	}
}

// TestUnconsumedIgnoresTestAndDeclaration 测试判定面排除「声明处」与「测试文件」——
// 否则「加一条只写进测试的能力词」即可骗过门禁（装饰权限换个地方写就合规）。
func TestUnconsumedIgnoresTestAndDeclaration(t *testing.T) {
	root := fakeRepo(t, matrixBody, map[string]string{
		"internal/service/x_test.go": `package service

import "fake/internal/auth"

func Use() bool { return auth.Can("admin", auth.PermBeta) }
`,
	})
	rep, err := Check(root)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if countRule(rep, RuleUnconsumed) != 2 {
		t.Fatalf("测试文件不算消费点 ⇒ 两条能力词都应判装饰，实得 %d", countRule(rep, RuleUnconsumed))
	}
}

func TestConsumedPermissionsAreGreen(t *testing.T) {
	root := fakeRepo(t, matrixBody, map[string]string{
		"internal/service/x.go": `package service

import "fake/internal/auth"

func Use() bool {
	return auth.Can("admin", auth.PermAlpha) || auth.Can("user", auth.PermBeta)
}
`,
	})
	rep, err := Check(root)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if countRule(rep, RuleUnconsumed) != 0 {
		t.Fatalf("两条能力词均有消费点，不应报装饰：%v", rep.Violations)
	}
}

func TestBareRoleCompareIsRed(t *testing.T) {
	root := fakeRepo(t, matrixBody, map[string]string{
		"biz/handler/x.go": `package handler

import bianqueauth "fake/internal/auth"

func Bad(role string) bool { return role == bianqueauth.RoleAdmin }
`,
	})
	rep, err := Check(root)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if countRule(rep, RuleBareCompare) != 1 {
		t.Fatalf("裸角色比较应红，实得 %d", countRule(rep, RuleBareCompare))
	}
}

// TestRoleAssignmentNotRed 赋值不是判定（受信网络模式把角色升格为 admin 是合法用法）。
func TestRoleAssignmentNotRed(t *testing.T) {
	root := fakeRepo(t, matrixBody, map[string]string{
		"biz/handler/x.go": `package handler

import bianqueauth "fake/internal/auth"

func Elevate(role string) string {
	if role == "" {
		role = bianqueauth.RoleAdmin
	}
	return role
}
`,
	})
	rep, err := Check(root)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if countRule(rep, RuleBareCompare) != 0 {
		t.Fatalf("赋值形态不应判裸比较：%v", rep.Violations)
	}
}

// TestMatrixSemanticsAreGreen 真仓矩阵（internal/auth）语义判据必须全绿——
// 本仓自己不能违反自己定的判据。
func TestMatrixSemanticsAreGreen(t *testing.T) {
	if vs := checkMatrixSemantics(); len(vs) != 0 {
		t.Fatalf("真仓矩阵语义判据应全绿，实得：%v", vs)
	}
}

// TestUmbrellaExceptionIsRequired 管理面伞必须登记理由（判据 6 方向一）。
//
// 坏实现会红：新增一个用伞的管理面端点而不登记例外 ⇒ 门禁必须抓住它——
// 否则「谁能改 XX」的问题在评审时又塌缩成一句「admin 能」，且无人察觉。
func TestUmbrellaExceptionIsRequired(t *testing.T) {
	root := fakeRepo(t, matrixBody, map[string]string{
		"biz/handler/x.go": `package handler

func Bad(c *app.RequestContext) bool {
	return !requireAdmin(c)
}
`,
	})
	rep, err := Check(root)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if countRule(rep, RuleUmbrellaUnregistered) != 1 {
		t.Fatalf("未登记的伞使用应红，实得 %d", countRule(rep, RuleUmbrellaUnregistered))
	}
	// 登记后即绿（例外清单是显式豁免，不是「不想被检查的地方」）。
	old := UmbrellaExceptions["Bad"]
	UmbrellaExceptions["Bad"] = "测试用例外：登记了就不该红"
	defer func() { UmbrellaExceptions["Bad"] = old }()
	rep2, err := Check(root)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if countRule(rep2, RuleUmbrellaUnregistered) != 0 {
		t.Fatalf("登记后不应报未登记：%v", rep2.Violations)
	}
}

// TestUmbrellaStaleIsRed 例外清单的失效项必须变红（判据 6 方向二）。
//
// 清单不腐化成「永不报警的活规则」：登记了但代码里已不存在 ⇒ 红。
func TestUmbrellaStaleIsRed(t *testing.T) {
	root := fakeRepo(t, matrixBody, map[string]string{
		"biz/handler/x.go": `package handler

func Other(c *app.RequestContext) bool {
	return true
}
`,
	})
	old := UmbrellaExceptions["GhostEndpoint"]
	UmbrellaExceptions["GhostEndpoint"] = "已不存在的端点"
	defer func() { UmbrellaExceptions["GhostEndpoint"] = old }()
	rep, err := Check(root)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	// ⭐ 断言点名而不是数条数：真实登记项在本仓存在、在**假仓**里不存在 ⇒ 假仓上
	// 也会报「失效」⇒ 数条数会被无关项干扰 ⇒ 断言必须落到「本条登记被点名」。
	hit := false
	for _, v := range rep.Violations {
		if v.Rule == RuleUmbrellaStale && strings.Contains(v.Msg, "GhostEndpoint") {
			hit = true
		}
	}
	if !hit {
		t.Fatalf("失效的例外登记应被点名变红，实得：%v", rep.Violations)
	}
}
