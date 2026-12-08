package repo

// 项目空间存取（0.23）：creator 隔离自动罩 + 团队共享手挂 OR（等值谓词表达不了
// creator=x OR team_id IN (...) ⇒ WithoutScope 底座，作用域参数即隔离事实源）。

import (
	"context"
	stderrors "errors"

	"gorm.io/gorm"

	"github.com/oekit/pkg/errors"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// ListProjects 项目清单（creator 本人 + 团队共享；all=true=admin 全量）。
// 排序：更新时间新→旧，同刻按 id。
func ListProjects(ctx context.Context, db *gorm.DB, creator string, teamSlugs []string, all bool) ([]model.Project, error) {
	q := db.WithContext(ctx).Model(&model.Project{})
	if !all {
		if creator == "" {
			return []model.Project{}, nil
		}
		if len(teamSlugs) > 0 {
			q = q.Where("creator = ? OR team_id IN ?", creator, teamSlugs)
		} else {
			q = q.Where("creator = ?", creator)
		}
	}
	var out []model.Project
	err := q.Order("updated_at DESC, id DESC").Limit(500).Find(&out).Error
	if err != nil {
		return nil, errors.Wrap(err, "读取项目列表失败", "creator", creator)
	}
	if out == nil {
		out = []model.Project{}
	}
	return out, nil
}

// GetProject 按 ID 取行（WithoutScope：可见性由服务层判定，团队共享行的 creator
// 谓词会藏掉成员可见面）。
func GetProject(ctx context.Context, db *gorm.DB, id string) (*model.Project, error) {
	var p model.Project
	err := db.WithContext(ctx).Where("id = ?", id).First(&p).Error
	if stderrors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, errors.Wrap(err, "读取项目失败", "id", id)
	}
	return &p, nil
}

// CreateProject 落项目行。
func CreateProject(ctx context.Context, db *gorm.DB, p *model.Project) error {
	if err := db.WithContext(ctx).Create(p).Error; err != nil {
		return errors.Wrap(err, "创建项目失败", "id", p.ID)
	}
	return nil
}

// UpdateProject 更新名称/描述/颜色（守卫在服务层）。
func UpdateProject(ctx context.Context, db *gorm.DB, id, name, description, color string) error {
	err := db.WithContext(ctx).Model(&model.Project{}).Where("id = ?", id).
		Updates(map[string]any{"name": name, "description": description, "color": color}).Error
	if err != nil {
		return errors.Wrap(err, "更新项目失败", "id", id)
	}
	return nil
}

// UnassignProjectSessions 删除项目前解绑会话（只清 project_id，不删会话/运行记录）。
func UnassignProjectSessions(ctx context.Context, db *gorm.DB, projectID string) (int64, error) {
	res := db.WithContext(ctx).Model(&model.Session{}).Where("project_id = ?", projectID).
		Update("project_id", "")
	return res.RowsAffected, res.Error
}

// DeleteProject 删除项目行（会话解绑由服务层先行）。
func DeleteProject(ctx context.Context, db *gorm.DB, id string) error {
	if err := db.WithContext(ctx).Where("id = ?", id).Delete(&model.Project{}).Error; err != nil {
		return errors.Wrap(err, "删除项目失败", "id", id)
	}
	return nil
}
