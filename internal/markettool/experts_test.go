package markettool

// experts/pack-expert/--expert-all/反向互斥预检 的纯函数与端到端（dest/httptest）测试。

import (
	"archive/zip"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPackExpertsSummary(t *testing.T) {
	root := t.TempDir()
	packDir := writeExpertPack(t, root, "demo")
	sums, err := packExperts(packDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(sums) != 2 {
		t.Fatalf("应恰 2 专家（e3 等后加目录在独立用例）: %+v", sums)
	}
	byDir := map[string]expertSummary{}
	for _, s := range sums {
		byDir[s.Dir] = s
	}
	e1 := byDir["e1"]
	if e1.Slug != "imports/e1" || e1.Kind != "llm" ||
		strings.Join(e1.Skills, ",") != "e1-skill" ||
		strings.Join(e1.Changes, ",") != "e1-rollback" ||
		!e1.Analyzers || e1.InstallErr != "" {
		t.Fatalf("e1 摘要不符: %+v", e1)
	}
	joined := strings.Join(e1.ToolSpec, ",")
	if !strings.Contains(joined, "testmcp(契约)") || !strings.Contains(joined, "ask-ops(宿主)") {
		t.Fatalf("e1 工具面标注不符: %s", joined)
	}
	e2 := byDir["e2"]
	if len(e2.Skills) != 0 || !e2.Analyzers || e2.InstallErr != "" {
		t.Fatalf("e2 摘要不符: %+v", e2)
	}
	// 跨包技能引用 → InstallErr（列表可见，不炸枚举）
	if err := os.MkdirAll(filepath.Join(packDir, "e3"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(packDir, "e3", "agent.yaml"), []byte("slug: imports/e3\nname: E3\nkind: stub\nroute_priority: P3\nskills:\n  - not-in-pack\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sums, err = packExperts(packDir)
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, s := range sums {
		if s.Dir == "e3" {
			found = true
			if s.InstallErr == "" || !strings.Contains(s.InstallErr, "not-in-pack") {
				t.Fatalf("e3 应标不可独立安装: %+v", s)
			}
		}
	}
	if !found {
		t.Fatal("e3 应被枚举到")
	}
}

func TestCmdInstallExpertAll(t *testing.T) {
	root := t.TempDir()
	writeExpertPack(t, root, "demo")
	dest := t.TempDir()
	if err := cmdInstall([]string{"--url", root, "--pack", "demo", "--expert-all", "--dest", dest}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"demo.e1", "demo.e2"} {
		if _, err := os.Stat(filepath.Join(dest, want, "pack.yaml")); err != nil {
			t.Fatalf("应落盘 %s: %v", want, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dest, "demo")); err == nil {
		t.Fatal("整包不得落盘")
	}
}

func TestCmdInstallFullPackPrecheckDest(t *testing.T) {
	root := t.TempDir()
	writeExpertPack(t, root, "demo")
	dest := t.TempDir()
	// 迷你包在位 → 整包安装预检拒绝（反向互斥）
	if err := os.MkdirAll(filepath.Join(dest, "demo.e1"), 0o755); err != nil {
		t.Fatal(err)
	}
	err := cmdInstall([]string{"--url", root, "--pack", "demo", "--dest", dest})
	if err == nil || !strings.Contains(err.Error(), "互斥") || !strings.Contains(err.Error(), "demo.e1") {
		t.Fatalf("迷你包在位装整包应预检拒绝: %v", err)
	}
	// 移除迷你包后整包安装放行
	if err := os.RemoveAll(filepath.Join(dest, "demo.e1")); err != nil {
		t.Fatal(err)
	}
	if err := cmdInstall([]string{"--url", root, "--pack", "demo", "--dest", dest}); err != nil {
		t.Fatalf("迷你包清场后整包应放行: %v", err)
	}
}

func TestCmdInstallFullPackPrecheckAPI(t *testing.T) {
	root := t.TempDir()
	writeExpertPack(t, root, "demo")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/plugins/admin") {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"code":0,"data":{"plugins":[{"name":"demo.e1","source":"market"}]}}`)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	err := cmdInstall([]string{"--url", root, "--pack", "demo", "--api", srv.URL})
	if err == nil || !strings.Contains(err.Error(), "互斥") || !strings.Contains(err.Error(), "demo.e1") {
		t.Fatalf("迷你包在位（登记面）装整包应预检拒绝: %v", err)
	}
}

func TestCmdPackExpert(t *testing.T) {
	root := t.TempDir()
	writeExpertPack(t, root, "demo")
	out := filepath.Join(t.TempDir(), "k8s.zip")
	if err := cmdPackExpert([]string{"--url", root, "--pack", "demo", "--expert", "e1", "--out", out}); err != nil {
		t.Fatal(err)
	}
	zr, err := zip.OpenReader(out)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	var names []string
	for _, f := range zr.File {
		names = append(names, f.Name)
	}
	joined := strings.Join(names, "\n")
	for _, want := range []string{"demo.e1/pack.yaml", "demo.e1/e1/agent.yaml", "demo.e1/skills/e1-skill/SKILL.md", "demo.e1/changes/e1-rollback.yaml"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("zip 缺条目 %s:\n%s", want, joined)
		}
	}
	if strings.Contains(joined, "chain.yaml") {
		t.Fatal("zip 不得含 chain.yaml")
	}
	// 多专家出目录
	outDir := t.TempDir()
	if err := cmdPackExpert([]string{"--url", root, "--pack", "demo", "--expert", "e1", "--expert", "e2", "--out", outDir}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"demo.e1.zip", "demo.e2.zip"} {
		if _, err := os.Stat(filepath.Join(outDir, want)); err != nil {
			t.Fatalf("应出 %s: %v", want, err)
		}
	}
	// --expert 缺 --out 拒绝
	if err := cmdPackExpert([]string{"--url", root, "--pack", "demo", "--expert", "e1"}); err == nil || !strings.Contains(err.Error(), "--out") {
		t.Fatalf("缺 --out 应报错: %v", err)
	}
}
