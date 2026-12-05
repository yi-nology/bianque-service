package bianque

import (
	"context"
	"fmt"
	"io"
	"mime"

	artifact "git.enjoye.top/enjoydream/bianque/biz/model/artifact"
	"github.com/cloudwego/hertz/pkg/app"
	ekiterrors "github.com/oekit/pkg/errors"
)

// artifacts 域 handler（LoopForge 对齐：每域一个 handler，路由薄壳留在 bianque_api.go 保 hz update 不被吞）。
type artifactsHandlers struct{}

func (artifactsHandlers) DownloadArtifact(ctx context.Context, c *app.RequestContext) {
	var req artifact.DownloadArtifactReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	content, err := deps.Artifacts.OpenVersion(ctx, req.ArtifactID, int(req.GetVersion()))
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	viewer := viewerOf(c)
	ok, gerr := deps.Sessions.CanView(ctx, content.SessionID, viewer)
	if gerr != nil {
		failSessionCoded(ctx, c, gerr)
		return
	}
	if !ok {
		failCoded(ctx, c, ekiterrors.NewForbiddenError("无权访问该产物"))
		return
	}
	name := fmt.Sprintf("%s.v%d", content.Title, content.Seq)
	if disp := mime.FormatMediaType("attachment", map[string]string{"filename": name}); disp != "" {
		c.Header("Content-Disposition", disp)
	}
	c.Header("Content-Type", "text/plain; charset=utf-8")
	c.Header("X-Content-Type-Options", "nosniff")
	_, _ = io.WriteString(c.Response.BodyWriter(), content.Content)
}
