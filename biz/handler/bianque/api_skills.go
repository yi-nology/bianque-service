package bianque

import (
	"context"
	"strings"

	skill "git.enjoye.top/enjoydream/bianque/biz/model/skill"
	"github.com/cloudwego/hertz/pkg/app"
	mw "github.com/oekit/middleware"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"
)

// skills 域 handler（LoopForge 对齐：每域一个 handler，路由薄壳留在 bianque_api.go 保 hz update 不被吞）。
type skillsHandlers struct{}

func (skillsHandlers) ListSkills(ctx context.Context, c *app.RequestContext) {
	// 分享 token 不配读平台资产名册（批次一百六十）。
	if blockedShareReader(ctx, c) {
		return
	}
	rows, err := deps.Inventory.Skills(ctx)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	sc := currentAssetScope(ctx, c)
	resp := &skill.ListSkillsView{}
	for _, r := range rows {
		if !skillVisible(sc, r.Name) {
			continue // 可用面（批 680）：本人关闭的技能不出现在读面名册
		}
		ub := nonNil(r.UsedBy)
		depsViews := make([]*skill.SkillMcpDepView, 0, len(r.RequiresMCP))
		for _, d := range r.RequiresMCP {
			tools := nonNil(d.Tools)
			depsViews = append(depsViews, &skill.SkillMcpDepView{Server: d.Server, Tools: tools, MinVersion: d.MinVersion})
		}
		var dep *skill.SkillDeprecatedView
		if r.Deprecated != nil {
			dep = &skill.SkillDeprecatedView{
				ReplacedBy: r.Deprecated.ReplacedBy, RemoveAfter: r.Deprecated.RemoveAfter,
			}
		}
		provides := nonNil(r.Provides)
		resp.Skills = append(resp.Skills, &skill.SkillView{
			Name: r.Name, Description: r.Description, Mode: r.Mode,
			Source: r.Source, UsedBy: ub,
			Version: r.Version, Maturity: r.Maturity,
			RequiresMcp: depsViews, Deprecated: dep, Provides: provides,
		})
	}
	mw.SuccessResp(c, resp)
}

func (skillsHandlers) SetSkillMode(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermSkillManage) {
		return
	}
	var req skill.SetSkillModeReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	operator := operatorOf(c)
	if err := deps.Inventory.SetSkillMode(ctx, req.Name, req.Mode, operator); err != nil {
		codedRespOfStatus(c, 400, err.Error())
		return
	}
	mw.SuccessResp(c, &skill.SkillModeView{Name: req.Name, Mode: req.Mode})
}

func (skillsHandlers) GetSkillContent(ctx context.Context, c *app.RequestContext) {
	var req skill.GetSkillContentReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	// 分享 token 不配读技能正文（批次一百六十）。
	if blockedShareReader(ctx, c) {
		return
	}
	// 可用面（批 680）：本人关闭的技能正文不可读（与名册/执行面同口径）。
	if !skillVisible(currentAssetScope(ctx, c), req.Name) {
		codedRespOfStatus(c, 403, "技能不在你的可用面（个人插件开关已关闭），请先在「我的插件」中启用")
		return
	}
	meta, body, err := deps.Inventory.SkillParts(req.Name)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &skill.SkillContentView{
		Name: req.Name, Description: meta.Description, Mode: meta.Mode, Body: body,
	})
}

func (skillsHandlers) SetSkillContent(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermSkillManage) {
		return
	}
	var req skill.SetSkillContentReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	if strings.TrimSpace(req.Body) == "" {
		codedRespOfStatus(c, 400, "技能正文不能为空")
		return
	}
	// 正文上限（实弹审计）：static 技能全文拼进系统提示——超大正文会让引用专家的每次
	// 派发 token 成本爆炸乃至超限失败。256KB 已远超合理 SKILL.md 体量。
	if len(req.Body) > 256<<10 {
		codedRespOfStatus(c, 400, "技能正文超过 256KB 上限，请精简")
		return
	}
	operator := operatorOf(c)
	if err := deps.Inventory.SetSkillContent(req.Name, req.Body, operator); err != nil {
		codedRespOfStatus(c, 400, err.Error())
		return
	}
	mw.SuccessResp(c, &skill.SkillContentView{Name: req.Name, Body: req.Body})
}

func (skillsHandlers) CreateSkill(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermSkillManage) {
		return
	}
	var req skill.CreateSkillReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	operator := operatorOf(c)
	path, err := deps.Inventory.CreateSkill(req.Pack, req.Name, req.Description, req.Content, operator)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &skill.CreateSkillView{Name: req.Name, Path: path})
}

// currentAssetScope 读面裁剪用的操作者可用面（批 680）：未装配/解析失败=nil
// （偏好存储抖动不得把读面打成 500，与执行面 fail-open 同向）。
//
// **admin 恒 nil**（不裁剪）：管理面要能看见/分配全部技能与知识；管理员自己的
// 「我的插件」只约束执行面（会话/工具），不该把管理工作台也锁窄。auth-off 下
// entryViewerOf 升格 admin，同样不裁剪（受信网络语义）。
func currentAssetScope(ctx context.Context, c *app.RequestContext) *agents.AssetScope {
	if deps.AssetScopes == nil || entryViewerOf(c).Admin() {
		return nil
	}
	sc, err := deps.AssetScopes.Resolve(ctx, operatorOf(c))
	if err != nil {
		return nil
	}
	return sc
}

// skillVisible 技能是否对当前作用域可见（名册/正文共用同一判据）。
func skillVisible(sc *agents.AssetScope, name string) bool {
	return sc == nil || !sc.SkillDisabled(name)
}
