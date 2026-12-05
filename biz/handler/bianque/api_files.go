package bianque

import (
	"context"
	"io"
	"mime"
	"strings"

	file "git.enjoye.top/enjoydream/bianque/biz/model/file"
	"github.com/cloudwego/hertz/pkg/app"
	mw "github.com/oekit/middleware"
	ekiterrors "github.com/oekit/pkg/errors"
)

// files 域 handler（LoopForge 对齐：每域一个 handler，路由薄壳留在 bianque_api.go 保 hz update 不被吞）。
type filesHandlers struct{}

func (filesHandlers) UploadFile(ctx context.Context, c *app.RequestContext) {
	// 分享 token 不配上传（批次一百六十一）：分享语义只读。
	if blockedShareReader(ctx, c) {
		return
	}
	fh, err := c.FormFile("file")
	if err != nil {
		failCoded(ctx, c, ekiterrors.NewBadRequestError("multipart file 字段缺失"))
		return
	}
	f, err := fh.Open()
	if err != nil {
		failCoded(ctx, c, ekiterrors.NewBadRequestError("附件读取失败"))
		return
	}
	defer f.Close()
	name := strings.TrimSpace(c.PostForm("filename"))
	if name == "" {
		name = fh.Filename
	}
	att, err := deps.Files.Save(ctx, name, fh.Header.Get("Content-Type"), viewerOf(c).Identity, f)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &file.UploadFileView{
		FileID: att.FileID, Filename: att.Filename, Size: att.Size,
		MimeType: att.MimeType, Kind: att.Kind,
	})
}

func (filesHandlers) DownloadFile(ctx context.Context, c *app.RequestContext) {
	var req file.DownloadFileReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	viewer := viewerOf(c)
	f, name, err := deps.Files.OpenForDownload(ctx, req.FileID, viewer.Identity, viewer.Admin())
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	defer f.Close()
	if disp := mime.FormatMediaType("attachment", map[string]string{"filename": name}); disp != "" {
		c.Header("Content-Disposition", disp)
	}
	c.Header("Content-Type", "application/octet-stream")
	c.Header("X-Content-Type-Options", "nosniff")
	_, _ = io.Copy(c.Response.BodyWriter(), f)
}
