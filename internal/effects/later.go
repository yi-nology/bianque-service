package effects

import (
	"errors"
	"time"
)

// Later 表示「暂时不能做」：延后 after 再试，**不计 attempts、不写 last_error**。
//
// 为什么必须是错误值而不是返回值：handler 的签名只有一个 error 出口，而「延后」与
// 「失败」在语义上是两件事（前者是背压，后者是故障）。挤进同一出口时，让二者可区分
// 的唯一方式就是给「延后」一个专用错误类型。
//
// 反例（本仓曾有过）：把没槽位记成失败 => 系统最忙时 attempts 飙升 => 死信与告警
// 同时炸开，而真正做错的事被埋在噪声里。
func Later(after time.Duration) error {
	if after < 0 {
		after = 0
	}
	return &laterError{after: after}
}

type laterError struct{ after time.Duration }

func (e *laterError) Error() string {
	return "effects: 延后 " + e.after.String()
}

// IsLater 判定并取出延后时长（走 error 链，不做文本匹配）。
func IsLater(err error) (time.Duration, bool) {
	var le *laterError
	if errors.As(err, &le) {
		return le.after, true
	}
	return 0, false
}

var (
	// ErrUnknownKind kind 不在 specTable 里（规格没有它的并发/退避 ⇒ 没有 worker 会认领）。
	ErrUnknownKind = errors.New("effects: 未登记的副作用类别")
	// ErrNoHandler 规格已登记但没有注册执行器（装配漏接）。
	ErrNoHandler = errors.New("effects: 该类副作用未注册执行器")
)
