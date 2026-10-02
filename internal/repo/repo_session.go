// Session 聚合数据访问：会话生命周期/输入队列/消歧挂起/粘性锚点/用量累加/认领与摘要投影。
package repo

import (
	"errors"
	"context"
	"fmt"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"gorm.io/gorm"
)

// CreateSession 插入会话。
func CreateSession(ctx context.Context, db *gorm.DB, s *model.Session) error {
	return db.WithContext(ctx).Create(s).Error
}

// GetSession 按 session_id 取会话。
func GetSession(ctx context.Context, db *gorm.DB, sessionID string) (*model.Session, error) {
	return getOr404[model.Session](ctx, db, func(q *gorm.DB) *gorm.DB {
		return q.Where("session_id = ?", sessionID)
	}, fmt.Sprintf("会话 %s 不存在", sessionID))
}

// UpdateSessionStatus 条件更新会话状态（from 空 = 不限前置态）。
func UpdateSessionStatus(ctx context.Context, db *gorm.DB, sessionID, from, to string) (bool, error) {
	q := db.WithContext(ctx).Model(&model.Session{}).
		Where("session_id = ?", sessionID)
	if from != "" {
		q = q.Where("status = ?", from)
	}
	res := q.Update("status", to)
	return res.RowsAffected > 0, res.Error
}

// SetSessionConvMode 会话对话模式（批次三十九）：auto|quick|deep；单列直写。
func SetSessionConvMode(ctx context.Context, db *gorm.DB, sessionID, mode string) error {
	return db.WithContext(ctx).Model(&model.Session{}).
		Where("session_id = ?", sessionID).
		Update("conv_mode", mode).Error
}

// FinalizeSession 收敛会话终态：报告文本 + 状态迁移单事务落库（crash 落在两写之间不再产生
// "succeeded 却无报告"的中间态）。from 空 = 不限前置态；返回迁移是否命中。
func FinalizeSession(ctx context.Context, db *gorm.DB, sessionID, from, to, report string) (bool, error) {
	var ok bool
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&model.Session{}).
			Where("session_id = ?", sessionID).
			Update("final_report", report).Error; err != nil {
			return err
		}
		q := tx.Model(&model.Session{}).Where("session_id = ?", sessionID)
		if from != "" {
			q = q.Where("status = ?", from)
		}
		res := q.Update("status", to)
		ok = res.RowsAffected > 0
		return res.Error
	})
	return ok, err
}

// SetSessionFinalReport 只写报告文本，不动 status（实弹修复 2026-09-08：
// 原实现顺带硬写 status='succeeded'，导致所有"失败报告"路径把失败会话标成 succeeded，
// 紧随的 running→failed 条件更新 0 行落空——终态语义由调用方 UpdateSessionStatus 显式迁移）。
func SetSessionFinalReport(ctx context.Context, db *gorm.DB, sessionID, report string) error {
	return db.WithContext(ctx).Model(&model.Session{}).
		Where("session_id = ?", sessionID).
		Update("final_report", report).Error
}

// QueueSessionInput 运行中注入排队：pending_input 原子追加（并发注入不互相覆盖；
// SQLite/PG 的 || 串接同语义）。fromStatuses 非空时作状态守卫——与编排终态收敛竞态时
// 零行返回 false，调用方按新状态重判。输入在下一轮认领时消费（ClearSessionPendingInput）。
func QueueSessionInput(ctx context.Context, db *gorm.DB, sessionID, text string, fromStatuses []string) (bool, error) {
	q := db.WithContext(ctx).Model(&model.Session{}).Where("session_id = ?", sessionID)
	if len(fromStatuses) > 0 {
		q = q.Where("status IN ?", fromStatuses)
	}
	res := q.Update("pending_input", gorm.Expr(
		"CASE WHEN pending_input = '' OR pending_input IS NULL THEN ? ELSE pending_input || ? || ? END",
		text, "\n", text))
	return res.RowsAffected > 0, res.Error
}

// ClearSessionPendingInput 消费待编排输入（HandleTask 认领迁移成功后调用）：
// 输入已随参数进入本轮编排，不清列会让收尾的自动续跑把本轮输入误判为新增补充。
func ClearSessionPendingInput(ctx context.Context, db *gorm.DB, sessionID string) error {
	return db.WithContext(ctx).Model(&model.Session{}).
		Where("session_id = ?", sessionID).
		Update("pending_input", "").Error
}

// SetSessionPendingClarify 设置/清除消歧澄清挂起态（keyword 空 = 清除；幂等写，无状态守卫）。
// 跨轮澄清衔接：上一轮路由反问的关键词存这里，下一轮输入先按它做确定性分支匹配。
func SetSessionPendingClarify(ctx context.Context, db *gorm.DB, sessionID, keyword string) error {
	return db.WithContext(ctx).Model(&model.Session{}).
		Where("session_id = ?", sessionID).
		Update("pending_clarify", keyword).Error
}

// SetSessionPinned 会话粘性锚点回写（专家粘性会话）：slug 空=清空。单列 update，
// 单会话单编排协程调用，无并发面；失败由调用方告警（锚点是优化不丢功能）。
func SetSessionPinned(ctx context.Context, db *gorm.DB, sessionID, slug string) error {
	return db.WithContext(ctx).Model(&model.Session{}).
		Where("session_id = ?", sessionID).
		Update("pinned_expert", slug).Error
}

// UpdateSessionEndpoint 目标端点写回（目标确认消解，scheduler/target.go）：host/cluster
// 二态互斥写回 + 目标待确认位清除。单会话单编排协程调用，无并发面；失败由调用方告警
// （反问轮的消解写回是编排主路径而非纯优化，失败仅告警与 SetSessionPinned 同款取舍——
// 下一轮回答仍会重新走消解状态机兜底）。
func UpdateSessionEndpoint(ctx context.Context, db *gorm.DB, sessionID, host, cluster string, pending bool) error {
	return db.WithContext(ctx).Model(&model.Session{}).
		Where("session_id = ?", sessionID).
		Updates(map[string]any{"host": host, "cluster": cluster, "target_pending": pending}).Error
}

// ListEnabledKubeconfigNames 启用的 kubeconfig 凭证实例名（调度器目标确认的集群候选；
// engine 经 repo 直查凭证明细，不上溯 service）。
func ListEnabledKubeconfigNames(ctx context.Context, db *gorm.DB) ([]string, error) {
	var names []string
	err := db.WithContext(ctx).Model(&model.Credential{}).
		Where("type = ? AND enabled = ?", "kubeconfig", true).
		Order("name").Pluck("name", &names).Error
	return names, err
}

// ListRecentSessionHosts 历史会话去重主机（最近优先）：目标确认「远程主机」反问的
// 快捷候选。Raw+Pluck（GORM Group+Order 聚合排序两方言同构；Scan(&any) 会 panic 的
// 坑见 memory——Pluck 到 []string 不走那条路）。
func ListRecentSessionHosts(ctx context.Context, db *gorm.DB, limit int) ([]string, error) {
	var hosts []string
	err := db.WithContext(ctx).
		Raw("SELECT host FROM "+model.Session{}.TableName()+
			" WHERE host <> '' AND host <> 'localhost' GROUP BY host ORDER BY max(updated_at) DESC LIMIT ?", limit).
		Pluck("host", &hosts).Error
	return hosts, err
}

// AddSessionUsage 会话用量汇总列累加（C2；调度进程是唯一写方）。gorm.Expr 原子自增，
// faultChain 并行专家并发 UPDATE 同一行由 PG/SQLite 行锁排队串行化。costUSD 为按
// conf llm.pricing 计价的单次成本（未配价=0）。
func AddSessionUsage(ctx context.Context, db *gorm.DB, sessionID string, prompt, completion int64, costUSD float64) error {
	return db.WithContext(ctx).Model(&model.Session{}).
		Where("session_id = ?", sessionID).
		Updates(map[string]any{
			"prompt_tokens":     gorm.Expr("prompt_tokens + ?", prompt),
			"completion_tokens": gorm.Expr("completion_tokens + ?", completion),
			"llm_calls":         gorm.Expr("llm_calls + ?", 1),
			"cost_usd":          gorm.Expr("cost_usd + ?", costUSD),
		}).Error
}

// ListSessionsByStatus 按状态列会话（审批中断恢复扫描用）。
func ListSessionsByStatus(ctx context.Context, db *gorm.DB, status string, limit int) ([]model.Session, error) {
	var out []model.Session
	err := db.WithContext(ctx).Where("status = ?", status).Order("id ASC").Limit(limit).Find(&out).Error
	return out, err
}

// ListAllRunningSessions 全部 running 会话（含他副本 owner）——跨副本死主回收扫描用。
// 调用方须对 owner≠本副本的会话施加更长静默阈值，避免与存活副本碰撞。
// ListAllRunningSessions running 会话扫描（恢复循环用）：按「最近事件 ID 升序」排列，
// 最久无事件的会话排最前（无事件者 NULL 排最首，恰是最需回收的孤儿）。此前按 id ASC
// 固定取前 limit：running 会话超过 limit 时头部活跃会话恒占扫描窗口，尾部搁浅会话
// 永远进不了扫描、收敛被饿死。事件 ID 单调递增，MAX(id) 与「最近事件时间」同序，
// 且绕开 SQLite 聚合时间字符串的驱动转换坑（见 LastEventAt）。
func ListAllRunningSessions(ctx context.Context, db *gorm.DB, limit int) ([]model.Session, error) {
	var out []model.Session
	err := db.WithContext(ctx).
		Where("status = ?", model.SessionRunning).
		Order("(SELECT MAX(e.id) FROM bq_event e WHERE e.session_id = bq_session.session_id) ASC").
		Limit(limit).Find(&out).Error
	return out, err
}

// ClaimPendingSessions 认领待编排会话（worker 拉起语义，PHASE3_PLAN WP-C1）：
// SELECT created 且未认领/本副本认领 的会话 → 条件 UPDATE 打 owner 标记。
// 方言中立：先 SELECT 后逐行条件 UPDATE（SQLite/PG 同语义），HandleTask 的
// created→running 条件迁移再兜底一次。认领的会话由调用方编排。
func ClaimPendingSessions(ctx context.Context, db *gorm.DB, owner string, limit int) ([]model.Session, error) {
	var candidates []model.Session
	if err := db.WithContext(ctx).
		Where("status = ? AND (owner = '' OR owner IS NULL OR owner = ?)", model.SessionCreated, owner).
		Order("id ASC").Limit(limit).Find(&candidates).Error; err != nil {
		return nil, err
	}
	var claimed []model.Session
	for _, s := range candidates {
		res := db.WithContext(ctx).Model(&model.Session{}).
			Where("id = ? AND status = ? AND (owner = '' OR owner IS NULL OR owner = ?)", s.ID, model.SessionCreated, owner).
			Update("owner", owner)
		if res.Error == nil && res.RowsAffected > 0 {
			s.Owner = owner
			claimed = append(claimed, s)
		}
	}
	return claimed, nil
}

// SessionSummary 会话列表 API 的摘要投影——避免拖 final_report/pending_input 大字段；
// 用量三列与成本估算供列表页摘要展示。
type SessionSummary struct {
	SessionID        string  `json:"session_id"`
	CaseID           string  `json:"case_id"`
	Status           string  `json:"status"`
	Title            string  `json:"title"`
	Host             string  `json:"host"`
	Cluster          string  `json:"cluster"`
	TargetPending    bool    `json:"target_pending"`
	PromptTokens     int64   `json:"prompt_tokens"`
	CompletionTokens int64   `json:"completion_tokens"`
	LLMCalls         int64   `json:"llm_calls"`
	CostUSD          float64 `json:"cost_usd"`
	// UpdatedAt 侧栏会话历史时间分组锚点（今天/昨天/7 天内/更早）。
	UpdatedAt time.Time `json:"updated_at"`
}

// ListSessionSummaries 最近 limit 条会话摘要（新→旧）。owner 非空时只取该归属的
// 会话 + 所属团队共享会话（批次九十四：creator=owner OR team_id IN 本人团队；admin/
// 关=owner 空串全量，系统/存量无主会话不出现）。
func ListSessionSummaries(ctx context.Context, db *gorm.DB, limit int, owner string, teamSlugs []string) ([]SessionSummary, error) {
	var out []SessionSummary
	q := db.WithContext(ctx).Model(&model.Session{}).
		Select("session_id", "case_id", "status", "title", "host",
			"prompt_tokens", "completion_tokens", "llm_calls", "cost_usd", "updated_at", "cluster", "target_pending")
	if owner != "" {
		if len(teamSlugs) > 0 {
			q = q.Where("creator = ? OR team_id IN ?", owner, teamSlugs)
		} else {
			q = q.Where("creator = ?", owner)
		}
	}
	err := q.Order("id DESC").Limit(limit).Find(&out).Error
	return out, err
}

// SetSessionTeamID 会话挂/摘团队（批次九十四；服务层已完成守卫与存在性校验）。
func SetSessionTeamID(ctx context.Context, db *gorm.DB, sessionID, teamSlug string) error {
	return db.WithContext(ctx).Model(&model.Session{}).Where("session_id = ?", sessionID).
		Update("team_id", teamSlug).Error
}

// ListChainRunSummaries 链运行历史（entry=chain 且 pinned_expert=链 slug；新→旧）。
// 链会话由 ChainSvc.Run 经 sessionCreator 把链 slug 落在 expertSlug 位（PinnedExpert 列），
// 该列即「这条会话属于哪条链」的查询键。
func ListChainRunSummaries(ctx context.Context, db *gorm.DB, slug string, limit int) ([]SessionSummary, error) {
	var out []SessionSummary
	err := db.WithContext(ctx).Model(&model.Session{}).
		Where("entry = ? AND pinned_expert = ?", "chain", slug).
		Select("session_id", "case_id", "status", "title", "host",
			"prompt_tokens", "completion_tokens", "llm_calls", "cost_usd", "updated_at").
		Order("id DESC").Limit(limit).
		Find(&out).Error
	return out, err
}

// FailRunningSteps 会话收敛后把仍处 running 的环节行批量收 failed（恢复循环结算悬挂
// 环节，消除时间线永久「卡顿条」）。返回收敛行数。
func FailRunningSteps(ctx context.Context, db *gorm.DB, sessionID, note string) (int64, error) {
	res := db.WithContext(ctx).Model(&model.CaseStep{}).
		Where("session_id = ? AND status = ?", sessionID, "running").
		Updates(map[string]any{"status": "failed", "error": note})
	return res.RowsAffected, res.Error
}

// UpdateSessionTitle 会话标题重命名（任意状态；标题列单写，不动首条输入事件）。
func UpdateSessionTitle(ctx context.Context, db *gorm.DB, sessionID, title string) error {
	return db.WithContext(ctx).Model(&model.Session{}).
		Where("session_id = ?", sessionID).
		Update("title", title).Error
}

// DeleteSessionCascade 终态会话硬删（列表清理用）：级联清事件/环节/审批，单事务——
// 半删状态比不删更糟。仅终态可删的校验在 service 层。
func DeleteSessionCascade(ctx context.Context, db *gorm.DB, sessionID string) error {
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("session_id = ?", sessionID).Delete(&model.Event{}).Error; err != nil {
			return err
		}
		if err := tx.Where("session_id = ?", sessionID).Delete(&model.CaseStep{}).Error; err != nil {
			return err
		}
		if err := tx.Where("session_id = ?", sessionID).Delete(&model.Approval{}).Error; err != nil {
			return err
		}
		return tx.Where("session_id = ?", sessionID).Delete(&model.Session{}).Error
	})
}

// CopyChainResume 链锚点随 fork 接管（批次九十八）：原会话的 bq_chain_resume 行复制到
// 新会话名下（chain+nodes 原样；input_sha 同源沿用——fork 后以同输入续跑即命中锚点，
// 换输入由 loadChainResume 既有语义自动重置）。原会话无锚点=无操作。
func CopyChainResume(ctx context.Context, db *gorm.DB, fromSessionID, toSessionID string) error {
	var row model.ChainResume
	err := db.WithContext(ctx).Where("session_id = ?", fromSessionID).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	row.SessionID = toSessionID
	return db.WithContext(ctx).Create(&row).Error
}
