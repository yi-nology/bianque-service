package openaicompat

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/engine/eventbus"
	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func TestContentText(t *testing.T) {
	if got := contentText(json.RawMessage(`"hello"`)); got != "hello" {
		t.Fatalf("string 形态: %q", got)
	}
	parts := `[{"type":"text","text":"a"},{"type":"image_url","image_url":{"url":"x"}},{"type":"text","text":"b"}]`
	if got := contentText(json.RawMessage(parts)); got != "ab" {
		t.Fatalf("parts 形态只取 text: %q", got)
	}
	if got := contentText(json.RawMessage(`{"unexpected":1}`)); got != "" {
		t.Fatalf("未知形态应空串: %q", got)
	}
}

func TestSplitMessages(t *testing.T) {
	msgs := []chatMessage{
		{Role: "system", Content: json.RawMessage(`"你是运维专家"`)},
		{Role: "user", Content: json.RawMessage(`"磁盘满了"`)},
		{Role: "assistant", Content: json.RawMessage(`"已定位到 /var"`)},
		{Role: "user", Content: json.RawMessage(`"怎么清理"`)},
	}
	input, custom := splitMessages(msgs)
	if input != "怎么清理" {
		t.Fatalf("末条 user 应为输入: %q", input)
	}
	if !strings.Contains(custom, "system: 你是运维专家") || !strings.Contains(custom, "user: 磁盘满了") ||
		!strings.Contains(custom, "assistant: 已定位到 /var") {
		t.Fatalf("前文应入会话设定: %q", custom)
	}
	if strings.Contains(custom, "怎么清理") {
		t.Fatalf("输入不应重复入会话设定: %q", custom)
	}
}

func TestSplitMessagesNoUser(t *testing.T) {
	in, _ := splitMessages([]chatMessage{{Role: "assistant", Content: json.RawMessage(`"孤本"`)}})
	if in != "孤本" {
		t.Fatalf("无 user 时末条兜底: %q", in)
	}
}

// TestProjectorSequence 全事件序投影（钉测面）：reasoning→思考字段、text/report→正文、
// usage 累计到末帧、turn_ended 才收口。
func TestProjectorSequence(t *testing.T) {
	p := NewProjector("chatcmpl-sess-1", "gpt-4o", 1700000000)
	if p.Done() || p.ContentEmitted() {
		t.Fatal("初始态应无收口无正文")
	}
	ev := func(typ string, payload map[string]any) eventbus.Event {
		return eventbus.Event{Type: typ, Payload: payload}
	}
	frames := p.Project(ev(eventbus.EventReasoningDelta, map[string]any{"text": "思考"}))
	if len(frames) != 1 || frames[0].Choices[0].Delta.ReasoningContent != "思考" ||
		frames[0].Choices[0].Delta.Content != "" {
		t.Fatalf("reasoning 应走思考字段: %+v", frames)
	}
	frames = p.Project(ev(eventbus.EventTextDelta, map[string]any{"text": "中间答复"}))
	if len(frames) != 1 || frames[0].Choices[0].Delta.Content != "中间答复" {
		t.Fatalf("text 应走正文字段: %+v", frames)
	}
	if !p.ContentEmitted() {
		t.Fatal("正文帧后 ContentEmitted 应真")
	}
	// usage 只累计不外发（float64 形态=JSON 反序列化常态）。
	if frames = p.Project(ev(eventbus.EventLLMUsage, map[string]any{
		"prompt_tokens": float64(10), "completion_tokens": float64(5), "total_tokens": float64(15)})); frames != nil {
		t.Fatalf("usage 不应逐次外发: %+v", frames)
	}
	if frames = p.Project(ev(eventbus.EventReportDelta, map[string]any{"text": "终报正文"})); len(frames) != 1 {
		t.Fatalf("report 应走正文: %+v", frames)
	}
	if p.Done() {
		t.Fatal("turn 未关不应 Done")
	}
	p.Project(ev(eventbus.EventTurnEnded, map[string]any{"status": model.SessionSucceeded, "closed_by": "loop"}))
	if !p.Done() || p.Status() != model.SessionSucceeded {
		t.Fatalf("turn_ended 后应收口: done=%v status=%q", p.Done(), p.Status())
	}
	final := p.Finish()
	if final.Choices[0].FinishReason != "stop" {
		t.Fatalf("收口帧 finish_reason: %+v", final.Choices[0])
	}
	if final.Usage == nil || final.Usage.PromptTokens != 10 || final.Usage.CompletionTokens != 5 ||
		final.Usage.TotalTokens != 15 {
		t.Fatalf("末帧 usage 应为累计值: %+v", final.Usage)
	}
	if final.Object != "chat.completion.chunk" || final.ID != "chatcmpl-sess-1" || final.Model != "gpt-4o" {
		t.Fatalf("帧头三元组: %+v", final)
	}
}

func TestProjectorIgnoresNoise(t *testing.T) {
	p := NewProjector("chatcmpl-x", "m", 1)
	if frames := p.Project(eventbus.Event{Type: eventbus.EventToolCall,
		Payload: map[string]any{"tool": "run_analyzers"}}); frames != nil {
		t.Fatalf("tool_call 应忽略: %+v", frames)
	}
	if frames := p.Project(eventbus.Event{Type: eventbus.EventTextDelta,
		Payload: map[string]any{"text": ""}}); frames != nil {
		t.Fatalf("空正文应忽略: %+v", frames)
	}
	if p.ContentEmitted() {
		t.Fatal("噪音不置正文标记")
	}
}

// TestAuthorized 恒时 Bearer 闸（mcpserver 同口径）：空 token 恒拒、错 token 拒、对 token 过。
func TestAuthorized(t *testing.T) {
	s := New(nil, nil, nil, Config{Token: "sk-secret"})
	req := httptest.NewRequest("POST", "/v1/chat/completions", nil)
	if s.authorized(req) {
		t.Fatal("无头应拒")
	}
	req.Header.Set("Authorization", "Bearer wrong")
	if s.authorized(req) {
		t.Fatal("错 token 应拒")
	}
	req.Header.Set("Authorization", "Bearer sk-secret")
	if !s.authorized(req) {
		t.Fatal("对 token 应过")
	}
	// 空 token（防御态）：恒拒。
	s2 := New(nil, nil, nil, Config{})
	req.Header.Set("Authorization", "Bearer whatever")
	if s2.authorized(req) {
		t.Fatal("空 token 配置应恒拒")
	}
}

// TestHandlerUnauthorized 端点层 401（Handler 闸先于业务）。
func TestHandlerUnauthorized(t *testing.T) {
	s := New(nil, nil, nil, Config{Token: "sk-secret"})
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader("{}")))
	if rec.Code != 401 {
		t.Fatalf("无凭据应 401: %d", rec.Code)
	}
}

// TestToBusEvent 回放转换（payload JSON 反序列化）。
func TestToBusEvent(t *testing.T) {
	row := model.Event{ID: 7, SessionID: "sess-1", Type: eventbus.EventTextDelta,
		Payload: json.RawMessage(`{"text":"hi","seq":1}`), CreatedAt: time.Now()}
	ev, err := toBusEvent(row)
	if err != nil || ev.ID != 7 || payloadText(ev.Payload, "text") != "hi" {
		t.Fatalf("转换失败: %+v %v", ev, err)
	}
}

func TestAddrOrDefault(t *testing.T) {
	if got := (Config{}).AddrOrDefault(); got != DefaultAddr {
		t.Fatalf("缺省地址: %s", got)
	}
	if got := (Config{Addr: "127.0.0.1:9999"}).AddrOrDefault(); got != "127.0.0.1:9999" {
		t.Fatalf("自定义地址: %s", got)
	}
}
