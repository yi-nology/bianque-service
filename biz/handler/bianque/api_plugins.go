package bianque

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	plugin "git.enjoye.top/enjoydream/bianque/biz/model/plugin"
	"github.com/cloudwego/hertz/pkg/app"
	mw "github.com/oekit/middleware"

	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/service"
)

// plugins 域 handler（LoopForge 对齐：每域一个 handler，路由薄壳留在 bianque_api.go 保 hz update 不被吞）。
type pluginsHandlers struct{}

func (pluginsHandlers) ListPlugins(ctx context.Context, c *app.RequestContext) {
	rows := deps.Inventory.Plugins(ctx)
	resp := &plugin.ListPluginsView{Plugins: []*plugin.PluginView{}}
	for _, r := range rows {
		v := &plugin.PluginView{
			Name: r.Name, Dir: r.Dir, Version: r.Version, Description: r.Description,
			APIVersion: int32(r.APIVersion),
			Experts:    r.Experts, Skills: r.Skills, Chains: r.Chains, McpManifests: r.MCPManifests,
			CredentialTypes: r.CredentialTypes, Changelog: r.Changelog,
			DependsSkills: r.DependsSkills, ProvidesSkills: r.ProvidesSkills,
			ProvidesExperts: r.ProvidesExperts,
		}
		for _, rc := range r.RequiresCredentials {
			v.RequiresCredentials = append(v.RequiresCredentials, &plugin.CredentialRequirementView{Type: rc.Type, Satisfied: rc.Satisfied})
		}
		for _, d := range r.DependsMCP {
			v.DependsMcp = append(v.DependsMcp, &plugin.McpDepView{Name: d.Name, MinVersion: d.MinVersion})
		}
		v.Experts = nonNil(v.Experts)
		v.Skills = nonNil(v.Skills)
		v.Chains = nonNil(v.Chains)
		v.McpManifests = nonNil(v.McpManifests)
		v.CredentialTypes = nonNil(v.CredentialTypes)
		v.RequiresCredentials = nonNil(v.RequiresCredentials)
		v.DependsSkills = nonNil(v.DependsSkills)
		v.DependsMcp = nonNil(v.DependsMcp)
		v.ProvidesSkills = nonNil(v.ProvidesSkills)
		v.ProvidesExperts = nonNil(v.ProvidesExperts)
		resp.Plugins = append(resp.Plugins, v)
	}
	mw.SuccessResp(c, resp)
}

func (pluginsHandlers) ListPluginAdmin(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermPluginManage) {
		return
	}
	rows, err := deps.Plugins.List(ctx)
	if err != nil {
		codedRespOfStatus(c, 500, "读插件登记失败: "+err.Error())
		return
	}
	resp := &plugin.ListPluginAdminView{Plugins: []*plugin.PluginAdminView{}}
	for _, r := range rows {
		av := &plugin.PluginAdminView{
			Name: r.Name, Source: r.Source, Origin: r.Origin, Version: r.Version,
			Description: r.Description, Disabled: r.Disabled, Experts: r.Experts,
			Fingerprint: r.Fingerprint, InstalledAt: r.InstalledAt, DirPresent: r.DirPresent,
			// 专家级迷你包血缘与源包漂移（服务层从 provenance.json 装配；nil=无/未知）。
			DerivedFrom:  mapDerivedFrom(r.DerivedFrom),
			DerivedStale: r.DerivedStale,
			// 包级工具授权面（批次四百四十三，供应链透明面；nil=无工具授权/取不到）。
			ToolSurface: mapToolSurface(r.ToolSurface),
			// 批597 对账诊断（informational=观测面；warning=需人工；空=不下发）。
			Diagnostics: mapPluginDiagnostics(r.Diagnostics),
		}
		// 用户配置面（批598E）：schema 声明 + 打码值回显（sensitive 真实值不回显）+
		// required 缺失判定。包未声明 user_config ⇒ 三件全不下发（optional 字段，
		// 存量前端/测试 fixture 零感知）。
		if len(r.UserConfigSchema) > 0 {
			av.UserConfigSchema = mapUserConfigSchema(r.UserConfigSchema)
			av.UserConfigValues = stringifyUserConfigValues(r.UserConfigValues)
			incomplete := r.ConfigIncomplete
			av.ConfigIncomplete = &incomplete
		}
		resp.Plugins = append(resp.Plugins, av)
	}
	mw.SuccessResp(c, resp)
}

// mapToolSurface 服务层工具面 → 视图（nil=无授权面/取不到）。
func mapToolSurface(s *service.ToolSurface) *plugin.PluginToolSurfaceView {
	if s == nil || s.Empty() {
		return nil
	}
	return &plugin.PluginToolSurfaceView{
		Servers: s.Servers, Tools: s.Tools, Destructive: s.Destructive,
		Grants: int32(s.Grants),
	}
}

func (pluginsHandlers) InstallPlugin(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermPluginManage) {
		return
	}
	// multipart 分支须在 bindReq 之前判（hz form 绑定对 multipart 文件字段不生效，
	// 同 UploadFile 前车之鉴）。
	if strings.HasPrefix(string(c.ContentType()), "multipart/form-data") {
		fh, err := c.FormFile("file")
		if err != nil {
			codedRespOfStatus(c, 400, "multipart file 字段缺失: "+err.Error())
			return
		}
		f, err := fh.Open()
		if err != nil {
			codedRespOfStatus(c, 400, "上传文件读取失败: "+err.Error())
			return
		}
		defer f.Close()
		v, err := deps.Plugins.InstallUpload(ctx, f, fh.Size, c.Query("expected_fingerprint"),
			c.Query("allow_missing_deps") == "true", c.Query("allow_destructive_tools") == "true", operatorOf(c))
		if err != nil {
			codedRespOfStatus(c, 400, "安装失败: "+err.Error())
			return
		}
		mw.SuccessResp(c, pluginOpView(v))
		return
	}
	var req plugin.InstallPluginReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	v, err := deps.Plugins.Install(ctx, req.Path, req.GetExpectedFingerprint(),
		req.GetAllowMissingDeps(), req.GetAllowDestructiveTools(), operatorOf(c))
	if err != nil {
		codedRespOfStatus(c, 400, "安装失败: "+err.Error())
		return
	}
	mw.SuccessResp(c, pluginOpView(v))
}

func (pluginsHandlers) UpgradePlugin(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermPluginManage) {
		return
	}
	if strings.HasPrefix(string(c.ContentType()), "multipart/form-data") {
		name := strings.TrimSpace(c.Param("name"))
		if name == "" {
			name = strings.TrimSpace(c.PostForm("name"))
		}
		if name == "" {
			codedRespOfStatus(c, 400, "缺少包名（路径 :name 或表单 name）")
			return
		}
		fh, err := c.FormFile("file")
		if err != nil {
			codedRespOfStatus(c, 400, "multipart file 字段缺失: "+err.Error())
			return
		}
		f, err := fh.Open()
		if err != nil {
			codedRespOfStatus(c, 400, "上传文件读取失败: "+err.Error())
			return
		}
		defer f.Close()
		v, err := deps.Plugins.UpgradeUpload(ctx, name, f, fh.Size, c.Query("expected_fingerprint"),
			c.Query("allow_missing_deps") == "true", c.Query("allow_destructive_tools") == "true", operatorOf(c))
		if err != nil {
			if errors.Is(err, service.ErrCorePlugin) {
				codedRespOfStatus(c, 403, "core 包不可升级（治理铁律）")
				return
			}
			codedRespOfStatus(c, 400, "升级失败: "+err.Error())
			return
		}
		mw.SuccessResp(c, pluginOpView(v))
		return
	}
	var req plugin.UpgradePluginReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	v, err := deps.Plugins.Upgrade(ctx, req.Name, req.Path, req.GetExpectedFingerprint(),
		req.GetAllowMissingDeps(), req.GetAllowDestructiveTools(), operatorOf(c))
	if err != nil {
		if errors.Is(err, service.ErrCorePlugin) {
			codedRespOfStatus(c, 403, "core 包不可升级（治理铁律）")
			return
		}
		codedRespOfStatus(c, 400, "升级失败: "+err.Error())
		return
	}
	mw.SuccessResp(c, pluginOpView(v))
}

func (pluginsHandlers) UninstallPlugin(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermPluginManage) {
		return
	}
	var req plugin.PluginNameReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	if err := deps.Plugins.Uninstall(ctx, req.Name, operatorOf(c)); err != nil {
		if errors.Is(err, service.ErrCorePlugin) {
			codedRespOfStatus(c, 403, "core 包不可卸载（治理铁律）")
			return
		}
		codedRespOfStatus(c, 400, "卸载失败: "+err.Error())
		return
	}
	mw.SuccessResp(c, &plugin.PluginOpView{Ok: true, Name: req.Name})
}

func (pluginsHandlers) SetPluginEnabled(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermPluginManage) {
		return
	}
	var req plugin.SetPluginEnabledReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	if err := deps.Plugins.SetEnabled(ctx, req.Name, req.Enabled, operatorOf(c)); err != nil {
		if errors.Is(err, service.ErrCorePlugin) {
			codedRespOfStatus(c, 403, "core 包不可卸载或禁用（治理铁律）")
			return
		}
		codedRespOfStatus(c, 400, "启停失败: "+err.Error())
		return
	}
	mw.SuccessResp(c, &plugin.PluginOpView{Ok: true, Name: req.Name})
}

// mapDerivedFrom 血缘 DTO 转换（service 与 biz 各有同构类型；nil 透传）。
func mapDerivedFrom(v *service.PluginDerivedFrom) *plugin.PluginDerivedFrom {
	if v == nil {
		return nil
	}
	return &plugin.PluginDerivedFrom{Pack: v.Pack, Version: v.Version, Expert: v.Expert}
}

func (pluginsHandlers) RollbackPlugin(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermPluginManage) {
		return
	}
	var req plugin.PluginNameReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	v, err := deps.Plugins.Rollback(ctx, req.Name, operatorOf(c))
	if err != nil {
		codedRespOfStatus(c, 400, "回滚失败: "+err.Error())
		return
	}
	mw.SuccessResp(c, pluginOpView(v))
}

func (pluginsHandlers) GetPluginUserConfig(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermPluginManage) {
		return
	}
	var req plugin.PluginNameReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	data, err := deps.Plugins.UserConfigOf(ctx, req.Name)
	if err != nil {
		if errors.Is(err, service.ErrPluginNotFound) {
			codedRespOfStatus(c, 404, "插件未登记: "+err.Error())
			return
		}
		codedRespOfStatus(c, 400, "读包用户配置失败: "+err.Error())
		return
	}
	mw.SuccessResp(c, &plugin.PluginUserConfigView{
		Values:           stringifyUserConfigValues(data.Values),
		Schema:           mapUserConfigSchema(data.Schema),
		ConfigIncomplete: data.Incomplete,
		MissingRequired:  data.MissingRequired,
	})
}

func (pluginsHandlers) SetPluginUserConfig(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermPluginManage) {
		return
	}
	var req plugin.SetPluginUserConfigReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		codedRespOfStatus(c, 400, "缺少包名（路径 :name）")
		return
	}
	// schema 先行：解析要按声明类型逐键回 typed（未声明 user_config 的包无可写项）。
	data, err := deps.Plugins.UserConfigOf(ctx, name)
	if err != nil {
		if errors.Is(err, service.ErrPluginNotFound) {
			codedRespOfStatus(c, 404, "插件未登记: "+err.Error())
			return
		}
		codedRespOfStatus(c, 400, "读包用户配置声明失败: "+err.Error())
		return
	}
	values, err := service.ParseUserConfigValues(data.Schema, req.Values)
	if err != nil {
		codedRespOfStatus(c, 400, "配置值非法: "+err.Error())
		return
	}
	if err := deps.Plugins.SetUserConfig(ctx, name, values, operatorOf(c)); err != nil {
		if errors.Is(err, service.ErrPluginNotFound) {
			codedRespOfStatus(c, 404, "插件未登记: "+err.Error())
			return
		}
		codedRespOfStatus(c, 400, "写入包用户配置失败: "+err.Error())
		return
	}
	mw.SuccessResp(c, &plugin.PluginOpView{Ok: true, Name: name})
}

// stringifyUserConfigValues typed 值 → wire 字符串化（bool→"true"/数字→十进制串；
// string 直通；__redacted__ 占位串直通）。
func stringifyUserConfigValues(values map[string]any) map[string]string {
	out := make(map[string]string, len(values))
	for k, v := range values {
		out[k] = stringifyUserConfigValue(v)
	}
	return out
}

// stringifyUserConfigValue 单值字符串化（nil→空串；整数/浮点十进制——不带指数）。
func stringifyUserConfigValue(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case bool:
		return strconv.FormatBool(t)
	case int:
		return strconv.FormatInt(int64(t), 10)
	case int32:
		return strconv.FormatInt(int64(t), 10)
	case int64:
		return strconv.FormatInt(t, 10)
	case float32:
		return strconv.FormatFloat(float64(t), 'f', -1, 32)
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	default:
		return fmt.Sprint(t)
	}
}

// mapUserConfigSchema 服务层声明面 → IDL 视图（default 字符串化；未声明=空串）。
func mapUserConfigSchema(schema []service.PackUserConfigOption) []*plugin.PluginUserConfigOptionView {
	out := make([]*plugin.PluginUserConfigOptionView, 0, len(schema))
	for _, o := range schema {
		out = append(out, &plugin.PluginUserConfigOptionView{
			Key: o.Key, Label: o.Label, Type: o.Type,
			Required: o.Required, Sensitive: o.Sensitive,
			Default: stringifyUserConfigValue(o.Default),
		})
	}
	return out
}
