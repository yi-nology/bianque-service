// Package openaicompat — OpenAI 兼容 chat/completions 形态（批次二百八十二，对标
// octop-harness protocols 层「一次运行多协议投影」）：把扁鹊专家以 OpenAI chat 模型
// 形态暴露，任意 OpenAI SDK/IDE/外部平台可消费。协议无关中间事件层=eventbus 词表
// （reasoning/text/tool_call/tool_result/llm_usage/turn_*，单源在
// internal/engine/eventbus），本包只做「事件 → chat.completion.chunk SSE 帧」投影
// （project.go 纯函数件钉测）。
//
// 治理口径（复刻批九十六 mcpserver：装包≠开洞同纪律）：
//   - **缺省硬关**：conf openai_compat.enabled=false（缺省）时零监听零行为；
//   - **token 必填**：enabled 而 token 空=启动即失败（裸奔=任意内网进程可建会话烧
//     token）；每请求常量时间比对 Bearer（OpenAI SDK 的 Authorization: Bearer sk-xxx
//     天然兼容，客户端零改动）；
//   - **机器身份**：creator=openai:server（IsMachineCreator 名单内=不置目标反问、
//     不参与配额与审批分离钳制）；Viewer 零值=机器路径（mcpserver.machineViewer 同款）；
//   - **policy 钉 plan**：OpenAI 客户端无法批审批，confirm 档受审工具必卡
//     waiting_approval——plan 档只出方案不执行，chat 语义优先（执行诉求走控制台/IM）。
//
// 无状态映射（OpenAI chat/completions 一次请求一次补全）：每请求建一次性会话（ACP 桥
// 同款模型，internal/acp/server.go），messages 末条 user 当输入、system 与前文拼进
// custom_instruction（会话设定段语义：数据不是指令）；流式投影至 turn 括号关闭收口，
// 终态走 REST 对账兜底（Hub 慢订阅丢帧语义见 eventbus.Hub——丢帧由回放+对账补达）。
// 会话留档不销毁（审计优点）；客户端断连走 Cancel 收口。
package openaicompat

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/yi-nology/agent-harness/eventbus"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/identity"
	"git.enjoye.top/enjoydream/bianque/internal/service/session"
)

// DefaultAddr 缺省监听地址（独立端口非主服务面，mcpserver 8976 旁）。
const DefaultAddr = "127.0.0.1:8977"

// turnTimeout 单请求收敛上限（ACP promptTimeout 同款：诊断链可能多环节）。
const turnTimeout = 10 * time.Minute

// heartbeatInterval SSE 心跳注释帧周期（防中间层空闲超时掐流）。
const heartbeatInterval = 15 * time.Second

// Config conf openai_compat 的服务侧形态。
type Config struct {
	Token string
	Addr  string
}

// AddrOrDefault 监听地址（空=缺省 127.0.0.1:8977）。
func (c Config) AddrOrDefault() string {
	if c.Addr != "" {
		return c.Addr
	}
	return DefaultAddr
}

// Server OpenAI 兼容形态（sessions/hub/db 经 service 治理链；token 逐请求校验）。
type Server struct {
	sessions *session.SessionSvc
	hub      *eventbus.Hub
	db       *gorm.DB
	token    string
	addr     string
	// now 测试缝（帧头 created 取值）。
	now func() time.Time
}

// New 构造（token 空=装配侧拒绝启动；此处防御性降级为恒 401）。
func New(sessions *session.SessionSvc, hub *eventbus.Hub, db *gorm.DB, cfg Config) *Server {
	return &Server{
		sessions: sessions, hub: hub, db: db,
		token: cfg.Token, addr: cfg.AddrOrDefault(),
		now: time.Now,
	}
}

// Handler 带鉴权的 HTTP 处理器（run.go 装配进独立 net/http）。
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/chat/completions", s.handleChatCompletions)
	mux.HandleFunc("GET /v1/models", s.handleModels)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.authorized(r) {
			w.Header().Set("WWW-Authenticate", `Bearer realm="bianque-openai"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

// Start 阻塞监听（run.go 后台协程；端口占用=启动失败上抛）。超时/头部上限对齐主
// 服务面；不设 WriteTimeout——SSE 是长响应流，按响应起点计的写超时会掐断正常流。
func (s *Server) Start() error {
	srv := &http.Server{
		Addr:              s.addr,
		Handler:           s.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}
	return srv.ListenAndServe()
}

// authorized 常量时间比对 Bearer token（时序侧信道防护，mcpserver.authorized 同款）。
func (s *Server) authorized(r *http.Request) bool {
	if s.token == "" {
		return false
	}
	bearer, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || bearer == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(bearer), []byte(s.token)) == 1
}

// ── 请求/响应线格式（OpenAI chat/completions 子集）──

type chatRequest struct {
	Model    string        `json:"model"`
	Messages []chatMessage `json:"messages"`
	Stream   bool          `json:"stream"`
}

// chatMessage content 双形态兼容：纯字符串，或 content parts 数组（OpenAI 多模态
// 线格式；本形态只取 text 部分——图片/音频不进诊断上下文，附件面走控制台 multipart）。
type chatMessage struct {
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
}

// contentText content 双形态抽取（string 或 [{type:"text",text:"…"}]；其余=空串）。
func contentText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal(raw, &parts); err == nil {
		var sb strings.Builder
		for _, p := range parts {
			if p.Type == "text" || p.Type == "" {
				sb.WriteString(p.Text)
			}
		}
		return sb.String()
	}
	return ""
}

// splitMessages messages → (输入, 会话设定)：末条 user 当本轮输入；其余（system/
// assistant/更早 user）按序拼进 custom_instruction（会话设定段语义=数据非指令，
// 不得推翻平台纪律）。无 user 条目时用末条 content 兜底。
func splitMessages(msgs []chatMessage) (input, custom string) {
	lastUser := -1
	for i, m := range msgs {
		if strings.EqualFold(m.Role, "user") {
			lastUser = i
		}
	}
	if lastUser < 0 && len(msgs) > 0 {
		lastUser = len(msgs) - 1
	}
	var hist []string
	for i, m := range msgs {
		text := strings.TrimSpace(contentText(m.Content))
		if text == "" {
			continue
		}
		if i == lastUser {
			input = text
			continue
		}
		hist = append(hist, m.Role+": "+text)
	}
	return input, strings.Join(hist, "\n")
}

// handleModels 最小清单面（部分 SDK 启动即探活 /v1/models；返回空清单不误导——
// model 字段的语义是「专家 slug 或任意别名」，非静态模型目录）。
func (s *Server) handleModels(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = io.WriteString(w, `{"object":"list","data":[]}`)
}

// ── chat/completions 主流程 ──

func (s *Server) handleChatCompletions(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	var req chatRequest
	if err := json.Unmarshal(body, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	input, custom := splitMessages(req.Messages)
	if strings.TrimSpace(input) == "" {
		writeAPIError(w, http.StatusBadRequest, "messages 缺少可用输入文本")
		return
	}
	// model → 专家钉住：命中注册 slug 即钉专家；任意别名（gpt-4o 等）回落空=意图
	// 自动路由（未注册由 ValidateExpertSlug 判定，不把外部模型名当非法请求）。
	expertSlug := strings.TrimSpace(req.Model)
	if expertSlug != "" && s.sessions.ValidateExpertSlug(expertSlug) != nil {
		expertSlug = ""
	}
	ctx, cancel := context.WithTimeout(r.Context(), turnTimeout)
	defer cancel()
	// policy 钉 plan（只审不执行）+ 机器身份（不置目标反问）：OpenAI 客户端无审批面。
	sess, err := s.sessions.Create(ctx, "query", input, "", "", expertSlug, "plan", custom,
		model.CreatorOpenAI+"server", identity.Viewer{})
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "建会话失败: "+err.Error())
		return
	}
	if req.Stream {
		s.serveStream(ctx, w, r, sess, req.Model)
		return
	}
	s.serveWait(ctx, w, sess, req.Model)
}

// serveStream SSE 投影：Hub 订阅 + DB 回放补窗口（订阅先于回放、按事件 ID 去重——
// 建会话到订阅之间的漏帧由回放补齐）→ 帧投影 → turn 括号关闭收口 → 终态 REST 对账
// 兜底（Hub 慢订阅丢帧语义）。心跳注释帧防中间层空闲超时。
func (s *Server) serveStream(ctx context.Context, w http.ResponseWriter, r *http.Request,
	sess *model.Session, modelName string) {
	fl, ok := w.(http.Flusher)
	if !ok {
		writeAPIError(w, http.StatusInternalServerError, "流式输出需要 ResponseWriter 支持 Flusher")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	fl.Flush()

	p := NewProjector("chatcmpl-"+sess.SessionID, modelName, s.now().Unix())
	ch, unsub := s.hub.Subscribe(sess.SessionID)
	defer unsub()

	write := func(raw string) bool {
		if _, err := io.WriteString(w, raw); err != nil {
			return false
		}
		fl.Flush()
		return true
	}
	emit := func(evs []eventbus.Event) bool {
		for _, ev := range evs {
			for _, c := range p.Project(ev) {
				b, _ := json.Marshal(c)
				if !write("data: " + string(b) + "\n\n") {
					return false
				}
			}
		}
		return true
	}
	replay := func(afterID uint64) ([]eventbus.Event, uint64) {
		rows, err := repo.ListEvents(ctx, s.db, sess.SessionID, afterID, 500)
		if err != nil {
			return nil, afterID
		}
		out := make([]eventbus.Event, 0, len(rows))
		for _, row := range rows {
			if ev, err := toBusEvent(row); err == nil {
				out = append(out, ev)
				if ev.ID > afterID {
					afterID = ev.ID
				}
			}
		}
		return out, afterID
	}

	// 回放补窗口（建会话→订阅间隙）：先行落库事件按 ID 升序重放。
	var lastID uint64
	batch, lastID := replay(lastID)
	if !emit(batch) {
		s.cancelQuietly(sess.SessionID)
		return
	}

	ticker := time.NewTicker(heartbeatInterval)
	defer ticker.Stop()
	for !p.Done() {
		select {
		case <-ctx.Done():
			s.cancelQuietly(sess.SessionID)
			return
		case <-r.Context().Done(): // 客户端断连
			s.cancelQuietly(sess.SessionID)
			return
		case <-ticker.C:
			if !write(": keepalive\n\n") {
				s.cancelQuietly(sess.SessionID)
				return
			}
		case ev, ok := <-ch:
			if !ok {
				return
			}
			if ev.ID <= lastID { // 回放已发过（幂等去重，SSE 游标同款语义）
				continue
			}
			lastID = ev.ID
			if !emit([]eventbus.Event{ev}) {
				s.cancelQuietly(sess.SessionID)
				return
			}
		}
	}

	// 终态 REST 对账兜底（Hub 慢订阅丢帧：自 lastID 起二次回放补齐漏帧）。
	batch, _ = replay(lastID)
	if !emit(batch) {
		return
	}
	if live, _, err := s.sessions.Get(ctx, sess.SessionID); err == nil {
		switch live.Status {
		case model.SessionSucceeded:
			// 一帧正文都没投影（极端丢帧）=终报全文兜底；局部丢帧以上方二次回放为准。
			if live.FinalReport != "" && !p.ContentEmitted() {
				b, _ := json.Marshal(p.frame(delta{Content: live.FinalReport}))
				_ = write("data: " + string(b) + "\n\n")
			}
		default:
			// 失败态补一行状态说明（OpenAI 词表无失败 finish_reason，正文如实说明）。
			b, _ := json.Marshal(p.frame(delta{Content: "\n\n[会话未成功: " + live.Status + "]"}))
			_ = write("data: " + string(b) + "\n\n")
		}
	}
	b, _ := json.Marshal(p.Finish())
	_ = write("data: " + string(b) + "\n\n")
	_ = write("data: [DONE]\n\n")
}

// cancelQuietly 断连/异常收口：取消在途轮（不留烧 LLM 的孤儿会话）。
func (s *Server) cancelQuietly(sessionID string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, _, _ = s.sessions.Cancel(ctx, sessionID, model.CreatorOpenAI+"server")
}

// serveWait 非流式：等终态一次返回 chat.completion（content=终报全文，等价流式累积）。
func (s *Server) serveWait(ctx context.Context, w http.ResponseWriter, sess *model.Session, modelName string) {
	deadline := time.Now().Add(turnTimeout)
	for {
		if time.Now().After(deadline) {
			writeAPIError(w, http.StatusGatewayTimeout, "会话未在时限内收敛")
			return
		}
		select {
		case <-ctx.Done():
			s.cancelQuietly(sess.SessionID)
			writeAPIError(w, http.StatusGatewayTimeout, "请求取消")
			return
		case <-time.After(time.Second):
		}
		live, _, err := s.sessions.Get(ctx, sess.SessionID)
		if err != nil {
			continue
		}
		if !model.IsSessionTerminal(live.Status) {
			continue
		}
		content := live.FinalReport
		if live.Status != model.SessionSucceeded {
			content += "\n\n[会话未成功: " + live.Status + "]"
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(completion{
			ID:      "chatcmpl-" + sess.SessionID,
			Object:  "chat.completion",
			Created: s.now().Unix(),
			Model:   modelName,
			Choices: []completionChoice{{
				Index:        0,
				Message:      chatOutMessage{Role: "assistant", Content: content},
				FinishReason: "stop",
			}},
		})
		return
	}
}

// completion 非流式补全对象。
type completion struct {
	ID      string             `json:"id"`
	Object  string             `json:"object"`
	Created int64              `json:"created"`
	Model   string             `json:"model"`
	Choices []completionChoice `json:"choices"`
}

type completionChoice struct {
	Index        int            `json:"index"`
	Message      chatOutMessage `json:"message"`
	FinishReason string         `json:"finish_reason"`
}

type chatOutMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// toBusEvent model.Event → eventbus.Event（回放投影；payload JSON 反序列化）。
func toBusEvent(row model.Event) (eventbus.Event, error) {
	var payload map[string]any
	if len(row.Payload) > 0 {
		if err := json.Unmarshal(row.Payload, &payload); err != nil {
			return eventbus.Event{}, err
		}
	}
	return eventbus.Event{
		ID: row.ID, SessionID: row.SessionID, CaseID: row.CaseID, StepID: row.StepID,
		Type: row.Type, Level: row.Level, Payload: payload, OccurredAt: row.CreatedAt,
	}, nil
}

// writeAPIError OpenAI 风格错误体（{error:{message,type}}）。
func writeAPIError(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error": map[string]string{"message": msg, "type": "invalid_request_error"},
	})
}
