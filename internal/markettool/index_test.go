package markettool

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// newAdminSrvStub 登记面桩：/plugins/admin 回固定 JSON，其余 404。
func newAdminSrvStub(t *testing.T, adminJSON string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/plugins/admin") {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, adminJSON)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// index 面单测（批次一百三十九）：index-gen 产物/检索过滤/outdated 对照/版本落账承接。

// writeSecondPack 最小第二包（无专家）——多包排序与漏包对账测试基座。
func writeSecondPack(t *testing.T, root, name, version string) {
	t.Helper()
	p := filepath.Join(root, "packs", name)
	if err := os.MkdirAll(p, 0o755); err != nil {
		t.Fatal(err)
	}
	yaml := "api_version: 1\nname: " + name + "\nversion: " + version + "\ndescription: 第二测试包\n"
	if err := os.WriteFile(filepath.Join(p, "pack.yaml"), []byte(yaml), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestIndexGen(t *testing.T) {
	hub := t.TempDir()
	writeExpertPack(t, filepath.Join(hub, "packs"), "demo")
	writeSecondPack(t, hub, "aaa-min", "0.9.0")
	if err := cmdIndexGen([]string{"--hub", hub}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(hub, "index.json"))
	if err != nil {
		t.Fatal(err)
	}
	var idx hubIndex
	if err := json.Unmarshal(raw, &idx); err != nil {
		t.Fatal(err)
	}
	if len(idx.Packs) != 2 {
		t.Fatalf("应收录 2 包，得到 %d", len(idx.Packs))
	}
	if idx.Packs[0].Name != "aaa-min" || idx.Packs[1].Name != "demo" {
		t.Fatalf("应按名排序，得到 %s, %s", idx.Packs[0].Name, idx.Packs[1].Name)
	}
	if idx.Packs[0].Path != "packs/aaa-min" {
		t.Fatalf("path 应为仓内相对路径，得到 %q", idx.Packs[0].Path)
	}
	demo := idx.Packs[1]
	if demo.Version != "1.2.3" || demo.Description != "测试包" {
		t.Fatalf("demo 清单字段不对: %+v", demo)
	}
	if len(demo.Experts) != 2 || demo.Skills != 2 || demo.Changes != 2 || !demo.Chain {
		t.Fatalf("demo 计数不对: experts=%v skills=%d changes=%d chain=%v", demo.Experts, demo.Skills, demo.Changes, demo.Chain)
	}
}

func TestHubEntriesIndexPreferredAndFallback(t *testing.T) {
	hub := t.TempDir()
	writeExpertPack(t, filepath.Join(hub, "packs"), "demo")
	// 无索引 → 降级现场扫描
	entries, degraded, err := hubEntries(hub)
	if err != nil || !degraded || len(entries) != 1 {
		t.Fatalf("缺索引应降级扫描: entries=%d degraded=%v err=%v", len(entries), degraded, err)
	}
	// 有索引 → 走索引
	if err := cmdIndexGen([]string{"--hub", hub}); err != nil {
		t.Fatal(err)
	}
	entries, degraded, err = hubEntries(hub)
	if err != nil || degraded || len(entries) != 1 || entries[0].Name != "demo" {
		t.Fatalf("索引在位应走索引: entries=%d degraded=%v err=%v", len(entries), degraded, err)
	}
}

func TestMatchEntryAndFilters(t *testing.T) {
	e := hubIndexEntry{Name: "k8s-ops", Description: "K8s 集群诊断", Experts: []string{"k8s-workload-analyst"}}
	if !matchEntry(e, []string{"k8s"}) || !matchEntry(e, []string{"集群", "workload"}) {
		t.Fatal("命中面（名字/说明/专家）应可检索")
	}
	if matchEntry(e, []string{"k8s", "mysql"}) {
		t.Fatal("AND 语义：任一关键词不中即不匹配")
	}
	if matchEntry(e, nil) == false {
		t.Fatal("无关键词=全匹配")
	}
}

func TestSemverLessAndDiffNote(t *testing.T) {
	cases := []struct {
		a, b string
		less bool
		ok   bool
	}{
		{"1.2.9", "1.2.10", true, true},
		{"1.3.0", "1.2.9", false, true},
		{"1.2", "1.2.0", false, true}, // 前缀相同比段数
		{"2026-10-05", "1.0.0", false, false},
		{"v2.0.0", "v2.0.1", true, true},
	}
	for _, c := range cases {
		less, ok := semverLess(c.a, c.b)
		if less != c.less || ok != c.ok {
			t.Fatalf("semverLess(%s,%s)=(%v,%v) 期望 (%v,%v)", c.a, c.b, less, ok, c.less, c.ok)
		}
	}
	if n, up := diffNote("1.0.0", "1.1.0", false); up || n != "可升级" {
		t.Fatalf("落后应报可升级: %q %v", n, up)
	}
	if n, up := diffNote("1.1.0", "1.0.0", false); !up {
		t.Fatalf("本地超前不应催升级: %q", n)
	}
	if n, up := diffNote("1.0.0", "1.0.0", true); !up || n != "一致（内置 core；升级=社区接管）" {
		t.Fatalf("core 一致口径: %q", n)
	}
	if _, up := diffNote("rc-1", "rc-2", false); up {
		t.Fatal("不可比版本不得报可升级")
	}
}

func TestOutdatedFromDest(t *testing.T) {
	hub := t.TempDir()
	writeExpertPack(t, filepath.Join(hub, "packs"), "demo")
	entries, _ := scanHubPacks(hub)
	remote := map[string]hubIndexEntry{}
	for _, e := range entries {
		remote[e.Name] = e
	}
	dest := t.TempDir()
	// 整包 1.2.3（与远端一致）
	if err := destInstall(dest, filepath.Join(hub, "packs", "demo"), "demo", hub); err != nil {
		t.Fatal(err)
	}
	// 迷你包：同版本（源包 demo 1.2.3）
	dir, dname, dcleanup, err := deriveExpertPack(filepath.Join(hub, "packs", "demo"), "e1", hub)
	if err != nil {
		t.Fatal(err)
	}
	defer dcleanup()
	if err := destInstall(dest, dir, dname, hub); err != nil {
		t.Fatal(err)
	}
	// 本地超前包
	writeSecondPack(t, hub, "aaa-min", "0.1.0")
	low := filepath.Join(hub, "packs", "aaa-min")
	if err := os.WriteFile(filepath.Join(low, "pack.yaml"), []byte("api_version: 1\nname: aaa-min\nversion: 9.9.9\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := destInstall(dest, low, "aaa-min", hub); err != nil {
		t.Fatal(err)
	}
	remote["aaa-min"] = hubIndexEntry{Name: "aaa-min", Version: "0.1.0"}
	rows, err := outdatedFromDest(dest, remote)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]outdatedRow{}
	for _, r := range rows {
		byName[r.Plugin] = r
	}
	if r, ok := byName["demo"]; !ok || !r.UpToDate || r.Note != "一致" {
		t.Fatalf("demo 应一致: %+v", byName["demo"])
	}
	if r, ok := byName["demo.e1"]; !ok || r.RefPack != "demo" || r.Remote != "1.2.3" || !r.UpToDate {
		t.Fatalf("迷你包应按血缘对源包: %+v", byName["demo.e1"])
	}
	if r, ok := byName["aaa-min"]; !ok || !r.UpToDate || r.Note != "本地超前于 hub" {
		t.Fatalf("本地超前不催升级（UpToDate=无需动作）: %+v", byName["aaa-min"])
	}
}

func TestOutdatedFromAPIUsesLineage(t *testing.T) {
	hub := t.TempDir()
	writeExpertPack(t, filepath.Join(hub, "packs"), "demo")
	entries, _ := scanHubPacks(hub)
	remote := map[string]hubIndexEntry{}
	for _, e := range entries {
		remote[e.Name] = e
	}
	srv := newAdminSrvStub(t, `{"code":0,"data":{"plugins":[
		{"name":"demo","source":"market","version":"1.0.0"},
		{"name":"demo.e1","source":"market","version":"1.2.3","derived_from":{"pack":"demo","version":"1.2.3","expert":"e1"}},
		{"name":"legacy","source":"core","version":"0.0.1"}]}}`)
	defer srv.Close()
	rows, err := outdatedFromAPI(srv.URL, "", "", "", remote)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]outdatedRow{}
	for _, r := range rows {
		byName[r.Plugin] = r
	}
	if r, ok := byName["demo"]; !ok || r.UpToDate || r.Note != "可升级" {
		t.Fatalf("1.0.0 vs 1.2.3 应可升级: %+v", byName["demo"])
	}
	if r, ok := byName["demo.e1"]; !ok || r.RefPack != "demo" || !r.UpToDate {
		t.Fatalf("迷你包按血缘: %+v", byName["demo.e1"])
	}
	if r, ok := byName["legacy"]; !ok || r.Remote != "" || r.UpToDate {
		t.Fatalf("hub 无此包口径: %+v", byName["legacy"])
	}
}

func TestEnrichProvenanceKeepsExistingFields(t *testing.T) {
	packDir := writeExpertPack(t, t.TempDir(), "demo")
	if err := enrichProvenance(packDir, "/local/hub", "v1.3.3", "abc123", "demo", "1.2.3"); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(filepath.Join(packDir, "provenance.json"))
	var prov map[string]string
	if err := json.Unmarshal(raw, &prov); err != nil {
		t.Fatal(err)
	}
	if prov["base_url"] != "/local/hub" || prov["pack"] != "demo" || prov["pack_version"] != "1.2.3" {
		t.Fatalf("落账字段不对: %v", prov)
	}
	if prov["resolved_ref"] != "v1.3.3" || prov["resolved_commit"] != "abc123" {
		t.Fatalf("resolved 字段不对: %v", prov)
	}
	// 空 ref/commit 不落字段
	if err := enrichProvenance(packDir, "/local/hub", "", "", "demo", "1.2.3"); err != nil {
		t.Fatal(err)
	}
	raw, _ = os.ReadFile(filepath.Join(packDir, "provenance.json"))
	prov = map[string]string{} // Unmarshal 对既有 map 是合并语义，须换新 map 才能断言删键
	if err := json.Unmarshal(raw, &prov); err != nil {
		t.Fatal(err)
	}
	if _, ok := prov["resolved_ref"]; ok {
		t.Fatal("空 ref 不应落 resolved_ref（残留旧值=失实账）")
	}
}

func TestDeriveCarriesResolvedCommit(t *testing.T) {
	packDir := writeExpertPack(t, t.TempDir(), "demo")
	if err := enrichProvenance(packDir, "https://github.com/yi-nology/bianque-hub", "", "deadbeef", "demo", "1.2.3"); err != nil {
		t.Fatal(err)
	}
	dir, _, cleanup, err := deriveExpertPack(packDir, "e1", "https://github.com/yi-nology/bianque-hub")
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	raw, _ := os.ReadFile(filepath.Join(dir, "provenance.json"))
	var prov struct {
		ResolvedCommit string `json:"resolved_commit"`
		DerivedFrom    struct {
			Pack string `json:"pack"`
		} `json:"derived_from"`
	}
	if err := json.Unmarshal(raw, &prov); err != nil {
		t.Fatal(err)
	}
	if prov.ResolvedCommit != "deadbeef" || prov.DerivedFrom.Pack != "demo" {
		t.Fatalf("迷你包应承接落账与血缘: %+v", prov)
	}
}
