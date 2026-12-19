package repo

// 助手个人偏好存取（0.20）：按登录身份一行，读面由服务层按当前身份取；
// 不存在=零值（偏好全空，行为与未引入前逐字一致）。

import (
	"context"
	stderrors "errors"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/oekit/pkg/errors"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// GetUserPref 读取个人偏好；无记录返回 (nil, nil)——调用方按零值处理。
func GetUserPref(ctx context.Context, db *gorm.DB, username string) (*model.UserPref, error) {
	if username == "" {
		return nil, nil
	}
	var p model.UserPref
	err := db.WithContext(ctx).Where("username = ?", username).First(&p).Error
	if stderrors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, errors.Wrap(err, "读取助手偏好失败", "username", username)
	}
	return &p, nil
}

// UpsertUserPref 保存个人偏好（同身份覆盖写）。
func UpsertUserPref(ctx context.Context, db *gorm.DB, p *model.UserPref) error {
	if p == nil || p.Username == "" {
		return errors.NewBadRequestError("缺少登录身份")
	}
	err := db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "username"}},
		DoUpdates: clause.AssignmentColumns([]string{"custom_rules", "thinking", "policy_mode", "steer_on_send", "updated_at"}),
	}).Create(p).Error
	if err != nil {
		return errors.Wrap(err, "保存助手偏好失败", "username", p.Username)
	}
	return nil
}
