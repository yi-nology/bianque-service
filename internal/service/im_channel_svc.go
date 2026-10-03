// im_channel_svc.go — IM 通道配置 DB 化服务层（批次九十三，spec
// docs/superpowers/specs/2026-10-02-im-channel-db-design.md）：通道 CRUD/启停/测试
// + yaml 一次性 seed + 期望集装配。写路径统一「校验→落库→Resync→审计」——动态
// 生效在 Resync（im.Manager 期望态对账），失败显形不回滚落库（配置即事实）。
//
// 凭证纪律：CredentialRef 名字直引凭证平面 type=lark 实例（Automation.Cluster
// 同款）；密钥只在 DesiredSpecs 解密瞬间存在于闭包里，不落日志不回前端。
package service

import (
	"context"
	"fmt"
	"os"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/conf"
	"git.enjoye.top/enjoydream/bianque/internal/credentials"
	"git.enjoye.top/enjoydream/bianque/internal/engine/eventbus"
	"git.enjoye.top/enjoydream/bianque/internal/im"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	ekiterrors "git.enjoye.top/enjoydream/ekit/pkg/errors"
)

// ChannelInput 通道创建/更新入参（slug 建后不可改——Update 时与路径 slug 比对）。
type ChannelInput struct {
	Slug          string
	Kind          string
	Enabled       bool
	Expert        string
	Entry         string
	Host          string
	GroupRouting  string
	CredentialRef string
	// TeamID 团队作用域（批次一百零四）：空=全局（仅 admin 可建）；非空=本队通道
	//（成员可建可管，产出会话随入口落团）。
	TeamID string
}

// ChannelRow 管理面合并视图（DB 行 ⊕ 运行态）。
type ChannelRow struct {
	Slug          string `json:"slug"`
	Kind          string `json:"kind"`
	Enabled       bool   `json:"enabled"`
	Running       bool   `json:"running"`
	Expert        string `json:"expert"`
	Entry         string `json:"entry"`
	Host          string `json:"host"`
	GroupRouting  string `json:"group_routing"`
	CredentialRef string `json:"credential_ref"`
	TeamID        string `json:"team_id,omitempty"` // 空=全局（批次一百零四）
	Source        string `json:"source"`
	Error         string `json:"error,omitempty"`
	Fixed         bool   `json:"fixed"` // 回环等常驻调试件（Resync 不可摘，页面只读）
}

// imChannelKinds v1 支持的 DB 化通道类型（loopback 调试件不入库）。
var imChannelKinds = map[string]bool{"lark": true, "dingtalk": true, "wecom": true} // dingtalk=批次九十九/wecom=批次一百零一

// validateChannelInput 结构校验（create/update 共用；凭证引用深校验单独走）。
func validateChannelInput(in *ChannelInput) error {
	if !credentials.NameRe.MatchString(in.Slug) || len(in.Slug) > 64 {
		return ekiterrors.NewBadRequestError("slug 非法（字母数字开头的 1-64 位 [A-Za-z0-9._-]）")
	}
	if !imChannelKinds[in.Kind] {
		return ekiterrors.NewBadRequestError(fmt.Sprintf("kind %q 暂不支持（v1: lark；loopback 为内置调试件不入库）", in.Kind))
	}
	if in.CredentialRef == "" {
		return ekiterrors.NewBadRequestError("credential_ref 必填（「凭证」页维护 type=lark 实例）")
	}
	switch in.GroupRouting {
	case "", "shared", "member":
	default:
		return ekiterrors.NewBadRequestError("group_routing 仅支持 shared/member")
	}
	return nil
}

// validateCredentialRefForKind 按通道 kind 的凭证类型期望校验（批次一百零一）：
// lark/dingtalk/wecom 通道分别要求同名类型凭证；未知 kind 回落 lark（v1 兼容）。
// 批次一百零四加作用域约束：非 admin 只能引用对自己可见的凭证（global/本队 team 档/
// 本人 user 档）——与「凭证」页 List 过滤单源 credentialVisibleTo。
func (s *ImSvc) validateCredentialRefForKind(ctx context.Context, kind, ref string, v Viewer, mine map[string]bool) error {
	row, err := s.creds.Get(ctx, ref)
	if err != nil {
		return ekiterrors.NewBadRequestError(fmt.Sprintf("凭证实例 %q 不存在（「凭证」页维护）", ref))
	}
	if !v.Admin() && !credentialVisibleTo(row, v, mine) {
		return ekiterrors.NewForbiddenError(fmt.Sprintf("凭证实例 %q 不在可见范围内（作用域 %s）", ref, row.Scope))
	}
	expect := kind
	if row.Type != expect {
		return ekiterrors.NewBadRequestError(fmt.Sprintf("凭证实例 %q 类型为 %s，通道 %s 需 type=%s", ref, row.Type, kind, expect))
	}
	if !row.Enabled {
		return ekiterrors.NewBadRequestError(fmt.Sprintf("凭证实例 %q 已停用", ref))
	}
	return nil
}

// validateCredentialRef 凭证深校验：存在 + 类型与通道匹配 + enabled（automation 的
// validateCluster 同款前移纪律——建通道时就明说，别等启动才炸）。批次一百零一起按
// 通道 kind 分派期望类型：lark→lark / dingtalk→dingtalk / wecom→wecom。
func (s *ImSvc) validateCredentialRef(ctx context.Context, ref string) error {
	row, err := s.creds.Get(ctx, ref)
	if err != nil {
		return ekiterrors.NewBadRequestError(fmt.Sprintf("凭证实例 %q 不存在（「凭证」页维护）", ref))
	}
	if row.Type != "lark" {
		return ekiterrors.NewBadRequestError(fmt.Sprintf("凭证实例 %q 类型为 %s，需 type=lark", ref, row.Type))
	}
	if !row.Enabled {
		return ekiterrors.NewBadRequestError(fmt.Sprintf("凭证实例 %q 已停用，请先在「凭证」页启用", ref))
	}
	return nil
}

// apply 写路径收口：写库（fn）→ Resync → 审计。Resync 失败不回滚落库（配置即
// 事实，错误透传给调用方「已保存但生效失败」）。
func (s *ImSvc) apply(ctx context.Context, fn func() error, typ, slug, operator string, payload map[string]any) error {
	if err := fn(); err != nil {
		return err
	}
	if s.resync != nil {
		if err := s.resync(); err != nil {
			return fmt.Errorf("通道已保存但动态生效失败: %w", err)
		}
	}
	if payload == nil {
		payload = map[string]any{}
	}
	payload["slug"] = slug
	payload["operator"] = operator
	publishEvent(s.db, s.bus, "", "", nil, typ, "info", payload, nil)
	return nil
}

// CreateChannel 新建通道（批次一百零四接 Viewer：admin 任意含全局；成员须挂本队且
// 凭证可见——守卫/校验单源在 service 层，handler 只透传身份）。
func (s *ImSvc) CreateChannel(ctx context.Context, in ChannelInput, v Viewer) error {
	mine := mineTeamsOf(ctx, s.teams, v)
	if !entryTeamWriteAllowed(v, in.TeamID, mine) {
		return ekiterrors.NewForbiddenError("全局通道仅管理员可建；团队通道须挂本队")
	}
	if err := entryTeamClaimable(ctx, s.db, s.teams, v, in.TeamID, mine); err != nil {
		return err
	}
	if err := validateChannelInput(&in); err != nil {
		return err
	}
	if err := s.validateCredentialRefForKind(ctx, in.Kind, in.CredentialRef, v, mine); err != nil {
		return err
	}
	if _, err := repo.GetImChannelBySlug(ctx, s.db, in.Slug); err == nil {
		return ekiterrors.NewBadRequestError("通道 slug 已存在: " + in.Slug)
	}
	row := &model.ImChannel{
		Slug: in.Slug, Kind: in.Kind, Enabled: in.Enabled,
		Expert: in.Expert, Entry: defaultStr(in.Entry, "incident"), Host: defaultStr(in.Host, "localhost"),
		GroupRouting: in.GroupRouting, CredentialRef: in.CredentialRef, TeamID: in.TeamID, Source: "user",
	}
	return s.apply(ctx, func() error { return repo.CreateImChannel(ctx, s.db, row) },
		eventbus.EventImChannelCreated, in.Slug, v.Identity,
		map[string]any{"kind": in.Kind, "credential_ref": in.CredentialRef, "team_id": in.TeamID})
}

// UpdateChannel 更新通道（slug 不可改； Rev 随 UpdatedAt 走 → Resync 必重启）。
// 非 admin 仅可改本队通道（批次一百零四）。
func (s *ImSvc) UpdateChannel(ctx context.Context, slug string, in ChannelInput, v Viewer) error {
	mine := mineTeamsOf(ctx, s.teams, v)
	row, err := repo.GetImChannelBySlug(ctx, s.db, slug)
	if err != nil {
		return ekiterrors.NewNotFoundError("通道不存在: " + slug)
	}
	if !entryTeamWriteAllowed(v, row.TeamID, mine) {
		return ekiterrors.NewForbiddenError("仅管理员或本队成员可改该通道")
	}
	if in.Slug != "" && in.Slug != slug {
		return ekiterrors.NewBadRequestError("slug 建后不可改（进会话绑定键；如需更名请新建后删除）")
	}
	if err := entryTeamClaimable(ctx, s.db, s.teams, v, in.TeamID, mine); err != nil {
		return err
	}
	if err := validateChannelInput(&ChannelInput{Slug: slug, Kind: in.Kind, CredentialRef: in.CredentialRef, GroupRouting: in.GroupRouting}); err != nil {
		return err
	}
	if err := s.validateCredentialRefForKind(ctx, in.Kind, in.CredentialRef, v, mine); err != nil {
		return err
	}
	row.Kind = in.Kind
	row.Enabled = in.Enabled
	row.Expert = in.Expert
	row.Entry = defaultStr(in.Entry, "incident")
	row.Host = defaultStr(in.Host, "localhost")
	row.GroupRouting = in.GroupRouting
	row.CredentialRef = in.CredentialRef
	row.TeamID = in.TeamID
	return s.apply(ctx, func() error { return repo.UpdateImChannel(ctx, s.db, row) },
		eventbus.EventImChannelUpdated, slug, v.Identity,
		map[string]any{"kind": in.Kind, "credential_ref": in.CredentialRef, "enabled": in.Enabled, "team_id": in.TeamID})
}

// DeleteChannel 删除通道（会话绑定保留——历史留痕，绑定键永不命中即无害）。
// 非 admin 仅可删本队通道（批次一百零四）。
func (s *ImSvc) DeleteChannel(ctx context.Context, slug string, v Viewer) error {
	mine := mineTeamsOf(ctx, s.teams, v)
	row, err := repo.GetImChannelBySlug(ctx, s.db, slug)
	if err != nil {
		return ekiterrors.NewNotFoundError("通道不存在: " + slug)
	}
	if !entryTeamWriteAllowed(v, row.TeamID, mine) {
		return ekiterrors.NewForbiddenError("仅管理员或本队成员可删该通道")
	}
	return s.apply(ctx, func() error { return repo.DeleteImChannel(ctx, s.db, slug) },
		eventbus.EventImChannelDeleted, slug, v.Identity, nil)
}

// SetChannelEnabled 启停（停用=摘出 Resync 期望集，长连接随之断开）。
// 非 admin 仅可启停本队通道（批次一百零四）。
func (s *ImSvc) SetChannelEnabled(ctx context.Context, slug string, enabled bool, v Viewer) error {
	mine := mineTeamsOf(ctx, s.teams, v)
	row, err := repo.GetImChannelBySlug(ctx, s.db, slug)
	if err != nil {
		return ekiterrors.NewNotFoundError("通道不存在: " + slug)
	}
	if !entryTeamWriteAllowed(v, row.TeamID, mine) {
		return ekiterrors.NewForbiddenError("仅管理员或本队成员可启停该通道")
	}
	return s.apply(ctx, func() error { return repo.SetImChannelEnabled(ctx, s.db, slug, enabled) },
		eventbus.EventImChannelToggled, slug, v.Identity, map[string]any{"enabled": enabled})
}

// TestChannel 用当前凭证实连一次（LarkProbe/DingTalkProbe/WecomProbe），返回时延/
// 错误文案。视作写面守卫（解密凭证+外呼）——非 admin 仅本队通道（批次一百零四）。
func (s *ImSvc) TestChannel(ctx context.Context, slug string, v Viewer) (bool, string) {
	mine := mineTeamsOf(ctx, s.teams, v)
	row, err := repo.GetImChannelBySlug(ctx, s.db, slug)
	if err != nil {
		return false, "通道不存在: " + slug
	}
	if !entryTeamWriteAllowed(v, row.TeamID, mine) {
		return false, "仅管理员或本队成员可测试该通道"
	}
	cred, err := s.creds.Get(ctx, row.CredentialRef)
	if err != nil {
		return false, fmt.Sprintf("凭证实例 %q 不存在", row.CredentialRef)
	}
	fields, err := s.creds.DecryptFields(ctx, cred)
	if err != nil {
		return false, fmt.Sprintf("凭证 %q 解密失败: %v", row.CredentialRef, err)
	}
	start := time.Now()
	perr := im.LarkProbe(fields["app_id"], fields["app_secret"])
	if row.Kind == "dingtalk" {
		perr = im.DingTalkProbe(fields["client_id"], fields["client_secret"])
	}
	if row.Kind == "wecom" {
		perr = im.NewWecomChannel(row.Slug, fields["token"], fields["encoding_aes_key"],
			fields["corp_id"], fields["corp_secret"], fields["agent_id"]).Probe()
	}
	detail := fmt.Sprintf("%.0fms", float64(time.Since(start).Microseconds())/1000)
	if perr != nil {
		detail = perr.Error()
	}
	publishEvent(s.db, s.bus, "", "", nil, eventbus.EventImChannelTested, "info",
		map[string]any{"slug": slug, "ok": perr == nil, "operator": v.Identity}, nil)
	return perr == nil, detail
}

// Channels 管理面合并视图：fixed 常驻（回环）+ DB 行 ⊕ 运行态。批次一百零四接
// Viewer 过滤：admin 全量；登录成员=fixed+全局+本队；匿名（authn 关闭特权视图=
// admin）全量。
func (s *ImSvc) Channels(ctx context.Context, v Viewer) ([]ChannelRow, error) {
	runtime := map[string]im.ChannelStatus{}
	if s.manager != nil {
		for _, st := range s.manager.Statuses() {
			runtime[st.ID] = st
		}
	}
	mine := mineTeamsOf(ctx, s.teams, v)
	out := make([]ChannelRow, 0, len(runtime))
	for id, st := range runtime { // fixed 常驻通道（无 DB 行，全局调试件恒显）
		if st.Fixed {
			out = append(out, ChannelRow{
				Slug: id, Kind: st.Kind, Running: st.Running, Fixed: true, Error: st.Error,
				Entry: st.Defaults.Entry, Host: st.Defaults.Host, Expert: st.Defaults.Expert,
				GroupRouting: st.Defaults.GroupRouting,
			})
		}
	}
	rows, err := repo.ListImChannels(ctx, s.db)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		if !v.Admin() && r.TeamID != "" && !mine[r.TeamID] {
			continue // 他队通道不可见（读过滤与凭证 List 同口径）
		}
		row := ChannelRow{
			Slug: r.Slug, Kind: r.Kind, Enabled: r.Enabled,
			Expert: r.Expert, Entry: r.Entry, Host: r.Host,
			GroupRouting: r.GroupRouting, CredentialRef: r.CredentialRef, TeamID: r.TeamID, Source: r.Source,
		}
		if st, ok := runtime[r.Slug]; ok {
			row.Running = st.Running
			row.Error = st.Error
		}
		out = append(out, row)
	}
	return out, nil
}

// DesiredSpecs Resync 期望集装配：启用中的 DB 行 → ChannelSpec（凭证解密进
// NewChannel 闭包；缺失/解密失败→占位失败通道，错误显形不静默丢）。
func (s *ImSvc) DesiredSpecs(ctx context.Context) ([]im.ChannelSpec, error) {
	rows, err := repo.ListImChannels(ctx, s.db)
	if err != nil {
		return nil, err
	}
	specs := make([]im.ChannelSpec, 0, len(rows))
	for _, r := range rows {
		if !r.Enabled {
			continue
		}
		spec := im.ChannelSpec{
			ID: r.Slug, Kind: r.Kind, Rev: r.UpdatedAt.UnixNano(),
			Defaults: im.ChannelDefaults{Entry: r.Entry, Host: r.Host, Expert: r.Expert, GroupRouting: r.GroupRouting, TeamID: r.TeamID},
		}
		if r.Kind == "lark" {
			appID, appSecret, reason := s.decryptLarkFields(ctx, r.CredentialRef)
			spec.NewChannel = func() im.Channel {
				if reason != "" {
					return im.NewFailedChannel(r.Slug, "lark", reason)
				}
				return im.NewLarkChannel(r.Slug, appID, appSecret)
			}
		} else if r.Kind == "wecom" {
			// 企微智能机器人回调通道（批次一百零一）：凭证五字段（回调 token/aes_key +
			// 应用消息 corp_id/corp_secret/agent_id）。
			token, aesKey, corpID, corpSecret, agentID, reason := s.decryptWecomFields(ctx, r.CredentialRef)
			spec.NewChannel = func() im.Channel {
				if reason != "" {
					return im.NewFailedChannel(r.Slug, "wecom", reason)
				}
				return im.NewWecomChannel(r.Slug, token, aesKey, corpID, corpSecret, agentID)
			}
		} else if r.Kind == "dingtalk" {
			// 钉钉 Stream 通道（批次九十九）：凭证双字段 client_id/client_secret 与
			// lark 同构（decryptLarkFields 复用，仅键名不同）。
			clientID, clientSecret, reason := s.decryptDingTalkFields(ctx, r.CredentialRef)
			spec.NewChannel = func() im.Channel {
				if reason != "" {
					return im.NewFailedChannel(r.Slug, "dingtalk", reason)
				}
				return im.NewDingTalkChannel(r.Slug, clientID, clientSecret)
			}
		} else {
			spec.NewChannel = func() im.Channel {
				return im.NewFailedChannel(r.Slug, r.Kind, "kind 无实现")
			}
		}
		specs = append(specs, spec)
	}
	return specs, nil
}

// decryptWecomFields 企微凭证五字段解密（批次一百零一；闭包捕获同 decryptLarkFields）。
func (s *ImSvc) decryptWecomFields(ctx context.Context, ref string) (token, aesKey, corpID, corpSecret, agentID, reason string) {
	if ref == "" {
		return "", "", "", "", "", "未绑定凭证（credential_ref 为空）"
	}
	cred, err := s.creds.Get(ctx, ref)
	if err != nil {
		return "", "", "", "", "", fmt.Sprintf("凭证实例 %q 不存在", ref)
	}
	fields, err := s.creds.DecryptFields(ctx, cred)
	if err != nil {
		return "", "", "", "", "", fmt.Sprintf("凭证 %q 解密失败: %v", ref, err)
	}
	return fields["token"], fields["encoding_aes_key"], fields["corp_id"], fields["corp_secret"], fields["agent_id"], ""
}

// decryptDingTalkFields 钉钉凭证解密（批次九十九；闭包捕获同 decryptLarkFields）。
func (s *ImSvc) decryptDingTalkFields(ctx context.Context, ref string) (clientID, clientSecret, reason string) {
	if ref == "" {
		return "", "", "未绑定凭证（credential_ref 为空）"
	}
	cred, err := s.creds.Get(ctx, ref)
	if err != nil {
		return "", "", fmt.Sprintf("凭证实例 %q 不存在", ref)
	}
	fields, err := s.creds.DecryptFields(ctx, cred)
	if err != nil {
		return "", "", fmt.Sprintf("凭证 %q 解密失败: %v", ref, err)
	}
	return fields["client_id"], fields["client_secret"], ""
}

// decryptLarkFields 凭证解密（闭包捕获；失败转 reason 文案——不中断其他通道装配）。
func (s *ImSvc) decryptLarkFields(ctx context.Context, ref string) (appID, appSecret, reason string) {
	if ref == "" {
		return "", "", "未绑定凭证（credential_ref 为空）"
	}
	cred, err := s.creds.Get(ctx, ref)
	if err != nil {
		return "", "", fmt.Sprintf("凭证实例 %q 不存在", ref)
	}
	fields, err := s.creds.DecryptFields(ctx, cred)
	if err != nil {
		return "", "", fmt.Sprintf("凭证 %q 解密失败: %v", ref, err)
	}
	return fields["app_id"], fields["app_secret"], ""
}

// SyncFromConf yaml im.channels 一次性幂等 seed（批次九十三兼容迁移）：slug 不存在
// 才插（source=conf）；env 凭证双非空 → 自动建 conf-<slug> 凭证实例（值密封）并挂
// 引用（215 升级零操作无感迁移），env 空 → 落库 disabled 等补凭证。loopback 与
// 未知 kind 不入库（前者 conf 旧路径装配，后者照旧告警跳过）。
func (s *ImSvc) SyncFromConf(ctx context.Context, channels []conf.IMChannel) {
	for _, ch := range channels {
		if ch.Kind != "lark" {
			continue
		}
		if _, err := repo.GetImChannelBySlug(ctx, s.db, ch.ID); err == nil {
			continue // 已存在（二次启动/用户已接管）：幂等跳过——conf 后续修改不再生效
		}
		credRef := ""
		enabled := ch.Enabled
		appID, appSecret := os.Getenv(ch.AppIDEnv), os.Getenv(ch.AppSecretEnv)
		if ch.AppIDEnv != "" && ch.AppSecretEnv != "" && appID != "" && appSecret != "" {
			credName := "conf-" + ch.ID
			if _, err := s.creds.Get(ctx, credName); err != nil {
				if _, cerr := s.creds.Create(ctx, "lark", credName,
					map[string]string{"app_id": appID, "app_secret": appSecret}, nil, "", "", ""); cerr != nil { // 批次九十四 Create 扩 scope/team/creator 三参（机器搬家=global）
					fmt.Printf("[im] conf 通道 %s 凭证搬家失败: %v（落库为 disabled 待补）\n", ch.ID, cerr)
					enabled = false
				} else {
					credRef = credName
				}
			} else {
				credRef = credName // 同名实例已在（重复 seed）：直接挂引用
			}
		} else {
			enabled = false // env 展不开：待补凭证（页面显形引导）
		}
		row := &model.ImChannel{
			Slug: ch.ID, Kind: ch.Kind, Enabled: enabled,
			Expert: ch.Expert, Entry: defaultStr(ch.Entry, "incident"), Host: defaultStr(ch.Host, "localhost"),
			GroupRouting: ch.GroupRouting, CredentialRef: credRef, Source: "conf",
		}
		if err := repo.CreateImChannel(ctx, s.db, row); err != nil {
			fmt.Printf("[im] conf 通道 %s seed 失败: %v\n", ch.ID, err)
			continue
		}
		fmt.Printf("[im] conf 通道 %s 已 seed 入库（source=conf；后续配置改动以控制台为准）\n", ch.ID)
	}
}

// defaultStr 空值兜底。
func defaultStr(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

// WecomCallbackChannel 企微回调通道查找（批次一百零一；biz 回调 handler 消费——
// 不存在/类型不符=nil→handler 404）。
func (s *ImSvc) WecomCallbackChannel(slug string) im.WecomCallbackChannel {
	if s.manager == nil {
		return nil
	}
	return s.manager.CallbackChannel(slug)
}
