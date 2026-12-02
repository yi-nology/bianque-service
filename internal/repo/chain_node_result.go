package repo

// 链节点产物数据访问（M3-C2）：会话内一节点一行，重跑时按 Plan.Skip 回灌锚点。

import (
	"context"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/oekit/pkg/errors"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// SaveChainNodeResult 覆盖写节点产物（同 session+node 幂等）。
func SaveChainNodeResult(ctx context.Context, db *gorm.DB, r *model.ChainNodeResult) error {
	err := db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "session_id"}, {Name: "node_id"}},
		DoUpdates: clause.AssignmentColumns([]string{
			"chain_slug", "ref", "report", "status", "updated_at",
		}),
	}).Create(r).Error
	if err != nil {
		return errors.Wrap(err, "链节点产物落库失败", "session", r.SessionID, "node", r.NodeID)
	}
	return nil
}

// ListChainNodeResults 会话全部节点产物（node_id 升序，确定性）。
func ListChainNodeResults(ctx context.Context, db *gorm.DB, sessionID string) ([]model.ChainNodeResult, error) {
	var rows []model.ChainNodeResult
	if err := db.WithContext(ctx).
		Where("session_id = ?", sessionID).
		Order("node_id asc").Find(&rows).Error; err != nil {
		return nil, errors.Wrap(err, "读取链节点产物失败", "session", sessionID)
	}
	return rows, nil
}
