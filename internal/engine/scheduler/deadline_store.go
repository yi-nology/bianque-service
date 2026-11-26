// deadline_store.go — kernel deadline.Store 的锚点适配（sess.DeadlineAt 列）。
//
// kernel Persist 只在「该写」时调 SaveAnchor 一次；LoadAnchor 本用于续跑轮，
// 本仓的锚点读侧走 sess 行快照（认领查询即带出），故 LoadAnchor 返回未写。
package scheduler

import (
	"context"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/repo"
	kdeadline "github.com/oagentkit/goagent-kernel/deadline"
)

// deadlineStore 锚点持久化接缝：写侧落 bq_session.deadline_at。
type deadlineStore struct {
	db        *gorm.DB
	sessionID string
}

// LoadAnchor 未写返回 (nil, nil)（读侧由 sess 行快照承载，见文件头）。
func (deadlineStore) LoadAnchor(context.Context) (*kdeadline.Anchor, error) {
	return nil, nil
}

// SaveAnchor 写锚点（首轮认领成功后一次）。
func (s deadlineStore) SaveAnchor(ctx context.Context, a kdeadline.Anchor) error {
	ddl := a.DeadlineAt
	return repo.SetSessionDeadline(ctx, s.db, s.sessionID, &ddl)
}
