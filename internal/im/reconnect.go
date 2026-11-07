// 本文件是 im 平面「断链重连退避」的单源声明。
//
// 背景（批次五百零三）：qq.go 与 wecom_aibot.go 曾各写一份同款循环——
// `delay := time.Second` → 断链后 `time.After(delay)` → `delay *= 2` → 60s 封顶。
// 两份副本必然漂移（改一处漏一处），而**固定节奏**还有一个更隐蔽的代价：
// 两个通道因同一张网抖动或同一网关实例重启而同时断链时，它们每次都撞在同一秒
// 重连，把「一起断」放大成「一起打」。
//
// 退避公式的单源在 oekit/concurrency/retry（concurrency#144：调用方自己写循环
// 拿不到**实跑**退避——手抄公式的副本里没有抖动、没有 MaxDelay 口径，改库也改不到它）。
// 本文件只声明本仓用的那一份参数，循环体各自保留（重连前后各有通道特有的状态机：
// 探活、认证失败阈值、Resume 续约）。
package im

import (
	"time"

	ekitretry "github.com/oekit/concurrency/retry"
)

// reconnectBackoff 断链重连退避：1s 起指数倍增，计算值 60s 封顶，叠加 20%
// 比例抖动（单边向上 ⇒ 实跑等待落在 [计算值, 计算值×1.2)，故最坏约 72s）。
//
// 抖动不是装饰：见文件头「一起断 → 一起打」。
var reconnectBackoff = ekitretry.Config{
	Delay:       time.Second,
	Exponential: true,
	MaxDelay:    time.Minute,
	JitterRatio: 0.2,
}

// reconnectDelay 第 attempt 次断链后的**实跑**等待时长（attempt 从 1 起，故
// 首次重连等约 1s）。cause 供退避建议（DelayHint）取用，本仓未启用 ⇒ 传实际
// 错误即可，不会有行为差异。
func reconnectDelay(attempt int, cause error) time.Duration {
	return ekitretry.Delay(reconnectBackoff, attempt, cause)
}
