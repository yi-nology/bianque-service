// requirement_trigger.go — 需求自动派发触发（LoopForge 定时任务「LOOP 触发」对齐）。
//
// 配置按作用域一份（team_id ”=全局 admin 管理；非空=团队）；按 cron 扫描选定状态、
// 尚无关联会话（没跑过 LOOP）的需求，用需求绑定模板优先、配置默认模板兜底，派发一次
// chain 会话并回链（复用 Dispatch 治理链，不绕过任何闸）。
//
// 执行身份：以最后保存人（UpdatedBy）的完全权限身份执行（LoopForge 同款：AI 任务以
// 最后保存人的 Key/身份跑）。调度锚点 NextRunAt 在 upsert 时由 cron 计算；多副本
// 到点扫描通过 repo.ClaimDueRequirementTrigger 条件更新认领唯一 winner；进程内用
// triggerMu 串行化手动/到点扫描。
package requirement

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	ekiterrors "github.com/oekit/pkg/errors"
	"github.com/oekit/pkg/timex/cron"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/identity"
)

const (
	triggerDefaultMaxDispatch = 10
	triggerMaxDispatchLimit   = 10
	// triggerCandidateLimit 单次扫描候选需求上限（按最久未更新优先取）。
	triggerCandidateLimit = 500
)

// RequirementTriggerInput upsert 入参（服务层归一/校验）。
type RequirementTriggerInput struct {
	TeamID      string // ''=全局；非空=团队 slug
	Enabled     bool
	CronExpr    string
	Statuses    []string
	ChainSlug   string
	MaxDispatch int
}

// RequirementTriggerDispatchItem 一次扫描中成功派发的需求条目。
type RequirementTriggerDispatchItem struct {
	RequirementID uint64
	Title         string
	ChainSlug     string
	SessionID     string
}

// RequirementTriggerRunResult 一次触发扫描结果（手动「立即扫描」/到点共用）。
type RequirementTriggerRunResult struct {
	Trigger    model.RequirementTrigger
	Scanned    int
	Dispatched int
	Skipped    int
	Status     string // success|failed|partial
	Error      string
	Items      []RequirementTriggerDispatchItem
}

// TriggerStatuses 解析状态 CSV（handler/服务共用）。
func TriggerStatuses(csv string) []string {
	out := make([]string, 0, 2)
	for _, part := range strings.Split(csv, ",") {
		if st := strings.TrimSpace(part); st != "" {
			out = append(out, st)
		}
	}
	return out
}

func normalizeTriggerStatuses(in []string) ([]string, error) {
	seen := map[string]bool{}
	for _, raw := range in {
		st := strings.TrimSpace(raw)
		if st == "" {
			continue
		}
		if !model.ValidTriggerStatus(st) {
			return nil, ekiterrors.NewBadRequestError(fmt.Sprintf("不支持的状态 %q（可选：open|in_progress）", st))
		}
		seen[st] = true
	}
	// 缺省只扫待处理；固定 open → in_progress 顺序（落库 CSV 稳定，避免 diff 噪声）。
	out := make([]string, 0, 2)
	for _, st := range []string{model.ReqStatusOpen, model.ReqStatusInProgress} {
		if seen[st] {
			out = append(out, st)
		}
	}
	if len(out) == 0 {
		out = append(out, model.ReqStatusOpen)
	}
	return out, nil
}

// validateTriggerCron 表达式合法性：5 字段或 @ 简语/@every；且存在未来触发点
// （同自动化 cron 口径，防「2 月 30 日」类恒不存在的表达式静默休眠）。
func validateTriggerCron(expr string) error {
	if expr == "" {
		return ekiterrors.NewBadRequestError("cron_expr 必填（5 字段：分 时 日 月 周，或 @daily/@every 等简语）")
	}
	fields := strings.Fields(expr)
	if !strings.HasPrefix(expr, "@") && len(fields) != 5 {
		return ekiterrors.NewBadRequestError(fmt.Sprintf("cron 须为 5 字段（分 时 日 月 周）或 @daily/@every 等简语，收到 %d 字段", len(fields)))
	}
	sch, err := cron.Parse(expr)
	if err != nil {
		return ekiterrors.NewBadRequestError("cron 表达式非法: " + err.Error())
	}
	if sch.Next(time.Now()).IsZero() {
		return ekiterrors.NewBadRequestError(fmt.Sprintf("cron 表达式 %q 无未来触发点，请修正后重试", expr))
	}
	return nil
}

// nextTriggerRun 从 from 起算下一触发点（错拍不补跑：锚点已过时从 now 重算）。
func nextTriggerRun(expr string, from time.Time) (time.Time, error) {
	sch, err := cron.Parse(expr)
	if err != nil {
		return time.Time{}, ekiterrors.NewBadRequestError("cron 表达式非法: " + err.Error())
	}
	next := sch.Next(from)
	if next.IsZero() {
		return time.Time{}, ekiterrors.NewBadRequestError(fmt.Sprintf("cron 表达式 %q 无未来触发点", expr))
	}
	return next, nil
}

func (s *RequirementSvc) triggerNow() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// requireTriggerManage 触发配置管理权限：全局仅 admin；团队=admin 或本队成员。
func (s *RequirementSvc) requireTriggerManage(ctx context.Context, row *model.RequirementTrigger, v identity.Viewer) error {
	if v.Admin() {
		return nil
	}
	if row.TeamID == "" {
		return ekiterrors.NewForbiddenError("全局触发配置仅管理员可操作")
	}
	slugs, err := repo.TeamSlugsUnion(ctx, s.db, v.Identity)
	if err != nil {
		return err
	}
	if !slices.Contains(slugs, row.TeamID) {
		return ekiterrors.NewForbiddenError("仅本队成员可操作该团队触发配置")
	}
	return nil
}

// ListTriggers 列出当前身份可见的触发配置：admin=全部；非 admin=全局（只读可见）+
// 本队团队配置。
// tenant:iso admin=全量；非 admin 经 TeamSlugsUnion 手挂「全局 OR 本队团队」过滤
// （OR 形状等值谓词表达不了；与 MemberOrGlobal 形状等价的手写面）。
func (s *RequirementSvc) ListTriggers(ctx context.Context, v identity.Viewer) ([]model.RequirementTrigger, error) {
	rows, err := repo.ListRequirementTriggers(ctx, s.db)
	if err != nil {
		return nil, err
	}
	if v.Admin() {
		return rows, nil
	}
	slugs, err := repo.TeamSlugsUnion(ctx, s.db, v.Identity)
	if err != nil {
		return nil, err
	}
	out := make([]model.RequirementTrigger, 0, len(rows))
	for i := range rows {
		if rows[i].TeamID == "" || slices.Contains(slugs, rows[i].TeamID) {
			out = append(out, rows[i])
		}
	}
	return out, nil
}

// UpsertTrigger 新建/更新一个作用域的触发配置（team_id 为键；全局 admin-only，
// 团队=本队成员或 admin）。保存即重算 NextRunAt（改排期重置锚点，错拍不补跑）。
// tenant:iso 作用域守卫前置：全局仅 admin；团队经 TeamSlugsUnion 校验本队成员
// （admin 全量）——写面在读/改前完成归属判定，底层 WithoutScope 为受控底座。
func (s *RequirementSvc) UpsertTrigger(ctx context.Context, in RequirementTriggerInput, v identity.Viewer) (*model.RequirementTrigger, error) {
	if v.Identity == "" {
		return nil, reqErrForbidden()
	}
	teamID := strings.TrimSpace(in.TeamID)
	if teamID == "" {
		if !v.Admin() {
			return nil, ekiterrors.NewForbiddenError("全局触发配置仅管理员可管理")
		}
	} else {
		if !v.Admin() {
			slugs, err := repo.TeamSlugsUnion(ctx, s.db, v.Identity)
			if err != nil {
				return nil, err
			}
			if !slices.Contains(slugs, teamID) {
				return nil, ekiterrors.NewForbiddenError("仅本队成员可管理该团队触发配置")
			}
		}
		if _, err := repo.GetTeam(ctx, s.db, teamID); err != nil {
			if errors.Is(err, repo.ErrTeamNotFound) {
				return nil, ekiterrors.NewNotFoundError("团队不存在: " + teamID)
			}
			return nil, err
		}
	}
	cronExpr := strings.TrimSpace(in.CronExpr)
	if err := validateTriggerCron(cronExpr); err != nil {
		return nil, err
	}
	now := s.triggerNow()
	next, err := nextTriggerRun(cronExpr, now)
	if err != nil {
		return nil, err
	}
	statuses, err := normalizeTriggerStatuses(in.Statuses)
	if err != nil {
		return nil, err
	}
	maxD := in.MaxDispatch
	if maxD == 0 {
		maxD = triggerDefaultMaxDispatch
	}
	if maxD < 1 || maxD > triggerMaxDispatchLimit {
		return nil, ekiterrors.NewBadRequestError("单次最多派发需求数须在 1..10")
	}
	chainSlug := strings.TrimSpace(in.ChainSlug)
	if chainSlug != "" {
		if err := s.checkChainVisible(ctx, chainSlug, v); err != nil {
			return nil, err
		}
	}

	existing, err := repo.GetRequirementTriggerByTeam(ctx, s.db, teamID)
	if err != nil {
		return nil, err
	}
	fields := map[string]any{
		"enabled":      in.Enabled,
		"cron_expr":    cronExpr,
		"statuses":     strings.Join(statuses, ","),
		"chain_slug":   chainSlug,
		"max_dispatch": maxD,
		"next_run_at":  next,
		"updated_by":   v.Identity,
	}
	if existing == nil {
		row := &model.RequirementTrigger{
			TeamID:      teamID,
			Enabled:     in.Enabled,
			CronExpr:    cronExpr,
			Statuses:    strings.Join(statuses, ","),
			ChainSlug:   chainSlug,
			MaxDispatch: maxD,
			NextRunAt:   &next,
			UpdatedBy:   v.Identity,
		}
		if err := repo.CreateRequirementTrigger(ctx, s.db, row); err != nil {
			return nil, err
		}
		return row, nil
	}
	if _, err := repo.UpdateRequirementTriggerFields(ctx, s.db, existing.ID, fields); err != nil {
		return nil, err
	}
	return repo.GetRequirementTrigger(ctx, s.db, existing.ID)
}

// DeleteTrigger 删除触发配置（作用域权限同 Upsert）。
func (s *RequirementSvc) DeleteTrigger(ctx context.Context, id uint64, v identity.Viewer) error {
	row, err := repo.GetRequirementTrigger(ctx, s.db, id)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ekiterrors.NewNotFoundError("触发配置不存在")
	}
	if err != nil {
		return err
	}
	if err := s.requireTriggerManage(ctx, row, v); err != nil {
		return err
	}
	ok, err := repo.DeleteRequirementTrigger(ctx, s.db, id)
	if err != nil {
		return err
	}
	if !ok {
		return ekiterrors.NewNotFoundError("触发配置不存在")
	}
	return nil
}

// RunTriggerNow 手动立即扫描一次（不改 NextRunAt 排期锚点，不动启用开关）。
func (s *RequirementSvc) RunTriggerNow(ctx context.Context, id uint64, v identity.Viewer) (RequirementTriggerRunResult, error) {
	row, err := repo.GetRequirementTrigger(ctx, s.db, id)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return RequirementTriggerRunResult{}, ekiterrors.NewNotFoundError("触发配置不存在")
	}
	if err != nil {
		return RequirementTriggerRunResult{}, err
	}
	if err := s.requireTriggerManage(ctx, row, v); err != nil {
		return RequirementTriggerRunResult{}, err
	}
	return s.runTriggerScan(ctx, row, s.triggerNow()), nil
}

// RunTriggersDue 到点扫描（后台周期调用）：只取 enabled 且锚点到期的配置；
// 以 next_run_at 条件更新认领（多副本唯一 winner），认领后扫描并写回上次结果。
func (s *RequirementSvc) RunTriggersDue(ctx context.Context) error {
	now := s.triggerNow()
	rows, err := repo.ListDueRequirementTriggers(ctx, s.db, now)
	if err != nil {
		return err
	}
	var firstErr error
	for i := range rows {
		row := &rows[i]
		next, nerr := nextTriggerRun(row.CronExpr, now)
		if nerr != nil {
			// 坏表达式不应反复刷拍：停用并留痕，等人工修复。
			msg := truncateRunes(nerr.Error(), 480)
			_, _ = repo.UpdateRequirementTriggerFields(ctx, s.db, row.ID, map[string]any{
				"enabled": false, "last_run_at": now, "last_status": "failed", "last_error": msg,
			})
			if firstErr == nil {
				firstErr = nerr
			}
			continue
		}
		claimed, cerr := repo.ClaimDueRequirementTrigger(ctx, s.db, row.ID, now, next)
		if cerr != nil {
			if firstErr == nil {
				firstErr = cerr
			}
			continue
		}
		if !claimed {
			continue // 已被其它副本认领 / 期间被改期或停用
		}
		fresh, ferr := repo.GetRequirementTrigger(ctx, s.db, row.ID)
		if ferr != nil || fresh == nil {
			continue
		}
		s.runTriggerScan(ctx, fresh, now) // 结果写回 last_*；next_run_at 由认领时已推进
	}
	return firstErr
}

// runTriggerScan 执行一个配置的扫描+派发（手动/到点同源）。进程内串行防同进程
// 并发双派（跨副本到点由 CAS 认领、手动由操作人触发不构成自动双发）。
func (s *RequirementSvc) runTriggerScan(ctx context.Context, row *model.RequirementTrigger, now time.Time) RequirementTriggerRunResult {
	s.triggerMu.Lock()
	defer s.triggerMu.Unlock()

	res := RequirementTriggerRunResult{Trigger: *row, Status: "success"}
	statuses := TriggerStatuses(row.Statuses)
	if len(statuses) == 0 {
		statuses = []string{model.ReqStatusOpen}
	}
	cands, err := repo.ListRequirementTriggerCandidates(ctx, s.db, row.TeamID, statuses, row.ChainSlug, triggerCandidateLimit)
	if err != nil {
		res.Status = "failed"
		res.Error = "扫描候选需求失败: " + err.Error()
		s.saveTriggerRunResult(ctx, row.ID, now, &res)
		return res
	}
	res.Scanned = len(cands)
	res.Skipped = res.Scanned

	ids := make([]string, 0, len(cands))
	for i := range cands {
		ids = append(ids, fmt.Sprintf("%d", cands[i].ID))
	}
	linked, lerr := repo.LinkedSessionIDsByRequirement(ctx, s.db, ids)
	if lerr != nil {
		res.Status = "failed"
		res.Error = "查询关联会话失败: " + lerr.Error()
		s.saveTriggerRunResult(ctx, row.ID, now, &res)
		return res
	}

	maxD := row.MaxDispatch
	if maxD <= 0 {
		maxD = triggerDefaultMaxDispatch
	}
	// 以最后保存人身份执行（LoopForge 同款：无保存人时回落 system）。
	executor := identity.Viewer{Identity: strings.TrimSpace(row.UpdatedBy), Role: "admin"}
	if executor.Identity == "" {
		executor.Identity = "system"
	}
	var errs []string
	for i := range cands {
		r := &cands[i]
		if len(linked[fmt.Sprintf("%d", r.ID)]) > 0 {
			continue // 已经有会话=跑过 LOOP，不重复派发
		}
		slug := strings.TrimSpace(r.ChainSlug)
		if slug == "" {
			slug = strings.TrimSpace(row.ChainSlug)
		}
		if slug == "" {
			continue // 无模板可派（候选查询在默认模板空时已过滤，此处防御）
		}
		if len(res.Items) >= maxD {
			break
		}
		sessID, _, derr := s.Dispatch(ctx, uint64(r.ID), slug, "", "", executor)
		if derr != nil {
			errs = append(errs, fmt.Sprintf("#%d %s: %v", r.ID, r.Title, derr))
			continue
		}
		res.Items = append(res.Items, RequirementTriggerDispatchItem{
			RequirementID: uint64(r.ID), Title: r.Title, ChainSlug: slug, SessionID: sessID,
		})
	}
	res.Dispatched = len(res.Items)
	res.Skipped = res.Scanned - res.Dispatched
	if len(errs) > 0 {
		res.Error = strings.Join(errs, "；")
		if res.Dispatched > 0 {
			res.Status = "partial"
		} else {
			res.Status = "failed"
		}
	}
	s.saveTriggerRunResult(ctx, row.ID, now, &res)
	return res
}

// saveTriggerRunResult 写回本次扫描结果（LastRunAt/Status/Error/Scanned/Dispatched）。
// 注意：不写 NextRunAt（到点扫描在认领时已推进；手动扫描不动排期锚点）。
func (s *RequirementSvc) saveTriggerRunResult(ctx context.Context, id uint64, now time.Time, res *RequirementTriggerRunResult) {
	fields := map[string]any{
		"last_run_at":     now,
		"last_status":     res.Status,
		"last_error":      truncateRunes(res.Error, 480),
		"last_scanned":    res.Scanned,
		"last_dispatched": res.Dispatched,
	}
	if _, err := repo.UpdateRequirementTriggerFields(ctx, s.db, id, fields); err != nil {
		return
	}
	if fresh, err := repo.GetRequirementTrigger(ctx, s.db, id); err == nil && fresh != nil {
		res.Trigger = *fresh
	}
}
