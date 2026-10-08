package markettool

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// install 子命令纯函数面：包定位/元读/落盘（网络与 git 路径走实弹）。

func writeMiniPack(t *testing.T, dir, name string) string {
	t.Helper()
	packDir := filepath.Join(dir, name)
	if err := os.MkdirAll(packDir, 0o755); err != nil {
		t.Fatal(err)
	}
	packYAML := "api_version: 1\nname: " + name + "\nversion: 0.1.0\n"
	if err := os.WriteFile(filepath.Join(packDir, "pack.yaml"), []byte(packYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	return packDir
}

func TestFindPackDir(t *testing.T) {
	root := t.TempDir()
	// bianque-hub 布局：packs/<name>/pack.yaml。
	a := writeMiniPack(t, filepath.Join(root, "packs"), "alpha")
	b := writeMiniPack(t, filepath.Join(root, "packs"), "beta")

	if got, err := findPackDir(root, "alpha"); err != nil || got != a {
		t.Fatalf("显式包名应命中 packs/alpha，得到 %s (%v)", got, err)
	}
	if _, err := findPackDir(root, "ghost"); err == nil {
		t.Fatal("不存在的包应报错")
	}
	if _, err := findPackDir(root, ""); err == nil {
		t.Fatal("多包仓缺省应列名报错")
	}
	// 单包仓缺省自动选中。
	single := t.TempDir()
	c := writeMiniPack(t, single, "only-one")
	if got, err := findPackDir(single, ""); err != nil || got != c {
		t.Fatalf("单包仓缺省应命中，得到 %s (%v)", got, err)
	}
	_ = b
}

func TestReadPackMetaDefaults(t *testing.T) {
	dir := t.TempDir()
	packDir := writeMiniPack(t, dir, "demo")
	name, packVer, ver, err := readPackMeta(packDir)
	if err != nil || name != "demo" || ver != 1 || packVer != "0.1.0" {
		t.Fatalf("读元失败: %s/%s/%d/%v", name, packVer, ver, err)
	}
	// name 缺省取目录名。
	p2 := filepath.Join(dir, "noname")
	if err := os.MkdirAll(p2, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p2, "pack.yaml"), []byte("api_version: 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if name, _, _, err := readPackMeta(p2); err != nil || name != "noname" {
		t.Fatalf("name 缺省应取目录名: %s/%v", name, err)
	}
}

func TestDestInstall(t *testing.T) {
	src := t.TempDir()
	packDir := writeMiniPack(t, src, "demo")
	dest := t.TempDir()
	if err := destInstall(dest, packDir, "demo", "https://github.com/yi-nology/bianque-hub", false); err != nil {
		t.Fatal(err)
	}
	// provenance.json 缺省补写（来源标记）。
	if _, err := os.Stat(filepath.Join(dest, "demo", "provenance.json")); err != nil {
		t.Fatal("落盘模式应补 provenance.json")
	}
	// 重复落盘拒绝。
	if err := destInstall(dest, packDir, "demo", "", false); err == nil {
		t.Fatal("目标已存在应拒绝")
	}
}

// 批次一百：skills-lock computedHash 校验——一致过/篡改拒/无锁跳过（hub 常态）。
func TestVerifyLockAt(t *testing.T) {
	root := t.TempDir()
	packDir := writeMiniPack(t, root, "demo")
	skillDir := filepath.Join(packDir, "skills", "demo-skill")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("---\nname: demo\n---"), 0o644); err != nil {
		t.Fatal(err)
	}
	// 生成与锁同构的 entries（sha256 按 rel-to-bundle）
	sum := func(p string) string {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		h := sha256.Sum256(b)
		return hex.EncodeToString(h[:])
	}
	lock := map[string]any{
		"algorithm": "sha256",
		"files": map[string]any{
			"demo/pack.yaml":                  map[string]string{"sha256": sum(filepath.Join(root, "demo", "pack.yaml"))},
			"demo/skills/demo-skill/SKILL.md": map[string]string{"sha256": sum(filepath.Join(skillDir, "SKILL.md"))},
			"other/pack.yaml":                 map[string]string{"sha256": "not-this-pack"},
		},
	}
	blob, _ := json.Marshal(lock)
	if err := os.WriteFile(filepath.Join(root, "skills-lock.json"), blob, 0o644); err != nil {
		t.Fatal(err)
	}
	// 一致 → 通过（且只核本包范围：other/ 的坏哈希不炸）
	if err := verifyLockAt(root, packDir); err != nil {
		t.Fatalf("一致锁应通过: %v", err)
	}
	// 篡改包内文件 → 拒
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("tampered"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := verifyLockAt(root, packDir); err == nil || !strings.Contains(err.Error(), "skills-lock 漂移") {
		t.Fatalf("篡改应拒: %v", err)
	}
	// 锁指向文件缺失 → 拒
	if err := os.Remove(filepath.Join(skillDir, "SKILL.md")); err != nil {
		t.Fatal(err)
	}
	if err := verifyLockAt(root, packDir); err == nil || !strings.Contains(err.Error(), "缺失") {
		t.Fatalf("锁文件缺失应拒: %v", err)
	}
	// 无锁 → 跳过（hub 常态）
	root2 := t.TempDir()
	packDir2 := writeMiniPack(t, root2, "demo")
	if err := verifyLockAt(root2, packDir2); err != nil {
		t.Fatalf("无锁应跳过: %v", err)
	}
}

// 专家级安装（spec 2026-10-05-per-expert-install §4/§5）：--expert 须与包名
// 同用（位置参或 --pack）；整包在位预检拒绝；dest 模式端到端落盘为 <pack>.<expert> 独立插件。
func TestCmdInstallExpertRequiresPack(t *testing.T) {
	root := t.TempDir()
	writeExpertPack(t, filepath.Join(root, "packs"), "demo")
	err := cmdInstall([]string{"--url", root, "--expert", "e1", "--dest", t.TempDir()})
	if err == nil || !strings.Contains(err.Error(), "包名") {
		t.Fatalf("--expert 缺包名应报错: %v", err)
	}
	// 位置参补齐包名即成功（短形态）。
	dest := t.TempDir()
	if err := cmdInstall([]string{"demo", "--url", root, "--expert", "e1", "--dest", dest}); err != nil {
		t.Fatalf("--expert + 位置参包名应成功: %v", err)
	}
	if !fileExists(filepath.Join(dest, "demo.e1", "pack.yaml")) {
		t.Fatal("迷你包应落位 demo.e1")
	}
}

func TestCmdInstallExpertDest(t *testing.T) {
	root := t.TempDir()
	writeExpertPack(t, filepath.Join(root, "packs"), "demo")
	dest := t.TempDir()
	if err := cmdInstall([]string{"--url", root, "--pack", "demo", "--expert", "e1", "--dest", dest}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dest, "demo.e1", "pack.yaml")); err != nil {
		t.Fatal("应落盘 demo.e1 迷你包")
	}
	if _, err := os.Stat(filepath.Join(dest, "demo")); err == nil {
		t.Fatal("整包不得落盘")
	}
	// 重复落盘拒绝（destInstall 既有口径）。
	if err := cmdInstall([]string{"--url", root, "--pack", "demo", "--expert", "e1", "--dest", dest}); err == nil {
		t.Fatal("dest 重复落盘应拒绝")
	}
}

func TestCmdInstallExpertPrecheckDest(t *testing.T) {
	root := t.TempDir()
	writeExpertPack(t, filepath.Join(root, "packs"), "demo")
	dest := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dest, "demo"), 0o755); err != nil {
		t.Fatal(err)
	}
	err := cmdInstall([]string{"--url", root, "--pack", "demo", "--expert", "e1", "--dest", dest})
	if err == nil || !strings.Contains(err.Error(), "互斥") {
		t.Fatalf("整包在位应预检拒绝: %v", err)
	}
}

func TestCmdInstallExpertPrecheckAPI(t *testing.T) {
	root := t.TempDir()
	writeExpertPack(t, filepath.Join(root, "packs"), "demo")
	var precheckHit bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/plugins/admin") {
			precheckHit = true
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"code":0,"data":{"plugins":[{"name":"demo","source":"market"}]}}`)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	err := cmdInstall([]string{"--url", root, "--pack", "demo", "--expert", "e1", "--api", srv.URL})
	if err == nil || !strings.Contains(err.Error(), "互斥") {
		t.Fatalf("整包在位（API 登记面）应预检拒绝: %v", err)
	}
	if !precheckHit {
		t.Fatal("预检应探测登记面")
	}
}
