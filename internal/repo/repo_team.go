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

// ErrTeamNotFound 域内哨兵（**服务层翻译 404**）。
//
// ⚠️ **翻译点是 service 层，不是这里**（2026-10-22 订正）：本仓的 repo 层有**两套**错误构造风格——
//
//	✅ getOr404 → notFoundf → *ekiterrors.BizError（自带 HTTPCode=404，handler 直落 404）
//	❌ 裸哨兵 errors.New（**不是** BizError ⇒ handler 的 mw.Fail 用 errors.As 匹配不上
//	   ⇒ 落兜底 500）
//
// 本哨兵属第二种 ⇒ **必须由 service 层翻译**才能落 404。翻译时**必须保链**
// （`ekiterrors.WrapBizErrorWithStatus(404, 404, msg, err)`：带 Cause 且实现 Unwrap），
// 否则 `errors.Is(err, ErrTeamNotFound)` 失效 ⇒ repo_team_test.go 的哨兵契约被打破。
//
// 翻译点：`TeamSvc.GetWithMembers`（2026-10-22 修；此前「服务层翻译 404」是**死条文**——
// 只有 Update/Delete 翻译，GetWithMembers 直接透传 ⇒ `GET /api/v1/teams/:slug`
// 对不存在的团队返 **500** 而非 404，2026-10-22 生产环境实弹）。
var ErrTeamNotFound = errors.New("团队不存在")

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

// AddTeamMemberRole 带角色/来源入队（批次一百一十四 role；批次二百四十五 source——
// OIDC 双向回收按来源差集，手工行缺省 manual 永不回收）。
func AddTeamMemberRole(ctx context.Context, db *gorm.DB, teamSlug, username, role, source string) error {
	return db.WithContext(ctx).Create(&model.TeamMember{TeamSlug: teamSlug, Username: username, Role: role, Source: source, CreatedAt: time.Now()}).Error
}

// SetTeamMemberRole 角色变更（owner 行保护在服务层——转让通道专用）。
func SetTeamMemberRole(ctx context.Context, db *gorm.DB, teamSlug, username, role string) error {
	return db.WithContext(ctx).Model(&model.TeamMember{}).
		Where(&model.TeamMember{TeamSlug: teamSlug, Username: username}).Update("role", role).Error
}

// ListTeamMembersOfUser 用户全部成员关系（批次二百四十五 OIDC prune 差集源）。
func ListTeamMembersOfUser(ctx context.Context, db *gorm.DB, username string) ([]model.TeamMember, error) {
	var out []model.TeamMember
	err := db.WithContext(ctx).Where(&model.TeamMember{Username: username}).Find(&out).Error
	return out, err
}

// TeamOwners 团队长名清单（role=owner 行）。
func TeamOwners(ctx context.Context, db *gorm.DB, teamSlug string) ([]string, error) {
	var out []string
	err := db.WithContext(ctx).Model(&model.TeamMember{}).
		Where(&model.TeamMember{TeamSlug: teamSlug, Role: model.TeamRoleOwner}).Pluck("username", &out).Error
	return out, err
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

// TeamSlugsOwnedBy 用户自建团队 slug 集（建团者不入成员表——MyTeams 并集源，
// 批次二百四十七前端团队候选补全）。
func TeamSlugsOwnedBy(ctx context.Context, db *gorm.DB, username string) ([]string, error) {
	if username == "" {
		return nil, nil
	}
	var out []string
	err := db.WithContext(ctx).Model(&model.Team{}).
		Where(&model.Team{CreatedBy: username}).Pluck("slug", &out).Error
	return out, err
}

// TeamSlugsUnion 「调用者所属团队」并集：成员表行 ∪ 自建队（去重保序，成员行在前）。
//
// 语义单源：建团者即团队长，所有权锚点**不入成员表**（批一百一十四设计）⇒ 任何
// 「team of the caller」校验只查 TeamSlugsOf 都会漏掉自建队（实弹 2026-12-04：
// admin 建队后立即建绑定该队的需求被 403「无权操作该需求」）。团队候选/需求域/用量
// 切片等消费面一律走本函数；只有「纯成员关系」语义（如 IsTeamMember）才用 TeamSlugsOf。
func TeamSlugsUnion(ctx context.Context, db *gorm.DB, username string) ([]string, error) {
	mine, err := TeamSlugsOf(ctx, db, username)
	if err != nil {
		return nil, err
	}
	owned, err := TeamSlugsOwnedBy(ctx, db, username)
	if err != nil {
		return nil, err
	}
	seen := make(map[string]bool, len(mine)+len(owned))
	for _, s := range mine {
		seen[s] = true
	}
	for _, s := range owned {
		if !seen[s] {
			seen[s] = true
			mine = append(mine, s)
		}
	}
	return mine, nil
}

// MemberRole 单成员角色（不在队=空串；批次一百一十四 owner 判定用）。
func MemberRole(ctx context.Context, db *gorm.DB, teamSlug, username string) (string, error) {
	var row model.TeamMember
	err := db.WithContext(ctx).Where(&model.TeamMember{TeamSlug: teamSlug, Username: username}).First(&row).Error
	if err != nil {
		return "", err
	}
	return row.Role, nil
}

// UpdateTeamCreatedBy 改建团者锚点（批次一百一十九所有权转让：IsOwner 兜底随迁）。
func UpdateTeamCreatedBy(ctx context.Context, db *gorm.DB, teamSlug, newOwner string) error {
	return db.WithContext(ctx).Model(&model.Team{}).Where(&model.Team{Slug: teamSlug}).
		Update("created_by", newOwner).Error
}
