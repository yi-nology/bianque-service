package extapi

import (
	"testing"
	"time"

	"github.com/oekit/pkg/sse"
	"github.com/yi-nology/goagent-kernel/eventbus"
)

// runEventSource 桥 goroutine 的退订契约（批次五百七十）：响应器客户端断开时
// 只调 unsub 并把 out 丢下不再读；内核 eventbus.Hub 的 unsub **不 close** 通道，
// 故桥必须自持 done——否则发送端永久阻塞、每条 SSE 连接泄漏一个 goroutine。
//
// 判据落在「退订后 out 必须被关闭」上（goroutine 退出时 close(out)）：不关闭就是
// 泄漏形态本身。
func TestRunEventSourceUnsubStopsBridge(t *testing.T) {
	hub := eventbus.NewHub()
	src := &runEventSource{hub: hub, runID: "sess-bridge"}
	out, unsub := src.Subscribe()

	// 先灌满 out 的缓冲（不发不读：桥停在发送上，正是「客户端已断开」的形态）。
	for i := 0; i < sse.DefaultSubscriberBuffer+8; i++ {
		hub.Publish(eventbus.Event{ID: uint64(i + 1), SessionID: "sess-bridge", Type: eventbus.EventTextDelta,
			Payload: map[string]any{"text": "x"}})
	}
	unsub()

	deadline := time.After(2 * time.Second)
	for {
		select {
		case _, ok := <-out:
			if !ok {
				return // 桥已退出并关闭 out：契约成立
			}
		case <-deadline:
			t.Fatal("退订后桥 goroutine 未退出（out 未关闭）⇒ 每条 SSE 连接泄漏一个 goroutine")
		}
	}
}
