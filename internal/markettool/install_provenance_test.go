// 装包「不写源目录」判据（批次四百五十五）。
//
// ⭐ 根因：旧实现直接对 packDir（= **源包目录**）写 provenance.json ⇒
// `--url <本地目录>` 时把用户的源仓改了（base_url 变本地路径、resolved_ref/commit
// 被改写）——hub 侧 2026-10-28 记录在案，那边只能「剔除回滚」，markettool 侧待修。
//
// 判据钉的不变量：**落账只发生在副本上，源目录逐字节不变**。
package markettool

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeSourcePack 造一个最小源包目录（pack.yaml + 专家 + provenance.json）。
func writeSourcePack(t *testing.T) (dir string, provPath string) {
	t.Helper()
	dir = t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "demo-expert"), 0o755); err != nil {
		t.Fatalf("建目录失败：%v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "pack.yaml"), []byte("api_version: 1\nname: demo\nversion: 1.0.0\n"), 0o644); err != nil {
		t.Fatalf("写 pack.yaml 失败：%v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "demo-expert", "agent.yaml"), []byte("slug: demo/expert\nname: demo\n"), 0o644); err != nil {
		t.Fatalf("写 agent.yaml 失败：%v", err)
	}
	provPath = filepath.Join(dir, "provenance.json")
	if err := os.WriteFile(provPath, []byte(`{"base_url":"https://example.com/origin","pack":"demo","generated_at":"2026-01-01"}`), 0o644); err != nil {
		t.Fatalf("写 provenance 失败：%v", err)
	}
	return dir, provPath
}

func TestStagePackCopy落账只落在副本上(t *testing.T) {
	src, provPath := writeSourcePack(t)
	before, err := os.ReadFile(provPath)
	if err != nil {
		t.Fatalf("读源 provenance 失败：%v", err)
	}

	staged, cleanup, err := stagePackCopy(src)
	if err != nil {
		t.Fatalf("复制副本失败：%v", err)
	}
	defer cleanup()

	// 在副本上落账（装包流程的实际动作）。
	if err := enrichProvenance(staged, "https://example.com/new", "main", "abc123", "demo", "1.0.0"); err != nil {
		t.Fatalf("副本落账失败：%v", err)
	}

	// 副本上有完整落账。
	got, err := os.ReadFile(filepath.Join(staged, "provenance.json"))
	if err != nil {
		t.Fatalf("读副本 provenance 失败：%v", err)
	}
	for _, want := range []string{"https://example.com/new", "resolved_ref", "resolved_commit", "pack_version"} {
		if !strings.Contains(string(got), want) {
			t.Fatalf("副本 provenance 缺 %q：%s", want, got)
		}
	}

	// ⭐ 源目录逐字节不变。
	after, err := os.ReadFile(provPath)
	if err != nil {
		t.Fatalf("读源 provenance 失败：%v", err)
	}
	if string(before) != string(after) {
		t.Fatalf("源目录被改写了（装包不得改源）：\n装前 %s\n装后 %s", before, after)
	}
}

func TestStagePackCopy副本含源全部文件(t *testing.T) {
	src, _ := writeSourcePack(t)
	staged, cleanup, err := stagePackCopy(src)
	if err != nil {
		t.Fatalf("复制失败：%v", err)
	}
	defer cleanup()
	for _, rel := range []string{"pack.yaml", "provenance.json", filepath.Join("demo-expert", "agent.yaml")} {
		if _, err := os.Stat(filepath.Join(staged, rel)); err != nil {
			t.Fatalf("副本缺 %s：%v", rel, err)
		}
	}
	// 副本与源不在同一目录（否则落账又会写回源）。
	if filepath.Dir(staged) == filepath.Dir(src) {
		t.Fatalf("副本与源同目录：%s", staged)
	}
}

func TestCloneErrorHint含请求URL与改写规则(t *testing.T) {
	// 本机若配了 insteadOf ⇒ 提示里必须列出规则与请求的 URL；
	// 没配 ⇒ 空串（不添噪音）。两种形态都要「不 panic」。
	hint := cloneErrorHint("https://github.com/yi-nology/bianque-hub")
	if hint != "" {
		if !strings.Contains(hint, "https://github.com/yi-nology/bianque-hub") {
			t.Fatalf("提示里应含请求的 URL：%s", hint)
		}
		if !strings.Contains(hint, "insteadOf") {
			t.Fatalf("提示里应点明改写规则：%s", hint)
		}
	}
}
