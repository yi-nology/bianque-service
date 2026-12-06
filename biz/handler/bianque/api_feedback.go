package bianque

import (
	"context"
	"errors"
	"time"

	feedback "git.enjoye.top/enjoydream/bianque/biz/model/feedback"
	"github.com/cloudwego/hertz/pkg/app"
	mw "github.com/oekit/middleware"

	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// feedback 域 handler（LoopForge 对齐：每域一个 handler，路由薄壳留在 bianque_api.go 保 hz update 不被吞）。
type feedbackHandlers struct{}

func (feedbackHandlers) ListFeedback(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermFeedbackRead) {
		return
	}
	var req feedback.ListFeedbackReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	rows, err := repo.ListFeedback(ctx, deps.DB, int(req.GetLimit()), req.GetStatus())
	if err != nil {
		if errors.Is(err, repo.ErrFeedbackStatusInvalid) {
			codedRespOfStatus(c, 400, "status 非法（open|resolved|dismissed）")
			return
		}
		failCoded(ctx, c, err)
		return
	}
	resp := &feedback.ListFeedbackView{Items: make([]*feedback.FeedbackItemView, 0, len(rows))}
	for i := range rows {
		resp.Items = append(resp.Items, feedbackViewOf(&rows[i]))
	}
	mw.SuccessResp(c, resp)
}

// TriageFeedback 反馈治理（0.11.0 LoopForge triage 对齐）：状态/处理人/备注全量替换。
func (feedbackHandlers) TriageFeedback(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermFeedbackTriage) {
		return
	}
	var req feedback.TriageFeedbackReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	row, err := repo.TriageFeedback(ctx, deps.DB, uint64(req.ID), req.Status, req.Assignee, req.Note, int(req.GetSnoozeHours()))
	if errors.Is(err, repo.ErrFeedbackNotFound) {
		codedRespOfStatus(c, 404, "反馈不存在")
		return
	}
	if errors.Is(err, repo.ErrFeedbackStatusInvalid) {
		codedRespOfStatus(c, 400, "status 非法（open|resolved|dismissed）")
		return
	}
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, feedbackViewOf(row))
}

// feedbackViewOf wire 映射单源（列表/治理响应同形；存量空 status 归一 open）。
func feedbackViewOf(r *model.Feedback) *feedback.FeedbackItemView {
	status := r.Status
	if status == "" {
		status = "open"
	}
	updated := r.UpdatedAt
	if updated.IsZero() {
		updated = r.CreatedAt
	}
	snooze := ""
	if r.SnoozeUntil != nil {
		snooze = r.SnoozeUntil.Format(time.RFC3339)
	}
	return &feedback.FeedbackItemView{
		ID: int64(r.ID), SessionID: r.SessionID, CaseID: r.CaseID, Creator: r.Creator,
		Kind: r.Kind, Comment: r.Comment, Report: r.Report,
		Status: status, Assignee: r.Assignee, TriageNote: r.TriageNote, SnoozeUntil: snooze,
		CreatedAt: r.CreatedAt.Format(time.RFC3339), UpdatedAt: updated.Format(time.RFC3339),
	}
}
