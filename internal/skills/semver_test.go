package skills

import (
	"strings"
	"testing"
)

// TestVersionInRange 区间求解：空区间恒真；空格=AND；非法区间/版本报错（fail 语义由调用方定）。
func TestVersionInRange(t *testing.T) {
	cases := []struct {
		version, expr string
		want          bool
		wantErr       bool
	}{
		{"1.2.0", "", true, false},
		{"1.2.0", ">=1.0.0 <2.0.0", true, false},
		{"2.0.0", ">=1.0.0 <2.0.0", false, false},
		{"1.0.0", ">=1.0.0", true, false},
		{"0.0.0", "^0.1.0", false, false},
		{"1.2.0", "非法区间", false, true},
		{"not-a-version", ">=1.0.0", false, true},
	}
	for _, c := range cases {
		got, err := VersionInRange(c.version, c.expr)
		if c.wantErr {
			if err == nil {
				t.Fatalf("VersionInRange(%q,%q) 应报错", c.version, c.expr)
			}
			continue
		}
		if err != nil {
			t.Fatalf("VersionInRange(%q,%q): %v", c.version, c.expr, err)
		}
		if got != c.want {
			t.Fatalf("VersionInRange(%q,%q)=%v, want %v", c.version, c.expr, got, c.want)
		}
	}
}

// TestFrontmatterProvidesRoundtrip provides 与 requires_mcp.min_version 解析 + mode 写回不丢。
func TestFrontmatterProvidesRoundtrip(t *testing.T) {
	content := strings.Join([]string{
		"---",
		"name: ssh-check",
		"description: 检测",
		"mode: static",
		"version: 1.1.0",
		"provides: [ssh-attack-detection, login-audit]",
		"requires_mcp:",
		"  - server: security-assistant",
		"    min_version: \"1.2.0\"",
		"    tools: [collect_security_logs]",
		"---",
		"正文",
	}, "\n")
	meta, body, err := parseFrontmatter("ssh-check", content)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if strings.Join(meta.Provides, ",") != "ssh-attack-detection,login-audit" {
		t.Fatalf("provides=%v", meta.Provides)
	}
	if len(meta.RequiresMCP) != 1 || meta.RequiresMCP[0].MinVersion != "1.2.0" || meta.RequiresMCP[0].Server != "security-assistant" {
		t.Fatalf("requires_mcp=%+v", meta.RequiresMCP)
	}
	if body != "正文" {
		t.Fatalf("body=%q", body)
	}
	// mode 写回：结构化序列化必须保留 provides 与 min_version（否则热切换丢契约字段）。
	out, err := RewriteMode(content, ModeOnDemand)
	if err != nil {
		t.Fatalf("rewrite: %v", err)
	}
	meta2, _, err := parseFrontmatter("ssh-check", out)
	if err != nil {
		t.Fatalf("reparse: %v", err)
	}
	if meta2.Mode != ModeOnDemand || len(meta2.Provides) != 2 || meta2.RequiresMCP[0].MinVersion != "1.2.0" {
		t.Fatalf("写回丢字段: mode=%s provides=%v mcp=%+v", meta2.Mode, meta2.Provides, meta2.RequiresMCP)
	}
}
