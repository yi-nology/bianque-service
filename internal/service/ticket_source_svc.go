// ticket_source_svc.go — 工单双向取单服务（批次一百零二，G8 闭环）：
// 定时搜索 Jira 新工单 → 建诊断会话（治理链机器路径）→ 结论评论回写工单。
// PollSources 由组合根后台 ticker 驱动；逐源串行；链路行唯一索引去重；
// 单测可注入 SearchIssues 与等终态缝（mock 调度夹具无法上探 service 层）。
package service

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"

	ekiterrors "git.enjoye.top/enjoydream/ekit/pkg/errors"

	"git.enjoye.top/enjoydream/bianque/internal/credentials"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// TicketSourceSvc 工单取单源服务（CRUD + 轮询闭环）。
type TicketSourceSvc struct {
	db       *gorm.DB
	sessions *SessionSvc
	creds    *credentials.Store
	tickets  *TicketSvc // jira 原语（搜索/回写）
	mu       sync.Mutex // 轮询单飞
	// searchIssues 等终态缝（SetSearchFn 注入；nil=生产走 tickets.SearchJiraIssues）。
	searchFn func(ctx context.Context, tgt TicketTarget, jql string, max int) ([]JiraIssue, error)
	// postComment 回写缝（SetPostFn 注入；nil=生产走 tickets.PostComment）。
	postFn func(ctx context.Context, tgt TicketTarget, p TicketPayload) (string, error)
}

func NewTicketSourceSvc(db *gorm.DB, sessions *SessionSvc, creds *credentials.Store) *TicketSourceSvc {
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
// 存在 + type=jira + enabled。
func (s *TicketSourceSvc) validateJiraCredRef(ctx context.Context, ref string) error {
	if s.creds == nil {
		return nil
	}
	row, err := s.creds.Get(ctx, ref)
	if err != nil {
		return ekiterrors.NewBadRequestError(fmt.Sprintf("凭证实例 %q 不存在（「凭证」页维护）", ref))
	}
	if row.Type != "jira" {
		return ekiterrors.NewBadRequestError(fmt.Sprintf("凭证实例 %q 类型为 %s，需 type=jira", ref, row.Type))
	}
	if !row.Enabled {
		return ekiterrors.NewBadRequestError(fmt.Sprintf("凭证实例 %q 已停用，请先在「凭证」页启用", ref))
	}
	return nil
}

// Create 建源（admin；slug 唯一；凭证深校验）。
func (s *TicketSourceSvc) Create(ctx context.Context, in TicketSourceInput, creator string) (*model.TicketSource, error) {
	if err := in.Validate(); err != nil {
		return nil, err
	}
	if err := s.validateJiraCredRef(ctx, in.CredentialRef); err != nil {
		return nil, err
	}
	if dup, _ := repo.GetTicketSource(ctx, s.db, in.Slug); dup != nil {
		return nil, ekiterrors.NewConflictError(fmt.Sprintf("取单源已存在: %s", in.Slug))
	}
	row := &model.TicketSource{Slug: in.Slug, CredentialRef: in.CredentialRef,
		JQL: in.JQL, Entry: orDefault(in.Entry, "query"), Project: in.Project,
		PollIntervalSec: orDefaultInt(in.PollIntervalSec, 300),
		Enabled:         in.Enabled == nil || *in.Enabled,
		CreatedBy:       creator, CreatedAt: time.Now(), UpdatedAt: time.Now()}
	if err := repo.CreateTicketSource(ctx, s.db, row); err != nil {
		if isDuplicateErr(err) {
			return nil, ekiterrors.NewConflictError(fmt.Sprintf("取单源已存在: %s", in.Slug))
		}
		return nil, err
	}
	return row, nil
}

// List 名册。
func (s *TicketSourceSvc) List(ctx context.Context) ([]model.TicketSource, error) {
	return repo.ListTicketSources(ctx, s.db)
}

// Update 更新可变字段（slug/创建者不可改；同 UpdateEnabled 复用 Save）。
func (s *TicketSourceSvc) Update(ctx context.Context, slug string, in TicketSourceInput) (*model.TicketSource, error) {
	if err := in.Validate(); err != nil {
		return nil, err
	}
	if err := s.validateJiraCredRef(ctx, in.CredentialRef); err != nil {
		return nil, err
	}
	row, err := repo.GetTicketSource(ctx, s.db, slug)
	if err != nil {
		return nil, ekiterrors.NewNotFoundError(fmt.Sprintf("取单源不存在: %s", slug))
	}
	row.CredentialRef = in.CredentialRef
	row.JQL = in.JQL
	row.Entry = orDefault(in.Entry, "query")
	row.Project = in.Project
	row.PollIntervalSec = orDefaultInt(in.PollIntervalSec, 300)
	if in.Enabled != nil {
		row.Enabled = *in.Enabled
	}
	row.UpdatedAt = time.Now()
	if err := repo.SaveTicketSource(ctx, s.db, row); err != nil {
		return nil, err
	}
	return row, nil
}

// UpdateEnabled 启停（admin）。
func (s *TicketSourceSvc) UpdateEnabled(ctx context.Context, slug string, enabled bool) error {
	row, err := repo.GetTicketSource(ctx, s.db, slug)
	if err != nil {
		return ekiterrors.NewNotFoundError(fmt.Sprintf("取单源不存在: %s", slug))
	}
	row.Enabled = enabled
	row.UpdatedAt = time.Now()
	return repo.SaveTicketSource(ctx, s.db, row)
}

// Delete 删源（admin；链路行保留留痕）。
func (s *TicketSourceSvc) Delete(ctx context.Context, slug string) (bool, error) {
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
			"", "", "", "", model.CreatorTicket+src.Slug, Viewer{})
		if err != nil {
			_ = repo.CreateTicketLink(ctx, s.db, &model.TicketLink{SourceSlug: src.Slug,
				IssueKey: iss.Key, Status: "failed",
				Error: err.Error()[:minInt(len(err.Error()), 255)], CreatedAt: time.Now(), UpdatedAt: time.Now()})
			continue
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
		switch sess.Status {
		case model.SessionSucceeded, model.SessionFailed, model.SessionCancelled, model.SessionTimedOut:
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
