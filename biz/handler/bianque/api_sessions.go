package bianque

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/cloudwego/hertz/pkg/protocol/consts"

	approval "git.enjoye.top/enjoydream/bianque/biz/model/approval"
	artifact "git.enjoye.top/enjoydream/bianque/biz/model/artifact"
	brain "git.enjoye.top/enjoydream/bianque/biz/model/brain"
	common "git.enjoye.top/enjoydream/bianque/biz/model/common"
	feedback "git.enjoye.top/enjoydream/bianque/biz/model/feedback"
	session "git.enjoye.top/enjoydream/bianque/biz/model/session"
	skill "git.enjoye.top/enjoydream/bianque/biz/model/skill"
	workspace "git.enjoye.top/enjoydream/bianque/biz/model/workspace"
	"github.com/cloudwego/hertz/pkg/app"
	mw "github.com/oekit/middleware"
	ekiterrors "github.com/oekit/pkg/errors"

	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/errcode"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service"
	"github.com/oagentkit/textx/spill"
)

// sessions 域 handler（LoopForge 对齐：每域一个 handler，路由薄壳留在 bianque_api.go 保 hz update 不被吞）。
type sessionsHandlers struct{}

func (sessionsHandlers) ListSessions(ctx context.Context, c *app.RequestContext) {
	var req session.ListSessionsReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	// 团队切片（批次二百四十前端面；零 IDL 变更走 query 参数，批次一百四十三先例）：
	// 批B2 起 team 过滤下沉 SQL（service ListSummariesPage → repo SessionListOpts.
	// TeamFilter），与 owner/teamSlugs 隔离条件同层生效——keyset 分页在过滤后集合上
	// 翻页，页恒满 limit（原页内内存后滤会把交错页滤成稀疏页，已退役）；可见性仍在
	// 服务层收口（creator OR 本队），非本队团队过滤为空集，无泄露面。
	items, nextCursor, err := deps.Sessions.ListSummariesPage(ctx, req.GetCursor(), int(req.GetLimit()), strings.TrimSpace(req.GetTeam()), strings.TrimSpace(req.GetProject()), viewerOf(c))
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	resp := &session.ListSessionsView{
		Items:      make([]*session.SessionSummaryView, 0, len(items)),
		NextCursor: nextCursor, // 空串=已尽
	}
	for i := range items {
		s := &items[i]
		resp.Items = append(resp.Items, &session.SessionSummaryView{
			SessionID: s.SessionID, CaseID: s.CaseID, Status: s.Status, Title: s.Title, Host: s.Host,
			PromptTokens: s.PromptTokens, CompletionTokens: s.CompletionTokens, LlmCalls: s.LLMCalls,
			CostUsd: s.CostUSD, UpdatedAt: s.UpdatedAt.Format(time.RFC3339), Cluster: s.Cluster,
			CostUnpricedCalls: optInt64(s.CostUnpricedCalls),
			CostStatus:        optStr(costStatusOf(s.LLMCalls, s.CostUnpricedCalls, s.CostUSD)),
			TargetPending:     s.TargetPending, TeamSlug: optStr(s.TeamID),
			// 批六四四：处理本会话的专家（列表身份位——单机场景 host 恒 localhost 零信息量）。
			ExpertSlug: optStr(s.ExpertSlug),
			// 批六四八：未读标记（终态落定后没打开过；匿名/运行中恒 false）。
			Unread: optBool(s.Unread),
			// 0.23：项目空间归属（空=未归属）。
			ProjectID: optStr(s.ProjectID),
		})
	}
	mw.SuccessResp(c, resp)
}

func (sessionsHandlers) CreateSession(ctx context.Context, c *app.RequestContext) {
	var req session.CreateSessionReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	// 分享 token 不配建会话（批次一百六十一）：分享语义只读，写面烧 token 额度。
	if blockedShareReader(ctx, c) {
		return
	}
	// 批次四百三十八：建会话接能力矩阵（PermSessionWrite）。
	// 语义等价性：viewer 不持该能力（只读档）⇒ 拒（与全局只读写闸同判）；admin|user
	// 持档 ⇒ 放行；**匿名亦持该能力**（隔离面产品语义：匿名提问=建会话）⇒ 放行，
	// 其额度由 anon 配额闸治理（不由本闸收紧）。
	if !requirePerm(ctx, c, bianqueauth.PermSessionWrite) {
		return
	}
	// 身份隔离面（spec 2026-09-21）：creator/配额档位统一取 viewer——登录态=sub+role，
	// 匿名=anon:<client_id>（缺头回落按 IP）；匿名会话强制快档在服务层钳制。
	viewer := viewerOf(c)
	sess, err := deps.Sessions.CreateWithThinking(ctx, req.Entry, req.Input, req.Host, req.Cluster, req.ExpertSlug, req.GetPolicyMode(), req.CustomInstruction, req.GetThinking(), strings.TrimSpace(req.ProjectID), viewer.Identity, viewer, req.FileIds...)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	// 团队作用域（批次九十四）：属主/成员守卫与存在性校验在服务层；机创路径不经此处。
	if req.TeamSlug != "" {
		if err := deps.Sessions.SetSessionTeam(ctx, sess.SessionID, req.TeamSlug, viewer); err != nil {
			failCoded(ctx, c, err)
			return
		}
	}
	mw.SuccessResp(c, &session.CreateSessionView{SessionID: sess.SessionID, CaseID: sess.CaseID})
}

// buildSessionView 会话视图装配（GetSession 与 GetSessionSnapshot **共用单源**）。
//
// 为什么必须抽出来：快照的 session 字段要与 GET /sessions/:id 逐字段相等，复制一份
// 必然漂移——P1 已吃过「两处生产点文案不一致＝至少一处漏判」的亏，这里是同一个坑的
// 另一面（两处装配点不一致＝至少一处少字段）。steps 不在本函数内，调用方各自转。
// viewParam 终报受众分档（批次一百四十三）：GetSession 经 parseReportView 校验后传入
// （批B4）；快照未在本批收编站点清单，沿用 raw query 透传（行为不变）。
func buildSessionView(ctx context.Context, c *app.RequestContext, sess *model.Session, viewParam string) *session.SessionView {
	view := toSessionView(sess)
	// 终报受众分档（批次一百四十三）：view=summary 且带协议投影时服务端重渲染摘要档，
	// 存量前端零感知（同字段同形态，内容按请求切换）。
	applyReportView(view, sess, viewParam)
	if tgt, gerr := deps.Sessions.GetGoal(ctx, sess.SessionID); gerr == nil && tgt != nil {
		// 目标驻留状态随详情下发（P3-1；paused 也算有目标——前端显示「已暂停」）。
		view.GoalStatus = tgt.Status
		view.GoalIteration = int32(tgt.Iteration)
		view.GoalNextAction = tgt.NextAction
	}
	// 对话模式（Composer 模式切换器与会话头模式标签）由 toSessionView 统一带出，
	// 此处不再重复赋值——两处赋值＝两处漂移面。
	// 目标反问待确认卡数据随详情下发（批次一百三十八）：前端渲染可点选选项卡；
	// pending_options 为 JSON 数组串（[{label,target}]），前端解析；空=无待确认。
	view.PendingQuestion = sess.PendingQuestion
	view.PendingOptions = sess.PendingOptions
	// 跨轮记忆面随详情下发（批次三十六）：摘要与保留近轮结论条数，前端头部「记忆」
	// 标签渲染；无折叠行=零值（尚未折叠过）。
	if row, merr := deps.Sessions.SessionMemory(ctx, sess.SessionID); merr == nil && row != nil {
		view.MemorySummary = row.Summary
		view.MemoryPendings = int32(len(repo.SessionCompactPendings(row)))
	}
	return view
}

func (sessionsHandlers) GetSession(ctx context.Context, c *app.RequestContext) {
	var req session.GetSessionEventsReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	if !sessGuard(ctx, c, req.SessionID) {
		return
	}
	view, verr := parseReportView(c)
	if verr != nil {
		failCoded(ctx, c, verr)
		return
	}

	sess, steps, err := deps.Sessions.Get(ctx, req.SessionID)
	if err != nil {
		failSessionCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &session.SessionDetailView{
		Session: buildSessionView(ctx, c, sess, view),
		Steps:   toStepViews(steps),
	})
}

func (sessionsHandlers) InjectInput(ctx context.Context, c *app.RequestContext) {
	var req session.InjectInputReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	if !manageGuard(ctx, c, req.SessionID) {
		return
	}
	sess, degraded, err := deps.Sessions.InjectInput(ctx, req.SessionID, req.Text, req.GetTakeover(), viewerOf(c), req.FileIds...)
	if err != nil {
		failSessionCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &session.InjectInputView{SessionID: sess.SessionID, Status: sess.Status, Degraded: degraded})
}

func (sessionsHandlers) CancelSession(ctx context.Context, c *app.RequestContext) {
	var req session.CancelSessionReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	if !manageGuard(ctx, c, req.SessionID) {
		return
	}

	operator := operatorOf(c)
	sess, accepted, err := deps.Sessions.Cancel(ctx, req.SessionID, operator)
	if err != nil {
		failSessionCoded(ctx, c, err)
		return
	}
	// accepted=true = 他副本编排中，取消控制事件已发布（跨副本受理，异步生效——P2-1）：
	// 受理=HTTP 200 + 信封顶层语义码 CANCEL_ACCEPTED（批A3 交接口径④；**非 HTTP 202**，
	// 202 口径已废）——oekit 信封顶层 code 字段使 ResponseMiddleware 不二次包壳，
	// 机器可读 CANCEL_ACCEPTED 让调用方区分「本地终态取消」与「受理异步生效」两种成功形态。
	if accepted {
		codedAcceptedResp(c, errcode.CancelAccepted, &session.CancelSessionView{SessionID: sess.SessionID, Status: sess.Status, Accepted: true}, "accepted")
		return
	}
	mw.SuccessResp(c, &session.CancelSessionView{SessionID: sess.SessionID, Status: sess.Status, Accepted: accepted})
}

func (sessionsHandlers) PauseSession(ctx context.Context, c *app.RequestContext) {
	var req session.GetSessionEventsReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	if !manageGuard(ctx, c, req.SessionID) {
		return
	}
	sess, err := deps.Sessions.Pause(ctx, req.SessionID)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &session.SessionPauseView{SessionID: sess.SessionID, Status: sess.Status})
}

func (sessionsHandlers) ResumeSession(ctx context.Context, c *app.RequestContext) {
	var req session.GetSessionEventsReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	if !manageGuard(ctx, c, req.SessionID) {
		return
	}
	sess, err := deps.Sessions.Resume(ctx, req.SessionID)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &session.SessionPauseView{SessionID: sess.SessionID, Status: sess.Status})
}

func (sessionsHandlers) DistillSession(ctx context.Context, c *app.RequestContext) {
	var req skill.DistillSessionReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	if !manageGuard(ctx, c, req.SessionID) {
		return
	}

	draft, err := deps.Runbook.Distill(ctx, req.SessionID)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &skill.SkillDraftView{
		Name: draft.Name, Description: draft.Description,
		Pack: draft.Pack, Content: draft.Content, Mock: draft.Mock,
	})
}

// queueViewOf 排队快照视图（列表/编辑共用；admitted 准入序）。
func queueViewOf(sessionID string, items []model.SessionInput) *session.SessionQueueView {
	view := &session.SessionQueueView{SessionID: sessionID}
	for _, it := range items {
		view.Items = append(view.Items, &session.QueueItemView{
			InputID:   int64(it.ID),
			Text:      it.Content,
			Takeover:  it.Takeover,
			CreatedAt: it.CreatedAt.Format(time.RFC3339),
		})
	}
	return view
}

func (sessionsHandlers) ListSessionQueue(ctx context.Context, c *app.RequestContext) {
	var req session.GetSessionEventsReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	if !sessGuard(ctx, c, req.SessionID) {
		return
	}

	items, err := deps.Sessions.QueueList(ctx, req.SessionID)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, queueViewOf(req.SessionID, items))
}

func (sessionsHandlers) DeleteSessionQueueItem(ctx context.Context, c *app.RequestContext) {
	var req session.QueueItemReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	if !manageGuard(ctx, c, req.SessionID) {
		return
	}

	ok, err := deps.Sessions.QueueDelete(ctx, req.SessionID, uint64(req.InputID))
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	if !ok {
		failCoded(ctx, c, ekiterrors.NewNotFoundError("条目不存在或已不在排队中"))
		return
	}
	mw.SuccessResp(c, &session.SessionQueueView{SessionID: req.SessionID})
}

func (sessionsHandlers) PromoteSessionQueueItem(ctx context.Context, c *app.RequestContext) {
	var req session.QueueItemReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	if !manageGuard(ctx, c, req.SessionID) {
		return
	}

	sess, degraded, err := deps.Sessions.QueuePromote(ctx, req.SessionID, uint64(req.InputID))
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &session.PromoteQueueItemView{SessionID: sess.SessionID, Status: sess.Status, Degraded: degraded})
}

func (sessionsHandlers) UpdateSessionQueueItem(ctx context.Context, c *app.RequestContext) {
	var req session.UpdateQueueItemReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	if !manageGuard(ctx, c, req.SessionID) {
		return
	}

	items, err := deps.Sessions.QueueEdit(ctx, req.SessionID, uint64(req.InputID), req.Text, req.Steer)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, queueViewOf(req.SessionID, items))
}

func (sessionsHandlers) ListSessionChainNodes(ctx context.Context, c *app.RequestContext) {
	var req session.GetSessionEventsReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	if !sessGuard(ctx, c, req.SessionID) {
		return
	}
	targets, err := deps.Sessions.ChainNodeTargets(ctx, req.SessionID)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	view := &approval.ChainNodeTargetsView{SessionID: req.SessionID}
	for _, t := range targets {
		view.Nodes = append(view.Nodes, &approval.ChainNodeTargetView{NodeID: t.NodeID, Status: t.Status})
	}
	mw.SuccessResp(c, view)
}

// ListSessionNodes 会话节点产物清单（LoopForge 节点检查器）：只出元数据，报告全文
// 走单节点端点按需取——链长时报告总量可观，列表不做全文搬运。
func (sessionsHandlers) ListSessionNodes(ctx context.Context, c *app.RequestContext) {
	var req session.GetSessionEventsReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	if !sessGuard(ctx, c, req.SessionID) {
		return
	}
	rows, err := deps.Sessions.SessionNodes(ctx, req.SessionID)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	view := &session.SessionNodesView{SessionID: req.SessionID, Nodes: make([]*session.SessionNodeView, 0, len(rows))}
	for _, r := range rows {
		view.Nodes = append(view.Nodes, nodeViewOf(r, false))
	}
	mw.SuccessResp(c, view)
}

// GetSessionNode 单节点产物全文（protocol.Report 原始 JSON，前端按结论/证据分栏渲染）。
// 无产物 404：非产出节点/未执行/运行未收尾，与「接口坏了」区分。
func (sessionsHandlers) GetSessionNode(ctx context.Context, c *app.RequestContext) {
	var req session.SessionNodeReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	if !sessGuard(ctx, c, req.SessionID) {
		return
	}
	row, err := deps.Sessions.SessionNode(ctx, req.SessionID, req.NodeID)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, nodeViewOf(*row, true))
}

// GetSessionNodeEvents 节点执行窗口事件（LoopForge 节点日志面）：区间来自产物行
// 的执行前后 MAX(id) 快照；after/limit 前向分页。无区间（历史产物）404。
func (sessionsHandlers) GetSessionNodeEvents(ctx context.Context, c *app.RequestContext) {
	var req session.SessionNodeReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	if !sessGuard(ctx, c, req.SessionID) {
		return
	}
	var after uint64
	if raw := strings.TrimSpace(c.Query("after")); raw != "" {
		v, err := strconv.ParseUint(raw, 10, 64)
		if err != nil {
			failCoded(ctx, c, ekiterrors.NewBadRequestError("after 须为正整数事件游标"))
			return
		}
		after = v
	}
	limit := 500
	if raw := strings.TrimSpace(c.Query("limit")); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v <= 0 || v > 2000 {
			failCoded(ctx, c, ekiterrors.NewBadRequestError("limit 须为 1~2000 之间的整数"))
			return
		}
		limit = v
	}
	evs, err := deps.Sessions.SessionNodeEvents(ctx, req.SessionID, req.NodeID, after, limit)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, toBusEventRows(evs))
}

// nodeViewOf 节点产物 → wire 视图。withReport=false 时 report 键不出现（omitempty
// 指针）；updated_at 统一 RFC3339（零值也给零时串，前端 fmtDateTime 容错）。
func nodeViewOf(r model.ChainNodeResult, withReport bool) *session.SessionNodeView {
	v := &session.SessionNodeView{
		NodeID:    r.NodeID,
		ChainSlug: r.ChainSlug,
		Ref:       r.Ref,
		Status:    r.Status,
		UpdatedAt: r.UpdatedAt.Format(time.RFC3339),
	}
	if withReport {
		report := r.Report
		v.Report = &report
	}
	v.EventIDStart = int64(r.EventIDStart)
	v.EventIDEnd = int64(r.EventIDEnd)
	v.Stale = r.Stale
	return v
}

func (sessionsHandlers) SetSessionGoal(ctx context.Context, c *app.RequestContext) {
	var req session.SetGoalReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	if !manageGuard(ctx, c, req.SessionID) {
		return
	}

	tgt, err := deps.Sessions.SetGoal(ctx, req.SessionID, req.Objective)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &session.SetGoalView{SessionID: req.SessionID, Status: tgt.Status, Iteration: int32(tgt.Iteration)})
}

func (sessionsHandlers) CancelSessionGoal(ctx context.Context, c *app.RequestContext) {
	var req session.GetSessionEventsReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	if !manageGuard(ctx, c, req.SessionID) {
		return
	}

	ok, err := deps.Sessions.CancelGoal(ctx, req.SessionID)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &session.CancelGoalView{SessionID: req.SessionID, Cancelled: ok})
}

func (sessionsHandlers) SetSessionThinking(ctx context.Context, c *app.RequestContext) {
	var req session.SetThinkingReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	if !manageGuard(ctx, c, req.SessionID) {
		return
	}

	sess, err := deps.Sessions.SetThinking(ctx, req.SessionID, req.Mode)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &session.SetThinkingView{SessionID: sess.SessionID, Mode: sess.Thinking})
}

func (sessionsHandlers) RenameSession(ctx context.Context, c *app.RequestContext) {
	var req session.RenameSessionReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	if !manageGuard(ctx, c, req.SessionID) {
		return
	}

	if _, err := deps.Sessions.Rename(ctx, req.SessionID, req.Title); err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, new(common.EmptyResp))
}

func (sessionsHandlers) DeleteSession(ctx context.Context, c *app.RequestContext) {
	var req session.SessionIDReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	if !manageGuard(ctx, c, req.SessionID) {
		return
	}

	if err := deps.Sessions.Delete(ctx, req.SessionID); err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, new(common.EmptyResp))
}

func (sessionsHandlers) CreateSessionShare(ctx context.Context, c *app.RequestContext) {
	var req session.SessionIDReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	if !manageGuard(ctx, c, req.SessionID) {
		return
	}

	row, err := deps.Sessions.Share(ctx, req.SessionID, operatorOf(c))
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &session.ShareView{
		Token: row.Token, SessionID: row.SessionID,
		CreatedAt: row.CreatedAt.Format(time.RFC3339),
	})
}

func (sessionsHandlers) RevokeSessionShare(ctx context.Context, c *app.RequestContext) {
	var req session.SessionIDReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	if !manageGuard(ctx, c, req.SessionID) {
		return
	}

	if err := deps.Sessions.RevokeShare(ctx, req.SessionID); err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, new(common.EmptyResp))
}

func (sessionsHandlers) CompactSession(ctx context.Context, c *app.RequestContext) {
	var req session.CompactSessionReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	if !manageGuard(ctx, c, req.SessionID) {
		return
	}

	compacted, summary, pendingCount, err := deps.Sessions.CompactSession(ctx, req.SessionID)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &session.CompactSessionView{
		Compacted: compacted, Summary: summary, PendingCount: int32(pendingCount),
	})
}

func (sessionsHandlers) SetSessionMode(ctx context.Context, c *app.RequestContext) {
	var req session.SetSessionModeReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	if !manageGuard(ctx, c, req.SessionID) {
		return
	}
	sess, err := deps.Sessions.SetSessionMode(ctx, req.SessionID, req.Mode)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &session.SetSessionModeView{SessionID: sess.SessionID, Mode: sess.ConvMode})
}

func (sessionsHandlers) CreateFeedback(ctx context.Context, c *app.RequestContext) {
	var req feedback.CreateFeedbackReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	// 会话可见守卫（批次一百六十）：反馈此前对任意 JWT 任意 session_id 可写并触发
	// 报告快照落库——收敛为「能读该会话才可反馈」；分享 token 保持只读面不配写。
	if blockedShareReader(ctx, c) {
		return
	}
	if !sessGuard(ctx, c, req.SessionID) {
		return
	}
	// 现场快照（批次四十七）：会话案例与报告首段由服务端补齐——反馈与诊断结果可溯源。
	fb, err := deps.Feedback.Create(ctx, req.SessionID, req.Kind, req.Comment, viewerOf(c).Identity)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &feedback.CreateFeedbackView{ID: int64(fb.ID), SessionID: fb.SessionID})
}

func (sessionsHandlers) RegisterSessionArtifact(ctx context.Context, c *app.RequestContext) {
	var req artifact.RegisterArtifactReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	if !manageGuard(ctx, c, req.SessionID) {
		return
	}
	artifactID, seq, err := deps.Artifacts.Register(ctx, service.RegisterInput{
		SessionID: req.SessionID, Kind: req.Kind, Title: req.Title,
		MimeType: req.MimeType, Content: req.Content, Reason: req.Reason,
		Creator: viewerOf(c).Identity,
	})
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &artifact.RegisterArtifactView{ArtifactID: artifactID, Seq: int32(seq), Created: seq == 1})
}

func (sessionsHandlers) ListSessionArtifacts(ctx context.Context, c *app.RequestContext) {
	var req artifact.ListSessionArtifactsReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	if !sessGuard(ctx, c, req.SessionID) {
		return
	}
	views, err := deps.Artifacts.List(ctx, req.SessionID)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	items := make([]*artifact.ArtifactItemView, 0, len(views))
	for _, v := range views {
		versions := make([]*artifact.ArtifactVersionView, 0, len(v.Versions))
		for _, ver := range v.Versions {
			versions = append(versions, &artifact.ArtifactVersionView{
				Seq: int32(ver.Seq), MimeType: ver.MimeType, Size: int32(ver.Size),
				Reason: ver.Reason, CreatedAt: ver.CreatedAt,
			})
		}
		items = append(items, &artifact.ArtifactItemView{
			ArtifactID: v.ArtifactID, Kind: v.Kind, Title: v.Title,
			LatestSeq: int32(v.LatestSeq), CreatedBy: v.CreatedBy,
			CreatedAt: v.CreatedAt, Versions: versions,
		})
	}
	mw.SuccessResp(c, &artifact.ArtifactListView{Items: items})
}

func (sessionsHandlers) ForkSession(ctx context.Context, c *app.RequestContext) {
	var req session.ForkSessionReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	// 分享 token 不配分叉（批次一百六十一）：读权过 sessGuard 但 fork 是写面
	// （新会话烧额度），分享语义只读。
	if blockedShareReader(ctx, c) {
		return
	}
	if !sessGuard(ctx, c, req.SessionID) {
		return
	}
	forked, err := deps.Sessions.Fork(ctx, req.SessionID, req.Input, viewerOf(c))
	if err != nil {
		failSessionCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &session.CreateSessionView{SessionID: forked.SessionID, CaseID: forked.CaseID})
}

func (sessionsHandlers) GetBrainNarrative(ctx context.Context, c *app.RequestContext) {
	sessionID := c.Param("session_id")
	if !sessGuard(ctx, c, sessionID) {
		return
	}
	text, err := deps.Brain.Narrative(ctx, sessionID)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &brain.BrainNarrativeView{Narrative: text, Cached: text != "" && deps.Brain.NarrativeIsCached(sessionID)})
}

func (sessionsHandlers) SetSessionInstruction(ctx context.Context, c *app.RequestContext) {
	var req session.SetSessionInstructionReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	if !manageGuard(ctx, c, req.SessionID) {
		return
	}
	sess, err := deps.Sessions.SetSessionInstruction(ctx, req.SessionID, req.Instruction)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &session.SetSessionInstructionView{SessionID: sess.SessionID, CustomInstruction: sess.CustomInstruction})
}

func (sessionsHandlers) SetSessionTeam(ctx context.Context, c *app.RequestContext) {
	// 分享 token 不配改会话归属（只读语义，同 CreateSession）。
	if blockedShareReader(ctx, c) {
		return
	}
	var req session.SetSessionTeamReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	if err := deps.Sessions.SetSessionTeam(ctx, req.SessionID, req.TeamSlug, viewerOf(c)); err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &session.SetSessionTeamView{SessionID: req.SessionID, TeamSlug: req.TeamSlug})
}

func (sessionsHandlers) SetSessionPolicyMode(ctx context.Context, c *app.RequestContext) {
	var req session.SetPolicyModeReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	if !manageGuard(ctx, c, req.SessionID) {
		return
	}

	sess, err := deps.Sessions.SetPolicyMode(ctx, req.SessionID, req.Mode)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &session.SetPolicyModeView{SessionID: sess.SessionID, Mode: sess.PolicyMode})
}

func (sessionsHandlers) SetSessionModel(ctx context.Context, c *app.RequestContext) {
	var req session.SetModelReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	if !manageGuard(ctx, c, req.SessionID) {
		return
	}
	viewer := viewerOf(c)
	if viewer.Anonymous() {
		failCoded(ctx, c, ekiterrors.NewForbiddenError("匿名会话强制平台缺省模型（切档案请登录后操作）"))
		return
	}
	sess, err := deps.Sessions.SetModel(ctx, req.SessionID, req.Profile, viewer)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &session.SetModelView{SessionID: sess.SessionID, Profile: sess.ModelProfile})
}

func (sessionsHandlers) SetSessionPinned(ctx context.Context, c *app.RequestContext) {
	var req session.SetSessionPinnedReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	if !manageGuard(ctx, c, req.SessionID) {
		return
	}
	sess, err := deps.Sessions.SetSessionPinned(ctx, req.SessionID, req.Slug, viewerOf(c))
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &session.SetSessionPinnedView{SessionID: sess.SessionID, PinnedExpert: sess.PinnedExpert})
}

func (sessionsHandlers) GetSessionSpills(ctx context.Context, c *app.RequestContext) {
	var req session.GetSessionEventsReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	if !sessGuard(ctx, c, req.SessionID) {
		return
	}
	items, err := spill.List(deps.SpillDir, req.SessionID)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	view := &session.SessionSpillsView{SessionID: req.SessionID}
	for _, it := range items {
		view.Items = append(view.Items, &session.SpillItemView{
			Name:      it.Name,
			Bytes:     it.Bytes,
			CreatedAt: it.ModTime.Format(time.RFC3339),
		})
	}
	mw.SuccessResp(c, view)
}

func (sessionsHandlers) GetSessionSpillContent(ctx context.Context, c *app.RequestContext) {
	var req session.SpillContentReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	if !sessGuard(ctx, c, req.SessionID) {
		return
	}
	off := int64(0)
	if req.Offset != nil {
		off = *req.Offset
	}
	limit := 0
	if req.Limit != nil {
		limit = int(*req.Limit)
	}
	pg, err := spill.ReadPage(deps.SpillDir, req.SessionID, req.Name, off, limit)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	view := &session.SpillContentView{
		Name: pg.Name, Offset: pg.Offset, Bytes: int64(pg.Bytes), Total: pg.Total,
		EOF: pg.EOF, Content: pg.Content,
	}
	if !pg.EOF {
		v := pg.NextOffset
		view.NextOffset = &v
	}
	mw.SuccessResp(c, view)
}

func (sessionsHandlers) ListWorkspaceFiles(ctx context.Context, c *app.RequestContext) {
	var req workspace.ListWorkspaceFilesReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	// 双闸：会话可见（归属/团队/分享）+ 能力词（console.workspace：admin|user）。
	// ⚠️ 只加会话闸不够——分享链接的访客也能看会话，但**不该**因此获得主机文件浏览面。
	if !sessGuard(ctx, c, req.SessionID) {
		return
	}
	if !requirePerm(ctx, c, bianqueauth.PermConsoleWorkspace) {
		return
	}
	if deps.Workspace == nil {
		codedRespOfStatus(c, 503, "工作区面未装配")
		return
	}
	res, err := deps.Workspace.List(ctx, req.SessionID, req.GetPath())
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	entries := make([]*workspace.WorkspaceEntry, 0, len(res.Entries))
	for _, e := range res.Entries {
		entries = append(entries, &workspace.WorkspaceEntry{
			Name: e.Name, Path: e.Path, Type: e.Type, Size: e.Size, Mode: e.Mode,
			Owner: e.Owner, Group: e.Group, ModifiedAt: e.ModifiedAt, Hidden: e.Hidden,
		})
	}
	mw.SuccessResp(c, &workspace.ListWorkspaceFilesView{
		Path: res.Path, Host: res.Host, Entries: entries, Note: res.Note,
	})
}

func (sessionsHandlers) ReadWorkspaceFile(ctx context.Context, c *app.RequestContext) {
	var req workspace.ReadWorkspaceFileReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	if !sessGuard(ctx, c, req.SessionID) {
		return
	}
	if !requirePerm(ctx, c, bianqueauth.PermConsoleWorkspace) {
		return
	}
	if deps.Workspace == nil {
		codedRespOfStatus(c, 503, "工作区面未装配")
		return
	}
	res, err := deps.Workspace.Read(ctx, req.SessionID, req.GetPath(), int(req.GetMaxBytes()))
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &workspace.ReadWorkspaceFileView{
		Path: res.Path, Content: res.Content, Truncated: res.Truncated,
		Size: res.Size, Mime: res.Mime, Binary: res.Binary,
	})
}

func (sessionsHandlers) ListWorkspaceChanges(ctx context.Context, c *app.RequestContext) {
	var req workspace.ListWorkspaceChangesReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	if !sessGuard(ctx, c, req.SessionID) {
		return
	}
	if !requirePerm(ctx, c, bianqueauth.PermConsoleWorkspace) {
		return
	}
	if deps.Workspace == nil {
		codedRespOfStatus(c, 503, "工作区面未装配")
		return
	}
	changes, enabled, err := deps.Workspace.ListChanges(req.SessionID)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	items := make([]*workspace.WorkspaceChangeView, 0, len(changes))
	for _, ch := range changes {
		items = append(items, &workspace.WorkspaceChangeView{
			Ref: ch.Ref, Path: ch.Path, Host: ch.Host,
			ChangedAt: ch.ChangedAt, Size: int32(ch.Size), Truncated: ch.Truncated,
		})
	}
	mw.SuccessResp(c, &workspace.ListWorkspaceChangesView{Changes: items, Enabled: enabled})
}

func (sessionsHandlers) ReadWorkspaceChange(ctx context.Context, c *app.RequestContext) {
	var req workspace.ReadWorkspaceChangeReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	if !sessGuard(ctx, c, req.SessionID) {
		return
	}
	if !requirePerm(ctx, c, bianqueauth.PermConsoleWorkspace) {
		return
	}
	if deps.Workspace == nil {
		codedRespOfStatus(c, 503, "工作区面未装配")
		return
	}
	content, ch, err := deps.Workspace.ReadChange(req.SessionID, req.GetRef())
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &workspace.ReadWorkspaceChangeView{
		Ref: ch.Ref, Path: ch.Path, Content: content, Truncated: ch.Truncated,
	})
}

func (sessionsHandlers) GetSessionSnapshot(ctx context.Context, c *app.RequestContext) {
	var req session.GetSessionEventsReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	if !sessGuard(ctx, c, req.SessionID) {
		return
	}

	snap, err := deps.Sessions.Snapshot(ctx, req.SessionID)
	if err != nil {
		failSessionCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &session.SessionSnapshotView{
		Session:     buildSessionView(ctx, c, &snap.Session, string(c.Query("view"))),
		Steps:       toStepViews(snap.Steps),
		Approvals:   toApprovalViews(snap.Approvals),
		LastEventID: int64(snap.LastEventID),
	})
}

func (sessionsHandlers) MarkSessionRead(ctx context.Context, c *app.RequestContext) {
	var err error
	var req session.GetSessionEventsReq
	err = c.BindAndValidate(&req)
	if err != nil {
		c.String(consts.StatusBadRequest, err.Error())
		return
	}
	if err := deps.Sessions.MarkRead(ctx, req.SessionID, viewerOf(c)); err != nil {
		failCoded(ctx, c, err)
		return
	}
	resp := new(session.MarkSessionReadView)
	c.JSON(consts.StatusOK, resp)
}

func (sessionsHandlers) RerunSessionNode(ctx context.Context, c *app.RequestContext) {
	var req session.RerunNodeReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	// 高影响变更（重开会话+同输入再跑+消耗一次配额）：与 Cancel/Delete/队列操作同一条
	// manageGuard（属主或 admin；分享读者 403；不存在 404）。此前只有 requireLogin，
	// 任意登录用户可凭 session_id 重跑他人会话。
	if !manageGuard(ctx, c, req.SessionID) {
		return
	}
	plan, err := deps.Sessions.RerunNode(ctx, req.SessionID,
		strings.TrimSpace(req.NodeID), strings.TrimSpace(req.Mode), viewerOf(c))
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	// 非 optional list 的生产者恒返回空数组（batch613 案底：nil→null 会让前端 iterate 崩）
	out := &session.RerunNodeView{
		SessionID: req.SessionID,
		ChainSlug: plan.ChainSlug,
		NodeID:    plan.Target,
		Mode:      string(plan.Mode),
		Run:       append(make([]string, 0, len(plan.Run)), plan.Run...),
		Skip:      append(make([]string, 0, len(plan.Skip)), plan.Skip...),
		Reopened:  append(make([]string, 0, len(plan.Reopened)), plan.Reopened...),
		Anomalies: make([]string, 0, len(plan.Anomalies)),
	}
	for _, a := range plan.Anomalies {
		out.Anomalies = append(out.Anomalies, strings.TrimSpace(fmt.Sprintf("%s: %s %s", a.Kind, a.Step, a.Detail)))
	}
	mw.SuccessResp(c, out)
}

// ReplaySession 历史运行回放（#19）：当前配置重跑源会话首条输入，新会话独立执行。
func (sessionsHandlers) ReplaySession(ctx context.Context, c *app.RequestContext) {
	var req session.ReplaySessionReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	if !manageGuard(ctx, c, req.SessionID) {
		return
	}
	got, err := deps.Sessions.Replay(ctx, viewerOf(c), req.SessionID, optVal(req.Input))
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &session.ReplaySessionView{
		SessionID: got.SessionID, CaseID: got.CaseID, SourceSessionID: req.SessionID,
	})
}
