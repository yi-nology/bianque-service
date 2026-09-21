// SessionInput/SessionTarget 数据访问（真队列化 + 目标驻留，spec 2026-09-21-conversation-uplift
// P1-1/P3-1）。排队逐条记账：admitted 为唯一活态，结算一律条件 UPDATE（竞态安全）；
// 消费模型 = 认领时取全部 admitted 拼接为一轮输入（保多专家编排成本模型），逐条标 consumed。
package repo

import (
	"context"
	"strings"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"gorm.io/gorm"
)

// 排队输入状态/结算原因词表（model.SessionInput.Status / Reason 同源）。
const (
	InputAdmitted  = "admitted"
	InputConsumed  = "consumed"
	InputCancelled = "cancelled"
	InputDiscarded = "discarded"
	// 排队钳制（P1-1）：单会话 admitted 条数与总字节上限——注入准入时由 service 层判定，
	// 超限 400（对标 ZCode input_too_large/队列上限语义）。
	QueueMaxItems = 8
	QueueMaxBytes = 64 << 10
	// 结算原因。
	InputReasonCancelledByUser = "cancelled_by_user"
	InputReasonTakenOver       = "taken_over"
	InputReasonSuperseded      = "superseded"
	InputReasonSessionFailed   = "session_failed"
	InputReasonSessionResumed  = "session_resumed"
	InputReasonUserRemoved     = "user_removed"
	InputReasonBudgetDisabled  = "auto_continue_disabled"
)

// busyRetry SQLite 写锁竞态退避（API 面与编排协程并发写是常态）：gorm Transaction 默认
// BEGIN DEFERRED，事务内「先读后写」在他连接持写锁时立即 SQLITE_BUSY（517）——
// busy_timeout 对升级型冲突不生效，退避重试即可收敛；PG 行锁不产生该错误，重试不触发。
func busyRetry(db *gorm.DB, fn func(tx *gorm.DB) error) error {
	var err error
	for i := 0; i < 3; i++ {
		err = db.Transaction(fn)
		if err == nil {
			return nil
		}
		msg := strings.ToLower(err.Error())
		if strings.Contains(msg, "database is locked") || strings.Contains(msg, "database table is locked") {
			time.Sleep(time.Duration(i+1) * 150 * time.Millisecond)
			continue
		}
		return err
	}
	return err
}

// AdmitSessionInput 准入一条排队输入。幂等性由调用方的会话状态判定承担（两轮重判循环），
// 本函数无条件插入——admitted 行即使落在已终态会话上也会被收尾/恢复路径结算，不悬挂。
func AdmitSessionInput(ctx context.Context, db *gorm.DB, in *model.SessionInput) error {
	in.Status = InputAdmitted
	return db.WithContext(ctx).Create(in).Error
}

// ListAdmittedInputs 按准入序（id ASC）取会话全部 admitted 条目。
func ListAdmittedInputs(ctx context.Context, db *gorm.DB, sessionID string) ([]model.SessionInput, error) {
	var out []model.SessionInput
	err := db.WithContext(ctx).
		Where("session_id = ? AND status = ?", sessionID, InputAdmitted).
		Order("id ASC").Find(&out).Error
	return out, err
}

// CountAdmittedInputs admitted 条数（排队钳制用）。
func CountAdmittedInputs(ctx context.Context, db *gorm.DB, sessionID string) (int64, error) {
	var n int64
	err := db.WithContext(ctx).Model(&model.SessionInput{}).
		Where("session_id = ? AND status = ?", sessionID, InputAdmitted).
		Count(&n).Error
	return n, err
}

// ConsumeSessionInputs 认领消费（HandleTask 迁 running 成功后调用）：取全部 admitted 拼接
// 为本轮输入（`\n` 连接，与旧伪队列同语义）并逐条标 consumed。单事务：读与结算之间插入
// 的并发条目不在本事务快照内，自然留给下一轮——不丢不重。
func ConsumeSessionInputs(ctx context.Context, db *gorm.DB, sessionID string) (string, error) {
	var text string
	err := busyRetry(db.WithContext(ctx), func(tx *gorm.DB) error {
		var rows []model.SessionInput
		if err := tx.Where("session_id = ? AND status = ?", sessionID, InputAdmitted).
			Order("id ASC").Find(&rows).Error; err != nil {
			return err
		}
		if len(rows) == 0 {
			return nil
		}
		parts := make([]string, 0, len(rows))
		ids := make([]uint64, 0, len(rows))
		now := time.Now()
		for _, r := range rows {
			parts = append(parts, r.Content)
			ids = append(ids, r.ID)
		}
		if err := tx.Model(&model.SessionInput{}).
			Where("id IN ?", ids).
			Updates(map[string]any{"status": InputConsumed, "consumed_at": now}).Error; err != nil {
			return err
		}
		text = strings.Join(parts, "\n")
		return nil
	})
	return text, err
}

// SettleSessionInputs 会话级批量结算：把全部 admitted 条目迁到 status/reason（取消/
// 失败/重启/禁续跑四路收尾共用）。返回结算条数。
func SettleSessionInputs(ctx context.Context, db *gorm.DB, sessionID, status, reason string) (int64, error) {
	res := db.WithContext(ctx).Model(&model.SessionInput{}).
		Where("session_id = ? AND status = ?", sessionID, InputAdmitted).
		Updates(map[string]any{"status": status, "reason": reason, "consumed_at": time.Now()})
	return res.RowsAffected, res.Error
}

// TakeoverSessionInput 接管覆写（P1-1）：既有 admitted 全部结算为 taken_over（文本仍在
// user_input 事件流，下一轮历史不丢），新接管条目插入。status='running' 条件守卫与旧
// SetSessionPendingInput 同语义——零行 = 会话已不在 running，调用方回退排队路径。
// 单事务保证「清旧+插新」原子，并发注入不会出现两条 takeover 同时存活。
func TakeoverSessionInput(ctx context.Context, db *gorm.DB, sessionID, text string) (bool, error) {
	var ok bool
	err := busyRetry(db.WithContext(ctx), func(tx *gorm.DB) error {
		// 会话行守卫：带行锁语义的条件 UPDATE（方言中立——SELECT 后 UPDATE 在双方言
		// 同语义，条件迁移零行即放弃）。
		res := tx.Model(&model.Session{}).
			Where("session_id = ? AND status = ?", sessionID, model.SessionRunning).
			Update("pending_input", text)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return nil
		}
		if err := tx.Model(&model.SessionInput{}).
			Where("session_id = ? AND status = ?", sessionID, InputAdmitted).
			Updates(map[string]any{"status": InputDiscarded, "reason": InputReasonTakenOver, "consumed_at": time.Now()}).Error; err != nil {
			return err
		}
		if err := tx.Create(&model.SessionInput{
			SessionID: sessionID, Status: InputAdmitted, Content: text, Takeover: true,
		}).Error; err != nil {
			return err
		}
		ok = true
		return nil
	})
	return ok, err
}

// PromoteSessionInput 队列条目置为接管（P2-3 promote）：条目须仍 admitted；其余条目按
// takeover 语义结算。返回 (条目内容, 是否命中)。
func PromoteSessionInput(ctx context.Context, db *gorm.DB, sessionID string, inputID uint64) (string, bool, error) {
	var content string
	var ok bool
	err := busyRetry(db.WithContext(ctx), func(tx *gorm.DB) error {
		var row model.SessionInput
		if err := tx.Where("id = ? AND session_id = ? AND status = ? AND takeover = ?",
			inputID, sessionID, InputAdmitted, false).First(&row).Error; err != nil {
			if err == gorm.ErrRecordNotFound {
				return nil
			}
			return err
		}
		res := tx.Model(&model.Session{}).
			Where("session_id = ? AND status = ?", sessionID, model.SessionRunning).
			Update("pending_input", row.Content)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return nil
		}
		if err := tx.Model(&model.SessionInput{}).
			Where("session_id = ? AND status = ?", sessionID, InputAdmitted).
			Updates(map[string]any{"status": InputDiscarded, "reason": InputReasonTakenOver, "consumed_at": time.Now()}).Error; err != nil {
			return err
		}
		if err := tx.Model(&row).Updates(map[string]any{
			"status": InputAdmitted, "takeover": true, "reason": "", "consumed_at": nil,
		}).Error; err != nil {
			return err
		}
		content, ok = row.Content, true
		return nil
	})
	return content, ok, err
}

// DiscardSessionInput 单条移除（P2-3 delete）：仅 admitted 可移除。返回 (内容, 是否命中)——
// 内容供 queue_removed 事件载荷回显（前端气泡「已移除」按文本前缀关联）。
func DiscardSessionInput(ctx context.Context, db *gorm.DB, sessionID string, inputID uint64) (string, bool, error) {
	var row model.SessionInput
	err := db.WithContext(ctx).
		Where("id = ? AND session_id = ? AND status = ?", inputID, sessionID, InputAdmitted).
		First(&row).Error
	if err != nil {
		if err == gorm.ErrRecordNotFound {
			return "", false, nil
		}
		return "", false, err
	}
	res := db.WithContext(ctx).Model(&row).
		Updates(map[string]any{"status": InputDiscarded, "reason": InputReasonUserRemoved, "consumed_at": time.Now()})
	return row.Content, res.RowsAffected > 0, res.Error
}

// ── 会话目标驻留（P3-1）──

// 目标状态词表。
const (
	TargetActive    = "active"
	TargetCompleted = "completed"
	TargetCancelled = "cancelled"
	TargetPaused    = "paused"
)

// SetSessionTarget 设置/替换会话目标（幂等：已有 active 目标时覆写 objective 并保持
// iteration；cancelled/completed 后重设 = 重新激活从零计轮）。
func SetSessionTarget(ctx context.Context, db *gorm.DB, sessionID, objective string) (*model.SessionTarget, error) {
	var out model.SessionTarget
	err := busyRetry(db.WithContext(ctx), func(tx *gorm.DB) error {
		var existing model.SessionTarget
		err := tx.Where("session_id = ? AND status = ?", sessionID, TargetActive).First(&existing).Error
		switch {
		case err == nil:
			existing.Objective = objective
			existing.NextAction = ""
			existing.LastVerdict = ""
			existing.UpdatedAt = time.Now()
			if err := tx.Save(&existing).Error; err != nil {
				return err
			}
			out = existing
			return nil
		case err != gorm.ErrRecordNotFound:
			return err
		}
		row := model.SessionTarget{SessionID: sessionID, Status: TargetActive, Objective: objective}
		if err := tx.Create(&row).Error; err != nil {
			return err
		}
		out = row
		return nil
	})
	return &out, err
}

// GetActiveTarget 会话当前 active 目标（无则 nil, nil）。
func GetActiveTarget(ctx context.Context, db *gorm.DB, sessionID string) (*model.SessionTarget, error) {
	var t model.SessionTarget
	err := db.WithContext(ctx).
		Where("session_id = ? AND status = ?", sessionID, TargetActive).
		Order("id DESC").First(&t).Error
	if err == gorm.ErrRecordNotFound {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// TransitionSessionTarget 目标状态条件迁移（iterDelta 非零时同步累加轮次）。
func TransitionSessionTarget(ctx context.Context, db *gorm.DB, id uint64, from, to string, iterDelta int, nextAction, verdict string) (bool, error) {
	ups := map[string]any{"status": to, "updated_at": time.Now()}
	if iterDelta != 0 {
		ups["iteration"] = gorm.Expr("iteration + ?", iterDelta)
	}
	if nextAction != "" || to == TargetCompleted {
		ups["next_action"] = nextAction
	}
	if verdict != "" {
		ups["last_verdict"] = verdict
	}
	res := db.WithContext(ctx).Model(&model.SessionTarget{}).Where("id = ? AND status = ?", id, from).Updates(ups)
	return res.RowsAffected > 0, res.Error
}

// ── 取消控制事件扫描（P2-1 跨副本取消）──

// ListEventsByTypeGt 按类型取 id>afterID 的事件（跨副本取消监视用；bq_event append-only，
// 监视器持内存游标即可，重启回放对非运行会话是幂等 no-op）。
func ListEventsByTypeGt(ctx context.Context, db *gorm.DB, typ string, afterID uint64, limit int) ([]model.Event, error) {
	var out []model.Event
	err := db.WithContext(ctx).
		Where("type = ? AND id > ?", typ, afterID).
		Order("id ASC").Limit(limit).Find(&out).Error
	return out, err
}

// SetSessionThinking 会话级思考档位回写（P2-4）。
func SetSessionThinking(ctx context.Context, db *gorm.DB, sessionID, mode string) error {
	return db.WithContext(ctx).Model(&model.Session{}).
		Where("session_id = ?", sessionID).
		Update("thinking", mode).Error
}

// AddSessionAutoContinues 自动续跑计数累加（P1-4；单编排协程调用，无并发面）。
func AddSessionAutoContinues(ctx context.Context, db *gorm.DB, sessionID string, delta int) error {
	return db.WithContext(ctx).Model(&model.Session{}).
		Where("session_id = ?", sessionID).
		Update("auto_continues", gorm.Expr("auto_continues + ?", delta)).Error
}

// SetSessionDeadline 会话共享墙钟锚点（P1-4 shared 模式；nil=清除）。
func SetSessionDeadline(ctx context.Context, db *gorm.DB, sessionID string, at *time.Time) error {
	return db.WithContext(ctx).Model(&model.Session{}).
		Where("session_id = ?", sessionID).
		Update("deadline_at", at).Error
}
