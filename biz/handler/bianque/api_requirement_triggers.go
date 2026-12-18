// requirements 域触发配置 handler（LoopForge 定时任务「LOOP 触发」对齐，spec §6.3）：
// 列表/新建更新/手动扫描/删除。权限由服务层判定（全局仅 admin；团队=本队成员或 admin）。
package bianque

import (
	"context"
	"strings"
	"time"

	common "git.enjoye.top/enjoydream/bianque/biz/model/common"
	requirement "git.enjoye.top/enjoydream/bianque/biz/model/requirement"
	"github.com/cloudwego/hertz/pkg/app"
	mw "github.com/oekit/middleware"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/service"
)

func triggerTimeStr(t *time.Time) string {
	if t == nil || t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

// triggerStatusesOf 解析状态 CSV（空=[]；wire 视图恒为数组）。
func triggerStatusesOf(csv string) []string {
	out := make([]string, 0, 2)
	for _, part := range strings.Split(csv, ",") {
		if st := strings.TrimSpace(part); st != "" {
			out = append(out, st)
		}
	}
	return out
}

func toRequirementTriggerView(row model.RequirementTrigger) *requirement.RequirementTriggerView {
	return &requirement.RequirementTriggerView{
		ID:             int64(row.ID),
		TeamID:         row.TeamID,
		Enabled:        row.Enabled,
		CronExpr:       row.CronExpr,
		Statuses:       triggerStatusesOf(row.Statuses),
		ChainSlug:      row.ChainSlug,
		MaxDispatch:    int32(row.MaxDispatch),
		NextRunAt:      triggerTimeStr(row.NextRunAt),
		LastRunAt:      triggerTimeStr(row.LastRunAt),
		LastStatus:     row.LastStatus,
		LastError:      row.LastError,
		LastScanned:    int32(row.LastScanned),
		LastDispatched: int32(row.LastDispatched),
		UpdatedBy:      row.UpdatedBy,
		CreatedAt:      triggerTimeStr(&row.CreatedAt),
		UpdatedAt:      triggerTimeStr(&row.UpdatedAt),
	}
}

func toRequirementTriggerRunView(res service.RequirementTriggerRunResult) *requirement.RequirementTriggerRunView {
	items := make([]*requirement.RequirementTriggerDispatchedView, 0, len(res.Items))
	for _, it := range res.Items {
		items = append(items, &requirement.RequirementTriggerDispatchedView{
			RequirementID: int64(it.RequirementID),
			Title:         it.Title,
			ChainSlug:     it.ChainSlug,
			SessionID:     it.SessionID,
		})
	}
	return &requirement.RequirementTriggerRunView{
		Trigger:    toRequirementTriggerView(res.Trigger),
		Scanned:    int32(res.Scanned),
		Dispatched: int32(res.Dispatched),
		Skipped:    int32(res.Skipped),
		Status:     res.Status,
		Error:      res.Error,
		Items:      items,
	}
}

func (requirementsHandlers) ListRequirementTriggers(ctx context.Context, c *app.RequestContext) {
	if blockedShareReader(ctx, c) {
		return
	}
	if !requireLogin(ctx, c) {
		return
	}
	rows, err := deps.Requirements.ListTriggers(ctx, viewerOf(c))
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	out := &requirement.RequirementTriggerList{Items: make([]*requirement.RequirementTriggerView, 0, len(rows))}
	for i := range rows {
		out.Items = append(out.Items, toRequirementTriggerView(rows[i]))
	}
	mw.SuccessResp(c, out)
}

func (requirementsHandlers) UpsertRequirementTrigger(ctx context.Context, c *app.RequestContext) {
	if blockedShareReader(ctx, c) {
		return
	}
	if !requireLogin(ctx, c) {
		return
	}
	var req requirement.UpsertRequirementTriggerReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	in := service.RequirementTriggerInput{
		TeamID:   req.TeamID,
		Enabled:  req.Enabled,
		CronExpr: req.CronExpr,
		Statuses: req.Statuses,
	}
	if req.ChainSlug != nil {
		in.ChainSlug = *req.ChainSlug
	}
	if req.MaxDispatch != nil {
		in.MaxDispatch = int(*req.MaxDispatch)
	}
	row, err := deps.Requirements.UpsertTrigger(ctx, in, viewerOf(c))
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, toRequirementTriggerView(*row))
}

func (requirementsHandlers) RunRequirementTriggerNow(ctx context.Context, c *app.RequestContext) {
	if blockedShareReader(ctx, c) {
		return
	}
	if !requireLogin(ctx, c) {
		return
	}
	var req requirement.RunRequirementTriggerReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	res, err := deps.Requirements.RunTriggerNow(ctx, uint64(req.ID), viewerOf(c))
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, toRequirementTriggerRunView(res))
}

func (requirementsHandlers) DeleteRequirementTrigger(ctx context.Context, c *app.RequestContext) {
	if blockedShareReader(ctx, c) {
		return
	}
	if !requireLogin(ctx, c) {
		return
	}
	var req requirement.DeleteRequirementTriggerReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	if err := deps.Requirements.DeleteTrigger(ctx, uint64(req.ID), viewerOf(c)); err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, new(common.EmptyResp))
}
