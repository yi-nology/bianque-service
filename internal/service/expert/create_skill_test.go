// CreateSkill 服务测试：新建技能文件落盘 + 校验拒绝面（未知 pack/非法 slug/frontmatter
// 非法/重复创建 409）。快照未注入（Load()==nil）时创建照常成功——重名预检可跳过，
// 唯一性由目标目录存在性检查兜底（与 SetSkillContent 的 nil 容忍同哲学）。
package expert

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/service/inventory"
)

const draftSkillMD = `---
name: test-distilled
description: 测试提炼技能
mode: on_demand
version: 0.1.0
maturity: experimental
---

步骤正文
`

func newInvForCreate(t *testing.T) (*inventory.InventorySvc, string) {
	t.Helper()
	dir := t.TempDir()
	// 最小 pack 骨架：os-basics/pack.yaml + _shared/（agents 无现成测试 helper，手写）
	if err := os.MkdirAll(filepath.Join(dir, "os-basics"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "os-basics", "pack.yaml"),
		[]byte("api_version: 1\nname: os-basics\nversion: 1.0.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "_shared"), 0o755); err != nil {
		t.Fatal(err)
	}
	return inventory.NewInventorySvc(&agents.SnapshotStore{}, nil, dir, nil, nil), dir
}

func TestCreateSkillHappyPath(t *testing.T) {
	inv, dir := newInvForCreate(t)
	path, err := inv.CreateSkill("os-basics", "test-distilled", "测试提炼技能", draftSkillMD, "tester")
	if err != nil {
		t.Fatalf("创建失败: %v", err)
	}
	if !strings.HasSuffix(path, "os-basics/skills/test-distilled/SKILL.md") {
		t.Fatalf("路径不符: %s", path)
	}
	if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(path))); err != nil {
		t.Fatalf("文件未落盘: %v", err)
	}
}

func TestCreateSkillRejects(t *testing.T) {
	inv, _ := newInvForCreate(t)
	if _, err := inv.CreateSkill("no-such-pack", "a-b-c", "d", draftSkillMD, "t"); err == nil {
		t.Fatal("未知 pack 应报错")
	}
	if _, err := inv.CreateSkill("os-basics", "Bad_Name", "d", draftSkillMD, "t"); err == nil {
		t.Fatal("非法 slug 应报错")
	}
	// pack 格式校验（安全防线）：路径遍历片段与路径分隔符在 Join 前即被 400 拦下
	if _, err := inv.CreateSkill("../evil", "a-b-c", "d", draftSkillMD, "t"); err == nil {
		t.Fatal("路径遍历 pack 应报错")
	}
	if _, err := inv.CreateSkill("a/b", "a-b-c", "d", draftSkillMD, "t"); err == nil {
		t.Fatal("含路径分隔符 pack 应报错")
	}
	if _, err := inv.CreateSkill("os-basics", "a-b-c", "d", "没有 frontmatter", "t"); err == nil {
		t.Fatal("frontmatter 非法应报错")
	}
	if _, err := inv.CreateSkill("os-basics", "test-distilled", "d", draftSkillMD, "t"); err != nil {
		t.Fatalf("首次创建应成功: %v", err)
	}
	if _, err := inv.CreateSkill("os-basics", "test-distilled", "d", draftSkillMD, "t"); err == nil {
		t.Fatal("重复创建应报 409 冲突")
	}
}

// TestCreateSkillDescriptionRewrite description 参数生效：非空时重写 frontmatter 的
// description 行（值含冒号/中文原样写入，正文不动）；为空时 content 逐字节原样落盘。
func TestCreateSkillDescriptionRewrite(t *testing.T) {
	inv, dir := newInvForCreate(t)
	path, err := inv.CreateSkill("os-basics", "desc-rewritten", "自定义描述：含冒号", draftSkillMD, "tester")
	if err != nil {
		t.Fatalf("创建失败: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(path)))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "description: 自定义描述：含冒号") {
		t.Fatalf("frontmatter 未写入新 description:\n%s", raw)
	}
	if !strings.HasSuffix(string(raw), "步骤正文\n") {
		t.Fatalf("正文被改动:\n%s", raw)
	}

	// description 为空：不重写，content 原样
	path2, err := inv.CreateSkill("os-basics", "desc-untouched", "", draftSkillMD, "tester")
	if err != nil {
		t.Fatalf("空 description 创建失败: %v", err)
	}
	raw2, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(path2)))
	if err != nil {
		t.Fatal(err)
	}
	if string(raw2) != draftSkillMD {
		t.Fatalf("空 description 应原样落盘, got:\n%s", raw2)
	}
}

// TestRewriteFrontmatterDescriptionInsert 块内缺 description 行时插到 name: 行后；
// frontmatter 形态非法（无开栏）报错。
func TestRewriteFrontmatterDescriptionInsert(t *testing.T) {
	in := "---\nname: abc\nmode: on_demand\n---\n\nbody"
	out, err := inventory.RewriteFrontmatterDescription(in, "新描述")
	if err != nil {
		t.Fatal(err)
	}
	want := "---\nname: abc\ndescription: 新描述\nmode: on_demand\n---\n\nbody"
	if out != want {
		t.Fatalf("got:\n%s\nwant:\n%s", out, want)
	}
	if _, err := inventory.RewriteFrontmatterDescription("没有 frontmatter", "d"); err == nil {
		t.Fatal("frontmatter 缺失应报错")
	}
}

// TestCreateSkillDescriptionNewlineFold description 含换行时折叠为单行（防 frontmatter
// 键注入：换行原样写入会伪造额外键行，如 "mode: static"）。重写函数层面断言注入串
// （"\nmode: static"）折叠后不产生新 mode: 键；CreateSkill 层面断言 YAML 安全的多行
// 描述单行落盘、描述值中无换行（含 ": " 的注入串由写盘前 YAML 复检 400 拒绝，另案）。
func TestCreateSkillDescriptionNewlineFold(t *testing.T) {
	// 注入串：折叠为单行后不再产生新的 mode: 键行
	in := "---\nname: abc\ndescription: 旧描述\nmode: on_demand\n---\n\nbody"
	out, err := inventory.RewriteFrontmatterDescription(in, "第一行\nmode: static 第二行")
	if err != nil {
		t.Fatal(err)
	}
	modeCount := 0
	for _, ln := range strings.Split(out, "\n") {
		if strings.HasPrefix(ln, "mode:") {
			modeCount++
		}
	}
	if modeCount != 1 {
		t.Fatalf("换行折叠后应恰 1 个 mode: 键, got %d:\n%s", modeCount, out)
	}
	if !strings.Contains(out, "description: 第一行 mode: static 第二行\n") {
		t.Fatalf("description 未折叠为单行值:\n%s", out)
	}

	// 落盘：多行描述折叠为单行写入，mode: 键行数不变
	inv, dir := newInvForCreate(t)
	path, err := inv.CreateSkill("os-basics", "desc-folded", "第一行\n第二行", draftSkillMD, "tester")
	if err != nil {
		t.Fatalf("创建失败: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(path)))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "description: 第一行 第二行\n") {
		t.Fatalf("落盘 description 未折叠为单行:\n%s", raw)
	}
	modeCount = 0
	for _, ln := range strings.Split(string(raw), "\n") {
		if strings.HasPrefix(ln, "mode:") {
			modeCount++
		}
	}
	if modeCount != 1 {
		t.Fatalf("frontmatter 应恰 1 个 mode: 键, got %d:\n%s", modeCount, raw)
	}
}
