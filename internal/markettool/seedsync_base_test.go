// seed 覆盖基线（批次五百二十）：把「直接改 seed 会被同步冲掉」从一句提醒
// 变成可判事实。
//
// 要根治的形态有两层：
//
//	① 冲突与普通更新在计划里长得一样（都是一行 MOD）⇒ 人看不见自己的改动要没了；
//	② writeSkillsLock **在 dry-run 也重写锁**，于是「本地改过」的痕迹在你看计划的
//	   那一刻就被洗白（pack-lint 的判据是「当前内容 vs 锁」，锁一刷就对上）。
//
// ⇒ 新基线 .seed-base.json 只在 --apply 成功后写；dry-run 绝不碰它。
package markettool

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oekit/pkg/encoding"
)

func shaHex(s string) string { return encoding.Sha256Hex([]byte(s)) }

func writeBaseFixture(t *testing.T, seedRoot string, files map[string]string) {
	t.Helper()
	blob, err := json.MarshalIndent(seedBase{Algorithm: "sha256", Files: files}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(seedRoot, seedBaseName), blob, 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestPlanBaseUnmodifiedFollowsHub 未覆盖件跟随 hub 的新默认（这是「默认更新」语义）。
func TestPlanBaseUnmodifiedFollowsHub(t *testing.T) {
	hub, seed := t.TempDir(), t.TempDir()
	mkTree(t, hub, map[string]string{"pack.yaml": "hub-v2"})
	mkTree(t, seed, map[string]string{"pack.yaml": "hub-v1"})
	// 基线 == 当前 seed 内容 ⇒ 未改过。
	ops, _, _, conf, err := planDirSyncWithBase(hub, seed, map[string]string{"pack.yaml": shaHex("hub-v1")})
	if err != nil {
		t.Fatal(err)
	}
	if len(conf) != 0 {
		t.Fatalf("未覆盖件不该报冲突: %v", conf)
	}
	if len(ops) != 1 || ops[0].kind != "MOD" {
		t.Fatalf("未覆盖件应跟随 hub（MOD）, got %v", ops)
	}
}

// TestPlanBaseLocalEditHubChangedIsConflict 核心判据：本地改过 + hub 也变 ⇒ 冲突且不覆盖。
//
// 这条正是 AGENTS.md 记着的那个坑（「直接改 seed 会被冲掉」）：此前它静默发生。
func TestPlanBaseLocalEditHubChangedIsConflict(t *testing.T) {
	hub, seed := t.TempDir(), t.TempDir()
	mkTree(t, hub, map[string]string{"pack.yaml": "hub-v2"})
	mkTree(t, seed, map[string]string{"pack.yaml": "local-edit"})
	ops, _, _, conf, err := planDirSyncWithBase(hub, seed, map[string]string{"pack.yaml": shaHex("hub-v1")})
	if err != nil {
		t.Fatal(err)
	}
	if len(ops) != 0 {
		t.Fatalf("冲突项不得排入覆盖动作（本地改动会丢）, got %v", ops)
	}
	if len(conf) != 1 || conf[0].Rel != "pack.yaml" {
		t.Fatalf("应恰报 1 处冲突 pack.yaml, got %v", conf)
	}
}

// TestPlanBaseLocalEditHubUnchangedIsQuiet 本地改过但 hub 没变 ⇒ 静默（独立演进）。
//
// 少了这一条，任何本地改动都会在每次同步里被报一次冲突——冲突列表随即变成噪声，
// 没人再看，等于又回到「没有报警」。
func TestPlanBaseLocalEditHubUnchangedIsQuiet(t *testing.T) {
	hub, seed := t.TempDir(), t.TempDir()
	mkTree(t, hub, map[string]string{"pack.yaml": "hub-v1"})
	mkTree(t, seed, map[string]string{"pack.yaml": "local-edit"})
	ops, _, _, conf, err := planDirSyncWithBase(hub, seed, map[string]string{"pack.yaml": shaHex("hub-v1")})
	if err != nil {
		t.Fatal(err)
	}
	if len(ops) != 0 || len(conf) != 0 {
		t.Fatalf("hub 没变时本地改动应静默：ops=%v conf=%v", ops, conf)
	}
}

// TestPlanBaseQuietLocalEditIsReported 静默放行也要有账。
//
// 「静默」指的是**不报冲突**，不是**不留痕**。此前这条路什么都不打印，维护者看到的是
// 「seed 与 hub 一致」——而两份内容其实不同。把放行项交给调用方，输出才能说实话。
func TestPlanBaseQuietLocalEditIsReported(t *testing.T) {
	hub, seed := t.TempDir(), t.TempDir()
	mkTree(t, hub, map[string]string{"pack.yaml": "hub-v1"})
	mkTree(t, seed, map[string]string{"pack.yaml": "local-edit"})
	_, _, quiet, _, err := planDirSyncWithBase(hub, seed, map[string]string{"pack.yaml": shaHex("hub-v1")})
	if err != nil {
		t.Fatal(err)
	}
	if len(quiet) != 1 || quiet[0] != "pack.yaml" {
		t.Fatalf("静默放行的本地改动必须回报，got %v", quiet)
	}
}

// TestPlanBaseDeletedLocallyEditedIsConflict hub 删了但本地改过 ⇒ 冲突，不删。
func TestPlanBaseDeletedLocallyEditedIsConflict(t *testing.T) {
	hub, seed := t.TempDir(), t.TempDir()
	if err := os.MkdirAll(hub, 0o755); err != nil {
		t.Fatal(err)
	}
	mkTree(t, seed, map[string]string{"stale/agent.yaml": "local-edit"})
	ops, _, _, conf, err := planDirSyncWithBase(hub, seed, map[string]string{"stale/agent.yaml": shaHex("orig")})
	if err != nil {
		t.Fatal(err)
	}
	if len(ops) != 0 {
		t.Fatalf("本地改过的文件不得被删除, got %v", ops)
	}
	if len(conf) != 1 || conf[0].Rel != "stale/agent.yaml" {
		t.Fatalf("应报删除方向冲突, got %v", conf)
	}
}

// TestPlanBaseDeletedUnmodified 未改过 ⇒ 照旧 DEL（删除对齐不能因引入基线而失效）。
func TestPlanBaseDeletedUnmodified(t *testing.T) {
	hub, seed := t.TempDir(), t.TempDir()
	mkTree(t, seed, map[string]string{"stale/agent.yaml": "orig"})
	ops, _, _, conf, err := planDirSyncWithBase(hub, seed, map[string]string{"stale/agent.yaml": shaHex("orig")})
	if err != nil {
		t.Fatal(err)
	}
	if len(conf) != 0 {
		t.Fatalf("未改过不该冲突: %v", conf)
	}
	if len(ops) != 1 || ops[0].kind != "DEL" {
		t.Fatalf("未改过的多余件应 DEL, got %v", ops)
	}
}

// TestPlainPlanIgnoresBase 无基线（老仓 / 首跑）⇒ 行为与引入基线前逐字一致。
//
// 这条是向后兼容的证明：老仓第一次跑不能满屏冲突。
func TestPlainPlanIgnoresBase(t *testing.T) {
	hub, seed := t.TempDir(), t.TempDir()
	mkTree(t, hub, map[string]string{"pack.yaml": "hub-v2"})
	mkTree(t, seed, map[string]string{"pack.yaml": "who-knows", "stale.md": "x"})
	ops, _, err := planDirSync(hub, seed)
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]string{}
	for _, op := range ops {
		rel, _ := filepath.Rel(seed, op.dst)
		kinds[filepath.ToSlash(rel)] = op.kind
	}
	if kinds["pack.yaml"] != "MOD" || kinds["stale.md"] != "DEL" {
		t.Fatalf("无基线时应全对齐（旧行为）, got %v", kinds)
	}
}

// seedSyncRepo 造一个可跑 cmdSeedSync 的最小仓（seed 需 _shared 存在）。
func seedSyncRepo(t *testing.T) (hubRoot, repo string) {
	t.Helper()
	hubRoot = t.TempDir()
	repo = t.TempDir()
	mkTree(t, filepath.Join(hubRoot, "packs", "demo"), map[string]string{
		"pack.yaml": "api_version: 1\nname: demo\n",
	})
	mkTree(t, filepath.Join(repo, "internal", "agents", "seed", "_shared"), map[string]string{
		"agents.yaml": "x",
	})
	return hubRoot, repo
}

// TestSeedSyncDryRunNeverWritesBase dry-run 绝不写基线。
//
// 这是本批次最锋利的一条：skills-lock 就是被 dry-run 刷白的（它无条件重写），
// 若基线跟着刷，「本地改过」的痕迹同样会在看计划的那一刻消失。
func TestSeedSyncDryRunNeverWritesBase(t *testing.T) {
	hubRoot, repo := seedSyncRepo(t)
	seedRoot := filepath.Join(repo, "internal", "agents", "seed")
	if err := cmdSeedSync([]string{"-hub", hubRoot, "-repo", repo, "-packs", "demo"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(seedRoot, seedBaseName)); err == nil {
		t.Fatal("dry-run 不得写基线（否则本地改动的痕迹被洗白）")
	}
	if err := cmdSeedSync([]string{"-hub", hubRoot, "-repo", repo, "-packs", "demo", "-apply"}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(seedRoot, seedBaseName))
	if err != nil {
		t.Fatalf("apply 后应落基线: %v", err)
	}
	if !strings.Contains(string(raw), "demo/pack.yaml") {
		t.Fatalf("基线应含 demo/pack.yaml:\n%s", raw)
	}
}

// TestSeedSyncConflictEndToEnd 端到端：冲突保留本地，--force 才覆盖。
func TestSeedSyncConflictEndToEnd(t *testing.T) {
	hubRoot, repo := seedSyncRepo(t)
	seedRoot := filepath.Join(repo, "internal", "agents", "seed")
	pkgFile := filepath.Join(seedRoot, "demo", "pack.yaml")
	hubFile := filepath.Join(hubRoot, "packs", "demo", "pack.yaml")
	args := func(extra ...string) []string {
		return append([]string{"-hub", hubRoot, "-repo", repo, "-packs", "demo"}, extra...)
	}
	if err := cmdSeedSync(args("-apply")); err != nil {
		t.Fatal(err)
	}
	// 本地改一处、hub 也改一处 ⇒ 冲突。
	if err := os.WriteFile(pkgFile, []byte("local-edit\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hubFile, []byte("hub-v2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := cmdSeedSync(args("-apply")); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(pkgFile)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != "local-edit\n" {
		t.Fatalf("冲突时不得覆盖本地改动, got %q", raw)
	}
	// 再跑一次（仍不带 --force）：冲突必须**持续可见**。
	// 若基线在冲突后被错误刷新（例如按 hub 内容记了基线），第二次运行冲突就会消失——
	// 那等于报警只响一次，人一忙就永久错过。
	if err := cmdSeedSync(args("-apply")); err != nil {
		t.Fatal(err)
	}
	raw, err = os.ReadFile(pkgFile)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != "local-edit\n" {
		t.Fatalf("重复运行后本地改动仍必须保留, got %q", raw)
	}
	// --force 是唯一覆盖出口。
	if err := cmdSeedSync(args("-apply", "-force")); err != nil {
		t.Fatal(err)
	}
	raw, err = os.ReadFile(pkgFile)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != "hub-v2\n" {
		t.Fatalf("--force 后应按 hub 覆盖, got %q", raw)
	}
}

// TestSeedSyncQuietLocalEditIsVisible 端到端：静默放行必须说清楚，且不许谎称一致。
//
// 这条钉的是**装配处**：plan 层把放行项交给调用方不难，难的是没人把它印出来。
// 少了这条，整条链路断在装配点也无人察觉——本仓对这个失效形态有专名（声明了但没接执行体）。
func TestSeedSyncQuietLocalEditIsVisible(t *testing.T) {
	hubRoot, repo := seedSyncRepo(t)
	seedRoot := filepath.Join(repo, "internal", "agents", "seed")
	pkgFile := filepath.Join(seedRoot, "demo", "pack.yaml")
	args := func(extra ...string) []string {
		return append([]string{"-hub", hubRoot, "-repo", repo, "-packs", "demo"}, extra...)
	}
	if err := cmdSeedSync(args("-apply")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pkgFile, []byte("local-edit\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := captureStdout(t, func() error { return cmdSeedSync(args("-apply")) })
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "保留 demo/pack.yaml") {
		t.Fatalf("本地改动必须被明确回报为保留，got:\n%s", out)
	}
	if strings.Contains(out, "seed 与 hub 一致") {
		t.Fatalf("两份内容不同时不得声称一致，got:\n%s", out)
	}
	if raw, err := os.ReadFile(pkgFile); err != nil || string(raw) != "local-edit\n" {
		t.Fatalf("本地改动必须原样保留, got %q err=%v", raw, err)
	}
}

// TestReadSeedBaseCorruptTolerated 基线损坏 ⇒ 退化为无基线（不阻断同步）。
func TestReadSeedBaseCorruptTolerated(t *testing.T) {
	seed := t.TempDir()
	if err := os.WriteFile(filepath.Join(seed, seedBaseName), []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if b := readSeedBase(seed); b != nil {
		t.Fatalf("损坏的基线应返回 nil（走无基线路径）, got %v", b)
	}
}
