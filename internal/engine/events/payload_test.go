package events_test

import (
	"bytes"
	"encoding/json"
	"reflect"
	"testing"

	"git.enjoye.top/enjoydream/bianque/biz/model/session"
	"git.enjoye.top/enjoydream/bianque/internal/engine/events"
	"github.com/oagentkit/goagent-kernel/eventbus"
)

// canon 把任意值过一遍 JSON 再摊平：map 的键序与 int/int32/float64 的差异都归一。
func canon(t *testing.T, v any) map[string]any {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	return m
}

func TestReasoningGolden(t *testing.T) {
	ev := events.Reasoning("devops", 3, "先看 pod 状态")
	if ev.Type != eventbus.EventReasoning || ev.Level != events.LevelInfo {
		t.Fatalf("类型/档位不符：%q/%q", ev.Type, ev.Level)
	}
	want := map[string]any{"agent": "devops", "iteration": 3, "text": "先看 pod 状态"}
	if !reflect.DeepEqual(canon(t, ev.Payload), canon(t, want)) {
		t.Fatalf("载荷不符：%v", ev.Payload)
	}
}

func TestTextGolden(t *testing.T) {
	ev := events.Text("devops", 2, "答复正文")
	if ev.Type != eventbus.EventAgentText {
		t.Fatalf("类型不符：%q", ev.Type)
	}
	want := map[string]any{"agent": "devops", "iteration": 2, "text": "答复正文"}
	if !reflect.DeepEqual(canon(t, ev.Payload), canon(t, want)) {
		t.Fatalf("载荷不符：%v", ev.Payload)
	}
}

func TestDeltaGolden(t *testing.T) {
	r := events.ReasoningDelta("x", 1, 4, "片")
	if r.Type != eventbus.EventReasoningDelta {
		t.Fatalf("reasoning_delta 类型不符：%q", r.Type)
	}
	x := events.TextDelta("x", 1, 4, "片")
	if x.Type != eventbus.EventTextDelta {
		t.Fatalf("text_delta 类型不符：%q", x.Type)
	}
	want := map[string]any{"agent": "x", "iteration": 1, "seq": 4, "text": "片"}
	if !reflect.DeepEqual(canon(t, r.Payload), canon(t, want)) || !reflect.DeepEqual(canon(t, x.Payload), canon(t, want)) {
		t.Fatalf("两个 delta 载荷应同形：%v / %v", r.Payload, x.Payload)
	}
}

func TestToolCallGolden(t *testing.T) {
	ev := events.ToolCall("x", 2, "k8s_get", "c-7", "{\"pod\":\"web\"}")
	if ev.Type != eventbus.EventToolCall {
		t.Fatalf("类型不符：%q", ev.Type)
	}
	want := map[string]any{"agent": "x", "iteration": 2, "tool": "k8s_get", "call_id": "c-7", "args": "{\"pod\":\"web\"}"}
	if !reflect.DeepEqual(canon(t, ev.Payload), canon(t, want)) {
		t.Fatalf("载荷不符：%v", ev.Payload)
	}
}

// tool_result 的可选面必须「给了才有键」——零值不产出空键（与迁移前逐键等价）。
func TestToolResultOptionalKeys(t *testing.T) {
	lat := int64(37)
	full := events.ToolResult("x", "k8s_get", "ok", events.ToolResultOpts{
		SpillTruncated: true, Spill: "spill-1", CallID: "c-7",
		LatencyMS: &lat, IdentityVerdict: "pass",
	})
	wantFull := map[string]any{
		"agent": "x", "tool": "k8s_get", "result": "ok",
		"spill_truncated": true, "spill": "spill-1", "call_id": "c-7",
		"latency_ms": 37, "identity_verdict": "pass",
		"charts": []any{}, // 刀2：恒出键（空=[])，非 optional
	}
	if !reflect.DeepEqual(canon(t, full.Payload), canon(t, wantFull)) {
		t.Fatalf("全量可选键不符：%v", full.Payload)
	}

	bare := events.ToolResult("x", "k8s_get", "ok", events.ToolResultOpts{})
	wantBare := map[string]any{"agent": "x", "tool": "k8s_get", "result": "ok", "charts": []any{}}
	if !reflect.DeepEqual(canon(t, bare.Payload), canon(t, wantBare)) {
		t.Fatalf("可选键零值不应产出键：%v", bare.Payload)
	}
	if _, ok := bare.Payload["latency_ms"]; ok {
		t.Fatal("latency_ms 无值时必须缺键（0ms 是合法时延，不能靠零值判缺席）")
	}
}

func TestStepFinishedGolden(t *testing.T) {
	ev := events.StepFinished("x", "ok")
	if ev.Type != eventbus.EventStepFinished {
		t.Fatalf("类型不符：%q", ev.Type)
	}
	want := map[string]any{"agent": "x", "status": "ok"}
	if !reflect.DeepEqual(canon(t, ev.Payload), canon(t, want)) {
		t.Fatalf("载荷不符：%v", ev.Payload)
	}
}

// 键面与 IDL 一致：构造器产出的键必须能被 IDL 生成的 struct 完整吸收，
// 且该 struct 的必填字段不得缺席（IDL 是前端类型的上游，脱钩即前端读到 undefined）。
//
// 形态实测结论（Task 4 Step 3 已核）：可选字段在 Go 侧生成指针 + json omitempty
// （如 EvToolResult.LatencyMs *int64），TS 侧生成 field?: type；i32→int32、i64→int64。
// 故「键面往返等价」是可靠的判据：任一侧多/少一个键都会在 DeepEqual 上暴露。
func TestPayloadCoversIDLFields(t *testing.T) {
	cases := []struct {
		name string
		ev   events.Event
		into any
	}{
		{"reasoning", events.Reasoning("a", 1, "t"), &session.EvReasoning{}},
		{"text", events.Text("a", 1, "t"), &session.EvText{}},
		{"reasoning_delta", events.ReasoningDelta("a", 1, 2, "t"), &session.EvTextDelta{}},
		{"text_delta", events.TextDelta("a", 1, 2, "t"), &session.EvTextDelta{}},
		{"tool_call", events.ToolCall("a", 1, "t", "c", "{}"), &session.EvToolCall{}},
		{"tool_result", events.ToolResult("a", "t", "r", events.ToolResultOpts{}), &session.EvToolResult{}},
		{"step_finished", events.StepFinished("a", "ok"), &session.EvStepFinished{}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			raw, err := json.Marshal(c.ev.Payload)
			if err != nil {
				t.Fatalf("marshal 载荷: %v", err)
			}
			// 必须 DisallowUnknownFields：默认的 Unmarshal 会**静默忽略**未声明键，
			// 于是「构造器多写一个键」只能靠下面的往返不等间接暴露（报文还会指错方向）。
			// 打开它，未知键当场报错，缺键仍由往返判定抓（两半判据各管一面）。
			dec := json.NewDecoder(bytes.NewReader(raw))
			dec.DisallowUnknownFields()
			if err := dec.Decode(c.into); err != nil {
				t.Fatalf("载荷无法灌入 IDL struct（有 IDL 未声明的键）: %v", err)
			}
			// 回程：struct → map，键集必须与构造器一致（少了=构造器漏了 IDL 必填键）
			if !reflect.DeepEqual(canon(t, c.into), canon(t, c.ev.Payload)) {
				t.Fatalf("构造器键面与 IDL struct 不一致：\n构造器 %v\nIDL    %v", c.ev.Payload, canon(t, c.into))
			}
		})
	}
}
