// repo_team.go — 团队域持久化（批次九十四，G2b）：bq_team + bq_team_member。
// 全部直写 gorm（域内单表语义，无跨表事务需求；成员唯一索引裁并发双加）。
package repo

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// ErrTeamNotFound / ErrTeamMemberNotFound 域内哨兵（服务层翻译 404）。
var (
	ErrTeamNotFound       = errors.New("团队不存在")
	ErrTeamMemberNotFound = errors.New("团队成员不存在")
)

func CreateTeam(ctx context.Context, db *gorm.DB, t *model.Team) error {
	return db.WithContext(ctx).Create(t).Error
}

func SaveTeam(ctx context.Context, db *gorm.DB, t *model.Team) error {
	return db.WithContext(ctx).Save(t).Error
}

func GetTeam(ctx context.Context, db *gorm.DB, slug string) (*model.Team, error) {
	var row model.Team
	err := db.WithContext(ctx).Where(&model.Team{Slug: slug}).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrTeamNotFound
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}

func ListTeams(ctx context.Context, db *gorm.DB) ([]model.Team, error) {
	var out []model.Team
	err := db.WithContext(ctx).Order("id ASC").Find(&out).Error
	return out, err
}

// DeleteTeam 删团队（含成员关系；资源侧 team_id 引用由服务层先行校验——有在用资源即拒删）。
func DeleteTeam(ctx context.Context, db *gorm.DB, slug string) (bool, error) {
	if err := db.WithContext(ctx).Where(&model.TeamMember{TeamSlug: slug}).Delete(&model.TeamMember{}).Error; err != nil {
		return false, err
	}
	res := db.WithContext(ctx).Where(&model.Team{Slug: slug}).Delete(&model.Team{})
	return res.RowsAffected > 0, res.Error
}

func AddTeamMember(ctx context.Context, db *gorm.DB, teamSlug, username string) error {
	return db.WithContext(ctx).Create(&model.TeamMember{TeamSlug: teamSlug, Username: username, CreatedAt: time.Now()}).Error
}

func RemoveTeamMember(ctx context.Context, db *gorm.DB, teamSlug, username string) (bool, error) {
	res := db.WithContext(ctx).Where(&model.TeamMember{TeamSlug: teamSlug, Username: username}).Delete(&model.TeamMember{})
	return res.RowsAffected > 0, res.Error
}

func ListTeamMembers(ctx context.Context, db *gorm.DB, teamSlug string) ([]model.TeamMember, error) {
	var out []model.TeamMember
	err := db.WithContext(ctx).Where(&model.TeamMember{TeamSlug: teamSlug}).Order("id ASC").Find(&out).Error
	return out, err
}

// IsTeamMember 成员判定（可见性闸热路径；EXISTS 语义单行查询）。
func IsTeamMember(ctx context.Context, db *gorm.DB, teamSlug, username string) bool {
	if teamSlug == "" || username == "" {
		return false
	}
	var cnt int64
	_ = db.WithContext(ctx).Model(&model.TeamMember{}).
		Where(&model.TeamMember{TeamSlug: teamSlug, Username: username}).Limit(1).Count(&cnt).Error
	return cnt > 0
}

// TeamSlugsOf 用户所属团队 slug 集（会话列表过滤的 IN 子查询源）。
func TeamSlugsOf(ctx context.Context, db *gorm.DB, username string) ([]string, error) {
	if username == "" {
		return nil, nil
	}
	var out []string
	err := db.WithContext(ctx).Model(&model.TeamMember{}).
		Where(&model.TeamMember{Username: username}).Pluck("team_slug", &out).Error
	return out, err
}
