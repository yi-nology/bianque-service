// Package eventbus 事件单源双写（PHASE1_PLAN §2 决策 7）：
// 引擎只向本总线 Publish 一次，订阅者分别落 bq_event（repo）与 SSE（handler）。
package eventbus

import (
	"context"
	"sync/atomic"
	"time"

	"git.enjoye.top/enjoydream/agentkit/progress"
)

// Event 引擎事件（比 model.Event 多运行时字段；落库时转换）。
type Event struct {
	ID         uint64         `json:"id"`
	SessionID  string         `json:"session_id"`
	CaseID     string         `json:"case_id,omitempty"`
	StepID     *uint64        `json:"step_id,omitempty"`
	Type       string         `json:"type"`
	Level      string         `json:"level"` // info|warn|error
	Payload    map[string]any `json:"payload,omitempty"`
	OccurredAt time.Time      `json:"occurred_at"`
}

// 事件类型词表（bq_event.type 同源）。
const (
	EventSessionCreated    = "session_created"
	EventIntentRouted      = "intent_routed"
	EventDispatchDenied    = "dispatch_denied"
	EventStepStarted       = "step_started"
	EventStepFinished      = "step_finished"
	EventReportValidated   = "report_validated"
	EventReportViolation   = "report_violation"
	EventApprovalRequested = "approval_requested"
	EventApprovalDecided   = "approval_decided"
	EventApprovalExpired   = "approval_expired"
	EventExecutionDryrun   = "execution_dryrun"
	EventSessionFinished   = "session_finished"
)

// Bus 进程内事件总线（单实例；cluster 多副本 Phase③ 换 NATS 扇出）。
type Bus struct {
	inner *progress.Bus[Event]
	seq   atomic.Uint64
}

// New 构造。
func New() *Bus {
	return &Bus{inner: progress.NewBus[Event]()}
}

// Publish 赋 ID/时间戳后广播（引擎唯一出口）。
func (b *Bus) Publish(sessionID, caseID string, stepID *uint64, typ, level string, payload map[string]any) Event {
	e := Event{
		ID:         b.seq.Add(1),
		SessionID:  sessionID,
		CaseID:     caseID,
		StepID:     stepID,
		Type:       typ,
		Level:      level,
		Payload:    payload,
		OccurredAt: time.Now(),
	}
	if e.Level == "" {
		e.Level = "info"
	}
	b.inner.Publish(e)
	return e
}

// Subscribe 订阅事件流；cancel 释放订阅（SSE 断开/bq_event writer 停止时调用）。
func (b *Bus) Subscribe(ctx context.Context) (<-chan Event, func()) {
	return b.inner.Subscribe(ctx)
}

// Dropped 慢订阅丢弃计数（可观测）。
func (b *Bus) Dropped() int64 { return b.inner.Dropped() }
