// 链断点续跑锚点数据访问（批次三十八，bq_chain_resume）：一会话一行，节点完成即增量
// 覆写。单行 upsert 无多语句事务——不涉 SQLite DEFERRED 锁升级路径。
package repo

import (
	"context"
	"encoding/json"
	"errors"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"gorm.io/gorm"
)

// GetChainResume 取会话的续跑锚点；无行返回 (nil, nil)。
func GetChainResume(ctx context.Context, db *gorm.DB, sessionID string) (*model.ChainResume, error) {
	var row model.ChainResume
	err := db.WithContext(ctx).Where("session_id = ?", sessionID).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}

// SaveChainResume 保存锚点（存在则整行覆写）。
func SaveChainResume(ctx context.Context, db *gorm.DB, row *model.ChainResume) error {
	return db.WithContext(ctx).Save(row).Error
}

// DeleteChainResume 删除锚点（链跑完/人工闸门终止/换输入重置）。
func DeleteChainResume(ctx context.Context, db *gorm.DB, sessionID string) error {
	return db.WithContext(ctx).Where("session_id = ?", sessionID).Delete(&model.ChainResume{}).Error
}

// ChainResumeNodes 解析 Nodes JSON 数组；畸形数据按空列表降级。
func ChainResumeNodes(row *model.ChainResume) []ChainResumeNode {
	if row == nil || row.Nodes == "" {
		return nil
	}
	var out []ChainResumeNode
	if err := json.Unmarshal([]byte(row.Nodes), &out); err != nil {
		return nil
	}
	return out
}

// ChainResumeNode 已完成只读节点的最小复用凭据。
type ChainResumeNode struct {
	Path   string `json:"path"`   // 画布同构路径（"2" / "2/then/0" / "3/branch/1/0"）
	Ref    string `json:"ref"`    // 节点身份：agent slug 或 tool 引用
	Report string `json:"report"` // 节点产出 protocol.Report JSON（原样复用）
}

// SetChainResumeNodes 序列化节点进度（旧→新；同 path 由调用方先去重）。
func SetChainResumeNodes(row *model.ChainResume, nodes []ChainResumeNode) {
	b, err := json.Marshal(nodes)
	if err != nil {
		row.Nodes = ""
		return
	}
	row.Nodes = string(b)
}
