package repo

import (
	"context"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/dialect"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"gorm.io/gorm"
)

// RedeemExecNonceOneTime mint 执行凭据 nonce 的一次性核销（M1d）：INSERT 成功=
// 首次（放行派发）；唯一键冲突=重放（false, nil 确定性拒）。表无 creator 列，
// 租户回调不注入谓词（机器作用域）。
func RedeemExecNonceOneTime(ctx context.Context, db *gorm.DB, nonce, approvalID string) (bool, error) {
	row := model.ExecNonce{Nonce: nonce, ApprovalID: approvalID, CreatedAt: time.Now()}
	if err := db.WithContext(ctx).Create(&row).Error; err != nil {
		if dialect.IsUniqueViolation(err) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}
