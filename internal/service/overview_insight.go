// 总览洞察面聚合（批次一百五十八，对标 Langfuse quality/latency dashboards、Keep 告警面）：
// LLM 时延分位 / 合议质量 / 失败归因 / 告警汇总。全部为展示面：单面失败返回 nil
// （前端整卡不渲染），不拖垮总览聚合；payload 一律 Go 侧解析（双方言零 SQL 分叉 §6.0）。
package service

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// OverviewLatency LLM 调用时延分位（llm_usage payload duration_ms 样本）。
type OverviewLatency struct {
	P50MS   int64 `json:"p50_ms"`
	P95MS   int64 `json:"p95_ms"`
	Samples int64 `json:"samples"`
}

// OverviewQuality 合议质量（verdict_judged 事件聚合）。
type OverviewQuality struct {
	Total          int64   `json:"total"`           // 合议总次数（含跳过态）
	Skipped        int64   `json:"skipped"`         // skipped=judge_error 等跳过态次数
	Conflicts      int64   `json:"conflicts"`       // 含 dispute/reject 立场的合议次数
	ConflictRate   float64 `json:"conflict_rate"`   // 0-100
	HighConfidence int64   `json:"high_confidence"` // confidence=high 次数
}

// OverviewFailureBucket 失败归因分桶行。
type OverviewFailureBucket struct {
	Key string `json:"key"`
	N   int64  `json:"n"`
}

// OverviewFailureDaily 逐日失败数（失败曲线；与趋势同日期轴，源趋势分桶行内推导）。
type OverviewFailureDaily struct {
	Date   string `json:"date"`
	Failed int64  `json:"failed"`
}

// OverviewFailures 失败归因（session_finished error 载荷关键词分桶，UI 明示启发式口径）。
type OverviewFailures struct {
	Total   int64                   `json:"total"`
	Buckets []OverviewFailureBucket `json:"buckets"`
	Daily   []OverviewFailureDaily  `json:"daily"`
}

// OverviewAlertItem 告警行（最小投影；行点击直达关联会话）。
type OverviewAlertItem struct {
	Severity  string    `json:"severity"` // critical|warning|info
	Host      string    `json:"host"`
	Title     string    `json:"title"`
	Status    string    `json:"status"` // received|creating|session_created|merged|correlated
	SessionID string    `json:"session_id"`
	StartsAt  string    `json:"starts_at"`
	CreatedAt time.Time `json:"created_at"`
}

// OverviewAlerts 告警汇总（平台面，仅 admin 视角聚合）。
type OverviewAlerts struct {
	Total    int64               `json:"total"`
	Critical int64               `json:"critical"`
	Warning  int64               `json:"warning"`
	Info     int64               `json:"info"`
	Recent   []OverviewAlertItem `json:"recent"`
}

const (
	// latencySampleCap 时延样本上限（近偏置取最近 N 条；p50/p95 足够代表）。
	latencySampleCap = 20000
	// verdictCap 合议事件上限（低频面；超大规模降级精度不阻塞页面）。
	verdictCap = 5000
	// failureEventCap 失败事件上限。
	failureEventCap = 2000
)

// latencyStats 窗口内 LLM 调用时延 p50/p95（样本非空才有意义，0 样本返回零值结构）。
func (s *OverviewSvc) latencyStats(ctx context.Context, since time.Time, creator string) *OverviewLatency {
	events, err := repo.ListLLMUsageSamplesSince(ctx, s.db, since, latencySampleCap, creator)
	if err != nil {
		return nil
	}
	samples := make([]int64, 0, len(events))
	for _, ev := range events {
		var p struct {
			DurationMS int64 `json:"duration_ms"`
		}
		if json.Unmarshal(ev.Payload, &p) != nil || p.DurationMS <= 0 {
			continue
		}
		samples = append(samples, p.DurationMS)
	}
	if len(samples) == 0 {
		return &OverviewLatency{}
	}
	sort.Slice(samples, func(i, j int) bool { return samples[i] < samples[j] })
	return &OverviewLatency{
		P50MS:   percentile(samples, 50),
		P95MS:   percentile(samples, 95),
		Samples: int64(len(samples)),
	}
}

// percentile 最近秩分位（sorted ASC；p∈(0,100]）。
func percentile(sorted []int64, p int) int64 {
	if len(sorted) == 0 {
		return 0
	}
	idx := (p*len(sorted) + 99) / 100
	if idx < 1 {
		idx = 1
	}
	if idx > len(sorted) {
		idx = len(sorted)
	}
	return sorted[idx-1]
}

// qualityStats 合议质量（verdict_judged payload：skipped/stances[{stance}]/confidence）。
func (s *OverviewSvc) qualityStats(ctx context.Context, since time.Time, creator string) *OverviewQuality {
	events, err := repo.ListEventsByTypeSince(ctx, s.db, "verdict_judged", since, verdictCap, creator)
	if err != nil {
		return nil
	}
	q := &OverviewQuality{Total: int64(len(events))}
	for _, ev := range events {
		var p struct {
			Skipped    string `json:"skipped"`
			Confidence string `json:"confidence"`
			Stances    []struct {
				Stance string `json:"stance"`
			} `json:"stances"`
		}
		if json.Unmarshal(ev.Payload, &p) != nil {
			continue
		}
		if p.Skipped != "" {
			q.Skipped++
			continue
		}
		if p.Confidence == "high" {
			q.HighConfidence++
		}
		for _, st := range p.Stances {
			if st.Stance == "dispute" || st.Stance == "reject" {
				q.Conflicts++
				break
			}
		}
	}
	if q.Total > 0 {
		q.ConflictRate = float64(q.Conflicts) / float64(q.Total) * 100
	}
	return q
}

// failureStats 失败归因（session_finished 且 level=error 的收尾载荷 {"error": ...}）。
// 逐日失败曲线直接取趋势分桶行（同一次拉行推导，不二次查库）。
func (s *OverviewSvc) failureStats(ctx context.Context, since time.Time, daily []OverviewTrendPoint, creator string) *OverviewFailures {
	events, err := repo.ListEventsByTypeSince(ctx, s.db, "session_finished", since, failureEventCap, creator)
	if err != nil {
		return nil
	}
	counts := map[string]int64{}
	total := int64(0)
	for _, ev := range events {
		if ev.Level != "error" {
			continue // 成功收尾 {status:...} 与失败收尾 {error:...} 同 type 异 level
		}
		var p struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(ev.Payload, &p) != nil || p.Error == "" {
			continue
		}
		counts[classifyFailure(p.Error)]++
		total++
	}
	buckets := make([]OverviewFailureBucket, 0, len(counts))
	for k, n := range counts {
		buckets = append(buckets, OverviewFailureBucket{Key: k, N: n})
	}
	sort.Slice(buckets, func(i, j int) bool { return buckets[i].N > buckets[j].N })
	out := &OverviewFailures{Total: total, Buckets: buckets,
		Daily: make([]OverviewFailureDaily, 0, len(daily))}
	for _, t := range daily {
		out.Daily = append(out.Daily, OverviewFailureDaily{Date: t.Date, Failed: t.Failed})
	}
	return out
}

// classifyFailure 失败归因分桶（关键词启发式；错误文本是 Go error 原文无结构化
// taxonomy——按词面粗分，UI 明示「启发式归因」口径）。首中即停，词族序=从特异到泛化。
func classifyFailure(errText string) string {
	s := strings.ToLower(errText)
	switch {
	case strings.Contains(s, "budget"), strings.Contains(s, "预算"), strings.Contains(s, "quota"):
		return "budget"
	case strings.Contains(s, "deadline"), strings.Contains(s, "timeout"), strings.Contains(s, "timed out"), strings.Contains(s, "超时"):
		return "timeout"
	case strings.Contains(s, "429"), strings.Contains(s, "rate limit"), strings.Contains(s, "限流"):
		return "rate_limit"
	case strings.Contains(s, "401"), strings.Contains(s, "403"), strings.Contains(s, "unauthorized"),
		strings.Contains(s, "api key"), strings.Contains(s, "apikey"), strings.Contains(s, "forbidden"):
		return "auth"
	case strings.Contains(s, "mcp"), strings.Contains(s, "tool"), strings.Contains(s, "工具"),
		strings.Contains(s, "exec"), strings.Contains(s, "ssh"):
		return "tool_mcp"
	case strings.Contains(s, "connect"), strings.Contains(s, "dial"), strings.Contains(s, "tls"),
		strings.Contains(s, "dns"), strings.Contains(s, "network"):
		return "network"
	case strings.Contains(s, "llm"), strings.Contains(s, "model"), strings.Contains(s, "openai"),
		strings.Contains(s, "deepseek"), strings.Contains(s, "completion"):
		return "llm"
	default:
		return "other"
	}
}

// alertSummary 告警汇总（平台面，仅 admin 视角聚合；单面失败 nil）。
func (s *OverviewSvc) alertSummary(ctx context.Context, since time.Time) *OverviewAlerts {
	counts, err := repo.CountAlertsBySeveritySince(ctx, s.db, since)
	if err != nil {
		return nil
	}
	recent, err := repo.ListRecentAlerts(ctx, s.db, since, 5)
	if err != nil {
		return nil
	}
	out := &OverviewAlerts{Recent: make([]OverviewAlertItem, 0, len(recent))}
	for _, c := range counts {
		out.Total += c.N
		switch c.Severity {
		case "critical":
			out.Critical = c.N
		case "warning":
			out.Warning = c.N
		case "info":
			out.Info = c.N
		}
	}
	for _, a := range recent {
		out.Recent = append(out.Recent, OverviewAlertItem{
			Severity: a.Severity, Host: a.Host, Title: a.Title, Status: a.Status,
			SessionID: a.SessionID, StartsAt: a.StartsAt, CreatedAt: a.CreatedAt,
		})
	}
	return out
}
