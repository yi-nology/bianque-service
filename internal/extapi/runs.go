package extapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/oekit/concurrency/async"

	"github.com/oagentkit/textx/textutil"

	"github.com/oekit/pkg/sse"
	"github.com/oekit/pkg/timex"

	"git.enjoye.top/enjoydream/bianque/internal/engine/events"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"github.com/yi-nology/goagent-kernel/eventbus"
)

// maxReportChars 运行视图里的报告裁剪上限（字节）；完整报告走 /report 端点。
// 裁剪**必须**同时置 ReportTruncated——静默截断=调用方误以为拿到了全文。
const maxReportChars = 32000

// heartbeatInterval SSE 心跳注释帧周期（防中间层空闲超时掐流）。与上游缺省
// （pkg/sse.DefaultHeartbeat=15s）同值——仍显式传 WithHeartbeat：契约是「实际生效
// 值写在装配点」，改上游缺省不该静默改本仓行为。
const heartbeatInterval = 15 * time.Second

// handleRun 运行态快照（状态 / 当前环节 / 环节清单 / 报告 / 用量成本）。
func (s *Server) handleRun(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "缺少 run id"})
		return
	}
	sess, steps, err := s.sessions.Get(r.Context(), id)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.buildView(sess, steps))
}

// handleReport 定稿报告（全文；不受运行视图的裁剪上限约束）。
func (s *Server) handleReport(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "缺少 run id"})
		return
	}
	sess, _, err := s.sessions.Get(r.Context(), id)
	if err != nil {
		writeErr(w, err)
		return
	}
	// ⭐ 同 buildView 口径：运行中会话的 final_report 是**上一轮**的结论
	// （终态续跑不清终报，新轮终报待本轮收尾才写）⇒ 不返给调用方当本轮报告。
	report := sess.FinalReport
	if !model.IsSessionTerminal(sess.Status) {
		report = ""
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"run_id": sess.SessionID,
		"status": sess.Status,
		"report": report,
	})
}

// handleEvents 事件流（SSE，带游标 after）——应答器内核 = pkg/sse.Responder
// （pkg#483 下沉后批次五百六十九收编）：响应头四件套 / 订阅先于回放 / 按事件 ID
// 幂等跳帧 / 心跳注释帧 / 断开即退订全在上游；本仓只留两块适配：
//   - 白名单（toFrame）：只放行正文与状态类事件，工具原始输出不外放；
//   - 游标来源：对外契约是 `?after=` 查询参数（挂件既有形态），先落到
//     Last-Event-ID 头再交给上游应答器（EventSource 重连口径同源）。
//
// `?body=report`（挂件缺省形态）：正文增量只放行 report_delta（各环节的
// text_delta 是模型中间输出——多环节链里是逐份原始报告 JSON，拼进气泡=噪声），
// 最终报告本身仍由 report_delta 逐段产出、终态再以 REST 对账。
//
// 回放必须**翻页取尽**（2026-11-25 实弹）：ListEvents 是 ASC+limit，单页 500 条
// 对长链（reasoning/text 动辄上千条）会在回放阶段截断——末段 report_delta 与
// turn_ended 永远到不了挂件，气泡停在「运行中」。按末条 ID 续取直到不足一页。
//
// 跨副本注意：eventbus.Hub 是**进程内**广播 ⇒ 本副本之外的编排事件收不到；
// 因此「终态」以 REST 对账（会话状态）为准，事件流只管正文增量。
func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "缺少 run id"})
		return
	}
	// 存在性校验：不存在就 404，别挂一条永远空的流（调用方会一直等）。
	if _, _, err := s.sessions.Get(r.Context(), id); err != nil {
		writeErr(w, err)
		return
	}
	after := uint64(0)
	if v := strings.TrimSpace(r.URL.Query().Get("after")); v != "" {
		n, err := strconv.ParseUint(v, 10, 64)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "after 不是合法的事件游标"})
			return
		}
		after = n
	}
	// body=report：只放行最终报告增量（挂件形态）；缺省 text_delta+report_delta 全放。
	bodyMode := strings.TrimSpace(r.URL.Query().Get("body")) == "report"
	r.Header.Set("Last-Event-ID", strconv.FormatUint(after, 10))

	responder := sse.NewResponder(
		&runEventSource{hub: s.hub, runID: id, bodyMode: bodyMode},
		func(ctx context.Context, cursor uint64) []sse.Event {
			var out []sse.Event
			for {
				rows, err := repo.ListEvents(ctx, s.db, id, cursor, replayPageSize)
				if err != nil {
					return out // 回放失败不掐流：实时面照常（与既有语义一致）
				}
				if len(rows) == 0 {
					return out
				}
				for _, row := range rows {
					ev, err := toBusEvent(row)
					if err != nil {
						continue
					}
					if frame := toSSEFrame(ev, bodyMode); frame != nil {
						out = append(out, *frame)
					}
				}
				if len(rows) < replayPageSize {
					return out
				}
				cursor = rows[len(rows)-1].ID
				if len(out) >= replayMaxFrames { // 防单连接回放无界（正常长链远低于此值）
					return out
				}
			}
		},
		sse.WithHeartbeat(heartbeatInterval),
	)
	responder.ServeHTTP(w, r)
}

const (
	// replayPageSize 回放单页条数（DB 查询批大小，不是回放上限）。
	replayPageSize = 500
	// replayMaxFrames 单连接回放帧数上限（防御性上限；一条长链通常 < 3k 条）。
	replayMaxFrames = 20000
)

// runEventSource pkg/sse.Source 适配：把内核 Hub 的按运行订阅包成
// 上游应答器要求的 (chan sse.Event, 退订)。白名单过滤在适配层做——
// 被滤掉的事件不产生帧（与既有「onFrame 返回 nil 即跳过」同语义）。
type runEventSource struct {
	hub      *eventbus.Hub
	runID    string
	bodyMode bool
}

// Subscribe 订阅实时面并转成 sse.Event 通道。
//
// ⚠️ 退订必须能**停住桥 goroutine**：内核 eventbus.Hub 的 unsub 只把 channel
// 从订阅表摘掉，**不 close**（它与 pkg/sse.Hub 的语义不同）——照搬「range ch
// 直到关闭」会让每条 SSE 连接泄漏一个永久阻塞的 goroutine（客户端断开后
// responder 停止读 out，桥 goroutine 卡在发送上永不退出）。故桥自持 done：
// 退订关 done，桥在「取事件」与「发帧」两处都受它约束。
func (s *runEventSource) Subscribe() (<-chan sse.Event, func()) {
	ch, unsubBus := s.hub.Subscribe(s.runID)
	out := make(chan sse.Event, sse.DefaultSubscriberBuffer)
	done := make(chan struct{})
	async.GoSafeLabeled("extapi.runs.subscribe", func() {
		defer close(out)
		for {
			select {
			case <-done:
				return
			case ev, ok := <-ch:
				if !ok {
					return
				}
				frame := toSSEFrame(ev, s.bodyMode)
				if frame == nil {
					continue
				}
				select {
				case out <- *frame:
				case <-done:
					return
				}
			}
		}
	})
	var once sync.Once
	return out, func() {
		once.Do(func() {
			close(done)
			unsubBus()
		})
	}
}

// toSSEFrame 内核事件 → 上游帧（白名单同 toFrame；空 = 不外放）。
func toSSEFrame(ev eventbus.Event, bodyMode bool) *sse.Event {
	frame := toFrame(ev, bodyMode)
	if frame == nil {
		return nil
	}
	b, err := json.Marshal(frame)
	if err != nil {
		return nil
	}
	return &sse.Event{ID: ev.ID, Type: frame.Type, Data: string(b)}
}

// buildView 运行视图（会话 + 环节 → 线上格式）。
func (s *Server) buildView(sess *model.Session, steps []model.CaseStep) RunView {
	if sess == nil {
		return RunView{}
	}
	v := RunView{
		RunID:            sess.SessionID,
		CaseID:           sess.CaseID,
		Workflow:         sess.PinnedExpert,
		Status:           sess.Status,
		CurrentStep:      sess.CurrentStep,
		Title:            sess.Title,
		Host:             sess.Host,
		Cluster:          sess.Cluster,
		PromptTokens:     sess.PromptTokens,
		CompletionTokens: sess.CompletionTokens,
		LLMCalls:         sess.LLMCalls,
		CostUSD:          sess.CostUSD,
	}
	if !sess.CreatedAt.IsZero() {
		v.CreatedAt = sess.CreatedAt.UTC().Format(time.RFC3339)
		v.ElapsedMS = max(sess.UpdatedAt.Sub(sess.CreatedAt).Milliseconds(), 0)
	}
	if !sess.UpdatedAt.IsZero() {
		v.UpdatedAt = sess.UpdatedAt.UTC().Format(time.RFC3339)
	}
	// ⭐ 只在**终态**返回终报（2026-10-30 实弹）：运行中会话的 final_report 是
	// **上一轮**的结论（终态续跑不清终报，新轮的终报要等本轮成功收尾才写）⇒
	// 把它当本轮结论返给挂件会误导（「会话已失败」而实际正在跑）。
	//
	// 终态会话的终报照常返回（那才是本轮的结论）。
	if model.IsSessionTerminal(sess.Status) && sess.FinalReport != "" {
		r := sess.FinalReport
		if cut, truncated := textutil.TruncBytes(r, maxReportChars); truncated {
			r = cut
			v.ReportTruncated = true
		}
		v.Report = r
	}
	for _, st := range steps {
		sv := StepView{
			Seq:    st.Seq,
			Agent:  st.AgentSlug,
			Type:   st.StepType,
			Status: st.Status,
			Error:  st.Error,
		}
		if st.StartedAt != nil {
			sv.StartedAt = st.StartedAt.UTC().Format(time.RFC3339)
		}
		if st.FinishedAt != nil {
			sv.FinishedAt = st.FinishedAt.UTC().Format(time.RFC3339)
		}
		v.Steps = append(v.Steps, sv)
	}
	return v
}

// waitRunView 同步等待运行到终态（轮询对账：跨副本也能收敛——事件流是进程内广播，
// 终态判定一律走会话状态）。
//
// 返回 (视图, 是否到终态)。到终态=false 时视图仍是当前态（调用方可拿 run_id 续看）。
func (s *Server) waitRunView(ctx context.Context, sessionID string, timeout time.Duration) (RunView, bool) {
	deadline := s.now().Add(timeout)
	for {
		sess, steps, err := s.sessions.Get(ctx, sessionID)
		if err == nil && sess != nil {
			if model.IsSessionTerminal(sess.Status) {
				return s.buildView(sess, steps), true
			}
		}
		if !s.now().Before(deadline) {
			if sess == nil {
				return RunView{RunID: sessionID}, false
			}
			return s.buildView(sess, steps), false
		}
		if err := timex.SleepContext(ctx, 400*time.Millisecond); err != nil {
			return RunView{RunID: sessionID}, false
		}
	}
}

// toFrame 事件 → 线上帧（**白名单**：只放行正文与状态类事件）。
//
// 放行判定走 events.AllowExtAPIFrame 单源（批C2）：报告四帧（turn_started/
// report_delta/step_finished/turn_ended）恒放行，text_delta 仅缺省形态放行
// （body=report 跳过各环节的模型中间输出——多环节链里是原始报告 JSON 片段，
// 挂件气泡只应呈现「终态答案」），tool_call/tool_result 等其余一概拦下——
// 工具原始输出可能含主机细节与采集数据，外部接入面是「工作流结论」面，
// 不是「原始工具日志」面。帧面收录只有 internal/engine/events 一张表，
// 与主 API frames=report 同源，不再各写各的 switch。
//
// 取页后过滤口径（批C2，评审 I-1 现场结论）：本仓回放是**翻页取尽**循环
// （500/页按末条 ID 续取直到不足一页），不是单窗语义——密集单类型带不会
// 造成「窗内零白名单帧」的假放尽，取页后过滤等价于全量拉取后内存过滤；
// replayMaxFrames（20000 帧）是既有防御上限兜底。repo 级 WHERE type IN
// 白名单下推留待后续批次（纯省拉取的优化，语义不变）。
func toFrame(ev eventbus.Event, bodyMode bool) *EventFrame {
	if !events.AllowExtAPIFrame(ev.Type, bodyMode) {
		return nil
	}
	switch ev.Type {
	case eventbus.EventTurnStarted:
		return &EventFrame{Type: ev.Type}
	case eventbus.EventTextDelta, eventbus.EventReportDelta:
		return &EventFrame{Type: ev.Type, Text: payloadText(ev.Payload, "text"), Agent: payloadText(ev.Payload, "agent")}
	case eventbus.EventStepFinished:
		return &EventFrame{Type: ev.Type, Agent: payloadText(ev.Payload, "agent"), StepStatus: payloadText(ev.Payload, "status")}
	case eventbus.EventTurnEnded:
		return &EventFrame{Type: ev.Type, Status: payloadText(ev.Payload, "status")}
	}
	return nil
}

// payloadText 载荷取文本（缺键/非字符串=空串）。
func payloadText(payload map[string]any, key string) string {
	if payload == nil {
		return ""
	}
	if v, ok := payload[key].(string); ok {
		return v
	}
	return ""
}

// toBusEvent 事件行 → 事件（载荷 JSON 解包）。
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
