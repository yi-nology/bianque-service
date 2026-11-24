// CronPort adapter（批609）：把 engine/tools 的 CronPort 窄接口接到 AutomationSvc——
// 身份反解（会话 creator→Viewer）、防递归（automation 执行轮拒 mutation）、PauseSelf
// 目标反解全在此。组合根（run.go）注入 adapter，engine 不依赖 service（依赖方向红线）。
//
// 防递归语义（ZCode CronCreate 递归创建约束的扁鹊等价形态）：ZCode 在 provider 层隐藏
// + handler 硬校验双防线；扁鹊授予面是静态的（agent.yaml allow 名单，运行时不重排），
// 等价防线落在 adapter——creator=automation:<id> 前缀的会话（定时任务执行轮）拒
// Create/Update/Delete（观察文本说明原因），PauseSelf 恰相反只在该类会话可用。
// 业务失败一律返回 error（由 tools 层 toolFailJSON 包成 JSON 观察回喂 LLM，不冒泡）。
package automation

import (
	"context"
	"fmt"
	"strings"
	"time"

	ekiterrors "github.com/oekit/pkg/errors"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/engine/tools"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/identity"
)

// CronPortAdapter 实现 tools.CronPort（组合根注入 runner 内置工具注册表）。
type CronPortAdapter struct {
	svc *AutomationSvc
}

// NewCronPortAdapter 构造（svc 必须非 nil）。
func NewCronPortAdapter(svc *AutomationSvc) *CronPortAdapter { return &CronPortAdapter{svc: svc} }

// resolveSession 取会话行（不存在=明确拒绝）。
func (a *CronPortAdapter) resolveSession(ctx context.Context, sessionID string) (*model.Session, error) {
	sess, err := repo.GetSession(ctx, a.svc.db, sessionID)
	if err != nil || sess == nil {
		return nil, ekiterrors.NewBadRequestError("无法归属会话（会话不存在或无权限）")
	}
	return sess, nil
}

// assertNotAutomationTurn 防递归：automation 执行轮拒 mutation。返回反解的 automationID（若非）。
func (a *CronPortAdapter) assertNotAutomationTurn(sess *model.Session) error {
	if strings.HasPrefix(sess.Creator, model.CreatorAutomation) {
		return ekiterrors.NewForbiddenError(
			"本会话由定时任务执行轮派生，不可在此创建/修改/删除定时任务（防递归）——请到控制台「工作流·定时任务」页管理")
	}
	return nil
}

// viewerOf 会话 creator（用户身份）→ Viewer（Identity+Role——团队闸/管理面按 Role 裁）。
// 角色反查自 bq_user（会话不存角色；同 run.go 会话团队反查模式,engine 不感知身份域）。
// 机器/空 creator 拒。
func viewerOf(ctx context.Context, db *gorm.DB, sess *model.Session) (identity.Viewer, error) {
	c := sess.Creator
	for _, prefix := range []string{
		model.CreatorAutomation, model.CreatorAlerts, model.CreatorIM,
		model.CreatorWebhook, model.CreatorMcp, model.CreatorTicket, model.CreatorEval,
		model.CreatorOpenAI, model.CreatorExtAPI,
	} {
		if strings.HasPrefix(c, prefix) {
			return identity.Viewer{}, ekiterrors.NewForbiddenError("本会话身份不可管理定时任务（机器身份），请用真实用户会话操作")
		}
	}
	if c == "" {
		return identity.Viewer{}, ekiterrors.NewForbiddenError("本会话无归属身份，不可管理定时任务")
	}
	v := identity.Viewer{Identity: c}
	if u, err := repo.GetUserByUsername(ctx, db, c); err == nil && u != nil {
		v.Role = u.Role
	}
	return v, nil
}

// Create 建规则（创建即激活）。TeamID 随会话落（同 fireSession 团队延伸语义）。
func (a *CronPortAdapter) Create(ctx context.Context, sessionID string, spec tools.CronCreateSpec) (tools.CronCreated, error) {
	sess, err := a.resolveSession(ctx, sessionID)
	if err != nil {
		return tools.CronCreated{}, err
	}
	if err := a.assertNotAutomationTurn(sess); err != nil {
		return tools.CronCreated{}, err
	}
	v, err := viewerOf(ctx, a.svc.db, sess)
	if err != nil {
		return tools.CronCreated{}, err
	}
	triggerType := spec.TriggerType
	if triggerType == "" {
		triggerType = "cron"
	}
	in := &model.Automation{
		Title:         spec.Title,
		TriggerType:   triggerType,
		CronExpr:      spec.CronExpr,
		Input:         spec.Input,
		Host:          spec.Host,
		OverlapPolicy: spec.Overlap,
		MaxRuns:       spec.MaxRuns,
		TeamID:        sess.TeamID,
	}
	if triggerType == "run_at" && spec.RunAt != "" {
		t, perr := time.Parse(time.RFC3339, spec.RunAt)
		if perr != nil {
			return tools.CronCreated{}, ekiterrors.NewBadRequestError("run_at 须为 RFC3339: " + perr.Error())
		}
		in.RunAt = &t
	}
	created, err := a.svc.Create(ctx, in, v)
	if err != nil {
		return tools.CronCreated{}, err
	}
	out := tools.CronCreated{AutomationID: created.ID, Title: created.Title, Status: created.Status}
	if created.NextRunAt != nil {
		out.NextRunAt = created.NextRunAt.Format(time.RFC3339)
	}
	out.Message = fmt.Sprintf("已创建并激活「%s」", created.Title)
	return out, nil
}

// List 本会话归属范围内可见规则（svc.List 按 Viewer 团队过滤）。
//
// automation 执行轮（creator=automation:<id>）**只读面保留**（spec §5）：机器身份过不了
// 用户身份闸，但它应当能看到**自己所属任务**的状态（跑了几次/还在不在）——返回本任务
// 自身摘要，而不是 403（实弹：批613 深度测试中 LLM 在到点会话调 cron_list 被机器身份
// 403 拒，与「CronList 只读、automation 轮保留」的设计冲突）。
func (a *CronPortAdapter) List(ctx context.Context, sessionID string) ([]tools.CronSummary, error) {
	sess, err := a.resolveSession(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if strings.HasPrefix(sess.Creator, model.CreatorAutomation) {
		id := strings.TrimPrefix(sess.Creator, model.CreatorAutomation)
		r, gerr := repo.GetAutomation(ctx, a.svc.db, id)
		if gerr != nil || r == nil {
			return nil, ekiterrors.NewBadRequestError("本任务已删除，无列表可查")
		}
		s := tools.CronSummary{
			AutomationID: r.ID, Title: r.Title, Status: r.Status,
			TriggerType: r.TriggerType, CronExpr: r.CronExpr, RunCount: r.RunCount,
			ConsecutiveFailures: r.ConsecutiveFailures,
		}
		if r.NextRunAt != nil {
			s.NextRunAt = r.NextRunAt.Format(time.RFC3339)
		}
		return []tools.CronSummary{s}, nil
	}
	v, err := viewerOf(ctx, a.svc.db, sess)
	if err != nil {
		return nil, err
	}
	rows, err := a.svc.List(ctx, v)
	if err != nil {
		return nil, err
	}
	out := make([]tools.CronSummary, 0, len(rows))
	for i := range rows {
		r := &rows[i]
		s := tools.CronSummary{
			AutomationID: r.ID, Title: r.Title, Status: r.Status,
			TriggerType: r.TriggerType, CronExpr: r.CronExpr, RunCount: r.RunCount,
			ConsecutiveFailures: r.ConsecutiveFailures,
		}
		if r.NextRunAt != nil {
			s.NextRunAt = r.NextRunAt.Format(time.RFC3339)
		}
		out = append(out, s)
	}
	return out, nil
}

// Update 部分更新（svc.Update 空=不改语义）。
func (a *CronPortAdapter) Update(ctx context.Context, sessionID string, spec tools.CronUpdateSpec) error {
	sess, err := a.resolveSession(ctx, sessionID)
	if err != nil {
		return err
	}
	if err := a.assertNotAutomationTurn(sess); err != nil {
		return err
	}
	v, err := viewerOf(ctx, a.svc.db, sess)
	if err != nil {
		return err
	}
	in := &model.Automation{
		Title:    spec.Title,
		CronExpr: spec.CronExpr,
		Input:    spec.Input,
		MaxRuns:  spec.MaxRuns,
	}
	_, err = a.svc.Update(ctx, spec.AutomationID, in, v)
	return err
}

// Delete 删规则（svc.Delete 带团队闸）。
func (a *CronPortAdapter) Delete(ctx context.Context, sessionID, automationID string) error {
	sess, err := a.resolveSession(ctx, sessionID)
	if err != nil {
		return err
	}
	if err := a.assertNotAutomationTurn(sess); err != nil {
		return err
	}
	v, err := viewerOf(ctx, a.svc.db, sess)
	if err != nil {
		return err
	}
	return a.svc.Delete(ctx, automationID, v)
}

// PauseSelf 停 ctx 会话所属的定时任务：creator=automation:<id> 反解 id，置 paused。
// 仅 automation 派生会话可调——普通会话返回不可用原因（ZCode CronPauseSelf 同款语义）。
func (a *CronPortAdapter) PauseSelf(ctx context.Context, sessionID string) error {
	sess, err := a.resolveSession(ctx, sessionID)
	if err != nil {
		return err
	}
	if !strings.HasPrefix(sess.Creator, model.CreatorAutomation) {
		return ekiterrors.NewBadRequestError("本会话不是定时任务派生（creator 非 automation: 前缀），无任务可停")
	}
	automationID := strings.TrimPrefix(sess.Creator, model.CreatorAutomation)
	if automationID == "" {
		return ekiterrors.NewBadRequestError("本会话 creator 缺 automation ID，无法定位任务")
	}
	// 停自己派生的规则天然合理——但执行轮是机器身份过不了团队闸。用规则的归属人
	// （CreatedBy）身份过闸：creator 是规则自己派生的，等价于规则主人授权停自己。
	rule, gerr := repo.GetAutomation(ctx, a.svc.db, automationID)
	if gerr != nil || rule == nil {
		return ekiterrors.NewBadRequestError("无法定位本任务（可能已被删除）")
	}
	v := identity.Viewer{Identity: rule.CreatedBy}
	if u, uerr := repo.GetUserByUsername(ctx, a.svc.db, rule.CreatedBy); uerr == nil && u != nil {
		v.Role = u.Role
	}
	_, err = a.svc.SetEnabled(ctx, automationID, false, v)
	return err
}
