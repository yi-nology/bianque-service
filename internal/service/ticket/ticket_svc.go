// ticket_svc.go — 工单回写适配器（批次九十九，PHASE4 G8；闭环另一向）：
// 诊断结论回写工单系统（Jira REST 评论 / PagerDuty Events API v2 备注），补齐
// 「告警→诊断→回写工单」的闭环末段。出站经 netguard 过闸（SSRF）+ 凭证平面直传
// （密钥不进 LLM 上下文）；适配器无状态（HTTP 语义，重试由调用方 webhook 重投承担）。
//
// 范围（v1 如实声明）：只做「结论回写」（Jira comment / PagerDuty note）——工单创建/
// 状态流转/双向取单为 v2 面；URL 凭证字段支持 Jira Cloud（atlassian.net）与自建
// Server/DC 同构路径 /rest/api/2/issue/{key}/comment。
package ticket

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/oagentkit/guardx/logredact"
	"github.com/oagentkit/textx/textutil"
	ekiterrors "github.com/oekit/pkg/errors"

	"git.enjoye.top/enjoydream/bianque/internal/egress"
	"git.enjoye.top/enjoydream/bianque/internal/service/common"
	"github.com/yi-nology/goagent-kernel/pii"
)

// jiraBaseOf Jira base 归一（包级函数便于测试换 httptest 假端点）。
var jiraBaseOf = func(base string) string { return strings.TrimSuffix(base, "/") }

// pdURL PagerDuty Events v2 端点（包级变量：测试换 httptest 假端点）。
var pdURL = "https://events.pagerduty.com/v2/en/note"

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

// TicketSvc 工单回写面（无状态；HTTP 客户端 10s 超时+不跟随重定向）。
type TicketSvc struct {
	// client 生产语义：回环不放行（工单回写是外部输入面）。
	client *http.Client
	// clientLoopback 测试语义：仅当目标显式 AllowLoopback=true 时才用得上
	// （测试打 httptest 的 127.0.0.1）。**只在测试里放宽**，生产路径不放宽。
	clientLoopback *http.Client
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
		client:         egress.Ticket(false).MustClient(base()),
		clientLoopback: egress.Ticket(true).MustClient(base()),
	}
}

// clientFor 按目标选客户端：放行面**跟着目标走**，两层才同口径。
//
// 为什么不能只留一个 client：拨号层是**按连接**判的，校验层是**按 URL** 判的。
// 回环这一位是「按目标配置」的（TicketTarget.AllowLoopback）——若拨号层取
// 「最宽」（永远放行回环），则「DNS 改口到 127.0.0.1」这种 rebinding 会在
// 拨号层被放行，而写面拒了——**分层放行，且是安全那一侧被破**。
// 若拨号层取「最严」（永远拒回环），则测试打自己的 httptest 假服务器连不上——
// 有人会因此把生产配置一起放宽，等于把窗口重新打开。
//
// 故：两份 client，按目标挑。生产目标恒 AllowLoopback=false，走 client。
func (s *TicketSvc) clientFor(t TicketTarget) *http.Client {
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

// PostComment 回写结论到工单（netguard 出站闸 → 适配器分发 → 2xx 判成功）。
// 返回 (adapter 原始响应摘要, error)。
func (s *TicketSvc) PostComment(ctx context.Context, t TicketTarget, p TicketPayload) (string, error) {
	switch t.Adapter {
	case TicketJira:
		return s.postJira(ctx, t, p)
	case TicketPagerDuty:
		return s.postPagerDuty(ctx, t, p)
	default:
		return "", ekiterrors.NewBadRequestError("工单适配器非法（jira|pagerduty）: " + t.Adapter)
	}
}

// commentBody 组装回写正文（脱敏〔凭据+PII 价值面，批次二百七十八〕+截断；
// 标题/状态/回链/摘要四段）。
func commentBody(p TicketPayload) string {
	var b strings.Builder
	fmt.Fprintf(&b, "[扁鹊诊断] %s（会话 %s，终态 %s）\n\n", p.Title, p.SessionID, p.Status)
	b.WriteString(textutil.TruncEllipsis(common.PiiRedact(pii.SurfaceOutput, logredact.Redact(p.Summary)), 1600))
	if p.URL != "" {
		b.WriteString("\n\n回链: " + p.URL)
	}
	return b.String()
}

// postJira Jira REST 评论：POST {base}/rest/api/2/issue/{key}/comment
// Basic 认证（user:apiToken）；Cloud 与 Server/DC 路径同构。
func (s *TicketSvc) postJira(ctx context.Context, t TicketTarget, p TicketPayload) (string, error) {
	if strings.TrimSpace(t.BaseURL) == "" || strings.TrimSpace(t.Cred) == "" || strings.TrimSpace(t.IssueKey) == "" {
		return "", ekiterrors.NewBadRequestError("jira 回写需 base_url/credential/issue_key 三项")
	}
	if err := egress.Ticket(t.AllowLoopback).Check(t.BaseURL); err != nil {
		return "", ekiterrors.NewBadRequestError("base_url 被出站守卫拒绝: " + err.Error())
	}
	body, err := json.Marshal(map[string]string{"body": commentBody(p)})
	if err != nil {
		return "", err
	}
	url := strings.TrimSuffix(jiraBaseOf(t.BaseURL), "/") + "/rest/api/2/issue/" + t.IssueKey + "/comment"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.SetBasicAuth(strings.SplitN(t.Cred, ":", 2)[0], strings.SplitN(t.Cred, ":", 2)[1])
	resp, err := s.clientFor(t).Do(req)
	if err != nil {
		return "", fmt.Errorf("jira 不可达: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
	if resp.StatusCode/100 != 2 {
		return "", fmt.Errorf("jira 回写 %d: %.200s", resp.StatusCode, raw)
	}
	return fmt.Sprintf("jira %s 已回写（HTTP %d）", t.IssueKey, resp.StatusCode), nil
}

// postPagerDuty Events API v2 备注：POST https://events.pagerduty.com/v2/en/note
// （Routing Key + dedup_key=告警指纹）；v2 响应 202 即受理。
func (s *TicketSvc) postPagerDuty(ctx context.Context, t TicketTarget, p TicketPayload) (string, error) {
	if strings.TrimSpace(t.Cred) == "" {
		return "", ekiterrors.NewBadRequestError("pagerduty 回写需 routing key")
	}
	body, err := json.Marshal(map[string]any{
		"routing_key":  t.Cred,
		"event_action": "annotate",
		"dedup_key":    p.SessionID, // 会话 id 作去重锚（同会话多备注不重复建事件）
		"payload": map[string]any{
			"note": commentBody(p),
		},
	})
	_ = pdURL
	if err != nil {
		return "", err
	}
	if err := egress.Ticket(t.AllowLoopback).Check(pdURL); err != nil {
		return "", ekiterrors.NewBadRequestError("pagerduty 端点被出站守卫拒绝: " + err.Error())
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, pdURL, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.clientFor(t).Do(req)
	if err != nil {
		return "", fmt.Errorf("pagerduty 不可达: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
	if resp.StatusCode != http.StatusAccepted {
		return "", fmt.Errorf("pagerduty 回写 %d: %.200s", resp.StatusCode, raw)
	}
	return fmt.Sprintf("pagerduty 备注已受理（HTTP %d）", resp.StatusCode), nil
}

// ── 工单 v2（批次一百零一续）：Jira 创建/流转/搜索原语——供后续「诊断自动开单」
// 与双向取单消费；本批只落 adapter 原语+单测，管理面/触发器为下一段。──

// JiraIssue 搜索结果条目。
type JiraIssue struct {
	Key     string `json:"key"`
	Summary string `json:"summary"`
	Status  string `json:"status"`
}

// jiraAuth Jira Basic 认证头值（user:token → Base64）。
func jiraAuth(cred string) string {
	pair := strings.SplitN(cred, ":", 2)
	if len(pair) == 2 {
		return "Basic " + base64.StdEncoding.EncodeToString([]byte(cred))
	}
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(cred))
}

// CreateJiraIssue 创建工单（project/issuetype/summary/description；description
// logredact 后截断 4000——Jira 描述字段上限内）。
func (s *TicketSvc) CreateJiraIssue(ctx context.Context, t TicketTarget, project, issuetype, summary, description string) (string, error) {
	if strings.TrimSpace(t.BaseURL) == "" || strings.TrimSpace(t.Cred) == "" ||
		strings.TrimSpace(project) == "" || strings.TrimSpace(issuetype) == "" || strings.TrimSpace(summary) == "" {
		return "", ekiterrors.NewBadRequestError("jira 创建需 base_url/credential/project/issuetype/summary")
	}
	if err := egress.Ticket(t.AllowLoopback).Check(t.BaseURL); err != nil {
		return "", ekiterrors.NewBadRequestError("base_url 被出站守卫拒绝: " + err.Error())
	}
	desc := textutil.TruncEllipsis(common.PiiRedact(pii.SurfaceOutput, logredact.Redact(description)), 4000)
	body, err := json.Marshal(map[string]any{
		"fields": map[string]any{
			"project":     map[string]string{"key": project},
			"issuetype":   map[string]string{"name": issuetype},
			"summary":     common.PiiRedact(pii.SurfaceOutput, logredact.Redact(summary)),
			"description": desc,
		},
	})
	if err != nil {
		return "", err
	}
	url := jiraBaseOf(t.BaseURL) + "/rest/api/2/issue"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", jiraAuth(t.Cred))
	resp, err := s.clientFor(t).Do(req)
	if err != nil {
		return "", fmt.Errorf("jira 不可达: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
	if resp.StatusCode/100 != 2 {
		return "", fmt.Errorf("jira 创建 %d: %.200s", resp.StatusCode, raw)
	}
	var out struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || out.Key == "" {
		return "", fmt.Errorf("jira 创建响应缺 key（HTTP %d）", resp.StatusCode)
	}
	return out.Key, nil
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
	body, err := json.Marshal(map[string]any{"transition": map[string]string{"id": transitionID}})
	if err != nil {
		return err
	}
	url := jiraBaseOf(t.BaseURL) + "/rest/api/2/issue/" + issueKey + "/transitions"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", jiraAuth(t.Cred))
	resp, err := s.clientFor(t).Do(req)
	if err != nil {
		return fmt.Errorf("jira 不可达: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("jira 流转 %d: %.200s", resp.StatusCode, raw)
	}
	return nil
}

// SearchJiraIssues JQL 搜索（宽口径原样透传 JQL；返回 key/summary/status 列表）。
func (s *TicketSvc) SearchJiraIssues(ctx context.Context, t TicketTarget, jql string, maxResults int) ([]JiraIssue, error) {
	if strings.TrimSpace(t.BaseURL) == "" || strings.TrimSpace(t.Cred) == "" || strings.TrimSpace(jql) == "" {
		return nil, ekiterrors.NewBadRequestError("jira 搜索需 base_url/credential/jql")
	}
	if err := egress.Ticket(t.AllowLoopback).Check(t.BaseURL); err != nil {
		return nil, ekiterrors.NewBadRequestError("base_url 被出站守卫拒绝: " + err.Error())
	}
	if maxResults <= 0 || maxResults > 100 {
		maxResults = 20
	}
	url := fmt.Sprintf("%s/rest/api/2/search?jql=%s&maxResults=%d&fields=key,summary,status",
		jiraBaseOf(t.BaseURL), strings.ReplaceAll(strings.ReplaceAll(url.QueryEscape(jql), "+", "%20"), "%20", "+"), maxResults)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", jiraAuth(t.Cred))
	resp, err := s.clientFor(t).Do(req)
	if err != nil {
		return nil, fmt.Errorf("jira 不可达: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	if resp.StatusCode/100 != 2 {
		return nil, fmt.Errorf("jira 搜索 %d: %.200s", resp.StatusCode, raw)
	}
	var out struct {
		Issues []struct {
			Key    string `json:"key"`
			Fields struct {
				Summary string `json:"summary"`
				Status  struct {
					Name string `json:"name"`
				} `json:"status"`
			} `json:"fields"`
		} `json:"issues"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("jira 搜索响应非法: %w", err)
	}
	issues := make([]JiraIssue, 0, len(out.Issues))
	for _, it := range out.Issues {
		issues = append(issues, JiraIssue{Key: it.Key, Summary: it.Fields.Summary, Status: it.Fields.Status.Name})
	}
	return issues, nil
}
