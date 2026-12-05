package bianque

import (
	"context"
	"strings"
	"time"

	"github.com/cloudwego/hertz/pkg/protocol/consts"

	brain "git.enjoye.top/enjoydream/bianque/biz/model/brain"
	"github.com/cloudwego/hertz/pkg/app"
	mw "github.com/oekit/middleware"
)

// brain 域 handler（LoopForge 对齐：每域一个 handler，路由薄壳留在 bianque_api.go 保 hz update 不被吞）。
type brainHandlers struct{}

func (brainHandlers) GetBrainBaselines(ctx context.Context, c *app.RequestContext) {
	// 登录闸（2026-10-23 安全评测补）：本端点此前**无守卫**（路由中间件是空壳）⇒
	// 匿名可读部署内全部脑区基线桶（含他人 session_id）。桶本身按产品意图登录态共享
	// （只有分布计数无载荷内容），但**登录是前提**。
	if !requireLogin(ctx, c) {
		return
	}
	target := strings.TrimSpace(string(c.QueryArgs().Peek("target")))
	if target == "" {
		codedRespOfStatus(c, 400, "target 必填")
		return
	}
	samples, err := deps.Brain.GetBaselines(ctx, target)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	resp := &brain.GetBrainBaselinesResp{Target: target, Samples: make([]*brain.BrainBaselineSample, 0, len(samples))}
	for _, s := range samples {
		dist := make([]int64, len(s.Dist))
		_ = copy(dist, s.Dist)
		resp.Samples = append(resp.Samples, &brain.BrainBaselineSample{
			SessionID: s.SessionID, Dist: dist, UpdatedAt: s.UpdatedAt.Format(time.RFC3339),
		})
	}
	mw.SuccessResp(c, resp)
}

func (brainHandlers) SaveBrainBaseline(ctx context.Context, c *app.RequestContext) {
	var req brain.SaveBrainBaselineReq
	if err := c.BindAndValidate(&req); err != nil {
		c.String(consts.StatusBadRequest, err.Error())
		return
	}
	// 会话归属校验（2026-10-23 安全评测补）：此前**无归属校验** ⇒ 任意登录用户可
	// 携带任意他人的 session_id 写入共享基线桶（污染他人会话的「参照系」）。
	// 与 CompareBrainSessions 的逐 id CanView 判据同款。
	if ok, err := deps.Sessions.CanView(ctx, req.SessionID, viewerOf(c)); err != nil {
		failSessionCoded(ctx, c, err)
		return
	} else if !ok {
		codedRespOfStatus(c, 403, "无权为该会话写入基线样本")
		return
	}
	n, err := deps.Brain.SaveBaseline(ctx, req.Target, req.SessionID, req.Dist)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &brain.SaveBrainBaselineResp{Samples: n})
}

func (brainHandlers) CompareBrainSessions(ctx context.Context, c *app.RequestContext) {
	viewer := viewerOf(c)
	var ids []string
	seen := map[string]bool{}
	for _, raw := range strings.Split(string(c.QueryArgs().Peek("ids")), ",") {
		id := strings.TrimSpace(raw)
		if id == "" || seen[id] || len(ids) >= 8 {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		codedRespOfStatus(c, 400, "ids 必填（逗号分隔 session_id，≤8 个）")
		return
	}
	viewable := make([]string, 0, len(ids))
	for _, id := range ids {
		ok, err := deps.Sessions.CanView(ctx, id, viewer)
		if err == nil && ok {
			viewable = append(viewable, id)
		}
	}
	hists, err := deps.Brain.CompareSessions(ctx, viewable)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	resp := &brain.CompareBrainSessionsResp{Sessions: make([]*brain.EventTypeHistogram, 0, len(ids))}
	byID := map[string]map[string]int64{}
	for _, h := range hists {
		byID[h.SessionID] = h.Counts
	}
	// 与请求 ids 等长：越权/无事件=空 counts（前端按位对齐）
	for _, id := range ids {
		counts, _ := byID[id]
		if counts == nil {
			counts = map[string]int64{}
		}
		resp.Sessions = append(resp.Sessions, &brain.EventTypeHistogram{SessionID: id, Counts: counts})
	}
	mw.SuccessResp(c, resp)
}
