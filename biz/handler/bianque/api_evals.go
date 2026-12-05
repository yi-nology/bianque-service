package bianque

import (
	"context"
	"encoding/json"
	"strings"

	common "git.enjoye.top/enjoydream/bianque/biz/model/common"
	eval "git.enjoye.top/enjoydream/bianque/biz/model/eval"
	"github.com/cloudwego/hertz/pkg/app"
	mw "github.com/oekit/middleware"
	ekiterrors "github.com/oekit/pkg/errors"

	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// evals 域 handler（LoopForge 对齐：每域一个 handler，路由薄壳留在 bianque_api.go 保 hz update 不被吞）。
type evalsHandlers struct{}

// evalSetViewOf / evalRunViewOf / evalCaseViewOf 行 → 视图（isoTime 统一）。
func evalSetViewOf(r *model.EvalSet) *eval.EvalSetView {
	return &eval.EvalSetView{ID: int64(r.ID), Name: r.Name, CaseCount: int32(r.CaseCount),
		CreatedBy: r.CreatedBy, CreatedAt: isoTime(r.CreatedAt), TeamID: r.TeamID}
}

func evalRunViewOf(r *model.EvalRun) *eval.EvalRunView {
	return &eval.EvalRunView{ID: int64(r.ID), SetID: int64(r.SetID), SetName: r.SetName,
		Status: r.Status, Total: int32(r.Total), Done: int32(r.Done), RouteHits: int32(r.RouteHits),
		Note: r.Note, CreatedBy: r.CreatedBy, CreatedAt: isoTime(r.CreatedAt), UpdatedAt: isoTime(r.UpdatedAt)}
}

func evalCaseViewOf(r *model.EvalCaseResult) *eval.EvalCaseView {
	return &eval.EvalCaseView{CaseID: r.CaseID, Entry: r.Entry, Host: r.Host,
		SessionID: r.SessionID, Status: r.Status, RouteHit: r.RouteHit,
		PromptTokens: r.PromptTokens, CompletionTokens: r.CompletionTokens,
		LlmCalls: r.LLMCalls, CostUsd: r.CostUSD, Error: r.Error}
}

// evalTeamGuard 评测集团队守卫（批次一百一十六）：admin 任意含全局；成员须本队
// （团队须存在）。失败已响应并返回 false。
func evalTeamGuard(ctx context.Context, c *app.RequestContext, teamID string) bool {
	v := entryViewerOf(c) // authn 关闭升格 admin（受信网络模式现状零漂移）
	if teamID == "" {
		if !v.Admin() {
			failCoded(ctx, c, ekiterrors.NewForbiddenError("全局案例集仅管理员可建；团队集须挂本队"))
			return false
		}
		return true
	}
	if _, err := deps.Teams.Get(ctx, teamID); err != nil {
		failCoded(ctx, c, ekiterrors.NewBadRequestError("团队不存在: "+teamID))
		return false
	}
	if !v.Admin() && !deps.Teams.IsMember(ctx, teamID, v.Identity) {
		failCoded(ctx, c, ekiterrors.NewForbiddenError("非团队成员不可挂团队 "+teamID))
		return false
	}
	return true
}

func (evalsHandlers) ListEvalSets(ctx context.Context, c *app.RequestContext) {
	if !requireLogin(ctx, c) {
		return
	}
	rows, err := deps.Evals.ListSets(ctx, viewerOf(c)) // 批次一百一十六：成员=global+本队
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	items := make([]*eval.EvalSetView, 0, len(rows))
	for i := range rows {
		items = append(items, evalSetViewOf(&rows[i]))
	}
	mw.SuccessResp(c, &eval.EvalSetList{Items: items})
}

func (evalsHandlers) CreateEvalSet(ctx context.Context, c *app.RequestContext) {
	if !requireLogin(ctx, c) {
		return
	}
	var req eval.CreateEvalSetReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	if !evalTeamGuard(ctx, c, req.GetTeamID()) {
		return
	}
	var (
		row *model.EvalSet
		err error
	)
	if tsv := strings.TrimSpace(req.Tsv); tsv != "" {
		row, err = deps.Evals.ImportSetTSV(ctx, req.Name, tsv, operatorOf(c), req.GetTeamID())
	} else if cj := strings.TrimSpace(req.CasesJSON); cj != "" {
		row, err = deps.Evals.ImportSetJSON(ctx, req.Name, json.RawMessage(cj), operatorOf(c), req.GetTeamID())
	} else {
		failCoded(ctx, c, ekiterrors.NewBadRequestError("tsv 与 cases_json 二选一必填"))
		return
	}
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, evalSetViewOf(row))
}

func (evalsHandlers) ListEvalRuns(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermEvalManage) {
		return
	}
	rows, err := deps.Evals.ListRuns(ctx, 50)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	items := make([]*eval.EvalRunView, 0, len(rows))
	for i := range rows {
		items = append(items, evalRunViewOf(&rows[i]))
	}
	mw.SuccessResp(c, &eval.EvalRunList{Items: items})
}

func (evalsHandlers) CreateEvalRun(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermEvalManage) {
		return
	}
	var req eval.CreateEvalRunReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	run, err := deps.Evals.StartRun(ctx, uint64(req.SetID), req.Note, operatorOf(c))
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, evalRunViewOf(run))
}

func (evalsHandlers) GetEvalRun(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermEvalManage) {
		return
	}
	var req eval.EvalRunIdReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	run, cases, err := deps.Evals.GetRun(ctx, uint64(req.ID))
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	cvs := make([]*eval.EvalCaseView, 0, len(cases))
	for i := range cases {
		cvs = append(cvs, evalCaseViewOf(&cases[i]))
	}
	mw.SuccessResp(c, &eval.EvalRunDetail{Run: evalRunViewOf(run), Cases: cvs})
}

func (evalsHandlers) CancelEvalRun(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermEvalManage) {
		return
	}
	var req eval.EvalRunIdReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	if err := deps.Evals.Cancel(ctx, uint64(req.ID)); err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &common.EmptyResp{})
}
