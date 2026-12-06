// 个人访问密钥数据访问（0.14.0，bq_access_token）：创建 / 列表 / 撤销 / 按哈希解析。
//
// 安全口径：
//   - 明文永不落库（只存 sha256）；列表/详情不返回哈希；
//   - 撤销与列表都按 username 过滤（只能看/撤自己的密钥）；
//   - 鉴权解析只按哈希精确命中，过期/撤销在 service 层判定（单源）。
package repo

import (
	"context"
	"errors"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"gorm.io/gorm"
)

// ErrAccessTokenNotFound 密钥不存在或不属于该用户（handler 映射 404，防枚举）。
var ErrAccessTokenNotFound = errors.New("access token not found")

// CreateAccessToken 插入密钥行（TokenHash 唯一索引兜底并发重复）。
func CreateAccessToken(ctx context.Context, db *gorm.DB, t *model.AccessToken) error {
	return db.WithContext(ctx).Create(t).Error
}

// ListAccessTokens 列出某用户的密钥（新→旧；撤销行保留供审计）。
func ListAccessTokens(ctx context.Context, db *gorm.DB, username string, limit int) ([]model.AccessToken, error) {
	limit = ClampLimitFallback(limit)
	var out []model.AccessToken
	err := db.WithContext(ctx).Where("username = ?", username).Order("id DESC").Limit(limit).Find(&out).Error
	return out, err
}

// GetAccessTokenByHash 鉴权解析（哈希精确命中；不存在返回 gorm.ErrRecordNotFound）。
func GetAccessTokenByHash(ctx context.Context, db *gorm.DB, hash string) (*model.AccessToken, error) {
	var out model.AccessToken
	if err := db.WithContext(ctx).First(&out, "token_hash = ?", hash).Error; err != nil {
		return nil, err
	}
	return &out, nil
}

// GetAccessToken 按 id + 持有人取行（撤销幂等判定；不存在/非本人=ErrAccessTokenNotFound）。
func GetAccessToken(ctx context.Context, db *gorm.DB, id uint64, username string) (*model.AccessToken, error) {
	var out model.AccessToken
	if err := db.WithContext(ctx).First(&out, "id = ? AND username = ?", id, username).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrAccessTokenNotFound
		}
		return nil, err
	}
	return &out, nil
}

// RevokeAccessToken 撤销自己的密钥（幂等：已撤销行不再改时间）。
// 返回是否命中一条有效行（未命中=不存在/不属于自己/已撤销）。
func RevokeAccessToken(ctx context.Context, db *gorm.DB, id uint64, username string, now time.Time) (bool, error) {
	res := db.WithContext(ctx).Model(&model.AccessToken{}).
		Where("id = ? AND username = ? AND revoked_at IS NULL", id, username).
		Updates(map[string]any{"revoked_at": now, "updated_at": now})
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}

// TouchAccessTokenLastUsed 节流回写最近使用时间（最多每分钟一次，避免每请求写放大）。
func TouchAccessTokenLastUsed(ctx context.Context, db *gorm.DB, id uint64, now time.Time) error {
	return db.WithContext(ctx).Model(&model.AccessToken{}).
		Where("id = ? AND (last_used_at IS NULL OR last_used_at < ?)", id, now.Add(-time.Minute)).
		Updates(map[string]any{"last_used_at": now}).Error
}
