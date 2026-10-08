package markettool

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// discover.go 纯函数面：来源/目标/凭据三级决策 + 位置参 + 实例探测。
// resolveTarget 一律注入假探针；真网络只在 TestAPIProbe 里对着 httptest 打。

func TestResolveHubURL(t *testing.T) {
	t.Setenv(envHubURL, "")
	if got, def := resolveHubURL("https://example.test/hub"); got != "https://example.test/hub" || def {
		t.Fatalf("flag 应最高优先: %s/%v", got, def)
	}
	t.Setenv(envHubURL, "https://mirror.test/hub")
	if got, def := resolveHubURL(""); got != "https://mirror.test/hub" || def {
		t.Fatalf("env 兜底失败: %s/%v", got, def)
	}
	t.Setenv(envHubURL, "  ")
	if got, def := resolveHubURL(""); got != defaultHubURL || !def {
		t.Fatalf("缺省应=官方 hub: %s/%v", got, def)
	}
}

func TestNormalizeAPIBase(t *testing.T) {
	for in, want := range map[string]string{
		"127.0.0.1:8900":        "http://127.0.0.1:8900",
		"http://a.b/":           "http://a.b",
		"https://a.b:8443":      "https://a.b:8443",
		"a.b:8900/":             "http://a.b:8900",
		"":                      "",
		"http://127.0.0.1:8900": "http://127.0.0.1:8900",
	} {
		if got := normalizeAPIBase(in); got != want {
			t.Errorf("normalizeAPIBase(%q)=%q 期望 %q", in, got, want)
		}
	}
}

func TestResolveCreds(t *testing.T) {
	t.Setenv(envToken, "")
	t.Setenv(envUser, "")
	t.Setenv(envPass, "")
	if tok, usr, pwd := resolveCreds("t", "u", "p"); tok != "t" || usr != "u" || pwd != "p" {
		t.Fatal("flag 应原样透传")
	}
	t.Setenv(envToken, "ENVTOK")
	t.Setenv(envPass, "ENVPASS")
	if tok, usr, pwd := resolveCreds("", "u", ""); tok != "ENVTOK" || usr != "u" || pwd != "ENVPASS" {
		t.Fatalf("env 应逐项兜底: %s/%s/%s", tok, usr, pwd)
	}
}

func TestSplitPositionalNames(t *testing.T) {
	if names, rest := splitPositionalNames(nil); len(names) != 0 || rest != nil {
		t.Fatalf("空参: %v/%v", names, rest)
	}
	if names, rest := splitPositionalNames([]string{"--api", "x"}); len(names) != 0 || len(rest) != 2 {
		t.Fatalf("全 flag 不应吞参: %v/%v", names, rest)
	}
	names, rest := splitPositionalNames([]string{"os-basics", "--api", "x"})
	if strings.Join(names, ",") != "os-basics" || strings.Join(rest, ",") != "--api,x" {
		t.Fatalf("前导位置参未摘出: %v/%v", names, rest)
	}
	if names, _ := splitPositionalNames([]string{"", "--api", "x"}); len(names) != 0 {
		t.Fatalf("空串不是位置参: %v", names)
	}
}

func TestSinglePositional(t *testing.T) {
	if got, err := singlePositional(nil, nil); got != "" || err != nil {
		t.Fatalf("空: %q/%v", got, err)
	}
	if got, err := singlePositional([]string{"a"}, nil); got != "a" || err != nil {
		t.Fatalf("前导单值: %q/%v", got, err)
	}
	if got, err := singlePositional(nil, []string{"b"}); got != "b" || err != nil {
		t.Fatalf("尾随单值: %q/%v", got, err)
	}
	// 前导+尾随并存=两值冲突，必须报错（flag.Parse 在首个非 flag 停，尾随值可能藏第二个名）。
	if _, err := singlePositional([]string{"a"}, []string{"b"}); err == nil {
		t.Fatal("前导+尾随两值应报错")
	}
	if _, err := singlePositional([]string{"a", "b"}, nil); err == nil {
		t.Fatal("多前导值应报错")
	}
}

func TestMergePackName(t *testing.T) {
	if got, err := mergePackName("a", ""); got != "a" || err != nil {
		t.Fatalf("仅 flag: %s/%v", got, err)
	}
	if got, err := mergePackName("", "b"); got != "b" || err != nil {
		t.Fatalf("仅位置参: %s/%v", got, err)
	}
	if got, err := mergePackName("c", "c"); got != "c" || err != nil {
		t.Fatalf("两方一致应放行: %s/%v", got, err)
	}
	if _, err := mergePackName("c", "d"); err == nil {
		t.Fatal("两方冲突应报错")
	}
}

// withProbe 覆盖 probeInstance（t.Cleanup 还原）——开发机 8900 有真实例时，
// 缺省路径测试必须打假探针，否则会对活实例发起真实装载。
func withProbe(t *testing.T, reachable bool) {
	t.Helper()
	restore := probeInstance
	probeInstance = func(string) bool { return reachable }
	t.Cleanup(func() { probeInstance = restore })
	t.Setenv(envAPI, "")
}

func TestResolveTarget(t *testing.T) {
	withProbe(t, false)
	if _, err := resolveTarget("http://a", "/tmp/x", "安装目标"); err == nil {
		t.Fatal("api+dest 同给应二选一报错")
	}
	if tgt, err := resolveTarget("a.b:8900", "", "安装目标"); err != nil || tgt.API != "http://a.b:8900" || tgt.Auto {
		t.Fatalf("显式 --api 不触发探测: %+v/%v", tgt, err)
	}
	t.Setenv(envAPI, "10.0.0.1:9000")
	if tgt, err := resolveTarget("", "", "安装目标"); err != nil || tgt.API != "http://10.0.0.1:9000" || !tgt.FromEnv {
		t.Fatalf("BQMT_API 应等同显式 --api: %+v/%v", tgt, err)
	}
	if tgt, err := resolveTarget("", "/tmp/experts", "安装目标"); err != nil || tgt.Dest != "/tmp/experts" {
		t.Fatalf("显式 --dest 应优先 env BQMT_API: %+v/%v", tgt, err)
	}
	t.Setenv(envAPI, "")
	if tgt, err := resolveTarget("", "/tmp/experts", "安装目标"); err != nil || tgt.Dest != "/tmp/experts" {
		t.Fatalf("--dest 显式应直落盘: %+v/%v", tgt, err)
	}
	withProbe(t, true)
	if tgt, err := resolveTarget("", "", "安装目标"); err != nil || tgt.API != defaultAPIBase || !tgt.Auto {
		t.Fatalf("双缺省探到=API 模式: %+v/%v", tgt, err)
	}
	withProbe(t, false)
	if _, err := resolveTarget("", "", "安装目标"); err == nil || !strings.Contains(err.Error(), "--dest") || !strings.Contains(err.Error(), "--api") {
		t.Fatalf("双缺省探不到应给两种模式的指路: %v", err)
	}
}

func TestAPIProbe(t *testing.T) {
	ok := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/plugins/admin" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusUnauthorized) // 鉴权开启的实例也算可达
	}))
	defer ok.Close()
	if !apiProbe(ok.URL) {
		t.Fatal("401 应答的登记面应认作可达实例")
	}
	nf := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound) // 端口上跑着别的东西：不能当扁鹊
	}))
	defer nf.Close()
	if apiProbe(nf.URL) {
		t.Fatal("404 应答不应认作扁鹊实例")
	}
	if apiProbe("http://127.0.0.1:1") {
		t.Fatal("无人监听端口应不可达")
	}
}

func TestCmdInstallPositionalPack(t *testing.T) {
	root := t.TempDir()
	writeMiniPack(t, filepath.Join(root, "packs"), "demo")
	dest := t.TempDir()
	if err := cmdInstall([]string{"demo", "--url", root, "--dest", dest}); err != nil {
		t.Fatalf("前导位置参形态: %v", err)
	}
	if !fileExists(filepath.Join(dest, "demo", "pack.yaml")) {
		t.Fatal("位置参包名应安装就位")
	}
	if err := cmdInstall([]string{"--url", root, "--dest", t.TempDir(), "demo"}); err != nil {
		t.Fatalf("尾随位置参形态: %v", err)
	}
	if err := cmdInstall([]string{"demo", "--url", root, "--dest", t.TempDir(), "--pack", "other"}); err == nil {
		t.Fatal("位置参与 --pack 冲突应报错")
	}
	if err := cmdInstall([]string{"--url", root, "--dest", t.TempDir(), "a", "b"}); err == nil {
		t.Fatal("多余位置参应报错")
	}
	// 落盘模式 --force 覆盖升级（免手删目录）。
	dest2 := t.TempDir()
	if err := cmdInstall([]string{"demo", "--url", root, "--dest", dest2}); err != nil {
		t.Fatal(err)
	}
	if err := cmdInstall([]string{"demo", "--url", root, "--dest", dest2}); err == nil {
		t.Fatal("重复落盘应拒绝")
	}
	if err := cmdInstall([]string{"demo", "--url", root, "--dest", dest2, "--force"}); err != nil {
		t.Fatalf("--force 覆盖: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dest2, "_trash")); err != nil {
		t.Fatal("--force 应留 _trash 移旧痕迹")
	}
}

func TestDestInstallForce(t *testing.T) {
	src := t.TempDir()
	packDir := writeMiniPack(t, src, "demo")
	dest := t.TempDir()
	if err := destInstall(dest, packDir, "demo", "https://hub.test", false); err != nil {
		t.Fatal(err)
	}
	// 重复落盘拒绝（无 --force）。
	if err := destInstall(dest, packDir, "demo", "https://hub.test", false); err == nil {
		t.Fatal("已存在且无 --force 应拒绝")
	}
	// 覆盖升级=旧版入 _trash。
	if err := destInstall(dest, packDir, "demo", "https://hub.test", true); err != nil {
		t.Fatal(err)
	}
	if !fileExists(filepath.Join(dest, "demo", "pack.yaml")) {
		t.Fatal("新版应就位")
	}
	trash, err := os.ReadDir(filepath.Join(dest, "_trash"))
	if err != nil || len(trash) != 1 || !strings.HasPrefix(trash[0].Name(), "demo-") {
		t.Fatalf("旧版应移入 _trash/demo-<ts>，实得 %v (%v)", trash, err)
	}
}
