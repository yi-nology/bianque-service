// views.go — 内部实体 → IDL 生成视图的映射（手写文件；字段清单以 idl/bianque.thrift 为准）。
package bianque

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/cloudwego/hertz/pkg/app"

	approval "git.enjoye.top/enjoydream/bianque/biz/model/approval"
	audit "git.enjoye.top/enjoydream/bianque/biz/model/audit"
	automation "git.enjoye.top/enjoydream/bianque/biz/model/automation"
	chain "git.enjoye.top/enjoydream/bianque/biz/model/chain"
	expert "git.enjoye.top/enjoydream/bianque/biz/model/expert"
	requirement "git.enjoye.top/enjoydream/bianque/biz/model/requirement"
	session "git.enjoye.top/enjoydream/bianque/biz/model/session"
	ticket "git.enjoye.top/enjoydream/bianque/biz/model/ticket"
	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/errcode"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/service"
	"github.com/yi-nology/goagent-kernel/protocol"
)

// applyReportView 终报受众分档（批次一百四十三）：view=summary 且会话带协议投影
// （FinalReportJSON）时服务端重渲染摘要档——同字段同形态，存量前端零感知。文案轮/
// 存量行无投影、投影损坏一律保持完整档（诚实降级，不造假摘要不炸详情面）。
func applyReportView(view *session.SessionView, s *model.Session, viewParam string) {
	if viewParam != string(protocol.ViewSummary) || strings.TrimSpace(s.FinalReportJSON) == "" {
		return
	}
	if r, err := protocol.ParseReport(s.FinalReportJSON); err == nil {
		view.FinalReport = protocol.RenderView(r, protocol.ViewSummary)
	}
}

// costStatusOf 成本口径单源（#29）：estimated=全部调用已配价（可能是 0 单价免费模型）；
// partial=部分调用未配价 ⇒ cost_usd 只是已配价部分的钱；unknown=有调用但全未配价 ⇒
// 没有可用金额；空=无 LLM 调用（不显示成本）。列表/详情/运行面共用，防三处各写一遍。
func costStatusOf(calls, unpriced int64, cost float64) string {
	switch {
	case calls <= 0 && unpriced <= 0:
		return ""
	case unpriced > 0 && cost > 0:
		return "partial"
	case unpriced > 0:
		return "unknown"
	default:
		return "estimated"
	}
}

func toSessionView(s *model.Session) *session.SessionView {
	return &session.SessionView{
		SessionID:         s.SessionID,
		CaseID:            s.CaseID,
		Owner:             s.Owner,
		Entry:             s.Entry,
		Host:              s.Host,
		Status:            s.Status,
		CurrentStep:       s.CurrentStep,
		Title:             s.Title,
		FinalReport:       s.FinalReport,
		TraceID:           s.TraceID,
		PromptTokens:      s.PromptTokens,
		CompletionTokens:  s.CompletionTokens,
		LlmCalls:          s.LLMCalls,
		CostUsd:           s.CostUSD,
		CostUnpricedCalls: optInt64(s.CostUnpricedCalls),
		CostStatus:        optStr(costStatusOf(s.LLMCalls, s.CostUnpricedCalls, s.CostUSD)),
		PinnedExpert:      s.PinnedExpert,
		PolicyMode:        s.PolicyMode,
		Cluster:           s.Cluster,
		Thinking:          s.Thinking,
		AutoContinues:     int32(s.AutoContinues),
		ConvMode:          s.ConvMode,
		CustomInstruction: s.CustomInstruction,
		TargetPending:     s.TargetPending,
		TeamSlug:          optStr(s.TeamID),
		ModelProfile:      optStr(s.ModelProfile),
		Creator:           optStr(s.Creator),
		// 0.23：项目空间归属（空=未归属）。
		ProjectID: optStr(s.ProjectID),
		// 主需求回链（LoopForge 会话主需求对齐；空=未关联）。
		RequirementID: optStr(s.RequirementID),
	}
}

// optInt64 零值 → nil（optional wire 省字节；#29 未配价计数缺省即 0）。
func optInt64(n int64) *int64 {
	if n == 0 {
		return nil
	}
	return &n
}

// optStr 值 → optional wire 字段指针（空串=nil 不外发零值；批次二百四十 team_slug）。
func optStr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// optBool false → nil 不外发零值（批六四八 unread：false=无未读，wire 面省字节）。
func optBool(b bool) *bool {
	if !b {
		return nil
	}
	return &b
}

func toStepViews(steps []model.CaseStep) []*session.StepView {
	out := make([]*session.StepView, 0, len(steps))
	for i := range steps {
		st := &steps[i]
		parent := int64(0) // 0 = 顶层环节
		if st.ParentStepID != nil {
			parent = int64(*st.ParentStepID)
		}
		out = append(out, &session.StepView{
			ID:           int64(st.ID),
			AgentSlug:    st.AgentSlug,
			StepType:     st.StepType,
			Status:       st.Status,
			Error:        st.Error,
			Report:       string(st.ReportJSON), // protocol.Report JSON 串；空=未产出
			ParentStepID: parent,
			Seq:          int32(st.Seq),
			Depth:        int32(st.Depth),
			StartedAt:    optTimeString(st.StartedAt),
			FinishedAt:   optTimeString(st.FinishedAt),
		})
	}
	return out
}

func toApprovalView(a *model.Approval) *approval.ApprovalView {
	return &approval.ApprovalView{
		ApprovalID:        a.ApprovalID,
		CaseID:            a.CaseID,
		Status:            a.Status,
		RequestType:       a.RequestType,
		RiskLevel:         int64(a.RiskLevel),
		DecisionNote:      a.DecisionNote,
		SessionID:         a.SessionID,
		LlmRiskAssessment: string(a.LLMRiskAssessment), // JSON 串直读（thrift 无透传类型）
		PlanReport:        string(a.PlanReport),
		ExpiresAt:         a.ExpiresAt.Format(time.RFC3339),
		L4FirstAt:         optTime(a.L4FirstAt),
		DecidedBy:         a.DecidedBy,
		DecidedAt:         optTime(a.DecidedAt),
		CreatedAt:         a.CreatedAt.Format(time.RFC3339),
		ApprovedSteps:     a.ApprovedSteps, // 批736：部分放行步骤集 JSON 串（空=全量）
	}
}

// toApprovalViews 批量转换（列表与快照共用；不要在半路各写一份循环——两份必然漂移）。
func toApprovalViews(rows []model.Approval) []*approval.ApprovalView {
	out := make([]*approval.ApprovalView, 0, len(rows))
	for i := range rows {
		out = append(out, toApprovalView(&rows[i]))
	}
	return out
}

// optTime 可空时间 → RFC3339 串（nil 保持 null/缺省）。
func optTime(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := t.Format(time.RFC3339)
	return &s
}

// optTimeString 可空时间 → RFC3339 串（nil 返回空串；StepView 起止时间用）。
func optTimeString(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.Format(time.RFC3339)
}

// nonNil thrift list 零值归一：nil → 空切片——null 序列化会炸前端 .length（批次二十七
// 收敛散布 20+ 处的逐字段 3 行 if）。
func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

// parseRunAt 可选 RFC3339 一次性触发时间（Automation Create/Update 共用）；非法回 400
// 并返回 ok=false，调用方据此 return。
func parseRunAt(c *app.RequestContext, raw string) (*time.Time, bool) {
	if raw == "" {
		return nil, true
	}
	t, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		codedErrorResp(c, 400, errcode.ReqInvalid, "run_at 须为 RFC3339: "+err.Error(), nil)
		return nil, false
	}
	return &t, true
}

// ── 批B4 裸 Query 定参器（收编散布 handler 的裸 Query 校验；非法一律 400+REQ_INVALID，
// 互斥类 400+PAGINATION_INVALID_COMBINATION——error_code 信封经 failCoded 单源出线）──

// eventsQuery GetSessionEvents 定参结果（format/limit/before/frames 裸 Query 与
// after IDL query 字段归一后的单一查询形态，JSON 回填与 SSE 两路共用）。
type eventsQuery struct {
	Format        string
	Limit         int
	Before, After uint64
	// Frames 帧档（批C1）：空=全量（缺省，老前端零回归）；"report"=报告档
	// （AllowReportFrame 四帧白名单）。合法值单源在本结构体与 parseSessionEventsQuery。
	Frames string
}

// FramesReport frames=report 帧档取值（批C1）：报告档唯一合法档位字面量。
const FramesReport = "report"

// parseSessionEventsQuery 事件面查询参数定参（批B4）：format=json 为 REST 回填模式，
// limit 回填页大小（缺省 500，1~2000），before 向后翻页游标与 after 前向游标**互斥**
// ——此前 before 静默优先、同传无告警，契约化后同传 400+PAGINATION_INVALID_COMBINATION。
// after 沿用 IDL query 字段（req.After）；before/limit/format 沿用裸 Query 形态（零 IDL）。
// frames 帧档（批C1）：report=报告档；缺省=全量；非法值 400+REQ_INVALID（此前无此参
// 数，全量是唯一形态——缺省语义零变化）。
func parseSessionEventsQuery(c *app.RequestContext, req *session.GetSessionEventsReq) (eventsQuery, *errcode.CodedError) {
	q := eventsQuery{Format: strings.TrimSpace(c.Query("format")), Limit: 500}
	if rawFrames := strings.TrimSpace(c.Query("frames")); rawFrames != "" {
		if rawFrames != FramesReport {
			return q, errcode.New(errcode.ReqInvalid, 400, "frames 须为 report（缺省=全量）")
		}
		q.Frames = rawFrames
	}
	rawBefore, rawAfter := strings.TrimSpace(c.Query("before")), strings.TrimSpace(c.Query("after"))
	hasAfter := rawAfter != "" || (req.After != nil && *req.After > 0)
	if rawBefore != "" && hasAfter {
		return q, errcode.New(errcode.PaginationInvalidCombination, 400, "before 与 after 参数互斥，不可同时传入")
	}
	if rawLimit := strings.TrimSpace(c.Query("limit")); rawLimit != "" {
		v, err := strconv.Atoi(rawLimit)
		if err != nil || v <= 0 || v > 2000 {
			return q, errcode.New(errcode.ReqInvalid, 400, "limit 须为 1~2000 之间的整数")
		}
		q.Limit = v
	}
	if rawBefore != "" {
		v, err := strconv.ParseUint(rawBefore, 10, 64)
		if err != nil || v == 0 {
			return q, errcode.New(errcode.ReqInvalid, 400, "before 须为正整数事件游标")
		}
		q.Before = v
	}
	if req.After != nil && *req.After > 0 {
		q.After = uint64(*req.After)
	}
	return q, nil
}

// parseReportView 终报受众分档参数（批B4 收编）：空=完整档、full、summary 三态合法，
// 其余 400+REQ_INVALID——此前 view=bad 静默按完整档出，契约化后显式拒绝。
func parseReportView(c *app.RequestContext) (string, *errcode.CodedError) {
	view := strings.TrimSpace(c.Query("view"))
	switch view {
	case "", string(protocol.ViewFull), string(protocol.ViewSummary):
		return view, nil
	}
	return "", errcode.New(errcode.ReqInvalid, 400, "view 须为 full|summary（空=完整档）")
}

// overviewDaysValid 总览聚合窗口档位（与 service 层 overviewWindows 同值；service
// clampWindowDays 兜底保留，handler 侧契约化显式拒绝为第一道闸）。
var overviewDaysValid = map[int]bool{7: true, 14: true, 30: true}

// parseOverviewDays 总览聚合窗口（批B4 收编）：缺省 7；仅 7/14/30 合法，其余（垃圾
// 字面量/0/99 等）400+REQ_INVALID——此前非法值静默回落 7。
func parseOverviewDays(c *app.RequestContext) (int, *errcode.CodedError) {
	raw := strings.TrimSpace(c.Query("days"))
	if raw == "" {
		return 7, nil
	}
	v, err := strconv.Atoi(raw)
	if err != nil || !overviewDaysValid[v] {
		return 7, errcode.New(errcode.ReqInvalid, 400, "days 须为 7/14/30 档位之一")
	}
	return v, nil
}

// toAuditItemViews 事件行 → IDL 审计视图（ListAudit/Overview 共用映射）。
func toAuditItemViews(events []model.Event) []*audit.AuditItemView {
	out := make([]*audit.AuditItemView, 0, len(events))
	for i := range events {
		out = append(out, &audit.AuditItemView{
			ID: int64(events[i].ID), Type: events[i].Type, Level: events[i].Level,
			Payload: string(events[i].Payload), CreatedAt: isoTime(events[i].CreatedAt),
		})
	}
	return out
}

// toExpertView 名册行 → thrift 视图（spec 2026-09-10 §5）。
func toExpertView(r service.ExpertRow, capRuns int64, capRate float64) *expert.ExpertView {
	// thrift list 零值 nil 会序列化为 null，前端 .length 直接炸——统一归一空数组。
	keywords, domain, symptoms := nonNil(r.Keywords), nonNil(r.Domain), nonNil(r.Symptoms)
	if r.Extras == nil {
		r.Extras = map[string]string{}
	}
	skillViews := make([]*expert.ExpertSkillView, 0, len(r.Skills))
	refOf := func(name string) (agents.SkillRef, bool) {
		for _, ref := range r.SkillRefs {
			if ref.Name == name {
				return ref, true
			}
		}
		return agents.SkillRef{}, false
	}
	for _, m := range r.Skills {
		view := &expert.ExpertSkillView{
			Name: m.Name, Description: m.Description,
			Version: m.Version, Maturity: m.Maturity,
			Provides: m.Provides,
		}
		if view.Provides == nil {
			view.Provides = []string{}
		}
		// 文件基座约束随行下发（页面契约清单；挂摘覆盖的技能名可能不在基座，无约束）。
		if ref, ok := refOf(m.Name); ok {
			view.VersionRequired = ref.Version
			view.Optional = ref.Optional
		}
		skillViews = append(skillViews, view)
	}
	grants := r.Grants
	if grants == nil {
		grants = []string{}
	}
	// 工具级授权明细（批次三百二十五）：server+allow 白名单展开（unlimited 显式位）。
	grantTools := make([]*expert.ExpertGrantView, 0, len(r.GrantTools))
	for _, g := range r.GrantTools {
		tools := g.Tools
		if tools == nil {
			tools = []string{}
		}
		grantTools = append(grantTools, &expert.ExpertGrantView{
			Server: g.Server, Tools: tools, Unlimited: g.Unlimited,
		})
	}
	chainRefs := r.ChainRefs
	if chainRefs == nil {
		chainRefs = []string{}
	}
	return &expert.ExpertView{
		Slug:          r.Slug,
		Name:          r.Name,
		Pack:          r.Pack,
		Layer:         r.Layer,
		Kind:          r.Kind,
		RoutePriority: r.Priority,
		RouteGroup:    r.Group,
		RouteKeywords: keywords,
		Domain:        domain,
		Symptoms:      symptoms,
		RouteDesc:     r.RouteDesc,
		Enabled:       r.Enabled,
		Locked:        r.Locked,
		Extras:        r.Extras,
		Skills:        skillViews,
		FileSkills:    r.FileSkills,
		Overridden:    r.Overridden,
		Grants:        grants,
		GrantTools:    grantTools,
		ChainRefs:     chainRefs,
		Runs:          capRuns,
		SuccessRate:   capRate,
	}
}

// toAutomationView 规则视图。recent=最近运行摘要（批681 健康条；单规则响应可传 nil）。
func toAutomationView(a *model.Automation, recent []model.AutomationRun) *automation.AutomationView {
	return &automation.AutomationView{
		ID: a.ID, Title: a.Title, Enabled: a.Enabled,
		TriggerType: a.TriggerType, CronExpr: a.CronExpr,
		RunAt: optTimeString(a.RunAt), Entry: a.Entry, Input: a.Input, Host: a.Host,
		Overlap: a.OverlapPolicy, MaxRuns: int64(a.MaxRuns), RunCount: int64(a.RunCount),
		Status: a.Status, NextRunAt: optTimeString(a.NextRunAt), LastRunAt: optTimeString(a.LastRunAt),
		LastSessionID: a.LastSessionID, CreatedBy: a.CreatedBy,
		CreatedAt: isoTime(a.CreatedAt), UpdatedAt: isoTime(a.UpdatedAt),
		ExpertSlug: a.ExpertSlug, PolicyMode: a.PolicyMode, Cluster: a.Cluster,
		TeamID:       a.TeamID,
		ScheduleRule: scheduleRuleJSONToIDL(a.ScheduleRule),
		LastError:    a.LastError,
		// 健康面（批681）：配置 + 连败 + 最近运行。
		FailureThreshold:    int64(a.FailureThreshold),
		AutoPauseOnFailure:  a.AutoPauseOnFailure,
		ConsecutiveFailures: int64(a.ConsecutiveFailures),
		RecentRuns:          toAutomationRunViews(recent),
	}
}

// scheduleRuleJSONToIDL model 的 schedule_rule JSON text 列 → IDL ScheduleRule struct。
// 坏数据(存量手填/迁移残留)返回 nil 不炸列表——展示侧降级为 cron 兼容回退。
func scheduleRuleJSONToIDL(s string) *automation.ScheduleRule {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	var r automation.ScheduleRule
	if err := json.Unmarshal([]byte(s), &r); err != nil {
		return nil
	}
	return &r
}

// scheduleRuleIDLToJSON IDL ScheduleRule struct → model 的 schedule_rule JSON text 列。
// req 为 nil(未携带)返回 ""——部分提交语义的空=不改。
func scheduleRuleIDLToJSON(r *automation.ScheduleRule) string {
	if r == nil {
		return ""
	}
	b, err := json.Marshal(r)
	if err != nil {
		return ""
	}
	return string(b)
}

func toAutomationViews(list []model.Automation, digests map[string][]model.AutomationRun) []*automation.AutomationView {
	out := make([]*automation.AutomationView, 0, len(list))
	for i := range list {
		out = append(out, toAutomationView(&list[i], digests[list[i].ID]))
	}
	return out
}

// toChainView 链模板视图（node_count 由 spec 解析计算——列表页直显规模，前端免解析 YAML；
// spec 坏行按 0 兜底：列表不因单行坏 spec 挂掉，详情/启停时才给完整校验错误）。
func toChainView(t *model.ChainTemplate) *chain.ChainTemplateView {
	nodeCount := int64(0)
	if def, err := service.ParseChainSpec(t.Slug, t.Spec); err == nil {
		// 节点数单源（v2 树=扁平节点数 / v3 图=顶点数）——图模型下按树算会得 0，
		// 列表页显示「0 个节点」而实际有节点。
		nodeCount = int64(agents.ChainNodeCount(def))
	}
	return &chain.ChainTemplateView{
		ID: t.ID, Slug: t.Slug, Name: t.Name, Description: t.Description,
		SpecYaml: string(t.Spec), Enabled: t.Enabled, NodeCount: nodeCount,
		CreatedBy: t.CreatedBy, CreatedAt: isoTime(t.CreatedAt), UpdatedAt: isoTime(t.UpdatedAt),
		TeamID: t.TeamID,
	}
}

func toChainViews(list []model.ChainTemplate) []*chain.ChainTemplateView {
	out := make([]*chain.ChainTemplateView, 0, len(list))
	for i := range list {
		out = append(out, toChainView(&list[i]))
	}
	return out
}

func toAutomationRunView(r *model.AutomationRun) *automation.AutomationRunView {
	fire := ""
	manual := false
	if r.FireTS < 0 {
		manual = true // 立即执行占位负时刻：无排期锚点语义
	} else if r.FireTS > 0 {
		fire = isoTime(time.Unix(r.FireTS, 0))
	}
	return &automation.AutomationRunView{
		ID: int64(r.ID), AutomationID: r.AutomationID, FireTs: fire, Manual: manual,
		Status: r.Status, SessionID: r.SessionID, Error: r.Error, CreatedAt: isoTime(r.CreatedAt),
		Outcome: r.Outcome, TraceID: optStr(r.TraceID),
	}
}

func toAutomationRunViews(list []model.AutomationRun) []*automation.AutomationRunView {
	out := make([]*automation.AutomationRunView, 0, len(list))
	for i := range list {
		out = append(out, toAutomationRunView(&list[i]))
	}
	return out
}

func ticketSourceViewOf(s *model.TicketSource) *ticket.TicketSourceView {
	v := &ticket.TicketSourceView{
		Slug: s.Slug, CredentialRef: s.CredentialRef, Jql: s.JQL, Entry: s.Entry,
		Project: s.Project, PollIntervalSec: int32(s.PollIntervalSec), Enabled: s.Enabled,
		CreatedBy: s.CreatedBy, CreatedAt: isoTime(s.CreatedAt), UpdatedAt: isoTime(s.UpdatedAt),
		TeamID: s.TeamID,
	}
	if s.LastPollAt != nil {
		v.LastPollAt = isoTime(*s.LastPollAt)
	}
	return v
}

// toRequirementView requirement row -> IDL view (M1b). sessionIDs non-nil only
// for the detail endpoint; runState derived badge (empty = idle).
func toRequirementView(row *model.Requirement, sessionIDs []string, runState string) *requirement.RequirementView {
	v := &requirement.RequirementView{
		Title:         row.Title,
		Status:        row.Status,
		Priority:      row.Priority,
		Owner:         optStr(row.Owner),
		DeliveryState: optStr(row.DeliveryState),
		SourceType:    row.SourceType,
		TeamSlug:      optStr(row.TeamID),
		RunState:      optStr(runState),
		ChainSlug:     optStr(row.ChainSlug),
		RequirementID: int64(row.ID),
		CreatedAt:     isoTime(row.CreatedAt),
		UpdatedAt:     isoTime(row.UpdatedAt),
	}
	if row.SourceType != "manual" {
		v.SourceRef = optStr(row.SourceRef)
	}
	if sessionIDs != nil {
		v.SessionIds = append([]string(nil), sessionIDs...)
	}
	return v
}

// toRequirementViews bulk mapping with derived run states (service-backed).
func toRequirementViews(svc *service.RequirementSvc, ctx context.Context, items []model.Requirement, sessionIDs map[string][]string) []*requirement.RequirementView {
	ids := make([]string, 0, len(items))
	for i := range items {
		ids = append(ids, fmt.Sprintf("%d", items[i].ID))
	}
	runStates, _ := svc.RunStates(ctx, ids)
	views := make([]*requirement.RequirementView, 0, len(items))
	for i := range items {
		views = append(views, toRequirementView(&items[i], sessionIDs[fmt.Sprintf("%d", items[i].ID)], runStates[fmt.Sprintf("%d", items[i].ID)]))
	}
	return views
}
