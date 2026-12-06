package bianque

import (
	"context"
	"time"

	rsi "git.enjoye.top/enjoydream/bianque/biz/model/rsi"
	"github.com/cloudwego/hertz/pkg/app"
	mw "github.com/oekit/middleware"

	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/service"
)

// rsi 域 handler（LoopForge 对齐：每域一个 handler，路由薄壳留在 bianque_api.go 保 hz update 不被吞）。
type rsiHandlers struct{}

// rsiGuard RSI 面装配闸（nil=503 明示而非静默空表）。
func rsiGuard(c *app.RequestContext) bool {
	if deps.RSI == nil {
		codedRespOfStatus(c, 503, "RSI 改进任务面未装配")
		return false
	}
	return true
}

// rsiTaskWire model → wire（时间戳 RFC3339 UTC，与 runner/chain 版本同口径）。
func rsiTaskWire(row *model.RSITask) *rsi.RSITaskView {
	if row == nil {
		return rsi.NewRSITaskView()
	}
	return &rsi.RSITaskView{
		ID: int64(row.ID), Title: row.Title, Problem: row.Problem,
		TargetKind: row.TargetKind, TargetRef: row.TargetRef,
		DraftRef: optStr(row.DraftRef), State: row.State,
		VerifyEvalRunID:  optStr(row.VerifyEvalRunID),
		TrialScope:       optStr(row.TrialScope),
		PublishedVersion: optStr(row.PublishedVersion),
		LiveHash:         optStr(row.LiveHash),
		RollbackReason:   optStr(row.RollbackReason),
		CreatedBy:        optStr(row.CreatedBy),
		CreatedAt:        row.CreatedAt.UTC().Format(time.RFC3339),
		UpdatedAt:        row.UpdatedAt.UTC().Format(time.RFC3339),
	}
}

func (rsiHandlers) ListRSITasks(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermRsiManage) {
		return
	}
	if !rsiGuard(c) {
		return
	}
	list, err := deps.RSI.List(ctx, viewerOf(c), 50)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	out := &rsi.RSIList{Items: make([]*rsi.RSITaskView, 0, len(list))}
	for i := range list {
		out.Items = append(out.Items, rsiTaskWire(&list[i]))
	}
	mw.SuccessResp(c, out)
}

func (rsiHandlers) GetRSITask(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermRsiManage) {
		return
	}
	if !rsiGuard(c) {
		return
	}
	var req rsi.GetRSIReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	row, err := deps.RSI.Get(ctx, viewerOf(c), uint64(req.TaskID))
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	view := rsiTaskWire(row)
	view.VersionState = deps.RSI.VersionState(ctx, row)
	mw.SuccessResp(c, view)
}

func (rsiHandlers) CreateRSITask(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermRsiManage) {
		return
	}
	if !rsiGuard(c) {
		return
	}
	var req rsi.CreateRSIReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	row, err := deps.RSI.Create(ctx, viewerOf(c), service.RSICreateInput{
		Title: req.Title, Problem: req.Problem,
		TargetKind: req.TargetKind, TargetRef: req.TargetRef,
		TrialScope: optVal(req.TrialScope),
	})
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, rsiTaskWire(row))
}

func (rsiHandlers) AdvanceRSITask(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermRsiManage) {
		return
	}
	if !rsiGuard(c) {
		return
	}
	var req rsi.AdvanceRSIReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	row, err := deps.RSI.Advance(ctx, viewerOf(c), uint64(req.TaskID), req.To, service.RSIAdvanceOptions{
		DraftRef:         optVal(req.DraftRef),
		VerifyEvalRunID:  optVal(req.VerifyEvalRunID),
		TrialScope:       optVal(req.TrialScope),
		PublishedVersion: optVal(req.PublishedVersion),
		LiveHash:         optVal(req.LiveHash),
		RollbackReason:   optVal(req.RollbackReason),
	})
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, rsiTaskWire(row))
}

// ListRSITransitions 状态迁移历史（#8 审计时间线；admin）。
func (rsiHandlers) ListRSITransitions(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermRsiManage) {
		return
	}
	if !rsiGuard(c) {
		return
	}
	var req rsi.ListRSITransitionsReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	rows, err := deps.RSI.Transitions(ctx, viewerOf(c), uint64(req.TaskID), 100)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	out := &rsi.RSITransitionList{Items: make([]*rsi.RSITransitionView, 0, len(rows))}
	for i := range rows {
		r := &rows[i]
		out.Items = append(out.Items, &rsi.RSITransitionView{
			ID: int64(r.ID), FromState: r.FromState, ToState: r.ToState,
			Actor: r.Actor, Note: r.Note, CreatedAt: r.CreatedAt.Format(time.RFC3339),
		})
	}
	mw.SuccessResp(c, out)
}
