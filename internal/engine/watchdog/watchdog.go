// Package watchdog 被动配对不变量监视（spec 2026-09-15-tool-identity-otel-guard-design P3）：
// 订阅事件总线校验工具调用配对不变量——只告警，不裁决（热路径裁决在 IdentityGuard）。
// INV1 环节收口仍有未执行声明 → reason=declared_not_executed；
// INV2 结果无对应声明（重复/幽灵结果）→ reason=unpaired_result。
// spec §8 INV3（事件面 checksum 抽验）不实现：tool_result 事件载荷截断到 2000 字符，
// 无法重算 checksum——内容级校验由守卫在源头全量覆盖，此处不重复。
package watchdog

import (
	"context"
	"fmt"

	"git.enjoye.top/enjoydream/bianque/internal/engine/eventbus"
)

// Pub 告警发布（与调度器 pub 同一落库广播路径：repo.InsertEvent + Bus.Broadcast）。
type Pub func(sessionID, caseID string, stepID *uint64, typ, level string, payload map[string]any)

// Watcher 配对不变量监视器。Run 单协程消费事件通道，无需加锁。
type Watcher struct {
	pub  Pub
	open map[string]map[string]string // key(session|step) → call_id → 工具名
}

// New 构造（pub 必填；nil 时告警静默丢弃——不阻塞事件流）。
func New(pub Pub) *Watcher {
	return &Watcher{pub: pub, open: map[string]map[string]string{}}
}

// Run 消费事件流直到 ctx 取消（main 装配期后台 goroutine）。
func (w *Watcher) Run(ctx context.Context, bus *eventbus.Bus) {
	ch, cancel := bus.Subscribe(ctx)
	defer cancel()
	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-ch:
			if !ok {
				return
			}
			w.observe(ev)
		}
	}
}

func (w *Watcher) observe(ev eventbus.Event) {
	switch ev.Type {
	case eventbus.EventToolCall:
		callID, _ := ev.Payload["call_id"].(string)
		if callID == "" {
			return
		}
		tool, _ := ev.Payload["tool"].(string)
		key := w.key(ev)
		if w.open[key] == nil {
			w.open[key] = map[string]string{}
		}
		w.open[key][callID] = tool
	case eventbus.EventToolResult:
		callID, _ := ev.Payload["call_id"].(string)
		if callID == "" {
			return
		}
		key := w.key(ev)
		if _, ok := w.open[key][callID]; ok {
			delete(w.open[key], callID)
			return
		}
		// 结果无对应 open 声明：重复回灌或事件流乱序丢声明——观测可信度告警
		tool, _ := ev.Payload["tool"].(string)
		w.alert(ev, "unpaired_result", callID, tool)
	case eventbus.EventStepFinished:
		key := w.key(ev)
		for callID, tool := range w.open[key] {
			w.alert(ev, "declared_not_executed", callID, tool)
		}
		delete(w.open, key)
	}
}

func (w *Watcher) key(ev eventbus.Event) string {
	step := "0"
	if ev.StepID != nil {
		step = fmt.Sprintf("%d", *ev.StepID)
	}
	return ev.SessionID + "|" + step
}

func (w *Watcher) alert(ev eventbus.Event, reason, callID, tool string) {
	if w.pub == nil {
		return
	}
	w.pub(ev.SessionID, ev.CaseID, ev.StepID, eventbus.EventToolPairingLeak, "warn", map[string]any{
		"reason": reason, "call_id": callID, "tool": tool, "step_event": ev.Type,
	})
}
