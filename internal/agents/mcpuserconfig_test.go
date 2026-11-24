package agents

import (
	"os"
	"path/filepath"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/conf"
)

// ${cfg:key} 注入判据（批598E 挂账清偿；kylin-insight v0.5.2 首个真包）：
// 替换生效 / 值缺失空展开 / 空头与空令牌残留丢头 / conf 原生条目零动作。
func TestExpandPackUserConfig(t *testing.T) {
	values := map[string]any{
		"kylin_insights_url":   "http://10.44.56.106:30391/ai-api/mcp",
		"kylin_insight_token":  "",
		"has_token":            "secret-abc",
		"flag":                 true,
	}
	lookup := func(string) map[string]any { return values }

	servers := map[string]conf.MCPServer{
		"kylin-insight": {
			FromPack: "kylin-insight",
			Enabled:  boolPtr(true),
			URL:      "${cfg:kylin_insights_url}",
			Headers: map[string]string{
				"Authorization": "Bearer ${cfg:kylin_insight_token}", // 空令牌 → 丢头
				"X-Kylin-Render": "1",                                // 无占位 → 原样
				"X-Static":       "${cfg:missing_key}",               // 缺键 → 空 → 丢头
			},
			Env: []string{"PLAIN=keep", "TOK=${cfg:has_token}", "GONE=${cfg:missing_key}"},
		},
		"native-server": { // conf 原生：零动作（$VAR 环境语义保持）
			FromPack: "",
			URL:      "http://127.0.0.1:9999/${cfg:kylin_insights_url}",
			Headers:  map[string]string{"Authorization": "Bearer ${cfg:has_token}"},
		},
	}

	out := ExpandPackUserConfig(servers, lookup)

	got := out["kylin-insight"]
	if got.URL != "http://10.44.56.106:30391/ai-api/mcp" {
		t.Fatalf("url 注入失败: %q", got.URL)
	}
	if _, ok := got.Headers["Authorization"]; ok {
		t.Fatalf("空令牌 Authorization 头必须丢弃: %v", got.Headers)
	}
	if got.Headers["X-Kylin-Render"] != "1" {
		t.Fatalf("无占位头必须原样: %v", got.Headers)
	}
	if _, ok := got.Headers["X-Static"]; ok {
		t.Fatalf("缺键空展开头必须丢弃: %v", got.Headers)
	}
	wantEnv := map[string]string{"PLAIN": "keep", "TOK": "secret-abc"}
	if len(got.Env) != 2 {
		t.Fatalf("env 空展开剔除后应剩 2 条: %v", got.Env)
	}
	for _, e := range got.Env {
		k, v, _ := splitKV(e)
		if wantEnv[k] != v {
			t.Fatalf("env %q 展开错: got %q want %q", k, v, wantEnv[k])
		}
	}

	native := out["native-server"]
	if native.URL != "http://127.0.0.1:9999/${cfg:kylin_insights_url}" {
		t.Fatalf("conf 原生条目零动作（url 不该被碰）: %q", native.URL)
	}
	if native.Headers["Authorization"] != "Bearer ${cfg:has_token}" {
		t.Fatalf("conf 原生条目零动作（headers 不该被碰）: %v", native.Headers)
	}
}

// root 空/文件缺失：零动作不炸；坏 YAML：该包保留原占位（可见失败不静默空地址）。
func TestExpandPackUserConfigFromDir(t *testing.T) {
	servers := map[string]conf.MCPServer{
		"kylin-insight": {FromPack: "kylin-insight", URL: "${cfg:kylin_insights_url}"},
	}
	if got := ExpandPackUserConfigFromDir(servers, ""); got["kylin-insight"].URL != "${cfg:kylin_insights_url}" {
		t.Fatalf("root 空必须零动作: %q", got["kylin-insight"].URL)
	}

	root := t.TempDir()
	// ① 目录存在但文件缺失 → 占位置空（未配置=空地址，连接失败可见）
	if got := ExpandPackUserConfigFromDir(servers, root); got["kylin-insight"].URL != "" {
		t.Fatalf("文件缺失=空展开: %q", got["kylin-insight"].URL)
	}
	// ② 正常文件 → 注入
	dir := filepath.Join(root, "kylin-insight")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte("kylin_insights_url: http://example.test/mcp\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := ExpandPackUserConfigFromDir(servers, root); got["kylin-insight"].URL != "http://example.test/mcp" {
		t.Fatalf("文件注入失败: %q", got["kylin-insight"].URL)
	}
	// ③ 坏 YAML（未闭合流序列——真非法；注意 "::: x" 形态在 yaml.v3 是合法映射，别当坏例）
	if err := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte("key: [1, 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := ExpandPackUserConfigFromDir(servers, root); got["kylin-insight"].URL != "${cfg:kylin_insights_url}" {
		t.Fatalf("坏 YAML 必须保留原占位: %q", got["kylin-insight"].URL)
	}
}

func splitKV(e string) (string, string, bool) {
	for i := 0; i < len(e); i++ {
		if e[i] == '=' {
			return e[:i], e[i+1:], true
		}
	}
	return e, "", false
}
