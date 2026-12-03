// repo_chain_version.go -- 链修订存储层（M4-A，spec §6.1）。
// 目录型数据（同 ChainTemplate，无 creator 谓词）；rev 单调递增由 service 读最新+1，
// (chain_id,rev) 唯一索引兜并发双写。
package repo

import (
	"context"
	"errors"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// ErrChainRevisionNotFound revision missing.
var ErrChainRevisionNotFound = errors.New("chain revision not found")

// CreateChainRevision inserts a revision row.
func CreateChainRevision(ctx context.Context, db *gorm.DB, r *model.ChainRevision) error {
	return db.WithContext(ctx).Create(r).Error
}

// ListChainRevisions 修订清单（rev 倒序：最新在前）。
func ListChainRevisions(ctx context.Context, db *gorm.DB, chainID string) ([]model.ChainRevision, error) {
	var out []model.ChainRevision
	if err := db.WithContext(ctx).Where("chain_id = ?", chainID).Order("rev desc").Find(&out).Error; err != nil {
		return nil, err
	}
	return out, nil
}

// LatestChainRevision 最新修订（无=not found）。
func LatestChainRevision(ctx context.Context, db *gorm.DB, chainID string) (*model.ChainRevision, error) {
	var m model.ChainRevision
	err := db.WithContext(ctx).Where("chain_id = ?", chainID).Order("rev desc").First(&m).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrChainRevisionNotFound
	}
	if err != nil {
		return nil, err
	}
	return &m, nil
}

// GetChainRevision 指定修订。
func GetChainRevision(ctx context.Context, db *gorm.DB, chainID string, rev int) (*model.ChainRevision, error) {
	var m model.ChainRevision
	err := db.WithContext(ctx).First(&m, "chain_id = ? AND rev = ?", chainID, rev).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrChainRevisionNotFound
	}
	if err != nil {
		return nil, err
	}
	return &m, nil
}

// GetPublishedChainRevision 当前发布修订（无=nil, nil——链从未发布）。
func GetPublishedChainRevision(ctx context.Context, db *gorm.DB, chainID string) (*model.ChainRevision, error) {
	var m model.ChainRevision
	err := db.WithContext(ctx).First(&m, "chain_id = ? AND state = ?", chainID, model.ChainRevPublished).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &m, nil
}

// SetChainRevisionState 条件改状态（只动指定修订）。
func SetChainRevisionState(ctx context.Context, db *gorm.DB, id uint64, state string) error {
	res := db.WithContext(ctx).Model(&model.ChainRevision{}).Where("id = ?", id).Update("state", state)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrChainRevisionNotFound
	}
	return nil
}

// ArchivePublishedChainRevisions 把该链当前 published 修订全部归档（发布/回滚前置；
// 正常至多一条，条件更新兜历史脏数据）。
func ArchivePublishedChainRevisions(ctx context.Context, db *gorm.DB, chainID string) error {
	return db.WithContext(ctx).Model(&model.ChainRevision{}).
		Where("chain_id = ? AND state = ?", chainID, model.ChainRevPublished).
		Update("state", model.ChainRevArchived).Error
}

// UpdateChainPublishPoint 发布指针落 template（published_rev + live_hash + spec 三写同事务由
// service 顺序保证；本函数只做 template 行更新）。
func UpdateChainPublishPoint(ctx context.Context, db *gorm.DB, chainID string, rev int, spec []byte, liveHash string) error {
	res := db.WithContext(ctx).Model(&model.ChainTemplate{}).Where("id = ?", chainID).Updates(map[string]any{
		"spec":          spec,
		"published_rev": rev,
		"live_hash":     liveHash,
	})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}
