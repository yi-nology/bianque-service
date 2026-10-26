// Package bianque — 扁鹊外部接入 SDK（批次四百四十九）。
//
// 用途：让别的 Go 程序**直接复用扁鹊的工作流**——列工作流、跑一次工作流、在同一次
// 工作流的上下文里继续追问（二次提问）、订阅事件流。零第三方依赖（只用标准库），
// 拷一个文件就能用。
//
// # 三十秒上手
//
//	client := bianque.New("http://127.0.0.1:8990", os.Getenv("BQ_EXT_API_TOKEN"))
//
//	run, err := client.Run(ctx, "k8s-health",
//		bianque.RunOptions{Input: "看下这个集群的节点压力", Cluster: "106"})
//	if err != nil {
//		return err
//	}
//	run, err = client.Wait(ctx, run.RunID, bianque.WaitOptions{})
//
//	// 基于这次工作流的结论继续追问（**同会话**，上下文不丢）
//	ans, err := client.Ask(ctx, run.RunID, "哪个节点的内存最紧张？", bianque.AskOptions{})
//	fmt.Println(ans.Answer)
//
// # 语义要点（别踩）
//
//   - Ask 走**同会话续跑**：工作流此前采集到的事实、链的节点历史、记忆召回都在这一
//     次会话里 ⇒ 问的是「基于这次工作流结论」。想要独立的一轮，用 Run。
//   - 外部调用是**机器身份**（creator=extapi:server）、执行策略钉 plan：
//     诊断照跑，改动类动作仍须人在扁鹊控制台批（外部程序没有审批面）。
//   - 鉴权用 Bearer token（扁鹊侧 ext_api.token）；token 空 ⇒ 服务端拒绝启动，
//     本客户端不做「无 token 也能试」的兜底。
package bianque

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Client 外部接入客户端。
type Client struct {
	baseURL string
	token   string
	http    *http.Client
}

// New 构造客户端（baseURL 形如 http://127.0.0.1:8990；token 为接入凭据）。
//
// http.Client 缺省无整体超时：单次请求由 ctx 控速；长连（事件流）不该被整体超时掐断。
func New(baseURL, token string) *Client {
	return &Client{
		baseURL: strings.TrimRight(baseURL, "/"),
		token:   token,
		http:    &http.Client{},
	}
}

// WithHTTPClient 换掉底层 HTTP 客户端（自定义代理/TLS/超时）。
func (c *Client) WithHTTPClient(h *http.Client) *Client {
	if h != nil {
		c.http = h
	}
	return c
}

// Workflow 工作流（链模板）视图。
type Workflow struct {
	Slug        string `json:"slug"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Enabled     bool   `json:"enabled"`
	Source      string `json:"source"`
}

// Workflows 列工作流（平台全局链 + 包声明链）。
func (c *Client) Workflows(ctx context.Context) ([]Workflow, error) {
	var out struct {
		Workflows []Workflow `json:"workflows"`
	}
	if err := c.do(ctx, http.MethodGet, "/v1/workflows", nil, &out); err != nil {
		return nil, err
	}
	return out.Workflows, nil
}

// RunOptions 启动工作流运行的参数。
type RunOptions struct {
	// Input 本轮诉求（必填）。
	Input string
	// Host 目标主机（与 Cluster 互斥）。
	Host string
	// Cluster K8s 集群凭证名（与 Host 互斥）。
	Cluster string
	// Wait true=启动后同步等终态（等价于 Run 后再调 Wait）。
	Wait bool
	// TimeoutSeconds 同步等待上限（秒）；0=服务端缺省（900）。
	TimeoutSeconds int
}

// Run 工作流运行的当前态。
type Run struct {
	RunID            string  `json:"run_id"`
	CaseID           string  `json:"case_id,omitempty"`
	Workflow         string  `json:"workflow,omitempty"`
	Status           string  `json:"status"`
	CurrentStep      string  `json:"current_step,omitempty"`
	Title            string  `json:"title,omitempty"`
	Host             string  `json:"host,omitempty"`
	Cluster          string  `json:"cluster,omitempty"`
	Steps            []Step  `json:"steps,omitempty"`
	Report           string  `json:"report,omitempty"`
	ReportTruncated  bool    `json:"report_truncated,omitempty"`
	ElapsedMS        int64   `json:"elapsed_ms,omitempty"`
	PromptTokens     int64   `json:"prompt_tokens,omitempty"`
	CompletionTokens int64   `json:"completion_tokens,omitempty"`
	LLMCalls         int64   `json:"llm_calls,omitempty"`
	CostUSD          float64 `json:"cost_usd,omitempty"`
	CreatedAt        string  `json:"created_at,omitempty"`
	UpdatedAt        string  `json:"updated_at,omitempty"`
}

// Step 环节视图。
type Step struct {
	Seq        int    `json:"seq,omitempty"`
	Agent      string `json:"agent,omitempty"`
	Type       string `json:"type,omitempty"`
	Status     string `json:"status,omitempty"`
	Error      string `json:"error,omitempty"`
	StartedAt  string `json:"started_at,omitempty"`
	FinishedAt string `json:"finished_at,omitempty"`
}

// Terminal 运行是否已到终态。
func (r *Run) Terminal() bool {
	switch r.Status {
	case "succeeded", "failed", "cancelled", "timed_out":
		return true
	}
	return false
}

// Run 启动一次工作流运行（entry=chain，治理链零旁路）。
func (c *Client) Run(ctx context.Context, slug string, opts RunOptions) (*Run, error) {
	if strings.TrimSpace(slug) == "" {
		return nil, fmt.Errorf("bianque: 工作流标识不能为空")
	}
	if strings.TrimSpace(opts.Input) == "" {
		return nil, fmt.Errorf("bianque: 输入不能为空")
	}
	if opts.Host != "" && opts.Cluster != "" {
		return nil, fmt.Errorf("bianque: host 与 cluster 互斥")
	}
	body := map[string]any{"workflow": slug, "input": opts.Input}
	if opts.Host != "" {
		body["host"] = opts.Host
	}
	if opts.Cluster != "" {
		body["cluster"] = opts.Cluster
	}
	if opts.Wait {
		body["wait"] = true
	}
	if opts.TimeoutSeconds > 0 {
		body["timeout_seconds"] = opts.TimeoutSeconds
	}
	var run Run
	if err := c.do(ctx, http.MethodPost, "/v1/runs", body, &run); err != nil {
		return nil, err
	}
	return &run, nil
}

// Get 取运行快照。
func (c *Client) Get(ctx context.Context, runID string) (*Run, error) {
	var run Run
	if err := c.do(ctx, http.MethodGet, "/v1/runs/"+url.PathEscape(runID), nil, &run); err != nil {
		return nil, err
	}
	return &run, nil
}

// Report 取定稿报告全文。
func (c *Client) Report(ctx context.Context, runID string) (string, error) {
	var out struct {
		RunID  string `json:"run_id"`
		Status string `json:"status"`
		Report string `json:"report"`
	}
	if err := c.do(ctx, http.MethodGet, "/v1/runs/"+url.PathEscape(runID)+"/report", nil, &out); err != nil {
		return "", err
	}
	return out.Report, nil
}

// WaitOptions 等待参数。
type WaitOptions struct {
	// Timeout 等待上限；0=服务端缺省（900s）。
	Timeout time.Duration
	// Interval 轮询间隔；0=缺省（500ms）。
	Interval time.Duration
}

// Wait 等运行到终态（轮询会话状态——跨副本也收敛；事件流是进程内广播，不能当终态依据）。
func (c *Client) Wait(ctx context.Context, runID string, opts WaitOptions) (*Run, error) {
	interval := opts.Interval
	if interval <= 0 {
		interval = 500 * time.Millisecond
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 900 * time.Second
	}
	deadline := time.Now().Add(timeout)
	for {
		run, err := c.Get(ctx, runID)
		if err != nil {
			return nil, err
		}
		if run.Terminal() {
			return run, nil
		}
		if time.Now().After(deadline) {
			return run, fmt.Errorf("bianque: 等待运行终态超时（run=%s status=%s）", runID, run.Status)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(interval):
		}
	}
}

// AskOptions 二次提问参数。
type AskOptions struct {
	// Wait true=同步等本轮答复；false=立刻返回（事件流里收）。
	Wait bool
	// TimeoutSeconds 同步等待上限（秒）；0=服务端缺省。
	TimeoutSeconds int
}

// Answer 二次提问的答复。
type Answer struct {
	RunID     string `json:"run_id"`
	Question  string `json:"question"`
	Answer    string `json:"answer"`
	Status    string `json:"status"`
	Report    string `json:"report,omitempty"`
	ElapsedMS int64  `json:"elapsed_ms,omitempty"`
	TimedOut  bool   `json:"timed_out,omitempty"`
}

// Ask 在同一次工作流运行的会话上二次提问（**同会话续跑**，上下文不丢）。
func (c *Client) Ask(ctx context.Context, runID, question string, opts AskOptions) (*Answer, error) {
	if strings.TrimSpace(runID) == "" {
		return nil, fmt.Errorf("bianque: run id 不能为空")
	}
	if strings.TrimSpace(question) == "" {
		return nil, fmt.Errorf("bianque: 提问内容不能为空")
	}
	body := map[string]any{"question": question}
	if opts.Wait {
		body["wait"] = true
	}
	if opts.TimeoutSeconds > 0 {
		body["timeout_seconds"] = opts.TimeoutSeconds
	}
	var ans Answer
	if err := c.do(ctx, http.MethodPost, "/v1/runs/"+url.PathEscape(runID)+"/questions", body, &ans); err != nil {
		return nil, err
	}
	return &ans, nil
}

// Event 事件流帧。
type Event struct {
	// ID 事件游标（用于增量续订：传给 Events 的 after）。
	ID uint64
	// Type 事件类型（text_delta/report_delta/turn_ended/…）。
	Type string
	// Text 文本增量。
	Text string
	// Status 终态名（turn_ended）。
	Status string
	// Agent 环节专家。
	Agent string
	// StepStatus 环节状态。
	StepStatus string
}

// Events 订阅事件流（SSE）。
//
// after=上次收到的最大事件 ID ⇒ 追问时不会把上一轮正文重放一遍。
// 返回的 channel 在流结束/出错时关闭；错误通过 Events 的第二个返回值给出
// （首帧前的失败是同步错误，流中途的失败只能靠 ctx 与通道关闭感知——调用方
// 通常同时用 Wait 兜底）。
func (c *Client) Events(ctx context.Context, runID string, after uint64) (<-chan Event, error) {
	q := url.Values{}
	q.Set("after", strconv.FormatUint(after, 10))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		c.baseURL+"/v1/runs/"+url.PathEscape(runID)+"/events?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	c.auth(req)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		return nil, c.apiError(resp)
	}
	out := make(chan Event, 64)
	go func() {
		defer close(out)
		defer resp.Body.Close()
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
		var id uint64
		for sc.Scan() {
			line := sc.Text()
			switch {
			case strings.HasPrefix(line, "id:"):
				if n, err := strconv.ParseUint(strings.TrimSpace(line[3:]), 10, 64); err == nil {
					id = n
				}
			case strings.HasPrefix(line, "data:"):
				var ev struct {
					Type       string `json:"type"`
					Text       string `json:"text,omitempty"`
					Status     string `json:"status,omitempty"`
					Agent      string `json:"agent,omitempty"`
					StepStatus string `json:"step_status,omitempty"`
				}
				if err := json.Unmarshal([]byte(strings.TrimSpace(line[5:])), &ev); err != nil {
					continue
				}
				select {
				case out <- Event{ID: id, Type: ev.Type, Text: ev.Text, Status: ev.Status, Agent: ev.Agent, StepStatus: ev.StepStatus}:
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	return out, nil
}

// do 一次 JSON 请求（Bearer 鉴权；错误体 {"error":"..."} 转 error）。
func (c *Client) do(ctx context.Context, method, path string, body, out any) error {
	var reader io.Reader
	if body != nil {
		buf, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(buf)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, reader)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	c.auth(req)
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusAccepted {
		return c.apiError(resp)
	}
	if out == nil {
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// auth 挂 Bearer 凭据（token 空=不带；服务端会拒）。
func (c *Client) auth(req *http.Request) {
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
}

// apiError 错误响应 → error（读 {"error":"..."}；读不到就用状态码兜底）。
func (c *Client) apiError(resp *http.Response) error {
	var payload struct {
		Error string `json:"error"`
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<10))
	if err := json.Unmarshal(raw, &payload); err == nil && payload.Error != "" {
		return fmt.Errorf("bianque: HTTP %d: %s", resp.StatusCode, payload.Error)
	}
	return fmt.Errorf("bianque: HTTP %d", resp.StatusCode)
}
