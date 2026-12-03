// 效能报表（M5-B1，spec §7.2）：成功率/运行数/人工决策数/Token 按日·周·月分桶。
//
// 口径规则（成文，页面同文案）：
//   - **部分失败不伪装全零**：failed/cancelled 独立列，success_rate 只在「已结算」
//     分母上算（succeeded+failed；cancelled 不计入分母，也绝不并入成功）；
//   - **耗时只采终态顶层 run**：仅 succeeded/failed 会话计入时长与均值；running/waiting
//     不计（半程耗时会把均值系统性拉低）；
//   - **人工决策** = bq_approval decided_by 非空且非 system_policy（系统代批不算人工）；
//   - **档位分布**（M5 收口 issue #5「档位使用分布」评估项）：conv_mode/policy_mode/
//     thinking 三套**正交**档位各自计数，空串=缺省档（展示层标 default，不臆造映射）——
//     这不是收敛判据，只是把「各档实际用了多少」变成可回答的数据；
//   - Token/Cost = 会话聚合列（bq_session prompt+completion / cost_usd）。
package overview

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/oekit/gormx/tenant"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// EfficiencyBucket 一个分桶（day=YYYY-MM-DD / week=YYYY-Www / month=YYYY-MM）。
type EfficiencyBucket struct {
	Bucket          string  `json:"bucket"`
	Sessions        int     `json:"sessions"`
	Succeeded       int     `json:"succeeded"`
	Failed          int     `json:"failed"`
	Cancelled       int     `json:"cancelled"`
	SuccessRate     float64 `json:"success_rate"` // 0-100；分母=已结算（succeeded+failed）
	Tokens          int64   `json:"tokens"`       // prompt+completion
	CostUSD         float64 `json:"cost_usd"`
	ManualDecisions int     `json:"manual_decisions"`
	AvgDurationMin  int64   `json:"avg_duration_min"` // 仅终态会话
}

// ModeCount 单档位计数（value=档位原值，空串归一为 default）。
type ModeCount struct {
	Value    string `json:"value"`
	Sessions int    `json:"sessions"`
}

// EfficiencyReport 效能报表（buckets 升序；totals 与分桶同口径）。
type EfficiencyReport struct {
	Days        int                `json:"days"`
	BucketUnit  string             `json:"bucket_unit"` // day|week|month
	GeneratedAt string             `json:"generated_at"`
	Buckets     []EfficiencyBucket `json:"buckets"`
	Totals      EfficiencyBucket   `json:"totals"`
	// 档位分布（窗口全量会话，不随分桶；按计数降序）。三套档位语义正交，
	// 各自一张分布表（issue #5 评估项）。
	ConvModes   []ModeCount `json:"conv_modes"`
	PolicyModes []ModeCount `json:"policy_modes"`
	Thinking    []ModeCount `json:"thinking_modes"`
}

// modeKey 档位原值归一：空串=缺省档（展示层译「default」，不臆造 auto/confirm 映射）。
func modeKey(v string) string {
	if v == "" {
		return "default"
	}
	return v
}

// modeCounts 计数表 → 降序切片（同数按 value 字典序，输出稳定可断言）。
func modeCounts(m map[string]int) []ModeCount {
	out := make([]ModeCount, 0, len(m))
	for v, n := range m {
		out = append(out, ModeCount{Value: v, Sessions: n})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Sessions != out[j].Sessions {
			return out[i].Sessions > out[j].Sessions
		}
		return out[i].Value < out[j].Value
	})
	return out
}

// EfficiencyBucketOf 时间 → 分桶键（单源；day/week/month）。
func EfficiencyBucketOf(t time.Time, unit string) string {
	t = t.In(time.Local)
	switch unit {
	case "week":
		y, w := t.ISOWeek()
		return formatYearWeek(y, w)
	case "month":
		return t.Format("2006-01")
	default:
		return t.Format("2006-01-02")
	}
}

func formatYearWeek(y, w int) string {
	// ISO 周两位补零：2026-W05（字典序与时间序一致）。
	return fmt.Sprintf("%d-W%02d", y, w)
}

func settled(status string) bool {
	return status == model.SessionSucceeded || status == model.SessionFailed
}

// EfficiencyReport 聚合窗口内效能（admin 报表；调用方已做权限闸）。
func (s *OverviewSvc) EfficiencyReport(ctx context.Context, days int, unit string) (*EfficiencyReport, error) {
	if days <= 0 || days > 365 {
		days = 30
	}
	switch unit {
	case "week", "month":
	default:
		unit = "day"
	}
	since := time.Now().AddDate(0, 0, -days)
	ctx = tenant.WithoutScope(ctx) // 平台治理报表：不收窄 creator
	sessions, err := repo.ListUsageSessionsSince(ctx, s.db, since)
	if err != nil {
		return nil, err
	}
	decisions, err := repo.ListApprovalDecisionsSince(ctx, s.db, since)
	if err != nil {
		return nil, err
	}
	rep := &EfficiencyReport{Days: days, BucketUnit: unit, GeneratedAt: time.Now().Format(time.RFC3339),
		Buckets: []EfficiencyBucket{}, ConvModes: []ModeCount{}, PolicyModes: []ModeCount{}, Thinking: []ModeCount{}}
	agg := map[string]*EfficiencyBucket{}
	convM, policyM, thinkingM := map[string]int{}, map[string]int{}, map[string]int{}
	bucket := func(t time.Time) *EfficiencyBucket {
		key := EfficiencyBucketOf(t, unit)
		b := agg[key]
		if b == nil {
			b = &EfficiencyBucket{Bucket: key}
			agg[key] = b
		}
		return b
	}
	// 时长累加辅助（只终态；均值分母=终态会话数）
	durSum := map[string]int64{}
	durN := map[string]int64{}
	for _, r := range sessions {
		b := bucket(r.CreatedAt)
		b.Sessions++
		convM[modeKey(r.ConvMode)]++
		policyM[modeKey(r.PolicyMode)]++
		thinkingM[modeKey(r.Thinking)]++
		switch r.Status {
		case model.SessionSucceeded:
			b.Succeeded++
		case model.SessionFailed:
			b.Failed++
		case model.SessionCancelled:
			b.Cancelled++
		}
		b.Tokens += r.PromptTokens + r.CompletionTokens
		b.CostUSD += r.CostUSD
		if settled(r.Status) && r.UpdatedAt.After(r.CreatedAt) {
			durSum[b.Bucket] += int64(r.UpdatedAt.Sub(r.CreatedAt).Minutes())
			durN[b.Bucket]++
		}
	}
	for _, d := range decisions {
		// 系统代批不算人工（decided_by=system_policy）
		if d.DecidedBy == "system_policy" {
			continue
		}
		bucket(d.DecidedAt).ManualDecisions++
	}
	// 汇总 + 派生态
	total := &EfficiencyBucket{Bucket: "total"}
	var totalDur, totalDurN int64
	for key, b := range agg {
		if denom := b.Succeeded + b.Failed; denom > 0 {
			b.SuccessRate = float64(b.Succeeded) / float64(denom) * 100
		}
		if n := durN[key]; n > 0 {
			b.AvgDurationMin = durSum[key] / n
		}
		total.Sessions += b.Sessions
		total.Succeeded += b.Succeeded
		total.Failed += b.Failed
		total.Cancelled += b.Cancelled
		total.Tokens += b.Tokens
		total.CostUSD += b.CostUSD
		total.ManualDecisions += b.ManualDecisions
		totalDur += durSum[key]
		totalDurN += durN[key]
		rep.Buckets = append(rep.Buckets, *b)
	}
	if denom := total.Succeeded + total.Failed; denom > 0 {
		total.SuccessRate = float64(total.Succeeded) / float64(denom) * 100
	}
	if totalDurN > 0 {
		total.AvgDurationMin = totalDur / totalDurN
	}
	sort.Slice(rep.Buckets, func(i, j int) bool { return rep.Buckets[i].Bucket < rep.Buckets[j].Bucket })
	rep.Totals = *total
	rep.ConvModes = modeCounts(convM)
	rep.PolicyModes = modeCounts(policyM)
	rep.Thinking = modeCounts(thinkingM)
	return rep, nil
}
