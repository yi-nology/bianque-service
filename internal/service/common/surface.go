// 工具面**第三面对账**：授权面（专家/技能声明要用的工具）vs 实际面（server 实际注册的工具）。
//
// # 为什么是第三面
//
// 仓内已有的两面对账（internal/service/common/contracts.go 与 lint.go）：
//  1. **声明面 vs 声明面**：专家 tools.allow ⊄ pack 契约清单（tool_manifest）；
//  2. **最小权限面**：空 allow = 全量授予（含破坏性工具）→ 警告。
//
// 两面都**只碰纸面**——server 到底**实现**了哪些工具，无人核对。
// 于是「专家授权了 X，但 X 根本没实现」这类漂移**静默潜伏**：
// 专家在真实诊断里调用 X 才发现不存在，浪费一整轮诊断与一轮 LLM 成本，
// 且症状表现为「工具不可用」，与「凭证/网络故障」混读。
//
// # 为什么实际面要「注入」而不是内部取
//
// 实际面的唯一权威来源是 tools/manifest（serverkit 进程内注册表，零子进程、零握手），
// 而 internal/service 的 requires 白名单**不含 tools/manifest**（policy 单向：
// 工具面收口在 service，tools/ 是工具实现侧）。
// 故本层只提供**纯函数**，实际面由调用方注入——注入方在 internal/tooling/packlint
// （CLI 层，policy 允许它 import tools/manifest；同款先例：
// destructive_reconcile_test.go 的破坏性工具对账也在那一层）。
//
// # 差集用上游 mcpkit 的 mcp.Catalog.Diff
//
// 双向差集是上游 mcpkit v0.8.2+ 提供的原语（github.com/oagentkit/mcpkit/mcp），
// 其包注释写的正是本场景：「这是「装包≠开洞」「授权面 ⊄ 契约面」这类治理规则的
// 数据基础」。本仓不自造差集实现。
//
// # 判据：只报 Missing 一侧，Extra 不报
//
// **Missing（声明要用的工具实际没有）= 缺陷**：专家调用它必然失败。
//
// **Extra（实际有但没人显式授权）≠ 缺陷**——实测（2026-10-20，仓内 seed + 本地注册表）：
// ask-ops 有 3 个、datasources 有 4 个、security-assistant 有 1 个工具「实际有但无专家显式授权」，
// 但它们是**有意为之**：探活工具（probe_credential，不给任何专家授权是对的——
// 探活是平台面）、审批执行面（run_approved_command(s)，由调度器按审批动态授予，
// 不走专家静态 allow）、按站点配置启用的数据源工具（n8n_*）。
// 且「空 allow = 全量授予」是既有语义，**该 server 的 Extra 本就无意义**。
// ⇒ 把它做成告警 = 假红（AGENTS.md 头号死法：门禁的假红 → 团队开始 nolint 绕它）。
// Extra 侧的治理由**最小权限面**（第 2 面）负责，那里的判据是「谁被授予了破坏性工具」，
// 比「有没有人授权这个工具」更贴近真实风险。
package common

import (
	"fmt"
	"slices"

	"github.com/oagentkit/mcpkit/mcp"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/skills"
)

// ToolSurfaceExpect 声明面：server → 期望存在的工具名清单；
// 授权方（专家 slug / 技能名）按工具名记下，告警要能定位到「谁在用一个不存在的工具」。
type ToolSurfaceExpect struct {
	Tools  map[string][]string
	Owners map[string][]string
}

// ReconcileToolSurface 授权面 vs 实际面对账（只报 Missing 侧）。
//
// actual 是「server → 实际注册的工具名清单」，由调用方从 tools/manifest 注入；
// **某 server 不在 actual 里 = 本仓无该 server 的本地清单**（外部 server，如
// argus/kylin-insight/zentao-mini/k8sgpt——它们的实际面在远端，本仓无从判定），
// 这类 server **整段跳过且不报红**（否则每个外部 server 都会产出整片假红）。
//
// 返回告警文案（每条一个 Missing 工具，带授权方）。
//
// # 用户可见路径（CLI）与「_shared 漂移」门的关系
//
// pack-lint CLI（internal/tooling/packlint）在打印 warnings **之前**先跑 sharedDrift()
// （运行时 experts/_shared vs 内嵌 seed 的字节级比对），漂移即 fatal（exit 1）。
// 于是：
//   - 漂移落在 **_shared/**（平台层，含 platform/ask-ops 等最大授权面）时，
//     用户看到的是「运行时 _shared 与内嵌 seed 漂移」这条**更响**的信号，
//     本对账的告警**不会打印**——这是有意的优先级，不是缺陷（漂移的修复动作
//     「seed → 运行时」本身就包含授权面）；
//   - 漂移落在 **pack 目录**（如 experts/mw-ops/cache-analyst/agent.yaml）时，
//     sharedDrift 不覆盖该面，本对账的告警**照常打印**（实测：pack-lint 输出
//     「⚠ 工具面漂移：ask-ops 授权了 "get_hardware_inventory_MUTATED" …」）。
//
// 判据级（门禁）在 Go 测试面（internal/tooling/packlint/surface_reconcile_test.go），
// 直接用**内嵌 seed + 真实注册表**，与运行时目录无关 ⇒ CI 无 experts/ 也恒绿可判。
func ReconcileToolSurface(reg *agents.Registry, lib *skills.Library, actual map[string][]string) []string {
	if reg == nil || len(actual) == 0 {
		return nil
	}
	expect := collectToolSurfaceExpect(reg, lib)
	var warns []string
	for _, server := range sortedKeys(expect.Tools) {
		live, ok := actual[server]
		if !ok || len(live) == 0 {
			continue // 本仓无该 server 的本地清单 → 实际面不可得 → 跳过（不报红）
		}
		have := make(map[string]bool, len(live))
		for _, t := range live {
			have[t] = true
		}
		// 差集用上游原语：expected=声明面，actual=实际面；本函数只取 Missing 侧
		// （Extra 侧不报——理由见包注释）。
		diff := mcp.Diff(
			mcp.NewCatalog(server, expect.Tools[server]),
			mcp.NewCatalog(server, live),
		)
		for _, missing := range diff.Missing {
			owners := expect.Owners[missing]
			if len(owners) == 0 {
				owners = []string{"（授权方未知）"}
			}
			warns = append(warns, fmt.Sprintf(
				"工具面漂移：%s 授权了 %q，但 server 实际未注册该工具（授权方: %v）——专家调用必然失败「工具不存在」",
				server, missing, owners))
		}
	}
	return warns
}

// collectToolSurfaceExpect 汇总声明面：专家 tools.allow（非空者）+ 技能 requires_mcp.tools。
//
// **空 allow = 全量授予**（既有语义，agents.ToolGrant 注释写明）：该 server 的
// 声明面是「全部工具」，无法逐名枚举 ⇒ 不参与 Missing 判定
// （否则会把「未列名的工具」全报成缺失）。
func collectToolSurfaceExpect(reg *agents.Registry, lib *skills.Library) *ToolSurfaceExpect {
	out := &ToolSurfaceExpect{Tools: map[string][]string{}, Owners: map[string][]string{}}
	add := func(server, tool, owner string) {
		if server == "" || tool == "" || server == agents.BuiltinServerName {
			return // platform 是平台内置工具注册表（非 MCP server），不走本面对账
		}
		out.Tools[server] = append(out.Tools[server], tool)
		out.Owners[tool] = append(out.Owners[tool], owner)
	}
	if reg != nil {
		for _, slug := range reg.Slugs() {
			def, _ := reg.Get(slug)
			for _, g := range def.Tools {
				if len(g.Allow) == 0 {
					continue // 全量授予：声明面不可枚举
				}
				for _, t := range g.Allow {
					add(g.Server, t, slug)
				}
			}
		}
	}
	if lib != nil {
		for _, n := range lib.Names() {
			meta := lib.Describe(n)
			for _, dep := range meta.RequiresMCP {
				for _, t := range dep.Tools {
					add(dep.Server, t, "技能 "+n)
				}
			}
		}
	}
	return out
}

// sortedKeys 键集排序（输出稳定可复现）。
func sortedKeys(m map[string][]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}
