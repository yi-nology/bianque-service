// ticket_source_svc.go — 工单双向取单服务（批次一百零二，G8 闭环）：
// 定时搜索 Jira 新工单 → 建诊断会话（治理链机器路径）→ 结论评论回写工单。
// PollSources 由组合根后台 ticker 驱动；逐源串行；链路行唯一索引去重；
// 单测可注入 SearchIssues 与等终态缝（mock 调度夹具无法上探 service 层）。
package ticket

import (
	"context"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"

	ekiterrors "github.com/oekit/pkg/errors"

	"git.enjoye.top/enjoydream/bianque/internal/credentials"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/credential"
	"git.enjoye.top/enjoydream/bianque/internal/service/identity"
	"git.enjoye.top/enjoydream/bianque/internal/service/requirement"
	"git.enjoye.top/enjoydream/bianque/internal/service/session"
)

// TicketSourceSvc 工单取单源服务（CRUD + 轮询闭环）。
type TicketSourceSvc struct {
	db       *gorm.DB
	sessions *session.SessionSvc
	creds    *credentials.Store
	tickets  *TicketSvc        // jira 原语（搜索/回写）
	teams    *identity.TeamSvc // 团队域（批次一百零四入口平面团队化；可 nil=退化 global 语义）
	// requirements 需求自动建档钩子（M1b 来源三通道；nil=关闭，行为与接线前逐字一致）。
	requirements requirement.Ensurer
	// searchIssues 等终态缝（SetSearchFn 注入；nil=生产走 tickets.SearchJiraIssues）。
	searchFn func(ctx context.Context, tgt TicketTarget, jql string, max int) ([]JiraIssue, error)
	// postComment 回写缝（SetPostFn 注入；nil=生产走 tickets.PostComment）。
	postFn func(ctx context.Context, tgt TicketTarget, p TicketPayload) (string, error)
}

// SetRequirements 注入需求自动建档钩子（M1b 来源三通道；nil=关闭）。
func (s *TicketSourceSvc) SetRequirements(r requirement.Ensurer) { s.requirements = r }

// SetTeams 注入团队域（批次一百零四；组合根装配）。
func (s *TicketSourceSvc) SetTeams(t *identity.TeamSvc) { s.teams = t }

func NewTicketSourceSvc(db *gorm.DB, sessions *session.SessionSvc, creds *credentials.Store) *TicketSourceSvc {
	return &TicketSourceSvc{db: db, sessions: sessions, creds: creds}
}

// SetTickets 注入 jira 原语面（组合根装配；同时默认回写缝）。
func (s *TicketSourceSvc) SetTickets(t *TicketSvc) {
	s.tickets = t
	s.postFn = t.PostComment
}

// SetPostFn 注入回写函数缝（单测替换；netguard 回环拒语义不变，测试用缝而非放开守卫）。
func (s *TicketSourceSvc) SetPostFn(fn func(ctx context.Context, tgt TicketTarget, p TicketPayload) (string, error)) {
	s.postFn = fn
}

// SetSearchFn 注入搜索函数缝（单测替换；生产由 SetTickets 装配后走 tickets）。
func (s *TicketSourceSvc) SetSearchFn(fn func(ctx context.Context, tgt TicketTarget, jql string, max int) ([]JiraIssue, error)) {
	s.searchFn = fn
}

// TicketSourceInput 创建/更新入参。
type TicketSourceInput struct {
	Slug            string
	CredentialRef   string
	JQL             string
	Entry           string
	Project         string // 自动开单项目键（可选；取单会话不消费，创建工单面用）
	PollIntervalSec int
	Enabled         *bool
	// TeamID 团队作用域（批次一百零四）：空=全局（仅 admin）；非空=本队源，取单
	// 产出会话随入口落团。
	TeamID string
}

// Validate 结构校验（slug/轮询间隔界限）。
func (in *TicketSourceInput) Validate() error {
	in.Slug = strings.TrimSpace(in.Slug)
	if len(in.Slug) < 2 || len(in.Slug) > 64 {
		return ekiterrors.NewBadRequestError("slug 长度须 2-64")
	}
	if in.PollIntervalSec < 0 {
		return ekiterrors.NewBadRequestError("poll_interval_sec 不能为负")
	}
	return nil
}

// validateJiraCredRef 凭证深校验（IM 通道同款前移纪律——建源时就明说，别等取单才炸）：
// 存在 + type=jira + enabled；非 admin 加作用域约束（只可引可见凭证，批次一百零四）。
func (s *TicketSourceSvc) validateJiraCredRef(ctx context.Context, ref string, v identity.Viewer, mine map[string]bool) error {
	if s.creds == nil {
		return nil
	}
	row, err := s.creds.Get(ctx, ref)
	if err != nil {
		return ekiterrors.NewBadRequestError(fmt.Sprintf("凭证实例 %q 不存在（「凭证」页维护）", ref))
	}
	if !v.Admin() && !credential.CredentialVisibleTo(row, v, mine) {
		return ekiterrors.NewForbiddenError(fmt.Sprintf("凭证实例 %q 不在可见范围内（作用域 %s）", ref, row.Scope))
	}
	if row.Type != "jira" {
		return ekiterrors.NewBadRequestError(fmt.Sprintf("凭证实例 %q 类型为 %s，需 type=jira", ref, row.Type))
	}
	if !row.Enabled {
		return ekiterrors.NewBadRequestError(fmt.Sprintf("凭证实例 %q 已停用，请先在「凭证」页启用", ref))
	}
	return nil
}

// Create 建源（批次一百零四接 Viewer：admin 任意含全局；成员须挂本队且凭证可见）。
func (s *TicketSourceSvc) Create(ctx context.Context, in TicketSourceInput, v identity.Viewer) (*model.TicketSource, error) {
	mine := identity.MineTeamsOf(ctx, s.teams, v)
	if !identity.EntryTeamWriteAllowed(v, in.TeamID, mine) {
		return nil, ekiterrors.NewForbiddenError("全局取单源仅管理员可建；团队源须挂本队")
	}
	if err := identity.EntryTeamClaimable(ctx, s.db, s.teams, v, "", in.TeamID, mine); err != nil {
		return nil, err
	}
	if err := in.Validate(); err != nil {
		return nil, err
	}
	if err := s.validateJiraCredRef(ctx, in.CredentialRef, v, mine); err != nil {
		return nil, err
	}
	if dup, _ := repo.GetTicketSource(ctx, s.db, in.Slug); dup != nil {
		return nil, ekiterrors.NewConflictError(fmt.Sprintf("取单源已存在: %s", in.Slug))
	}
	row := &model.TicketSource{Slug: in.Slug, CredentialRef: in.CredentialRef,
		JQL: in.JQL, Entry: orDefault(in.Entry, "query"), Project: in.Project,
		PollIntervalSec: orDefaultInt(in.PollIntervalSec, 300),
		Enabled:         in.Enabled == nil || *in.Enabled,
		TeamID:          in.TeamID,
		CreatedBy:       v.Identity, CreatedAt: time.Now(), UpdatedAt: time.Now()}
	if err := repo.CreateTicketSource(ctx, s.db, row); err != nil {
		if identity.IsDuplicateErr(err) {
			return nil, ekiterrors.NewConflictError(fmt.Sprintf("取单源已存在: %s", in.Slug))
		}
		return nil, err
	}
	return row, nil
}

// List 名册（批次一百零四接 Viewer 过滤：admin 全量；成员=全局+本队）。
func (s *TicketSourceSvc) List(ctx context.Context, v identity.Viewer) ([]model.TicketSource, error) {
	rows, err := repo.ListTicketSources(ctx, s.db)
	if err != nil {
		return nil, err
	}
	if v.Admin() {
		return rows, nil
	}
	mine := identity.MineTeamsOf(ctx, s.teams, v)
	return identity.TeamRowsVisible(rows, mine, func(r model.TicketSource) string { return r.TeamID }), nil
}

// Update 更新可变字段（slug/创建者不可改；同 UpdateEnabled 复用 Save；非 admin 仅
// 本队源，批次一百零四）。
func (s *TicketSourceSvc) Update(ctx context.Context, slug string, in TicketSourceInput, v identity.Viewer) (*model.TicketSource, error) {
	mine := identity.MineTeamsOf(ctx, s.teams, v)
	row, err := repo.GetTicketSource(ctx, s.db, slug)
	if err != nil {
		return nil, ekiterrors.NewNotFoundError(fmt.Sprintf("取单源不存在: %s", slug))
	}
	if !identity.EntryTeamWriteAllowed(v, row.TeamID, mine) {
		return nil, ekiterrors.NewForbiddenError("仅管理员或本队成员可改该取单源")
	}
	if err := identity.EntryTeamClaimable(ctx, s.db, s.teams, v, row.TeamID, in.TeamID, mine); err != nil {
		return nil, err
	}
	if err := in.Validate(); err != nil {
		return nil, err
	}
	if err := s.validateJiraCredRef(ctx, in.CredentialRef, v, mine); err != nil {
		return nil, err
	}
	row.CredentialRef = in.CredentialRef
	row.JQL = in.JQL
	row.Entry = orDefault(in.Entry, "query")
	row.Project = in.Project
	row.PollIntervalSec = orDefaultInt(in.PollIntervalSec, 300)
	row.TeamID = in.TeamID
	if in.Enabled != nil {
		row.Enabled = *in.Enabled
	}
	row.UpdatedAt = time.Now()
	if err := repo.SaveTicketSource(ctx, s.db, row); err != nil {
		return nil, err
	}
	return row, nil
}

// UpdateEnabled 启停（非 admin 仅本队源，批次一百零四）。
func (s *TicketSourceSvc) UpdateEnabled(ctx context.Context, slug string, enabled bool, v identity.Viewer) error {
	mine := identity.MineTeamsOf(ctx, s.teams, v)
	row, err := repo.GetTicketSource(ctx, s.db, slug)
	if err != nil {
		return ekiterrors.NewNotFoundError(fmt.Sprintf("取单源不存在: %s", slug))
	}
	if !identity.EntryTeamWriteAllowed(v, row.TeamID, mine) {
		return ekiterrors.NewForbiddenError("仅管理员或本队成员可启停该取单源")
	}
	row.Enabled = enabled
	row.UpdatedAt = time.Now()
	return repo.SaveTicketSource(ctx, s.db, row)
}

// Delete 删源（链路行保留留痕；非 admin 仅本队源，批次一百零四）。
func (s *TicketSourceSvc) Delete(ctx context.Context, slug string, v identity.Viewer) (bool, error) {
	mine := identity.MineTeamsOf(ctx, s.teams, v)
	row, err := repo.GetTicketSource(ctx, s.db, slug)
	if err != nil {
		return false, ekiterrors.NewNotFoundError(fmt.Sprintf("取单源不存在: %s", slug))
	}
	if !identity.EntryTeamWriteAllowed(v, row.TeamID, mine) {
		return false, ekiterrors.NewForbiddenError("仅管理员或本队成员可删该取单源")
	}
	return repo.DeleteTicketSource(ctx, s.db, slug)
}

// PollSources 单轮：扫全部启用源，逐源取单+回写扫尾（后台 ticker 驱动）。
func (s *TicketSourceSvc) PollSources(ctx context.Context) error {
	rows, err := repo.EnabledTicketSources(ctx, s.db)
	if err != nil {
		return err
	}
	for i := range rows {
		_ = s.pollSource(ctx, &rows[i]) // 单源失败不阻塞其他源（有损原则）
	}
	return nil
}

// pollSource 单源取单闭环：①搜索新工单（created >= 水位）→ 建会话+链路行 running；
// ②扫尾在途链路：会话终态 → 结论评论回写 Jira → commented。任何一步失败即返回
// （下轮重试；唯一索引+created 水位保证不重不漏）。
func (s *TicketSourceSvc) pollSource(ctx context.Context, src *model.TicketSource) error {
	if s.searchFn == nil && s.tickets == nil {
		return nil
	}
	cutoff := time.Now().Add(-time.Duration(src.PollIntervalSec) * time.Second)
	if src.LastPollAt != nil {
		cutoff = *src.LastPollAt
	}
	tgt, err := s.jiraTarget(ctx, src)
	if err != nil {
		return err
	}
	// 水位过滤：created >= 上次轮询（首跑=仅记水位不回放历史，防工单风暴）
	jql := src.JQL
	if jql == "" {
		jql = fmt.Sprintf("created >= %q", cutoff.Format("2006/01/02 15:04"))
	} else {
		jql = fmt.Sprintf("(%s) AND created >= %q", jql, cutoff.Format("2006/01/02 15:04"))
	}
	issues, err := s.searchFn(ctx, *tgt, jql, 20)
	if err != nil {
		return err
	}
	for _, iss := range issues {
		exists, _ := repo.TicketLinkExists(ctx, s.db, src.Slug, iss.Key)
		if exists {
			continue // 已建过链路（去重锚）
		}
		input := fmt.Sprintf("工单 %s：%s\n%s", iss.Key, iss.Summary, iss.Status)
		sess, err := s.sessions.Create(ctx, orDefault(src.Entry, "query"), input,
			"", "", "", "", "", model.CreatorTicket+src.Slug, identity.Viewer{})
		if err != nil {
			_ = repo.CreateTicketLink(ctx, s.db, &model.TicketLink{SourceSlug: src.Slug,
				IssueKey: iss.Key, Status: "failed",
				Error: err.Error()[:minInt(len(err.Error()), 255)], CreatedAt: time.Now(), UpdatedAt: time.Now()})
			continue
		}
		// 产出会话随入口落团（批次一百零四）：源行挂了团队即 stamp——best-effort，
		// 链路已建，stamp 失败不影响取单闭环。
		if src.TeamID != "" {
			if terr := repo.SetSessionTeamID(ctx, s.db, sess.SessionID, src.TeamID); terr != nil {
				fmt.Printf("[ticket] 取单会话 %s 落团队 %s 失败: %v\n", sess.SessionID, src.TeamID, terr)
			}
		}
		// 需求自动建档（M1b 来源三通道）：source_ref=工单事件身份（源+工单键，天然幂等——
		// TicketLinkExists 去重锚已挡重投）；best-effort 不炸取单闭环。
		if s.requirements != nil {
			if _, _, err := s.requirements.EnsureFromSource(ctx, requirement.EnsureInput{
				SourceType: model.ReqSourceTicket,
				SourceRef:  fmt.Sprintf("ticket:%s:%s", src.Slug, iss.Key),
				Title:      fmt.Sprintf("工单 %s：%s", iss.Key, iss.Summary),
				TeamID:     src.TeamID,
				SessionID:  sess.SessionID,
				Creator:    model.CreatorTicket + src.Slug,
			}); err != nil {
				fmt.Printf("[ticket] 需求自动建档失败（issue=%s）: %v\n", iss.Key, err)
			}
		}
		_ = repo.CreateTicketLink(ctx, s.db, &model.TicketLink{SourceSlug: src.Slug,
			IssueKey: iss.Key, SessionID: sess.SessionID, Status: "running",
			CreatedAt: time.Now(), UpdatedAt: time.Now()})
	}
	// ② 在途链路扫尾：会话终态 → 结论评论回写 Jira → commented
	links, err := repo.RunningTicketLinks(ctx, s.db, src.Slug)
	if err != nil {
		return err
	}
	for _, l := range links {
		sess, err := repo.GetSession(ctx, s.db, l.SessionID)
		if err != nil {
			continue
		}
		switch {
		case model.IsSessionTerminal(sess.Status):
			tgt, terr := s.jiraTarget(ctx, src)
			if terr != nil {
				_ = repo.SetTicketLinkStatus(ctx, s.db, l.ID, "failed", terr.Error())
				continue
			}
			if _, err := s.postFn(ctx, *tgt, TicketPayload{SessionID: sess.SessionID,
				Status: sess.Status, Title: sess.Title, Summary: sess.FinalReport}); err != nil {
				_ = repo.SetTicketLinkStatus(ctx, s.db, l.ID, "failed", err.Error())
				continue
			}
			_ = repo.SetTicketLinkStatus(ctx, s.db, l.ID, "commented", "")
		}
	}
	now := time.Now()
	return repo.TouchTicketSourcePoll(ctx, s.db, src.Slug, now)
}

// jiraTarget 源行 → 回写/搜索目标（凭证解密：base_url/username/api_token）。
func (s *TicketSourceSvc) jiraTarget(ctx context.Context, src *model.TicketSource) (*TicketTarget, error) {
	if s.creds == nil {
		return nil, ekiterrors.NewBadRequestError("凭证平面未装配")
	}
	cred, err := s.creds.Get(ctx, src.CredentialRef)
	if err != nil {
		return nil, err
	}
	fields, err := s.creds.DecryptFields(ctx, cred)
	if err != nil {
		return nil, err
	}
	return &TicketTarget{Adapter: TicketJira, BaseURL: fields["base_url"],
		Cred: fields["username"] + ":" + fields["api_token"]}, nil
}

func orDefault(v, def string) string {
	if strings.TrimSpace(v) == "" {
		return def
	}
	return v
}

func orDefaultInt(v, def int) int {
	if v == 0 {
		return def
	}
	return v
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
