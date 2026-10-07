package bianque

// toBusEventRows 回归（批次二百一十一）：REST format=json 回填此前直吐 model.Event
// 序列化形（时间字段 created_at），前端 WireEvent 契约是 occurred_at（SSE 路径由
// eventbus.Event 补齐）——缺映射致前端 buildRounds 轮次归并全废，待审批卡被折进
// 「已完成本轮」组且自动定位静默失效（sess-1007-k5sfsw2x 实弹）。

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func TestToBusEventRows(t *testing.T) {
	stepID := uint64(7)
	at := time.Date(2026, 10, 7, 7, 17, 35, 0, time.UTC)
	in := []model.Event{{
		ID:        5,
		SessionID: "s1",
		CaseID:    "c1",
		StepID:    &stepID,
		Type:      "approval_requested",
		Level:     "info",
		Payload:   json.RawMessage(`{"approval_id":"a1","risk_level":4}`),
		CreatedAt: at,
	}}

	out := toBusEventRows(in)
	if len(out) != 1 {
		t.Fatalf("应 1:1 映射，得 %d", len(out))
	}
	got := out[0]
	if !got.OccurredAt.Equal(at) {
		t.Fatalf("occurred_at 必须取自 created_at: got=%v want=%v", got.OccurredAt, at)
	}
	if got.StepID == nil || *got.StepID != 7 {
		t.Fatalf("step_id 透传丢失: %v", got.StepID)
	}

	// 线上 JSON 必须带 occurred_at 键（前端 WireEvent 契约字段），且不再双写 created_at。
	b, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for _, want := range []string{`"occurred_at":`, `"approval_id":"a1"`, `"type":"approval_requested"`} {
		if !strings.Contains(s, want) {
			t.Fatalf("JSON 缺 %s: %s", want, s)
		}
	}
	if strings.Contains(s, `"created_at"`) {
		t.Fatalf("不应再下发 created_at 双写: %s", s)
	}

	// nil payload 安全（无载荷事件不炸映射）。
	bare := toBusEventRows([]model.Event{{ID: 6, SessionID: "s1", Type: "session_created"}})
	if bare[0].Payload != nil {
		t.Fatalf("nil payload 应保持 nil: %v", bare[0].Payload)
	}
	if !bare[0].OccurredAt.IsZero() {
		t.Fatalf("零值 CreatedAt 应原样映射: %v", bare[0].OccurredAt)
	}
}
