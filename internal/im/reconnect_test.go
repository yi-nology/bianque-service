// 断链重连退避的判据（批次五百零三收编 oekit/concurrency/retry 后）：
//
//   - 基数与增长：第 1 次约 1s，之后每次翻倍（attempt 从 1 起，与 retry.Do 同口径）；
//   - 封顶：计算值 60s 封顶（比例抖动单边向上 ⇒ 实跑等待落在 [60s, 72s)）；
//   - 抖动确实在起作用：同一 attempt 多次采样不得恒等——否则「两个通道同时断链
//     就同时重连」这条要防的形态没防住（抖动参数被谁改成 0 是静默失效）。
package im

import (
	"testing"
	"time"
)

func TestReconnectDelayBackoffAndCap(t *testing.T) {
	cases := []struct {
		attempt int
		min     time.Duration
		max     time.Duration
	}{
		{1, time.Second, 1200 * time.Millisecond},
		{2, 2 * time.Second, 2400 * time.Millisecond},
		{3, 4 * time.Second, 4800 * time.Millisecond},
		{7, 60 * time.Second, 72 * time.Second},  // 64s 被 MaxDelay 封到 60s
		{20, 60 * time.Second, 72 * time.Second}, // 高位档同样封顶，不溢出
	}
	for _, c := range cases {
		d := reconnectDelay(c.attempt, nil)
		if d < c.min || d >= c.max {
			t.Fatalf("attempt=%d: delay=%v 越界 [%v, %v)", c.attempt, d, c.min, c.max)
		}
	}
}

func TestReconnectDelayJitterActive(t *testing.T) {
	// 抖动是这条单源的**目的**之一（打散同时断链的重连），被谁改成 0 就静默失效了。
	// 采样判「不全相同」：纳秒精度下 40 次采样同值等价于抖动关闭。
	first := reconnectDelay(3, nil)
	same := true
	for i := 0; i < 40; i++ {
		if reconnectDelay(3, nil) != first {
			same = false
			break
		}
	}
	if same {
		t.Fatal("40 次采样重连退避逐字相同——比例抖动没有生效（reconnectBackoff.JitterRatio 被清零？）")
	}
}
