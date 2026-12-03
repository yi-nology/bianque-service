// 用户资产作用域判定入口（批次六百二十六）。
//
// 为什么要有这个文件：调度器里"某专家是否可用"的判定点有 15 处（意图各层、clarify、
// 派发、扇出过滤、粘性兜底……）。若每处各写一遍「全局 Plug ∧ 用户作用域」，漏一处
// 就是一条静默越权路径（全局允许、用户关了却仍被派到）。⇒ 判定收口到本文件两个
// 函数，全部调用点只认它们；新增判定点时先 grep 这里已有的入口。
package contract

import (
	"context"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
)

// ExpertEnabled 专家可用判定唯一入口：全局插拔 ∧ 本人作用域。
//
// nil 语义：d==nil ⇒ false（无依赖即不可用，与既有 Plug nil 安全语义不同——后者是
// "全启用"；d==nil 只出现在构造错误，保守拒绝）。ctx 无作用域 ⇒ 等价于只看全局。
func ExpertEnabled(ctx context.Context, d *Deps, slug string) bool {
	if d == nil {
		return false
	}
	// 判定内核单源在 agents（批 680）：Runner 专家闸与调度器同判一份，禁止两处各写。
	return agents.ExpertEnabled(ctx, d.Plug, slug)
}

// ChainEnabled 内置链可用判定（批 680）：链没有全局插拔面（停用=从 Chains 视图摘除），
// 只剩本人作用域——包被本人关闭 ⇒ 包内链一并不可绑定/触发。
func ChainEnabled(ctx context.Context, slug string) bool {
	return !agents.AssetScopeFrom(ctx).ChainDisabled(slug)
}

// DispatchDeniedReason 派发拒绝原因（事件/决策树可解释）。
//
// 区分 `disabled_by_operator`（管理员全局停用）与 `disabled_by_user_scope`（本人
// 可用面关闭）——两者处置动作不同：前者找管理员，后者自己勾回来。
func DispatchDeniedReason(ctx context.Context, d *Deps, slug string) string {
	if d != nil && d.Plug != nil && !d.Plug.Enabled(slug) {
		return "disabled_by_operator"
	}
	if agents.AssetScopeFrom(ctx).ExpertDisabled(slug) {
		return "disabled_by_user_scope"
	}
	return ""
}
