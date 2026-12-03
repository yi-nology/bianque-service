// Package requirement -- requirement domain service (M1b, spec
// 2026-12-02-loopforge-full-lifecycle section 4.1).
//
// State machine (realigned per LoopForge source cross-read, see
// m0-verdicts section 2 row 8):
//   - status = workflow states only (open/in_progress/done/cancelled/failed);
//   - delivery_state = independent dimension (”/delivered/reopened);
//   - run states (running/awaiting_approval/pending_clarify) are NOT stored:
//     derived from linked sessions in views (LoopForge parity).
//
// Legal manual transitions:
//
//	open         -> in_progress | cancelled | failed
//	in_progress  -> cancelled | failed
//	done         -> in_progress (reopen, delivery_state=reopened) | cancelled
//	failed       -> in_progress | cancelled
//	cancelled    -> (terminal)
//	done is reachable ONLY via Deliver (delivery-confirmation gate).
package requirement

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/oekit/gormx/tenant"
	ekiterrors "github.com/oekit/pkg/errors"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/dialect"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/identity"
)

// Ensurer is the narrow machine-ingestion interface consumed by webhook /
// ticket / IM ingestion services (consumer-side wiring keeps dependency
// direction one-way: ingestion -> requirement, never the reverse).
type Ensurer interface {
	EnsureFromSource(ctx context.Context, in EnsureInput) (id uint64, created bool, err error)
}

// EnsureInput machine ingestion payload (spec section 4.1 source channels).
type EnsureInput struct {
	SourceType string // webhook | ticket | im (manual goes through Create)
	SourceRef  string // event identity (idempotency key)
	Title      string
	Owner      string // optional assignee
	TeamID     string // team scope carried from the source config
	SessionID  string // freshly created session to link (best-effort)
	Creator    string // machine identity (e.g. model.CreatorWebhook + name)
}

// RequirementSvc requirement domain service.
type RequirementSvc struct {
	db        *gorm.DB
	isolation bool
}

// NewRequirementSvc builds the service; isolation mirrors SessionSvc wiring.
func NewRequirementSvc(db *gorm.DB, isolation bool) *RequirementSvc {
	return &RequirementSvc{db: db, isolation: isolation}
}

// scopeCtx admin/governance reads bypass the tenant predicate; others keep
// the scoped context (creator predicate auto-applies on bq_requirement).
func (s *RequirementSvc) scopeCtx(ctx context.Context, v identity.Viewer) context.Context {
	if !s.isolation || v.Admin() {
		return tenant.WithoutScope(ctx)
	}
	return ctx
}

// listScope mirrors SessionSvc.ListSummaries: non-admin isolation viewers get
// creator-or-team filtering applied manually over WithoutScope (OR-shaped
// predicates cannot be expressed by the equal-value tenant callback).
func (s *RequirementSvc) listScope(ctx context.Context, v identity.Viewer) (context.Context, string, []string) {
	if !s.isolation || v.Admin() {
		return tenant.WithoutScope(ctx), "", nil
	}
	owner := v.Identity
	slugs, _ := repo.TeamSlugsOf(ctx, s.db, owner)
	return tenant.WithoutScope(ctx), owner, slugs
}

func reqErrForbidden() error { return ekiterrors.NewForbiddenError("无权操作该需求") }

// Create manual requirement (Web channel). Handler enforces login and
// share-token block; service validates vocabulary and team membership.
//
// tenant:iso 手动行 creator=viewer 本人落档（自有行创建，同行会话语义）；
// 读面走 gormx/tenant 回调自动谓词 + scopeCtx admin 逃生门（本文件 scopeCtx）。
func (s *RequirementSvc) Create(ctx context.Context, title, priority, owner, teamSlug string, v identity.Viewer) (*model.Requirement, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		return nil, ekiterrors.NewBadRequestError("标题不能为空")
	}
	if len([]rune(title)) > 200 {
		title = string([]rune(title)[:200])
	}
	if priority == "" {
		priority = model.ReqPriorityMedium
	}
	if !model.ValidReqPriority(priority) {
		return nil, ekiterrors.NewBadRequestError("优先级词表非法（low|medium|high|urgent）")
	}
	if v.Identity == "" {
		return nil, reqErrForbidden()
	}
	teamID := ""
	if teamSlug != "" {
		slugs, err := repo.TeamSlugsOf(ctx, s.db, v.Identity)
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
			return nil, reqErrForbidden()
		}
		teamID = teamSlug
	}
	row := &model.Requirement{
		Title:      title,
		Priority:   priority,
		Owner:      owner,
		Status:     model.ReqStatusOpen,
		SourceType: model.ReqSourceManual, // 手动通道落档；空串会被部分唯一索引纳入（''+'' 撞键）
		TeamID:     teamID,
		Creator:    v.Identity,
	}
	if err := repo.CreateRequirement(ctx, s.db, row); err != nil {
		return nil, err
	}
	return row, nil
}

// Get detail with linked session IDs.
//
// tenant:iso by-ID 读经 gormx/tenant 回调自动谓词（他人行=404 防枚举，批735 口径）；
// 关联会话 ID 清单为展示派生（WithoutScope，不外泄会话内容）。
func (s *RequirementSvc) Get(ctx context.Context, id uint64, v identity.Viewer) (*model.Requirement, []string, error) {
	row, err := repo.GetRequirement(s.scopeCtx(ctx, v), s.db, id)
	if err != nil {
		return nil, nil, err
	}
	ids, err := repo.LinkedSessionIDs(tenant.WithoutScope(ctx), s.db, fmt.Sprintf("%d", id))
	if err != nil {
		return nil, nil, err
	}
	return row, ids, nil
}

// ListPage keyset list; empty cursor = first page; malformed cursor maps to
// 400 by the handler convention (batch B1 parity).
//
// tenant:iso 列表=listScope 手挂 owner OR-team 过滤（OR 形状等值谓词表达不了，
// ListSummaries 同款豁免）+ WithoutScope 底座；admin=全量。
func (s *RequirementSvc) ListPage(ctx context.Context, v identity.Viewer, cursor string, limit int, status, team, priority string) ([]model.Requirement, string, error) {
	scoped, owner, slugs := s.listScope(ctx, v)
	opts := repo.RequirementListOpts{
		Limit: limit, Owner: owner, TeamSlugs: slugs,
		StatusFilter: status, TeamFilter: team, PriorityFilter: priority,
	}
	if cursor != "" {
		c, err := repo.DecodeRequirementCursor(cursor)
		if err != nil {
			return nil, "", ekiterrors.NewBadRequestError("游标非法")
		}
		opts.Cursor = &c
	}
	items, hasMore, err := repo.ListRequirementsPage(scoped, s.db, opts)
	if err != nil {
		return nil, "", err
	}
	next := ""
	if hasMore && len(items) > 0 {
		last := items[len(items)-1]
		next = repo.EncodeRequirementCursor(repo.RequirementCursor{UpdatedAt: last.UpdatedAt, ID: uint64(last.ID)})
	}
	return items, next, nil
}

// Board status counts for kanban columns.
func (s *RequirementSvc) Board(ctx context.Context, v identity.Viewer) (map[string]int64, error) {
	scoped, owner, slugs := s.listScope(ctx, v)
	return repo.CountRequirementsByStatus(scoped, s.db, owner, slugs)
}

// RunStates derived run-state per requirement (from linked sessions);
// precedence running > awaiting_approval > pending_clarify; empty = idle.
func (s *RequirementSvc) RunStates(ctx context.Context, reqIDs []string) (map[string]string, error) {
	if len(reqIDs) == 0 {
		return map[string]string{}, nil
	}
	rows, err := repo.SessionStatesByRequirement(tenant.WithoutScope(ctx), s.db, reqIDs)
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(rows))
	for _, r := range rows {
		cur := out[r.RequirementID]
		switch {
		case cur == "running":
		case r.Status == "running":
			out[r.RequirementID] = "running"
		case cur == "awaiting_approval":
		case r.Status == "waiting_approval":
			out[r.RequirementID] = "awaiting_approval"
		case cur == "":
			if r.TargetPending {
				out[r.RequirementID] = "pending_clarify"
			}
		}
	}
	return out, nil
}

// UpdateInput partial-update payload (nil pointer = keep field).
type UpdateInput struct {
	Title    *string
	Priority *string
	Owner    *string
	Status   *string
}

// Update manual field updates; status follows the legal-transition table
// (done is deliver-only).
//
// tenant:iso by-ID 读+写全走租户谓词（scopeCtx；admin 逃生门）。
func (s *RequirementSvc) Update(ctx context.Context, id uint64, v identity.Viewer, in UpdateInput) (*model.Requirement, error) {
	row, err := repo.GetRequirement(s.scopeCtx(ctx, v), s.db, id)
	if err != nil {
		return nil, err
	}
	fields := map[string]any{}
	if in.Title != nil {
		t := strings.TrimSpace(*in.Title)
		if t == "" {
			return nil, ekiterrors.NewBadRequestError("标题不能为空")
		}
		if len([]rune(t)) > 200 {
			t = string([]rune(t)[:200])
		}
		fields["title"] = t
	}
	if in.Priority != nil {
		if !model.ValidReqPriority(*in.Priority) {
			return nil, ekiterrors.NewBadRequestError("优先级词表非法（low|medium|high|urgent）")
		}
		fields["priority"] = *in.Priority
	}
	if in.Owner != nil {
		fields["owner"] = strings.TrimSpace(*in.Owner)
	}
	if in.Status != nil && *in.Status != row.Status {
		next := *in.Status
		if !model.ValidReqStatus(next) {
			return nil, ekiterrors.NewBadRequestError("状态词表非法")
		}
		if !legalTransition(row.Status, next) {
			return nil, ekiterrors.NewBizErrorWithStatus(409, 409,
				fmt.Sprintf("状态迁移非法: %s -> %s（done 仅经交付判定；cancelled 终态）", row.Status, next))
		}
		fields["status"] = next
		if next == model.ReqStatusInProgress && row.Status == model.ReqStatusDone {
			fields["delivery_state"] = model.ReqDeliveryReopened
		}
	}
	if len(fields) == 0 {
		return row, nil
	}
	if err := repo.UpdateRequirementFields(s.scopeCtx(ctx, v), s.db, id, fields); err != nil {
		return nil, err
	}
	return repo.GetRequirement(s.scopeCtx(ctx, v), s.db, id)
}

// legalTransition closed-set transition table (see package doc).
func legalTransition(from, to string) bool {
	switch from {
	case model.ReqStatusOpen:
		return to == model.ReqStatusInProgress || to == model.ReqStatusCancelled || to == model.ReqStatusFailed
	case model.ReqStatusInProgress:
		return to == model.ReqStatusCancelled || to == model.ReqStatusFailed
	case model.ReqStatusDone:
		return to == model.ReqStatusInProgress || to == model.ReqStatusCancelled
	case model.ReqStatusFailed:
		return to == model.ReqStatusInProgress || to == model.ReqStatusCancelled
	default: // cancelled is terminal
		return false
	}
}

// Deliver delivery confirmation (report confirmed / ticket write-back done):
// status=done + delivery_state=delivered; idempotent when already delivered.
//
// tenant:iso by-ID 读+写全走租户谓词（scopeCtx；admin 逃生门）。
func (s *RequirementSvc) Deliver(ctx context.Context, id uint64, v identity.Viewer) (*model.Requirement, error) {
	row, err := repo.GetRequirement(s.scopeCtx(ctx, v), s.db, id)
	if err != nil {
		return nil, err
	}
	switch {
	case row.Status == model.ReqStatusDone && row.DeliveryState == model.ReqDeliveryDelivered:
		return row, nil // idempotent
	case row.Status == model.ReqStatusCancelled:
		return nil, ekiterrors.NewBizErrorWithStatus(409, 409, "已取消需求不能交付")
	case row.Status == model.ReqStatusFailed:
		return nil, ekiterrors.NewBizErrorWithStatus(409, 409, "失败关闭需求不能交付")
	}
	fields := map[string]any{"status": model.ReqStatusDone, "delivery_state": model.ReqDeliveryDelivered}
	if err := repo.UpdateRequirementFields(s.scopeCtx(ctx, v), s.db, id, fields); err != nil {
		return nil, err
	}
	return repo.GetRequirement(s.scopeCtx(ctx, v), s.db, id)
}

// LinkSession attach a session (handler pre-guards session visibility via
// sessGuard; service guards requirement visibility). Side effects:
// open -> in_progress; done -> in_progress + reopened (recurrence).
func (s *RequirementSvc) LinkSession(ctx context.Context, id uint64, sessionID string, v identity.Viewer) error {
	row, err := repo.GetRequirement(s.scopeCtx(ctx, v), s.db, id)
	if err != nil {
		return err
	}
	if row.Status == model.ReqStatusCancelled || row.Status == model.ReqStatusFailed {
		return ekiterrors.NewBizErrorWithStatus(409, 409, "已关闭需求不能关联会话（先经状态迁移重开）")
	}
	var sess model.Session
	err = s.db.WithContext(tenant.WithoutScope(ctx)).First(&sess, "session_id = ?", sessionID).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ekiterrors.NewNotFoundError("会话不存在")
	}
	if err != nil {
		return err
	}
	if err := repo.SetSessionRequirement(ctx, s.db, sessionID, fmt.Sprintf("%d", id)); err != nil {
		return err
	}
	fields := map[string]any{}
	switch row.Status {
	case model.ReqStatusOpen:
		fields["status"] = model.ReqStatusInProgress
	case model.ReqStatusDone:
		fields["status"] = model.ReqStatusInProgress
		fields["delivery_state"] = model.ReqDeliveryReopened
	}
	if len(fields) == 0 {
		return nil
	}
	return repo.UpdateRequirementFields(tenant.WithoutScope(ctx), s.db, id, fields)
}

// UnlinkSession clear the link; mismatch semantics:
// already-unlinked = idempotent success; linked to another requirement = 409.
func (s *RequirementSvc) UnlinkSession(ctx context.Context, id uint64, sessionID string, v identity.Viewer) error {
	if _, err := repo.GetRequirement(s.scopeCtx(ctx, v), s.db, id); err != nil {
		return err
	}
	var sess model.Session
	err := s.db.WithContext(tenant.WithoutScope(ctx)).First(&sess, "session_id = ?", sessionID).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ekiterrors.NewNotFoundError("会话不存在")
	}
	if err != nil {
		return err
	}
	mine := fmt.Sprintf("%d", id)
	if sess.RequirementID == "" {
		return nil // idempotent
	}
	if sess.RequirementID != mine {
		return ekiterrors.NewBizErrorWithStatus(409, 409, "会话关联的是另一需求")
	}
	return repo.SetSessionRequirement(ctx, s.db, sessionID, "")
}

// Delete preconditions: any linked session blocks normal delete; force
// unlinks every linked session then deletes the row.
func (s *RequirementSvc) Delete(ctx context.Context, id uint64, v identity.Viewer, force bool) error {
	if _, err := repo.GetRequirement(s.scopeCtx(ctx, v), s.db, id); err != nil {
		return err
	}
	rid := fmt.Sprintf("%d", id)
	n, err := repo.CountLinkedSessions(tenant.WithoutScope(ctx), s.db, rid)
	if err != nil {
		return err
	}
	if n > 0 && !force {
		return ekiterrors.NewBizErrorWithStatus(409, 409,
			fmt.Sprintf("需求仍关联 %d 个会话（force=true 强制删除并解除关联）", n))
	}
	if n > 0 {
		ids, err := repo.LinkedSessionIDs(tenant.WithoutScope(ctx), s.db, rid)
		if err != nil {
			return err
		}
		for _, sid := range ids {
			if err := repo.SetSessionRequirement(tenant.WithoutScope(ctx), s.db, sid, ""); err != nil {
				return err
			}
		}
	}
	return repo.DeleteRequirement(s.scopeCtx(ctx, v), s.db, id)
}

// EnsureFromSource idempotent machine ingestion (webhook/ticket/im). Returns
// (id, created). Unique-index races re-read once (read-wins convergence).
func (s *RequirementSvc) EnsureFromSource(ctx context.Context, in EnsureInput) (uint64, bool, error) {
	if !model.ValidReqSource(in.SourceType) || in.SourceType == model.ReqSourceManual {
		return 0, false, ekiterrors.NewBadRequestError("自动来源词表非法（webhook|ticket|im）")
	}
	if strings.TrimSpace(in.SourceRef) == "" {
		return 0, false, ekiterrors.NewBadRequestError("source_ref 不能为空")
	}
	if row, err := repo.GetRequirementBySource(ctx, s.db, in.SourceType, in.SourceRef); err == nil {
		s.attachSessionBestEffort(ctx, row, in)
		return uint64(row.ID), false, nil
	} else if !errors.Is(err, repo.ErrRequirementNotFound) {
		return 0, false, err
	}
	row := &model.Requirement{
		Title:      truncateTitle(in.Title),
		Priority:   model.ReqPriorityMedium,
		Status:     model.ReqStatusOpen,
		Owner:      in.Owner,
		TeamID:     in.TeamID,
		SourceType: in.SourceType,
		SourceRef:  in.SourceRef,
		Creator:    in.Creator,
	}
	if err := repo.CreateRequirement(ctx, s.db, row); err != nil {
		if dialect.IsUniqueViolation(err) {
			got, gerr := repo.GetRequirementBySource(ctx, s.db, in.SourceType, in.SourceRef)
			if gerr != nil {
				return 0, false, gerr
			}
			s.attachSessionBestEffort(ctx, got, in)
			return uint64(got.ID), false, nil
		}
		return 0, false, err
	}
	s.attachSessionBestEffort(ctx, row, in)
	if in.SessionID != "" {
		fields := map[string]any{"status": model.ReqStatusInProgress}
		_ = repo.UpdateRequirementFields(tenant.WithoutScope(ctx), s.db, uint64(row.ID), fields)
	}
	return uint64(row.ID), true, nil
}

// attachSessionBestEffort link the freshly created session; failure logged
// (ingest must not break on requirement bookkeeping).
func (s *RequirementSvc) attachSessionBestEffort(ctx context.Context, row *model.Requirement, in EnsureInput) {
	if in.SessionID == "" {
		return
	}
	if err := repo.SetSessionRequirement(tenant.WithoutScope(ctx), s.db, in.SessionID, fmt.Sprintf("%d", row.ID)); err != nil {
		fmt.Printf("[requirement] session %s link requirement %d failed: %v\n", in.SessionID, row.ID, err)
	}
}

func truncateTitle(t string) string {
	t = strings.TrimSpace(t)
	if t == "" {
		return "未命名需求"
	}
	if len([]rune(t)) > 200 {
		return string([]rune(t)[:200])
	}
	return t
}
