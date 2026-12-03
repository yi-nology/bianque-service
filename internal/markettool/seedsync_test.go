package markettool

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// seed-sync 纯函数面：目录对齐计划（ADD/MOD/DEL）与 provenance 剥离。

func mkTree(t *testing.T, base string, files map[string]string) {
	t.Helper()
	for rel, content := range files {
		p := filepath.Join(base, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPlanDirSync(t *testing.T) {
	hub := t.TempDir()
	seed := t.TempDir()
	mkTree(t, hub, map[string]string{
		"pack.yaml":           "v2",
		"provenance.json":     `{"base_url":"x"}`, // 必须剥离
		"pod/agent.yaml":      "a",
		"skills/new/SKILL.md": "n", // seed 没有 → ADD
	})
	mkTree(t, seed, map[string]string{
		"pack.yaml":        "v1", // 内容异 → MOD
		"pod/agent.yaml":   "a",  // 相同 → KEEP（不在计划）
		"stale/agent.yaml": "s",  // hub 没有 → DEL
		"provenance.json":  "{}", // seed 侧残留（strip 集）→ DEL 对齐
	})

	ops, _, err := planDirSync(hub, seed)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, op := range ops {
		rel, err := filepath.Rel(seed, op.dst)
		if err != nil {
			t.Fatal(err)
		}
		got[filepath.ToSlash(rel)] = op.kind
	}
	expect := map[string]string{
		"pack.yaml":           "MOD",
		"skills/new/SKILL.md": "ADD",
		"stale/agent.yaml":    "DEL",
		"provenance.json":     "DEL",
	}
	for key, want := range expect {
		if got[key] != want {
			t.Fatalf("计划项 %s 应 %s：%v", key, want, got)
		}
	}
	if len(ops) != len(expect) {
		t.Fatalf("计划应恰 %d 项（相同文件不入计划），得到 %d：%v", len(expect), len(ops), ops)
	}

	// apply 后两侧对齐（除 provenance 只在 hub）。
	if err := applySync(ops); err != nil {
		t.Fatal(err)
	}
	after, _, err := planDirSync(hub, seed)
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != 0 {
		t.Fatalf("apply 后应收敛为零操作，残留：%v", after)
	}
	if _, err := os.Stat(filepath.Join(seed, "provenance.json")); err == nil {
		t.Fatal("provenance.json 不得进 seed")
	}
	if _, err := os.Stat(filepath.Join(seed, "skills", "new", "SKILL.md")); err != nil {
		t.Fatal("ADD 未生效")
	}
	if _, err := os.Stat(filepath.Join(seed, "stale")); err == nil {
		t.Fatal("DEL 未生效")
	}
}

func TestCmdSeedSyncDryRunNoTouch(t *testing.T) {
	hubRoot := t.TempDir()
	repo := t.TempDir()
	mkTree(t, filepath.Join(hubRoot, "packs", "demo"), map[string]string{
		"pack.yaml": "api_version: 1\nname: demo\n",
	})
	mkTree(t, filepath.Join(repo, "internal", "agents", "seed", "_shared"), map[string]string{
		"agents.yaml": "x",
	})
	if err := cmdSeedSync([]string{"-hub", hubRoot, "-repo", repo, "-packs", "demo"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(repo, "internal", "agents", "seed", "demo")); err == nil {
		t.Fatal("dry-run 不得写 seed")
	}
	// apply 后落位。
	if err := cmdSeedSync([]string{"-hub", hubRoot, "-repo", repo, "-packs", "demo", "-apply"}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(repo, "internal", "agents", "seed", "demo", "pack.yaml"))
	if err != nil || !strings.Contains(string(raw), "name: demo") {
		t.Fatalf("apply 后 seed 缺包内容: %v", err)
	}
	// 批次一百二十七回归：apply 后锁必须钉住新包条目（首刷在 apply 前，ADD 项不在盘上）。
	lockRaw, err := os.ReadFile(filepath.Join(repo, "internal", "agents", "seed", "skills-lock.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(lockRaw), "demo/pack.yaml") {
		t.Fatalf("apply 后 skills-lock 应含新包条目 demo/pack.yaml:\n%s", lockRaw)
	}
	// 保留名拒绝。
	if err := cmdSeedSync([]string{"-hub", hubRoot, "-repo", repo, "-packs", "_shared"}); err == nil {
		t.Fatal("保留名应拒绝")
	}
}

// TestSeedSync链声明不降级：仓内 chain.yaml 已是 v3（按本仓纪律升级过），
// hub 侧仍是 v2（那边由装载期自动迁移兜住）⇒ 同步**不得**把它降回 v2。
func TestSeedSync链声明不降级(t *testing.T) {
	hub := t.TempDir()
	seed := t.TempDir()
	// hub 侧：v2 树模型（无 version 字段 ⇒ version=0）。
	if err := os.WriteFile(filepath.Join(hub, "chain.yaml"), []byte("slug: workflow/x\nsteps:\n  - agent: a\n"), 0o644); err != nil {
		t.Fatalf("写 hub chain.yaml 失败：%v", err)
	}
	// 仓内侧：v3 图模型。
	if err := os.WriteFile(filepath.Join(seed, "chain.yaml"), []byte("slug: workflow/x\nversion: 3\nnodes: []\n"), 0o644); err != nil {
		t.Fatalf("写仓内 chain.yaml 失败：%v", err)
	}
	ops, skipped, err := planDirSync(hub, seed)
	if err != nil {
		t.Fatalf("规划失败：%v", err)
	}
	for _, op := range ops {
		if filepath.Base(op.dst) == "chain.yaml" {
			t.Fatal("链声明被排入同步动作（会降级 v3→v2，破 chain-spec-v3 纪律）")
		}
	}
	found := false
	for _, rel := range skipped {
		if rel == "chain.yaml" {
			found = true
		}
	}
	if !found {
		t.Fatalf("chain.yaml 应被显式跳过（要在计划里显形，不能静默）：skipped=%v", skipped)
	}
}

// TestChainSpecWouldDowngrade 判据本体：纯版本比较（目标版本更高 ⇒ 会降级）。
func TestChainSpecWouldDowngrade(t *testing.T) {
	dir := t.TempDir()
	v2 := filepath.Join(dir, "v2.yaml")
	v3 := filepath.Join(dir, "v3.yaml")
	if err := os.WriteFile(v2, []byte("slug: x\nsteps: []\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(v3, []byte("slug: x\nversion: 3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// 语义：同步会把 dst（仓内）**覆盖成** src（hub 侧）⇒ src 版本更低才是降级。
	if !chainSpecWouldDowngrade(v2, v3) {
		t.Fatal("src=v2 覆盖 dst=v3 是降级（应判 true）")
	}
	if chainSpecWouldDowngrade(v3, v2) {
		t.Fatal("src=v3 覆盖 dst=v2 是升级（应判 false）")
	}
	if chainSpecWouldDowngrade(v2, v2) {
		t.Fatal("同版本不是降级")
	}
}
