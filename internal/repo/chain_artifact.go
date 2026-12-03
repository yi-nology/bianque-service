package repo

// 链产物声明数据访问（M4-D）：声明登记 + 依赖门的缺失判定（声明 ∪ 会话产物标题）。

import (
	"context"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/oekit/pkg/errors"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// SaveChainArtifactDecls 登记节点声明的产物键（同会话同键幂等覆盖 node_id）。
func SaveChainArtifactDecls(ctx context.Context, db *gorm.DB, sessionID, nodeID string, keys []string) error {
	if len(keys) == 0 {
		return nil
	}
	rows := make([]model.ChainArtifactDecl, 0, len(keys))
	for _, k := range keys {
		rows = append(rows, model.ChainArtifactDecl{SessionID: sessionID, Key: k, NodeID: nodeID})
	}
	if err := db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "session_id"}, {Name: "key"}},
		DoUpdates: clause.AssignmentColumns([]string{
			"node_id",
		}),
	}).Create(&rows).Error; err != nil {
		return errors.Wrap(err, "链产物声明落库失败", "session", sessionID, "node", nodeID)
	}
	return nil
}

// MissingChainArtifacts 返回 needs 中尚未满足的键（声明 ∪ bq_artifact.Title）。
// 读失败原样返回（调用方决定降级策略，不在 repo 吞错）。
func MissingChainArtifactKeys(ctx context.Context, db *gorm.DB, sessionID string, needs []string) ([]string, error) {
	if len(needs) == 0 {
		return nil, nil
	}
	have := make(map[string]bool, len(needs))
	var declared []string
	if err := db.WithContext(ctx).Model(&model.ChainArtifactDecl{}).
		Where("session_id = ?", sessionID).Pluck("key", &declared).Error; err != nil {
		return nil, errors.Wrap(err, "读取链产物声明失败", "session", sessionID)
	}
	for _, k := range declared {
		have[k] = true
	}
	var titles []string
	if err := db.WithContext(ctx).Model(&model.Artifact{}).
		Where("session_id = ?", sessionID).Pluck("title", &titles).Error; err != nil {
		return nil, errors.Wrap(err, "读取会话产物标题失败", "session", sessionID)
	}
	for _, t := range titles {
		have[t] = true
	}
	var missing []string
	for _, k := range needs {
		if !have[k] {
			missing = append(missing, k)
		}
	}
	return missing, nil
}
