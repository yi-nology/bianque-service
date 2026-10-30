package extapi

// 外部接入面：**卡在审批闸时的追问语义**（批次四百六十八）。
//
// # 这组用例钉住的生产缺陷（2026-10-30 实弹，215 生产）
//
// 会话停在 `waiting_approval` 时追问，用户拿到的是**空白**：
// `answer=""` + `report=""` + `timed_out=true`（实测 curl 复现）。
//
// 根因链：
//  1. 外部接入面**没有审批面**（钉 plan 档：外部程序里没有人能批）；
//  2. 链跑到处置建议阶段会自提 `config_change` 审批（实弹：bq_approval 有 pending 单）；
//  3. 没人批 ⇒ 本轮永远收不了尾 ⇒ 会话永久 `waiting_approval`；
//  4. `InjectInput` 对运行中会话走**排队**路（`session_input.go`：进 bq_session_input
//     队列，等本轮成功收尾后由 HandleTask 放行续跑）⇒ 排队的追问永远不会被放行；
//  5. `waitAnswer` 等到超时 ⇒ 返回空。
//
// 而此时诊断正文**早已通过事件流产出**（text_delta 数百条）——用户明明已经拿到
// 内容，却什么都看不到 ⇒ 「能挂上但看不到东西」这类没法自诊的静默半残。
//
// # 判据设计
//
// 断言打在**真正被读取的量**上：追问响应体里的 `answer` 必须含事件流里的正文，
// 且 `note` 必须说明卡在审批闸。**不是**断言「不报错」。

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/yi-nology/agent-harness/eventbus"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// TestQuestionOnWaitingApprovalReturnsProducedText 核心用例：
// 卡在审批闸时，追问必须回吐**已产出的正文**，而不是空白。
func TestQuestionOnWaitingApprovalReturnsProducedText(t *testing.T) {
	s, db := newFixture(t)

	sess := &model.Session{
		SessionID: "sess-wait-1", CaseID: "case-wait-1", Status: model.SessionWaitingApproval,
		Creator: model.CreatorExtAPI + "server", Entry: "chain", PinnedExpert: chainSlug,
		CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}
	if err := db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}
	// 已产出的正文（诊断结论）——真实场景由编排通过事件流写入。
	for _, chunk := range []string{"【结论】节点水位偏高。", "【处置建议】扩容并复核配额。"} {
		payload, _ := json.Marshal(map[string]any{"text": chunk})
		if err := db.Create(&model.Event{
			SessionID: sess.SessionID, Type: eventbus.EventTextDelta, Payload: payload,
		}).Error; err != nil {
			t.Fatal(err)
		}
	}

	rec := do(t, s, http.MethodPost, "/v1/runs/sess-wait-1/questions", "tok-1",
		`{"question":"你看看现在咋样","wait":true,"timeout_seconds":3}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("追问应返回 200, got %d body=%s", rec.Code, rec.Body.String())
	}
	var got AnswerView
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	// ① 正文必须回吐（关键：不能是空白）。
	if got.Answer == "" {
		t.Fatalf("卡审批闸时追问应回吐已产出正文，实得空白（report=%q note=%q）", got.Report, got.Note)
	}
	if !strings.Contains(got.Answer, "节点水位偏高") {
		t.Fatalf("回吐正文应含事件流里的诊断结论，实得 %q", got.Answer)
	}
	// ② 附注要说明卡在审批闸（让调用方/用户知道为什么没有新答复）。
	if got.Note == "" {
		t.Fatalf("卡审批闸时应带说明附注")
	}
	if !strings.Contains(got.Note, "审批") {
		t.Fatalf("附注应说明审批闸，实得 %q", got.Note)
	}
	// ③ 状态如实反映（不是把 waiting_approval 说成别的）。
	if got.Status != model.SessionWaitingApproval {
		t.Fatalf("状态应如实为 waiting_approval，实得 %q", got.Status)
	}
}

// TestProducedTextIgnoresReasoning 回吐只取正文帧，不取模型的思考过程。
func TestProducedTextIgnoresReasoning(t *testing.T) {
	s, db := newFixture(t)
	sess := &model.Session{
		SessionID: "sess-wait-2", CaseID: "case-wait-2", Status: model.SessionWaitingApproval,
		Creator: model.CreatorExtAPI + "server", Entry: "chain", PinnedExpert: chainSlug,
		CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}
	if err := db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}
	reasonPayload, _ := json.Marshal(map[string]any{"text": "内部思考不该给用户看"})
	if err := db.Create(&model.Event{
		SessionID: sess.SessionID, Type: eventbus.EventReasoningDelta, Payload: reasonPayload,
	}).Error; err != nil {
		t.Fatal(err)
	}
	textPayload, _ := json.Marshal(map[string]any{"text": "给用户的正文"})
	if err := db.Create(&model.Event{
		SessionID: sess.SessionID, Type: eventbus.EventTextDelta, Payload: textPayload,
	}).Error; err != nil {
		t.Fatal(err)
	}

	got := s.producedText(t.Context(), sess.SessionID)
	if !strings.Contains(got, "给用户的正文") {
		t.Fatalf("应含正文帧内容，实得 %q", got)
	}
	if strings.Contains(got, "内部思考") {
		t.Fatalf("不应回吐 reasoning_delta，实得 %q", got)
	}
}
