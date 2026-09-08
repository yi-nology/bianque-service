// Package handlers Hertz 薄封装：绑定请求 → 调 service → 统一响应 {code,data,message,trace_id}。
package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	hertzsse "git.enjoye.top/enjoydream/ekit/hertz/sse"
	"git.enjoye.top/enjoydream/ekit/network/streamx"
	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/app/server"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/engine/eventbus"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service"
)

// Deps handler 依赖。
type Deps struct {
	DB        *gorm.DB
	Sessions  *service.SessionSvc
	Approvals *service.ApprovalSvc
	Bus       *eventbus.Bus
}

// Register 注册全部 API 路由（PHASE1_PLAN §4.4 七端点）。
func Register(h *server.Hertz, d Deps) {
	g := h.Group("/api/v1")
	g.GET("/sessions", listSessions(d))
	g.POST("/sessions", createSession(d))
	g.GET("/sessions/:id", getSession(d))
	g.POST("/sessions/:id/input", injectInput(d))
	g.GET("/sessions/:id/events", events(d))
	g.GET("/approvals/:id", getApproval(d))
	g.POST("/approvals/:id/decide", decide(d))
	g.GET("/cases/:case_id/report", caseReport(d))
}

func ok(c *app.RequestContext, data any) {
	c.JSON(200, map[string]any{"code": 0, "data": data, "message": "success", "trace_id": traceID(c)})
}

func fail(c *app.RequestContext, status int, msg string) {
	c.JSON(status, map[string]any{"code": status, "data": nil, "message": msg, "trace_id": traceID(c)})
}

func traceID(c *app.RequestContext) string {
	if v := c.GetString("trace_id"); v != "" {
		return v
	}
	return string(c.GetHeader("X-Trace-Id"))
}

func mapErr(c *app.RequestContext, err error) {
	switch {
	case errors.Is(err, repo.ErrNotFound):
		fail(c, 404, err.Error())
	case errors.Is(err, service.ErrConflict):
		fail(c, 409, err.Error())
	default:
		fail(c, 400, err.Error())
	}
}

type createReq struct {
	Entry string `json:"entry"`
	Input string `json:"input"`
	Host  string `json:"host"`
}

func listSessions(d Deps) app.HandlerFunc {
	return func(ctx context.Context, c *app.RequestContext) {
		list, err := repo.ListSessions(ctx, d.DB, 20)
		if err != nil {
			mapErr(c, err)
			return
		}
		ok(c, map[string]any{"sessions": list})
	}
}

func createSession(d Deps) app.HandlerFunc {
	return func(ctx context.Context, c *app.RequestContext) {
		var req createReq
		if err := c.BindJSON(&req); err != nil {
			fail(c, 400, "请求体非法: "+err.Error())
			return
		}
		sess, err := d.Sessions.Create(ctx, req.Entry, req.Input, req.Host)
		if err != nil {
			mapErr(c, err)
			return
		}
		ok(c, sess)
	}
}

func getSession(d Deps) app.HandlerFunc {
	return func(ctx context.Context, c *app.RequestContext) {
		sess, steps, err := d.Sessions.Get(ctx, c.Param("id"))
		if err != nil {
			mapErr(c, err)
			return
		}
		ok(c, map[string]any{"session": sess, "steps": steps})
	}
}

func injectInput(d Deps) app.HandlerFunc {
	return func(ctx context.Context, c *app.RequestContext) {
		var req struct {
			Text string `json:"text"`
		}
		if err := c.BindJSON(&req); err != nil {
			fail(c, 400, "请求体非法: "+err.Error())
			return
		}
		sess, err := d.Sessions.InjectInput(ctx, c.Param("id"), req.Text)
		if err != nil {
			mapErr(c, err)
			return
		}
		ok(c, sess)
	}
}

// events SSE：先回放 bq_event（after 游标），再订阅 progress.Bus 实时推送；15s 心跳。
func events(d Deps) app.HandlerFunc {
	return func(ctx context.Context, c *app.RequestContext) {
		sessionID := c.Param("id")
		after, _ := strconv.ParseUint(c.Query("after"), 10, 64)

		stream := hertzsse.NewStream(c)
		sink := streamx.NewSSESinkFromFuncs(stream.Send, stream.SendRaw, stream.KeepAlive, stream.Close)

		emit := func(ev eventbus.Event) {
			data, _ := json.Marshal(ev)
			_ = sink.Emit(ctx, streamx.Event{ID: strconv.FormatUint(ev.ID, 10), Type: ev.Type, Data: json.RawMessage(data)})
		}
		// 回放历史事件（含 payload：刷新后审批卡片可由历史 approval_requested 恢复）。
		if history, err := repo.ListEvents(ctx, d.DB, sessionID, after, 500); err == nil {
			for _, e := range history {
				var payload map[string]any
				_ = json.Unmarshal(e.Payload, &payload)
				emit(eventbus.Event{ID: e.ID, SessionID: e.SessionID, CaseID: e.CaseID,
					Type: e.Type, Level: e.Level, Payload: payload, OccurredAt: e.CreatedAt})
			}
		}
		// 实时订阅（过滤本会话）。
		watchCtx, cancel := context.WithCancel(context.Background())
		defer cancel()
		ch, stop := d.Bus.Subscribe(watchCtx)
		defer stop()
		keep := time.NewTicker(15 * time.Second)
		defer keep.Stop()

		for {
			select {
			case <-ctx.Done():
				_ = sink.Close()
				return
			case <-keep.C:
				if err := sink.Emit(ctx, streamx.Event{Type: "keepalive"}); err != nil {
					_ = sink.Close()
					return
				}
			case ev := <-ch:
				if ev.SessionID != sessionID || ev.ID <= after {
					continue
				}
				if err := sink.Emit(ctx, streamx.Event{ID: strconv.FormatUint(ev.ID, 10), Type: ev.Type, Data: mustJSON(ev)}); err != nil {
					_ = sink.Close()
					return
				}
			}
		}
	}
}

func getApproval(d Deps) app.HandlerFunc {
	return func(ctx context.Context, c *app.RequestContext) {
		a, err := d.Approvals.Get(ctx, c.Param("id"))
		if err != nil {
			mapErr(c, err)
			return
		}
		// 不回显 decide_token_hash（安全）。session_id 供 IM 卡片决策回链定位会话。
		ok(c, map[string]any{
			"approval_id": a.ApprovalID, "case_id": a.CaseID, "session_id": a.SessionID, "status": a.Status,
			"request_type": a.RequestType, "risk_level": a.RiskLevel,
			"llm_risk_assessment": a.LLMRiskAssessment, "plan_report": a.PlanReport,
			"expires_at": a.ExpiresAt, "l4_first_at": a.L4FirstAt,
			"decided_by": a.DecidedBy, "decision_note": a.DecisionNote,
			"decided_at": a.DecidedAt,
		})
	}
}

func decide(d Deps) app.HandlerFunc {
	return func(ctx context.Context, c *app.RequestContext) {
		var req struct {
			Decision      string `json:"decision"`
			Operator      string `json:"operator"`
			Note          string `json:"note"`
			ConfirmPhrase string `json:"confirm_phrase"` // L4 双确认短语
		}
		if err := c.BindJSON(&req); err != nil {
			fail(c, 400, "请求体非法: "+err.Error())
			return
		}
		if req.Operator == "" {
			req.Operator = "interactive-user"
		}
		okDecided, err := d.Approvals.Decide(ctx, c.Param("id"), req.Decision, req.Operator, req.Note, req.ConfirmPhrase)
		if err != nil {
			mapErr(c, err)
			return
		}
		if !okDecided {
			fail(c, 409, "审批单已被决策或已过期（条件更新零行）")
			return
		}
		ok(c, map[string]any{"status": req.Decision})
	}
}

func caseReport(d Deps) app.HandlerFunc {
	return func(ctx context.Context, c *app.RequestContext) {
		report, err := d.Sessions.ReportByCase(ctx, c.Param("case_id"))
		if err != nil {
			mapErr(c, err)
			return
		}
		c.Header("Content-Type", "text/markdown; charset=utf-8")
		c.String(200, report)
	}
}

func mustJSON(v any) json.RawMessage {
	data, err := json.Marshal(v)
	if err != nil {
		return json.RawMessage("{}")
	}
	return data
}
