package bianque

import (
	"context"

	session "git.enjoye.top/enjoydream/bianque/biz/model/session"
	"github.com/cloudwego/hertz/pkg/app"
	ekiterrors "github.com/oekit/pkg/errors"
)

// cases 域 handler（LoopForge 对齐：每域一个 handler，路由薄壳留在 bianque_api.go 保 hz update 不被吞）。
type casesHandlers struct{}

func (casesHandlers) GetCaseReport(ctx context.Context, c *app.RequestContext) {
	var req session.GetCaseReportReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	view, verr := parseReportView(c)
	if verr != nil {
		failCoded(ctx, c, verr)
		return
	}
	// 报告按会话归属守卫（此前完全绕过隔离：枚举 case_id 可读任意终态报告）。
	ok, err := deps.Sessions.CanViewCase(ctx, req.CaseID, viewerOf(c))
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	if !ok {
		failCoded(ctx, c, ekiterrors.NewForbiddenError("无权访问该案例报告"))
		return
	}
	report, err := deps.Sessions.ReportByCase(ctx, req.CaseID, view)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	// 不能用 c.String：hertz 的 String 渲染无条件覆写 Content-Type 为 text/plain。
	c.Data(200, "text/markdown; charset=utf-8", []byte(report))
}
