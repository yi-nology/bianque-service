package bianque

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"sync"
	"time"

	assetscope "git.enjoye.top/enjoydream/bianque/biz/model/assetscope"
	plugin "git.enjoye.top/enjoydream/bianque/biz/model/plugin"
	runner "git.enjoye.top/enjoydream/bianque/biz/model/runner"
	session "git.enjoye.top/enjoydream/bianque/biz/model/session"
	"github.com/cloudwego/hertz/pkg/app"
	hertzsse "github.com/oekit/hertz/sse"
	mw "github.com/oekit/middleware"
	"github.com/oekit/network/streamx"
	ekiterrors "github.com/oekit/pkg/errors"

	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/engine/events"
	"git.enjoye.top/enjoydream/bianque/internal/errcode"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service"
	"github.com/yi-nology/goagent-kernel/eventbus"
)

// shared 域 handler（LoopForge 对齐：每域一个 handler，路由薄壳留在 bianque_api.go 保 hz update 不被吞）。
type sharedHandlers struct{}

func sseAcquire(identity string) bool {
	sseConn.Lock()
	defer sseConn.Unlock()
	if sseConn.total >= sseTotalLimit || sseConn.perIdentity[identity] >= ssePerIdentityLimit {
		return false
	}
	sseConn.perIdentity[identity]++
	sseConn.total++
	return true
}

func sseRelease(identity string) {
	sseConn.Lock()
	defer sseConn.Unlock()
	if sseConn.perIdentity[identity] > 0 {
		sseConn.perIdentity[identity]--
		sseConn.total--
	}
}

// toBusEventRows 库存事件 → 总线线格式（format=json 回填与 SSE 回放共用单源）。
// model.Event 的 JSON 时间字段是 created_at，前端 WireEvent 契约是 occurred_at——
// 直吐库存行曾致前端轮次折叠归并全废，待审批卡被折进「已完成本轮」组且自动定位
// 静默失效（二百一十一 sess-1007-k5sfsw2x 实弹）。
func toBusEventRows(evs []model.Event) []eventbus.Event {
	out := make([]eventbus.Event, 0, len(evs))
	for _, e := range evs {
		var payload map[string]any
		_ = json.Unmarshal(e.Payload, &payload)
		out = append(out, eventbus.Event{ID: e.ID, SessionID: e.SessionID, CaseID: e.CaseID, StepID: e.StepID,
			Type: e.Type, Level: e.Level, Payload: payload, OccurredAt: e.CreatedAt})
	}
	return out
}

// filterReportRows frames=report 帧闸（批C1）：报告档仅放行四帧白名单——判定单源
// events.AllowReportFrame（与 SSE emit 闸、extapi 报告档 C2 共用一张表）。
// reportOnly=false 原样返回（缺省全量语义零变化，老前端/A6 契约面零回归）。
func filterReportRows(reportOnly bool, rows []eventbus.Event) []eventbus.Event {
	if !reportOnly {
		return rows
	}
	out := make([]eventbus.Event, 0, len(rows))
	for _, r := range rows {
		if events.AllowReportFrame(r.Type) {
			out = append(out, r)
		}
	}
	return out
}

func (sharedHandlers) GetSessionEvents(ctx context.Context, c *app.RequestContext) {
	var req session.GetSessionEventsReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	if !sessGuard(ctx, c, req.SessionID) {
		return
	}
	// 批B4 定参器（裸 Query 收编单源）：before+after 同传 400+PAGINATION_INVALID_COMBINATION
	// （此前 before 静默优先）；limit/before 非法 400+REQ_INVALID（此前静默回落缺省）。
	// JSON 回填与 SSE 两路共用同一解析结果。
	q, qerr := parseSessionEventsQuery(c, &req)
	if qerr != nil {
		failCoded(ctx, c, qerr)
		return
	}
	// frames=report 帧档（批C1）：报告档两路（JSON 回填 + SSE emit）都按白名单单源
	// events.AllowReportFrame 过滤；缺省（空）全量语义不变——老前端零回归。
	// 批740 I-1 清偿：JSON 回填两路升级为 repo 级 WHERE type IN 下推——kind 集合单源
	// events.ReportFrameKinds（repo-no-upward 禁 repo 上溯本包，由本层搬运），密集单
	// 类型带不再把白名单帧挤出取页窗口（取页后过滤形态下 before= 空页假放尽、after=
	// 恒空）。filterReportRows 保留为线缆面兜底闸（下推后逐页恒等，零增量成本）；
	// SSE emit 闸不变（实时直投不经 repo 查询）。
	reportOnly := q.Frames == FramesReport
	var reportKinds []string // nil=不推下（缺省全量语义零变化）
	if reportOnly {
		reportKinds = events.ReportFrameKinds()
	}
	// JSON 回填模式（批次一百八十）：选会话时 REST 拉存量事件，时间线渲染不再依赖
	// SSE 连接健康（容器重启/断线窗口不丢对话上下文）；SSE 流式路径只管实时增量。
	// 不走 sseAcquire（非长连接，无连接数配额面）。
	if q.Format == "json" {
		// before= 向后翻页（批次二百九十三，长会话事件面可见性）：返回 id<before 的
		// 最近 limit 条（升序）——前端「加载更早」补拉 store 千条窗之前的段；与 after=
		// 前向分页互斥（批B4 契约化：同传 400 而非静默优先）。
		if q.Before > 0 {
			evs, err := repo.ListEventsKindsBefore(ctx, deps.DB, req.SessionID, q.Before, q.Limit, reportKinds)
			if err != nil {
				failCoded(ctx, c, err)
				return
			}
			mw.SuccessResp(c, filterReportRows(reportOnly, toBusEventRows(evs)))
			return
		}
		evs, err := repo.ListEventsKinds(ctx, deps.DB, req.SessionID, q.After, q.Limit, reportKinds)
		if err != nil {
			failCoded(ctx, c, err)
			return
		}
		// 必须经 toBusEventRows 转线格式：直吐 model.Event 缺 occurred_at（二百一十一）。
		mw.SuccessResp(c, filterReportRows(reportOnly, toBusEventRows(evs)))
		return
	}
	if !sseAcquire(viewerOf(c).Identity) {
		codedErrorResp(c, 429, errcode.StreamQuotaExceeded, "事件流连接数已达上限，请关闭空闲页面后重试", nil)
		return
	}
	defer sseRelease(viewerOf(c).Identity)

	sessionID := req.SessionID
	after := q.After

	stream := hertzsse.NewStream(c)
	sink := streamx.NewSSESinkFromFuncs(stream.Send, stream.SendRaw, stream.KeepAlive, stream.Close)
	emit := func(ev eventbus.Event) bool {
		// frames=report 帧闸（批C1）：报告档白名单单源 events.AllowReportFrame——
		// 回放与实时直投共用本闸，与 JSON 回填 filterReportRows 同一判定。
		// 被滤帧游标照常推进：不推进则回放分页窗口原样重拉，页循环永不放尽。
		if reportOnly && !events.AllowReportFrame(ev.Type) {
			if ev.ID > after {
				after = ev.ID
			}
			return true
		}
		err := sink.Emit(ctx, streamx.Event{ID: strconv.FormatUint(ev.ID, 10), Type: ev.Type, Data: mustJSON(ev)})
		if err != nil {
			deps.warnf("SSE 推送失败，断开: session=%s event=%d err=%v", sessionID, ev.ID, err)
			return false
		}
		if ev.ID > after {
			after = ev.ID // 游标推进：实时/轮询/回放共用
		}
		return true
	}
	replay := func(drained *bool) bool {
		evs, err := repo.ListEvents(ctx, deps.DB, sessionID, after, 500)
		if err != nil {
			deps.warnf("SSE 历史回放失败（流继续，仅实时/轮询）: session=%s err=%v", sessionID, err)
			*drained = true // 查询失败按放尽处理，流继续
			return true
		}
		*drained = len(evs) < 500
		for _, ev := range toBusEventRows(evs) {
			if !emit(ev) {
				return false
			}
		}
		return true
	}
	// 回放历史事件（含 payload：刷新后审批卡片可由历史 approval_requested 恢复）。
	// StepID 必须随帧回放：前端时间线靠 step_id 把 step_started/report_validated 关联到环节。
	// 分页循环放完整段历史（短页止，20 页防御上限）：单次 500 在长会话（LLM delta 逐条
	// 落库，40 次调用≈数千事件）只够头部，中段审批/报告事件永远到不了时间线——一百八十
	// 三实弹 sess-1006-xqkguhkr 审批事件在 #2900 段，待审批会话时间线无审批卡。

	// 实时订阅（Hub 按会话键控，SSE 单路桥接）：连接只收本会话事件——旧形态每连接
	// 订阅全实例总线自行过滤 + 每秒一次 PG 轮询兜底，成本 = 连接数 × 全局事件数 +
	// 连接数 QPS 的 DB 查询；现在跨副本/丢帧由后台 event-tail（1s 全局尾随）补灌
	// Hub，本副本实时帧由 pub 直投（零延迟），重复帧被下方游标幂等吸收。
	if deps.Hub == nil {
		codedErrorResp(c, 503, errcode.DependencyUnavailable, "事件流未装配（Hub 缺省），请重启服务", nil)
		return
	}
	hch, hstop := deps.Hub.Subscribe(sessionID)
	defer hstop()
	keep := time.NewTicker(15 * time.Second)
	defer keep.Stop()

	// 回放历史事件（含 payload：刷新后审批卡片可由历史 approval_requested 恢复）。
	// StepID 必须随帧回放：前端时间线靠 step_id 把 step_started/report_validated 关联到环节。
	// 分页循环放完整段历史（短页止，200 页=10 万条防御上限，批次二百九十三扩容——原
	// 20 页=1 万条硬顶对 40 次调用级深诊断会话不够，中段审批/报告事件到不了时间线：
	// 一百八十三实弹 sess-1006-xqkguhkr 审批事件在 #2900 段；触顶打告警日志显形不静默）。
	drained := false
	for page := 0; page < 200 && !drained; page++ {
		if !replay(&drained) {
			_ = sink.Close(ctx)
			return
		}
	}
	if !drained {
		deps.warnf("SSE 历史回放触顶（10 万条），中段事件未回放：session=%s", sessionID)
	}
	for {
		select {
		case <-ctx.Done():
			_ = sink.Close(ctx)
			return
		case <-keep.C:
			if err := sink.Emit(ctx, streamx.Event{Type: "keepalive"}); err != nil {
				deps.warnf("SSE 心跳失败，断开: session=%s err=%v", sessionID, err)
				_ = sink.Close(ctx)
				return
			}
		case ev := <-hch:
			if ev.ID <= after {
				continue // 游标去重：pub 直投 + tail 补灌双路重叠帧
			}
			if !emit(ev) {
				_ = sink.Close(ctx)
				return
			}
		}
	}
}

// isoTime 统一 RFC3339。
func isoTime(t time.Time) string { return t.Format(time.RFC3339) }

// requirePerm 域级能力守卫（批次四百三十八新增）：按**能力词**而非角色字面量判权。
//
// 与 requireAdmin 的关系：requireAdmin 是「管理面伞」（= PermAdminManage）；
// requirePerm 是**精确到域**的判定（用户面/插件面/凭证管辖面/审计面/设置面…）——
// 各域词在能力矩阵里各自独立成条 ⇒ 安全评审可以逐域核对「谁能动这一域」，
// 而不是只知道「谁能进管理面」。
//
// 语义等价性：本批接线的各域词在矩阵中**只授予 admin** ⇒ 与原 requireAdmin 守卫
// 逐字一致（零行为变更）；后续若要把某域下放给 user 档，只改矩阵一处即可，
// 无需逐 handler 改判定。
//
// ⚠️ 鉴权总闸关闭（受信网络模式）时与 requireAdmin 同语义放行匿名——
// 受信网络里「匿名=运维」是既有产品语义，不在本守卫收紧。
func requirePerm(ctx context.Context, c *app.RequestContext, perm bianqueauth.Permission) bool {
	v := viewerOf(c)
	if deps.Authn != nil && deps.Authn.Enabled() {
		if !bianqueauth.Can(v.Role, perm) {
			failCoded(ctx, c, ekiterrors.NewForbiddenError("无权执行该操作"))
			return false
		}
		return true
	}
	// ⚠️ **auth-off（受信网络模式）必须与 requireAdmin 同语义**（批次四百四十六修复）：
	// 登录身份但**不具备该能力** ⇒ 仍拒（低权账户不得因总闸关闭而获得管理面）；
	// 匿名 ⇒ 放行（受信网络里匿名=运维）。
	//
	// ⭐ 这条是 **e2e 实弹抓出来的真实回归**：本函数初版在 auth-off 下一律放行
	// ⇒ user 档在受信网络模式下能碰管理面（A76 段「访问日志 user 应 403」红）。
	// ⇒ **纪律：把 requireAdmin 换成 requirePerm 时，必须逐条搬语义**——
	// 「矩阵派生」的改写最容易在这里漏掉**鉴权总闸关闭**这一档。
	if v.LoggedIn() && !bianqueauth.Can(v.Role, perm) {
		failCoded(ctx, c, ekiterrors.NewForbiddenError("无权执行该操作"))
		return false
	}
	return true
}

// requireLogin 登录守卫（批次一百零四，入口平面读面收口：通道清单/绑定/取单源
// 不再对匿名暴露）。**批次四百三十八：改矩阵派生**（PermPlatformRead 的持档集合
// 恰是 admin|user|viewer ⇒ 与旧语义逐字一致）。
// 语义随鉴权总闸分档：
//   - auth.enabled=true：登录身份（user/admin/viewer）才放行。
//   - auth.enabled=false（受信网络模式）：放行（单机演示/mock 现状零漂移）。
func requireLogin(ctx context.Context, c *app.RequestContext) bool {
	if deps.Authn == nil || !deps.Authn.Enabled() {
		return true
	}
	if viewerOf(c).LoggedIn() {
		return true
	}
	failCoded(ctx, c, ekiterrors.NewForbiddenError("登录后可见"))
	return false
}

// entryViewerOf 入站平面守卫视图（批次一百零四，入口平面团队化）：写权限判定在
// service 层按 Viewer 裁决（admin 恒可；成员限本队），authn 关闭时这里升格为
// admin 角色——对齐 requireAdmin 关闭态放行语义（identity 保留，审计留痕不变）。
func entryViewerOf(c *app.RequestContext) service.Viewer {
	v := viewerOf(c)
	if deps.Authn == nil || !deps.Authn.Enabled() {
		v.Role = bianqueauth.RoleAdmin
	}
	return v
}

// mapPluginDiagnostics 服务层对账诊断 → 视图（空=nil，omitempty 面不下发）。
func mapPluginDiagnostics(list []service.PluginDiagnostic) []*plugin.PluginDiagnosticView {
	// 恒返回非 nil 切片（批613 实弹：IDL diagnostics 是**非 optional** list，nil 会被
	// thrift 序列化成 JSON null ⇒ 前端 `for...of` 直接 TypeError 整页崩。空=空数组。）
	out := make([]*plugin.PluginDiagnosticView, 0, len(list))
	for _, d := range list {
		out = append(out, &plugin.PluginDiagnosticView{Code: d.Code, Severity: d.Severity, Detail: d.Detail})
	}
	return out
}

// pluginOpView 管理操作结果视图组装。
func pluginOpView(v *service.PluginAdminView) *plugin.PluginOpView {
	if v == nil {
		return &plugin.PluginOpView{Ok: true}
	}
	return &plugin.PluginOpView{Ok: true, Name: v.Name, Plugin: &plugin.PluginAdminView{
		Name: v.Name, Source: v.Source, Origin: v.Origin, Version: v.Version,
		Description: v.Description, Disabled: v.Disabled, Experts: v.Experts,
		Fingerprint: v.Fingerprint, InstalledAt: v.InstalledAt, DirPresent: v.DirPresent,
		Diagnostics: mapPluginDiagnostics(v.Diagnostics),
	}}
}

// assetScopeSurface 取用户可用面（服务未装配=503 明示）。
func assetScopeSurface(ctx context.Context, username string) (*service.AssetScopeSurface, error) {
	if deps.AssetScopes == nil {
		return nil, errors.New("用户可用面服务未装配")
	}
	return deps.AssetScopes.Surface(ctx, username)
}

// assetScopeErr 写面错误映射：未知键/无身份/目标账号不存在=400；基座锁定=403。
func assetScopeErr(ctx context.Context, c *app.RequestContext, err error) {
	switch {
	case errors.Is(err, service.ErrAssetScopeUnknown), errors.Is(err, service.ErrAssetScopeNoUser),
		errors.Is(err, service.ErrAssetScopeUnknownUser):
		codedRespOfStatus(c, 400, err.Error())
	case errors.Is(err, service.ErrAssetScopeLocked):
		codedRespOfStatus(c, 403, err.Error())
	default:
		failCoded(ctx, c, err)
	}
}

// assetSurfaceView 服务视图 → wire 视图（空组回 []，前端按组渲染不为 null）。
func assetSurfaceView(username string, surface *service.AssetScopeSurface) *assetscope.AssetSurfaceView {
	out := &assetscope.AssetSurfaceView{Username: username}
	if surface == nil {
		return out
	}
	conv := func(items []service.AssetScopeItem) []*assetscope.AssetScopeItemView {
		out := make([]*assetscope.AssetScopeItemView, 0, len(items))
		for _, it := range items {
			out = append(out, &assetscope.AssetScopeItemView{
				Kind: it.Kind, Key: it.Key, Label: it.Label, Pack: it.Pack,
				GlobalEnabled: it.GlobalEnabled, AdminDenied: it.AdminDenied,
				SelfDisabled: it.SelfDisabled, Locked: it.Locked, EffectiveEnabled: it.EffectiveEnabled,
			})
		}
		return out
	}
	out.Packs = conv(surface.Packs)
	out.Experts = conv(surface.Experts)
	out.Mcps = conv(surface.MCPs)
	out.Skills = conv(surface.Skills)
	return out
}

// toRunnerView service 视图 → thrift wire（int64/id、可选指针逐字段映射）。
func toRunnerView(v service.RunnerView) *runner.RunnerView {
	out := &runner.RunnerView{
		RunnerID:         int64(v.Runner.ID),
		Name:             v.Runner.Name,
		Kind:             v.Runner.Kind,
		Online:           v.Online,
		LoadRunning:      int32(v.Runner.LoadRunning),
		ConcurrencyLimit: int32(v.Runner.ConcurrencyLimit),
		AutoAssign:       v.Runner.AutoAssign,
		Enabled:          v.Runner.Enabled,
		CreatedAt:        v.Runner.CreatedAt.UTC().Format(time.RFC3339),
		UpdatedAt:        v.Runner.UpdatedAt.UTC().Format(time.RFC3339),
	}
	if v.Runner.Owner != "" {
		owner := v.Runner.Owner
		out.Owner = &owner
	}
	if v.Runner.TeamID != "" {
		team := v.Runner.TeamID
		out.TeamID = &team
	}
	if v.LastSeenAtString != "" {
		seen := v.LastSeenAtString
		out.LastSeenAt = &seen
	}
	return out
}

// optVal optional 请求字段取字符串（nil=空串，服务层 TrimSpace 兜底）。
func optVal(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

var sseConn = struct {
	sync.Mutex
	perIdentity map[string]int
	total       int
}{perIdentity: map[string]int{}}
