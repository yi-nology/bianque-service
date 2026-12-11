// repo_requirement.go -- requirement domain storage layer (M1b, spec 2026-12-02-loopforge-full-lifecycle section 4.1).
//
// Isolation: this table has a creator column, so the gormx/tenant callback
// automatically scopes every Query/Update/Delete (mechanism in tenant_scope.go).
// Admin/machine orchestration uses tenant.WithoutScope escape hatch at each call
// site with a reason comment. by-ID reads are scoped too (anti-enumeration 404).
//
// Pagination mirrors batch B1: keyset cursor (updated_at, id) + limit+1 probe;
// OR-expanded predicates are dialect-safe (SQLite tests, PG production).
package repo

import (
	"context"
	"encoding/base64"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/oekit/gormx"
	ekiterrors "github.com/oekit/pkg/errors"

	"github.com/oekit/gormx/tenant"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// ErrRequirementNotFound requirement missing or not visible to caller.
var ErrRequirementNotFound = errors.New("requirement not found")

// CreateRequirement inserts a requirement row; creator/team_id set by service layer.
func CreateRequirement(ctx context.Context, db *gorm.DB, m *model.Requirement) error {
	return db.WithContext(ctx).Create(m).Error
}

// GetRequirement fetch by PK; tenant predicate applies automatically.
func GetRequirement(ctx context.Context, db *gorm.DB, id uint64) (*model.Requirement, error) {
	var m model.Requirement
	err := db.WithContext(ctx).First(&m, id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrRequirementNotFound
	}
	if err != nil {
		return nil, err
	}
	return &m, nil
}

// GetRequirementBySource idempotent lookup by (source_type, source_ref).
// WithoutScope escape hatch (machine orchestration): auto-created rows carry
// machine creators, and repeated delivery of the same event must hit the same
// row regardless of identity bucket. Concurrency double-insert races fall
// through to the 0007 partial unique index; service retries the read on conflict.
func GetRequirementBySource(ctx context.Context, db *gorm.DB, sourceType, sourceRef string) (*model.Requirement, error) {
	var m model.Requirement
	err := db.WithContext(tenant.WithoutScope(ctx)).First(&m,
		"source_type = ? AND source_ref = ?", sourceType, sourceRef).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrRequirementNotFound
	}
	if err != nil {
		return nil, err
	}
	return &m, nil
}

// RequirementCursor keyset cursor (updated_at, id) -- same shape as session
// cursor; separate type so future divergence stays local.
type RequirementCursor struct {
	UpdatedAt time.Time
	ID        uint64
}

// EncodeRequirementCursor base64url(rfc3339nano|id). The timestamp keeps the
// timezone of the DB-read value verbatim (no .UTC() coercion): SQLite stores
// RFC3339 text with the write-time offset, and cursor equality is a bind-value
// string/instant comparison -- coercing zones would break equality on SQLite
// (PG timestamptz is instant-equality and unaffected).
func EncodeRequirementCursor(c RequirementCursor) string {
	raw := c.UpdatedAt.Format(time.RFC3339Nano) + "|" + strconv.FormatUint(c.ID, 10)
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

// DecodeRequirementCursor parse; malformed input errors (caller maps to 400).
func DecodeRequirementCursor(s string) (RequirementCursor, error) {
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return RequirementCursor{}, ekiterrors.Wrap(err, "cursor not valid base64url")
	}
	parts := strings.SplitN(string(raw), "|", 2)
	if len(parts) != 2 {
		return RequirementCursor{}, errors.New("cursor payload missing rfc3339nano|id separator")
	}
	ts, err := time.Parse(time.RFC3339Nano, parts[0])
	if err != nil {
		return RequirementCursor{}, ekiterrors.Wrap(err, "cursor timestamp unparseable")
	}
	id, err := strconv.ParseUint(parts[1], 10, 64)
	if err != nil {
		return RequirementCursor{}, ekiterrors.Wrap(err, "cursor id segment not numeric")
	}
	return RequirementCursor{UpdatedAt: ts, ID: id}, nil
}

// RequirementListOpts keyset list query options. Cursor nil = first page;
// Owner/TeamSlugs = isolation scope (creator=owner OR team_id IN teams);
// StatusFilter/TeamFilter/PriorityFilter are same-level AND slices; keyset
// pages over the filtered set.
type RequirementListOpts struct {
	Cursor         *RequirementCursor
	Limit          int
	Owner          string
	TeamSlugs      []string
	StatusFilter   string
	TeamFilter     string
	PriorityFilter string
	// Q 标题模糊搜索（服务端过滤，与游标同口径）。
	Q string
	// Assignee 责任人精确筛选；Unassigned=true 只看未指派（owner=''，优先于 Assignee）。
	Assignee   string
	Unassigned bool
}

// ListRequirementsPage keyset-paged requirement list. Returns items (<= limit)
// and hasMore; next cursor encoded from the last item by the service layer.
func ListRequirementsPage(ctx context.Context, db *gorm.DB, opts RequirementListOpts) ([]model.Requirement, bool, error) {
	var out []model.Requirement
	q := db.WithContext(ctx).Model(&model.Requirement{})
	if opts.Cursor != nil {
		q = q.Where("(updated_at < ?) OR (updated_at = ? AND id < ?)",
			opts.Cursor.UpdatedAt, opts.Cursor.UpdatedAt, opts.Cursor.ID)
	}
	if opts.Owner != "" {
		if len(opts.TeamSlugs) > 0 {
			q = q.Where("creator = ? OR team_id IN ?", opts.Owner, opts.TeamSlugs)
		} else {
			q = q.Where("creator = ?", opts.Owner)
		}
	}
	if opts.StatusFilter != "" {
		q = q.Where("status = ?", opts.StatusFilter)
	}
	if opts.TeamFilter != "" {
		q = q.Where("team_id = ?", opts.TeamFilter)
	}
	if opts.PriorityFilter != "" {
		q = q.Where("priority = ?", opts.PriorityFilter)
	}
	if opts.Q != "" {
		// LIKE 通配符转义单源 = gormx.LikeContains（同 chainRunQuery，q=% 不放大）。
		like := strings.ToLower(gormx.LikeContains(strings.TrimSpace(opts.Q)))
		q = q.Where(`LOWER(title) LIKE ? ESCAPE '\'`, like)
	}
	if opts.Unassigned {
		q = q.Where("owner = ''")
	} else if opts.Assignee != "" {
		q = q.Where("owner = ?", opts.Assignee)
	}
	if err := q.Order("updated_at DESC, id DESC").Limit(opts.Limit + 1).Find(&out).Error; err != nil {
		return nil, false, err
	}
	hasMore := len(out) > opts.Limit
	if hasMore {
		out = out[:opts.Limit]
	}
	return out, hasMore, nil
}

// CountRequirementsByStatus board aggregation: status -> row count.
func CountRequirementsByStatus(ctx context.Context, db *gorm.DB, owner string, teamSlugs []string) (map[string]int64, error) {
	type row struct {
		Status string
		Cnt    int64
	}
	var rows []row
	q := db.WithContext(ctx).Model(&model.Requirement{}).Select("status, COUNT(*) AS cnt")
	if owner != "" {
		if len(teamSlugs) > 0 {
			q = q.Where("creator = ? OR team_id IN ?", owner, teamSlugs)
		} else {
			q = q.Where("creator = ?", owner)
		}
	}
	if err := q.Group("status").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make(map[string]int64, len(rows))
	for _, r := range rows {
		out[r.Status] = r.Cnt
	}
	return out, nil
}

// LinkedSessionIDs session IDs linked to a requirement (ascending id order).
func LinkedSessionIDs(ctx context.Context, db *gorm.DB, requirementID string) ([]string, error) {
	var ids []string
	err := db.WithContext(tenant.WithoutScope(ctx)).
		Raw(`SELECT session_id FROM bq_session WHERE requirement_id = ? ORDER BY id DESC`, requirementID).
		Scan(&ids).Error
	return ids, err
}

// LinkedSessionIDsByRequirement 批量映射 requirement_id -> session_id（同需求内 id 降序）。
// 列表/看板行内「关联会话」入口的数据源：一次查询覆盖整页，避免 N+1。
// WithoutScope 同 LinkedSessionIDs（可见性门已在需求层把过；只暴露会话 ID 不暴露内容）。
func LinkedSessionIDsByRequirement(ctx context.Context, db *gorm.DB, reqIDs []string) (map[string][]string, error) {
	out := make(map[string][]string, len(reqIDs))
	if len(reqIDs) == 0 {
		return out, nil
	}
	var rows []struct {
		RequirementID string
		SessionID     string
	}
	err := db.WithContext(tenant.WithoutScope(ctx)).
		Raw(`SELECT requirement_id, session_id FROM bq_session `+
			`WHERE requirement_id IN ? ORDER BY id DESC`, reqIDs).
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		out[r.RequirementID] = append(out[r.RequirementID], r.SessionID)
	}
	return out, nil
}

// CountLinkedSessions count of sessions linked to a requirement.
func CountLinkedSessions(ctx context.Context, db *gorm.DB, requirementID string) (int64, error) {
	var n int64
	err := db.WithContext(tenant.WithoutScope(ctx)).
		Raw(`SELECT COUNT(*) FROM bq_session WHERE requirement_id = ?`, requirementID).
		Scan(&n).Error
	return n, err
}

// SetSessionRequirement link/unlink a session to a requirement (requirement_id
// column write). WithoutScope (machine orchestration): the link decision is
// guarded at the service layer (canView-equivalent session check + requirement
// ownership), the repo write targets an explicit session row.
func SetSessionRequirement(ctx context.Context, db *gorm.DB, sessionID, requirementID string) error {
	return db.WithContext(tenant.WithoutScope(ctx)).
		Model(&model.Session{}).
		Where("session_id = ?", sessionID).
		Update("requirement_id", requirementID).Error
}

// UpdateRequirementFields partial update by column map (service layer owns
// transition validation). Tenant predicate applies.
func UpdateRequirementFields(ctx context.Context, db *gorm.DB, id uint64, fields map[string]any) error {
	res := db.WithContext(ctx).Model(&model.Requirement{}).Where("id = ?", id).Updates(fields)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrRequirementNotFound
	}
	// GORM Updates with a map does not bump updated_at automatically; keep the
	// list cursor stable by touching it explicitly on every successful update.
	return db.WithContext(ctx).Model(&model.Requirement{}).Where("id = ?", id).
		Update("updated_at", time.Now()).Error
}

// DeleteRequirement delete a requirement row (tenant predicate applies).
func DeleteRequirement(ctx context.Context, db *gorm.DB, id uint64) error {
	res := db.WithContext(ctx).Where("id = ?", id).Delete(&model.Requirement{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrRequirementNotFound
	}
	return nil
}

// ReqSessionState one linked-session state row for run-state derivation.
type ReqSessionState struct {
	RequirementID string
	SessionID     string
	Status        string
	TargetPending bool
}

// SessionStatesByRequirement linked-session states for the given requirement
// IDs. WithoutScope escape hatch (display derivation, not data exposure): only
// status badges of team-shared requirements are derived here, never session
// content; the requirement visibility gate has already run.
func SessionStatesByRequirement(ctx context.Context, db *gorm.DB, reqIDs []string) ([]ReqSessionState, error) {
	var out []ReqSessionState
	err := db.WithContext(tenant.WithoutScope(ctx)).
		Raw(`SELECT requirement_id, session_id, status, target_pending `+
			`FROM bq_session WHERE requirement_id IN ? ORDER BY id DESC`, reqIDs).
		Scan(&out).Error
	return out, err
}

// ListRequirementsSince 窗口内创建的需求（交付分析用；owner/team 作用域与列表同口径）。
// cap 防大窗口全表：超过 cap 只取最近 cap 条（调用方明示窗口口径）。
func ListRequirementsSince(ctx context.Context, db *gorm.DB, since time.Time, owner string, teamSlugs []string, cap int) ([]model.Requirement, error) {
	cap = clampLimitFallback(cap, 2000, 5000)
	q := db.WithContext(ctx).Model(&model.Requirement{}).Where("created_at >= ?", since)
	if owner != "" {
		if len(teamSlugs) > 0 {
			q = q.Where("creator = ? OR team_id IN ?", owner, teamSlugs)
		} else {
			q = q.Where("creator = ?", owner)
		}
	}
	var out []model.Requirement
	err := q.Order("created_at DESC, id DESC").Limit(cap).Find(&out).Error
	return out, err
}
