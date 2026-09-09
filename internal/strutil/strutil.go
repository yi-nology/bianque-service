// Package strutil 共享字符串工具（收敛散落多处的重复实现）。
package strutil

// Truncate 按 rune 截断，超限以省略号收尾（列表/标题/事件载荷展示面统一语义）。
func Truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
