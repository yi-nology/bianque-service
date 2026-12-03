// 工具名的匹配判据（批次四百五十五）。
//
// # 为什么需要它
//
// mcpkit v0.9.0 起，工具的**暴露名**（给模型看的、也是事件面 `payload.tool` 里的
// 那个）带 server 命名空间：
//
//	ask-ops.get_performance_snapshot   ← 暴露名（模型侧、事件面）
//	get_performance_snapshot           ← 原始名（server 那边登记的、发过去用的）
//
// ⭐ 两种形态**都在流通**：发往 server 的是原始名，事件面落的是暴露名。
// ⇒ 任何「这个事件是不是工具 X」的判据，若只认裸名就会**静默漏判**
// （事件照收、统计照跑，但那一条永远匹配不上 ⇒ 表现为「该工具的数据全空」，
// 而不报错）。
//
// # 判据放这里而不是各消费点各写一遍
//
// 工具名是 **MCP 面的概念**（命名空间是 mcpkit 的语义）⇒ 判据归 mcpclient
// 包单方拥有；消费点引它，不各写一份字符串拼接。
package mcpclient

import "strings"

// ToolNameMatches 工具名匹配（**兼容带 server 命名空间的暴露名**）。
//
// @param exposed 事件面/模型侧看到的工具名（可能带 "server." 前缀）
// @param raw     原始工具名（server 那边登记的，如 "get_performance_snapshot"）
//
// 跨 server 同名的工具**不可用本判据区分**（"a.x" 与 "b.x" 都以 ".x" 结尾）——
// 那时必须用全名比较（暴露名本身唯一）。
func ToolNameMatches(exposed, raw string) bool {
	if exposed == "" || raw == "" {
		return false
	}
	if exposed == raw {
		return true
	}
	return strings.HasSuffix(exposed, "."+raw)
}

// RawToolName 暴露名 → **原始工具名**（剥掉 server 命名空间前缀）。
//
// ⭐ 为什么需要它（批次四百五十六实测）：mcpkit v0.9.0 起 `tool.Info().Name` 是
// **暴露名**（`server.原始名`），而本仓多处判据要按**原始名**的语义跑：
//
//	· 动词启发式（`agentrun.IsMutatingTool` 按 `_` 分段找 "run"/"delete"…）
//	  —— 暴露名里动词段被 server 前缀粘住（"ask-ops.run_approved_command" 的
//	  首段是 "ask-ops.run"）⇒ **变更类工具被判成只读**（实测：裸名 true / 暴露名 false）；
//	· 只读白名单（`schedulerReadonlyTools` 等）按**裸名**建键。
//
// ⇒ 拿暴露名直接判 ⇒ **静默判不出来**（不报错、闸门照过），是比报错更坏的形态。
//
// ⭐ 切分规则：按**第一个点**切。server 名来自 `mcp.servers` 的键（平台内均为
// DNS 标签形态，不含点）；工具名**可以**含点，但它的点在其**后**，不受影响
// （"ask-ops.foo.bar" ⇒ 原始名 "foo.bar"）。
func RawToolName(exposed string) string {
	if exposed == "" {
		return ""
	}
	if i := strings.Index(exposed, "."); i >= 0 && i+1 < len(exposed) {
		return exposed[i+1:]
	}
	return exposed
}
