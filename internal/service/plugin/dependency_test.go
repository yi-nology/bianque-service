// 依赖闭包与环检测（批598 B）+ 装前契约版本门禁（批598 C）判据。
//
// 三条纪律（同 plugin_lifecycle_test.go 头注：不自己复刻实现逻辑——自己复刻 ⇒
// 改生产代码不会红 ⇒ 假绿）：
//   - 闭包：**走 ResolveClosure / Install 真管线**，判定面用「磁盘在位包目录」真形态
//     （不 stub 判定面——判定面本身是被测对象）；
//   - 环/缺提供者：断言 DependencyError 的 Edges/CyclePath 结构 + Error() 文案链路；
//   - 跳过留痕：装真包，查 bq_audit_log 落库 Detail 的 skipped_dependency_closure 键。
package plugin

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/audit"
)

// depFixture 闭包判据夹具：svc + experts 根 + db（audit 断言用）。
// depCheck 恒装配（返回 nil=第一层放行）——闭包层与第一层判定解耦的语境。
func depFixture(t *testing.T) (*PluginSvc, string, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Plugin{}, &model.ExpertToggle{}, &model.McpToggle{}, &model.AuditLog{}); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	svc := NewPluginSvc(db, &agents.SnapshotStore{}, root)
	svc.SetReload(func(ctx context.Context) error { return nil })
	svc.SetDependencyChecker(func(deps *agents.PackDepends) []string { return nil })
	svc.SetAudit(audit.NewAuditSvc(db, 0, audit.AuditForwardConfig{}))
	return svc, root, db
}

// putPack 在 experts 根下落一个在位包（闭包判定面的真形态：磁盘目录 + pack.yaml）。
func putPack(t *testing.T, root, name, yamlBody string) {
	t.Helper()
	dir := filepath.Join(root, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "pack.yaml"), []byte(yamlBody), 0o644); err != nil {
		t.Fatal(err)
	}
}

// stagedBundle 造一个待装 bundle 目录（Install 的 src），pack.yaml 内容自定义。
func stagedBundle(t *testing.T, name, yamlBody string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "pack.yaml"), []byte(yamlBody), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// installAuditDetail 取「最近一条 plugin/<name> 审计行」的 Detail JSON（空串=无行）。
func installAuditDetail(t *testing.T, db *gorm.DB, action, name string) string {
	t.Helper()
	var row model.AuditLog
	err := db.Where("resource_type = ? AND resource_id = ? AND action = ?", "plugin", name, action).
		Order("id DESC").First(&row).Error
	if err != nil {
		return ""
	}
	return string(row.Detail)
}

// TestResolveClosureDirectChain 直链：A 依赖 B 提供的技能，B 在位 ⇒ 闭包= [B]。
func TestResolveClosureDirectChain(t *testing.T) {
	svc, root, _ := depFixture(t)
	ctx := context.Background()
	putPack(t, root, "b", "api_version: 1\nname: b\nversion: 1.0.0\nprovides:\n  skills:\n    - sop-x\n")
	staged := stagedBundle(t, "a", "api_version: 1\nname: a\nversion: 1.0.0\ndepends_on:\n  skills:\n    - sop-x\n")

	closure, missing, cycle, _, err := svc.ResolveClosure(ctx, staged)
	if err != nil {
		t.Fatalf("直链闭包应满足: %v", err)
	}
	if len(missing) != 0 || len(cycle) != 0 {
		t.Fatalf("不应有缺失/环: %+v %+v", missing, cycle)
	}
	if len(closure) != 1 || closure[0] != "b" {
		t.Fatalf("闭包应=[b]，实得 %v", closure)
	}
}

// TestResolveClosureTransitive 传递闭包：A→(s1)→B→(s2)→C ⇒ 闭包 [B C]。
func TestResolveClosureTransitive(t *testing.T) {
	svc, root, _ := depFixture(t)
	ctx := context.Background()
	putPack(t, root, "b", "api_version: 1\nname: b\nversion: 1.0.0\nprovides:\n  skills:\n    - s-one\ndepends_on:\n  skills:\n    - s-two\n")
	putPack(t, root, "c", "api_version: 1\nname: c\nversion: 1.0.0\nprovides:\n  skills:\n    - s-two\n")
	staged := stagedBundle(t, "a", "api_version: 1\nname: a\nversion: 1.0.0\ndepends_on:\n  skills:\n    - s-one\n")

	closure, missing, cycle, _, err := svc.ResolveClosure(ctx, staged)
	if err != nil {
		t.Fatalf("传递闭包应满足: %v", err)
	}
	if len(missing) != 0 || len(cycle) != 0 {
		t.Fatalf("不应有缺失/环: %+v %+v", missing, cycle)
	}
	if len(closure) != 2 || closure[0] != "b" || closure[1] != "c" {
		t.Fatalf("闭包应=[b c]，实得 %v", closure)
	}
}

// TestResolveClosureCycle 环：A 提供 s1 被 B 依赖、B 提供 s2 被 A 依赖 ⇒ 拒并列出链路。
func TestResolveClosureCycle(t *testing.T) {
	svc, root, _ := depFixture(t)
	ctx := context.Background()
	putPack(t, root, "b", "api_version: 1\nname: b\nversion: 1.0.0\nprovides:\n  skills:\n    - s-two\ndepends_on:\n  skills:\n    - s-one\n")
	staged := stagedBundle(t, "a", "api_version: 1\nname: a\nversion: 1.0.0\nprovides:\n  skills:\n    - s-one\ndepends_on:\n  skills:\n    - s-two\n")

	_, missing, cycle, _, err := svc.ResolveClosure(ctx, staged)
	if err == nil {
		t.Fatal("依赖环应拒绝")
	}
	var de *DependencyError
	if !errors.As(err, &de) {
		t.Fatalf("错误应携带 DependencyError: %T %v", err, err)
	}
	if len(missing) != 0 {
		t.Fatalf("环场景不应误报缺失: %+v", missing)
	}
	if len(cycle) != 3 || cycle[0] != "a" || cycle[1] != "b" || cycle[2] != "a" {
		t.Fatalf("环链路应为 [a b a]，实得 %v", cycle)
	}
	if !strings.Contains(err.Error(), "a→b→a") {
		t.Fatalf("拒绝文案应列环链路: %v", err)
	}
	// 安装真管线同拒，且不落盘。
	svc2, root2, _ := depFixture(t)
	putPack(t, root2, "b", "api_version: 1\nname: b\nversion: 1.0.0\nprovides:\n  skills:\n    - s-two\ndepends_on:\n  skills:\n    - s-one\n")
	bundle := stagedBundle(t, "a", "api_version: 1\nname: a\nversion: 1.0.0\nprovides:\n  skills:\n    - s-one\ndepends_on:\n  skills:\n    - s-two\n")
	if _, ierr := svc2.Install(ctx, bundle, "", false, false, "t"); ierr == nil {
		t.Fatal("安装带环包应拒绝")
	}
	if _, serr := os.Stat(filepath.Join(root2, "a")); serr == nil {
		t.Fatal("带环包不得激活目录")
	}
}

// TestResolveClosureMissingProvider 缺提供者：技能无人提供 ⇒ missing 边带「技能→依赖方」映射。
func TestResolveClosureMissingProvider(t *testing.T) {
	svc, root, _ := depFixture(t)
	ctx := context.Background()
	// 目录面非空（有在位包但无人提供该技能）——「缺提供者」不是「判定面缺席」。
	putPack(t, root, "base", "api_version: 1\nname: base\nversion: 1.0.0\nprovides:\n  skills:\n    - other-sop\n")
	staged := stagedBundle(t, "a", "api_version: 1\nname: a\nversion: 1.0.0\ndepends_on:\n  skills:\n    - ghost-sop\n")

	_, missing, _, _, err := svc.ResolveClosure(ctx, staged)
	if err == nil {
		t.Fatal("缺提供者应拒绝")
	}
	if len(missing) != 1 || missing[0].Skill != "ghost-sop" || missing[0].RequiredBy != "a" || missing[0].ProviderPack != "" {
		t.Fatalf("missing 边应={ghost-sop, RequiredBy:a}，实得 %+v", missing)
	}
	if !strings.Contains(err.Error(), "ghost-sop") || !strings.Contains(err.Error(), "a") {
		t.Fatalf("拒绝文案应列映射: %v", err)
	}
}

// TestResolveClosureMultiProvider 多提供者取字典序首个 + notes 写明。
func TestResolveClosureMultiProvider(t *testing.T) {
	svc, root, _ := depFixture(t)
	ctx := context.Background()
	putPack(t, root, "zz", "api_version: 1\nname: zz\nversion: 1.0.0\nprovides:\n  skills:\n    - shared-sop\n")
	putPack(t, root, "aa", "api_version: 1\nname: aa\nversion: 1.0.0\nprovides:\n  skills:\n    - shared-sop\n")
	staged := stagedBundle(t, "a", "api_version: 1\nname: a\nversion: 1.0.0\ndepends_on:\n  skills:\n    - shared-sop\n")

	closure, _, _, notes, err := svc.ResolveClosure(ctx, staged)
	if err != nil {
		t.Fatalf("多提供者应取首个满足: %v", err)
	}
	if len(closure) != 1 || closure[0] != "aa" {
		t.Fatalf("应取字典序首个 aa，实得 %v", closure)
	}
	found := false
	for _, n := range notes {
		if strings.Contains(n, "aa") && strings.Contains(n, "多包提供") {
			found = true
		}
	}
	if !found {
		t.Fatalf("notes 应写明多提供者取舍: %v", notes)
	}
}

// TestResolveClosureSelfSatisfy 自满足：staged 自己 provides 的依赖不算前提（零闭包）。
func TestResolveClosureSelfSatisfy(t *testing.T) {
	svc, _, _ := depFixture(t)
	ctx := context.Background()
	staged := stagedBundle(t, "a", "api_version: 1\nname: a\nversion: 1.0.0\nprovides:\n  skills:\n    - own-sop\ndepends_on:\n  skills:\n    - own-sop\n")

	closure, missing, cycle, _, err := svc.ResolveClosure(ctx, staged)
	if err != nil {
		t.Fatalf("自满足应放行: %v", err)
	}
	if len(missing) != 0 || len(cycle) != 0 || len(closure) != 0 {
		t.Fatalf("自满足不应产生缺失/环/闭包: %+v %+v %v", missing, cycle, closure)
	}
}

// TestResolveClosureDisabledProviderSatisfies 禁用包算满足（装配期「包在位」语义）+ notes 注明。
func TestResolveClosureDisabledProviderSatisfies(t *testing.T) {
	svc, root, db := depFixture(t)
	ctx := context.Background()
	putPack(t, root, "b", "api_version: 1\nname: b\nversion: 1.0.0\nprovides:\n  skills:\n    - sop-x\n")
	if err := repo.UpsertPlugin(ctx, db, &model.Plugin{Name: "b", Source: agents.PackSourceMarket,
		Disabled: true, InstalledAt: time.Now(), UpdatedAt: time.Now(), APIVersion: agents.PackAPIVersion}); err != nil {
		t.Fatal(err)
	}
	staged := stagedBundle(t, "a", "api_version: 1\nname: a\nversion: 1.0.0\ndepends_on:\n  skills:\n    - sop-x\n")

	closure, missing, _, notes, err := svc.ResolveClosure(ctx, staged)
	if err != nil {
		t.Fatalf("禁用包在位应满足装配期前提: %v", err)
	}
	if len(missing) != 0 || len(closure) != 1 || closure[0] != "b" {
		t.Fatalf("闭包应=[b]，实得 %v / missing %+v", closure, missing)
	}
	found := false
	for _, n := range notes {
		if strings.Contains(n, "禁用") && strings.Contains(n, "b") {
			found = true
		}
	}
	if !found {
		t.Fatalf("notes 应注明提供包处于禁用态: %v", notes)
	}
}

// TestInstallSkipsClosureWithAudit allow_missing_deps=true ⇒ 跳过闭包拒绝但审计留痕链路；
// false ⇒ 拒（两个方向钉住）。
func TestInstallSkipsClosureWithAudit(t *testing.T) {
	svc, root, db := depFixture(t)
	ctx := context.Background()
	putPack(t, root, "base", "api_version: 1\nname: base\nversion: 1.0.0\nprovides:\n  skills:\n    - other-sop\n")
	bundle := stagedBundle(t, "a", "api_version: 1\nname: a\nversion: 1.0.0\ndepends_on:\n  skills:\n    - ghost-sop\n")

	// false：闭包拒绝（结构性洞不可静默装）。
	if _, err := svc.Install(ctx, bundle, "", false, false, "t"); err == nil {
		t.Fatal("闭包缺失应拒")
	}
	if _, serr := os.Stat(filepath.Join(root, "a")); serr == nil {
		t.Fatal("闭包缺失时不得激活目录")
	}
	// true：放行 + 审计 Detail 留痕被跳过的链路。
	if _, err := svc.Install(ctx, bundle, "", true, false, "t"); err != nil {
		t.Fatalf("allow_missing_deps 应放行: %v", err)
	}
	detail := installAuditDetail(t, db, audit.AuditPluginInstall, "a")
	if !strings.Contains(detail, "skipped_dependency_closure") || !strings.Contains(detail, "ghost-sop") {
		t.Fatalf("审计应留痕被跳过的闭包链路: %s", detail)
	}
}

// TestInstallClosureSatisfiedNoSkipAudit 闭包全满足 ⇒ 审计无 skipped_dependency_closure 键（零噪声）。
func TestInstallClosureSatisfiedNoSkipAudit(t *testing.T) {
	svc, root, db := depFixture(t)
	ctx := context.Background()
	putPack(t, root, "b", "api_version: 1\nname: b\nversion: 1.0.0\nprovides:\n  skills:\n    - sop-x\n")
	bundle := stagedBundle(t, "a", "api_version: 1\nname: a\nversion: 1.0.0\ndepends_on:\n  skills:\n    - sop-x\n")

	if _, err := svc.Install(ctx, bundle, "", false, false, "t"); err != nil {
		t.Fatalf("闭包全满足应放行: %v", err)
	}
	detail := installAuditDetail(t, db, audit.AuditPluginInstall, "a")
	if detail == "" {
		t.Fatal("应有安装审计行")
	}
	if strings.Contains(detail, "skipped_dependency_closure") {
		t.Fatalf("闭包全满足不应留跳过痕: %s", detail)
	}
}

// TestUpgradeRejectsClosureMissing 升级路同判据：闭包缺失拒绝，旧版保持原位。
func TestUpgradeRejectsClosureMissing(t *testing.T) {
	svc, root, _ := depFixture(t)
	ctx := context.Background()
	putPack(t, root, "base", "api_version: 1\nname: base\nversion: 1.0.0\nprovides:\n  skills:\n    - other-sop\n")
	v1 := stagedBundle(t, "demo", "api_version: 1\nname: demo\nversion: 1.0.0\n")
	if _, err := svc.Install(ctx, v1, "", false, false, "t"); err != nil {
		t.Fatalf("安装 v1: %v", err)
	}
	v2 := stagedBundle(t, "demo", "api_version: 1\nname: demo\nversion: 2.0.0\ndepends_on:\n  skills:\n    - ghost-sop\n")
	if _, err := svc.Upgrade(ctx, "demo", v2, "", false, false, "t"); err == nil {
		t.Fatal("升级闭包缺失应拒")
	}
	raw, rerr := os.ReadFile(filepath.Join(root, "demo", "pack.yaml"))
	if rerr != nil || !strings.Contains(string(raw), "1.0.0") {
		t.Fatalf("拒绝后旧版应原位（v1），实得 %s (%v)", raw, rerr)
	}
}

// ── C 版本门禁 ──

// TestInstallRejectsWrongAPIVersion 装路：api_version 不符 ⇒ 拒，文案带两个版本值。
func TestInstallRejectsWrongAPIVersion(t *testing.T) {
	svc, root, _ := depFixture(t)
	ctx := context.Background()
	bundle := stagedBundle(t, "demo", "api_version: 99\nname: demo\nversion: 1.0.0\n")
	_, err := svc.Install(ctx, bundle, "", false, false, "t")
	if err == nil {
		t.Fatal("api_version 不符应拒")
	}
	if !strings.Contains(err.Error(), "api_version=99") || !strings.Contains(err.Error(), "平台契约 1") {
		t.Fatalf("拒绝文案应带包声明值与平台契约值: %v", err)
	}
	if _, serr := os.Stat(filepath.Join(root, "demo")); serr == nil {
		t.Fatal("版本门禁拒绝时不得激活目录")
	}
	// 相符 ⇒ 过（api_version: 1 全量既有用例即此形态，此处装一次对照）。
	okBundle := stagedBundle(t, "demo", "api_version: 1\nname: demo\nversion: 1.0.0\n")
	if _, err := svc.Install(ctx, okBundle, "", false, false, "t"); err != nil {
		t.Fatalf("api_version 相符应过: %v", err)
	}
}

// TestUpgradeRejectsWrongAPIVersion 升路：api_version 不符 ⇒ 拒，旧版原位。
func TestUpgradeRejectsWrongAPIVersion(t *testing.T) {
	svc, root, _ := depFixture(t)
	ctx := context.Background()
	v1 := stagedBundle(t, "demo", "api_version: 1\nname: demo\nversion: 1.0.0\n")
	if _, err := svc.Install(ctx, v1, "", false, false, "t"); err != nil {
		t.Fatalf("安装 v1: %v", err)
	}
	v2 := stagedBundle(t, "demo", "api_version: 99\nname: demo\nversion: 2.0.0\n")
	_, err := svc.Upgrade(ctx, "demo", v2, "", false, false, "t")
	if err == nil {
		t.Fatal("升级 api_version 不符应拒")
	}
	if !strings.Contains(err.Error(), "api_version=99") || !strings.Contains(err.Error(), "平台契约 1") {
		t.Fatalf("拒绝文案应带两个版本值: %v", err)
	}
	raw, rerr := os.ReadFile(filepath.Join(root, "demo", "pack.yaml"))
	if rerr != nil || !strings.Contains(string(raw), "1.0.0") {
		t.Fatalf("拒绝后旧版应原位（v1），实得 %s (%v)", raw, rerr)
	}
}
