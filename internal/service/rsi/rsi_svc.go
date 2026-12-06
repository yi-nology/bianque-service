// RSI 改进任务服务（M5-C1，spec §7.3）：创建/列表/推进状态机/发布/回滚。
//
// 治理面：本批全部方法 admin-only；状态迁移闭集在 model.RSITransitionOK。
// 必填闸（推进时补齐）：
//   - → verifying 必须已有修改稿（draft_ref）
//   - → trial     必须有回放验证 run（verify_eval_run_id，复用 evals 面）
//   - → published 必须有发布版本 + 线上内容哈希（live_hash，drift 判定锚）
//   - → rolled_back 必须有原因
package rsi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"

	ekiterrors "github.com/oekit/pkg/errors"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/identity"
)

// Svc RSI 改进任务服务。
type Svc struct{ db *gorm.DB }

// NewSvc 构造。
func NewSvc(db *gorm.DB) *Svc { return &Svc{db: db} }

// CreateInput 创建输入。
type CreateInput struct {
	Title      string
	Problem    string
	TargetKind string
	TargetRef  string
	TrialScope string
}

// AdvanceOptions 推进时可同笔写入的字段（按目标态必填校验）。
type AdvanceOptions struct {
	DraftRef         string // → verifying
	VerifyEvalRunID  string // → trial
	TrialScope       string // → trial（可选覆盖试用范围）
	PublishedVersion string // → published
	LiveHash         string // → published
	RollbackReason   string // → rolled_back
}

func forbidden() error { return ekiterrors.NewForbiddenError("仅管理员可管理 RSI 改进任务") }

// Create 新建改进任务（state=proposed）。
func (s *Svc) Create(ctx context.Context, v identity.Viewer, in CreateInput) (*model.RSITask, error) {
	if !v.Admin() {
		return nil, forbidden()
	}
	title := strings.TrimSpace(in.Title)
	if title == "" {
		return nil, ekiterrors.NewBadRequestError("标题不能为空")
	}
	if len([]rune(title)) > 200 {
		return nil, ekiterrors.NewBadRequestError("标题过长（≤200 字符）")
	}
	kind := strings.TrimSpace(in.TargetKind)
	if !model.ValidRSITargetKind(kind) {
		return nil, ekiterrors.NewBadRequestError("目标类型词表非法（expert|skill|chain）")
	}
	ref := strings.TrimSpace(in.TargetRef)
	if ref == "" {
		return nil, ekiterrors.NewBadRequestError("目标资产不能为空")
	}
	row := &model.RSITask{
		Title: title, Problem: strings.TrimSpace(in.Problem),
		TargetKind: kind, TargetRef: ref,
		State: model.RSIStateProposed, TrialScope: strings.TrimSpace(in.TrialScope),
		CreatedBy: v.Identity,
	}
	if err := repo.CreateRSITask(ctx, s.db, row); err != nil {
		return nil, err
	}
	return row, nil
}

// List 最近任务（admin）。
func (s *Svc) List(ctx context.Context, v identity.Viewer, limit int) ([]model.RSITask, error) {
	if !v.Admin() {
		return nil, forbidden()
	}
	return repo.ListRSITasks(ctx, s.db, limit)
}

// Get 单任务（admin）。
func (s *Svc) Get(ctx context.Context, v identity.Viewer, id uint64) (*model.RSITask, error) {
	if !v.Admin() {
		return nil, forbidden()
	}
	return repo.GetRSITask(ctx, s.db, id)
}

// VersionState 版本核对三态（#21）：当前目标内容 vs 发布时 live_hash。
//
//	match   当前内容哈希 == 发布时哈希
//	drifted 当前内容已变（有人绕过 RSI 直接改了资产）
//	unknown 非链目标 / 未发布 / 目标已不存在（不冒充「一致」）
//
// 当前仅链目标可核对（模板表有稳定 spec）；expert/skill 资产无版本哈希面 ⇒ unknown。
func (s *Svc) VersionState(ctx context.Context, row *model.RSITask) string {
	if row == nil || row.LiveHash == "" || row.TargetKind != model.RSITargetChain {
		return "unknown"
	}
	tpl, err := repo.GetChainTemplateBySlug(ctx, s.db, row.TargetRef)
	if err != nil || tpl == nil {
		return "unknown"
	}
	sum := sha256.Sum256([]byte(tpl.Spec))
	if hex.EncodeToString(sum[:]) == row.LiveHash {
		return "match"
	}
	return "drifted"
}

// Transitions 任务状态迁移历史（#8 审计时间线；admin）。
func (s *Svc) Transitions(ctx context.Context, v identity.Viewer, id uint64, limit int) ([]model.RSITransition, error) {
	if !v.Admin() {
		return nil, forbidden()
	}
	if _, err := repo.GetRSITask(ctx, s.db, id); err != nil {
		return nil, err
	}
	return repo.ListRSITransitions(ctx, s.db, id, limit)
}

// Advance 推进到目标态（CAS 于当前读到的 state；并发被推进 ⇒ 409）。
// 同事务落一条迁移留痕（#8 审计时间线）。
func (s *Svc) Advance(ctx context.Context, v identity.Viewer, id uint64, to string, opts AdvanceOptions) (*model.RSITask, error) {
	if !v.Admin() {
		return nil, forbidden()
	}
	row, err := repo.GetRSITask(ctx, s.db, id)
	if err != nil {
		return nil, err
	}
	if !model.RSITransitionOK(row.State, to) {
		return nil, ekiterrors.NewBizErrorWithStatus(409, 409,
			"状态迁移非法: "+row.State+" -> "+to)
	}
	fields := map[string]any{}
	note := ""
	switch to {
	case model.RSIStateVerifying:
		draft := strings.TrimSpace(opts.DraftRef)
		if draft == "" {
			draft = row.DraftRef
		}
		if draft == "" {
			return nil, ekiterrors.NewBadRequestError("进入验证前必须有修改稿（draft_ref）")
		}
		fields["draft_ref"] = draft
		note = "草稿：" + draft
	case model.RSIStateTrial:
		run := strings.TrimSpace(opts.VerifyEvalRunID)
		if run == "" {
			run = row.VerifyEvalRunID
		}
		if run == "" {
			return nil, ekiterrors.NewBadRequestError("进入试用前必须有回放验证运行（verify_eval_run_id）")
		}
		fields["verify_eval_run_id"] = run
		note = "回放验证运行：" + run
		if sc := strings.TrimSpace(opts.TrialScope); sc != "" {
			fields["trial_scope"] = sc
			note += " · 范围：" + sc
		}
	case model.RSIStatePublished:
		ver := strings.TrimSpace(opts.PublishedVersion)
		hash := strings.TrimSpace(opts.LiveHash)
		if ver == "" || hash == "" {
			return nil, ekiterrors.NewBadRequestError("发布必须提供发布版本与线上内容哈希")
		}
		fields["published_version"] = ver
		fields["live_hash"] = hash
		note = "版本：" + ver + " · hash：" + hash
	case model.RSIStateRolledBack:
		reason := strings.TrimSpace(opts.RollbackReason)
		if reason == "" {
			return nil, ekiterrors.NewBadRequestError("回滚必须填写原因")
		}
		fields["rollback_reason"] = reason
		note = "回滚原因：" + reason
	}
	tr := &model.RSITransition{Actor: v.Identity, Note: note}
	ok, err := repo.AdvanceRSITaskWithHistory(ctx, s.db, id, row.State, to, fields, tr)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ekiterrors.NewConflictError("任务状态已变化，请刷新后重试")
	}
	return repo.GetRSITask(ctx, s.db, id)
}
