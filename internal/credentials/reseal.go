// reseal 设定行重封（批次二百七十六）：主密钥轮换的第二覆盖面——bq_setting 里
// 前缀化密封行（llm.profile_key.* 档案 API Key 同用主密钥密封）。cred-rotate 旧工具
// 只转 bq_credential，换钥后设置页模型密钥全废（本次批收口）。
package credentials

import (
	"context"

	"gorm.io/gorm"
)

// ResealSettingPrefix 按 key 前缀逐行 Open(旧)→Seal(新) 重封 bq_setting 密封行。
// name/typ 与密封时参数同口径（llm 档案=llm/api_key）。逐行推进失败计数不中断
// （RotateMasterKey 同律：部分失败要可见而非整体回滚，可重跑收敛）。
func ResealSettingPrefix(ctx context.Context, db *gorm.DB, prefix, name, typ string,
	oldKey, newKey *MasterKey) (rotated, failed int, err error) {
	var rows []struct {
		Key   string
		Value string
	}
	if err := db.WithContext(ctx).Table("bq_setting").
		Where("key LIKE ?", prefix+"%").Find(&rows).Error; err != nil {
		return 0, 0, err
	}
	for _, r := range rows {
		plain, oerr := oldKey.Open(name, typ, r.Value)
		if oerr != nil {
			failed++
			continue
		}
		sealed, serr := newKey.Seal(name, typ, plain)
		if serr != nil {
			failed++
			continue
		}
		if uerr := db.WithContext(ctx).Table("bq_setting").
			Where("key = ?", r.Key).Update("value", sealed).Error; uerr != nil {
			failed++
			continue
		}
		rotated++
	}
	return rotated, failed, nil
}
