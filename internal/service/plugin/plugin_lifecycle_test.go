// 插件生命周期治理判据（批次四百三十八）：历史版本清扫 + 回滚 + 供应链完整性校验。
//
// 三条判据各打**真实形态**（不自己复刻实现逻辑——自己复刻 ⇒ 改生产代码不会红 ⇒ 假绿）：
//   - 清扫：造一个「时间戳在名里的真历史版本目录」与一个保留期内的，判只有过期的被清；
//   - 回滚：真升级一次（⇒ 旧版真进 _trash）再回滚，判目录内容与登记行都回到旧版；
//   - 完整性：拿真 pack.yaml 算 sha256，判期望值不符即拒、期望值相符即过。
package plugin

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
)

// TestGCTrashRemovesOnlyExpired 历史版本清扫：过期的清掉、保留期内的留下。
func TestGCTrashRemovesOnlyExpired(t *testing.T) {
	svc, root, _ := pluginFixture(t)
	svc.SetTrashRetention(7)
	trashDir := filepath.Join(root, "_trash")
	old := filepath.Join(trashDir, "demo-"+time.Now().Add(-30*24*time.Hour).Format("20060102-150405.000000000"))
	fresh := filepath.Join(trashDir, "demo-"+time.Now().Format("20060102-150405.000000000"))
	for _, d := range []string{old, fresh} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// 暂存残留：mtime 很旧 ⇒ 该清；mtime 很新 ⇒ 不该清。
	stale := filepath.Join(root, "_staging", "bundle-1")
	freshStage := filepath.Join(root, "_staging", "bundle-2")
	for _, d := range []string{stale, freshStage} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	oldTime := time.Now().Add(-30 * 24 * time.Hour)
	if err := os.Chtimes(stale, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}

	n, err := svc.GCTrash(context.Background())
	if err != nil {
		t.Fatalf("GC: %v", err)
	}
	if n != 2 {
		t.Fatalf("应清 2 个（1 历史版本 + 1 暂存残留），实得 %d", n)
	}
	if _, err := os.Stat(old); err == nil {
		t.Fatal("过期历史版本应被清")
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Fatal("保留期内历史版本不该被清")
	}
	if _, err := os.Stat(stale); err == nil {
		t.Fatal("过期暂存残留应被清")
	}
	if _, err := os.Stat(freshStage); err != nil {
		t.Fatal("新暂存残留不该被清（并发安装面）")
	}
}

// TestGCTrashKeepsAllWhenNeverExpire 保留期=永保留（负数）⇒ 一律不清。
func TestGCTrashKeepsAllWhenNeverExpire(t *testing.T) {
	svc, root, _ := pluginFixture(t)
	svc.SetTrashRetention(-1)
	old := filepath.Join(root, "_trash", "demo-"+time.Now().Add(-365*24*time.Hour).Format("20060102-150405.000000000"))
	if err := os.MkdirAll(old, 0o755); err != nil {
		t.Fatal(err)
	}
	n, err := svc.GCTrash(context.Background())
	if err != nil {
		t.Fatalf("GC: %v", err)
	}
	if n != 0 {
		t.Fatalf("永保留期不该清任何东西，实得 %d", n)
	}
	if _, err := os.Stat(old); err != nil {
		t.Fatal("永保留期下历史版本不该被清")
	}
}

// TestGCStagingRemovesOnlyStale 暂存面 GC（批598 D）：mtime 超阈的孤儿 staging 删、
// 在途（新鲜）staging 留、计数正确。
func TestGCStagingRemovesOnlyStale(t *testing.T) {
	svc, root, _ := pluginFixture(t)
	stale := filepath.Join(root, "_staging", "bundle-1")
	fresh := filepath.Join(root, "_staging", "bundle-2")
	for _, d := range []string{stale, fresh} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	oldTime := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(stale, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	n, err := svc.GCStaging(context.Background(), time.Hour)
	if err != nil {
		t.Fatalf("GCStaging: %v", err)
	}
	if n != 1 {
		t.Fatalf("应清 1 个孤儿 staging，实得 %d", n)
	}
	if _, err := os.Stat(stale); err == nil {
		t.Fatal("超阈孤儿 staging 应被删")
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Fatal("在途（新鲜）staging 不该被删")
	}
	// 目录缺席=干净（不报错）。
	if n2, err := svc.GCStaging(context.Background(), time.Hour); err != nil || n2 != 0 {
		t.Fatalf("二次清扫应空: n=%d err=%v", n2, err)
	}
}

// TestGCStagingNonPositiveIsNoop 非正阈值一律 no-op（全删语义=误删在途安装面，不提供）。
func TestGCStagingNonPositiveIsNoop(t *testing.T) {
	svc, root, _ := pluginFixture(t)
	stale := filepath.Join(root, "_staging", "bundle-1")
	if err := os.MkdirAll(stale, 0o755); err != nil {
		t.Fatal(err)
	}
	oldTime := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(stale, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	for _, d := range []time.Duration{0, -time.Hour} {
		n, err := svc.GCStaging(context.Background(), d)
		if err != nil || n != 0 {
			t.Fatalf("非正阈值应 no-op: d=%v n=%d err=%v", d, n, err)
		}
	}
	if _, err := os.Stat(stale); err != nil {
		t.Fatal("非正阈值下不得删除")
	}
}

// TestRollbackRestoresPreviousVersion 回滚：目录与登记行都回到旧版。
func TestRollbackRestoresPreviousVersion(t *testing.T) {
	svc, root, _ := pluginFixture(t)
	ctx := context.Background()

	// 先装 v1（正路：bundle → 安装 → 登记行 v1）。
	bundleV1 := mkBundle(t, t.TempDir(), "demo")
	if err := os.WriteFile(filepath.Join(bundleV1, "demo", "pack.yaml"),
		[]byte("api_version: 1\nname: demo\nversion: 1.0.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Install(ctx, filepath.Join(bundleV1, "demo"), "", false, false, "t"); err != nil {
		t.Fatalf("安装 v1: %v", err)
	}
	bundleV2 := mkBundle(t, t.TempDir(), "demo")
	if err := os.WriteFile(filepath.Join(bundleV2, "demo", "pack.yaml"),
		[]byte("api_version: 1\nname: demo\nversion: 2.0.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Upgrade(ctx, "demo", filepath.Join(bundleV2, "demo"), "", false, false, "t"); err != nil {
		t.Fatalf("升级 v2: %v", err)
	}
	// 当前是 v2，旧版 v1 在 _trash。
	raw, err := os.ReadFile(filepath.Join(root, "demo", "pack.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "2.0.0") {
		t.Fatalf("升级后应是 v2，得到 %s", raw)
	}
	// 回滚。
	view, err := svc.Rollback(ctx, "demo", "t")
	if err != nil {
		t.Fatalf("回滚: %v", err)
	}
	raw, err = os.ReadFile(filepath.Join(root, "demo", "pack.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "1.0.0") {
		t.Fatalf("回滚后目录应回到 v1，得到 %s", raw)
	}
	if view.Version != "1.0.0" {
		t.Fatalf("回滚后登记行版本应回 v1，得到 %s", view.Version)
	}
	// 当前版本（v2）也应被保留在 _trash（回滚可再回滚）。
	found := false
	entries, _ := os.ReadDir(filepath.Join(root, "_trash"))
	for _, e := range entries {
		if e.IsDir() && len(e.Name()) > len("demo-") && e.Name()[:len("demo-")] == "demo-" {
			found = true
		}
	}
	if !found {
		t.Fatal("回滚后当前版本应留在 _trash（回滚可再回滚）")
	}
}

// TestRollbackWithoutHistory 无历史版本 ⇒ 明确报错（不是静默成功）。
func TestRollbackWithoutHistory(t *testing.T) {
	svc, _, _ := pluginFixture(t)
	ctx := context.Background()
	if _, err := svc.Install(ctx, filepath.Join(mkBundle(t, t.TempDir(), "demo"), "demo"), "", false, false, "t"); err != nil {
		t.Fatalf("安装: %v", err)
	}
	if _, err := svc.Rollback(ctx, "demo", "t"); err == nil {
		t.Fatal("无历史版本应报错")
	}
}

// TestInstallRejectsMismatchedFingerprint 供应链完整性：期望指纹不符即拒。
func TestInstallRejectsMismatchedFingerprint(t *testing.T) {
	svc, root, _ := pluginFixture(t)
	ctx := context.Background()
	bundle := mkBundle(t, t.TempDir(), "demo")

	// 期望值不符 ⇒ 拒，且**不得落盘**（原子性：失败不留半装状态）。
	if _, err := svc.Install(ctx, filepath.Join(bundle, "demo"), "deadbeef", false, false, "t"); err == nil {
		t.Fatal("指纹不符应拒")
	}
	if _, err := os.Stat(filepath.Join(root, "demo")); err == nil {
		t.Fatal("指纹不符时不得激活包目录")
	}
	// 期望值相符 ⇒ 过。
	fp, err := fileFingerprint(filepath.Join(bundle, "demo", "pack.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Install(ctx, filepath.Join(bundle, "demo"), fp, false, false, "t"); err != nil {
		t.Fatalf("指纹相符应过: %v", err)
	}
	// 期望值大小写不敏感（hex 大小写不该成为拒绝理由）。
	if _, err := svc.Upgrade(ctx, "demo", filepath.Join(bundle, "demo"), strings.ToUpper(fp), false, false, "t"); err != nil {
		t.Fatalf("指纹大小写不敏感: %v", err)
	}
}

// TestInstallRejectsMissingDeps 环境前提未满足 ⇒ 装之前即拒（批次四百四十二）。
//
// 缺陷形态：包声明 depends_on（技能 / MCP），但**装的时候不核**⇒ 装上去的是
// 「专家链断、工具不可用」的半残包，而用户要等到**运行期**才看得出来
// （控制台上包是「已安装」、专家在、但一调就缺工具）。
// ⇒ 装之前拦，并说清缺什么；确认要强装则走 allow_missing_deps（审计留痕）。
func TestInstallRejectsMissingDeps(t *testing.T) {
	svc, root, _ := pluginFixture(t)
	ctx := context.Background()

	// 判定面：报「技能 ghost-sop 不存在」。
	svc.SetDependencyChecker(func(deps *agents.PackDepends) []string {
		if deps == nil {
			return nil
		}
		var missing []string
		for _, ref := range deps.Skills {
			missing = append(missing, "技能 "+ref.Name+" 不存在（未安装或已下线）")
		}
		return missing
	})

	// 造一个声明 depends_on.skills=[ghost-sop] 的包。
	bundle := mkBundle(t, t.TempDir(), "demo")
	if err := os.WriteFile(filepath.Join(bundle, "demo", "pack.yaml"),
		[]byte("api_version: 1\nname: demo\nversion: 1.0.0\ndepends_on:\n  skills:\n    - ghost-sop\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 缺前提 ⇒ 拒，且**不得落盘**（原子性：失败不留半装状态）。
	_, err := svc.Install(ctx, filepath.Join(bundle, "demo"), "", false, false, "t")
	if err == nil {
		t.Fatal("依赖未满足应拒")
	}
	if !strings.Contains(err.Error(), "ghost-sop") {
		t.Fatalf("拒绝信息应说清缺什么: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "demo")); err == nil {
		t.Fatal("依赖未满足时不得激活包目录")
	}

	// 强装（allow_missing_deps）⇒ 放行。
	if _, err := svc.Install(ctx, filepath.Join(bundle, "demo"), "", true, false, "t"); err != nil {
		t.Fatalf("强装应放行: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "demo")); err != nil {
		t.Fatal("强装应激活包目录")
	}
}

// TestInstallAllowsWhenDepsSatisfied 前提满足 ⇒ 放行（不误伤）。
//
// 批598 B 起「前提满足」= 存在性检查（判定面 stub）**+** 依赖闭包（技能有在位提供包）
// ——夹具按新合同补提供包（experts/base 磁盘在位 provides ok-sop），保持判据真实形态。
func TestInstallAllowsWhenDepsSatisfied(t *testing.T) {
	svc, root, _ := pluginFixture(t)
	ctx := context.Background()
	svc.SetDependencyChecker(func(deps *agents.PackDepends) []string { return nil })
	// 提供包在位（闭包判定面：experts/ 磁盘目录）。
	baseDir := filepath.Join(root, "base")
	if err := os.MkdirAll(baseDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(baseDir, "pack.yaml"),
		[]byte("api_version: 1\nname: base\nversion: 1.0.0\nprovides:\n  skills:\n    - ok-sop\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	bundle := mkBundle(t, t.TempDir(), "demo")
	if err := os.WriteFile(filepath.Join(bundle, "demo", "pack.yaml"),
		[]byte("api_version: 1\nname: demo\nversion: 1.0.0\ndepends_on:\n  skills:\n    - ok-sop\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Install(ctx, filepath.Join(bundle, "demo"), "", false, false, "t"); err != nil {
		t.Fatalf("前提满足应放行: %v", err)
	}
}

// TestInstallWithoutCheckerPasses 未装配判定面 ⇒ 一律放行（加强面不堵死安装流）。
func TestInstallWithoutCheckerPasses(t *testing.T) {
	svc, _, _ := pluginFixture(t)
	ctx := context.Background()
	bundle := mkBundle(t, t.TempDir(), "demo")
	if err := os.WriteFile(filepath.Join(bundle, "demo", "pack.yaml"),
		[]byte("api_version: 1\nname: demo\nversion: 1.0.0\ndepends_on:\n  skills:\n    - ghost-sop\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Install(ctx, filepath.Join(bundle, "demo"), "", false, false, "t"); err != nil {
		t.Fatalf("未装配判定面不应拦（直构单测/极简部署）: %v", err)
	}
}
