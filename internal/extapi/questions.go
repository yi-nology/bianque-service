package extapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/oekit/pkg/timex"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"github.com/yi-nology/goagent-kernel/eventbus"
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

	// ⭐ 卡在审批闸的会话：追问**不可能推进**（见下），先给出「已有结论 + 闸门说明」。
	//
	// 为什么必须前置处理（2026-10-30 实弹）：会话停在 `waiting_approval` 时，
	// `InjectInput` 走**排队**路（`session_input.go`：运行中会话注入进
	// `bq_session_input` 排队，等本轮成功收尾后由 HandleTask 放行续跑）。
	// 而外部接入面**没有审批面**——钉 plan 档的链跑到处置建议阶段会自提
	// `config_change` 审批（实弹：bq_approval 里有 pending 的 config_change），
	// 没人批 ⇒ 本轮永远收不了尾 ⇒ 排队的追问永远不会被放行。
	// ⇒ 原实现会一路等到超时，返回 **answer="" + report=""**，
	// 挂件只能显示「本轮没有产出文字」——用户明明已经拿到了诊断正文，却什么都看不到。
	//
	// 处置：把**已产出的正文**回吐给他，并如实说明「卡在审批闸、追问已排队」，
	// 而不是让空白当答案。
	if sess.Status == model.SessionWaitingApproval {
		answer := s.producedText(r.Context(), id)
		writeJSON(w, http.StatusOK, AnswerView{
			RunID:    id,
			Question: question,
			Answer:   answer,
			Status:   sess.Status,
			Report:   sess.FinalReport,
			Note:     waitingApprovalNote,
		})
		return
	}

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

// waitingApprovalNote 卡在审批闸时的附注（人话，说明为什么这轮没有新答复）。
const waitingApprovalNote = "本次运行卡在人工审批闸（外部接入面没有审批面，需在扁鹊控制台里批）。" +
	"下面回显的是**本次运行已产出的内容**；你的追问已排队，审批放行后会自动续跑。"

// producedText 从事件流重建该会话**已产出**的正文（text_delta / report_delta 拼接）。
//
// 用途：会话卡在审批闸时定稿报告还没生成（final_report 空），但诊断正文早已
// 通过事件流产出——直接回显它，好过让调用方对着空白发呆。
//
// 只取正文增量帧，不取 reasoning_delta（那是模型的思考过程，不是给用户的答复）。
func (s *Server) producedText(ctx context.Context, sessionID string) string {
	rows, err := repo.ListEvents(ctx, s.db, sessionID, 0, 5000)
	if err != nil {
		return ""
	}
	var sb strings.Builder
	for _, row := range rows {
		if row.Type != eventbus.EventTextDelta && row.Type != eventbus.EventReportDelta {
			continue
		}
		var payload map[string]any
		if len(row.Payload) == 0 {
			continue
		}
		if err := json.Unmarshal(row.Payload, &payload); err != nil {
			continue
		}
		sb.WriteString(payloadText(payload, "text"))
	}
	return strings.TrimSpace(sb.String())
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
		if err := timex.SleepContext(ctx, 150*time.Millisecond); err != nil {
			return AnswerView{RunID: runID, Question: question, TimedOut: true}
		}
	}
}
