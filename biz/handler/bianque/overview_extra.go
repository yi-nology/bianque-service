// 总览面 handler 层扩展（批次一百五十八，行业差距清偿）：洞察面响应结构 + 实时活动流。
// 新增 JSON 字段为纯增量，走 handler 本地结构直出（与批一百四十三 handler 层扩展同先例）。
// /overview/activity 已于批一百六十补进 bianque.thrift、一百七十全量 regen 收编为生成
// 路由（handler 由手挂 OverviewActivity 更名 GetOverviewActivity 接管生成路由注册；
// 洞察面/报表的扩展 JSON 键仍走本文件本地结构，生成视图不承载）。
package bianque

import (
	"context"
	"encoding/json"
	"strconv"
	"time"

	"github.com/cloudwego/hertz/pkg/app"
	hertzsse "github.com/oekit/hertz/sse"
	"github.com/oekit/network/streamx"

	"git.enjoye.top/enjoydream/bianque/biz/model/overview"
	"git.enjoye.top/enjoydream/bianque/internal/errcode"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service"
)

// overviewSessionsExtResp 会话可靠性扩展（生成 sessions 视图无这些字段——顶层平行
// 键直出，批次一百五十八）。
type overviewSessionsExtResp struct {
	Completed       int64   `json:"completed"`         // 窗口内终态（succeeded+failed）
	SuccessRate     float64 `json:"success_rate"`      // 窗口成功率 0-100
	SuccessRatePrev float64 `json:"success_rate_prev"` // 上一同长窗口（同环比）
}

// overviewUsageExtResp 用量同环比/诊断负荷扩展（生成 usage 视图无这些字段）。
type overviewUsageExtResp struct {
	SessionsPrev int64   `json:"sessions_prev"`
	TokensPrev   int64   `json:"tokens_prev"` // prompt+completion 合计
	LLMCallsPrev int64   `json:"llm_calls_prev"`
	CostUSDPrev  float64 `json:"cost_usd_prev"`
	DurationMin  int64   `json:"duration_min"` // 终态会话时长合计分钟
}

// overviewBrainExtResp 全局事件类型直方图（批次二百二十三）：type→count 原始计数，
// 脑区映射单源在前端 utils/brain.ts——后端不做解剖语义。取数失败/非 admin 键缺省
// （前端卡隐藏）。
type overviewBrainExtResp struct {
	WindowHours int              `json:"window_hours"`
	Counts      map[string]int64 `json:"counts"`
}

// brainExtRespOf 24h 全局直方图（错误降级为 nil=键缺省，总览主面不因附加卡失败而挂）。
func brainExtRespOf(ctx context.Context, svc *service.BrainSvc) *overviewBrainExtResp {
	if svc == nil {
		return nil
	}
	counts, err := svc.GlobalHistogram(ctx, time.Now().Add(-24*time.Hour))
	if err != nil {
		return nil
	}
	return &overviewBrainExtResp{WindowHours: 24, Counts: counts}
}

// overviewExtResp 总览聚合响应：生成视图承载存量字段（JSON 键不变），扩展结构
// 追加洞察面（窗口/时延/质量/失败归因/告警/可靠性/同环比）——嵌入指针字段在
// JSON 序列化时提升展开。
type overviewExtResp struct {
	*overview.OverviewView
	WindowDays  int                         `json:"window_days"`
	SessionsExt *overviewSessionsExtResp    `json:"sessions_ext,omitempty"` // 可靠性+成功率同环比
	UsageExt    *overviewUsageExtResp       `json:"usage_ext,omitempty"`    // 同环比+诊断负荷
	Latency     *service.OverviewLatency    `json:"latency,omitempty"`      // nil=取数失败卡隐藏
	Quality     *service.OverviewQuality    `json:"quality,omitempty"`      // 非 admin 为本人会话口径
	Followups   *service.OverviewFollowup   `json:"followups,omitempty"`    // 跟进率（批次一百八十九 R5 第一步）
	Route       *service.OverviewRouteStats `json:"route,omitempty"`        // 路由轨道观察（批次二百四十一 R3 看板；nil=取数失败卡隐藏）
	Failures    *service.OverviewFailures   `json:"failures,omitempty"`
	Alerts      *service.OverviewAlerts     `json:"alerts,omitempty"` // 仅 admin 视角聚合

	Brain *overviewBrainExtResp `json:"brain,omitempty"` // 仅 admin：24h 全局事件脑区聚合原料（批次二百二十三「科室脑区」卡；前端做映射）
}

// ── 用量/成本报表扩展响应（全量手写结构：daily 行新增 failed/duration_min、模型行新增
// avg_ms/cost_usd、顶层新增 by_team——生成行结构无这些字段，嵌入无法给行级加列）──

type usageDailyRowResp struct {
	Date             string  `json:"date"`
	Sessions         int     `json:"sessions"`
	Failed           int     `json:"failed"`
	DurationMin      int64   `json:"duration_min"`
	PromptTokens     int64   `json:"prompt_tokens"`
	CompletionTokens int64   `json:"completion_tokens"`
	CostUsd          float64 `json:"cost_usd"`
}

type usageCreatorRowResp struct {
	Creator          string  `json:"creator"`
	Sessions         int     `json:"sessions"`
	PromptTokens     int64   `json:"prompt_tokens"`
	CompletionTokens int64   `json:"completion_tokens"`
	CostUsd          float64 `json:"cost_usd"`
}

type usageTeamRowResp struct {
	Team             string  `json:"team"`
	Sessions         int     `json:"sessions"`
	PromptTokens     int64   `json:"prompt_tokens"`
	CompletionTokens int64   `json:"completion_tokens"`
	CostUsd          float64 `json:"cost_usd"`
}

type usageModelRowResp struct {
	Model            string  `json:"model"`
	Calls            int     `json:"calls"`
	AvgMs            int64   `json:"avg_ms"`
	PromptTokens     int64   `json:"prompt_tokens"`
	CompletionTokens int64   `json:"completion_tokens"`
	CostUsd          float64 `json:"cost_usd"`
	UnpricedCalls    int64   `json:"unpriced_calls"` // M5-A：未配价调用数（≠免费）
}

type usageReportResp struct {
	Days          int                   `json:"days"`
	GeneratedAt   string                `json:"generated_at"`
	Daily         []usageDailyRowResp   `json:"daily"`
	ByCreator     []usageCreatorRowResp `json:"by_creator"`
	ByTeam        []usageTeamRowResp    `json:"by_team"`
	ByModel       []usageModelRowResp   `json:"by_model"`
	UnpricedCalls int64                 `json:"unpriced_calls"` // M5-A：窗口未配价调用总数
}

func usageReportRespOf(rep *service.UsageReport) *usageReportResp {
	out := &usageReportResp{
		Days: rep.Days, GeneratedAt: rep.GeneratedAt, UnpricedCalls: rep.UnpricedCalls,
		Daily:     make([]usageDailyRowResp, 0, len(rep.Daily)),
		ByCreator: make([]usageCreatorRowResp, 0, len(rep.ByCreator)),
		ByTeam:    make([]usageTeamRowResp, 0, len(rep.ByTeam)),
		ByModel:   make([]usageModelRowResp, 0, len(rep.ByModel)),
	}
	for _, d := range rep.Daily {
		out.Daily = append(out.Daily, usageDailyRowResp{
			Date: d.Date, Sessions: d.Sessions, Failed: d.Failed, DurationMin: d.DurationMin,
			PromptTokens: d.PromptTokens, CompletionTokens: d.CompletionTokens, CostUsd: d.CostUSD,
		})
	}
	for _, cr := range rep.ByCreator {
		out.ByCreator = append(out.ByCreator, usageCreatorRowResp{
			Creator: cr.Creator, Sessions: cr.Sessions,
			PromptTokens: cr.PromptTokens, CompletionTokens: cr.CompletionTokens, CostUsd: cr.CostUSD,
		})
	}
	for _, t := range rep.ByTeam {
		out.ByTeam = append(out.ByTeam, usageTeamRowResp{
			Team: t.Team, Sessions: t.Sessions,
			PromptTokens: t.PromptTokens, CompletionTokens: t.CompletionTokens, CostUsd: t.CostUSD,
		})
	}
	for _, m := range rep.ByModel {
		out.ByModel = append(out.ByModel, usageModelRowResp{
			Model: m.Model, Calls: m.Calls, AvgMs: m.AvgMS,
			PromptTokens: m.PromptTokens, CompletionTokens: m.CompletionTokens, CostUsd: m.CostUSD,
			UnpricedCalls: m.UnpricedCalls,
		})
	}
	return out
}

// GetOverviewActivity 总览实时活动流（批次一百五十八手挂，一百七十 regen 收编为生成路由）：
// bq_event 高信号族（repo.ActivityTypes：生命周期/告警/审批/合议/违规/降级/追问/队列弃单/MCP 池）
// DB 尾随 SSE——Hub 按会话键控无全局总线，全局 feed 走 2s 尾随（与后台 event-tail 同成本形态，
// 连接数受 sseAcquire 同一上限约束）。after 游标断线续传；非 admin 仅收自己会话事件（与总览聚合同视角）。
// @router /api/v1/overview/activity [GET]
func GetOverviewActivity(ctx context.Context, c *app.RequestContext) {
	// 分享 token 不配看活动流（批次一百六十）：anonymous 角色走 creator 空分支=全平台事件。
	if blockedShareReader(ctx, c) {
		return
	}
	viewer := viewerOf(c)
	creator := ""
	if viewer.LoggedIn() && !viewer.Admin() {
		creator = viewer.Identity
	}
	if !sseAcquire(viewer.Identity) {
		codedErrorResp(c, 429, errcode.StreamQuotaExceeded, "事件流连接数已达上限，请关闭空闲页面后重试", nil)
		return
	}
	defer sseRelease(viewer.Identity)

	var after uint64
	if v, err := strconv.ParseUint(string(c.QueryArgs().Peek("after")), 10, 64); err == nil {
		after = v
	}

	stream := hertzsse.NewStream(c)
	sink := streamx.NewSSESinkFromFuncs(stream.Send, stream.SendRaw, stream.KeepAlive, stream.Close)
	emit := func(row repo.ActivityRow) bool {
		data, err := json.Marshal(row)
		if err != nil {
			return true // 单帧序列化失败跳过（下一拍游标后移补上），不断流
		}
		if err := sink.Emit(ctx, streamx.Event{
			ID: strconv.FormatUint(row.ID, 10), Type: "activity", Data: string(data),
		}); err != nil {
			deps.warnf("活动流推送失败，断开: viewer=%s event=%d err=%v", viewer.Identity, row.ID, err)
			return false
		}
		if row.ID > after {
			after = row.ID // 游标推进
		}
		return true
	}

	// 连接期回放：最近 backlog 条（DESC 取最近再倒序成 ASC 幂等喂给 emit）。
	const activityBacklog = 30
	if rows, err := repo.ListActivityRecent(ctx, deps.DB, activityBacklog, creator); err == nil {
		for i := len(rows) - 1; i >= 0; i-- {
			if !emit(rows[i]) {
				_ = sink.Close(ctx)
				return
			}
		}
	} else {
		deps.warnf("活动流回放失败（流继续，仅实时）: viewer=%s err=%v", viewer.Identity, err)
	}

	keep := time.NewTicker(15 * time.Second)
	defer keep.Stop()
	tail := time.NewTicker(2 * time.Second)
	defer tail.Stop()
	for {
		select {
		case <-ctx.Done():
			_ = sink.Close(ctx)
			return
		case <-keep.C:
			if err := sink.Emit(ctx, streamx.Event{Type: "keepalive"}); err != nil {
				_ = sink.Close(ctx)
				return
			}
		case <-tail.C:
			rows, err := repo.ListActivityAfter(ctx, deps.DB, after, 50, creator)
			if err != nil {
				deps.warnf("活动流尾随失败（下一拍重试）: viewer=%s err=%v", viewer.Identity, err)
				continue // 展示面查询失败不断流
			}
			for _, r := range rows {
				if !emit(r) {
					_ = sink.Close(ctx)
					return
				}
			}
		}
	}
}
