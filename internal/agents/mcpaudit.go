// MCP server 面对账（批613 对接实弹）：专家工具面 × 有效 MCP server 集的一致性告警。
//
// 病根（实弹）：专家 agent.yaml 的 `tools.server` 授予引用的 MCP server，若在 conf
// （或包声明）里没有启用，工具面只在**运行期**由 runner 给 LLM 注入缺失声明——
// 启动日志一条都不提。这是典型的「静默退化」形态（AGENTS「配置面的静默丢弃比报错
// 更贵」同族）：KylinInsight 对接时 kylin-insight-query 专家整面 13 工具缺失，平台上
// 看不到任何启动期痕迹，只有 LLM 在会话里说「工具不可用」才暴露。
//
// 判据（与 EffectiveMCPServers 同源，避免两套事实）：
//   - 有效集 = conf.mcp.servers ⊕ 包级 mcp 声明（调用方传入 resolveEffectiveMCP 产物，
//     已含 DB 治理覆盖层）；
//   - `server: platform` 是内置工具保留名（不经 MCP 池），跳过；
//   - server 不在有效集 ⇒ 未声明；在但 Enabled 显式 false ⇒ 已禁用。两者都是「工具面
//     将缺失」，合并为一条按 server 聚合的告警（列出受影响专家，避免每专家一条刷屏）。
package agents

import (
	"fmt"
	"sort"

	"git.enjoye.top/enjoydream/bianque/internal/conf"
)

// AuditGrantedMCPServers 返回按 server 聚合的工具面缺失告警（空=全部一致）。
// 每条形如：`MCP server "kylin-insight-querier" 未在 conf/包声明中启用，但被 1 个专家
// 授予（工具面将缺失）：imports/kylin-insight-query`。
func AuditGrantedMCPServers(reg *Registry, effective map[string]conf.MCPServer) []string {
	if reg == nil {
		return nil
	}
	type agg struct {
		reason  string
		experts []string
	}
	byServer := map[string]*agg{}
	for _, slug := range reg.Slugs() {
		def, ok := reg.Get(slug)
		if !ok {
			continue
		}
		for _, g := range def.Tools {
			if g.Server == "" || g.Server == BuiltinServerName {
				continue // 内置工具保留名不经 MCP 池
			}
			reason := ""
			if srv, exists := effective[g.Server]; !exists {
				reason = "未在 conf/包声明中"
			} else if srv.Enabled != nil && !*srv.Enabled {
				reason = "已显式禁用（enabled: false）"
			}
			if reason == "" {
				continue
			}
			a, ok := byServer[g.Server]
			if !ok {
				a = &agg{reason: reason}
				byServer[g.Server] = a
			}
			a.experts = append(a.experts, slug)
		}
	}
	if len(byServer) == 0 {
		return nil
	}
	names := make([]string, 0, len(byServer))
	for n := range byServer {
		names = append(names, n)
	}
	sort.Strings(names)
	out := make([]string, 0, len(names))
	for _, n := range names {
		a := byServer[n]
		sort.Strings(a.experts)
		out = append(out, fmt.Sprintf("MCP server %q %s，但被 %d 个专家授予（工具面将缺失）: %v",
			n, a.reason, len(a.experts), a.experts))
	}
	return out
}
