// a2a-import 单测：假 card 端点 → 导入产物（pack.yaml/agent.yaml/prompt.md）契约。
package markettool

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCmdA2AImport(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"name":"Ops Bot","description":"远端运维 agent（A2A）","url":"http://x/rpc","version":"0.3.0","skills":[{"id":"s1","name":"巡检"}]}`))
	}))
	defer srv.Close()

	out := t.TempDir()
	if err := cmdA2AImport([]string{"-url", srv.URL, "-out", out}); err != nil {
		t.Fatal(err)
	}
	agentYaml, err := os.ReadFile(filepath.Join(out, "a2a-federation", "ops-bot", "agent.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"slug: imports/a2a-ops-bot", "server: a2a", "route_priority: P4", "route_group: knowledge"} {
		if !strings.Contains(string(agentYaml), want) {
			t.Fatalf("agent.yaml 缺 %q: %s", want, agentYaml)
		}
	}
	prompt, err := os.ReadFile(filepath.Join(out, "a2a-federation", "ops-bot", "prompt.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(prompt), srv.URL) {
		t.Fatal("prompt 未绑定 endpoint")
	}
	pack, err := os.ReadFile(filepath.Join(out, "a2a-federation", "pack.yaml"))
	if err != nil || !strings.Contains(string(pack), "api_version: 1") {
		t.Fatalf("pack.yaml 缺失或非法: %v %s", err, pack)
	}
	// 幂等：重跑覆盖不报错
	if err := cmdA2AImport([]string{"-url", srv.URL, "-out", out}); err != nil {
		t.Fatal(err)
	}
}

// 假对端不可达：导入必须显式失败（不产空壳包）。
func TestCmdA2AImportBadURL(t *testing.T) {
	out := t.TempDir()
	err := cmdA2AImport([]string{"-url", "http://127.0.0.1:1", "-out", out})
	if err == nil {
		t.Fatal("不可达端点应报错")
	}
	if _, serr := os.Stat(filepath.Join(out, "a2a-federation")); !os.IsNotExist(serr) {
		t.Fatal("失败导入不应产出包目录")
	}
}

// card JSON 合法性冒烟（与 a2ax 桥同一消费面）。
func TestCardJSONShape(t *testing.T) {
	var c map[string]any
	if err := json.Unmarshal([]byte(`{"name":"x","url":"http://x","skills":[]}`), &c); err != nil {
		t.Fatal(err)
	}
}
