// AuditGrantedMCPServers 对账判据（批613）：专家授予的 MCP server 未启用必须启动期可见。
package agents

import (
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/conf"
)

func boolPtr(b bool) *bool { return &b }

func mustReg(t *testing.T, defs ...*AgentDef) *Registry {
	t.Helper()
	reg, err := NewRegistry(defs, 0)
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	return reg
}

func TestAuditGrantedMCPServers(t *testing.T) {
	defs := []*AgentDef{
		{Slug: "a/ok", Name: "ok", Layer: "expert", Kind: KindStub, Tools: []ToolGrant{{Server: "srv-on"}}},
		{Slug: "a/platform", Name: "pf", Layer: "expert", Kind: KindStub, Tools: []ToolGrant{{Server: BuiltinServerName, Allow: []string{"search_knowledge"}}}},
		{Slug: "a/missing", Name: "m", Layer: "expert", Kind: KindStub, Tools: []ToolGrant{{Server: "srv-missing"}}},
		{Slug: "a/disabled", Name: "d", Layer: "expert", Kind: KindStub, Tools: []ToolGrant{{Server: "srv-off"}}},
		{Slug: "b/missing2", Name: "m2", Layer: "expert", Kind: KindStub, Tools: []ToolGrant{{Server: "srv-missing"}}},
	}
	reg := mustReg(t, defs...)
	effective := map[string]conf.MCPServer{
		"srv-on":  {Enabled: nil},             // 缺省 true
		"srv-off": {Enabled: boolPtr(false)},  // 显式禁用
	}
	got := AuditGrantedMCPServers(reg, effective)
	if len(got) != 2 {
		t.Fatalf("应 2 条(未声明 srv-missing + 已禁用 srv-off)，得到 %d: %v", len(got), got)
	}
	// 按 server 名排序：srv-missing 在前(srv-m > srv-o? "srv-missing" < "srv-off" 字典序成立)
	if !strings.Contains(got[0], `"srv-missing" 未在 conf/包声明中`) ||
		!strings.Contains(got[0], "2 个专家") ||
		!strings.Contains(got[0], "a/missing") || !strings.Contains(got[0], "b/missing2") {
		t.Fatalf("未声明告警形态不符(应聚合 2 专家): %q", got[0])
	}
	if !strings.Contains(got[1], `"srv-off" 已显式禁用`) || !strings.Contains(got[1], "a/disabled") {
		t.Fatalf("禁用告警形态不符: %q", got[1])
	}
}

func TestAuditGrantedMCPServersAllOK(t *testing.T) {
	reg := mustReg(t, &AgentDef{Slug: "a/ok", Name: "ok", Layer: "expert", Kind: KindStub, Tools: []ToolGrant{{Server: "srv-on"}, {Server: BuiltinServerName}}})
	if got := AuditGrantedMCPServers(reg, map[string]conf.MCPServer{"srv-on": {}}); len(got) != 0 {
		t.Fatalf("全一致应零告警: %v", got)
	}
	// nil registry 安全。
	if got := AuditGrantedMCPServers(nil, nil); got != nil {
		t.Fatalf("nil registry 应返回 nil: %v", got)
	}
}