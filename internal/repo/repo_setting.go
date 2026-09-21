// Setting 聚合数据访问：运行时可变配置 KV（settings 页覆盖层）。值本身按键自解释
// （JSON 覆盖 / 主密钥密封密文），本层只管存取——语义在 service/settings_svc。
package repo

import (
	"context"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"gorm.io/gorm"
)

// GetSetting 读单键；不存在返回 ""（nil error）——覆盖层语义下缺省即「无覆盖」。
func GetSetting(ctx context.Context, db *gorm.DB, key string) (string, error) {
	var row model.Setting
	err := db.WithContext(ctx).Where(&model.Setting{Key: key}).First(&row).Error
	if err != nil {
		if err == gorm.ErrRecordNotFound {
			return "", nil
		}
		return "", err
	}
	return row.Value, nil
}

// PutSetting upsert 单键（先更后插，RowsAffected 判定——双方言通用，不引方言 upsert 子句）。
func PutSetting(ctx context.Context, db *gorm.DB, key, value string) error {
	res := db.WithContext(ctx).Model(&model.Setting{}).
		Where(&model.Setting{Key: key}).
		Updates(map[string]any{"value": value, "updated_at": db.NowFunc()})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected > 0 {
		return nil
	}
	return db.WithContext(ctx).Create(&model.Setting{Key: key, Value: value, UpdatedAt: db.NowFunc()}).Error
}

// DeleteSetting 删单键（档案删除时摘除其密封密钥行；键不存在=幂等成功）。
func DeleteSetting(ctx context.Context, db *gorm.DB, key string) error {
	return db.WithContext(ctx).Where(&model.Setting{Key: key}).Delete(&model.Setting{}).Error
}
