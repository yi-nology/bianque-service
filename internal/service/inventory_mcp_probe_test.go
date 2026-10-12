// MCP 主动探测面测试（批次三百二十四）：ProbeMCPServer 三态——未知 server 404 /
// 未接线 provider=unknown 降级不报错 / 接线透传（明细原样带回）。夹具仿
// inventory_mcp_gov_test.go（conf 全集 + 空快照，探测面不触碰快照）。
package service

import (
	"context"
	"errors"
	"testing"

	ekiterrors "git.enjoye.top/enjoydream/ekit/pkg/errors"

	"git.enjoye.top/enjoydream/bianque/internal/conf"
)

func probeFixture(t *testing.T) *InventorySvc {
	t.Helper()
	mcpConf := map[string]conf.MCPServer{
		"sysprobe": {Command: []string{"tools"}},
	}
	return NewInventorySvc(nil, mcpConf, ".", nil, nil)
}

func TestProbeMCPServerUnknownIs404(t *testing.T) {
	inv := probeFixture(t)
	_, err := inv.ProbeMCPServer(context.Background(), "nope")
	if err == nil {
		t.Fatal("未知 server 应报错")
	}
	var be *ekiterrors.BizError
	if !errors.As(err, &be) || be.HTTPCode != 404 {
		t.Fatalf("应为 404 BizError（用户错误语义），got %T: %v", err, err)
	}
}

func TestProbeMCPServerNoProviderDegradesUnknown(t *testing.T) {
	inv := probeFixture(t)
	res, err := inv.ProbeMCPServer(context.Background(), "sysprobe")
	if err != nil {
		t.Fatalf("未接线探测不应报错（fail-open 诊断面）: %v", err)
	}
	if res.Status != "unknown" {
		t.Fatalf("未接线应降级 unknown，got %q", res.Status)
	}
	if len(res.Tools) != 0 {
		t.Fatal("未接线不应有工具明细")
	}
}

func TestProbeMCPServerProviderPassthrough(t *testing.T) {
	inv := probeFixture(t)
	want := McpProbeResult{
		Status: "connected", ToolCount: 2, ElapsedMs: 42,
		Tools: []McpToolDetail{
			{Name: "list_analyzers", Description: "列出分析器", Risk: "low", InputSchema: `{"type":"object"}`},
			{Name: "run_analyzers", Description: "跑分析", Risk: "high", InputSchema: ""},
		},
	}
	var gotServer string
	inv.SetMCPProbeProvider(func(ctx context.Context, server string) McpProbeResult {
		gotServer = server
		return want
	})
	res, err := inv.ProbeMCPServer(context.Background(), "sysprobe")
	if err != nil {
		t.Fatal(err)
	}
	if gotServer != "sysprobe" {
		t.Fatalf("provider 应收到 server 名，got %q", gotServer)
	}
	if res.Status != want.Status || res.ToolCount != want.ToolCount || res.ElapsedMs != want.ElapsedMs {
		t.Fatalf("状态面透传不符: %+v", res)
	}
	if len(res.Tools) != 2 || res.Tools[0].InputSchema != `{"type":"object"}` || res.Tools[1].Risk != "high" {
		t.Fatalf("工具明细透传不符: %+v", res.Tools)
	}
}
