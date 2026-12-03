package agents

import (
	"os"
	"path/filepath"
	"testing"
)

// RouteGroups 读 <expertsDir>/_shared/agents.yaml 的 route_groups 清单：
// 正常读出 / 目录不存在 / 文件缺失 / YAML 坏 四条路径。
//
// 这条清单是**加载期同一份**（packs_load 解析同一文件的 route_groups 字段）——
// 本函数只提供可查视图，判据不在此复制。
func TestRouteGroups(t *testing.T) {
	dir := t.TempDir()
	shared := filepath.Join(dir, "_shared")
	if err := os.MkdirAll(shared, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(shared, "agents.yaml"),
		[]byte("api_version: 1\nroute_groups:\n- storage\n- network\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := RouteGroups(dir)
	if len(got) != 2 || got[0] != "storage" || got[1] != "network" {
		t.Fatalf("清单应读出两个分组: %v", got)
	}
	// 读不到 ⇒ 返回 nil（调用方按"不预检"处理，最终仍由加载器裁决）
	if RouteGroups("") != nil {
		t.Fatal("空目录应返回 nil")
	}
	if RouteGroups(filepath.Join(dir, "nonexistent")) != nil {
		t.Fatal("目录不存在应返回 nil")
	}
	if err := os.WriteFile(filepath.Join(shared, "agents.yaml"), []byte("::: 坏 YAML\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if RouteGroups(dir) != nil {
		t.Fatal("YAML 坏时应返回 nil（不预检，而不是给出半份清单）")
	}
}
