// 会话压缩面数据访问（批次三十六，bq_session_compact）：跨轮结论折叠的读写。
// 单行 upsert，无多语句事务——不涉 SQLite DEFERRED 锁升级路径。
package repo

import (
	"context"
	"encoding/json"
	"errors"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"gorm.io/gorm"
)

// GetSessionCompact 取会话折叠行；无行返回 (nil, nil)——调用方按「无摘要」降级。
func GetSessionCompact(ctx context.Context, db *gorm.DB, sessionID string) (*model.SessionCompact, error) {
	var row model.SessionCompact
	err := db.WithContext(ctx).Where("session_id = ?", sessionID).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}

// SaveSessionCompact 保存折叠行（存在则更新，不存在则插入）。
func SaveSessionCompact(ctx context.Context, db *gorm.DB, row *model.SessionCompact) error {
	return db.WithContext(ctx).Save(row).Error
}

// SessionCompactPendings 解析 Pendings JSON 数组；畸形数据按空列表降级（不因单会话
// 脏数据阻断装配）。
func SessionCompactPendings(c *model.SessionCompact) []string {
	if c == nil || c.Pendings == "" {
		return nil
	}
	var out []string
	if err := json.Unmarshal([]byte(c.Pendings), &out); err != nil {
		return nil
	}
	return out
}

// SetSessionCompactPendings 序列化结论原文列表（旧→新）。
func SetSessionCompactPendings(c *model.SessionCompact, list []string) {
	b, err := json.Marshal(list)
	if err != nil {
		c.Pendings = ""
		return
	}
	c.Pendings = string(b)
}
