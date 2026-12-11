package repo

import (
	"context"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// 请求存档读写（批次二百八十六，对标 deepseek-harness「model-visible means logged」）：
// 写侧单点带保留修剪（每会话最新 snapshotKeepPerSession 份，超出删最旧——无后台任务，
// dsh spill retention 同意的简版）；读侧按会话倒序（回放/取证页取最近请求）。
//
// ⚠ 批717 发现面（写活读死）：写面经 conf scheduler.request_snapshot 门控（缺省关，
// 评测/取证部署开），读面 ListRequestSnapshots 目前**仅测试消费**——「取证页」端点
// 未立项。开写面的部署若要回放，先立读端点（admin perm）再宣称可取证；两面都留着
// 是因为写面活着、读面是它的既定消费设计（非死码）。

// snapshotKeepPerSession 单会话存档保留份数：LLM 环节一轮数个（意图/judge/专家环节各一），
// 16 份≈近几轮全量；存档是取证面不是账本（真值账本=bq_event+llm_usage），有界即可。
const snapshotKeepPerSession = 16

// SaveRequestSnapshot 写入一份请求存档并修剪本会话超量旧档（best-effort：修剪失败
// 不影响本份写入的返回）。
func SaveRequestSnapshot(ctx context.Context, db *gorm.DB, row *model.RequestSnapshot) error {
	if err := db.WithContext(ctx).Create(row).Error; err != nil {
		return err
	}
	var stale []uint64
	if err := db.WithContext(ctx).Model(&model.RequestSnapshot{}).
		Where("session_id = ?", row.SessionID).
		Order("id DESC").Offset(snapshotKeepPerSession).Limit(500).
		Pluck("id", &stale).Error; err != nil {
		return nil // 写入已成功；修剪失败静默（下一份写入再试）
	}
	if len(stale) > 0 {
		_ = db.WithContext(ctx).Where("id IN ?", stale).Delete(&model.RequestSnapshot{}).Error
	}
	return nil
}

// ListRequestSnapshots 按会话取存档（id 倒序=最新在前；limit≤0 缺省 snapshotKeepPerSession）。
func ListRequestSnapshots(ctx context.Context, db *gorm.DB, sessionID string, limit int) ([]model.RequestSnapshot, error) {
	limit = clampLimitDefault(limit, snapshotKeepPerSession)
	var out []model.RequestSnapshot
	err := db.WithContext(ctx).Where("session_id = ?", sessionID).
		Order("id DESC").Limit(limit).Find(&out).Error
	return out, err
}
