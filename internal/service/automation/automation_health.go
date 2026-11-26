// 定时任务连续失败健康面（批681，spec 2026-11-25-automation-health-ux-design §3）：
// 连败口径、健康扫描、可选熔断。缺省只告警；auto_pause_on_failure 开启时跨阈自动
// 置 failed（复用既有 CAS 原语 FailAutomationIfActive，多副本只有一方生效）。
package automation

import (
	"context"
	"fmt"

	"github.com/oagentkit/goagent-kernel/eventbus"
	"github.com/oagentkit/textx/textutil"
	ekiterrors "github.com/oekit/pkg/errors"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

const (
	defaultFailureThreshold = 3
	maxFailureThreshold     = 20
	// healthFetchCap 档位回溯上限（spec §3.1）：避免单规则无限回溯。
	healthFetchCap = 200
)

// normalizeFailureThreshold 0=缺省 3；1..20 合法；越界 400（批681）。
func normalizeFailureThreshold(n int) (int, error) {
	if n == 0 {
		return defaultFailureThreshold, nil
	}
	if n < 1 || n > maxFailureThreshold {
		return 0, ekiterrors.NewBadRequestError(
			fmt.Sprintf("failure_threshold 须在 1..%d（0=缺省 %d）", maxFailureThreshold, defaultFailureThreshold))
	}
	return n, nil
}

// failureStreak 连败口径（spec §3.1）：rows 须 id DESC（最新在前）；对传入行全量计数
// （取数条数由调用方按档位决定）。skipped_overlap 跳过不计；failed_enqueue 与
// outcome=failed 计 1；succeeded/needs_review/未决一律截断（needs_review=需人复核
// ≠跑挂，通知文案单独提示）。
func failureStreak(rows []model.AutomationRun) int {
	streak := 0
	for i := range rows {
		r := &rows[i]
		switch {
		case r.Status == model.AutomationRunSkippedOverlap:
			continue
		case r.Status == model.AutomationRunFailedEnqueue:
			streak++
		case r.Outcome == model.AutomationRunOutcomeFailed:
			streak++
		default:
			return streak
		}
	}
	return streak
}

// lastFailureReason 最近一条失败的摘要（通知文案用）。
func lastFailureReason(rows []model.AutomationRun) string {
	for i := range rows {
		r := &rows[i]
		switch {
		case r.Status == model.AutomationRunFailedEnqueue:
			return textutil.TruncEllipsis(r.Error, 200)
		case r.Outcome == model.AutomationRunOutcomeFailed:
			return "会话终态 failed"
		case r.Outcome == model.AutomationRunOutcomeNeedsReview:
			return "会话需人工复核"
		}
	}
	return "未知"
}

// SweepHealth 连续失败健康扫描（spec §3.2；1 分钟 leader 门，background 装配）。
// 只扫 enabled && status=active；连败 ≥ 阈值按 T/2T/3T 档位通知（health_notified_streak
// 去重）；auto_pause_on_failure=true 时跨阈经 FailAutomationIfActive 熔断（CAS 多副本安全）。
func (s *AutomationSvc) SweepHealth(ctx context.Context) {
	list, err := repo.ListActiveAutomations(ctx, s.db)
	if err != nil {
		s.errorf("健康扫描取规则失败: %v", err)
		return
	}
	for i := range list {
		a := &list[i]
		threshold, terr := normalizeFailureThreshold(a.FailureThreshold)
		if terr != nil {
			threshold = defaultFailureThreshold // 存量脏值（写路径已校验）回落
		}
		// 取数按档位回溯：未通知过取 T；已通知过取 notified+T（上限 200）。
		fetch := threshold
		if a.HealthNotifiedStreak > 0 {
			fetch = a.HealthNotifiedStreak + threshold
		}
		if fetch > healthFetchCap {
			fetch = healthFetchCap
		}
		digests, derr := repo.ListAutomationRunDigests(ctx, s.db, []string{a.ID}, fetch)
		if derr != nil {
			s.errorf("健康扫描取运行历史失败: id=%s err=%v", a.ID, derr)
			continue
		}
		rows := digests[a.ID]
		streak := failureStreak(rows)
		notified := a.HealthNotifiedStreak
		if streak < threshold {
			notified = 0
		}
		shouldNotify := streak >= threshold && (notified == 0 || streak >= notified+threshold)
		reason := lastFailureReason(rows)
		autoPaused := false
		if shouldNotify && a.AutoPauseOnFailure {
			paused, perr := repo.FailAutomationIfActive(ctx, s.db, a.ID,
				textutil.TruncEllipsis(fmt.Sprintf("连续 %d 次失败自动暂停；最近失败：%s", streak, reason), 500))
			if perr != nil {
				s.errorf("健康熔断失败（下轮重试）: id=%s err=%v", a.ID, perr)
				shouldNotify = false // 停不了就别声称已暂停
			} else {
				autoPaused = paused
				if paused {
					s.emitAudit(ctx, eventbus.EventAutomationUpdated, a, map[string]any{
						"operator": "system:health", "auto_paused": true, "streak": streak,
					})
				}
			}
		}
		if shouldNotify && s.healthHook != nil {
			if herr := s.healthHook(a, streak, threshold, autoPaused, reason); herr != nil {
				// 未送达不写游标，下轮按同档重推（effects 键同档幂等）。已熔断的规则
				// 离 active 扫描面，卡片丢失由 failed 状态 + last_error 兜底可见。
				s.errorf("健康告警未送达: id=%s streak=%d err=%v", a.ID, streak, herr)
			} else {
				notified = streak
			}
		}
		if streak != a.ConsecutiveFailures || notified != a.HealthNotifiedStreak {
			if uerr := repo.UpdateAutomationHealth(ctx, s.db, a.ID, streak, notified); uerr != nil {
				s.warnf("健康游标写失败: id=%s err=%v", a.ID, uerr)
			}
		}
	}
}
