// ptcaudit.go —— 「本环节工具面已过操作审计门」的 ctx 标记（判定归属的事实来源）。
//
// # 为什么标记由本包（编排侧）定义
//
// ctx 键按惯例归**设置方**所有：两处各造一个同义键的结果是互相看不见
// （写侧设了、读侧读不到 ⇒ 标记永远缺席 ⇒ 判定被静默降级）。
// 而「本环节的工具面是否已过审计门」这件事**只有编排侧知道**——
// 审计门是 runner 的字段（WithAudit 装配），工具侧只能读 ctx。
//
// # 为什么不用内核的 ptc.RunEnv 带
//
// 内核的 RunEnv 是宿主塞给 PTC 工具的**绑定表与回调**；往里塞「审计门在场」
// 等于把宿主的门禁语义塞进内核的类型——内核不该认识宿主的面。
// ctx 标记是宿主自己的通道，与内核无关。
package runner

import "context"

// ptcAuditedKey ctx 键：标记本环节的工具面是否已由操作审计门逐笔判定。
//
// 用**私有空结构体**做键（不是字符串）：字符串键会与别的包撞名，而撞名的后果是
// 「标记被别处误设/误清」——那正是判定归属被悄悄改掉的形态。
type ptcAuditedKey struct{}

// WithPTCAudited 打上「本环节工具面已过审计门」的标记。
//
// audited=false 时**原样返回** ctx：标记的缺席与「明确为否」语义相同，
// 而缺席不需要为一个恒假的值分配 ctx。
func WithPTCAudited(ctx context.Context, audited bool) context.Context {
	if !audited {
		return ctx
	}
	return context.WithValue(ctx, ptcAuditedKey{}, true)
}

// PTCAudited 读标记：工具面是否已由操作审计门逐笔判定。
//
// 缺席 = 否（fail-closed）：读不到标记 ⇒ PTC 不开未受管逃逸口 ⇒ 内核拒绝执行。
func PTCAudited(ctx context.Context) bool {
	v, _ := ctx.Value(ptcAuditedKey{}).(bool)
	return v
}
