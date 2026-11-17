package repo

// 终态事件 Outbox 的存储侧（kernel `reconcile.FinalizeStore` #272 收编，批 596）。
//
// 契约与 kernel 同构，落库形态按本仓 bq_* 表形态落：
//
//   - FinalizeSessionStatus ≙ FinalizeStore.Finalize：「条件迁移 + Outbox 行」
//     同一事务；ok=false 表示他方已处理（零写入，不写第二行）；
//   - PendingFinalizeEvents ≙ PendingFinalEvents：未投递行按写入序（limit 有界）；
//   - MarkFinalizeEventDelivered ≙ MarkFinalEventDelivered：幂等标记，重复标记不产生第二行。
//
// 「结算」（滞留环节行收口）不在本事务里：它是另一张表的独立 UPDATE
// （repo.SettleOrphanSteps，由收尾面在 CAS 命中后调用）——塞进同一事务会拉长
// 终态写的关键路径；它自身幂等且失败有指标留痕。

import (
	"context"
	"errors"
	"fmt"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// FinalizeOutboxBatch 单轮补做的最大行数（有界，剩余行留给下一轮/下次启动）。
const FinalizeOutboxBatch = 64

// FinalizeSessionStatus 终态写入 + 终态事件 Outbox 行**同一事务**。
//
// 返回 (from, ok, err)，语义与 repo.ConvergeSessionStatus 对齐：
//   - 命中某档起点：返回该起点与 ok=true（Outbox 行已随事务落库）；
//   - 某档写失败：返回该起点、ok=false 与 err——不吞错（「写不进去」（故障）与
//     「他方已处理」（正常竞态）必须可分辨，否则调用方无法记账）；
//   - 全档零行：他方已处理（from=""、ok=false、err=nil）——Outbox 不写。
//
// ev.EventID 为空 ⇒ 只做迁移（不发事件；等价 ConvergeSessionStatus 的原子形态）。
func FinalizeSessionStatus(ctx context.Context, db *gorm.DB, sessionID, to string, ev model.FinalizeOutbox, froms ...string) (from string, ok bool, err error) {
	for _, f := range froms {
		if !model.CanTransitionSession(f, to) {
			return "", false, fmt.Errorf("非法会话状态迁移 %q→%q（session=%s）——见 model.SessionTransitions 白名单", f, to, sessionID)
		}
	}
	err = db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for _, f := range froms {
			q := tx.Model(&model.Session{}).Where("session_id = ?", sessionID)
			if f != "" {
				q = q.Where("status = ?", f)
			}
			res := q.Update("status", to)
			if res.Error != nil {
				from = f
				return res.Error
			}
			if res.RowsAffected > 0 {
				from = f
				ok = true
				if ev.EventID != "" {
					// 幂等写入：他方并发收敛与本方重试的窗口里同一 EventID 二次写不报错。
					return tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&ev).Error
				}
				return nil
			}
		}
		return nil
	})
	return from, ok, err
}

// PendingFinalizeEvents 未投递的终态事件行（按写入序；limit 有界）。
func PendingFinalizeEvents(ctx context.Context, db *gorm.DB, limit int) ([]model.FinalizeOutbox, error) {
	var rows []model.FinalizeOutbox
	err := db.WithContext(ctx).Model(&model.FinalizeOutbox{}).
		Where("delivered = ?", false).
		Order("created_at ASC, event_id ASC").
		Limit(limit).Find(&rows).Error
	return rows, err
}

// MarkFinalizeEventDelivered 标记一条终态事件已投递（幂等；重复标记不报错）。
func MarkFinalizeEventDelivered(ctx context.Context, db *gorm.DB, eventID string) error {
	return db.WithContext(ctx).Model(&model.FinalizeOutbox{}).
		Where("event_id = ?", eventID).
		UpdateColumn("delivered", true).Error
}

// DropFinalizeOutbox 按 EventID 删除**未投递**行（接管回 created 续跑时撤回
// 「succeeded」终态事件——事件尚未投递，撤回零暴露）。
//
// 返回 0 = 该行已投递或不存在：撤回只在「终态写已提交、事件未投递」的窗口有效；
// 已投递的终态事件不撤（至少一次语义下不追回）。
func DropFinalizeOutbox(ctx context.Context, db *gorm.DB, eventID string) (int64, error) {
	res := db.WithContext(ctx).Where("event_id = ? AND delivered = ?", eventID, false).
		Delete(&model.FinalizeOutbox{})
	return res.RowsAffected, res.Error
}

// ReopenSessionDroppingFinalize 接管续跑：终态回 created 与「撤回未投递的 succeeded
// 终态事件」**同一事务**——不撤会在恢复循环把「已续跑」的会话谎报成 succeeded；
// 已投递的行不撤（至少一次语义下不追回）。
//
// 返回 false = 他路已接手（迁移零行，零写入）。
func ReopenSessionDroppingFinalize(ctx context.Context, db *gorm.DB, sessionID, eventID string) (bool, error) {
	var reopened bool
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Model(&model.Session{}).
			Where("session_id = ? AND status = ?", sessionID, model.SessionSucceeded).
			Update("status", model.SessionCreated)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return nil // 他路已接手：零写入
		}
		reopened = true
		return tx.Where("event_id = ? AND delivered = ?", eventID, false).
			Delete(&model.FinalizeOutbox{}).Error
	})
	return reopened, err
}

// FlushFinalizeOutbox 幂等补做终态事件投递（kernel FlushFinalizeOutbox 同名语义）。
//
//   - 逐行投递（保序）：一条失败就停在它，不越过它投后面的行；
//   - 投递成功后才标记已投递；标记失败时行保留（下一轮重投，EventID 稳定）。
//
// deliver 返回 error = 未投递（行保留待补做）。返回实际标记成功的行数与聚合错误。
func FlushFinalizeOutbox(ctx context.Context, db *gorm.DB, limit int, deliver func(ev model.FinalizeOutbox) error) (int, error) {
	rows, err := PendingFinalizeEvents(ctx, db, limit)
	if err != nil {
		return 0, err
	}
	delivered := 0
	var errs error
	for _, ev := range rows {
		if derr := deliver(ev); derr != nil {
			errs = errors.Join(errs, fmt.Errorf("投递终态事件失败（Outbox 行保留待补做）: %w", derr))
			break // 保序：失败行之后的不越过它投递
		}
		if merr := MarkFinalizeEventDelivered(ctx, db, ev.EventID); merr != nil {
			errs = errors.Join(errors.Join(errs, fmt.Errorf("标记终态事件已投递失败（行保留）: %w", merr)))
			break
		}
		delivered++
	}
	return delivered, errs
}
