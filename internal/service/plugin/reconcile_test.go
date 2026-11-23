// 批597 对账与诊断码测试：boot 对账矩阵（spec 2026-11-17-plugin-console-refactor-design
// §6.1 十场景）+ 诊断码封闭词表锁 + 审计零噪声/摘要断言。
// 夹具复用 plugin_svc_test.go 的 pluginFixture（内存库+临时 experts 目录+reload stub）。
package plugin

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/audit"
)

// seedPackDir 造一个在位包目录（pack.yaml 指定 version）；返回目录指纹。
func seedPackDir(t *testing.T, root, name, version string) string {
	t.Helper()
	packDir := filepath.Join(root, name)
	if err := os.MkdirAll(packDir, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := "api_version: 1\nname: " + name + "\nversion: " + version + "\n"
	if err := os.WriteFile(filepath.Join(packDir, "pack.yaml"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	fp, err := fileFingerprint(filepath.Join(packDir, "pack.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	return fp
}

// loadSnap 塞快照（与既有用例同款最小注册表）。
func loadSnap(t *testing.T, svc *PluginSvc, metas ...agents.PackMeta) {
	t.Helper()
	reg, err := agents.NewRegistry([]*agents.AgentDef{
		{Slug: "specialists/x", Name: "X", Layer: "expert", Kind: agents.KindEngine},
	}, 4)
	if err != nil {
		t.Fatal(err)
	}
	svc.store.Store(&agents.Snapshot{Reg: reg, Metas: metas})
}

// attachAudit 接真审计面（与 svc.db 同库）供审计断言；Record 同步落库，无竞态。
func attachAudit(t *testing.T, svc *PluginSvc) {
	t.Helper()
	if err := svc.db.AutoMigrate(&model.AuditLog{}); err != nil {
		t.Fatal(err)
	}
	svc.SetAudit(audit.NewAuditSvc(svc.db, 0, audit.AuditForwardConfig{}))
}

// countAudit 统计某动作的审计行数。
func countAudit(t *testing.T, svc *PluginSvc, action string) int64 {
	t.Helper()
	var n int64
	if err := svc.db.Model(&model.AuditLog{}).Where("action = ?", action).Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	return n
}

func hasDiag(ds []PluginDiagnostic, code string) bool {
	for _, d := range ds {
		if d.Code == code {
			return true
		}
	}
	return false
}

func diagOf(t *testing.T, ds []PluginDiagnostic, code string) PluginDiagnostic {
	t.Helper()
	for _, d := range ds {
		if d.Code == code {
			return d
		}
	}
	t.Fatalf("诊断 %s 不在 %v", code, ds)
	return PluginDiagnostic{}
}

func rowOf(t *testing.T, svc *PluginSvc, name string) *model.Plugin {
	t.Helper()
	row, err := repo.GetPlugin(context.Background(), svc.db, name)
	if err != nil {
		t.Fatal(err)
	}
	if row == nil {
		t.Fatalf("登记行 %s 缺失", name)
	}
	return row
}

// TestDiagCodesLockedVocabulary 词表锁：诊断码封闭词表（reconcile.go 常量）逐字钉住
// ——IDL 注释词表与此互指，一侧漂移即红（spec §4.2 一期 5 码 + 批598E 起 config_missing〔批602 前名 config_incomplete，改名消与 IDL 字段名的同形〕，
// 共 6 码，顺序固定）。
func TestDiagCodesLockedVocabulary(t *testing.T) {
	want := []string{
		"register_missing",
		"fingerprint_drift",
		"source_mismatch",
		"dir_missing",
		"pack_manifest_missing",
		"config_missing",
	}
	if len(DiagCodes) != len(want) {
		t.Fatalf("DiagCodes=%v want=%v（词表长度漂移）", DiagCodes, want)
	}
	for i := range want {
		if DiagCodes[i] != want[i] {
			t.Fatalf("DiagCodes[%d]=%q want=%q（词表内容/顺序漂移）", i, DiagCodes[i], want[i])
		}
	}
}

// ① rsync 型漂移：行指纹≠目录指纹 → Refreshed 含包 + fingerprint_drift(informational)，
// 行 Version/Fingerprint 更新到目录值。
func TestReconcileRefreshesDriftedRow(t *testing.T) {
	svc, root, _ := pluginFixture(t)
	ctx := context.Background()
	dirFP := seedPackDir(t, root, "demo-pack", "1.2.0")
	if err := repo.UpsertPlugin(ctx, svc.db, &model.Plugin{Name: "demo-pack",
		Source: agents.PackSourceMarket, Version: "0.9.0", APIVersion: 1,
		Fingerprint: "old", InstalledAt: time.Now(), UpdatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	loadSnap(t, svc, agents.PackMeta{Name: "demo-pack", Source: agents.PackSourceMarket,
		Version: "1.2.0", APIVersion: 1})

	res, err := svc.Reconcile(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Refreshed) != 1 || res.Refreshed[0] != "demo-pack" {
		t.Fatalf("Refreshed=%v want=[demo-pack]", res.Refreshed)
	}
	if len(res.Filled) != 0 {
		t.Fatalf("Filled=%v want 空", res.Filled)
	}
	if d := diagOf(t, res.Diagnostics, DiagFingerprintDrift); d.Severity != DiagSeverityInformational {
		t.Fatalf("fingerprint_drift severity=%s want informational", d.Severity)
	}
	row := rowOf(t, svc, "demo-pack")
	if row.Version != "1.2.0" || row.Fingerprint != dirFP {
		t.Fatalf("行未刷新到目录值: version=%s fingerprint=%s", row.Version, row.Fingerprint)
	}
}

// ② 登记缺行：fill + register_missing(informational)，行创建且带目录指纹。
func TestReconcileFillsMissingRow(t *testing.T) {
	svc, root, _ := pluginFixture(t)
	ctx := context.Background()
	dirFP := seedPackDir(t, root, "demo-pack", "1.0.0")
	loadSnap(t, svc, agents.PackMeta{Name: "demo-pack", Source: agents.PackSourceMarket,
		Origin: "openocta.com", Version: "1.0.0", APIVersion: 1})

	res, err := svc.Reconcile(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Filled) != 1 || res.Filled[0] != "demo-pack" {
		t.Fatalf("Filled=%v want=[demo-pack]", res.Filled)
	}
	if len(res.Refreshed) != 0 {
		t.Fatalf("Refreshed=%v want 空", res.Refreshed)
	}
	if d := diagOf(t, res.Diagnostics, DiagRegisterMissing); d.Severity != DiagSeverityInformational {
		t.Fatalf("register_missing severity=%s want informational", d.Severity)
	}
	row := rowOf(t, svc, "demo-pack")
	if row.Source != agents.PackSourceMarket || row.Origin != "openocta.com" || row.Version != "1.0.0" {
		t.Fatalf("fill 行元数据不符: %+v", row)
	}
	if row.Fingerprint != dirFP {
		t.Fatalf("fill 应带目录指纹: %s want %s", row.Fingerprint, dirFP)
	}
}

// ③ 登记在目录不在：dir_missing(warning)、不删行、Filled/Refreshed 空。
func TestReconcileFlagsDirMissing(t *testing.T) {
	svc, _, _ := pluginFixture(t)
	ctx := context.Background()
	if err := repo.UpsertPlugin(ctx, svc.db, &model.Plugin{Name: "ghost-pack",
		Source: agents.PackSourceMarket, Version: "1.0.0", APIVersion: 1,
		Fingerprint: "stale", InstalledAt: time.Now(), UpdatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	loadSnap(t, svc) // 快照零包：ghost-pack 只在 DB

	res, err := svc.Reconcile(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Filled) != 0 || len(res.Refreshed) != 0 {
		t.Fatalf("Filled=%v Refreshed=%v want 双空", res.Filled, res.Refreshed)
	}
	if d := diagOf(t, res.Diagnostics, DiagDirMissing); d.Severity != DiagSeverityWarning {
		t.Fatalf("dir_missing severity=%s want warning", d.Severity)
	}
	if row := rowOf(t, svc, "ghost-pack"); row == nil {
		t.Fatal("dir_missing 不得删行")
	}
}

// 批666 清行语义三钉：退役 core 行（内嵌 seed 已不分发该包）boot 对账清行+审计；
// 在册 core 行目录缺失=瞬时漂移，保留告警不删（重启 init 落盘自愈）；market 行
// 目录缺失保留告警（人工通道=Uninstall）。obs-insight/os-basics 的真 seed 事实
// （批661 删包后前者已不在 seed）是判据前提，先断言防漂移。

// ⑤a 退役 core 行：seed 无此包（obs-insight 批661 退役实弹形态）→ 清行进 Pruned +
// plugin.reconcile 审计，行不再出现在管理视图。
func TestReconcilePrunesRetiredCoreRow(t *testing.T) {
	svc, _, _ := pluginFixture(t)
	attachAudit(t, svc)
	ctx := context.Background()
	if seedShipsPack(svc.seedFS, "obs-insight") {
		t.Fatal("前提失效：obs-insight 又回内嵌 seed 了？清行判据钉的是它已退役")
	}
	if err := repo.UpsertPlugin(ctx, svc.db, &model.Plugin{Name: "obs-insight",
		Source: agents.PackSourceCore, Version: "0.1.4", APIVersion: 1,
		Fingerprint: "b09bad8d5df1", InstalledAt: time.Now(), UpdatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	loadSnap(t, svc) // 快照零包：experts/ 无此目录

	// 第一次：Reconcile 断 Pruned 清行（SeedCore 会先清掉行，不能跑在前面）。
	res, err := svc.Reconcile(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Pruned) != 1 || res.Pruned[0] != "obs-insight" {
		t.Fatalf("Pruned=%v want [obs-insight]（退役 core 行须清行）", res.Pruned)
	}
	row, err := repo.GetPlugin(ctx, svc.db, "obs-insight")
	if err != nil {
		t.Fatal(err)
	}
	if row != nil {
		t.Fatal("退役 core 行清行后不得残留")
	}
	// 第二次：补回行走 SeedCore（= boot 路径），断审计摘要带 pruned。
	if err := repo.UpsertPlugin(ctx, svc.db, &model.Plugin{Name: "obs-insight",
		Source: agents.PackSourceCore, Version: "0.1.4", APIVersion: 1,
		Fingerprint: "b09bad8d5df1", InstalledAt: time.Now(), UpdatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := svc.SeedCore(ctx); err != nil {
		t.Fatal(err)
	}
	if row, err := repo.GetPlugin(ctx, svc.db, "obs-insight"); err != nil || row != nil {
		t.Fatalf("SeedCore 路径也须清行，row=%v err=%v", row, err)
	}
	if n := countAudit(t, svc, audit.AuditPluginReconcile); n != 1 {
		t.Fatalf("prune 须发一条 plugin.reconcile 审计，实得 %d", n)
	}
}

// ⑤b 在册 core 行：seed 仍有此包（os-basics）而目录缺失 → 瞬时漂移语义不变：
// 保留行 + dir_missing(warning)，Pruned 为空（重启 init 会重新落盘，不得删登记）。
func TestReconcileKeepsSeededCoreDirMissing(t *testing.T) {
	svc, _, _ := pluginFixture(t)
	ctx := context.Background()
	if !seedShipsPack(svc.seedFS, "os-basics") {
		t.Fatal("前提失效：os-basics 不在内嵌 seed？在册 core 判据面漂移")
	}
	if err := repo.UpsertPlugin(ctx, svc.db, &model.Plugin{Name: "os-basics",
		Source: agents.PackSourceCore, Version: "1.9.4", APIVersion: 1,
		Fingerprint: "fp", InstalledAt: time.Now(), UpdatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	loadSnap(t, svc)

	res, err := svc.Reconcile(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Pruned) != 0 {
		t.Fatalf("在册 core 行 Pruned=%v want 空（不得清行）", res.Pruned)
	}
	if d := diagOf(t, res.Diagnostics, DiagDirMissing); d.Severity != DiagSeverityWarning {
		t.Fatalf("dir_missing severity=%s want warning", d.Severity)
	}
	rowOf(t, svc, "os-basics") // 行必须还在
}

// ⑤c market 行目录缺失：批597 diagnose-only 语义不变（批666 只给退役 core 开清行），
// 人工通道=Uninstall。
func TestReconcileKeepsMarketDirMissing(t *testing.T) {
	svc, _, _ := pluginFixture(t)
	ctx := context.Background()
	if err := repo.UpsertPlugin(ctx, svc.db, &model.Plugin{Name: "ghost-market",
		Source: agents.PackSourceMarket, Version: "1.0.0", APIVersion: 1,
		Fingerprint: "fp", InstalledAt: time.Now(), UpdatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	loadSnap(t, svc)

	res, err := svc.Reconcile(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Pruned) != 0 {
		t.Fatalf("market 行 Pruned=%v want 空（批597 语义不变）", res.Pruned)
	}
	diagOf(t, res.Diagnostics, DiagDirMissing)
	rowOf(t, svc, "ghost-market")
}

// ④ 行 Source=core 而快照声明 market、指纹相同：source_mismatch + 行 Source 翻成 market
// （无 fingerprint_drift——指纹一致仅来源漂移）。
func TestReconcileFlipsSourceOnMismatch(t *testing.T) {
	svc, root, _ := pluginFixture(t)
	ctx := context.Background()
	dirFP := seedPackDir(t, root, "demo-pack", "1.0.0")
	if err := repo.UpsertPlugin(ctx, svc.db, &model.Plugin{Name: "demo-pack",
		Source: agents.PackSourceCore, Version: "1.0.0", APIVersion: 1,
		Fingerprint: dirFP, InstalledAt: time.Now(), UpdatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	loadSnap(t, svc, agents.PackMeta{Name: "demo-pack", Source: agents.PackSourceMarket,
		Version: "1.0.0", APIVersion: 1})

	res, err := svc.Reconcile(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if d := diagOf(t, res.Diagnostics, DiagSourceMismatch); d.Severity != DiagSeverityInformational {
		t.Fatalf("source_mismatch severity=%s want informational", d.Severity)
	}
	if hasDiag(res.Diagnostics, DiagFingerprintDrift) {
		t.Fatal("指纹一致不得报 fingerprint_drift")
	}
	if row := rowOf(t, svc, "demo-pack"); row.Source != agents.PackSourceMarket {
		t.Fatalf("来源应翻 market，得到 %s", row.Source)
	}
}

// ⑤ TOFU 旧行：行指纹空 → 指纹补齐（Refreshed 含包）且无诊断（补齐不判漂移）。
func TestReconcileBackfillsEmptyFingerprint(t *testing.T) {
	svc, root, _ := pluginFixture(t)
	ctx := context.Background()
	dirFP := seedPackDir(t, root, "demo-pack", "1.0.0")
	if err := repo.UpsertPlugin(ctx, svc.db, &model.Plugin{Name: "demo-pack",
		Source: agents.PackSourceMarket, Version: "1.0.0", APIVersion: 1,
		Fingerprint: "", InstalledAt: time.Now(), UpdatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	loadSnap(t, svc, agents.PackMeta{Name: "demo-pack", Source: agents.PackSourceMarket,
		Version: "1.0.0", APIVersion: 1})

	res, err := svc.Reconcile(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Refreshed) != 1 || res.Refreshed[0] != "demo-pack" {
		t.Fatalf("Refreshed=%v want=[demo-pack]", res.Refreshed)
	}
	if len(res.Diagnostics) != 0 {
		t.Fatalf("TOFU 补齐不得发诊断: %v", res.Diagnostics)
	}
	if row := rowOf(t, svc, "demo-pack"); row.Fingerprint != dirFP {
		t.Fatalf("指纹应补齐: %s want %s", row.Fingerprint, dirFP)
	}
}

// ⑥ 目录 pack.yaml 缺失：pack_manifest_missing(warning)、无 refresh（行不动）。
func TestReconcileWarnsWhenPackManifestMissing(t *testing.T) {
	svc, root, _ := pluginFixture(t)
	ctx := context.Background()
	if err := os.MkdirAll(filepath.Join(root, "demo-pack"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := repo.UpsertPlugin(ctx, svc.db, &model.Plugin{Name: "demo-pack",
		Source: agents.PackSourceMarket, Version: "1.0.0", APIVersion: 1,
		Fingerprint: "old", InstalledAt: time.Now(), UpdatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	loadSnap(t, svc, agents.PackMeta{Name: "demo-pack", Source: agents.PackSourceMarket,
		Version: "1.0.0", APIVersion: 1})

	res, err := svc.Reconcile(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if d := diagOf(t, res.Diagnostics, DiagPackManifestMissing); d.Severity != DiagSeverityWarning {
		t.Fatalf("pack_manifest_missing severity=%s want warning", d.Severity)
	}
	if len(res.Refreshed) != 0 {
		t.Fatalf("pack.yaml 缺失不得 refresh: %v", res.Refreshed)
	}
	if row := rowOf(t, svc, "demo-pack"); row.Fingerprint != "old" {
		t.Fatalf("行应原样保留，得到 %s", row.Fingerprint)
	}
}

// ⑦ 无漂移：Filled/Refreshed/Diagnostics 全空（零噪声）；SeedCore 不发 reconcile 审计。
func TestReconcileNoDriftIsSilent(t *testing.T) {
	svc, root, _ := pluginFixture(t)
	ctx := context.Background()
	dirFP := seedPackDir(t, root, "demo-pack", "1.0.0")
	if err := repo.UpsertPlugin(ctx, svc.db, &model.Plugin{Name: "demo-pack",
		Source: agents.PackSourceMarket, Version: "1.0.0", APIVersion: 1,
		Fingerprint: dirFP, InstalledAt: time.Now(), UpdatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	loadSnap(t, svc, agents.PackMeta{Name: "demo-pack", Source: agents.PackSourceMarket,
		Version: "1.0.0", APIVersion: 1})

	res, err := svc.Reconcile(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Filled) != 0 || len(res.Refreshed) != 0 || len(res.Diagnostics) != 0 {
		t.Fatalf("无漂移应全空: filled=%v refreshed=%v diag=%v", res.Filled, res.Refreshed, res.Diagnostics)
	}
	// 审计零噪声：SeedCore 薄壳在无漂移时不得发 plugin.reconcile 事件。
	attachAudit(t, svc)
	if err := svc.SeedCore(ctx); err != nil {
		t.Fatal(err)
	}
	if n := countAudit(t, svc, audit.AuditPluginReconcile); n != 0 {
		t.Fatalf("无漂移应零审计事件，得到 %d", n)
	}
}

// ⑧ refresh 不覆盖用户组合：Disabled=true + 指纹漂移 → refresh 后 Disabled 仍 true、
// InstalledAt 不变（UpsertPlugin conflict 列不含 disabled/installed_at）。
func TestReconcileRefreshPreservesDisabledAndInstalledAt(t *testing.T) {
	svc, root, _ := pluginFixture(t)
	ctx := context.Background()
	seedPackDir(t, root, "demo-pack", "1.1.0")
	placedAt := time.Now().Add(-time.Hour).Truncate(time.Second)
	if err := repo.UpsertPlugin(ctx, svc.db, &model.Plugin{Name: "demo-pack",
		Source: agents.PackSourceMarket, Version: "0.9.0", APIVersion: 1,
		Fingerprint: "old", InstalledAt: placedAt, UpdatedAt: placedAt}); err != nil {
		t.Fatal(err)
	}
	// 冲突更新列不含 disabled：建行后显式置 disabled，钉住「refresh 不翻转用户组合」。
	if err := repo.SetPluginDisabled(ctx, svc.db, "demo-pack", true, "t"); err != nil {
		t.Fatal(err)
	}
	loadSnap(t, svc, agents.PackMeta{Name: "demo-pack", Source: agents.PackSourceMarket,
		Version: "1.1.0", APIVersion: 1})

	res, err := svc.Reconcile(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Refreshed) != 1 {
		t.Fatalf("Refreshed=%v want=[demo-pack]", res.Refreshed)
	}
	row := rowOf(t, svc, "demo-pack")
	if !row.Disabled {
		t.Fatal("refresh 后 Disabled 应仍 true")
	}
	if !row.InstalledAt.Equal(placedAt) {
		t.Fatalf("refresh 后 InstalledAt 应不变: %v want %v", row.InstalledAt, placedAt)
	}
}

// ⑨ core 包 seed 升级/rsync 换内容：指纹漂移照 refresh，Source 保持 core 不翻转
// （翻转只随快照声明——meta=core 时行恒 core）。
func TestReconcileKeepsCoreSourceOnSeedUpgrade(t *testing.T) {
	svc, root, _ := pluginFixture(t)
	ctx := context.Background()
	seedPackDir(t, root, "demo-pack", "1.1.0")
	if err := repo.UpsertPlugin(ctx, svc.db, &model.Plugin{Name: "demo-pack",
		Source: agents.PackSourceCore, Version: "1.0.0", APIVersion: 1,
		Fingerprint: "old", InstalledAt: time.Now(), UpdatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	loadSnap(t, svc, agents.PackMeta{Name: "demo-pack", Source: agents.PackSourceCore,
		Version: "1.1.0", APIVersion: 1})

	res, err := svc.Reconcile(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !hasDiag(res.Diagnostics, DiagFingerprintDrift) {
		t.Fatal("指纹漂移应有 fingerprint_drift 诊断")
	}
	if hasDiag(res.Diagnostics, DiagSourceMismatch) {
		t.Fatal("meta=core 时不得报 source_mismatch")
	}
	row := rowOf(t, svc, "demo-pack")
	if row.Source != agents.PackSourceCore {
		t.Fatalf("Source 应保持 core，得到 %s", row.Source)
	}
	if row.Version != "1.1.0" {
		t.Fatalf("版本应刷新到目录值，得到 %s", row.Version)
	}
}

// ⑩ refresh 后 List() 立即反映新版本，且携带 fingerprint_drift 诊断（List 装配
// lastReconcile informational）。
func TestReconcileDriftVisibleInList(t *testing.T) {
	svc, root, _ := pluginFixture(t)
	ctx := context.Background()
	seedPackDir(t, root, "demo-pack", "1.2.0")
	if err := repo.UpsertPlugin(ctx, svc.db, &model.Plugin{Name: "demo-pack",
		Source: agents.PackSourceMarket, Version: "0.9.0", APIVersion: 1,
		Fingerprint: "old", InstalledAt: time.Now(), UpdatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	loadSnap(t, svc, agents.PackMeta{Name: "demo-pack", Source: agents.PackSourceMarket,
		Version: "1.2.0", APIVersion: 1})

	if _, err := svc.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	rows, err := svc.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("rows=%d want 1", len(rows))
	}
	v := rows[0]
	if v.Version != "1.2.0" {
		t.Fatalf("List 版本应=目录版本，得到 %s", v.Version)
	}
	if d := diagOf(t, v.Diagnostics, DiagFingerprintDrift); d.Severity != DiagSeverityInformational {
		t.Fatalf("List 应携带 fingerprint_drift(informational)，得到 %+v", v.Diagnostics)
	}
}

// List 装配诊断三路：dir_missing（meta 缺失现算）/ pack_manifest_missing（meta 在
// pack.yaml 缺现算）/ lastReconcile informational（合并不覆盖）。
func TestListDiagnosticsWiring(t *testing.T) {
	svc, root, _ := pluginFixture(t)
	ctx := context.Background()
	// dir_missing：登记在而目录不在（也不在快照）。
	if err := repo.UpsertPlugin(ctx, svc.db, &model.Plugin{Name: "ghost-pack",
		Source: agents.PackSourceMarket, APIVersion: 1,
		Fingerprint: "x", InstalledAt: time.Now(), UpdatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	// pack_manifest_missing：目录在而 pack.yaml 缺（meta 手造在位）。
	if err := os.MkdirAll(filepath.Join(root, "no-manifest"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := repo.UpsertPlugin(ctx, svc.db, &model.Plugin{Name: "no-manifest",
		Source: agents.PackSourceMarket, APIVersion: 1,
		Fingerprint: "x", InstalledAt: time.Now(), UpdatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	// informational：drift → Reconcile 后 List 合并 lastReconcile。
	seedPackDir(t, root, "demo-pack", "1.2.0")
	if err := repo.UpsertPlugin(ctx, svc.db, &model.Plugin{Name: "demo-pack",
		Source: agents.PackSourceMarket, Version: "0.9.0", APIVersion: 1,
		Fingerprint: "old", InstalledAt: time.Now(), UpdatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	loadSnap(t, svc,
		agents.PackMeta{Name: "demo-pack", Source: agents.PackSourceMarket, Version: "1.2.0", APIVersion: 1},
		agents.PackMeta{Name: "no-manifest", Source: agents.PackSourceMarket, APIVersion: 1})
	if _, err := svc.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}

	rows, err := svc.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]PluginAdminView{}
	for _, r := range rows {
		byName[r.Name] = r
	}
	ghost := byName["ghost-pack"]
	if ghost.DirPresent {
		t.Fatal("ghost-pack 应 DirPresent=false")
	}
	if d := diagOf(t, ghost.Diagnostics, DiagDirMissing); d.Severity != DiagSeverityWarning {
		t.Fatalf("ghost 诊断应 dir_missing(warning): %+v", ghost.Diagnostics)
	}
	noManifest := byName["no-manifest"]
	if d := diagOf(t, noManifest.Diagnostics, DiagPackManifestMissing); d.Severity != DiagSeverityWarning {
		t.Fatalf("no-manifest 诊断应 pack_manifest_missing(warning): %+v", noManifest.Diagnostics)
	}
	pack := byName["demo-pack"]
	if d := diagOf(t, pack.Diagnostics, DiagFingerprintDrift); d.Severity != DiagSeverityInformational {
		t.Fatalf("demo-pack 诊断应含 fingerprint_drift(informational): %+v", pack.Diagnostics)
	}
}

// SeedCore 薄壳审计摘要：漂移经 SeedCore 对账后发一条 plugin.reconcile（actor=system，
// resource=boot，detail 带 filled/refreshed）。
func TestSeedCoreReconcileAuditsDrift(t *testing.T) {
	svc, root, _ := pluginFixture(t)
	ctx := context.Background()
	seedPackDir(t, root, "demo-pack", "1.1.0")
	if err := repo.UpsertPlugin(ctx, svc.db, &model.Plugin{Name: "demo-pack",
		Source: agents.PackSourceMarket, Version: "0.9.0", APIVersion: 1,
		Fingerprint: "old", InstalledAt: time.Now(), UpdatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	loadSnap(t, svc, agents.PackMeta{Name: "demo-pack", Source: agents.PackSourceMarket,
		Version: "1.1.0", APIVersion: 1})
	attachAudit(t, svc)

	if err := svc.SeedCore(ctx); err != nil {
		t.Fatal(err)
	}
	if n := countAudit(t, svc, audit.AuditPluginReconcile); n != 1 {
		t.Fatalf("漂移对账应恰一条 reconcile 审计，得到 %d", n)
	}
	var entry model.AuditLog
	if err := svc.db.Where("action = ?", audit.AuditPluginReconcile).First(&entry).Error; err != nil {
		t.Fatal(err)
	}
	if entry.Actor != "system" || entry.ResourceType != "plugin" || entry.ResourceID != "boot" {
		t.Fatalf("审计条目不符: actor=%s type=%s id=%s", entry.Actor, entry.ResourceType, entry.ResourceID)
	}
	var detail map[string]any
	if err := json.Unmarshal(entry.Detail, &detail); err != nil {
		t.Fatalf("detail 应为 JSON: %v", err)
	}
	refreshed, _ := detail["refreshed"].([]any)
	if len(refreshed) != 1 || refreshed[0] != "demo-pack" {
		t.Fatalf("detail.refreshed=%v want [demo-pack]", detail["refreshed"])
	}
}
