package bianque

import (
	"context"
	"encoding/json"

	diagnostics "git.enjoye.top/enjoydream/bianque/biz/model/diagnostics"
	"github.com/cloudwego/hertz/pkg/app"
	mw "github.com/oekit/middleware"
	ekiterrors "github.com/oekit/pkg/errors"

	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"
)

// diagnostics 域 handler（LoopForge 对齐：每域一个 handler，路由薄壳留在 bianque_api.go 保 hz update 不被吞）。
type diagnosticsHandlers struct{}

func (diagnosticsHandlers) GetDiagnosticsBundle(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermDiagnosticsRead) {
		return
	}
	if deps.Diag == nil {
		failCoded(ctx, c, ekiterrors.NewForbiddenError("诊断面未装配"))
		return
	}
	bundle, err := deps.Diag.Bundle(ctx, operatorOf(c))
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	raw, err := json.Marshal(bundle)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &diagnostics.DiagnosticsBundleView{
		GeneratedAt: bundle["generated_at"].(string), Bundle: string(raw),
	})
}
