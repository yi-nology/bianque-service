// 自动化执行概览（0.12.0 LoopForge automation execution overview 对齐）：
// 近 N 天（默认 7，1..30）与上一同长窗口的拍级计数聚合。可见规则集口径与 Runs
// 全局簿记同源（admin 全量；成员=全局+本队），聚合在内存做（逐日日期函数跨 SQLite/PG
// 不可移植，且每规则历史上限 200 条 ⇒ 行数有界）。
package automation

import (
	"context"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/identity"
)

// ExecDay 当前窗口单日计数（缺失日补零）。
type ExecDay struct {
	Date      string
	Succeeded int64
	Failed    int64
	Skipped   int64
}

// ExecOverview 执行概览聚合结果。
type ExecOverview struct {
	Days            int
	Total           int64
	Succeeded       int64
	Failed          int64
	Skipped         int64
	SuccessRate     float64
	PrevTotal       int64
	PrevSuccessRate float64
	Daily           []ExecDay
}

// ExecOverview 近 days 天拍级执行概览（LoopForge execution overview 语义）。
func (s *AutomationSvc) ExecOverview(ctx context.Context, days int, v identity.Viewer) (*ExecOverview, error) {
	if days <= 0 {
		days = 7
	}
	if days > 30 {
		days = 30
	}
	rows, err := repo.ListAutomations(ctx, s.db)
	if err != nil {
		return nil, err
	}
	if !v.Admin() {
		mine := identity.MineTeamsOf(ctx, s.teams, v)
		rows = identity.TeamRowsVisible(rows, mine, func(r model.Automation) string { return r.TeamID })
	}
	ids := make([]string, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.ID)
	}

	now := time.Now()
	start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()).AddDate(0, 0, -(days - 1))
	prevStart := start.AddDate(0, 0, -days)
	runs, err := repo.ListAutomationRunsSince(ctx, s.db, ids, prevStart)
	if err != nil {
		return nil, err
	}

	out := &ExecOverview{Days: days, Daily: make([]ExecDay, 0, days)}
	byDate := make(map[string]*ExecDay, days)
	for i := 0; i < days; i++ {
		d := start.AddDate(0, 0, i)
		out.Daily = append(out.Daily, ExecDay{Date: d.Format("2006-01-02")})
	}
	for i := range out.Daily {
		byDate[out.Daily[i].Date] = &out.Daily[i]
	}

	var curOK, curFail, prevOK, prevFail int64
	for i := range runs {
		r := &runs[i]
		ok, fail, skip := classifyRun(r)
		if r.CreatedAt.Before(start) {
			// 上一窗口：只算总成功率（逐日点不展示上期）。
			if r.CreatedAt.Before(prevStart) {
				continue
			}
			out.PrevTotal++
			if ok {
				prevOK++
			}
			if fail {
				prevFail++
			}
			continue
		}
		out.Total++
		if day := byDate[r.CreatedAt.In(now.Location()).Format("2006-01-02")]; day != nil {
			if ok {
				day.Succeeded++
			}
			if fail {
				day.Failed++
			}
			if skip {
				day.Skipped++
			}
		}
		if ok {
			out.Succeeded++
			curOK++
		}
		if fail {
			out.Failed++
			curFail++
		}
		if skip {
			out.Skipped++
		}
	}
	out.SuccessRate = ratio(curOK, curFail)
	out.PrevSuccessRate = ratio(prevOK, prevFail)
	return out, nil
}

// classifyRun 拍结果归类：
//   - skipped_overlap → skipped（正常去重，不进成功率分母）
//   - failed_enqueue  → failed
//   - created         → outcome=succeeded 计成功；failed/needs_review 计失败；空=未回写（pending）
func classifyRun(r *model.AutomationRun) (ok, fail, skip bool) {
	switch r.Status {
	case model.AutomationRunSkippedOverlap:
		return false, false, true
	case model.AutomationRunFailedEnqueue:
		return false, true, false
	case model.AutomationRunCreated:
		switch r.Outcome {
		case model.SessionSucceeded:
			return true, false, false
		case model.SessionFailed, "needs_review":
			return false, true, false
		}
	}
	return false, false, false
}

func ratio(ok, fail int64) float64 {
	if ok+fail == 0 {
		return 0
	}
	return float64(ok) / float64(ok+fail)
}
