package markettool

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// 第三批易用性面：list 两面 + search/info/experts/outdated --json + seed-sync hub 自动识别。
// --json 契约测试吃 stdout 捕获——人类提示在 json 模式必须全静默，混进 stdout 即坏契约。

// captureStdout 捕获 fn 执行期间的 stdout（管道并读，防大输出死锁）。
func captureStdout(t *testing.T, fn func() error) (string, error) {
	t.Helper()
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	done := make(chan string, 1)
	go func() {
		var b bytes.Buffer
		_, _ = b.ReadFrom(r)
		done <- b.String()
	}()
	runErr := fn()
	w.Close()
	os.Stdout = old
	return <-done, runErr
}

func TestCmdListAPIJson(t *testing.T) {
	adminJSON := `{"code":0,"data":{"plugins":[
	  {"name":"demo","source":"market","version":"1.0.0","disabled":true,"experts":["e1","e2"],"dir_present":true},
	  {"name":"demo.e1","source":"market","version":"1.0.0","dir_present":true,
	   "derived_from":{"pack":"demo","version":"1.0.0","expert":"e1"},"derived_stale":true}]}}`
	srv := newAdminSrvStub(t, adminJSON)
	out, err := captureStdout(t, func() error {
		return cmdList([]string{"--api", srv.URL, "--json"})
	})
	if err != nil {
		t.Fatal(err)
	}
	var p listPayload
	if err := json.Unmarshal([]byte(out), &p); err != nil {
		t.Fatalf("--json 输出必须是纯 JSON（混入人类提示即坏契约）: %v\n%s", err, out)
	}
	if p.Schema != jsonSchema || p.Surface != "api" || p.Target != srv.URL {
		t.Fatalf("payload 头字段: %+v", p)
	}
	if len(p.Plugins) != 2 {
		t.Fatalf("行数: %+v", p.Plugins)
	}
	demo := p.Plugins[0]
	if demo.Name != "demo" || !demo.Disabled || len(demo.Experts) != 2 {
		t.Fatalf("demo 行: %+v", demo)
	}
	mini := p.Plugins[1]
	if mini.Derived != "demo.e1" || mini.Stale == nil || !*mini.Stale {
		t.Fatalf("迷你包血缘/staleness: %+v", mini)
	}
}

func TestCmdListDestJson(t *testing.T) {
	dest := t.TempDir()
	writeMiniPack(t, dest, "demo")
	// 迷你包目录带 provenance derived_from → 血缘行。
	mini := writeMiniPack(t, dest, "demo.e1")
	prov, _ := json.Marshal(map[string]any{"derived_from": map[string]string{"pack": "demo", "expert": "e1"}})
	if err := os.WriteFile(filepath.Join(mini, "provenance.json"), prov, 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := captureStdout(t, func() error {
		return cmdList([]string{"--dest", dest, "--json"})
	})
	if err != nil {
		t.Fatal(err)
	}
	var p listPayload
	if err := json.Unmarshal([]byte(out), &p); err != nil {
		t.Fatalf("JSON 解析: %v\n%s", err, out)
	}
	if p.Surface != "dest" || len(p.Plugins) != 2 {
		t.Fatalf("落盘两面: %+v", p)
	}
	if p.Plugins[1].Derived != "demo.e1" {
		t.Fatalf("血缘缺失: %+v", p.Plugins[1])
	}
	// 落盘面不冒充登记态：source/disabled 空。
	for _, r := range p.Plugins {
		if r.Source != "" || r.Disabled {
			t.Fatalf("dest 行不该有登记语义: %+v", r)
		}
	}
}

func TestCmdListRejectsPositional(t *testing.T) {
	err := cmdList([]string{"demo", "--dest", t.TempDir()})
	if err == nil {
		t.Fatal("list 多余位置参应拒")
	}
}

// TestCmdListEnvJsonAnnounceSilent 缺省链 FromEnv 态（BQMT_API 常设）的 --json 纯度：
// announce 恰在这条主推路径上有人类提示，不静默则 json 契约必坏（显式 --api/--dest
// 两态 announce 本就静默，压不住这个洞）。
func TestCmdListEnvJsonAnnounceSilent(t *testing.T) {
	adminJSON := `{"code":0,"data":{"plugins":[{"name":"demo","source":"market","version":"1.0.0"}]}}`
	srv := newAdminSrvStub(t, adminJSON)
	t.Setenv(envAPI, srv.URL)
	out, err := captureStdout(t, func() error {
		return cmdList([]string{"--json"})
	})
	if err != nil {
		t.Fatal(err)
	}
	var p listPayload
	if err := json.Unmarshal([]byte(out), &p); err != nil {
		t.Fatalf("--json 输出必须是纯 JSON（FromEnv 态混入目标提示即坏契约）: %v\n%s", err, out)
	}
	if p.Surface != "api" || p.Target != srv.URL || len(p.Plugins) != 1 {
		t.Fatalf("payload: %+v", p)
	}
}

// TestCmdListDestBrokenPackSkipNote 坏包目录（.bak 备份/清单残缺形态）skip+note
// 不硬失败：速览面一行坏不拖整表。
func TestCmdListDestBrokenPackSkipNote(t *testing.T) {
	dest := t.TempDir()
	writeMiniPack(t, dest, "demo")
	broken := filepath.Join(dest, "demo.bak")
	if err := os.MkdirAll(broken, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(broken, "pack.yaml"), []byte("not-a-mapping"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := captureStdout(t, func() error {
		return cmdList([]string{"--dest", dest, "--json"})
	})
	if err != nil {
		t.Fatalf("坏包目录不该让整表失败: %v", err)
	}
	var p listPayload
	if err := json.Unmarshal([]byte(out), &p); err != nil {
		t.Fatalf("JSON 解析: %v\n%s", err, out)
	}
	if len(p.Plugins) != 2 {
		t.Fatalf("完好包与坏包都该在列: %+v", p.Plugins)
	}
	var brokenRow *listRow
	for i := range p.Plugins {
		if p.Plugins[i].Name == "demo.bak" {
			brokenRow = &p.Plugins[i]
		}
	}
	if brokenRow == nil || brokenRow.Note == "" {
		t.Fatalf("坏包行须带 note 说明: %+v", p.Plugins)
	}
}

// TestCmdListDestEmptyNotNull 空登记面 plugins 必须是 [] 不是 null（notNil 纪律，
// 消费方 jq .plugins[] 不特判 null）。
func TestCmdListDestEmptyNotNull(t *testing.T) {
	out, err := captureStdout(t, func() error {
		return cmdList([]string{"--dest", t.TempDir(), "--json"})
	})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains([]byte(out), []byte(`"plugins": []`)) {
		t.Fatalf("空面应输出空数组而非 null: %s", out)
	}
}

// hub 夹具：packs/demo + 仓根 index.json（search/info 走索引面）。
// 注意 writeSecondPack 自带 packs/ 拼接（root→root/packs/name）。
func writeHubFixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	writeSecondPack(t, root, "demo", "0.1.0")
	idx := hubIndex{Tool: indexToolName, Packs: []hubIndexEntry{
		{Name: "demo", Version: "0.1.0", APIVersion: 1, Description: "测试包", Path: "packs/demo", Experts: []string{"e1"}},
	}}
	raw, _ := json.MarshalIndent(idx, "", "  ")
	if err := os.WriteFile(filepath.Join(root, "index.json"), append(raw, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestCmdSearchInfoJson(t *testing.T) {
	root := writeHubFixture(t)
	out, err := captureStdout(t, func() error {
		return cmdSearch([]string{"--url", root, "--json", "demo"})
	})
	if err != nil {
		t.Fatal(err)
	}
	var sp searchPayload
	if err := json.Unmarshal([]byte(out), &sp); err != nil {
		t.Fatalf("search --json: %v\n%s", err, out)
	}
	if sp.Schema != jsonSchema || sp.Hub != root || len(sp.Results) != 1 || sp.Results[0].Name != "demo" {
		t.Fatalf("search payload: %+v", sp)
	}

	out, err = captureStdout(t, func() error {
		return cmdInfo([]string{"--url", root, "--json", "demo"})
	})
	if err != nil {
		t.Fatal(err)
	}
	var ip infoPayload
	if err := json.Unmarshal([]byte(out), &ip); err != nil {
		t.Fatalf("info --json: %v\n%s", err, out)
	}
	if ip.Pack.Name != "demo" || ip.Path == "" {
		t.Fatalf("info payload: %+v", ip)
	}
	if ip.Experts == nil {
		t.Fatal("experts 数组必须非 nil（消费方不特判 null）")
	}
}

func TestCmdOutdatedJson(t *testing.T) {
	root := writeHubFixture(t)
	installed := t.TempDir()
	writeMiniPack(t, installed, "demo")
	// 坏包目录同行在列（skip+note）：对照面一行坏不拖整表，与 listFromDest 同口径。
	broken := filepath.Join(installed, "demo.bak")
	if err := os.MkdirAll(broken, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(broken, "pack.yaml"), []byte("not-a-mapping"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := captureStdout(t, func() error {
		return cmdOutdated([]string{"--url", root, "--dest", installed, "--json"})
	})
	if err != nil {
		t.Fatal(err)
	}
	var op outdatedPayload
	if err := json.Unmarshal([]byte(out), &op); err != nil {
		t.Fatalf("outdated --json: %v\n%s", err, out)
	}
	// 排序后 demo < demo.bak：完好行 up_to_date，坏包行带 note 不误报落后。
	if len(op.Rows) != 2 || op.Rows[0].Plugin != "demo" || !op.Rows[0].UpToDate {
		t.Fatalf("rows: %+v", op.Rows)
	}
	if op.Rows[1].Note == "" || op.Rows[1].UpToDate {
		t.Fatalf("坏包行: %+v", op.Rows[1])
	}
}

func TestCmdExpertsJson(t *testing.T) {
	root := t.TempDir()
	packs := filepath.Join(root, "packs")
	writeExpertPack(t, packs, "demo")
	out, err := captureStdout(t, func() error {
		return cmdExperts([]string{"demo", "--url", root, "--json"})
	})
	if err != nil {
		t.Fatal(err)
	}
	var ep expertsPayload
	if err := json.Unmarshal([]byte(out), &ep); err != nil {
		t.Fatalf("experts --json: %v\n%s", err, out)
	}
	if ep.Pack != "demo" || len(ep.Experts) == 0 {
		t.Fatalf("experts payload: %+v", ep)
	}
}

func TestResolveHubDir(t *testing.T) {
	t.Setenv(envHubDir, "")
	if got, err := resolveHubDir("/explicit/hub"); err != nil || got != "/explicit/hub" {
		t.Fatalf("flag 最高优先: %s/%v", got, err)
	}
	t.Setenv(envHubDir, "/env/hub")
	if got, _ := resolveHubDir(""); got != "/env/hub" {
		t.Fatalf("env 兜底: %s", got)
	}
	t.Setenv(envHubDir, "")
	home := t.TempDir()
	// cwd 含 packs/ = hub 本身。
	hubRepo := filepath.Join(home, "bianque-hub")
	if err := os.MkdirAll(filepath.Join(hubRepo, "packs"), 0o755); err != nil {
		t.Fatal(err)
	}
	bianque := filepath.Join(home, "bianque")
	if err := os.MkdirAll(bianque, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(hubRepo)
	if got, err := resolveHubDir(""); err != nil || got != "." {
		t.Fatalf("cwd 识别: %s/%v", got, err)
	}
	// 同级布局（维护者惯例）：bianque 仓内跑 → ../bianque-hub。
	t.Chdir(bianque)
	got, err := resolveHubDir("")
	if err != nil || filepath.Clean(got) != filepath.Clean(hubRepo) {
		t.Fatalf("同级识别: %s/%v", got, err)
	}
	// 都没有 → 指路错误。
	t.Chdir(home)
	if _, err := resolveHubDir(""); err == nil {
		t.Fatal("识别失败应给指路")
	}
}

func TestSeedSyncNoHubGuidance(t *testing.T) {
	t.Setenv(envHubDir, "")
	t.Chdir(t.TempDir())
	_, err := captureStdout(t, func() error { return cmdSeedSync(nil) })
	if err == nil {
		t.Fatal("空目录跑 seed-sync 应被 hub 自动识别失败拦下")
	}
}
