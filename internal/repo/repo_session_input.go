// SessionInput/SessionTarget 数据访问（真队列化 + 目标驻留，spec 2026-09-21-conversation-uplift
// P1-1/P3-1）。排队逐条记账：admitted 为唯一活态，结算一律条件 UPDATE（竞态安全）；
// 消费模型 = 认领时取全部 admitted 拼接为一轮输入（保多专家编排成本模型），逐条标 consumed。
package repo

import (
	"context"
	"strings"
	"time"

	ekitretry "git.enjoye.top/enjoydream/ekit/pkg/retry"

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
// 退避骨架单源 ekit/pkg/retry.Do（ekit v0.34.0 起收编：线性递增 + busy 判定 + ctx
// 感知——关停窗口内的重试不再拖住进程退出）。
func busyRetry(ctx context.Context, db *gorm.DB, fn func(tx *gorm.DB) error) error {
	return ekitretry.Do(ctx, ekitretry.Config{
		Attempts:  3,
		Delay:     150 * time.Millisecond,
		Linear:    true,
		Retryable: isBusyErr,
	}, func(_ int) error {
		return db.Transaction(fn)
	})
}

// isBusyErr SQLite busy 类错误判定（退避可收敛的唯一错误族）。
func isBusyErr(err error) bool {
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "database is locked") || strings.Contains(msg, "database table is locked")
}

// AdmitSessionInput 准入一条排队输入。幂等性由调用方的会话状态判定承担（两轮重判循环），
// 本函数无条件插入——admitted 行即使落在已终态会话上也会被收尾/恢复路径结算，不悬挂。
func AdmitSessionInput(ctx context.Context, db *gorm.DB, in *model.SessionInput) error {
	in.Status = InputAdmitted
	return db.WithContext(ctx).Create(in).Error
}

// AdmitSessionInputGuarded 带状态守卫的准入（InjectInput 排队路径，输入单源化后取代
// QueueSessionInput 旧列追加）：会话行条件 touch（updated_at）充当「未终态」守卫——
// 与编排终态收敛竞态时零行返回 false，调用方按新状态重判；命中即在 bq_session_input
// 落 admitted 行，两写单事务。旧实现以 pending_input 追加为守卫兼载体（双源），列退役。
func AdmitSessionInputGuarded(ctx context.Context, db *gorm.DB, sessionID, text string, fromStatuses []string) (bool, error) {
	var ok bool
	err := busyRetry(ctx, db, func(tx *gorm.DB) error {
		q := tx.Model(&model.Session{}).Where("session_id = ?", sessionID)
		if len(fromStatuses) > 0 {
			q = q.Where("status IN ?", fromStatuses)
		}
		res := q.Update("updated_at", time.Now())
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return nil
		}
		if err := tx.Create(&model.SessionInput{
			SessionID: sessionID, Status: InputAdmitted, Content: text,
		}).Error; err != nil {
			return err
		}
		ok = true
		return nil
	})
	return ok, err
}

// ListAdmittedInputs 按准入序（id ASC）取会话全部 admitted 条目。
func ListAdmittedInputs(ctx context.Context, db *gorm.DB, sessionID string) ([]model.SessionInput, error) {
	var out []model.SessionInput
	err := db.WithContext(ctx).
		Where("session_id = ? AND status = ?", sessionID, InputAdmitted).
		Order("id ASC").Find(&out).Error
	return out, err
}

// ConsumeSessionInputs 认领消费（HandleTask 迁 running 成功后调用）：取全部 admitted 拼接
// 为本轮输入（`\n` 连接，与旧伪队列同语义）并逐条标 consumed。单事务：读与结算之间插入
// 的并发条目不在本事务快照内，自然留给下一轮——不丢不重。
func ConsumeSessionInputs(ctx context.Context, db *gorm.DB, sessionID string) (string, error) {
	var text string
	err := busyRetry(ctx, db, func(tx *gorm.DB) error {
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

// discardAdmitted 既有 admitted 条目按 takeover 语义结算（Takeover/Promote 双路径
// 共用的结算 UPDATE 曾逐份手写两份）。
func discardAdmitted(tx *gorm.DB, sessionID string) error {
	return tx.Model(&model.SessionInput{}).
		Where("session_id = ? AND status = ?", sessionID, InputAdmitted).
		Updates(map[string]any{"status": InputDiscarded, "reason": InputReasonTakenOver, "consumed_at": time.Now()}).Error
}

// TakeoverSessionInput 接管准入（P1-1）：既有 admitted 全部结算为 taken_over（文本仍在
// user_input 事件流，下一轮历史不丢），新接管条目插入。status='running' 条件守卫——
// 零行 = 会话已不在 running，调用方回退排队路径。输入单源化后守卫改为会话行 updated_at
// 触碰（旧实现覆写 pending_input 列兼作载体——列退役）。单事务保证「清旧+插新」原子，
// 并发注入不会出现两条 takeover 同时存活。
func TakeoverSessionInput(ctx context.Context, db *gorm.DB, sessionID, text string) (bool, error) {
	var ok bool
	err := busyRetry(ctx, db, func(tx *gorm.DB) error {
		// 会话行守卫：带行锁语义的条件 UPDATE（方言中立——SELECT 后 UPDATE 在双方言
		// 同语义，条件迁移零行即放弃）。
		res := tx.Model(&model.Session{}).
			Where("session_id = ? AND status = ?", sessionID, model.SessionRunning).
			Update("updated_at", time.Now())
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return nil
		}
		if err := discardAdmitted(tx, sessionID); err != nil {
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
	err := busyRetry(ctx, db, func(tx *gorm.DB) error {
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
			Update("updated_at", time.Now())
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return nil
		}
		if err := discardAdmitted(tx, sessionID); err != nil {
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

// MigratePendingInputLegacy pending_input 列退役迁移（幂等，启动期一次，输入单源化）：
// 列内仍有文本的会话——无 admitted 行则准入补一条（created 会话的遗留首输入、接管窗口
// 的在途文本都会被既有收尾/恢复路径自然消费或结算，admitted 行落终态会话不悬挂），
// 随后清列。列只在迁移与兼容读（fork 在途承接）里出现，新写入路径全部走 bq_session_input。
func MigratePendingInputLegacy(ctx context.Context, db *gorm.DB) (int, error) {
	var rows []model.Session
	if err := db.WithContext(ctx).
		Where("pending_input <> '' AND pending_input IS NOT NULL").
		Find(&rows).Error; err != nil {
		return 0, err
	}
	n := 0
	for i := range rows {
		err := busyRetry(ctx, db, func(tx *gorm.DB) error {
			var cnt int64
			if err := tx.Model(&model.SessionInput{}).
				Where("session_id = ? AND status = ?", rows[i].SessionID, InputAdmitted).
				Count(&cnt).Error; err != nil {
				return err
			}
			if cnt == 0 {
				if err := tx.Create(&model.SessionInput{
					SessionID: rows[i].SessionID, Status: InputAdmitted,
					Content: rows[i].PendingInput, //nolint:staticcheck // legacy 承接迁移（行内队列→bq_session_input，列撤除批再删）
				}).Error; err != nil {
					return err
				}
			}
			return tx.Model(&model.Session{}).
				Where("session_id = ?", rows[i].SessionID).
				Update("pending_input", "").Error
		})
		if err != nil {
			return n, err
		}
		n++
	}
	return n, nil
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
	err := busyRetry(ctx, db, func(tx *gorm.DB) error {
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
