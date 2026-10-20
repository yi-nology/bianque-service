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

// TestStrictNearKeySuggestion 未知键错误带**近似拼写建议**（对标 oekit/core
// v0.10.0 的 config 严格模式）。
//
// 为什么值这条：只列合法键清单时，运维要在两百多个键里肉眼比对「我拼错的
// 到底像哪个」；给一句「是否想写 X」才是一眼可辨。
func TestStrictNearKeySuggestion(t *testing.T) {
	// 场景 1：拼错的是**节名**（storage.sqite ← storage.sqlite）——运维最常见的形态。
	var c Config
	src := `
mode: standalone
storage:
  mode: sqlite
  sqite:
    path: /tmp/x.db
`
	err := yaml.Unmarshal([]byte(src), &c)
	if err == nil {
		t.Fatal("拼错的节名应拒载")
	}
	msg := err.Error()
	if !strings.Contains(msg, "是否想写") || !strings.Contains(msg, "sqlite") {
		t.Fatalf("错误应带近似拼写建议（sqlite），得: %v", err)
	}
	// 场景 2：拼错的是**字段名**（sqlite.pth ← sqlite.path）。
	var c2 Config
	src2 := `
mode: standalone
storage:
  mode: sqlite
  sqlite:
    pth: /tmp/x.db
`
	err2 := yaml.Unmarshal([]byte(src2), &c2)
	if err2 == nil {
		t.Fatal("拼错的字段名应拒载")
	}
	if msg2 := err2.Error(); !strings.Contains(msg2, "是否想写") || !strings.Contains(msg2, "path") {
		t.Fatalf("错误应带近似拼写建议（path），得: %v", err2)
	}
}

// TestStrictNoNearKeySuggestion 无足够接近的候选时**不给**建议——
// 乱建议比没建议更坏（运维会以为平台在指一个无关的键）。
func TestStrictNoNearKeySuggestion(t *testing.T) {
	var c Config
	src := `
mode: standalone
zzzqqqxyzzy: 1
`
	err := yaml.Unmarshal([]byte(src), &c)
	if err == nil {
		t.Fatal("顶层未知键应拒载")
	}
	if strings.Contains(err.Error(), "是否想写") {
		t.Fatalf("无相近候选时不应给拼写建议，得: %v", err)
	}
}

// TestStrictLegalKeysCapped 合法键清单**限量**：顶层 200+ 字段全列出来是噪音
// （运维在几百个键里找自己拼错的那个，比不给清单更糟）。
// 判据：清单限量 12 个 + 给出总数。
func TestStrictLegalKeysCapped(t *testing.T) {
	var c Config
	src := `
mode: standalone
zzzqqqxyzzy: 1
`
	err := yaml.Unmarshal([]byte(src), &c)
	if err == nil {
		t.Fatal("顶层未知键应拒载")
	}
	msg := err.Error()
	if !strings.Contains(msg, "仅列前 12 个") || !strings.Contains(msg, "共 ") {
		t.Fatalf("顶层合法键清单应限量并给总数，得: %v", err)
	}
}

// TestLLMCallConcurrencyUnlimited 「单模型并发闸未设限」这条判定要有**单一
// 事实源**：启动 WARN、配置预检、文档、运维手册四处都引用它——
// 判定散在多处时，改一处忘另一处，文档与实际就对不上。
//
// 判据：未配（缺省 0）/ 显式 0 ⇒ 不限；>0 ⇒ 设限。
func TestLLMCallConcurrencyUnlimited(t *testing.T) {
	var c Config
	if !c.LLMCallConcurrencyUnlimited() {
		t.Fatal("未配 call_concurrency 时应判为「不限」（缺省 0=不限）")
	}
	c.LLM.CallConcurrency = 0
	if !c.LLMCallConcurrencyUnlimited() {
		t.Fatal("显式 0 时应判为「不限」")
	}
	c.LLM.CallConcurrency = 3
	if c.LLMCallConcurrencyUnlimited() {
		t.Fatal("配了 3 时不应判为「不限」")
	}
}
