package repo

// 链节点产物数据访问（M3-C2）：会话内一节点一行，重跑时按 Plan.Skip 回灌锚点。

import (
	"context"
	"errors"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	ekiterrors "github.com/oekit/pkg/errors"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// SaveChainNodeResult 覆盖写节点产物（同 session+node 幂等）。
func SaveChainNodeResult(ctx context.Context, db *gorm.DB, r *model.ChainNodeResult) error {
	err := db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "session_id"}, {Name: "node_id"}},
		DoUpdates: clause.AssignmentColumns([]string{
			"chain_slug", "ref", "report", "status", "event_id_start", "event_id_end", "updated_at",
		}),
	}).Create(r).Error
	if err != nil {
		return ekiterrors.Wrap(err, "链节点产物落库失败", "session", r.SessionID, "node", r.NodeID)
	}
	return nil
}

// ListChainNodeResults 会话全部节点产物（node_id 升序，确定性）。
func ListChainNodeResults(ctx context.Context, db *gorm.DB, sessionID string) ([]model.ChainNodeResult, error) {
	var rows []model.ChainNodeResult
	if err := db.WithContext(ctx).
		Where("session_id = ?", sessionID).
		Order("node_id asc").Find(&rows).Error; err != nil {
		return nil, ekiterrors.Wrap(err, "读取链节点产物失败", "session", sessionID)
	}
	return rows, nil
}

// GetChainNodeResult 单节点产物；不存在返回 (nil, nil)（调用方按资源语义 404，
// 不把「没有产物」误报成数据层错误）。
func GetChainNodeResult(ctx context.Context, db *gorm.DB, sessionID, nodeID string) (*model.ChainNodeResult, error) {
	var row model.ChainNodeResult
	err := db.WithContext(ctx).
		Where("session_id = ? AND node_id = ?", sessionID, nodeID).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, ekiterrors.Wrap(err, "读取链节点产物失败", "session", sessionID, "node", nodeID)
	}
	return &row, nil
}
