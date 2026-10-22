// team_svc.go — 团队域服务（批次九十四，G2b）：admin CRUD + 成员管理 + 可见性判定。
// 语义基线：资源（会话/凭证）team 非空 → 成员+admin 可见；空 → 既有全局/归属语义
// （向后兼容，匿名/存量形态零漂移——权限面三态收口同款红线）。
package identity

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"gorm.io/gorm"

	ekiterrors "github.com/oekit/pkg/errors"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/audit"
)

// teamSlugRe 团队 slug 词表（对齐 webhook 源形态：小写字母数字连字符）。
var teamSlugRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,31}$`)

// TeamSvc 团队域（db 直依；无后台协程无外部依赖——直构单测免装配）。
// sync 三参（批次一百一十七）：OIDC groups→team 同步配置（SyncConfigure 注入）。
type TeamSvc struct {
	db *gorm.DB

	// OIDC groups→team 同步配置（批次一百一十七；SyncConfigure 注入，缺省关）。
	syncEnabled    bool
	syncPrefix     string
	syncAutoCreate bool
	syncPrune      bool // 批次二百四十五：双向回收（oidc 来源成员按登录 groups 差集移除）

	// audit 管理操作审计（批次二百六十六；SetAudit 注入，nil=no-op）。
	audit *audit.AuditSvc
}

func NewTeamSvc(db *gorm.DB) *TeamSvc { return &TeamSvc{db: db} }

// SetAudit 注入审计面（run.go 装配）。
func (s *TeamSvc) SetAudit(a *audit.AuditSvc) { s.audit = a }

// auditOp 变参 operator 取首（团队变更函数的 operator 用 `operator ...string` 变参
// 形态——存量调用点（测试/OIDC 同步）零改动兼容，HTTP handler 显式传 operatorOf(c)；
// 缺省 system=非 HTTP 路径）。
func auditOp(operator []string) string {
	if len(operator) > 0 && operator[0] != "" {
		return operator[0]
	}
	return "system"
}

// Create 建团队（admin；slug 唯一）。
func (s *TeamSvc) Create(ctx context.Context, slug, name, creator string) (*model.Team, error) {
	slug = strings.TrimSpace(slug)
	if !teamSlugRe.MatchString(slug) {
		return nil, ekiterrors.NewBadRequestError("slug 非法（小写字母数字连字符，2-32 位，字母或数字开头）: " + slug)
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = slug
	}
	if dup, _ := repo.GetTeam(ctx, s.db, slug); dup != nil {
		return nil, ekiterrors.NewConflictError(fmt.Sprintf("团队已存在: %s", slug))
	}
	t := &model.Team{Slug: slug, Name: name, CreatedBy: creator, CreatedAt: time.Now()}
	if err := repo.CreateTeam(ctx, s.db, t); err != nil {
		if IsDuplicateErr(err) {
			return nil, ekiterrors.NewConflictError(fmt.Sprintf("团队已存在: %s", slug))
		}
		return nil, err
	}
	s.audit.Record(audit.AuditEntry{Actor: creator, Action: audit.AuditTeamCreate,
		ResourceType: "team", ResourceID: slug, Detail: map[string]any{"name": name}})
	return t, nil
}

// Update 改名（slug 不可变——资源侧引用键）。
// Update 团队设置（批次二百四十三扩人设）：name 空=保留现名（支持 instruction 单独
// 更新）；instruction 非 nil 才变更（空串=清除）——团队人设改动全队即时生效（注入面
// 每 LLM 环节现查）。
func (s *TeamSvc) Update(ctx context.Context, slug, name string, instruction *string, operator ...string) (*model.Team, error) {
	t, err := repo.GetTeam(ctx, s.db, slug)
	if err != nil {
		return nil, ekiterrors.NewNotFoundError(fmt.Sprintf("团队不存在: %s", slug))
	}
	if name = strings.TrimSpace(name); name != "" {
		t.Name = name
	}
	if instruction != nil {
		t.Instruction = strings.TrimSpace(*instruction)
	}
	if err := repo.SaveTeam(ctx, s.db, t); err != nil {
		return nil, err
	}
	s.audit.Record(audit.AuditEntry{Actor: auditOp(operator), Action: audit.AuditTeamUpdate,
		ResourceType: "team", ResourceID: slug,
		Detail: map[string]any{"name": t.Name, "instruction_set": instruction != nil}})
	return t, nil
}

// Delete 删团队：有成员先清（服务层拒删非空团队——防误删断联）；资源引用计数=会话/
// 凭证 team 侧引用，非零即拒（显式迁走资源再删）。
func (s *TeamSvc) Delete(ctx context.Context, slug string, operator ...string) error {
	if _, err := repo.GetTeam(ctx, s.db, slug); err != nil {
		return ekiterrors.NewNotFoundError(fmt.Sprintf("团队不存在: %s", slug))
	}
	members, err := repo.ListTeamMembers(ctx, s.db, slug)
	if err != nil {
		return err
	}
	if len(members) > 0 {
		return ekiterrors.NewConflictError(fmt.Sprintf("团队 %s 仍有 %d 名成员，请先移除", slug, len(members)))
	}
	var sessCnt, credCnt int64
	_ = s.db.WithContext(ctx).Model(&model.Session{}).Where("team_id = ?", slug).Count(&sessCnt).Error
	_ = s.db.WithContext(ctx).Model(&model.Credential{}).Where("team_id = ?", slug).Count(&credCnt).Error
	if sessCnt > 0 || credCnt > 0 {
		return ekiterrors.NewConflictError(fmt.Sprintf("团队 %s 仍有在用资源（会话 %d/凭证 %d），请先迁移", slug, sessCnt, credCnt))
	}
	if _, err := repo.DeleteTeam(ctx, s.db, slug); err != nil {
		return err
	}
	s.audit.Record(audit.AuditEntry{Actor: auditOp(operator), Action: audit.AuditTeamDelete,
		ResourceType: "team", ResourceID: slug})
	return nil
}

// List 团队名册（含成员名；admin 管理面）。
func (s *TeamSvc) List(ctx context.Context) ([]TeamWithMembers, error) {
	teams, err := repo.ListTeams(ctx, s.db)
	if err != nil {
		return nil, err
	}
	out := make([]TeamWithMembers, 0, len(teams))
	for i := range teams {
		out = append(out, s.withMembers(ctx, teams[i]))
	}
	return out, nil
}

// withMembers 名册行装配（成员名平铺+逐人角色，批次二百四十五角色透出）。
func (s *TeamSvc) withMembers(ctx context.Context, t model.Team) TeamWithMembers {
	members, _ := repo.ListTeamMembers(ctx, s.db, t.Slug)
	names := make([]string, 0, len(members))
	roles := make(map[string]string, len(members))
	for _, m := range members {
		names = append(names, m.Username)
		roles[m.Username] = m.Role
	}
	return TeamWithMembers{Team: t, Members: names, Owners: s.Owners(ctx, t.Slug), Roles: roles}
}

// TeamWithMembers 名册行（成员名平铺——管理面卡片直渲染）。
type TeamWithMembers struct {
	model.Team
	Members []string          `json:"members"`
	Owners  []string          `json:"owners"` // 团队长（批次一百一十四：owner 角色行 ∪ 建团者）
	Roles   map[string]string `json:"-"`      // 逐人角色（批次二百四十五 admin 档透出；缺 member）
}

// AddMember 加成员（username 须为既有账号；重复加幂等冲突拒）。创建者前置拒绝
// （批次二百四十六，215 实弹边角收口）：建团者不入成员表（一百一十四设计，IsOwner
// ∪ CreatedBy 已覆盖其身份）——此前把创建者加成成员行会产生「永不可移」的死行
// （RemoveMember 的创建者保护会拦住它），团队因此永远清不空删不掉。
// AddMember 加成员（username 须为既有账号；重复加幂等冲突拒）。role 入队即定档
// （批次二百四十九：member 缺省 | admin=团队管理员；owner 词表拒——唯一通道是所有权
// 转让）。admin 档提拔的守卫分档在 handler（role=admin 走 requireTeamManager owner 档，
// 团队管理员加人只能 member）。创建者前置拒绝（批次二百四十六，215 实弹边角收口）：
// 建团者不入成员表（一百一十四设计，IsOwner ∪ CreatedBy 已覆盖其身份）——此前把
// 创建者加成成员行会产生「永不可移」的死行（RemoveMember 的创建者保护会拦住它），
// 团队因此永远清不空删不掉。
func (s *TeamSvc) AddMember(ctx context.Context, teamSlug, username, role string, operator ...string) error {
	if _, err := repo.GetTeam(ctx, s.db, teamSlug); err != nil {
		return ekiterrors.NewNotFoundError(fmt.Sprintf("团队不存在: %s", teamSlug))
	}
	username = strings.TrimSpace(username)
	if username == "" {
		return ekiterrors.NewBadRequestError("username 必填")
	}
	if role == "" {
		role = model.TeamRoleMember
	}
	if role != model.TeamRoleAdmin && role != model.TeamRoleMember {
		return ekiterrors.NewBadRequestError("role 非法（member|admin；owner 走所有权转让）: " + role)
	}
	if t, err := repo.GetTeam(ctx, s.db, teamSlug); err == nil && t.CreatedBy == username {
		return ekiterrors.NewBadRequestError("创建者即为团队长（所有权锚点不入成员表），无需重复入队")
	}
	if _, err := repo.GetUserByUsername(ctx, s.db, username); err != nil {
		return ekiterrors.NewBadRequestError(fmt.Sprintf("账号不存在: %s", username))
	}
	if err := repo.AddTeamMemberRole(ctx, s.db, teamSlug, username, role, model.TeamMemberSourceManual); err != nil {
		if IsDuplicateErr(err) {
			return ekiterrors.NewConflictError(fmt.Sprintf("%s 已是成员", username))
		}
		return err
	}
	s.audit.Record(audit.AuditEntry{Actor: auditOp(operator), Action: audit.AuditTeamMemberAdd,
		ResourceType: "team", ResourceID: teamSlug,
		Detail: map[string]any{"username": username, "role": role}})
	return nil
}

// RemoveMember 移除成员。
// RemoveMember 从团队移除成员（批次一百一十四：owner 角色行与创建者不可移除——
// 所有权锚点；转让所有权另批）。
func (s *TeamSvc) RemoveMember(ctx context.Context, teamSlug, username string, operator ...string) error {
	if role, rerr := repo.MemberRole(ctx, s.db, teamSlug, username); rerr == nil && role == model.TeamRoleOwner {
		return ekiterrors.NewForbiddenError("团队长不可移除（先转让所有权）")
	}
	// 创建者保护收窄为 owner 行（批次二百四十六）：所有权锚点=Team.CreatedBy 列
	//（IsOwner 双判第二源），普通成员档的创建者历史死行可移——否则团队永远清不空。
	if t, err := repo.GetTeam(ctx, s.db, teamSlug); err == nil && t.CreatedBy == username {
		ok, derr := repo.RemoveTeamMember(ctx, s.db, teamSlug, username)
		if derr != nil {
			return derr
		}
		if !ok {
			return ekiterrors.NewNotFoundError(fmt.Sprintf("%s 不是 %s 的成员", username, teamSlug))
		}
		s.recordMemberRemove(teamSlug, username, operator)
		return nil
	}
	ok, err := repo.RemoveTeamMember(ctx, s.db, teamSlug, username)
	if err != nil {
		return err
	}
	if !ok {
		return ekiterrors.NewNotFoundError(fmt.Sprintf("%s 不是 %s 的成员", username, teamSlug))
	}
	s.recordMemberRemove(teamSlug, username, operator)
	return nil
}

func (s *TeamSvc) recordMemberRemove(teamSlug, username string, operator []string) {
	s.audit.Record(audit.AuditEntry{Actor: auditOp(operator), Action: audit.AuditTeamMemberDel,
		ResourceType: "team", ResourceID: teamSlug,
		Detail: map[string]any{"username": username}})
}

// IsTeamAdmin 团队管理员判定（批次二百四十五角色细化）：admin 角色行。与 owner
// 判定分开——成员管理面守卫=owner∪admin∪全局 admin，角色变更/转让/删队=owner∪全局 admin。
func (s *TeamSvc) IsTeamAdmin(ctx context.Context, teamSlug, username string) bool {
	if s == nil || username == "" {
		return false
	}
	role, err := repo.MemberRole(ctx, s.db, teamSlug, username)
	return err == nil && role == model.TeamRoleAdmin
}

// SetMemberRole 角色变更（批次二百四十五）：owner 行拒改（所有权走转让通道）；
// 词表 admin|member。调用方守卫=全局 admin 或本队 owner（requireTeamManager 档）。
func (s *TeamSvc) SetMemberRole(ctx context.Context, teamSlug, username, role string, operator ...string) error {
	if _, err := repo.GetTeam(ctx, s.db, teamSlug); err != nil {
		return ekiterrors.NewNotFoundError(fmt.Sprintf("团队不存在: %s", teamSlug))
	}
	if role != model.TeamRoleAdmin && role != model.TeamRoleMember {
		return ekiterrors.NewBadRequestError("role 非法（admin|member）: " + role)
	}
	cur, err := repo.MemberRole(ctx, s.db, teamSlug, username)
	if err != nil {
		return ekiterrors.NewNotFoundError(fmt.Sprintf("%s 不是 %s 的成员", username, teamSlug))
	}
	if cur == model.TeamRoleOwner {
		return ekiterrors.NewForbiddenError("团队长角色不可在此变更（走所有权转让）")
	}
	if cur == role {
		return nil
	}
	if err := repo.SetTeamMemberRole(ctx, s.db, teamSlug, username, role); err != nil {
		return err
	}
	s.audit.Record(audit.AuditEntry{Actor: auditOp(operator), Action: audit.AuditTeamMemberRole,
		ResourceType: "team", ResourceID: teamSlug,
		Detail: map[string]any{"username": username, "from": cur, "to": role}})
	return nil
}

// IsMember 团队可见性热路径判定（CanView/凭证过滤共用）。
func (s *TeamSvc) IsMember(ctx context.Context, teamSlug, username string) bool {
	if s == nil {
		return false
	}
	return repo.IsTeamMember(ctx, s.db, teamSlug, username)
}

// SlugsOf 用户所属团队 slug 集（会话列表 IN 过滤源）。
func (s *TeamSvc) SlugsOf(ctx context.Context, username string) []string {
	if s == nil {
		return nil
	}
	slugs, _ := repo.TeamSlugsOf(ctx, s.db, username)
	return slugs
}

// MySlugs 前端「我的团队」候选并集（批次二百四十七）：成员表行 ∪ 自建队——建团者
// 不入成员表（一百一十四设计），此前自建队对 owner 本人在 KB 建档/凭证团队选择/
// 用量切片等候选面不可见。去重保序（成员行在前）。
func (s *TeamSvc) MySlugs(ctx context.Context, username string) []string {
	if s == nil {
		return nil
	}
	mine := s.SlugsOf(ctx, username)
	owned, _ := repo.TeamSlugsOwnedBy(ctx, s.db, username)
	seen := make(map[string]bool, len(mine)+len(owned))
	for _, s2 := range mine {
		seen[s2] = true
	}
	for _, s2 := range owned {
		if !seen[s2] {
			seen[s2] = true
			mine = append(mine, s2)
		}
	}
	return mine
}

// Get 取单团队（成员管理回显用；不存在 404）。
func (s *TeamSvc) Get(ctx context.Context, slug string) (*model.Team, error) {
	return repo.GetTeam(ctx, s.db, slug)
}

// GetWithMembers 单团队名册行（GetTeam 端点装配；含逐人角色，批次二百四十五）。
//
// ⚠️ **哨兵在此翻译成 404**（2026-10-22 215 生产实弹修）：`repo.GetTeam` 返的是**裸哨兵**
// `repo.ErrTeamNotFound`（`errors.New`，**不是** `*ekiterrors.BizError`）⇒ handler 的
// `mw.Fail` 用 `errors.As(err, &bizErr)` **匹配不上** ⇒ 落兜底 **500**（不是 404）。
//
// 生产实弹：`GET /api/v1/teams/<不存在的 slug>` 返回 500（日志 `middleware-fail err=团队不存在`），
// 而同文件 `Update`/`Delete` 因为**显式包了** `ekiterrors.NewNotFoundError` ⇒ 返回 404。
// ⇒ **同一个 service 里两套写法**，断链只发生在「直接透传」的那几处。
//
// 修在此处（而不是 `Get`）的理由：`Get` 的哨兵语义被**内部判定面**依赖
// （`requireTeamManager` 等处按「取不到 ⇒ 不许操作」用，不判错误类型），
// 而 `GetWithMembers` 的**全部**调用点（3 处 handler）都**直达 `mw.Fail`** ⇒
// 在此翻译 = 一次修好 3 个断链点 + 零内部契约影响。
//
// 与 `repo_team.go` 的注释契约对齐：那边写的是「域内哨兵（**服务层翻译 404**）」
// ——此前**服务层没翻译**，契约是死条文（与台账 §8.41「仓库声明 ≠ 生产实际」同族）。
func (s *TeamSvc) GetWithMembers(ctx context.Context, slug string) (*TeamWithMembers, error) {
	t, err := s.Get(ctx, slug)
	if err != nil {
		if errors.Is(err, repo.ErrTeamNotFound) {
			// WrapBizErrorWithStatus（不是 NewNotFoundError）：前者带 `Cause` 且实现 Unwrap
			// ⇒ **保住底层哨兵链**（errors.Is 仍能判出 repo.ErrTeamNotFound；
			// repo_team_test.go 的哨兵契约不被破坏），同时显式落 HTTPCode=404。
			// 用 NewNotFoundError 会**丢链** ⇒ 哨兵不可判 ⇒ 是「修一个断三个」的改法。
			return nil, ekiterrors.WrapBizErrorWithStatus(404, 404,
				fmt.Sprintf("团队不存在: %s", slug), err)
		}
		return nil, err
	}
	row := s.withMembers(ctx, *t)
	return &row, nil
}

// Members 团队成员名清单（回显平铺）。
func (s *TeamSvc) Members(ctx context.Context, slug string) ([]string, error) {
	members, err := repo.ListTeamMembers(ctx, s.db, slug)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(members))
	for _, m := range members {
		names = append(names, m.Username)
	}
	return names, nil
}

// MineTeamsOf viewer 本队 slug 集（入口平面守卫/凭证引用校验共用；匿名=空集）。
func MineTeamsOf(ctx context.Context, teams *TeamSvc, v Viewer) map[string]bool {
	mine := map[string]bool{}
	if v.LoggedIn() && teams != nil {
		for _, slug := range teams.SlugsOf(ctx, v.Identity) {
			mine[slug] = true
		}
	}
	return mine
}

// TeamRowVisible List 读面团队过滤单行谓词（批次九十四起各资产 List 逐字同款条件，
// 2026-10-04 收口）：全局行（空 team）恒可见，挂团行仅本队成员可见。admin 全量由
// 各 List 前置短路——勿对 admin 走本谓词（mine 为空集会滤掉全部挂团行）。
func TeamRowVisible(teamID string, mine map[string]bool) bool {
	return teamID == "" || mine[teamID]
}

// TeamRowsVisible List 读面团队过滤切片形态（teamOf 取行挂团 slug）。
func TeamRowsVisible[T any](rows []T, mine map[string]bool, teamOf func(T) string) []T {
	out := make([]T, 0, len(rows))
	for _, r := range rows {
		if TeamRowVisible(teamOf(r), mine) {
			out = append(out, r)
		}
	}
	return out
}

// EntryTeamWriteAllowed 入站平面写权限判定（批次一百零四，入口平面团队化）：
// admin 恒真；登录成员=目标行挂本队（rowTeam 空=全局行仅 admin）；其余（匿名）
// 拒绝。authn 关闭的特权语义由 handler 以特权 Viewer 表达——本函数不感知 authn
// （requireAdmin 关闭态放行同款回退，mock/e2e/单机演示零漂移）。
func EntryTeamWriteAllowed(v Viewer, rowTeam string, mine map[string]bool) bool {
	if v.Admin() {
		return true
	}
	return v.LoggedIn() && rowTeam != "" && mine[rowTeam]
}

// EntryTeamClaimable 建/改时挂团队合法性（批次一百零四）：团队须存在；非 admin 须本队。
// 返回语义错误文案。
//
// # oldTeam = 变更**前**的作用域（新建时为空串）
//
// 为什么必须带 oldTeam：本函数此前对「空 teamSlug」直接 return nil，注释写
// 「空=回全局（仅 admin 达此分支，**调用方保证**）」——但调用方没保证：
// Update 路径先按**旧** team_id 判写权（成员在队内 ⇒ 通过），再拿**可为空**的
// in.TeamID 走本函数 ⇒ **成员能把本队资产降级成全局**（读侧 TeamRowVisible("")
// 恒真 ⇒ 全体登录用户可读；同仓 Create 路径是严的，故这是笔误不是意图）。
//
// 把降级闸收进本函数 ⇒ 四个服务的 Update 路径不必各自记得判（不变式进代码不进注释）。
func EntryTeamClaimable(ctx context.Context, db *gorm.DB, teams *TeamSvc, v Viewer, oldTeam, newTeam string, mine map[string]bool) error {
	// 降级闸：非 admin 不得把 team 行降为全局（空=全局是**更宽**的可见面，不是更窄）。
	if newTeam == "" {
		if oldTeam != "" && !v.Admin() {
			return ekiterrors.NewForbiddenError("非管理员不可将资产改为全局作用域（全局作用域对全体登录用户可见）")
		}
		return nil
	}
	if _, err := repo.GetTeam(ctx, db, newTeam); err != nil {
		return ekiterrors.NewBadRequestError(fmt.Sprintf("团队不存在: %s", newTeam))
	}
	if !v.Admin() && !mine[newTeam] {
		return ekiterrors.NewForbiddenError(fmt.Sprintf("非团队成员不可挂团队 %s", newTeam))
	}
	return nil
}

// IsOwner 团队长判定（批次一百一十四）：owner 角色行或建团者兜底（存量团队零迁移）。
// 平台 admin 恒超集（调用方叠加）。
func (s *TeamSvc) IsOwner(ctx context.Context, teamSlug, username string) bool {
	if s == nil || teamSlug == "" || username == "" {
		return false
	}
	if t, err := repo.GetTeam(ctx, s.db, teamSlug); err == nil && t.CreatedBy == username {
		return true
	}
	owners, err := repo.TeamOwners(ctx, s.db, teamSlug)
	if err != nil {
		return false
	}
	for _, o := range owners {
		if o == username {
			return true
		}
	}
	return false
}

// Owners 团队长名清单（member 行 role=owner ∪ CreatedBy 兜底，去重）。
func (s *TeamSvc) Owners(ctx context.Context, slug string) []string {
	owners, _ := repo.TeamOwners(ctx, s.db, slug)
	set := map[string]bool{}
	out := make([]string, 0, len(owners)+1)
	if t, err := repo.GetTeam(ctx, s.db, slug); err == nil && t.CreatedBy != "" {
		set[t.CreatedBy] = true
		out = append(out, t.CreatedBy)
	}
	for _, o := range owners {
		if !set[o] {
			set[o] = true
			out = append(out, o)
		}
	}
	return out
}

// SyncUserGroups OIDC groups→team 同步（批次一百一十七）：登录 claims groups 映射
// 成员关系——只增不删（手工入队与团队长授予不受同步影响）；team 不存在按 AutoCreate
// 决定是否自动建（slug=group 名 slug 化，CreatedBy=oidc-sync）。异步容错：单 group
// 失败跳过不阻断登录（同步是有益副作用，非准入闸门）。SyncEnabled/GroupPrefix 由
// 组合根按 conf 注入（SyncConfigure）；未配置=直接返回零行为。
func (s *TeamSvc) SyncUserGroups(ctx context.Context, username string, groups []string) {
	username = strings.TrimSpace(username)
	if !s.syncEnabled || username == "" || len(groups) == 0 {
		return
	}
	for _, g := range groups {
		g = strings.TrimSpace(g)
		if g == "" || (s.syncPrefix != "" && !strings.HasPrefix(g, s.syncPrefix)) {
			continue
		}
		slug := groupSlug(g)
		if _, err := repo.GetTeam(ctx, s.db, slug); err != nil {
			if !s.syncAutoCreate {
				continue
			}
			if _, err := s.Create(ctx, slug, g, "oidc-sync"); err != nil {
				continue
			}
		}
		if s.IsMember(ctx, slug, username) {
			continue
		}
		_ = repo.AddTeamMemberRole(ctx, s.db, slug, username, model.TeamRoleMember, model.TeamMemberSourceOidc) // 普通成员角色（owner 只来自建团者/手工授予）
	}
	// 双向回收（批次二百四十五，prune 显式开启才生效）：oidc 来源且非 owner 角色的
	// 成员关系，凡不在本次 groups 全集即移除——离队即回收。manual 来源（手加/存量行）
	// 恒不回收；owner 行恒不回收（所有权锚点，RemoveMember 双保险）；回收失败静默
	// （同步是有益副作用非闸门，与入队同容错取向）。
	if !s.syncPrune {
		return
	}
	kept := map[string]bool{}
	for _, g := range groups {
		g = strings.TrimSpace(g)
		if g == "" || (s.syncPrefix != "" && !strings.HasPrefix(g, s.syncPrefix)) {
			continue
		}
		kept[groupSlug(g)] = true
	}
	rows, err := repo.ListTeamMembersOfUser(ctx, s.db, username)
	if err != nil {
		return
	}
	for _, m := range rows {
		if m.Source != model.TeamMemberSourceOidc || m.Role == model.TeamRoleOwner || kept[m.TeamSlug] {
			continue
		}
		_ = s.RemoveMember(ctx, m.TeamSlug, username, "oidc-sync")
	}
}

// SyncConfigure 注入同步配置（批次一百一十七；组合根按 conf auth.oidc.team_sync 装配）。
func (s *TeamSvc) SyncConfigure(enabled bool, prefix string, autoCreate bool, prune bool) {
	s.syncEnabled = enabled
	s.syncPrefix = prefix
	s.syncAutoCreate = autoCreate
	s.syncPrune = prune
}

// groupSlug group 名 → 合法 team slug（非法字符折叠连字符、小写化；超长截断；
// 折叠后空=丢弃）。
func groupSlug(group string) string {
	var b strings.Builder
	lastDash := false
	for _, r := range strings.ToLower(group) {
		switch {
		case r >= 'a' && r <= 'z' || r >= '0' && r <= '9':
			b.WriteRune(r)
			lastDash = false
		default:
			if !lastDash && b.Len() > 0 {
				b.WriteRune('-')
				lastDash = true
			}
		}
	}
	out := strings.Trim(b.String(), "-")
	if len(out) > 32 {
		out = out[:32]
	}
	return out
}

// TransferOwnership 所有权转让（批次一百一十九）：admin 或现任团队长发起；新主人须
// 为既有成员（显式先入队——转让是慎重操作，不隐式拉人）。语义：team.created_by 改指
// 新主人（IsOwner 兜底锚点随迁）、owner 角色行重排（新主人行=owner，其余 owner 行
// 降 member）、旧主人若无成员行则补 member 行（保持可见性连续）。不可转让给匿名/
// 不存在账号。
func (s *TeamSvc) TransferOwnership(ctx context.Context, teamSlug, newOwner string, v Viewer) error {
	if _, err := repo.GetTeam(ctx, s.db, teamSlug); err != nil {
		return ekiterrors.NewNotFoundError(fmt.Sprintf("团队不存在: %s", teamSlug))
	}
	// 守卫：admin 恒可；否则须现任团队长（owner 角色行或建团者兜底）。
	if !v.Admin() && !s.IsOwner(ctx, teamSlug, v.Identity) {
		return ekiterrors.NewForbiddenError("仅管理员或现任团队长可转让")
	}
	newOwner = strings.TrimSpace(newOwner)
	if newOwner == "" {
		return ekiterrors.NewBadRequestError("username 必填")
	}
	if _, err := repo.GetUserByUsername(ctx, s.db, newOwner); err != nil {
		return ekiterrors.NewBadRequestError(fmt.Sprintf("账号不存在: %s", newOwner))
	}
	t, _ := repo.GetTeam(ctx, s.db, teamSlug)
	if t.CreatedBy == newOwner {
		return ekiterrors.NewBadRequestError("该成员已是团队长")
	}
	if !s.IsMember(ctx, teamSlug, newOwner) {
		return ekiterrors.NewBadRequestError("新主人须为既有成员（先入队再转让）")
	}
	// owner 角色行重排：旧 owner 行（含建团者的显式行）降 member；新主人行升 owner。
	if owners, err := repo.TeamOwners(ctx, s.db, teamSlug); err == nil {
		for _, o := range owners {
			if o == newOwner {
				continue
			}
			_ = s.db.WithContext(ctx).Model(&model.TeamMember{}).
				Where(&model.TeamMember{TeamSlug: teamSlug, Username: o}).
				Update("role", "member").Error
		}
	}
	if s.IsMember(ctx, teamSlug, newOwner) {
		_ = s.db.WithContext(ctx).Model(&model.TeamMember{}).
			Where(&model.TeamMember{TeamSlug: teamSlug, Username: newOwner}).
			Update("role", "owner").Error
	}
	// 旧主人无成员行则补 member 行（转让后仍可见本队，不静默失联）。
	oldOwner := t.CreatedBy
	if err := repo.UpdateTeamCreatedBy(ctx, s.db, teamSlug, newOwner); err != nil {
		return err
	}
	if oldOwner != "" && !s.IsMember(ctx, teamSlug, oldOwner) {
		_ = repo.AddTeamMemberRole(ctx, s.db, teamSlug, oldOwner, model.TeamRoleMember, model.TeamMemberSourceManual)
	}
	s.audit.Record(audit.AuditEntry{Actor: v.Identity, Role: v.Role, Action: audit.AuditTeamMemberRole,
		ResourceType: "team", ResourceID: teamSlug,
		Detail: map[string]any{"transfer_ownership": true, "from": oldOwner, "to": newOwner}})
	return nil
}
