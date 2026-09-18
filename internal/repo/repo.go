// Package repo GORM 数据访问（双方言共用：SQLite standalone / PostgreSQL cluster，PHASE1_PLAN §6.0）。
package repo

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/engine/statemachine"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	ekiterrors "git.enjoye.top/enjoydream/ekit/pkg/errors"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// notFoundf 构造 404 业务错误（ekit BizError，handler 层 mw.Fail 直接按 HTTPCode 落 404）。
func notFoundf(format string, args ...any) error {
	return ekiterrors.NewNotFoundError("repo: " + fmt.Sprintf(format, args...))
}

// ─── Session ───

// CreateSession 插入会话。
func CreateSession(ctx context.Context, db *gorm.DB, s *model.Session) error {
	return db.WithContext(ctx).Create(s).Error
}

// GetSession 按 session_id 取会话。
func GetSession(ctx context.Context, db *gorm.DB, sessionID string) (*model.Session, error) {
	var s model.Session
	err := db.WithContext(ctx).Where("session_id = ?", sessionID).First(&s).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, notFoundf("会话 %s 不存在", sessionID)
	}
	return &s, err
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

// SetSessionPendingInput 接管覆写（运行中 takeover 注入）：以 status='running' 为条件的
// 单列覆写——接管消息是下一轮的 prompt 主语，不能与既有排队文本追加合并；零行 = 会话已
// 不在 running（终态收敛/他路接手），调用方回退排队路径。被覆写的排队文本不丢——
// dialogueHistory 读 user_input 事件流，历史上下文仍进下一轮。
func SetSessionPendingInput(ctx context.Context, db *gorm.DB, sessionID, text string) (bool, error) {
	res := db.WithContext(ctx).Model(&model.Session{}).
		Where("session_id = ? AND status = ?", sessionID, "running").
		Update("pending_input", text)
	return res.RowsAffected > 0, res.Error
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

// ─── CaseStep ───

// CreateStep 插入环节。
func CreateStep(ctx context.Context, db *gorm.DB, s *model.CaseStep) error {
	return db.WithContext(ctx).Create(s).Error
}

// GetStep 按 ID 取环节。
func GetStep(ctx context.Context, db *gorm.DB, id uint64) (*model.CaseStep, error) {
	var s model.CaseStep
	err := db.WithContext(ctx).First(&s, id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, notFoundf("环节 %d 不存在", id)
	}
	return &s, err
}

// ListStepsBySession 会话全部环节（seq 排序）。
func ListStepsBySession(ctx context.Context, db *gorm.DB, sessionID string) ([]model.CaseStep, error) {
	// 唯一调用方是 API 会话详情——report_json 是控制台"本步结果"展示面；
	// parent/seq/depth/起止时间是控制台调用树与耗时展示的数据源（spec 2026-09-09 决策 5）。
	var out []model.CaseStep
	err := db.WithContext(ctx).Model(&model.CaseStep{}).
		Select("id", "parent_step_id", "seq", "depth", "agent_slug", "step_type", "status",
			"error", "report_json", "started_at", "finished_at").
		Where("session_id = ?", sessionID).Order("seq ASC, id ASC").
		Find(&out).Error
	return out, err
}

// TransitionStep 条件迁移环节状态（statemachine 转移表硬守卫 + 条件 UPDATE 双保险——
// 守卫此前只存在于注释层，非法转移（如 created→succeeded）会照常落库）。
// from 空 = 不校验前置态（恢复/纠偏路径专用，转移表校验同样跳过）。
// 成功时按需补 started_at/finished_at。返回 false = 竞态失败（他方已迁移/非法前置态）。
func TransitionStep(ctx context.Context, db *gorm.DB, id uint64, from, to string) (bool, error) {
	if from != "" {
		if err := statemachine.MustTransition(statemachine.StepStatus(from), statemachine.StepStatus(to)); err != nil {
			return false, err
		}
	}
	updates := map[string]any{"status": to}
	if to == "running" {
		updates["started_at"] = time.Now()
	}
	if to == "succeeded" || to == "failed" || to == "rolled_back" {
		updates["finished_at"] = time.Now()
	}
	q := db.WithContext(ctx).Model(&model.CaseStep{}).Where("id = ?", id)
	if from != "" {
		q = q.Where("status = ?", from)
	}
	res := q.Updates(updates)
	return res.RowsAffected > 0, res.Error
}

// SetStepReport 落环节报告 JSON。
func SetStepReport(ctx context.Context, db *gorm.DB, id uint64, report json.RawMessage) error {
	return db.WithContext(ctx).Model(&model.CaseStep{}).Where("id = ?", id).
		Update("report_json", report).Error
}

// SetStepError 记录环节失败原因并置 failed。
func SetStepError(ctx context.Context, db *gorm.DB, id uint64, msg string) (bool, error) {
	res := db.WithContext(ctx).Model(&model.CaseStep{}).
		Where("id = ? AND status IN ?", id, []string{"created", "running"}).
		Updates(map[string]any{"status": "failed", "error": msg, "finished_at": time.Now()})
	return res.RowsAffected > 0, res.Error
}

// ─── Approval ───

// CreateApproval 插入审批单。
func CreateApproval(ctx context.Context, db *gorm.DB, a *model.Approval) error {
	return db.WithContext(ctx).Create(a).Error
}

// GetApproval 按 approval_id 取审批单。
func GetApproval(ctx context.Context, db *gorm.DB, approvalID string) (*model.Approval, error) {
	var a model.Approval
	err := db.WithContext(ctx).Where("approval_id = ?", approvalID).First(&a).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, notFoundf("审批单 %s 不存在", approvalID)
	}
	return &a, err
}

// DecideApproval 条件决策（§5.3 并发守卫）：仅 pending 可迁移。
// approve（带 tokenHash）强制未过期——服务层检查与并发窗口双保险，过期单放行是
// deny by default 红线洞（超时定时器重启即丢、Sweep 周期窗口内 pending 行仍在）。
// reject 不签 token，对过期单恒允许（安全方向的显式操作）。
// 返回 false = 竞态失败（他方已决策/已过期，调用方回 409）。
func DecideApproval(ctx context.Context, db *gorm.DB, approvalID, status, decidedBy, note, tokenHash string) (bool, error) {
	now := time.Now()
	updates := map[string]any{
		"status":        status,
		"decided_by":    decidedBy,
		"decision_note": note,
		"decided_at":    now,
	}
	if tokenHash != "" {
		updates["decide_token_hash"] = tokenHash
	}
	q := db.WithContext(ctx).Model(&model.Approval{}).
		Where("approval_id = ? AND status = ?", approvalID, "pending")
	if tokenHash != "" {
		q = q.Where("expires_at > ?", now)
	}
	res := q.Updates(updates)
	return res.RowsAffected > 0, res.Error
}

// ExpireApproval 条件置过期（timertask 超时任务 / 惰性扫描共用）。
func ExpireApproval(ctx context.Context, db *gorm.DB, approvalID string) (bool, error) {
	res := db.WithContext(ctx).Model(&model.Approval{}).
		Where("approval_id = ? AND status = ?", approvalID, "pending").
		Update("status", "expired")
	return res.RowsAffected > 0, res.Error
}

// CancelPendingApproval 用户取消待批审批单（会话取消 API 的 waiting_approval 分支）：
// 仅 pending 可取消；返回 false = 已被决策/过期（他方先行）。
func CancelPendingApproval(ctx context.Context, db *gorm.DB, approvalID, by, note string) (bool, error) {
	now := time.Now()
	res := db.WithContext(ctx).Model(&model.Approval{}).
		Where("approval_id = ? AND status = ?", approvalID, "pending").
		Updates(map[string]any{"status": "cancelled", "decided_by": by, "decision_note": note, "decided_at": now})
	return res.RowsAffected > 0, res.Error
}

// ListSessionsByStatus 按状态列会话（审批中断恢复扫描用）。
func ListSessionsByStatus(ctx context.Context, db *gorm.DB, status string, limit int) ([]model.Session, error) {
	var out []model.Session
	err := db.WithContext(ctx).Where("status = ?", status).Order("id ASC").Limit(limit).Find(&out).Error
	return out, err
}

// ListRunningSessions 本副本职责范围内的 running 会话（恢复扫描用；owner 空 = 未认领/孤儿）。
func ListRunningSessions(ctx context.Context, db *gorm.DB, owner string, limit int) ([]model.Session, error) {
	var out []model.Session
	err := db.WithContext(ctx).
		Where("status = ? AND (owner = '' OR owner IS NULL OR owner = ?)", "running", owner).
		Order("id ASC").Limit(limit).Find(&out).Error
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
		Where("status = ?", "running").
		Order("(SELECT MAX(e.id) FROM bq_event e WHERE e.session_id = bq_session.session_id) ASC").
		Limit(limit).Find(&out).Error
	return out, err
}

// LastEventAt 会话最近一条事件时间（无事件返回零值）。恢复扫描以事件静默判"编排已死"：
// 活跃编排即便长步骤期间无状态写入，reasoning/tool_call/执行进度事件也在持续产生。
// SQLite 聚合函数绕过驱动的时间转换，MAX(created_at) 以字符串返回——直接 Scan *time.Time
// 会 unsupported Scan（实弹 2026-09-10：恢复循环因此永远 continue 跳过，搁浅会话永不
// 回收）。Raw+Row 按 driver.Value 原样承接（PG=time.Time，SQLite glebarez=string），
// 双方言同构。
func LastEventAt(ctx context.Context, db *gorm.DB, sessionID string) (time.Time, error) {
	var last any
	err := db.WithContext(ctx).Raw(
		"SELECT MAX(created_at) FROM "+model.Event{}.TableName()+" WHERE session_id = ?",
		sessionID,
	).Row().Scan(&last)
	if err != nil || last == nil {
		return time.Time{}, err
	}
	switch v := last.(type) {
	case time.Time:
		return v, nil
	case string:
		return parseEventTime(v)
	case []byte:
		return parseEventTime(string(v))
	default:
		return time.Time{}, fmt.Errorf("LastEventAt: 未知的 MAX(created_at) 类型 %T", last)
	}
}

func parseEventTime(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	for _, layout := range []string{
		"2006-01-02 15:04:05.999999999-07:00", // GORM/glebarez 写入形如 2026-09-10 01:12:09.79612+08:00
		"2006-01-02 15:04:05.999999999",
		"2006-01-02 15:04:05",
		time.RFC3339Nano,
	} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("LastEventAt: 无法解析事件时间 %q", s)
}

// LatestApprovalForSession 会话最近一张审批单（无单据返回 404 业务错误）。
func LatestApprovalForSession(ctx context.Context, db *gorm.DB, sessionID string) (*model.Approval, error) {
	var a model.Approval
	err := db.WithContext(ctx).Where("session_id = ?", sessionID).
		Order("id DESC").First(&a).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, notFoundf("会话 %s 暂无审批单", sessionID)
	}
	return &a, err
}

// ExpireDueApprovals 扫描全部到期待批单置 expired，返回被撤销的 approval_id 列表（供事件/唤醒）。
func ExpireDueApprovals(ctx context.Context, db *gorm.DB, now time.Time) ([]string, error) {
	var due []model.Approval
	if err := db.WithContext(ctx).
		Where("status = ? AND expires_at <= ?", "pending", now).
		Find(&due).Error; err != nil {
		return nil, err
	}
	var ids []string
	for _, a := range due {
		ok, err := ExpireApproval(ctx, db, a.ApprovalID)
		if err == nil && ok {
			ids = append(ids, a.ApprovalID)
		}
	}
	return ids, nil
}

// ConsumeToken 一次性核销执行凭据（哈希匹配 + 未使用），原子条件更新。
func ConsumeToken(ctx context.Context, db *gorm.DB, approvalID, tokenHash string) (bool, error) {
	res := db.WithContext(ctx).Model(&model.Approval{}).
		Where("approval_id = ? AND decide_token_hash = ? AND status = ? AND token_used_at IS NULL",
			approvalID, tokenHash, "approved").
		Update("token_used_at", time.Now())
	return res.RowsAffected > 0, res.Error
}

// ListApprovals 审批单列表（审批中心页，新→旧）：status 空 = 全部；limit/offset 分页。
// 复用 bq_approval 的 status 索引，纯读无副作用。
func ListApprovals(ctx context.Context, db *gorm.DB, status string, limit, offset int) ([]model.Approval, error) {
	q := db.WithContext(ctx).Model(&model.Approval{})
	if status != "" {
		q = q.Where("status = ?", status)
	}
	var out []model.Approval
	err := q.Order("id DESC").Limit(limit).Offset(offset).Find(&out).Error
	return out, err
}

// CountApprovals 审批单计数：status 空 = 全部总数，非空 = 该状态总数（分页判据）。
func CountApprovals(ctx context.Context, db *gorm.DB, status string) (int64, error) {
	q := db.WithContext(ctx).Model(&model.Approval{})
	if status != "" {
		q = q.Where("status = ?", status)
	}
	var n int64
	err := q.Count(&n).Error
	return n, err
}

// ExistsPlanHash 该案例是否已存在相同方案哈希（防驳回后原样重提）。
func ExistsPlanHash(ctx context.Context, db *gorm.DB, caseID, planHash string) (bool, error) {
	var n int64
	err := db.WithContext(ctx).Model(&model.Approval{}).
		Where("case_id = ? AND plan_hash = ?", caseID, planHash).
		Count(&n).Error
	return n > 0, err
}

// ─── Event（append-only：只 INSERT，不提供任何 UPDATE 路径） ───

// InsertEvent 落一条审计事件。
func InsertEvent(ctx context.Context, db *gorm.DB, e *model.Event) error {
	return db.WithContext(ctx).Create(e).Error
}

// ListEvents 会话事件（SSE 断线续看按 afterID）。
func ListEvents(ctx context.Context, db *gorm.DB, sessionID string, afterID uint64, limit int) ([]model.Event, error) {
	var out []model.Event
	q := db.WithContext(ctx).Where("session_id = ?", sessionID)
	if afterID > 0 {
		q = q.Where("id > ?", afterID)
	}
	err := q.Order("id ASC").Limit(limit).Find(&out).Error
	return out, err
}

// ListEventsByType 最近 limit 条指定类型事件（id 升序返回；多轮对话历史构建用，
// DESC 取尾再反转——ASC+Limit 只会拿到最早的 N 条）。
func ListEventsByType(ctx context.Context, db *gorm.DB, sessionID, typ string, limit int) ([]model.Event, error) {
	var out []model.Event
	err := db.WithContext(ctx).Where("session_id = ? AND type = ?", sessionID, typ).
		Order("id DESC").Limit(limit).Find(&out).Error
	if err != nil {
		return nil, err
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, nil
}

// ListAuditEvents 系统级审计分页查询（type 前缀过滤；id 倒序=时间倒序，limit≤200 缺省 50）。
// 凭证平面审计轨迹页与后续系统审计端点共用（spec 2026-09-11 §10）。
// auditSessionFlowTypes 会话流水事件（实弹审计）：无 type_prefix 时会混入审计口径刷屏
// （payload 原文直出超出 audit.go「系统级审计」契约）——按类型黑名单排除，保留
// automation_*/credential_*/approval_*/expert_* 等系统级事件。
var auditSessionFlowTypes = []string{
	"user_input", "reasoning", "text", "tool_call", "tool_result",
	"step_started", "step_finished", "session_created", "session_finished",
	"llm_usage", "report_validated", "report_violation", "intent_routed",
	"session_status", "execution_result", "approval_decided",
}

func ListAuditEvents(ctx context.Context, db *gorm.DB, typePrefix string, limit, offset int) ([]model.Event, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	q := db.WithContext(ctx).Model(&model.Event{})
	if typePrefix != "" {
		q = q.Where("type LIKE ?", typePrefix+"%")
	} else {
		q = q.Where("type NOT IN ?", auditSessionFlowTypes)
	}
	var out []model.Event
	err := q.Order("id DESC").Limit(limit).Offset(offset).Find(&out).Error
	return out, err
}

// ClaimPendingSessions 认领待编排会话（worker 拉起语义，PHASE3_PLAN WP-C1）：
// SELECT created 且未认领/本副本认领 的会话 → 条件 UPDATE 打 owner 标记。
// 方言中立：先 SELECT 后逐行条件 UPDATE（SQLite/PG 同语义），HandleTask 的
// created→running 条件迁移再兜底一次。认领的会话由调用方编排。
func ClaimPendingSessions(ctx context.Context, db *gorm.DB, owner string, limit int) ([]model.Session, error) {
	var candidates []model.Session
	if err := db.WithContext(ctx).
		Where("status = ? AND (owner = '' OR owner IS NULL OR owner = ?)", "created", owner).
		Order("id ASC").Limit(limit).Find(&candidates).Error; err != nil {
		return nil, err
	}
	var claimed []model.Session
	for _, s := range candidates {
		res := db.WithContext(ctx).Model(&model.Session{}).
			Where("id = ? AND status = ? AND (owner = '' OR owner IS NULL OR owner = ?)", s.ID, "created", owner).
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
	PromptTokens     int64   `json:"prompt_tokens"`
	CompletionTokens int64   `json:"completion_tokens"`
	LLMCalls         int64   `json:"llm_calls"`
	CostUSD          float64 `json:"cost_usd"`
}

// ListSessionSummaries 最近 limit 条会话摘要（新→旧）。
func ListSessionSummaries(ctx context.Context, db *gorm.DB, limit int) ([]SessionSummary, error) {
	var out []SessionSummary
	err := db.WithContext(ctx).Model(&model.Session{}).
		Select("session_id", "case_id", "status", "title", "host",
			"prompt_tokens", "completion_tokens", "llm_calls", "cost_usd").
		Order("id DESC").Limit(limit).
		Find(&out).Error
	return out, err
}

// ─── 总览聚合（控制台仪表盘；纯 SQL 聚合 + 参数化时间比较，双方言同构 §6.0）───

// StatusCount 状态计数行（GROUP BY 扫描投影）。
type StatusCount struct {
	Status string `json:"status"`
	N      int64  `json:"n"`
}

// CountSessionsByStatus 会话状态分布（GROUP BY status；未知状态由调用方归类）。
func CountSessionsByStatus(ctx context.Context, db *gorm.DB) ([]StatusCount, error) {
	var out []StatusCount
	err := db.WithContext(ctx).Model(&model.Session{}).
		Select("status", "COUNT(*) as n").
		Group("status").
		Scan(&out).Error
	return out, err
}

// UsageAgg 用量聚合投影；COALESCE 兜空表 SUM=NULL。
type UsageAgg struct {
	Sessions         int64   `json:"sessions"`
	PromptTokens     int64   `json:"prompt_tokens"`
	CompletionTokens int64   `json:"completion_tokens"`
	LLMCalls         int64   `json:"llm_calls"`
	CostUSD          float64 `json:"cost_usd"`
}

// SumSessionUsage 自 since 起会话用量合计（总览 7 日窗口）。
func SumSessionUsage(ctx context.Context, db *gorm.DB, since time.Time) (UsageAgg, error) {
	var agg UsageAgg
	err := db.WithContext(ctx).Model(&model.Session{}).
		Where("created_at >= ?", since).
		Select("COUNT(*) as sessions",
			"COALESCE(SUM(prompt_tokens),0) as prompt_tokens",
			"COALESCE(SUM(completion_tokens),0) as completion_tokens",
			"COALESCE(SUM(llm_calls),0) as llm_calls",
			"COALESCE(SUM(cost_usd),0) as cost_usd").
		Scan(&agg).Error
	return agg, err
}

// SessionUsageRow 趋势分桶用的会话用量行（created_at 经 GORM 字段转换，双方言 time.Time 直扫）。
type SessionUsageRow struct {
	PromptTokens     int64     `json:"prompt_tokens"`
	CompletionTokens int64     `json:"completion_tokens"`
	CostUSD          float64   `json:"cost_usd"`
	CreatedAt        time.Time `json:"created_at"`
}

// AgentCount 专家环节执行分布行（总览「专家调用分布」柱状图数据源）。
type AgentCount struct {
	Agent string `json:"agent"`
	N     int64  `json:"n"`
}

// CountStepAgents 自 since 起按 agent_slug 分组统计环节执行次数（降序取前 limit）。
// 别名排序（ORDER BY n）双方言均支持输出列引用。
func CountStepAgents(ctx context.Context, db *gorm.DB, since time.Time, limit int) ([]AgentCount, error) {
	var out []AgentCount
	err := db.WithContext(ctx).Model(&model.CaseStep{}).
		Where("created_at >= ?", since).
		Select("agent_slug as agent", "COUNT(*) as n").
		Group("agent_slug").Order("n DESC").Limit(limit).
		Scan(&out).Error
	return out, err
}

// ListSessionsSince 自 since 起会话用量行（老→新），供应用层按日分桶——
// 时间分桶函数（strftime/date_trunc）双方言不同构，§6.0 约定在应用层做；
// 上限 cap 截断（超大规模降级趋势精度，不阻塞页面）。
func ListSessionsSince(ctx context.Context, db *gorm.DB, since time.Time, cap int) ([]SessionUsageRow, error) {
	var out []SessionUsageRow
	err := db.WithContext(ctx).Model(&model.Session{}).
		Where("created_at >= ?", since).
		Select("prompt_tokens", "completion_tokens", "cost_usd", "created_at").
		Order("id ASC").Limit(cap).
		Find(&out).Error
	return out, err
}

// ─── 辅助 ───

// MustPayload 任意值转 JSON（失败回退为字符串值），事件载荷兜底。
func MustPayload(v any) json.RawMessage {
	if raw, ok := v.(json.RawMessage); ok {
		return raw
	}
	data, err := json.Marshal(v)
	if err != nil {
		data, _ = json.Marshal(map[string]string{"error": fmt.Sprintf("marshal payload: %v", err)})
	}
	return data
}

// ─── ExpertToggle（平台化：专家插拔状态，spec §4）───

// ListExpertToggles 全量插拔行。
func ListExpertToggles(ctx context.Context, db *gorm.DB) ([]model.ExpertToggle, error) {
	var out []model.ExpertToggle
	err := db.WithContext(ctx).Find(&out).Error
	return out, err
}

// UpsertExpertToggle 双方言 upsert（slug 冲突则更新状态/操作者/时间/技能覆盖）。
func UpsertExpertToggle(ctx context.Context, db *gorm.DB, t *model.ExpertToggle) error {
	return db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "slug"}},
		DoUpdates: clause.AssignmentColumns([]string{"disabled", "updated_by", "updated_at", "skills_override"}),
	}).Create(t).Error
}

// GetExpertToggle 取单个插拔行（不存在返回 nil, nil）。
func GetExpertToggle(ctx context.Context, db *gorm.DB, slug string) (*model.ExpertToggle, error) {
	var t model.ExpertToggle
	err := db.WithContext(ctx).Where("slug = ?", slug).First(&t).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// DeleteExpertTogglesNotIn 漂移清理：包卸载后残留的 toggle 行（重装同名包即重置启用）。
func DeleteExpertTogglesNotIn(ctx context.Context, db *gorm.DB, slugs []string) error {
	q := db.WithContext(ctx).Where("1=1")
	if len(slugs) > 0 {
		q = q.Where("slug NOT IN ?", slugs)
	}
	return q.Delete(&model.ExpertToggle{}).Error
}

// ─── McpToggle（平台化：MCP server 运行时启停，spec 技能/MCP 管理批次）───

// ListMcpToggles 全量启停行。
func ListMcpToggles(ctx context.Context, db *gorm.DB) ([]model.McpToggle, error) {
	var out []model.McpToggle
	err := db.WithContext(ctx).Find(&out).Error
	return out, err
}

// GetMcpToggle 取单个启停行（不存在返回 nil, nil）。
func GetMcpToggle(ctx context.Context, db *gorm.DB, server string) (*model.McpToggle, error) {
	var t model.McpToggle
	err := db.WithContext(ctx).Where("server = ?", server).First(&t).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// UpsertMcpToggle 双方言 upsert（server 冲突则更新状态/操作者/时间）。
func UpsertMcpToggle(ctx context.Context, db *gorm.DB, t *model.McpToggle) error {
	return db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "server"}},
		DoUpdates: clause.AssignmentColumns([]string{"disabled", "updated_by", "updated_at"}),
	}).Create(t).Error
}

// ─── Automation（定时自动化，spec 2026-09-11-automation）───

// CreateAutomation 新建规则。
func CreateAutomation(ctx context.Context, db *gorm.DB, a *model.Automation) error {
	return db.WithContext(ctx).Create(a).Error
}

// GetAutomation 取单条规则（不存在 404）。
func GetAutomation(ctx context.Context, db *gorm.DB, id string) (*model.Automation, error) {
	var a model.Automation
	if err := db.WithContext(ctx).Where("id = ?", id).First(&a).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, notFoundf("自动化不存在: %s", id)
		}
		return nil, err
	}
	return &a, nil
}

// ListAutomations 全量规则（新建在前：created_at DESC + id DESC 稳定次序）。
func ListAutomations(ctx context.Context, db *gorm.DB) ([]model.Automation, error) {
	var out []model.Automation
	err := db.WithContext(ctx).Order("created_at DESC, id DESC").Find(&out).Error
	return out, err
}

// CountAutomations 规则总数（新建配额判据）。
func CountAutomations(ctx context.Context, db *gorm.DB) (int64, error) {
	var n int64
	err := db.WithContext(ctx).Model(&model.Automation{}).Count(&n).Error
	return n, err
}

// UpdateAutomationSpec 更新可编辑字段（触发变更由 service 层同步重算 next_run_at）。
// expert_slug / policy_mode 必须随行更新——service 层支持编辑改绑执行专家与执行策略
// 模式，漏列会让 API 返回新值而库中留旧值（改绑静默丢弃：下一拍仍派旧专家；策略模式
// 改回 confirm 却继续无人值守代批，是权限语义走样）。
func UpdateAutomationSpec(ctx context.Context, db *gorm.DB, a *model.Automation) error {
	return db.WithContext(ctx).Model(&model.Automation{}).Where("id = ?", a.ID).Updates(map[string]any{
		"title": a.Title, "trigger_type": a.TriggerType, "cron_expr": a.CronExpr,
		"run_at": a.RunAt, "entry": a.Entry, "input": a.Input, "host": a.Host,
		"overlap_policy": a.OverlapPolicy, "max_runs": a.MaxRuns, "next_run_at": a.NextRunAt,
		"expert_slug": a.ExpertSlug, "policy_mode": a.PolicyMode,
	}).Error
}

// SetAutomationEnabled 启停（行不存在返回 false）。
func SetAutomationEnabled(ctx context.Context, db *gorm.DB, id string, enabled bool) (bool, error) {
	res := db.WithContext(ctx).Model(&model.Automation{}).Where("id = ?", id).
		Update("enabled", enabled)
	return res.RowsAffected > 0, res.Error
}

// DeleteAutomation 硬删规则（run 历史保留供追溯）。
func DeleteAutomation(ctx context.Context, db *gorm.DB, id string) (bool, error) {
	res := db.WithContext(ctx).Where("id = ?", id).Delete(&model.Automation{})
	return res.RowsAffected > 0, res.Error
}

// BumpAutomationFired 实跑落账（原子自增防并发丢更新）：run_count+1 + 最近一次结果速览。
func BumpAutomationFired(ctx context.Context, db *gorm.DB, id, sessionID string, lastRunAt time.Time) error {
	return db.WithContext(ctx).Model(&model.Automation{}).Where("id = ?", id).Updates(map[string]any{
		"run_count":       gorm.Expr("run_count + 1"),
		"last_run_at":     lastRunAt,
		"last_session_id": sessionID,
	}).Error
}

// SetAutomationNext 推进下次触发锚点（链式续约落库面）。无条件写——只用于首拍预约/
// 改期重排/重启 re-arm 等调用方「持有写权」的路径；到点续约必须走 AdvanceAutomationNext。
func SetAutomationNext(ctx context.Context, db *gorm.DB, id string, next time.Time) error {
	return db.WithContext(ctx).Model(&model.Automation{}).Where("id = ?", id).
		Update("next_run_at", next).Error
}

// AdvanceAutomationNext 锚点条件推进（compare-and-set）：事务内锁定规则行，仅当锚点
// 仍等于本拍持有的 expect（=fire_ts）时才写入 next。HandleFire 的锚点校验与续约落库
// 之间存在 check-then-act 窗口（规则恰被改期）——谓词一次闭合：改期后仍在途的旧拍任务
// 在此死亡，不再覆盖新锚点形成双链。sqlite 单写者天然串行；PG 以 SELECT FOR UPDATE
// 阻塞并发改期到事务提交。锚点按 Unix 秒瞬时比较（免存储表示与时区差异，免存量迁移）。
// 返回 false = 锚点已漂移（规则仍存在）；err = NotFound 等真实错误。
func AdvanceAutomationNext(ctx context.Context, db *gorm.DB, id string, expect, next time.Time) (bool, error) {
	advanced := false
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var a model.Automation
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Select("id", "next_run_at").Where("id = ?", id).First(&a).Error; err != nil {
			return err
		}
		if a.NextRunAt == nil || a.NextRunAt.Unix() != expect.Unix() {
			return nil
		}
		if err := tx.Model(&model.Automation{}).Where("id = ?", id).
			Update("next_run_at", next).Error; err != nil {
			return err
		}
		advanced = true
		return nil
	})
	return advanced, err
}

// CompleteAutomationIfAnchor 锚点条件完结（run_at / max_runs 的到点分支）：完结同样必须
// 持有锚点——一次性规则在完结落库前被改期时，旧拍的完结不得误杀新排期（规则保持 active）。
func CompleteAutomationIfAnchor(ctx context.Context, db *gorm.DB, id string, expect time.Time) (bool, error) {
	completed := false
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var a model.Automation
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Select("id", "next_run_at").Where("id = ?", id).First(&a).Error; err != nil {
			return err
		}
		if a.NextRunAt == nil || a.NextRunAt.Unix() != expect.Unix() {
			return nil
		}
		if err := tx.Model(&model.Automation{}).Where("id = ?", id).
			Updates(map[string]any{"status": "completed", "next_run_at": nil}).Error; err != nil {
			return err
		}
		completed = true
		return nil
	})
	return completed, err
}

// CompleteAutomation 收敛 completed（一次性已触发 / max_runs 达到）：清空 next 锚点。
func CompleteAutomation(ctx context.Context, db *gorm.DB, id string) error {
	return db.WithContext(ctx).Model(&model.Automation{}).Where("id = ?", id).
		Updates(map[string]any{"status": "completed", "next_run_at": nil}).Error
}

// ListActiveAutomations 启用且未完结的规则（boot re-arm 数据源）。
func ListActiveAutomations(ctx context.Context, db *gorm.DB) ([]model.Automation, error) {
	var out []model.Automation
	err := db.WithContext(ctx).
		Where("enabled = ? AND status = ?", true, "active").Find(&out).Error
	return out, err
}

// ListDueAutomations 到期未触发规则（扫描兜底数据源）：启用 + active + next_run_at≤now。
func ListDueAutomations(ctx context.Context, db *gorm.DB, now time.Time) ([]model.Automation, error) {
	var out []model.Automation
	err := db.WithContext(ctx).
		Where("enabled = ? AND status = ? AND next_run_at IS NOT NULL AND next_run_at <= ?",
			true, "active", now).
		Order("next_run_at ASC").Find(&out).Error
	return out, err
}

// CreateAutomationRun 登记一拍运行：唯一约束 (automation_id, fire_ts) 裁定唯一 winner——
// 定时任务/扫描兜底/多副本并发触发同一拍时，后到方 created=false。
// 不依赖方言错误翻译：插入失败后复查命中行即为「他方已建」（行为等价且双方言一致）。
func CreateAutomationRun(ctx context.Context, db *gorm.DB, r *model.AutomationRun) (created bool, err error) {
	if err := db.WithContext(ctx).Create(r).Error; err != nil {
		var got model.AutomationRun
		if qerr := db.WithContext(ctx).
			Where("automation_id = ? AND fire_ts = ?", r.AutomationID, r.FireTS).
			First(&got).Error; qerr == nil {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// UpdateAutomationRun 推进 run 终态（created/skipped_overlap/failed_enqueue + 会话/原因）。
func UpdateAutomationRun(ctx context.Context, db *gorm.DB, id uint64, status, sessionID, errMsg string) error {
	return db.WithContext(ctx).Model(&model.AutomationRun{}).Where("id = ?", id).
		Updates(map[string]any{"status": status, "session_id": sessionID, "error": errMsg}).Error
}

// ListAutomationRuns 运行历史分页（新拍在前；limit≤200 缺省 50，对齐 ListAudit）。
func ListAutomationRuns(ctx context.Context, db *gorm.DB, automationID string, limit, offset int) ([]model.AutomationRun, error) {
	var out []model.AutomationRun
	err := db.WithContext(ctx).
		Where("automation_id = ?", automationID).
		Order("id DESC").Limit(limit).Offset(offset).
		Find(&out).Error
	return out, err
}

// HasLiveRunForAutomation 重叠判据：该自动化仍有一拍关联会话处于未终态。
func HasLiveRunForAutomation(ctx context.Context, db *gorm.DB, automationID string) (bool, error) {
	var n int64
	err := db.WithContext(ctx).Raw(`
SELECT COUNT(*) FROM bq_automation_run r
JOIN bq_session s ON s.session_id = r.session_id
WHERE r.automation_id = ? AND r.status = 'created'
  AND s.status IN ('created','running','waiting_approval')`, automationID).Scan(&n).Error
	return n > 0, err
}

// ExistsSimilarAutomation 是否已有同质的启用中规则（FR-11 建议去重：巡检成功后
// 若同样 输入+入口+目标机 的自动化已存在则不再建议）。host 归一化后精确等值：
// 空≈localhost 的同义只在查询侧本身是 localhost 形态时成立——查询真实主机时不得
// 命中 localhost 规则，否则「同输入但目标机不同」的定时化建议被跨机错杀。
func ExistsSimilarAutomation(ctx context.Context, db *gorm.DB, entry, input, host string) (bool, error) {
	q := db.WithContext(ctx).Model(&model.Automation{}).
		Where("enabled = ? AND status = ? AND entry = ? AND input = ?", true, "active", entry, input)
	if host == "" || host == "localhost" || host == "127.0.0.1" {
		q = q.Where("host IN ?", []string{"", "localhost", "127.0.0.1"})
	} else {
		q = q.Where("host = ?", host)
	}
	var n int64
	err := q.Count(&n).Error
	return n > 0, err
}

// TouchAutomationLastRun 手动触发的速览更新（不消耗 run_count 配额——那只属于排期拍）。
func TouchAutomationLastRun(ctx context.Context, db *gorm.DB, id, sessionID string) error {
	return db.WithContext(ctx).Model(&model.Automation{}).Where("id = ?", id).Updates(map[string]any{
		"last_run_at":     time.Now(),
		"last_session_id": sessionID,
	}).Error
}

// GetAutomationRun 取单拍运行（automation_id + fire_ts 定位；不存在返回 nil, nil）。
func GetAutomationRun(ctx context.Context, db *gorm.DB, automationID string, fireTS int64) (*model.AutomationRun, error) {
	var r model.AutomationRun
	err := db.WithContext(ctx).
		Where("automation_id = ? AND fire_ts = ?", automationID, fireTS).
		First(&r).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// GetAutomationForSession 反查会话所属自动化（FR-12 终态推送用）：取最近一拍
// status=created 的 run 关联规则；非自动化会话返回 nil, nil。
func GetAutomationForSession(ctx context.Context, db *gorm.DB, sessionID string) (*model.Automation, error) {
	var a model.Automation
	err := db.WithContext(ctx).
		Where("id = (SELECT automation_id FROM bq_automation_run WHERE session_id = ? AND status = 'created' ORDER BY id DESC LIMIT 1)", sessionID).
		First(&a).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &a, nil
}

// MarkSessionOutcomeNotified 终态通知已处理标记（FR-11/12 通知扫描兜底的幂等锚点）。
func MarkSessionOutcomeNotified(ctx context.Context, db *gorm.DB, sessionID string, at time.Time) error {
	return db.WithContext(ctx).Model(&model.Session{}).Where("session_id = ?", sessionID).
		Update("outcome_notified_at", at).Error
}

// ListSessionsUnnotifiedOutcome 已终态但未标记通知的会话（通知扫描兜底数据源）：
// updated_at ≥ since 界定扫描窗口（终态行内容不再变化，窗口只用于收敛扫描量）。
func ListSessionsUnnotifiedOutcome(ctx context.Context, db *gorm.DB, since time.Time, limit int) ([]model.Session, error) {
	var out []model.Session
	err := db.WithContext(ctx).
		Where("status IN ? AND outcome_notified_at IS NULL AND updated_at >= ?",
			[]string{"failed", "timed_out", "succeeded", "cancelled"}, since).
		Order("updated_at ASC").Limit(limit).Find(&out).Error
	return out, err
}

// SessionHasFailedStep 会话是否存在 failed 环节（needs_review 的确定性重算判据——
// 与 HandleTask 收尾段「扫 failed 环节置 needs_review」同一语义，供扫描兜底免 payload 重算）。
func SessionHasFailedStep(ctx context.Context, db *gorm.DB, sessionID string) (bool, error) {
	var n int64
	err := db.WithContext(ctx).Model(&model.CaseStep{}).
		Where("session_id = ? AND status = ?", sessionID, "failed").Count(&n).Error
	return n > 0, err
}

// ListUnnotifiedIdentityViolations 身份守卫违规中尚未推送 IM 的事件（通知扫描兜底数据源）：
// notified_at IS NULL 即未推送（identity-watch 实时路径推送后落标记；总线丢帧/进程崩溃
// 窗口内漏推的违规在此补推）。since 界定扫描窗口。用列标记而非 payload LIKE——payload
// 列在 SQLite/PG 侧分别是 BLOB/bytea，文本匹配不可移植。
func ListUnnotifiedIdentityViolations(ctx context.Context, db *gorm.DB, since time.Time, limit int) ([]model.Event, error) {
	var out []model.Event
	err := db.WithContext(ctx).
		Where("type = ? AND notified_at IS NULL AND created_at >= ?",
			"tool_identity_violation", since).
		Order("id ASC").Limit(limit).Find(&out).Error
	return out, err
}

// MarkEventNotified 事件级推送标记（identity-watch 兜底扫幂等锚点）。
func MarkEventNotified(ctx context.Context, db *gorm.DB, eventID uint64, at time.Time) error {
	return db.WithContext(ctx).Model(&model.Event{}).Where("id = ?", eventID).
		Update("notified_at", at).Error
}

// MarkSessionNeedsReview 会话 needs_review 标记持久化（通知扫描兜底读列的判据来源）。
func MarkSessionNeedsReview(ctx context.Context, db *gorm.DB, sessionID string) error {
	return db.WithContext(ctx).Model(&model.Session{}).Where("session_id = ?", sessionID).
		Update("needs_review", true).Error
}

// ─── ChainTemplate（控制台自定义诊断链，spec 2026-09-18-chain-v2-workflow §5）───

// CreateChainTemplate 新建链模板。先查后插给确定 409（双方言不依赖 gorm 错误翻译），
// slug 唯一索引仍是并发双建的最后防线（竞态窗口内的原始约束错误按 500 冒泡，可接受）。
func CreateChainTemplate(ctx context.Context, db *gorm.DB, t *model.ChainTemplate) error {
	var n int64
	if err := db.WithContext(ctx).Model(&model.ChainTemplate{}).
		Where("slug = ?", t.Slug).Count(&n).Error; err != nil {
		return err
	}
	if n > 0 {
		return conflictChainSlug(t.Slug)
	}
	return db.WithContext(ctx).Create(t).Error
}

// GetChainTemplate 取单条（不存在 404）。
func GetChainTemplate(ctx context.Context, db *gorm.DB, id string) (*model.ChainTemplate, error) {
	var t model.ChainTemplate
	if err := db.WithContext(ctx).Where("id = ?", id).First(&t).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, notFoundf("链模板不存在: %s", id)
		}
		return nil, err
	}
	return &t, nil
}

// GetChainTemplateBySlug 按 slug 取（分派/告警路由按 slug 寻址的数据源）。
func GetChainTemplateBySlug(ctx context.Context, db *gorm.DB, slug string) (*model.ChainTemplate, error) {
	var t model.ChainTemplate
	if err := db.WithContext(ctx).Where("slug = ?", slug).First(&t).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, notFoundf("链模板不存在: %s", slug)
		}
		return nil, err
	}
	return &t, nil
}

// ListChainTemplates 全量模板（新建在前，同 ListAutomations 次序）。
func ListChainTemplates(ctx context.Context, db *gorm.DB) ([]model.ChainTemplate, error) {
	var out []model.ChainTemplate
	err := db.WithContext(ctx).Order("created_at DESC, id DESC").Find(&out).Error
	return out, err
}

// ListEnabledChainTemplates 启用集（启动装配与 reload merge 的数据源）。
func ListEnabledChainTemplates(ctx context.Context, db *gorm.DB) ([]model.ChainTemplate, error) {
	var out []model.ChainTemplate
	err := db.WithContext(ctx).Where("enabled = ?", true).Order("created_at ASC").Find(&out).Error
	return out, err
}

// UpdateChainTemplateSpec 更新可编辑字段（spec/name/description；启停走 SetChainTemplateEnabled）。
func UpdateChainTemplateSpec(ctx context.Context, db *gorm.DB, id string, name, description string, spec []byte) error {
	return db.WithContext(ctx).Model(&model.ChainTemplate{}).Where("id = ?", id).Updates(map[string]any{
		"name": name, "description": description, "spec": spec,
	}).Error
}

// SetChainTemplateEnabled 启停（行不存在返回 false）。
func SetChainTemplateEnabled(ctx context.Context, db *gorm.DB, id string, enabled bool) (bool, error) {
	res := db.WithContext(ctx).Model(&model.ChainTemplate{}).Where("id = ?", id).
		Update("enabled", enabled)
	return res.RowsAffected > 0, res.Error
}

// DeleteChainTemplate 硬删（仅停用态可删由服务层裁决；此处纯落库面）。
func DeleteChainTemplate(ctx context.Context, db *gorm.DB, id string) (bool, error) {
	res := db.WithContext(ctx).Where("id = ?", id).Delete(&model.ChainTemplate{})
	return res.RowsAffected > 0, res.Error
}

// CountChainAutomations 绑定该链 slug 的 automation 数（删除前置裁决：绑定时拒绝删）。
func CountChainAutomations(ctx context.Context, db *gorm.DB, slug string) (int64, error) {
	var n int64
	err := db.WithContext(ctx).Model(&model.Automation{}).
		Where("entry = ? AND expert_slug = ?", "chain", slug).Count(&n).Error
	return n, err
}

func conflictChainSlug(slug string) error {
	return ekiterrors.NewConflictError("链 slug 已被占用: " + slug)
}
