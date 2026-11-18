// 市场浏览与按名安装（批598 A 段，spec 2026-11-18-plugin-market-phase2-design §2）：
//
//	MarketList/MarketCatalog  hub 索引 × 本机登记态合并视图（取件经 markettool
//	FetchHubBundle；TTL 缓存见批599 B——缺省禁用，conf market.cache_ttl 显式启用）；
//	MarketInstall             hub 包按名安装 → 复用 Install 原子管线（staging→预检→
//	rename→reload→登记→审计→知识同步）与既有披露闸（TOFU 指纹空=首装信任、
//	缺前提即拒、破坏性工具授权即拒——前端披露闭环复用，无需新通道）；
//	MarketUpgrade             市场在线升级（批599 A）→ 复用 Upgrade 原子管线（旧版
//	进 _trash 可回滚；闸门与手工升级同一套，allow_destructive_tools 通道成对）。
//
// 取件事实单源=internal/markettool 导出层（FetchHubBundle/CatalogFromBundle/
// PreparePackFromHub）；hub 来源经 SetMarketSource 注入（run.go 装配从 conf
// market.hub_url/market.ref 读，service 不 import conf——同 SetReload 形态纪律）。
// 来源缺省官方 hub（markettool.DefaultHubURL），来源可为本地目录（沙盘/e2e，
// resolveBundle 本地路径透传不 clone）。
package plugin

import (
	"context"
	"strings"

	"git.enjoye.top/enjoydream/bianque/internal/markettool"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// MarketEntry 市场目录行（hub 索引 × 本机登记态合并视图；json tags 供调试/日志面）。
type MarketEntry struct {
	Name        string   `json:"name"`
	Version     string   `json:"version,omitempty"`
	APIVersion  int      `json:"api_version"`
	Description string   `json:"description,omitempty"`
	Path        string   `json:"path"`
	Experts     []string `json:"experts"`
	Skills      int      `json:"skills"`
	Changes     int      `json:"changes"`
	Chain       bool     `json:"chain"`
	// RequiresCredentials 包声明凭证类型清单（批601：市场卡片「需凭证」徽标数据面）。
	RequiresCredentials []string `json:"requires_credentials,omitempty"`
	// UserConfig 包声明 user_config 项数（批601：「可配置」徽标数据面；0=未声明）。
	UserConfig int `json:"user_config,omitempty"`
	// Installed/InstalledVersion 本机登记态（bq_plugin；按名对齐）。
	Installed        bool   `json:"installed"`
	InstalledVersion string `json:"installed_version,omitempty"`
	// VersionStale 已装且与 hub 版本不同（「可升级」徽标的判定面；无 semver
	// 承诺——版本串不可比方向，与 bq-markettool outdated 的 diffNote 同口径不冒充判断）。
	VersionStale bool `json:"version_stale"`
}

// MarketCatalog 市场页整页视图（单次取件：条目 + 展示元数据；handler 直接映射 IDL）。
type MarketCatalog struct {
	// HubURL 本次目录的实际来源（conf 注入值或缺省官方 hub；展示面）。
	HubURL string `json:"hub_url"`
	// GeneratedAt index.json 的 generated_at（hub index-gen 生成时间；读不到=空）。
	GeneratedAt string        `json:"generated_at,omitempty"`
	Entries     []MarketEntry `json:"entries"`
}

// SetMarketSource 注入市场来源（run.go 装配；hubURL 空=缺省官方 hub——缺省常量
// 单源在 markettool.DefaultHubURL，装配根补缺省而非 conf 引 markettool）。
func (s *PluginSvc) SetMarketSource(hubURL, hubRef string) {
	hubURL = strings.TrimSpace(hubURL)
	if hubURL == "" {
		hubURL = markettool.DefaultHubURL
	}
	s.hubURL = hubURL
	s.hubRef = strings.TrimSpace(hubRef)
}

// MarketList 市场目录条目（含本机登记态徽标）。
func (s *PluginSvc) MarketList(ctx context.Context) ([]MarketEntry, error) {
	cat, err := s.MarketCatalog(ctx)
	if err != nil {
		return nil, err
	}
	return cat.Entries, nil
}

// MarketCatalog 市场页整页视图（MarketList 的超集：附带 hub 展示元数据；单次取件）。
// 取件失败原样返回 error（clone/索引问题；handler 层 500 带原因——降级展示假空列表
// 会把「市场不可用」伪装成「市场是空的」，比报错更贵）。
func (s *PluginSvc) MarketCatalog(ctx context.Context) (*MarketCatalog, error) {
	bundle, cleanup, err := markettool.FetchHubBundle(s.hubURL, s.hubRef)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	entries, err := markettool.CatalogFromBundle(bundle)
	if err != nil {
		return nil, err
	}
	rows, err := repo.ListPlugins(ctx, s.db)
	if err != nil {
		return nil, err
	}
	installed := make(map[string]model.Plugin, len(rows))
	for _, r := range rows {
		installed[r.Name] = r
	}
	out := &MarketCatalog{HubURL: s.hubURL, GeneratedAt: markettool.HubGeneratedAt(bundle),
		Entries: make([]MarketEntry, 0, len(entries))}
	for _, e := range entries {
		me := MarketEntry{Name: e.Name, Version: e.Version, APIVersion: e.APIVersion,
			Description: e.Description, Path: e.Path, Experts: e.Experts,
			Skills: e.Skills, Changes: e.Changes, Chain: e.Chain,
			RequiresCredentials: e.RequiresCredentials, UserConfig: e.UserConfig}
		if row, ok := installed[e.Name]; ok {
			me.Installed = true
			me.InstalledVersion = row.Version
			me.VersionStale = row.Version != e.Version
		}
		out.Entries = append(out.Entries, me)
	}
	return out, nil
}

// MarketInstall 按名安装 hub 包：备 staging（索引查包→拷贝→provenance 落账）→
// 复用 Install 原子管线。预期闸门与手工 bundle 安装完全一致：
//
//	TOFU（expectedFingerprint 空=首装信任，市场源无预知哈希可比）、缺前提即拒
//	（allow_missing_deps=false）、破坏性工具授权即拒（allowDestructiveTools 缺省 false，
//	前端披露确认后带标志重试——与手工安装同一闭环）
//	——三者共同构成「从市场一键装」与「手工 bundle 安装」同一披露闭环，前端复用
//	既有披露 UI，无需新授权通道。同名已存在即拒（升级走既有 upgrade 端点）。
func (s *PluginSvc) MarketInstall(ctx context.Context, name string, allowDestructiveTools bool, operator string) (*PluginAdminView, error) {
	staging, cleanup, err := markettool.PreparePackFromHub(s.hubURL, s.hubRef, name)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	// 审计 source 记 hub 来源（staging 临时路径装完即清，死路径回答不了「从哪来」；
	// provenance.json 已随包落账 base_url/resolved_ref/resolved_commit 供机读面）。
	src := s.hubURL
	if s.hubRef != "" {
		src = s.hubURL + "@" + s.hubRef
	}
	return s.installFrom(ctx, staging, src, "", false, allowDestructiveTools, operator)
}

// MarketUpgrade 市场在线升级（批599 A）：备 staging（索引查包→拷贝→provenance 落账）→
// 复用 Upgrade 原子管线（旧版进 experts/_trash 可回滚、保留 Disabled/InstalledAt、
// reload 失败自动还原；core→market 接管闸门与手工升级同一套）。预期闸门与手工
// bundle 升级完全一致：
//
//	api_version 契约门禁（与 reload 严格相等门同判据提前拒）、缺前提即拒
//	（allow_missing_deps=false，市场通道不暴露强装开关——同 MarketInstall）、
//	破坏性工具授权即拒（allowDestructiveTools 缺省 false，前端披露确认后带标志
//	重试——与手工升级同一闭环）
//	——披露闭环纪律（批598 实弹）：闸门词面↔req 字段↔服务面透传三件套成对，
//	新升级端点带同款 allow_destructive_tools 通道。未登记包 = 拒绝并指路 install
//	（Upgrade 既有语义）；同名不同版 hub 条目可直接升，无「版本相同再升」拦截
//	（Upgrade 不比版本号，重升=原位替换，旧版照常进 _trash——幂等语义如实）。
func (s *PluginSvc) MarketUpgrade(ctx context.Context, name string, allowDestructiveTools bool, operator string) (*PluginAdminView, error) {
	staging, cleanup, err := markettool.PreparePackFromHub(s.hubURL, s.hubRef, name)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	// 审计 source 记 hub 来源（形态照 MarketInstall——staging 临时路径升完即清；
	// provenance.json 已随包落账 base_url/resolved_ref/resolved_commit 供机读面）。
	src := s.hubURL
	if s.hubRef != "" {
		src = s.hubURL + "@" + s.hubRef
	}
	return s.upgradeFrom(ctx, name, staging, src, "", false, allowDestructiveTools, operator)
}
