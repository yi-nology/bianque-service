// deps_test.go —— 依赖方向门禁的反向验证。
//
// # 为什么必须测「坏实现会红」
//
// 这条门禁此前不存在（modules 段的 requires 是一份死条文），现在接上执行体。
// 一条**从没触发过**的门禁等于没有门禁——它绿着，而违规就在仓里。
//
// 故本文件的核心不是「好实现能过」，而是「**把实现退回旧写法，对应用例真的变红**」：
// 断言必须能区分「门禁在判」与「门禁在放行一切」。
package archcheck

import (
	"os"
	"path/filepath"
	"testing"

	"gopkg.in/yaml.v3"
)

// writeModule 造一个临时模块目录（一个 Go 包 + 一条 requires 声明）。
func writeModule(t *testing.T, dir, pkgName, body string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("建目录失败: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte(body), 0o644); err != nil {
		t.Fatalf("写文件失败: %v", err)
	}
}

// TestDependencyViolationsCatchesForbiddenEdge 反向验证：越界依赖必须被抓住。
//
// 造一个最小仓：module A 允许依赖 module B，但 A 的代码 import 了 module C。
// 期望：报出「A 不得依赖 C」。
func TestDependencyViolationsCatchesForbiddenEdge(t *testing.T) {
	root := t.TempDir()
	writeModule(t, filepath.Join(root, "internal", "a"), "a",
		"package a\n\nimport \"example.com/mod/internal/c\"\n\nvar _ = c.X\n")
	writeModule(t, filepath.Join(root, "internal", "b"), "b", "package b\n\nvar X = 1\n")
	writeModule(t, filepath.Join(root, "internal", "c"), "c", "package c\n\nvar X = 1\n")
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/mod\n\ngo 1.24\n"), 0o644); err != nil {
		t.Fatalf("写 go.mod 失败: %v", err)
	}

	mods := []moduleDecl{
		{ID: "a", Roots: []string{"internal/a"}, Requires: []string{"b"}},
		{ID: "b", Roots: []string{"internal/b"}},
		{ID: "c", Roots: []string{"internal/c"}},
	}
	vs, err := dependencyViolations(root, mods, policySurface(t))
	if err != nil {
		t.Fatalf("判定报错: %v", err)
	}
	if len(vs) == 0 {
		t.Fatal("越界依赖未被抓住——门禁在放行一切，这条规则等于没有")
	}
	found := false
	for _, v := range vs {
		if v.text != "" {
			t.Logf("抓到: %s:%d %s", v.path, v.line, v.text)
		}
		if contains(v.text, "a") && contains(v.text, "c") {
			found = true
		}
	}
	if !found {
		t.Fatalf("未报出 A→C 的越界: %+v", vs)
	}
}

// TestDependencyViolationsAllowsDeclaredEdge 正向验证：已声明的依赖必须放行。
func TestDependencyViolationsAllowsDeclaredEdge(t *testing.T) {
	root := t.TempDir()
	writeModule(t, filepath.Join(root, "internal", "a"), "a",
		"package a\n\nimport \"example.com/mod/internal/b\"\n\nvar _ = b.X\n")
	writeModule(t, filepath.Join(root, "internal", "b"), "b", "package b\n\nvar X = 1\n")
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/mod\n\ngo 1.24\n"), 0o644); err != nil {
		t.Fatalf("写 go.mod 失败: %v", err)
	}
	mods := []moduleDecl{
		{ID: "a", Roots: []string{"internal/a"}, Requires: []string{"b"}},
		{ID: "b", Roots: []string{"internal/b"}},
	}
	vs, err := dependencyViolations(root, mods, policySurface(t))
	if err != nil {
		t.Fatalf("判定报错: %v", err)
	}
	if len(vs) != 0 {
		t.Fatalf("已声明的依赖被误报: %+v", vs)
	}
}

// TestDependencyViolationsSkipsTestFiles 测试文件豁免：依赖方向决定交付物里
// 出现什么，测试依赖是临时的、可随用例删掉的。
func TestDependencyViolationsSkipsTestFiles(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "internal", "a")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("建目录失败: %v", err)
	}
	body := "package a\n\nimport \"example.com/mod/internal/c\"\n\nvar _ = c.X\n"
	if err := os.WriteFile(filepath.Join(dir, "a_test.go"), []byte(body), 0o644); err != nil {
		t.Fatalf("写测试文件失败: %v", err)
	}
	writeModule(t, filepath.Join(root, "internal", "c"), "c", "package c\n\nvar X = 1\n")
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/mod\n\ngo 1.24\n"), 0o644); err != nil {
		t.Fatalf("写 go.mod 失败: %v", err)
	}
	mods := []moduleDecl{
		{ID: "a", Roots: []string{"internal/a"}},
		{ID: "c", Roots: []string{"internal/c"}},
	}
	vs, err := dependencyViolations(root, mods, policySurface(t))
	if err != nil {
		t.Fatalf("判定报错: %v", err)
	}
	if len(vs) != 0 {
		t.Fatalf("测试文件应豁免: %+v", vs)
	}
}

// TestBuildModuleIndexRejectsUndeclaredReference 声明自身必须自洽：
// requires 引用未登记的模块 id = policy 解析失败（不静默降级）。
//
// 为什么这条重要：写错一个 id 会让「这条依赖是否被允许」变成**永远为假的判定**
// ——门禁看似在跑、实则对该边完全放行。静默降级会让这个洞重新变成静默的。
func TestBuildModuleIndexRejectsUndeclaredReference(t *testing.T) {
	mods := []moduleDecl{
		{ID: "a", Roots: []string{"internal/a"}, Requires: []string{"typo"}},
		{ID: "b", Roots: []string{"internal/b"}},
	}
	if _, err := buildModuleIndex(mods); err == nil {
		t.Fatal("requires 引用未登记模块应报错（不静默降级）")
	}
}

// TestBuildModuleIndexRejectsDuplicateRoot roots 重复必须报错：
// 一个目录同时属于两个模块时，归属判定是不确定的。
func TestBuildModuleIndexRejectsDuplicateRoot(t *testing.T) {
	mods := []moduleDecl{
		{ID: "a", Roots: []string{"internal/x"}},
		{ID: "b", Roots: []string{"internal/x"}},
	}
	if _, err := buildModuleIndex(mods); err == nil {
		t.Fatal("roots 重复应报错")
	}
}

// TestExtAllowedMatrixOrgMustBeDeclared 矩阵域（oekit/oagentkit/yi-nology）
// 必须显式声明——这几域正是本仓模块边界的依据。
//
// 注意 extAllowed 的返回值语义：**true = 放行**。
func TestExtAllowedMatrixOrgMustBeDeclared(t *testing.T) {
	mi := moduleIndex{extAllowed: map[string][]string{"a": {"github.com/oekit"}}}
	if !extAllowed(mi, "a", "github.com/oekit/concurrency/breaker", policySurface(t)) {
		t.Fatal("已声明的矩阵域应放行")
	}
	if extAllowed(mi, "a", "github.com/oagentkit/llm", policySurface(t)) {
		t.Fatal("未声明的矩阵域应被拦")
	}
	if extAllowed(mi, "a", "github.com/yi-nology/agent-harness/protocol", policySurface(t)) {
		t.Fatal("未声明的矩阵域应被拦")
	}
	// 标准库与普通第三方库默认放行。
	if !extAllowed(mi, "a", "time", policySurface(t)) {
		t.Fatal("标准库应放行")
	}
	if !extAllowed(mi, "a", "github.com/cloudwego/eino/schema", policySurface(t)) {
		t.Fatal("非矩阵第三方库应放行")
	}
}

// TestExtAllowedPrefixNotLoose 声明的前缀不得被裸前缀匹配放宽。
//
// 裸 strings.HasPrefix(imp, p) 会让 `github.com/oekit` 这条声明顺带放行
// `github.com/oagentkit/llm`（前缀 `github.com/o` 相同但不是同一个 org）。
// 一条被静默放宽的声明等于没有声明。
//
// 注意：判据是**org 段完全相等**，故 `github.com/oekit-evil/x` 不属于矩阵域
// （它是无关第三方库，按设计默认放行）——这条另有专门用例钉住。
func TestExtAllowedPrefixNotLoose(t *testing.T) {
	mi := moduleIndex{extAllowed: map[string][]string{"a": {"github.com/oekit"}}}
	if extAllowed(mi, "a", "github.com/oagentkit/llm", policySurface(t)) {
		t.Fatal("另一个矩阵域不应被 oekit 的声明顺带放行")
	}
	if extAllowed(mi, "a", "github.com/yi-nology/agent-harness/protocol", policySurface(t)) {
		t.Fatal("另一个矩阵域不应被 oekit 的声明顺带放行")
	}
}

// TestExtAllowedSimilarOrgIsNotMatrix 形近 org（oekit-evil）不属于矩阵域。
//
// 判据用 org 段完全相等，故形近 org 落进「非矩阵第三方库默认放行」——
// 它确实不是矩阵包，放行是对的。要防的是**反向**那侧：
// 真正的矩阵 org 不能因为拼写差异而溜进默认放行分支。
func TestExtAllowedSimilarOrgIsNotMatrix(t *testing.T) {
	surface := policySurface(t)
	if isManagedSurface("github.com/oekit-evil/steal", surface) {
		t.Fatal("形近 org 不应被判为受管包面")
	}
	if !isManagedSurface("github.com/oekit/concurrency", surface) {
		t.Fatal("真矩阵 org 应被判为受管包面")
	}
	mi := moduleIndex{extAllowed: map[string][]string{"a": {}}}
	if !extAllowed(mi, "a", "github.com/oekit-evil/steal", policySurface(t)) {
		t.Fatal("非矩阵第三方库默认放行")
	}
}

// policySurface 读 policy 的 dependency_direction.ext_prefixes 段。
//
// 受管包面**只有一个来源**：policy 文件。测试也走同一条路——测试里另抄一份
// 清单，等于埋下第二事实源，漂移方向恰恰最坏（测试绿、门禁按旧清单判）。
func policySurface(t *testing.T) []string {
	t.Helper()
	raw, err := os.ReadFile(policyRelPath)
	if err != nil {
		t.Fatalf("读 policy: %v", err)
	}
	var doc struct {
		DependencyDirection struct {
			ExtPrefixes []string `yaml:"ext_prefixes"`
		} `yaml:"dependency_direction"`
	}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("policy 解析: %v", err)
	}
	if len(doc.DependencyDirection.ExtPrefixes) == 0 {
		t.Fatal("policy 的 dependency_direction.ext_prefixes 为空（受管包面无人管）")
	}
	return doc.DependencyDirection.ExtPrefixes
}

// contains 简易子串包含（避免为一个断言引入依赖）。
func contains(s, sub string) bool {
	return len(sub) == 0 || (len(s) >= len(sub) && indexOf(s, sub) >= 0)
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
