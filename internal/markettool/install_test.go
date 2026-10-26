package markettool

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	neturl "net/url"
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

// TestAPIInstallConsentWire 装包闸透传 wire 钉测（批次四百五十二，对齐四四二/四四四）：
// ①JSON 路径通道恒传 expected_fingerprint（=客户端现算 pack.yaml sha256）与两个
// 同意旗标（缺省零值恒在——服务端零值同义，不因缺省省字段）；②旗标显式时透传 true；
// ③multipart 按值通道走同名 query 参数（false 不传=服务端 c.Query 判 "true" 同义）；
// ④服务端拒装文案里的 API 字段名在 CLI 错误里翻译成 --allow-* 旗标名。
func TestAPIInstallConsentWire(t *testing.T) {
	packDir := writeMiniPack(t, t.TempDir(), "demo")
	wantFP := sha256.Sum256([]byte("api_version: 1\nname: demo\nversion: 0.1.0\n"))
	wantFPHex := hex.EncodeToString(wantFP[:])

	newSrv := func(t *testing.T, onInstall func(r *http.Request)) *httptest.Server {
		t.Helper()
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/api/v1/plugins/admin": // 登记面空 ⇒ 走 install 分支
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprintf(w, `{"code":0,"data":{"plugins":[]}}`)
			case "/api/v1/plugins/install":
				onInstall(r)
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprintf(w, `{"code":0,"data":{}}`)
			default:
				t.Errorf("未预期的请求路径 %s", r.URL.Path)
				http.NotFound(w, r)
			}
		}))
	}

	// ① 缺省旗标：fingerprint 现算 + 两布尔恒在场（零值）
	var jreq struct {
		Path        string `json:"path"`
		FP          string `json:"expected_fingerprint"`
		Deps        bool   `json:"allow_missing_deps"`
		Destructive bool   `json:"allow_destructive_tools"`
	}
	srv := newSrv(t, func(r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(raw, &jreq); err != nil {
			t.Errorf("JSON 请求体解析: %v", err)
		}
	})
	if err := apiInstall(srv.URL, "tok", "", "", packDir, "demo", false, consentOpts{}); err != nil {
		t.Fatalf("缺省安装应成功: %v", err)
	}
	srv.Close()
	if jreq.FP != wantFPHex {
		t.Fatalf("expected_fingerprint 应为客户端现算 sha256：%q ≠ %q", jreq.FP, wantFPHex)
	}
	if jreq.Deps || jreq.Destructive {
		t.Fatalf("缺省旗标应零值：deps=%v destructive=%v", jreq.Deps, jreq.Destructive)
	}
	if !strings.HasSuffix(jreq.Path, "demo") || jreq.Path == "demo" {
		t.Fatalf("path 应为解析后的绝对路径: %q", jreq.Path)
	}

	// ② 显式旗标透传 true
	srv = newSrv(t, func(r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(raw, &jreq); err != nil {
			t.Errorf("JSON 请求体解析: %v", err)
		}
	})
	if err := apiInstall(srv.URL, "tok", "", "", packDir, "demo", false,
		consentOpts{allowMissingDeps: true, allowDestructiveTools: true}); err != nil {
		t.Fatalf("旗标安装应成功: %v", err)
	}
	srv.Close()
	if !jreq.Deps || !jreq.Destructive {
		t.Fatalf("显式旗标应透传 true：deps=%v destructive=%v", jreq.Deps, jreq.Destructive)
	}

	// ③ multipart 按值通道：同名 query 参数（false 不传）
	var gotQ neturl.Values
	srv = newSrv(t, func(r *http.Request) { gotQ = r.URL.Query() })
	if err := apiInstall(srv.URL, "tok", "", "", packDir, "demo", true,
		consentOpts{allowDestructiveTools: true}); err != nil {
		t.Fatalf("按值安装应成功: %v", err)
	}
	srv.Close()
	if got := gotQ.Get("expected_fingerprint"); got != wantFPHex {
		t.Fatalf("query expected_fingerprint 应恒传：%q ≠ %q", got, wantFPHex)
	}
	if got := gotQ.Get("allow_destructive_tools"); got != "true" {
		t.Fatalf("query allow_destructive_tools 应为 true：%q", got)
	}
	if _, hit := gotQ["allow_missing_deps"]; hit {
		t.Fatalf("false 旗标不应传 query（服务端判 == \"true\"，零值同义）：%v", gotQ)
	}

	// ④ 拒装文案的旗标名翻译
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/plugins/admin" {
			fmt.Fprintf(w, `{"code":0,"data":{"plugins":[]}}`)
			return
		}
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprintf(w, `{"message":"包 demo 带入变更面（破坏性）工具授权：browser-ops/browser_eval（确认要安装请带 allow_destructive_tools）"}`)
	}))
	defer srv.Close()
	err := apiInstall(srv.URL, "tok", "", "", packDir, "demo", false, consentOpts{})
	if err == nil || !strings.Contains(err.Error(), "allow_destructive_tools") ||
		!strings.Contains(err.Error(), "--allow-destructive-tools") {
		t.Fatalf("拒装错误应保留服务端文案并附 CLI 旗标提示: %v", err)
	}
}
