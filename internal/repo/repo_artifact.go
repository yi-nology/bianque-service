// 会话产物数据访问（批次八十六，bq_artifact / bq_artifact_version）：登记/版本
// 追加/按会话聚合/版本取回。
package repo

import (
	"context"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"github.com/oekit/gormx"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// UpsertArtifact 找或建产物头（同 session+kind+title 同产物）；返回行与是否新建。
func UpsertArtifact(ctx context.Context, db *gorm.DB, a *model.Artifact) (*model.Artifact, bool, error) {
	var row model.Artifact
	err := db.WithContext(ctx).
		Where("session_id = ? AND kind = ? AND title = ?", a.SessionID, a.Kind, a.Title).
		First(&row).Error
	if err == nil {
		return &row, false, nil
	}
	if err != gorm.ErrRecordNotFound {
		return nil, false, err
	}
	a.LatestSeq = 0
	if err := db.WithContext(ctx).Create(a).Error; err != nil {
		return nil, false, err
	}
	return a, true, nil
}

// AppendArtifactVersion 追加版本（seq = 当前 latest+1，行级锁语义由唯一索引兜底：
// 并发同产物登记时后者撞 uq_artifact_version 报错——产物登记低频，不做重试编排）。
func AppendArtifactVersion(ctx context.Context, db *gorm.DB, artifactID uint64, v *model.ArtifactVersion) error {
	return gormx.InTransactionContext(ctx, db, func(tx *gorm.DB) error {
		var head model.Artifact
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ?", artifactID).First(&head).Error; err != nil {
			return err
		}
		v.ArtifactID = head.ArtifactID
		v.Seq = head.LatestSeq + 1
		if err := tx.Create(v).Error; err != nil {
			return err
		}
		return tx.Model(&model.Artifact{}).Where("id = ?", artifactID).
			Updates(map[string]any{"latest_seq": v.Seq, "updated_at": v.CreatedAt}).Error
	})
}

// ListArtifactsWithVersions 会话产物聚合（头按创建序，版本按 seq 倒序——最新在前）。
func ListArtifactsWithVersions(ctx context.Context, db *gorm.DB, sessionID string) ([]model.Artifact, []model.ArtifactVersion, error) {
	var heads []model.Artifact
	if err := db.WithContext(ctx).Where("session_id = ?", sessionID).Order("id ASC").Find(&heads).Error; err != nil {
		return nil, nil, err
	}
	if len(heads) == 0 {
		return nil, nil, nil
	}
	ids := make([]string, 0, len(heads))
	for _, h := range heads {
		ids = append(ids, h.ArtifactID)
	}
	var versions []model.ArtifactVersion
	if err := db.WithContext(ctx).
		Where("artifact_id IN ?", ids).
		Order("artifact_id ASC, seq DESC").Find(&versions).Error; err != nil {
		return nil, nil, err
	}
	return heads, versions, nil
}

// GetArtifact 按 artifact_id 取头；无 → (nil, nil)。
func GetArtifact(ctx context.Context, db *gorm.DB, artifactID string) (*model.Artifact, error) {
	return firstOrNil[model.Artifact](ctx, db, func(q *gorm.DB) *gorm.DB {
		return q.Where("artifact_id = ?", artifactID)
	})
}

// GetArtifactVersion 取指定版本（seq 0=最新）。
func GetArtifactVersion(ctx context.Context, db *gorm.DB, artifactID string, seq int) (*model.ArtifactVersion, error) {
	return firstOrNil[model.ArtifactVersion](ctx, db, func(q *gorm.DB) *gorm.DB {
		q = q.Where("artifact_id = ?", artifactID)
		if seq > 0 {
			return q.Where("seq = ?", seq)
		}
		return q.Order("seq DESC")
	})
}
