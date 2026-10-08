package markettool

// update 子命令测试（批次一百四十二）：计划纯函数（候选/互斥/超前/不可比/未安装）
// + dry-run 不执行 + 执行链打真实 install 端点。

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

func TestUpdatePlan(t *testing.T) {
	remote := map[string]hubIndexEntry{
		"demo":    {Name: "demo", Version: "1.2.3"},
		"aaa-min": {Name: "aaa-min", Version: "0.1.0"},
		"weird":   {Name: "weird", Version: "rc-2"},
		"fresh":   {Name: "fresh", Version: "2.0.0"},
		"absent":  {Name: "absent", Version: "1.0.0"},
	}
	rows := []adminPlugin{
		{Name: "demo", Source: "market", Version: "1.0.0"},
		{Name: "demo.e1", Source: "market", Version: "1.2.3", DerivedFrom: &struct {
			Pack   string `json:"pack"`
			Expert string `json:"expert"`
		}{Pack: "demo", Expert: "e1"}},
		{Name: "aaa-min", Source: "market", Version: "9.9.9"},
		{Name: "weird", Source: "market", Version: "rc-1"},
		{Name: "fresh", Source: "market", Version: "2.0.0"},
	}
	acts, skips := updatePlan(rows, remote)
	// demo 被迷你包互斥拦下（即使整包行也在）。
	if len(acts) != 0 {
		t.Fatalf("demo 应被互斥拦下: %+v", acts)
	}
	byName := map[string]updateSkip{}
	for _, s := range skips {
		byName[s.Name] = s
	}
	if s, ok := byName["demo"]; !ok || !strings.Contains(s.Reason, "互斥") {
		t.Fatalf("demo 互斥口径: %+v", byName["demo"])
	}
	if s, ok := byName["aaa-min"]; !ok || !strings.Contains(s.Reason, "本地超前") {
		t.Fatalf("aaa-min 超前口径: %+v", byName["aaa-min"])
	}
	if s, ok := byName["weird"]; !ok || !strings.Contains(s.Reason, "不可比") {
		t.Fatalf("weird 不可比口径: %+v", byName["weird"])
	}
	if s, ok := byName["absent"]; !ok || !strings.Contains(s.Reason, "未安装") {
		t.Fatalf("absent 未安装口径: %+v", byName["absent"])
	}
	if _, ok := byName["fresh"]; ok {
		t.Fatal("已最新包不得进跳过清单")
	}
	// 无迷你包时 demo 正常成候选。
	rows2 := []adminPlugin{{Name: "demo", Source: "market", Version: "1.0.0"}}
	remote2 := map[string]hubIndexEntry{"demo": {Name: "demo", Version: "1.2.3"}}
	acts2, _ := updatePlan(rows2, remote2)
	if len(acts2) != 1 || acts2[0].Name != "demo" || acts2[0].Local != "1.0.0" || acts2[0].Remote != "1.2.3" {
		t.Fatalf("应成候选: %+v", acts2)
	}
	// core 候选带标记（升级=社区接管提示）。
	rows3 := []adminPlugin{{Name: "demo", Source: "core", Version: "1.0.0"}}
	acts3, _ := updatePlan(rows3, remote2)
	if len(acts3) != 1 || !acts3[0].Core {
		t.Fatalf("core 候选应带标记: %+v", acts3)
	}
}

// newUpdateSrv 登记面+install 端点桩：记录 install 命中数。
func newUpdateSrv(t *testing.T, adminJSON string, installHits *int) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/plugins/admin"):
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, adminJSON)
		case strings.Contains(r.URL.Path, "/plugins/"):
			// install 与 /:name/upgrade 都算升级链路命中（探测登记面自动选路）。
			*installHits++
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"code":0,"data":{"name":"demo","source":"market"}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestCmdUpdateDryRunDoesNotInstall(t *testing.T) {
	hub := t.TempDir()
	writeExpertPack(t, filepath.Join(hub, "packs"), "demo")
	hits := 0
	srv := newUpdateSrv(t, `{"code":0,"data":{"plugins":[{"name":"demo","source":"market","version":"1.0.0"}]}}`, &hits)
	defer srv.Close()
	if err := cmdUpdate([]string{"--url", hub, "--api", srv.URL, "--dry-run"}); err != nil {
		t.Fatal(err)
	}
	if hits != 0 {
		t.Fatalf("dry-run 不得打 install 端点: %d", hits)
	}
}

func TestCmdUpdateExecutesInstall(t *testing.T) {
	hub := t.TempDir()
	packDir := writeExpertPack(t, filepath.Join(hub, "packs"), "demo")
	hits := 0
	srv := newUpdateSrv(t, `{"code":0,"data":{"plugins":[{"name":"demo","source":"market","version":"1.0.0"}]}}`, &hits)
	defer srv.Close()
	if err := cmdUpdate([]string{"--url", hub, "--api", srv.URL}); err != nil {
		t.Fatal(err)
	}
	if hits != 1 {
		t.Fatalf("应恰好一次 install POST: %d", hits)
	}
	// 版本落账在升级链路同样生效（provenance 记 pack_version）。
	raw, err := os.ReadFile(filepath.Join(packDir, "provenance.json"))
	if err != nil {
		t.Fatal(err)
	}
	var prov map[string]string
	if err := json.Unmarshal(raw, &prov); err != nil {
		t.Fatal(err)
	}
	if prov["pack_version"] != "1.2.3" || prov["pack"] != "demo" {
		t.Fatalf("升级落账缺失: %v", prov)
	}
}

func TestCmdUpdateRequiresAPI(t *testing.T) {
	hub := t.TempDir()
	writeExpertPack(t, filepath.Join(hub, "packs"), "demo")
	// 缺 --api 走自动探测：假探针报不可达 → 指路错误（开发机 8900 有真实例也不能
	// 让单测对活实例发起真实升级）。FlagSet 是 ExitOnError：未知旗标会 os.Exit 杀
	// 测试进程，故不测未知旗标路径——CLI 行为一致，属薄壳语义。
	withProbe(t, false)
	err := cmdUpdate([]string{"--url", hub})
	if err == nil || !strings.Contains(err.Error(), "update 只支持 API 模式") {
		t.Fatalf("缺 --api 应报错: %v", err)
	}
}
