// 项目空间服务（0.23 LoopForge Project 对齐 MVP）：
// 会话归属的项目维度——列表/创建/改名/删除；删除只解绑会话不删数据。
//
// 可见性：admin 全量；普通用户 = creator 本人 + 团队共享项目（TeamID ∈ 本人团队 ∪ 自建队）。
package project

import (
	"context"
	"regexp"
	"strings"

	"gorm.io/gorm"

	ekiterrors "github.com/oekit/pkg/errors"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/common"
	"git.enjoye.top/enjoydream/bianque/internal/service/identity"
)

// MaxName 项目名限长（rune）。
const MaxName = 64
const MaxDescription = 256

var colorPattern = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// Svc 项目空间服务。
type Svc struct{ db *gorm.DB }

// New 构造项目服务。
func New(db *gorm.DB) *Svc { return &Svc{db: db} }

// List 当前用户可见项目（admin 全量）。
//
// tenant:iso WithoutScope 底座 + 手挂 creator/teamSlugs OR（等值谓词表达不了）；
// 隔离事实源=repo.ListProjects 的 owner/teamSlugs 参数与 admin 全量分支。
func (s *Svc) List(ctx context.Context, v identity.Viewer) ([]model.Project, error) {
	if v.Identity == "" {
		return []model.Project{}, nil
	}
	if v.Admin() {
		return repo.ListProjects(ctx, s.db, v.Identity, nil, true)
	}
	slugs, err := repo.TeamSlugsUnion(ctx, s.db, v.Identity)
	if err != nil {
		return nil, err
	}
	return repo.ListProjects(ctx, s.db, v.Identity, slugs, false)
}

// Get 可见性守卫的按 ID 取行；不可见=404（不泄露存在性）。
//
// tenant:iso WithoutScope 定点取行 + visible() 判定（creator/团队成员/admin）；
// 不可见与不存在同响应（防枚举）。
func (s *Svc) Get(ctx context.Context, id string, v identity.Viewer) (*model.Project, error) {
	row, err := repo.GetProject(ctx, s.db, strings.TrimSpace(id))
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, ekiterrors.NewNotFoundError("项目不存在")
	}
	ok, err := s.visible(ctx, row, v)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ekiterrors.NewNotFoundError("项目不存在")
	}
	return row, nil
}

// Create 新建项目（teamSlug 非空须为本人团队；空=个人项目）。
//
// tenant:iso 新建自有行 creator=viewer；团队归属先经 TeamSlugsUnion 成员闸。
func (s *Svc) Create(ctx context.Context, name, description, color, teamSlug string, v identity.Viewer) (*model.Project, error) {
	creator := strings.TrimSpace(v.Identity)
	if creator == "" {
		return nil, ekiterrors.NewForbiddenError("创建项目需要登录态")
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, ekiterrors.NewBadRequestError("项目名不能为空")
	}
	if len([]rune(name)) > MaxName {
		return nil, ekiterrors.NewBadRequestError("项目名过长（≤64 字）")
	}
	description = strings.TrimSpace(description)
	if len([]rune(description)) > MaxDescription {
		description = string([]rune(description)[:MaxDescription])
	}
	color = strings.TrimSpace(color)
	if color != "" && !colorPattern.MatchString(color) {
		return nil, ekiterrors.NewBadRequestError("颜色须为 #RRGGBB")
	}
	teamID := ""
	if teamSlug = strings.TrimSpace(teamSlug); teamSlug != "" {
		slugs, err := repo.TeamSlugsUnion(ctx, s.db, creator)
		if err != nil {
			return nil, err
		}
		ok := false
		for _, slug := range slugs {
			if slug == teamSlug {
				ok = true
				break
			}
		}
		if !ok {
			return nil, ekiterrors.NewForbiddenError("只能创建本人所属团队的项目")
		}
		teamID = teamSlug
	}
	row := &model.Project{
		ID: "proj-" + common.RandChars(10), Name: name, Description: description,
		Color: color, Creator: creator, TeamID: teamID,
	}
	if err := repo.CreateProject(ctx, s.db, row); err != nil {
		return nil, err
	}
	return row, nil
}

// Update 改名/描述/颜色（仅创建者或 admin）。
//
// tenant:iso 先经 Get 可见性守卫（visible：creator/团队/admin），再 by-ID 更新。
func (s *Svc) Update(ctx context.Context, id, name, description, color string, v identity.Viewer) (*model.Project, error) {
	row, err := s.Get(ctx, id, v)
	if err != nil {
		return nil, err
	}
	if !v.Admin() && row.Creator != v.Identity {
		return nil, ekiterrors.NewForbiddenError("只有项目创建者可修改")
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, ekiterrors.NewBadRequestError("项目名不能为空")
	}
	if len([]rune(name)) > MaxName {
		return nil, ekiterrors.NewBadRequestError("项目名过长（≤64 字）")
	}
	description = strings.TrimSpace(description)
	if len([]rune(description)) > MaxDescription {
		description = string([]rune(description)[:MaxDescription])
	}
	color = strings.TrimSpace(color)
	if color != "" && !colorPattern.MatchString(color) {
		return nil, ekiterrors.NewBadRequestError("颜色须为 #RRGGBB")
	}
	if err := repo.UpdateProject(ctx, s.db, row.ID, name, description, color); err != nil {
		return nil, err
	}
	row.Name, row.Description, row.Color = name, description, color
	return row, nil
}

// Delete 删除项目：先解绑会话（project_id 置空）再删行；返回解绑会话数。
func (s *Svc) Delete(ctx context.Context, id string, v identity.Viewer) (int64, error) {
	row, err := s.Get(ctx, id, v)
	if err != nil {
		return 0, err
	}
	if !v.Admin() && row.Creator != v.Identity {
		return 0, ekiterrors.NewForbiddenError("只有项目创建者可删除")
	}
	unassigned, err := repo.UnassignProjectSessions(ctx, s.db, row.ID)
	if err != nil {
		return 0, err
	}
	if err := repo.DeleteProject(ctx, s.db, row.ID); err != nil {
		return 0, err
	}
	return unassigned, nil
}

// visible 项目可见性（Get 复用；不查库两次：团队 slugs 一次取齐）。
func (s *Svc) visible(ctx context.Context, row *model.Project, v identity.Viewer) (bool, error) {
	if v.Admin() || row.Creator == v.Identity {
		return true, nil
	}
	if row.TeamID == "" || v.Identity == "" {
		return false, nil
	}
	slugs, err := repo.TeamSlugsUnion(ctx, s.db, v.Identity)
	if err != nil {
		return false, err
	}
	for _, slug := range slugs {
		if slug == row.TeamID {
			return true, nil
		}
	}
	return false, nil
}

// Visible 供会话创建面校验 project_id（跨域消费窄接口）。
func (s *Svc) Visible(ctx context.Context, id string, v identity.Viewer) (bool, error) {
	row, err := repo.GetProject(ctx, s.db, strings.TrimSpace(id))
	if err != nil || row == nil {
		return false, err
	}
	return s.visible(ctx, row, v)
}
