package conf

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// TestStrictUnknownTopLevelKeyRejected 顶层拼错键拒载：此前静默丢弃，平台
// 照常启动但那一项根本没生效（运维看到「我明明配了，怎么没用」）。
func TestStrictUnknownTopLevelKeyRejected(t *testing.T) {
	var c Config
	src := `
mode: standalone
storage:
  mode: sqlite
mod: standalone
`
	err := yaml.Unmarshal([]byte(src), &c)
	if err == nil {
		t.Fatal("顶层未知键应拒载")
	}
	if !strings.Contains(err.Error(), "未知配置键") || !strings.Contains(err.Error(), "mod") {
		t.Fatalf("错误应指明未知键，得: %v", err)
	}
}

// TestStrictUnknownNestedKeyRejected 嵌套节拼错键拒载，错误带**嵌套路径**
// （运维要能一眼看出是哪一节的哪个键）。
func TestStrictUnknownNestedKeyRejected(t *testing.T) {
	var c Config
	src := `
mode: standalone
storage:
  mode: sqlite
  sqlite:
    pth: /tmp/x.db
`
	err := yaml.Unmarshal([]byte(src), &c)
	if err == nil {
		t.Fatal("嵌套未知键应拒载")
	}
	msg := err.Error()
	if !strings.Contains(msg, "未知配置键") || !strings.Contains(msg, "pth") {
		t.Fatalf("错误应指明未知键，得: %v", err)
	}
	if !strings.Contains(msg, "storage") || !strings.Contains(msg, "sqlite") {
		t.Fatalf("错误应带嵌套路径，得: %v", err)
	}
}

// TestStrictDynamicMapKeysAllowed map 的键是动态的（mcp.servers.<名字>），
// 不能当未知键拒掉。
func TestStrictDynamicMapKeysAllowed(t *testing.T) {
	var c Config
	src := `
mode: standalone
storage:
  mode: sqlite
mcp:
  servers:
    my-server-1:
      enabled: true
      url: "http://127.0.0.1:18089"
    my-server-2:
      enabled: true
      url: "http://127.0.0.1:18090"
`
	if err := yaml.Unmarshal([]byte(src), &c); err != nil {
		t.Fatalf("动态 map 键应放行: %v", err)
	}
	if len(c.MCP.Servers) != 2 {
		t.Fatalf("servers 数 = %d, want 2", len(c.MCP.Servers))
	}
}

// TestStrictKeepsSpecialisedError 自带 Unmarshaler 的类型保留**自己的**专门
// 错误信息（通用递归先跑会把它降级成通用文案）。
func TestStrictKeepsSpecialisedError(t *testing.T) {
	var c Config
	src := `
mode: standalone
storage:
  mode: sqlite
mcp:
  servers:
    k8sgpt:
      enabled: true
      url: "http://127.0.0.1:18089"
      concurrrency: serial
`
	err := yaml.Unmarshal([]byte(src), &c)
	if err == nil {
		t.Fatal("MCPServer 未知键应拒载")
	}
	// 断言**专门的**文案形态「mcp.servers: 未知配置键」——通用递归的文案是
	// 「配置.mcp.servers.<名字>: 未知配置键」，两者都含 "mcp.servers"，
	// 只看子串区分不出来（这条断言不严，变异 B 就打不掉）。
	if !strings.Contains(err.Error(), "mcp.servers: 未知配置键") {
		t.Fatalf("应保留 MCPServer 的专门错误文案，得: %v", err)
	}
}

// TestStrictAcceptsRepoConfigFiles 回归：**仓内所有 etc/config*.yaml 必须仍然
// 加载通过**。严格模式最危险的失败形态是「白名单漏键 → 平台起不来」，而
// 合法键由结构体反射推导（不可能漏），这条测试兜住「结构体与真实配置已经
// 漂移」的情形（历史遗留键 / 已被 struct 删掉但配置还在）。
func TestStrictAcceptsRepoConfigFiles(t *testing.T) {
	paths, err := filepath.Glob("../../etc/config*.yaml*")
	if err != nil || len(paths) == 0 {
		t.Fatalf("未找到仓内配置文件（glob err=%v）", err)
	}
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("读 %s 失败: %v", p, err)
		}
		var c Config
		if err := yaml.Unmarshal(data, &c); err != nil {
			t.Errorf("仓内配置 %s 应加载通过，却被严格模式拒: %v", p, err)
		}
	}
}
