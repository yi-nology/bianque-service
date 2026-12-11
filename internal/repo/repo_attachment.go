// 会话附件数据访问（批次八十三，bq_attachment）：存取/绑定/按轮消费/级联清理。
package repo

import (
	"context"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"github.com/oekit/gormx"
	"gorm.io/gorm"
)

// CreateAttachment 插入附件行（上传落盘成功后调用）。
func CreateAttachment(ctx context.Context, db *gorm.DB, a *model.Attachment) error {
	return db.WithContext(ctx).Create(a).Error
}

// GetAttachment 按 file_id 取行；无 → (nil, nil)。
func GetAttachment(ctx context.Context, db *gorm.DB, fileID string) (*model.Attachment, error) {
	return firstOrNil[model.Attachment](ctx, db, func(q *gorm.DB) *gorm.DB {
		return q.Where("file_id = ?", fileID)
	})
}

// BindAttachments 绑定 file_ids 到会话（单事务）；归属/重复绑定校验在 service 层。
func BindAttachments(ctx context.Context, db *gorm.DB, fileIDs []string, sessionID string) error {
	if len(fileIDs) == 0 {
		return nil
	}
	return gormx.InTransactionContext(ctx, db, func(tx *gorm.DB) error {
		return tx.Model(&model.Attachment{}).Where("file_id IN ?", fileIDs).
			Update("session_id", sessionID).Error
	})
}

// ListUnconsumedAttachments 取会话待消费附件（创建序）。
func ListUnconsumedAttachments(ctx context.Context, db *gorm.DB, sessionID string) ([]model.Attachment, error) {
	var out []model.Attachment
	err := db.WithContext(ctx).Where("session_id = ? AND consumed = ?", sessionID, false).
		Order("id ASC").Find(&out).Error
	return out, err
}

// MarkAttachmentsConsumed 标记已消费（本轮注入完成）。
func MarkAttachmentsConsumed(ctx context.Context, db *gorm.DB, ids []uint64) error {
	if len(ids) == 0 {
		return nil
	}
	return db.WithContext(ctx).Model(&model.Attachment{}).Where("id IN ?", ids).
		Update("consumed", true).Error
}

// ListSessionAttachments 会话全部附件（时间线/删除级联用）。
func ListSessionAttachments(ctx context.Context, db *gorm.DB, sessionID string) ([]model.Attachment, error) {
	var out []model.Attachment
	err := db.WithContext(ctx).Where("session_id = ?", sessionID).Order("id ASC").Find(&out).Error
	return out, err
}

// DeleteAttachments 删除附件行（返回被删行，供调用方清盘上文件）。
func DeleteAttachments(ctx context.Context, db *gorm.DB, sessionID string) ([]model.Attachment, error) {
	rows, err := ListSessionAttachments(ctx, db, sessionID)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	if err := db.WithContext(ctx).Where("session_id = ?", sessionID).
		Delete(&model.Attachment{}).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

// ListStaleUnboundAttachments 超期未绑定附件（启动清扫用）。
func ListStaleUnboundAttachments(ctx context.Context, db *gorm.DB, olderThan time.Time) ([]model.Attachment, error) {
	var out []model.Attachment
	err := db.WithContext(ctx).Where("session_id = '' AND created_at < ?", olderThan).
		Order("id ASC").Find(&out).Error
	return out, err
}

// DeleteAttachmentByID 按 file_id 删行（清扫用），返回行供清文件。
func DeleteAttachmentByID(ctx context.Context, db *gorm.DB, fileID string) (*model.Attachment, error) {
	row, err := GetAttachment(ctx, db, fileID)
	if err != nil || row == nil {
		return nil, err
	}
	if err := db.WithContext(ctx).Where("file_id = ?", fileID).
		Delete(&model.Attachment{}).Error; err != nil {
		return nil, err
	}
	return row, nil
}
