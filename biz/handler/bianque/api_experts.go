package bianque

import (
	"context"
	"errors"
	"strings"

	expert "git.enjoye.top/enjoydream/bianque/biz/model/expert"
	"github.com/cloudwego/hertz/pkg/app"
	mw "github.com/oekit/middleware"
	ekiterrors "github.com/oekit/pkg/errors"

	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service"
)

// experts 域 handler（LoopForge 对齐：每域一个 handler，路由薄壳留在 bianque_api.go 保 hz update 不被吞）。
type expertsHandlers struct{}

func (expertsHandlers) ListExperts(ctx context.Context, c *app.RequestContext) {
	rows, groups, allSkills, err := deps.Experts.List(ctx)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	resp := &expert.ListExpertsView{Groups: groups}
	// 能力画像（专家调度设计阶段三透出）：执行量/成功率随列表下发（查询失败=零值，前端显示 —）
	caps, _ := repo.ListExpertCapabilities(ctx, deps.DB)
	capOf := func(slug string) (int64, float64) {
		for _, cp := range caps {
			if cp.Slug == slug {
				return cp.Runs, cp.SuccessRate
			}
		}
		return 0, 0
	}
	for _, m := range allSkills {
		provides := nonNil(m.Provides)
		resp.AllSkills = append(resp.AllSkills, &expert.ExpertSkillView{
			Name: m.Name, Description: m.Description,
			Version: m.Version, Maturity: m.Maturity,
			Provides: provides,
		})
	}
	for i := range rows {
		runs, rate := capOf(rows[i].Slug)
		resp.Experts = append(resp.Experts, toExpertView(rows[i], runs, rate))
	}
	mw.SuccessResp(c, resp)
}

func (expertsHandlers) SetExpertEnabled(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermExpertManage) {
		return
	}
	var req expert.SetExpertEnabledReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	operator := operatorOf(c)
	if err := deps.Experts.SetEnabled(ctx, req.Slug, req.Enabled, operator); err != nil {
		if errors.Is(err, service.ErrLocked) {
			codedRespOfStatus(c, 403, "该专家为链路基座/安全红线，不允许停用")
			return
		}
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &expert.ExpertToggleView{Slug: req.Slug, Enabled: req.Enabled})
}

func (expertsHandlers) ReloadExperts(ctx context.Context, c *app.RequestContext) {
	if !requireAdmin(ctx, c) {
		return
	}
	warns, impact, err := deps.Experts.Reload(ctx)
	if err != nil {
		// 校验失败 400 + 逐条清单；旧专家视图继续服务（spec §7）
		codedRespOfStatus(c, 400, "重载失败（旧视图继续服务）: "+err.Error())
		return
	}
	// 批666：reload 面同步插件登记对账——「reload 清行」承诺在 API 面落地（与 boot
	// SeedCore 同一 Reconcile：退役 core 行清行 + 指纹/缺行自愈，文件管定义、DB 管状态）。
	// 对账失败不影响 reload 成果（专家视图已换新），降级为 warn 透出。
	if deps.Plugins != nil {
		if res, rerr := deps.Plugins.Reconcile(ctx); rerr != nil {
			warns = append(warns, "插件登记面对账失败（不影响重载）: "+rerr.Error())
		} else if len(res.Pruned) > 0 {
			warns = append(warns, "已清除退役包登记行: "+strings.Join(res.Pruned, ", "))
		}
	}
	snap := deps.Experts.Count()
	mw.SuccessResp(c, &expert.ReloadExpertsView{ExpertCount: int32(snap), Warnings: warns,
		Impact: impactViews(impact)})
}

// impactViews 结构化影响面转视图（空表回 []，JSON 序列化不为 null——前端折叠面板判空约定）。
func impactViews(impact []service.Impact) []*expert.ReloadImpactView {
	out := make([]*expert.ReloadImpactView, 0, len(impact))
	for _, im := range impact {
		ub := nonNil(im.UsedBy)
		added, removed := im.ToolsAdded, im.ToolsRemoved
		added = nonNil(added)
		removed = nonNil(removed)
		out = append(out, &expert.ReloadImpactView{
			Type: im.Type, Skill: im.Skill, Expert: im.Expert, Server: im.Server,
			From: im.From, To: im.To, UsedBy: ub, ToolsAdded: added, ToolsRemoved: removed,
		})
	}
	return out
}

func (expertsHandlers) SetExpertSkills(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermExpertManage) {
		return
	}
	var req expert.SetExpertSkillsReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	operator := operatorOf(c)
	if err := deps.Experts.SetExpertSkills(ctx, req.Slug, req.Skills, req.Reset, operator); err != nil {
		if errors.Is(err, service.ErrUnknownSkill) {
			codedRespOfStatus(c, 400, err.Error())
			return
		}
		failCoded(ctx, c, err)
		return
	}
	skills, overridden := deps.Experts.EffectiveSkills(req.Slug)
	mw.SuccessResp(c, &expert.ExpertSkillsView{Slug: req.Slug, Skills: skills, Overridden: overridden})
}

// requireAdmin admin 专属端点守卫（凭证/设置/技能/专家/链/自动化/审计等管理面）。
//
// **批次四百三十八：能力判定改矩阵派生**（此前是 `v.Admin()` 的角色字面量比较——
// 能力面与 internal/auth 的能力矩阵各说各话，矩阵因此退化为装饰品）。语义等价性：
// admin 是唯一持 PermAdminManage 的档位 ⇒ 与旧语义逐字一致。
//
// 语义随鉴权总闸分档：
//   - auth.enabled=true：一律要求 admin（匿名/普通用户 403）。
//   - auth.enabled=false（受信网络模式）：与其余 API 同语义放行匿名——但携带登录身份的
//     非 admin 仍拒（低权账户不得因总闸关闭而获得管理面）。
func requireAdmin(ctx context.Context, c *app.RequestContext) bool {
	v := viewerOf(c)
	if deps.Authn != nil && deps.Authn.Enabled() {
		if !bianqueauth.Can(v.Role, bianqueauth.PermAdminManage) {
			failCoded(ctx, c, ekiterrors.NewForbiddenError("仅管理员可操作"))
			return false
		}
		return true
	}
	if v.LoggedIn() && !bianqueauth.Can(v.Role, bianqueauth.PermAdminManage) {
		failCoded(ctx, c, ekiterrors.NewForbiddenError("仅管理员可操作"))
		return false
	}
	return true
}

func (expertsHandlers) GetExpertSoul(ctx context.Context, c *app.RequestContext) {
	var req expert.GetExpertSoulReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	// 系统提示词原文是敏感资产：分享 token 不配读（对齐 GetSkillContent 批次一百六十）。
	if blockedShareReader(ctx, c) {
		return
	}
	row, err := deps.Experts.Soul(ctx, req.Slug)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &expert.ExpertSoulView{
		Slug: row.Slug, Name: row.Name, Soul: row.Soul, Prompt: row.Prompt, RouteDesc: row.RouteDesc,
	})
}

func (expertsHandlers) CreateExpert(ctx context.Context, c *app.RequestContext) {
	// 权限面：新建专家 = 写资产文件 + 触发**全量重载**（影响所有包）⇒ 专家管理面
	//（与启停/技能挂摘/重载同档）。
	if !requirePerm(ctx, c, bianqueauth.PermExpertManage) {
		return
	}
	var req expert.CreateExpertReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	operator := operatorOf(c)
	slug, path, err := deps.Inventory.CreateExpert(req.Pack, req.Dir, req.Content, req.Prompt, operator)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &expert.CreateExpertView{Slug: slug, Path: path})
}

// GetExpertContent 角色定义查看（agent.yaml + 提示词全文；编辑弹窗用）。
func (expertsHandlers) GetExpertContent(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermExpertManage) {
		return
	}
	// 角色提示词是敏感资产：分享 token 不配读（对齐 GetExpertSoul / GetSkillContent）。
	if blockedShareReader(ctx, c) {
		return
	}
	var req expert.GetExpertContentReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	row, err := deps.Inventory.ExpertContent(req.Slug)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &expert.ExpertContentView{
		Slug: row.Slug, Name: row.Name, Pack: row.Pack, Dir: row.Dir,
		Content: row.Content, Prompt: row.Prompt,
		Editable: row.Editable, EditableReason: row.EditableReason,
	})
}

// SetExpertContent 角色定义保存（写回 agent.yaml + 提示词 + reload 热生效）。
func (expertsHandlers) SetExpertContent(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermExpertManage) {
		return
	}
	var req expert.SetExpertContentReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	if strings.TrimSpace(req.Slug) == "" {
		codedRespOfStatus(c, 400, "缺少角色 slug")
		return
	}
	// 体量上限（对齐技能正文 256KB 纪律）：agent.yaml 进加载器、提示词进系统提示。
	if len(req.Content) > 128<<10 {
		codedRespOfStatus(c, 400, "角色定义超过 128KB 上限，请精简")
		return
	}
	if len(req.Prompt) > 256<<10 {
		codedRespOfStatus(c, 400, "角色提示词超过 256KB 上限，请精简")
		return
	}
	path, err := deps.Inventory.SetExpertContent(req.Slug, req.Content, req.Prompt, operatorOf(c))
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &expert.SetExpertContentView{Slug: req.Slug, Path: path})
}

// DeleteExpert 删除平台级自定义角色（目录移入 _trash + reload 热生效）。
func (expertsHandlers) DeleteExpert(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermExpertManage) {
		return
	}
	var req expert.DeleteExpertReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	if strings.TrimSpace(req.Slug) == "" {
		codedRespOfStatus(c, 400, "缺少角色 slug")
		return
	}
	trashPath, err := deps.Inventory.DeleteExpert(req.Slug, operatorOf(c))
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &expert.DeleteExpertView{Slug: req.Slug, TrashPath: trashPath})
}

// GetExpertRevisions 角色定义历史版本列表（编辑保存自动归档旧版本；新→旧）。
func (expertsHandlers) GetExpertRevisions(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermExpertManage) {
		return
	}
	if blockedShareReader(ctx, c) {
		return
	}
	var req expert.GetExpertRevisionsReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	rows, err := deps.Inventory.ListExpertRevisions(req.Slug)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	revs := make([]*expert.ExpertRevisionView, 0, len(rows))
	for _, r := range rows {
		revs = append(revs, &expert.ExpertRevisionView{
			ID: r.ID, CreatedAt: r.CreatedAt, Content: r.Content, Prompt: r.Prompt,
		})
	}
	mw.SuccessResp(c, &expert.ExpertRevisionsView{Slug: req.Slug, Revisions: revs})
}
