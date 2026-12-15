package inventory

// 专家/包创建落盘单测（批次四百六十三）。钉住三件事：
//  ① 内容同源校验：prompt_file 指向的文件必须真落盘（加载期 resolveAsset 找不到
//     ⇒ **整包加载失败**⇒平台起不来，所以宁可在创建时拒）。
//  ② reload 失败**回滚**：半残资产留在盘上 ⇒ 下次 reload 照样整包失败 ⇒ 平台持续
//     不可用。这条与 CreateSkill 的"已写入但重载失败"刻意不同。
//  ③ 目录冲突显式 409：绝不覆盖既有资产。

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	ekiterrors "github.com/oekit/pkg/errors"
)

const goodAgentYAML = `slug: specialists/redis-check
name: Redis 检查Agent
layer: expert
kind: llm
prompt_file: prompt.md
route_priority: P3
route_keywords:
- redis慢查询
`

const goodPackYAML = `api_version: 1
name: redis-toolkit
version: 0.1.0
description: Redis 运维工具包
`

// newAssetInv 轻装构造（db/bus=nil ⇒ 事件出口直接返回，不落库）。
func newAssetInv(t *testing.T, dir string, reload func() error) *InventorySvc {
	t.Helper()
	inv := NewInventorySvc(nil, nil, dir, nil, nil)
	if reload != nil {
		inv.SetReload(reload)
	}
	return inv
}

// seedPack 造一个既有领域包（有 pack.yaml 才允许挂专家）。
func seedPack(t *testing.T, dir, name string) {
	t.Helper()
	pdir := filepath.Join(dir, name)
	if err := os.MkdirAll(pdir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pdir, "pack.yaml"), []byte(goodPackYAML), 0o644); err != nil {
		t.Fatal(err)
	}
}

// 正常路径：agent.yaml + prompt.md 落盘，slug/path 返回，reload 被调用。
func TestCreateExpertWritesFiles(t *testing.T) {
	dir := t.TempDir()
	seedPack(t, dir, "redis-toolkit")
	reloads := 0
	inv := newAssetInv(t, dir, func() error { reloads++; return nil })

	slug, path, err := inv.CreateExpert("redis-toolkit", "redis-check", goodAgentYAML, "你是 Redis 检查Agent。", "tester")
	if err != nil {
		t.Fatal(err)
	}
	if slug != "specialists/redis-check" {
		t.Fatalf("slug 应取 agent.yaml 声明值: %q", slug)
	}
	if path != "redis-toolkit/redis-check/agent.yaml" {
		t.Fatalf("path 形态不符: %q", path)
	}
	if reloads != 1 {
		t.Fatalf("落盘后应触发一次 reload: %d", reloads)
	}
	for _, f := range []string{"agent.yaml", "prompt.md"} {
		if _, err := os.Stat(filepath.Join(dir, "redis-toolkit", "redis-check", f)); err != nil {
			t.Fatalf("应落盘 %s: %v", f, err)
		}
	}
}

// 平台级 _shared 专家：落盘到 experts/_shared/<dir>/（加载器按平台级专家目录装载）。
func TestCreateExpertSharedPackWritesUnderShared(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "_shared"), 0o755); err != nil {
		t.Fatal(err)
	}
	inv := newAssetInv(t, dir, func() error { return nil })
	_, path, err := inv.CreateExpert("_shared", "redis-check", goodAgentYAML, "你是 Redis 检查Agent。", "tester")
	if err != nil {
		t.Fatal(err)
	}
	if path != "_shared/redis-check/agent.yaml" {
		t.Fatalf("平台级专家 path 形态不符: %q", path)
	}
	for _, f := range []string{"agent.yaml", "prompt.md"} {
		if _, err := os.Stat(filepath.Join(dir, "_shared", "redis-check", f)); err != nil {
			t.Fatalf("应落盘 _shared/redis-check/%s: %v", f, err)
		}
	}
}

// reload 失败 ⇒ 回滚（目录被删干净），平台留在可用态。
func TestCreateExpertReloadFailureRollsBack(t *testing.T) {
	dir := t.TempDir()
	seedPack(t, dir, "redis-toolkit")
	inv := newAssetInv(t, dir, func() error { return errors.New("装载失败：路由关键词跨包重复") })

	if _, _, err := inv.CreateExpert("redis-toolkit", "redis-check", goodAgentYAML, "正文", "tester"); err == nil {
		t.Fatal("reload 失败应报错（半残专家留在盘上=平台起不来）")
	}
	if _, err := os.Stat(filepath.Join(dir, "redis-toolkit", "redis-check")); !os.IsNotExist(err) {
		t.Fatalf("reload 失败应回滚目录（现存=%v）", err)
	}
}

// 目录冲突 ⇒ 409，且不覆盖既有内容。
func TestCreateExpertDirectoryConflict(t *testing.T) {
	dir := t.TempDir()
	seedPack(t, dir, "redis-toolkit")
	inv := newAssetInv(t, dir, nil)
	if err := os.MkdirAll(filepath.Join(dir, "redis-toolkit", "redis-check"), 0o755); err != nil {
		t.Fatal(err)
	}
	_, _, err := inv.CreateExpert("redis-toolkit", "redis-check", goodAgentYAML, "正文", "tester")
	var be *ekiterrors.BizError
	if !errors.As(err, &be) || be.HTTPCode != 409 {
		t.Fatalf("目录冲突应为 409 BizError: %T %v", err, err)
	}
}

// prompt_file 指向别的文件 ⇒ 400（只落 prompt.md；指向不存在文件=加载期整包失败）。
func TestCreateExpertRejectsForeignPromptFile(t *testing.T) {
	dir := t.TempDir()
	seedPack(t, dir, "redis-toolkit")
	inv := newAssetInv(t, dir, nil)
	bad := strings.Replace(goodAgentYAML, "prompt_file: prompt.md", "prompt_file: other.md", 1)
	_, _, err := inv.CreateExpert("redis-toolkit", "redis-check", bad, "正文", "tester")
	var be *ekiterrors.BizError
	if !errors.As(err, &be) || be.HTTPCode != 400 {
		t.Fatalf("prompt_file 指向未落盘文件应为 400: %T %v", err, err)
	}
	if _, statErr := os.Stat(filepath.Join(dir, "redis-toolkit", "redis-check")); !os.IsNotExist(statErr) {
		t.Fatalf("校验失败不应留下目录（现存=%v）", statErr)
	}
}

// 归属包不存在 ⇒ 404（专家无处可挂）。
func TestCreateExpertUnknownPack(t *testing.T) {
	dir := t.TempDir()
	inv := newAssetInv(t, dir, nil)
	_, _, err := inv.CreateExpert("ghost-pack", "redis-check", goodAgentYAML, "正文", "tester")
	var be *ekiterrors.BizError
	if !errors.As(err, &be) || be.HTTPCode != 404 {
		t.Fatalf("包不存在应为 404: %T %v", err, err)
	}
}

// route_group 非法 ⇒ 400（加载期是整包加载失败⇒平台起不来；落盘前拦下并说清合法值）。
func TestCreateExpertRejectsInvalidRouteGroup(t *testing.T) {
	dir := t.TempDir()
	seedPack(t, dir, "redis-toolkit")
	// 造平台合法分组清单（读 <expertsDir>/_shared/agents.yaml）
	if err := os.MkdirAll(filepath.Join(dir, "_shared"), 0o755); err != nil {
		t.Fatal(err)
	}
	groups := "api_version: 1\nroute_groups:\n- storage\n- network\n"
	if err := os.WriteFile(filepath.Join(dir, "_shared", "agents.yaml"), []byte(groups), 0o644); err != nil {
		t.Fatal(err)
	}
	inv := newAssetInv(t, dir, nil)
	bad := strings.Replace(goodAgentYAML, "route_keywords:", "route_group: redis\nroute_keywords:", 1)
	_, _, err := inv.CreateExpert("redis-toolkit", "redis-check", bad, "正文", "tester")
	var be *ekiterrors.BizError
	if !errors.As(err, &be) || be.HTTPCode != 400 {
		t.Fatalf("非法 route_group 应为 400: %T %v", err, err)
	}
	if !strings.Contains(err.Error(), "storage") {
		t.Fatalf("报错应列出合法值（用户要能自查）: %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(dir, "redis-toolkit", "redis-check")); !os.IsNotExist(statErr) {
		t.Fatalf("校验失败不应留下目录（现存=%v）", statErr)
	}
}

// 包创建：pack.yaml + CHANGELOG.md 落盘，name 以入参为准（目录名=包名）。
func TestCreatePackWritesManifest(t *testing.T) {
	dir := t.TempDir()
	reloads := 0
	inv := newAssetInv(t, dir, func() error { reloads++; return nil })

	path, err := inv.CreatePack("redis-toolkit", goodPackYAML, "tester")
	if err != nil {
		t.Fatal(err)
	}
	if path != "redis-toolkit/pack.yaml" {
		t.Fatalf("path 形态不符: %q", path)
	}
	if reloads != 1 {
		t.Fatalf("落盘后应触发一次 reload: %d", reloads)
	}
	for _, f := range []string{"pack.yaml", "CHANGELOG.md"} {
		if _, err := os.Stat(filepath.Join(dir, "redis-toolkit", f)); err != nil {
			t.Fatalf("应落盘 %s: %v", f, err)
		}
	}
	raw, err := os.ReadFile(filepath.Join(dir, "redis-toolkit", "pack.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "name: redis-toolkit") {
		t.Fatalf("manifest 应含包名: %s", raw)
	}
	// changelog 字段必须有值（指向的文件要真存在——展示字段指向缺失文件=空引用）。
	if !strings.Contains(string(raw), "changelog: CHANGELOG.md") {
		t.Fatalf("manifest 应声明 changelog: %s", raw)
	}
}

// 包创建：内容里的 name 与目录名不一致时以入参为准（名册展示与加载要对得上号）。
func TestCreatePackNameFromParam(t *testing.T) {
	dir := t.TempDir()
	inv := newAssetInv(t, dir, nil)
	mismatch := strings.Replace(goodPackYAML, "name: redis-toolkit", "name: other-name", 1)
	if _, err := inv.CreatePack("redis-toolkit", mismatch, "tester"); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "redis-toolkit", "pack.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "other-name") {
		t.Fatalf("包名应以入参为准（目录名=包名）: %s", raw)
	}
}

// 包创建：reload 失败 ⇒ 回滚。
func TestCreatePackReloadFailureRollsBack(t *testing.T) {
	dir := t.TempDir()
	inv := newAssetInv(t, dir, func() error { return errors.New("装载失败") })
	if _, err := inv.CreatePack("redis-toolkit", goodPackYAML, "tester"); err == nil {
		t.Fatal("reload 失败应报错")
	}
	if _, err := os.Stat(filepath.Join(dir, "redis-toolkit")); !os.IsNotExist(err) {
		t.Fatalf("reload 失败应回滚包目录（现存=%v）", err)
	}
}

// 包创建：目录冲突 ⇒ 409。
func TestCreatePackDirectoryConflict(t *testing.T) {
	dir := t.TempDir()
	inv := newAssetInv(t, dir, nil)
	if err := os.MkdirAll(filepath.Join(dir, "redis-toolkit"), 0o755); err != nil {
		t.Fatal(err)
	}
	_, err := inv.CreatePack("redis-toolkit", goodPackYAML, "tester")
	var be *ekiterrors.BizError
	if !errors.As(err, &be) || be.HTTPCode != 409 {
		t.Fatalf("目录冲突应为 409: %T %v", err, err)
	}
}
