package extapi

import (
	"context"
	"net/http"
	"strings"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"github.com/yi-nology/agent-harness/eventbus"
)

// handleQuestion 在同一工作流会话上二次提问。
//
// ⭐ 语义钉死：走 session.SessionSvc.InjectInput —— **同会话续跑**（终态重开）/
// 排队（运行中）/ 接管（不启用）。因此本轮看到的是「**基于这次工作流已有结论**」
// 的答复：链的节点历史、采集到的事实、记忆召回全部在同一会话里。
//
// 另起会话的实现（新建 run）会让这些上下文全部丢失——那不是「基于工作流二次提问」，
// 是「重新问一遍」，两者不可混用。
func (s *Server) handleQuestion(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "缺少 run id"})
		return
	}
	var req QuestionRequest
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, err)
		return
	}
	question := strings.TrimSpace(req.Question)
	if question == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "question 必填"})
		return
	}
	sess, _, err := s.sessions.Get(r.Context(), id)
	if err != nil {
		writeErr(w, err)
		return
	}
	// 提问前的快照：用来区分「本轮新产出的报告」与「上一轮遗留的旧报告」。
	// （终态续跑**不清** final_report——若不比对，会把上一轮的报告当成这轮的答复。）
	preReport := sess.FinalReport
	preUpdated := sess.UpdatedAt

	// 订阅先于注入：注入后编排可能立刻起轮，订阅晚一步就丢掉本轮开头。
	ch, unsub := s.hub.Subscribe(id)
	defer unsub()

	got, _, err := s.sessions.InjectInput(r.Context(), id, question, false, machineViewer())
	if err != nil {
		writeErr(w, err)
		return
	}
	if !req.Wait {
		writeJSON(w, http.StatusAccepted, AnswerView{
			RunID:    id,
			Question: question,
			Status:   got.Status,
		})
		return
	}
	writeJSON(w, http.StatusOK, s.waitAnswer(r.Context(), id, question, preReport, preUpdated, ch,
		waitSeconds(req.TimeoutSeconds)))
}

// waitAnswer 等本轮答复（事件增量 + 会话状态对账双通道）。
//
// 终态判定走**会话状态**（UpdatedAt 前进 + 终态）而非只等事件：eventbus.Hub 是
// 进程内广播，多副本部署时本进程收不到他副本的编排事件 ⇒ 只等事件会永远挂着。
func (s *Server) waitAnswer(ctx context.Context, runID, question, preReport string,
	preUpdated time.Time, ch <-chan eventbus.Event, timeout time.Duration) AnswerView {
	deadline := s.now().Add(timeout)
	started := s.now()
	var sb strings.Builder

	for {
		// 事件增量（非阻塞排空：正文帧越快到越好）。
		select {
		case ev, ok := <-ch:
			if !ok {
				ch = nil
				break
			}
			switch ev.Type {
			case eventbus.EventTextDelta, eventbus.EventReportDelta:
				sb.WriteString(payloadText(ev.Payload, "text"))
			}
		default:
		}

		// 状态对账（本轮终态 = 终态且 UpdatedAt 前进过——否则会把「提问前的
		// 旧终态」误判成本轮结束）。
		sess, _, err := s.sessions.Get(ctx, runID)
		if err == nil && sess != nil &&
			model.IsSessionTerminal(sess.Status) && sess.UpdatedAt.After(preUpdated) {
			report := ""
			if sess.FinalReport != "" && sess.FinalReport != preReport {
				report = sess.FinalReport
			}
			answer := strings.TrimSpace(sb.String())
			if answer == "" {
				answer = report
			}
			return AnswerView{
				RunID:     runID,
				Question:  question,
				Answer:    answer,
				Status:    sess.Status,
				Report:    report,
				ElapsedMS: s.now().Sub(started).Milliseconds(),
			}
		}

		if !s.now().Before(deadline) {
			status := ""
			if sess != nil {
				status = sess.Status
			}
			return AnswerView{
				RunID:     runID,
				Question:  question,
				Answer:    strings.TrimSpace(sb.String()),
				Status:    status,
				ElapsedMS: s.now().Sub(started).Milliseconds(),
				TimedOut:  true,
			}
		}
		select {
		case <-ctx.Done():
			return AnswerView{RunID: runID, Question: question, TimedOut: true}
		case <-time.After(150 * time.Millisecond):
		}
	}
}
