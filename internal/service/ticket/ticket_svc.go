// ticket_svc.go — 工单回写适配器（批次九十九，PHASE4 G8；闭环另一向）：
// 诊断结论回写工单系统（Jira REST 评论 / PagerDuty Events API v2 备注），补齐
// 「告警→诊断→回写工单」的闭环末段。出站经 netguard 过闸（SSRF）+ 凭证平面直传
// （密钥不进 LLM 上下文）；适配器无状态（HTTP 语义，重试由调用方 webhook 重投承担）。
//
// 范围（v1 如实声明）：只做「结论回写」（Jira comment / PagerDuty note）——工单创建/
// 状态流转/双向取单为 v2 面；URL 凭证字段支持 Jira Cloud（atlassian.net）与自建
// Server/DC 同构路径 /rest/api/2/issue/{key}/comment。
//
// ⭐ HTTP 与线格式 = github.com/yi-nology/gopkg/ticket（gopkg#15 下沉自本文件，批次
// 五百七十四收编）：jira 评论 / 创建 / 流转 / JQL 搜索（含自动翻页原语）与 pagerduty
// Events v2 备注全在上游。本包只留**产品面**：目标/回写体类型、出站守卫（egress 按
// 目标面选 client）、外发前 PII+凭据脱敏、以及注释正文的品牌头（`[扁鹊诊断]`）。
//
// 文案差异（如实记录）：上游 CommentBody 的正文骨架是「品牌头(Header) 空行
// 标题（会话 X，状态 Y）空行 摘要 空行 回链」且用「状态」——本仓旧版是
// 「[扁鹊诊断] 标题（会话 X，终态 Y）」同行；判定面（回写体四段齐全 + 脱敏）不变，
// 措辞随单源收口。
package ticket

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/oagentkit/guardx/logredact"
	ekiterrors "github.com/oekit/pkg/errors"
	"github.com/oekit/pkg/pagination"

	"git.enjoye.top/enjoydream/bianque/internal/egress"
	"git.enjoye.top/enjoydream/bianque/internal/service/common"
	"github.com/oekit/pkg/pii"
	gkticket "github.com/yi-nology/gopkg/ticket"
)

// pdURL PagerDuty Events v2 端点（包级变量：测试换 httptest 假端点）。
var pdURL = gkticket.DefaultPagerDutyURL

// TicketAdapter 工单系统类型词表。
const (
	TicketJira      = "jira"      // Server/DC 与 Cloud 同构 REST（Basic = user:token）
	TicketPagerDuty = "pagerduty" // Events API v2（Routing Key）
)

// TicketTarget 工单回投目标（凭证平面录入；告警/链回写按名称引用）。
type TicketTarget struct {
	Adapter  string // jira|pagerduty
	BaseURL  string // jira: https://host（netguard 过闸）；pagerduty: 恒 events.pagerduty.com
	Cred     string // Basic user:token（jira）或 Routing Key（pagerduty）
	IssueKey string // jira 工单键（PROJ-123）；pagerduty 空即可（dedup_key 走告警指纹）
	// AllowLoopback 测试缝（零值=false=生产语义：回环一律拒——工单回写是外部输入面）。
	AllowLoopback bool
}

// JiraIssue 搜索结果条目（= gkticket.JiraIssue）。
type JiraIssue = gkticket.JiraIssue

// TicketSvc 工单回写面（无状态；HTTP 客户端 10s 超时+不跟随重定向）。
type TicketSvc struct {
	// client 生产语义：回环不放行（工单回写是外部输入面）。
	client *gkticket.Client
	// clientLoopback 测试语义：仅当目标显式 AllowLoopback=true 时才用得上
	// （测试打 httptest 的 127.0.0.1）。**只在测试里放宽**，生产路径不放宽。
	clientLoopback *gkticket.Client
}

func NewTicketSvc() *TicketSvc {
	base := func() *http.Client {
		return &http.Client{
			Timeout: 10 * time.Second,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				return http.ErrUseLastResponse // 重定向可把已过守卫的 URL 引到任意内网（SSRF 绕行）
			},
		}
	}
	return &TicketSvc{
		client:         gkticket.New(gkticket.Options{HTTPClient: egress.Ticket(false).MustClient(base()), PagerDutyURL: pdURL}),
		clientLoopback: gkticket.New(gkticket.Options{HTTPClient: egress.Ticket(true).MustClient(base()), PagerDutyURL: pdURL}),
	}
}

// clientFor 按目标选客户端：放行面**跟着目标走**，两层才同口径。
//
// 为什么不能只留一个 client：拨号层是**按连接**判的，校验层是**按 URL** 判的。
// 回环这一位是「按目标配置」的（TicketTarget.AllowLoopback）——若拨号层取
// 「最宽」（永远放行回环），则「DNS 改口到 127.0.0.1」这种 rebinding 会在拨号层
// 被放行，而写面拒了——**分层放行，且是安全那一侧被破**。
// 若拨号层取「最严」（永远拒回环），则测试打自己的 httptest 假服务器连不上——
// 有人会因此把生产配置一起放宽，等于把窗口重新打开。
//
// 故：两份 client，按目标挑。生产目标恒 AllowLoopback=false，走 client。
func (s *TicketSvc) clientFor(t TicketTarget) *gkticket.Client {
	if t.AllowLoopback {
		return s.clientLoopback
	}
	return s.client
}

// TicketPayload 回写体（会话终态钩子组装：摘要+建议+回链）。
type TicketPayload struct {
	SessionID string
	Status    string
	Title     string
	Summary   string // FinalReport 摘要（logredact 后）
	URL       string // 控制台会话回链（可选）
}

// toTarget 本地目标 → 上游目标（字段名不同：Cred→Credential）。
func toTarget(t TicketTarget) gkticket.Target {
	return gkticket.Target{
		Adapter:    gkticket.Adapter(t.Adapter),
		BaseURL:    t.BaseURL,
		Credential: t.Cred,
		IssueKey:   t.IssueKey,
	}
}

// payloadOf 本地回写体 → 上游载荷：外发前**双层脱敏**（PII 价值面 + 凭据形态，
// 批次二百七十八）由本仓负责（上游约定 Summary 由宿主先脱敏）。
func payloadOf(p TicketPayload) gkticket.Payload {
	return gkticket.Payload{
		Header:    "[扁鹊诊断]",
		SessionID: p.SessionID,
		Status:    p.Status,
		Title:     p.Title,
		Summary:   common.PiiRedact(pii.SurfaceOutput, logredact.Redact(p.Summary)),
		URL:       p.URL,
	}
}

// PostComment 回写结论到工单（netguard 出站闸 → 上游适配器分发 → 2xx 判成功）。
// 返回 (adapter 原始响应摘要, error)。
func (s *TicketSvc) PostComment(ctx context.Context, t TicketTarget, p TicketPayload) (string, error) {
	switch t.Adapter {
	case TicketJira:
		if strings.TrimSpace(t.BaseURL) == "" || strings.TrimSpace(t.Cred) == "" || strings.TrimSpace(t.IssueKey) == "" {
			return "", ekiterrors.NewBadRequestError("jira 回写需 base_url/credential/issue_key 三项")
		}
		if err := egress.Ticket(t.AllowLoopback).Check(t.BaseURL); err != nil {
			return "", ekiterrors.NewBadRequestError("base_url 被出站守卫拒绝: " + err.Error())
		}
	case TicketPagerDuty:
		if strings.TrimSpace(t.Cred) == "" {
			return "", ekiterrors.NewBadRequestError("pagerduty 回写需 routing key")
		}
		if err := egress.Ticket(t.AllowLoopback).Check(pdURL); err != nil {
			return "", ekiterrors.NewBadRequestError("pagerduty 端点被出站守卫拒绝: " + err.Error())
		}
	default:
		return "", ekiterrors.NewBadRequestError("工单适配器非法（jira|pagerduty）: " + t.Adapter)
	}
	return s.clientFor(t).PostComment(ctx, toTarget(t), payloadOf(p))
}

// commentBody 组装回写正文（脱敏 + 截断 + 品牌头；判定面单测直调）。
func commentBody(p TicketPayload) string {
	return gkticket.CommentBody(payloadOf(p))
}

// CreateJiraIssue 创建工单（project/issuetype/summary/description；description
// 脱敏后交上游截断 4000——Jira 描述字段上限内）。
func (s *TicketSvc) CreateJiraIssue(ctx context.Context, t TicketTarget, project, issuetype, summary, description string) (string, error) {
	if strings.TrimSpace(t.BaseURL) == "" || strings.TrimSpace(t.Cred) == "" ||
		strings.TrimSpace(project) == "" || strings.TrimSpace(issuetype) == "" || strings.TrimSpace(summary) == "" {
		return "", ekiterrors.NewBadRequestError("jira 创建需 base_url/credential/project/issuetype/summary")
	}
	if err := egress.Ticket(t.AllowLoopback).Check(t.BaseURL); err != nil {
		return "", ekiterrors.NewBadRequestError("base_url 被出站守卫拒绝: " + err.Error())
	}
	redacted := func(v string) string { return common.PiiRedact(pii.SurfaceOutput, logredact.Redact(v)) }
	return s.clientFor(t).CreateJiraIssue(ctx, toTarget(t), project, issuetype, redacted(summary), redacted(description))
}

// TransitionJiraIssue 流转工单状态（transitionID 从 Jira 工作流取； Cloud/Server 同构）。
func (s *TicketSvc) TransitionJiraIssue(ctx context.Context, t TicketTarget, issueKey, transitionID string) error {
	if strings.TrimSpace(t.BaseURL) == "" || strings.TrimSpace(t.Cred) == "" || strings.TrimSpace(issueKey) == "" ||
		strings.TrimSpace(transitionID) == "" {
		return ekiterrors.NewBadRequestError("jira 流转需 base_url/credential/issue_key/transition_id")
	}
	if err := egress.Ticket(t.AllowLoopback).Check(t.BaseURL); err != nil {
		return ekiterrors.NewBadRequestError("base_url 被出站守卫拒绝: " + err.Error())
	}
	return s.clientFor(t).TransitionJiraIssue(ctx, toTarget(t), issueKey, transitionID)
}

// SearchJiraIssues JQL 搜索（宽口径原样透传 JQL；返回 key/summary/status 列表）。
func (s *TicketSvc) SearchJiraIssues(ctx context.Context, t TicketTarget, jql string, maxResults int) ([]JiraIssue, error) {
	if strings.TrimSpace(t.BaseURL) == "" || strings.TrimSpace(t.Cred) == "" || strings.TrimSpace(jql) == "" {
		return nil, ekiterrors.NewBadRequestError("jira 搜索需 base_url/credential/jql")
	}
	if err := egress.Ticket(t.AllowLoopback).Check(t.BaseURL); err != nil {
		return nil, ekiterrors.NewBadRequestError("base_url 被出站守卫拒绝: " + err.Error())
	}
	maxResults = pagination.Policy{DefaultPageSize: gkticket.DefaultSearchMax, MaxPageSize: gkticket.MaxSearchMax, OverMax: pagination.OverMaxFallback}.NormalizeLimit(maxResults)
	return s.clientFor(t).SearchJiraIssues(ctx, toTarget(t), jql, maxResults)
}
