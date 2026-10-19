package deploy

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// ProbeTarget 一次探活的目标。
type ProbeTarget struct {
	// Name 检查项名（进报告，便于定位）。
	Name string
	// URL 目标地址。
	URL string
	// Critical 该项失败是否判定整体不通过。
	//
	// /health 深检与 /readyz 就绪是 critical；
	// /metrics 是 informational（该端点可能未启用，
	// 但它失败通常意味着可观测性出口没接上——故仍报，只是不阻断）。
	Critical bool
}

// ProbeResult 单项探活结果。
type ProbeResult struct {
	// Name 检查项名。
	Name string
	// URL 目标地址。
	URL string
	// OK 是否通过。
	OK bool
	// Critical 是否为阻断项。
	Critical bool
	// Status HTTP 状态码（0=未拿到响应）。
	Status int
	// Latency 耗时。
	Latency time.Duration
	// Detail 详情（失败原因或响应摘要）。
	Detail string
}

// Report 探活报告。
type Report struct {
	// Results 逐项结果。
	Results []ProbeResult
	// OK 整体是否通过（所有 critical 项通过）。
	OK bool
}

// Failed 列出失败的 critical 项。
func (r *Report) Failed() []ProbeResult {
	out := make([]ProbeResult, 0)
	for _, res := range r.Results {
		if !res.OK && res.Critical {
			out = append(out, res)
		}
	}
	return out
}

// Warned 列出失败的非阻断项。
func (r *Report) Warned() []ProbeResult {
	out := make([]ProbeResult, 0)
	for _, res := range r.Results {
		if !res.OK && !res.Critical {
			out = append(out, res)
		}
	}
	return out
}

// Render 渲染报告（人读）。
func (r *Report) Render() string {
	var b strings.Builder
	for _, res := range r.Results {
		mark := "✅"
		switch {
		case res.OK:
		case res.Critical:
			mark = "❌"
		default:
			mark = "⚠️"
		}
		b.WriteString(mark)
		b.WriteString(" ")
		b.WriteString(res.Name)
		b.WriteString("  ")
		b.WriteString(res.URL)
		fmt.Fprintf(&b, "  %d", res.Status)
		fmt.Fprintf(&b, "  %s", res.Latency.Round(time.Millisecond))
		if res.Detail != "" {
			b.WriteString("  ")
			b.WriteString(res.Detail)
		}
		b.WriteString("\n")
	}
	return b.String()
}

// Probe 探活一组目标。
//
// # 逐项独立判定，不短路
//
// 第一项失败就返回会让报告只剩一行——而部署失败时最需要的信息恰恰是
// 「哪几项挂了」：db 不通与 mcp 工具面不通是两个完全不同的修法。
// 故逐项跑完再汇总。
//
// # 失败原因必须区分
//
// 「连不上」（传输层）与「连上了但不健康」（应用层）是两种故障：
// 前者查进程/端口/防火墙，后者查配置/依赖/鉴权。混成一句「探活失败」
// 等于把排查成本推给使用者。
func Probe(ctx context.Context, client *http.Client, targets []ProbeTarget) *Report {
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	rep := &Report{OK: true}
	for _, t := range targets {
		res := probeOne(ctx, client, t)
		if !res.OK && res.Critical {
			rep.OK = false
		}
		rep.Results = append(rep.Results, res)
	}
	return rep
}

// probeOne 探单个目标。
func probeOne(ctx context.Context, client *http.Client, t ProbeTarget) ProbeResult {
	res := ProbeResult{Name: t.Name, URL: t.URL, Critical: t.Critical}
	start := time.Now()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, t.URL, nil)
	if err != nil {
		res.Detail = "构造请求失败: " + err.Error()
		return res
	}
	resp, err := client.Do(req)
	res.Latency = time.Since(start)
	if err != nil {
		// 传输层失败：区分「连不上」与「超时」，两者修法不同。
		if isTimeout(err) {
			res.Detail = "连接超时（服务未就绪或网络不通）"
		} else {
			res.Detail = "连接失败（服务未启动或端口不通）: " + err.Error()
		}
		return res
	}
	defer func() { _ = resp.Body.Close() }()
	res.Status = resp.StatusCode
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	res.Latency = time.Since(start)

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		res.Detail = fmt.Sprintf("HTTP %d: %s", resp.StatusCode, truncate(string(body), 200))
		return res
	}
	res.OK = true
	// 健康端点返回 JSON 时把要点摘出来——「status: degraded」比「HTTP 200」信息量大得多。
	if summary := healthSummary(body); summary != "" {
		res.Detail = summary
	}
	return res
}

// healthSummary 从健康响应里摘出要点。
func healthSummary(body []byte) string {
	if len(body) == 0 {
		return ""
	}
	var payload struct {
		Status  string          `json:"status"`
		Checks  json.RawMessage `json:"checks"`
		Message string          `json:"message"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return truncate(strings.TrimSpace(string(body)), 120)
	}
	parts := make([]string, 0, 3)
	if payload.Status != "" {
		parts = append(parts, "status="+payload.Status)
	}
	if payload.Message != "" {
		parts = append(parts, payload.Message)
	}
	if len(payload.Checks) > 0 {
		// 逐项列失败项：健康检查全绿时不必展开，展开反而淹没重点。
		var checks map[string]struct {
			Status  string `json:"status"`
			Message string `json:"message"`
		}
		if err := json.Unmarshal(payload.Checks, &checks); err == nil {
			for name, c := range checks {
				if c.Status != "" && c.Status != "ok" && c.Status != "pass" && c.Status != "up" {
					detail := c.Message
					if detail == "" {
						detail = c.Status
					}
					parts = append(parts, name+": "+detail)
				}
			}
		}
	}
	return strings.Join(parts, "; ")
}

// isTimeout 判超时。
func isTimeout(err error) bool {
	type timeoutErr interface{ Timeout() bool }
	if te, ok := err.(timeoutErr); ok && te.Timeout() {
		return true
	}
	return strings.Contains(err.Error(), "timeout") ||
		strings.Contains(err.Error(), "deadline exceeded")
}

// truncate 截断。
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
