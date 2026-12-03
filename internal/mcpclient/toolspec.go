// MCP 工具面装配 spec 的**语义翻译层**（批次四百五十五）。
//
// # 为什么需要这一层
//
// 两层的「allow 空」含义**不同**，且**不能合并**：
//
//	· **编排意图面**（本仓 `agents.ToolGrant.Allow`、链节点派发参数）：
//	  语义是「我要这个 server 的这些工具」，**空 = 该 server 全部工具**
//	  （`ToolGrant` 的字段注释即如此定义；专家包 `tools: - server: x`（不写 allow）
//	  表达的是「该专家可用这个 server 的全部工具」）。
//	· **装配缺省面**（`mcpkit.ToolSpec.Allow`）：v0.9.0 起**空 = 不授予任何工具**
//	  （缺省拒绝；此前空 = 全部，而「全给」在配置里不可见 ⇒ 危险缺省）。
//
// ⇒ 两层语义不在同一层，**由本层显式翻译**，而不是把某一层的口径改掉。
// ⭐ 若不翻译：专家包 allow 为空 ⇒ 工具面**全空** ⇒ 专家完全不能执行
// （本仓 rbaccheck 长期挂着几十条「空 allow 全量授予工具」告警 ⇒ 空 allow 是
// 常态路径，不是边角）。
//
// ⚠️ 专家包内容**单源在 hub 仓**（本仓只是同步快照）⇒ 本仓改不了 pack 的
// allow 列表（改了下次同步被覆盖）⇒ 真正的收敛要等 hub 侧把「全给」写成
// 显式白名单；在此之前由本层兜住，且 rbaccheck 继续把该债显形。
package mcpclient

import (
	agentkitmcp "github.com/oagentkit/mcpkit/mcp"
)

// ToolSpecFor 把「编排意图面的 allow」翻译成 mcpkit 的装配 spec。
//
// ⭐ 空 allow ⇒ **AllowAll=true**（显式全给），而不是沿用 mcpkit v0.9.0 的
// 缺省拒绝——因为本仓的编排意图面语义是「空 = 全部」。
// 非空 allow ⇒ 原样传（mcpkit 侧白名单同时接受**原始工具名**与
// **带 server 的全名**「server.tool」两种写法）。
func ToolSpecFor(server string, allow []string) agentkitmcp.ToolSpec {
	return agentkitmcp.ToolSpec{
		Server:   server,
		Allow:    allow,
		AllowAll: len(allow) == 0,
	}
}

// ToolSpecAllFor「该 server 全部工具」的装配 spec（探测/自检/明细列举用）。
//
// ⭐ 这三处要的是「这个 server 有哪些工具」⇒ 意图面就是全部 ⇒ 必须显式
// AllowAll（mcpkit v0.9.0 的缺省拒绝会让它们拿到 0 个工具 ⇒
// 「server 没工具」与「server 坏了」被混为一谈）。
func ToolSpecAllFor(server string) agentkitmcp.ToolSpec {
	return agentkitmcp.ToolSpec{Server: server, AllowAll: true}
}
