package bianque

import (
	"context"
	"time"

	feedback "git.enjoye.top/enjoydream/bianque/biz/model/feedback"
	"github.com/cloudwego/hertz/pkg/app"
	mw "github.com/oekit/middleware"

	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"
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
	rows, err := repo.ListFeedback(ctx, deps.DB, int(req.GetLimit()))
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	resp := &feedback.ListFeedbackView{Items: make([]*feedback.FeedbackItemView, 0, len(rows))}
	for _, r := range rows {
		resp.Items = append(resp.Items, &feedback.FeedbackItemView{
			ID: int64(r.ID), SessionID: r.SessionID, CaseID: r.CaseID, Creator: r.Creator,
			Kind: r.Kind, Comment: r.Comment, Report: r.Report,
			CreatedAt: r.CreatedAt.Format(time.RFC3339),
		})
	}
	mw.SuccessResp(c, resp)
}
