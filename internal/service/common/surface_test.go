package common

import (
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
)

// mkReg 造一个只含指定授权的注册表（判据面测试用，不依赖真实 seed）。
func mkReg(t *testing.T, grants ...agents.ToolGrant) *agents.Registry {
	t.Helper()
	reg, err := agents.NewRegistry([]*agents.AgentDef{{
		Slug: "t/one", Name: "T", Layer: "expert", Kind: agents.KindStub,
		Tools: grants,
	}}, 4)
	if err != nil {
		t.Fatalf("构造注册表失败: %v", err)
	}
	return reg
}

// TestReconcileToolSurfaceReportsMissing 授权了但 server 实际没实现的工具必须报出。
//
// 这是本判据存在的**唯一理由**：专家调用它必然失败，而症状是「工具不可用」，
// 与凭证/网络故障混读，排查成本极高。
func TestReconcileToolSurfaceReportsMissing(t *testing.T) {
	reg := mkReg(t, agents.ToolGrant{Server: "ask-ops", Allow: []string{"no_such_tool"}})
	actual := map[string][]string{"ask-ops": {"real_tool"}}
	warns := ReconcileToolSurface(reg, nil, actual)
	if len(warns) != 1 {
		t.Fatalf("应报出 1 条漂移，实得 %d 条: %v", len(warns), warns)
	}
	if !strings.Contains(warns[0], "no_such_tool") || !strings.Contains(warns[0], "ask-ops") {
		t.Fatalf("告警应指明 server 与工具名，得: %v", warns[0])
	}
	if !strings.Contains(warns[0], "t/one") {
		t.Fatalf("告警应带授权方（专家 slug）便于定位，得: %v", warns[0])
	}
}

// TestReconcileToolSurfaceSkipsExtra 实际有但没人显式授权的工具**不报**
// （Extra ≠ 缺陷：探活/审批执行面/按站点启用的数据源工具都是有意不授权；
// 且「空 allow = 全量授予」使该 server 的 Extra 本就无意义）。
// 报它 = 假红（门禁假红 → 团队开始绕它）。
func TestReconcileToolSurfaceSkipsExtra(t *testing.T) {
	reg := mkReg(t, agents.ToolGrant{Server: "ask-ops", Allow: []string{"declared"}})
	actual := map[string][]string{"ask-ops": {"declared", "undeclared_extra"}}
	warns := ReconcileToolSurface(reg, nil, actual)
	if len(warns) != 0 {
		t.Fatalf("Extra 侧不应报（有意不授权的工具存在），实得: %v", warns)
	}
}

// TestReconcileToolSurfaceSkipsExternalServer 本仓无本地实现的 server（外部 server，
// 实际面在远端）必须**整段跳过**——否则每个外部 server 都会产出整片假红。
func TestReconcileToolSurfaceSkipsExternalServer(t *testing.T) {
	reg := mkReg(t, agents.ToolGrant{Server: "kylin-insight", Allow: []string{"diagnose_pod"}})
	// actual 里没有 kylin-insight → 实际面不可得
	warns := ReconcileToolSurface(reg, nil, map[string][]string{"ask-ops": {"x"}})
	if len(warns) != 0 {
		t.Fatalf("实际面不可得的 server 应跳过，实得: %v", warns)
	}
}

// TestReconcileToolSurfaceSkipsEmptyAllow 「空 allow = 全量授予」的 server 不参与
// Missing 判定（声明面不可枚举，逐名比对会把未列名的工具全报成缺失）。
func TestReconcileToolSurfaceSkipsEmptyAllow(t *testing.T) {
	reg := mkReg(t, agents.ToolGrant{Server: "ask-ops", Allow: nil})
	actual := map[string][]string{"ask-ops": {"a", "b"}}
	warns := ReconcileToolSurface(reg, nil, actual)
	if len(warns) != 0 {
		t.Fatalf("空 allow（全量授予）不应参与 Missing 判定，实得: %v", warns)
	}
}

// TestReconcileToolSurfaceNoActual 无注入（nil）时整段跳过（CI 无本地 server 产物时
// 不该把「缺实际面」报成「缺工具」）。
func TestReconcileToolSurfaceNoActual(t *testing.T) {
	reg := mkReg(t, agents.ToolGrant{Server: "ask-ops", Allow: []string{"t"}})
	if warns := ReconcileToolSurface(reg, nil, nil); len(warns) != 0 {
		t.Fatalf("无实际面时应跳过，实得: %v", warns)
	}
}
