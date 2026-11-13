// 专家插拔服务（平台化，spec §4/§5）：名册查询 / 页面启停 / 包目录重载。
// 单写者语义：SetEnabled 与 Reload 共用 mu 串行（视图读走 SnapshotStore 无锁），
// 消除「reload 读库→换视图窗口内写入丢失」竞态。启停落 DB 后以 DB 为准重建 Plugboard
// 整体原子换新——并发窗口内的写入不丢（重读而非增量改）。
package expert

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/conf"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/common"
	"git.enjoye.top/enjoydream/bianque/internal/service/content"
	"github.com/oagentkit/skillkit/lineage"
	akskill "github.com/oagentkit/skillkit/skill"
	skill "github.com/oagentkit/skillkit/skill"
	ekiterrors "github.com/oekit/pkg/errors"
	"github.com/yi-nology/agent-harness/eventbus"
	"gorm.io/gorm"
)

// Impact reload 前后的结构化影响项（进 reload 响应；warnings 仍保留人读摘要）。
// 别名住在**使用者**这边（expert），不留在 content/lineage.go——别名该跟着使用者走，
// 不是跟着文件位置走；否则用它的域被迫依赖定义它的域。
type Impact = lineage.Impact

// ErrLocked 基座锁定（页面 403）。
var ErrLocked = errors.New("expert locked")

// ExpertRow 名册行（handler 层视图转换的来源）。
type ExpertRow struct {
	Slug       string
	Name       string
	Pack       string
	Layer      string
	Kind       string
	Priority   string
	Group      string
	Keywords   []string
	Domain     []string
	Symptoms   []string
	RouteDesc  string
	Enabled    bool
	Locked     bool
	Extras     map[string]string
	Skills     []akskill.LibMeta   // 有效技能（覆盖感知：页面挂摘 > agent.yaml 基座）
	SkillRefs  []skill.Decl        // 文件基座结构化引用（版本区间/optional 随行下发，契约清单用）
	Grants     []string            // 授予的 MCP server（血缘边）
	GrantTools []ExpertGrantDetail // 工具级授权明细（批次三百二十五：server+allow 白名单）
	FileSkills []string            // 文件基座技能名（agent.yaml skills 原样）
	Overridden bool                // 是否存在页面挂摘覆盖
	ChainRefs  []string            // 引用本专家的链 slug（包链+启用自定义链；反向血缘，spec 2026-09-30-chain-skill-pin §4.2）
}

// ExpertGrantDetail 专家工具级授权明细（批次三百二十五）：agent.yaml tools 的
// allow 白名单随 server 展开——grants 只到 server 粒度，「具体能用哪些工具」此前
// 页面零可见。Unlimited 显式位=allow 空（全部工具），前端免猜空列表语义。
type ExpertGrantDetail struct {
	Server    string
	Tools     []string
	Unlimited bool
}

// ExpertSvc 专家插拔服务。
type ExpertSvc struct {
	db         *gorm.DB
	bus        *eventbus.Bus
	store      *agents.SnapshotStore
	expertsDir string
	maxDepth   int
	mcpServers map[string]conf.MCPServer     // 可选：requires_mcp 配置存在性警告
	credCheck  func(types []string) []string // 凭证类型前提检查器（凭证平面 P2；SetCredentialCheck 注入）
	credReload func() []string               // 凭证 pack 类型热替换（P3；SetCredentialReload 注入）
	lineage    *content.LineageHub           // 可选：血缘单源 + impact diff（测试/降级路径可为 nil）
	chainRefs  func() map[string][]string    // 链反向血缘（SetChainRefs 注入；nil=名册不显示）

	mu *sync.Mutex // 写操作串行（各服务独立锁——批次五十三曾试插件域共享受挫：
	// inventory 持锁调 reload/Resync 会与本锁自锁死锁；跨服务一致性由 DB 行级
	// upsert + 快照原子换新保证，原「各自为政」口径经裁定维持）
	rebuild      func(*agents.Snapshot) error    // main 注入：重建 Guard/Runner/Intent 并 Swap；nil=no-op（测试）
	mcpDeclsSink func(map[string]agents.MCPDecl) // 包声明 MCP 汇缝（批次一百八十七；SetMCPDeclsSink 注入）
}

// NewExpertSvc 构造。expertsDir/maxDepth 供 Reload 重扫目录用。
func NewExpertSvc(db *gorm.DB, bus *eventbus.Bus, store *agents.SnapshotStore, expertsDir string, maxDepth int) *ExpertSvc {
	return &ExpertSvc{db: db, bus: bus, store: store, expertsDir: expertsDir, maxDepth: maxDepth,
		mu: new(sync.Mutex)}
}

// SetLineageHub 注入血缘中枢（reload/Resync 重建；list API 单源读）。
func (s *ExpertSvc) SetLineageHub(h *content.LineageHub) { s.lineage = h }

// SetCredentialCheck 注入凭证类型前提检查器（凭证平面 P2）：入参=各包 requires_credentials
// 去重合集，返回其中「无 enabled 实例或类型未声明」的子集；nil=不检查（单测场景）。
func (s *ExpertSvc) SetCredentialCheck(fn func(types []string) []string) { s.credCheck = fn }

// PackRequiresCredentials 当前快照中各包的 requires_credentials 声明（凭证页 used_by 血缘用）。
func (s *ExpertSvc) PackRequiresCredentials() []agents.PackMeta {
	snap := s.store.Load()
	if snap == nil {
		return nil
	}
	return snap.Metas
}

// SetCredentialReload 注入凭证 pack 类型热替换（P3）：随 experts reload 重扫 <pack>/credentials/
// 并原子换 pack 面，返回警告并入 reload 警告清单；nil=不启用（单测场景）。
func (s *ExpertSvc) SetCredentialReload(fn func() []string) { s.credReload = fn }

// SetMCPConf 注入 mcp.servers 配置（reload 时做 requires_mcp 存在性警告）。
func (s *ExpertSvc) SetMCPConf(m map[string]conf.MCPServer) { s.mcpServers = m }

// SetMCPDeclsSink 注入包声明 MCP 汇缝（批次一百八十七）：reload 重扫出的声明面推给
// 组合根持有者（mcpState.decls）——装包后新 server 声明即刻可被治理面激活，无需重启；
// nil=不启用（单测/boot 路径 boot 直存）。
func (s *ExpertSvc) SetMCPDeclsSink(fn func(map[string]agents.MCPDecl)) { s.mcpDeclsSink = fn }

// mcpConf 未注入时返回空表（测试路径）。
func (s *ExpertSvc) mcpConf() map[string]conf.MCPServer {
	if s.mcpServers == nil {
		return map[string]conf.MCPServer{}
	}
	return s.mcpServers
}

// SetRebuild 注入引擎重建钩子（toggle/reload 换视图后同步重建 Guard/Runner/Intent）。
func (s *ExpertSvc) SetRebuild(fn func(*agents.Snapshot) error) { s.rebuild = fn }

// SetChainRefs 注入链反向血缘缝（expert slug → 引用它的链 slug 清单；生产=快照包链
// + chainsSvc 启用自定义链，run.go 装配——避免 service 互相直依；nil=名册不显示该行）。
func (s *ExpertSvc) SetChainRefs(fn func() map[string][]string) { s.chainRefs = fn }

// ExpertSoulRow 灵魂只读透出行（批次二百三十五「灵魂设定」，会话页答主卡消费）。
type ExpertSoulRow struct {
	Slug      string
	Name      string
	Soul      string // 平台灵魂段（引擎级全专家共享一段）
	Prompt    string // 专家角色 prompt 全文（kind=llm 才有；engine/flow 类为空）
	RouteDesc string // 路由描述一句话（未登记为空）
}

// Soul 灵魂+专家角色 prompt 只读透出：快照注册表一站式（Soul() 平台段 + Prompt(slug)
// 角色 + Table.BySlug 路由描述）。未知 slug 404；非 llm kind 的 Prompt 读失败按空串
// （engine/flow 节点无 prompt 资产是常态非错误）。
func (s *ExpertSvc) Soul(_ context.Context, slug string) (*ExpertSoulRow, error) {
	snap := s.store.Load()
	if snap == nil {
		return nil, fmt.Errorf("引擎快照未就绪")
	}
	def, ok := snap.Reg.Get(slug)
	if !ok {
		return nil, ekiterrors.NewNotFoundError(fmt.Sprintf("未注册的专家: %s", slug))
	}
	prompt, err := snap.Reg.Prompt(slug)
	if err != nil {
		prompt = "" // 非 llm kind 无 prompt 资产：空串而非错误
	}
	routeDesc := ""
	if e, ok := snap.Table.BySlug(slug); ok {
		routeDesc = e.RouteDesc
	}
	return &ExpertSoulRow{Slug: slug, Name: def.Name, Soul: snap.Reg.Soul(), Prompt: prompt, RouteDesc: routeDesc}, nil
}

// List 名册：注册表全量 + 路由元数据 + 启停态 + 锁标记 + 有效技能。排序（包名, slug）稳定。
func (s *ExpertSvc) List(ctx context.Context) ([]ExpertRow, []string, []akskill.LibMeta, error) {
	snap := s.store.Load()
	if snap == nil {
		return nil, nil, nil, fmt.Errorf("引擎快照未就绪")
	}
	allSkills := make([]akskill.LibMeta, 0, len(snap.Skills.Names()))
	for _, n := range snap.Skills.Names() {
		allSkills = append(allSkills, snap.Skills.Describe(n))
	}
	slices.SortFunc(allSkills, func(a, b akskill.LibMeta) int { return cmp.Compare(a.Name, b.Name) })
	var chainRefs map[string][]string
	if s.chainRefs != nil {
		chainRefs = s.chainRefs()
	}
	var out []ExpertRow
	for _, slug := range snap.Reg.Slugs() {
		def, _ := snap.Reg.Get(slug)
		row := ExpertRow{
			Slug: slug, Name: def.Name, Pack: snap.Reg.PackOf(slug),
			Layer: def.Layer, Kind: def.Kind, Enabled: snap.Plug.Enabled(slug), Locked: def.Locked(),
			Extras: def.Extras,
		}
		fileSkills := def.Skills
		effective := fileSkills
		if snap.SkillsOverride != nil {
			if list, ok := snap.SkillsOverride[slug]; ok {
				effective = list // 页面覆盖（含显式清空）
				row.Overridden = true
			}
		}
		row.FileSkills = fileSkills
		row.SkillRefs = def.SkillRefs
		for _, g := range def.Tools {
			row.Grants = append(row.Grants, g.Server)
			row.GrantTools = append(row.GrantTools, ExpertGrantDetail{
				Server: g.Server, Tools: g.Allow, Unlimited: len(g.Allow) == 0,
			})
		}
		slices.Sort(row.Grants)
		slices.SortFunc(row.GrantTools, func(a, b ExpertGrantDetail) int { return cmp.Compare(a.Server, b.Server) })
		for _, sn := range effective {
			row.Skills = append(row.Skills, snap.Skills.Describe(sn))
		}
		if e, ok := snap.Table.BySlug(slug); ok {
			row.Priority, row.Group = e.RoutePriority, e.RouteGroup
			row.Keywords, row.Domain, row.Symptoms = e.RouteKeywords, e.Domain, e.Symptoms
			row.RouteDesc = e.RouteDesc
		}
		row.ChainRefs = chainRefs[slug]
		out = append(out, row)
	}
	slices.SortFunc(out, func(a, b ExpertRow) int {
		if a.Pack != b.Pack {
			return cmp.Compare(a.Pack, b.Pack)
		}
		return cmp.Compare(a.Slug, b.Slug)
	})
	groups := []string{}
	seen := map[string]bool{}
	for _, e := range snap.Table.Entries() {
		if e.RouteGroup != "" && e.RouteGroup != "-" && !seen[e.RouteGroup] {
			seen[e.RouteGroup] = true
			groups = append(groups, e.RouteGroup)
		}
	}
	slices.Sort(groups)
	return out, groups, allSkills, nil
}

// EffectiveSkills 专家当前有效技能（覆盖感知；未知 slug 返回 404 错误）。
func (s *ExpertSvc) EffectiveSkills(slug string) ([]string, bool) {
	snap := s.store.Load()
	if snap == nil {
		return nil, false
	}
	def, ok := snap.Reg.Get(slug)
	if !ok {
		return nil, false
	}
	if snap.SkillsOverride != nil {
		if list, ok := snap.SkillsOverride[slug]; ok {
			return list, true
		}
	}
	return def.Skills, false
}

// SetEnabled 页面启停：落库 → 重读 DB 重建插拔视图 → 原子换快照 → 重建引擎 → 审计事件。
func (s *ExpertSvc) SetEnabled(ctx context.Context, slug string, enabled bool, operator string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	snap := s.store.Load()
	if snap == nil {
		return fmt.Errorf("引擎快照未就绪")
	}
	def, ok := snap.Reg.Get(slug)
	if !ok {
		return ekiterrors.NewNotFoundError(fmt.Sprintf("未注册的专家: %s", slug)) // 404 业务错误（mw.Fail 直映 HTTPCode）
	}
	if def.Locked() {
		return ErrLocked
	}
	if err := repo.UpsertExpertToggle(ctx, s.db, &model.ExpertToggle{
		Slug: slug, Disabled: !enabled, UpdatedBy: operator, UpdatedAt: time.Now(),
	}); err != nil {
		return fmt.Errorf("写插拔状态失败: %w", err)
	}
	if err := s.swapPlugLocked(snap); err != nil {
		return err
	}
	s.emit(eventbus.EventExpertToggled, "info", map[string]any{
		"slug": slug, "enabled": enabled, "operator": operator, "locked": false,
	})
	return nil
}

// Reload 重扫包目录 → 全量校验（结构 + 契约）→ 漂移清理 → 原子换快照 → 重建引擎。
// 校验失败原样返回错误（含逐条清单），旧快照继续服务（spec §7）。
// 返回人读 warnings 与结构化 impact diff（相对进程内上一份血缘；重启首帧无 diff 属预期）。
func (s *ExpertSvc) Reload(ctx context.Context) ([]string, []Impact, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	dirFS := os.DirFS(s.expertsDir)
	// 包级禁用（批次五十三市场运行时）：bq_plugin.disabled 的整包跳过加载。
	disabledNames, err := repo.ListDisabledPlugins(ctx, s.db)
	if err != nil {
		return nil, nil, fmt.Errorf("读包级禁用状态失败: %w", err)
	}
	disabled := make(map[string]bool, len(disabledNames))
	for _, n := range disabledNames {
		disabled[n] = true
	}
	// LoadExperts 单点装配组件流（注册表+路由表+技能库+契约清单+结构化诊断，
	// 对标 ZCode PluginLoadOutcome）；技能库/清单不再独立扫描。
	out, err := agents.LoadExperts(dirFS, s.maxDepth, agents.WithDisabledPacks(disabled))
	if err != nil {
		return nil, nil, fmt.Errorf("领域包校验失败（旧视图继续服务）: %w", err)
	}
	if s.mcpDeclsSink != nil {
		// lock-callback: safe 组合根装配为 `mcpState.decls.Store(d)`（原子存，无锁）——
		// 不取 expert.mu，也不回本服务任何带锁方法。
		s.mcpDeclsSink(out.MCPDecls) // 声明面跟活（磁盘已变即推——治理激活面不等后续装配步骤）
	}
	reg, tbl, metas, chains := out.Reg, out.Table, out.Metas, out.Chains
	skillLib, manifests := out.Skills, out.Manifests
	warns := out.Warnings()
	// 解耦 MVP：弃用窗口到期且仍被引用 → fail-fast（逼迁移）。
	usedSkills := common.CollectUsedSkills(reg)
	if expired := skillLib.DeprecatedExpiredInUse(usedSkills, time.Now()); len(expired) > 0 {
		slices.Sort(expired)
		return nil, nil, fmt.Errorf("技能弃用窗口已过且仍被引用: %s（请迁移后删除或延长 remove_after）",
			strings.Join(expired, ", "))
	}
	// Phase A/D 契约校验（失败级）：版本区间（挂摘覆盖整专家跳过）+ 包级环境前提。
	overridden := s.overriddenSlugs()
	if err := common.ValidateSkillRanges(reg, skillLib, overridden); err != nil {
		return nil, nil, fmt.Errorf("技能版本契约校验失败（旧视图继续服务）: %w", err)
	}
	depWarns, err := common.ValidatePackDeps(metas, skillLib, manifests, s.mcpConf())
	if err != nil {
		return nil, nil, fmt.Errorf("包依赖校验失败（旧视图继续服务）: %w", err)
	}
	warns = append(warns, depWarns...)
	// 凭证 pack 类型热替换（P3）：包 credentials/ 目录的类型随 reload 生效（警告并入）。
	if s.credReload != nil {
		// lock-callback: safe 组合根装配为 `credReg.ReloadPacks(...)`（凭证面独立锁）——
		// 不取 expert.mu；批次五十三撤销共享互斥后各服务锁互不相干。
		warns = append(warns, s.credReload()...)
	}
	// 凭证类型前提（凭证平面 P2）：包 requires_credentials 的类型当前无 enabled 实例 → 警告。
	// 检查器由 main 注入（凭证 Store 归凭证平面；不反构 ExpertSvc 依赖）。
	if s.credCheck != nil {
		// lock-callback: safe 组合根装配为 `credStore.MissingTypes(...)`（只读查询）——
		// 不取 expert.mu；技能级 requires_config 复用同一检查器，同口径同声明。
		var reqTypes []string
		seen := map[string]bool{}
		for _, m := range metas {
			for _, typ := range m.RequiresCredentials {
				if !seen[typ] {
					seen[typ] = true
					reqTypes = append(reqTypes, typ)
				}
			}
		}
		if missing := s.credCheck(reqTypes); len(missing) > 0 {
			slices.Sort(missing)
			warns = append(warns, fmt.Sprintf("包 requires_credentials 无 enabled 实例: %s（凭证页录入后重载消除）", strings.Join(missing, ", ")))
		}
	}
	// 警告级契约：requires_mcp server 配置存在性（MVP）、provides 重复（A）、manifest 对账（B）。
	for _, n := range skillLib.Names() {
		meta := skillLib.Describe(n)
		for _, dep := range meta.RequiresMCP {
			if _, ok := s.mcpConf()[dep.Server]; !ok {
				warns = append(warns, fmt.Sprintf("技能 %s requires_mcp server %q 未在 mcp.servers 配置", n, dep.Server))
			}
		}
	}
	warns = append(warns, common.ProvidesDupWarn(skillLib)...)
	// 技能级 requires_config（集成平面 P2）：声明类型缺 enabled 实例 → 警告（复用凭证检查器）。
	// 检查器每次调用即一次全量凭证查询，先收集全部声明类型一次问询，再按声明逐条判缺失。
	if s.credCheck != nil {
		var cfgTypes []string
		seenCfg := map[string]bool{}
		for _, n := range skillLib.Names() {
			for _, typ := range skillLib.Describe(n).RequiresConfig {
				if !seenCfg[typ] {
					seenCfg[typ] = true
					cfgTypes = append(cfgTypes, typ)
				}
			}
		}
		missingCfg := map[string]bool{}
		for _, typ := range s.credCheck(cfgTypes) {
			missingCfg[typ] = true
		}
		for _, n := range skillLib.Names() {
			for _, typ := range skillLib.Describe(n).RequiresConfig {
				if missingCfg[typ] {
					warns = append(warns, fmt.Sprintf("技能 %s requires_config 类型 %q 无 enabled 实例", n, typ))
				}
			}
		}
	}
	declared := make(map[string]bool, len(out.MCPDecls))
	for name := range out.MCPDecls { // 包声明 server：激活可选豁免（批次五十三）
		declared[name] = true
	}
	warns = append(warns, common.ReconcileToolContracts(reg, skillLib, manifests, s.mcpConf(), declared)...)
	// 漂移清理：卸载包残留的 toggle 行（重装同名包 = 重置启用，spec §4）。
	if err := repo.DeleteExpertTogglesNotIn(ctx, s.db, reg.Slugs()); err != nil {
		return warns, nil, fmt.Errorf("清理漂移插拔状态失败: %w", err)
	}
	next, err := s.buildNextLocked(&agents.Snapshot{Reg: reg, Table: tbl, Metas: metas, Chains: chains, Skills: skillLib})
	if err != nil {
		return warns, nil, err
	}
	// 血缘随提交更新（实弹审计 Critical）：先 Update 后 commit 的顺序在 rebuild 失败时
	// 让 Hub 新图与旧快照永久脱钩——used_by/granted_by 按新图反查旧资产，直到下一次成功
	// reload。改为提交成功后再更新；DiffLineage 用 BuildLineage(next) 与旧图对比，口径不变。
	impact := content.DiffLineage(s.lineage.Get(), content.BuildLineage(next, manifests))
	if err := s.commitLocked(next); err != nil {
		return warns, impact, err
	}
	s.lineage.Update(next, manifests)
	s.emit(eventbus.EventExpertsReloaded, "info", map[string]any{
		"packs": len(metas), "experts": len(reg.Slugs()), "warnings": len(warns), "impacts": len(impact),
	})
	return warns, impact, nil
}

// overriddenSlugs 当前 DB 中存在技能挂摘覆盖的专家 slug 集（契约校验豁免判定用）。
func (s *ExpertSvc) overriddenSlugs() map[string]bool {
	out := map[string]bool{}
	toggles, err := repo.ListExpertToggles(context.Background(), s.db)
	if err != nil {
		return out // 读失败按无覆盖处理：区间校验从严（fail 方向安全）
	}
	for _, t := range toggles {
		if len(t.SkillsOverride) > 0 {
			out[t.Slug] = true
		}
	}
	return out
}

// listToggles 当前插拔行（测试与漂移断言用）。
func (s *ExpertSvc) listToggles() ([]model.ExpertToggle, error) {
	return repo.ListExpertToggles(context.Background(), s.db)
}

// Count 当前注册专家数（reload 响应回显用）。
func (s *ExpertSvc) Count() int {
	snap := s.store.Load()
	if snap == nil {
		return 0
	}
	return len(snap.Reg.Slugs())
}

// Resync 以 DB 为准在当前快照资产上重建运行时视图（插拔/技能覆盖/MCP 禁用）并热替换。
// 导出给 InventorySvc：MCP 启停后共用同一重建路径（视图单一来源，不双写）。
// 批次二十八：buildNext→commit→lineage.Resync 三连与 swapPlugLocked 同一骨架，收敛复用。
func (s *ExpertSvc) Resync() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.swapPlugLocked(s.store.Load())
}

// buildNextLocked 以 DB 为准重建 Plugboard/技能覆盖/MCP 禁用集，返回待换入快照（不落 store；须持 mu）。
func (s *ExpertSvc) buildNextLocked(snap *agents.Snapshot) (*agents.Snapshot, error) {
	toggles, err := repo.ListExpertToggles(context.Background(), s.db)
	if err != nil {
		return nil, fmt.Errorf("读插拔状态失败: %w", err)
	}
	disabled := map[string]bool{}
	overrides := map[string][]string{}
	for _, t := range toggles {
		if t.Disabled {
			disabled[t.Slug] = true
		}
		if len(t.SkillsOverride) > 0 {
			var list []string
			if err := json.Unmarshal(t.SkillsOverride, &list); err != nil {
				return nil, fmt.Errorf("解析 %s 技能覆盖失败: %w", t.Slug, err)
			}
			overrides[t.Slug] = list
		}
	}
	// MCP 运行时禁用集（bq_mcp_toggle；同一 DB 视图重建路径，启停与插拔不互斥）
	mcpToggles, err := repo.ListMcpToggles(context.Background(), s.db)
	if err != nil {
		return nil, fmt.Errorf("读 MCP 启停状态失败: %w", err)
	}
	mcpDisabled := map[string]bool{}
	for _, t := range mcpToggles {
		if t.Disabled {
			mcpDisabled[t.Server] = true
		}
	}
	return &agents.Snapshot{Reg: snap.Reg, Table: snap.Table, Metas: snap.Metas, Skills: snap.Skills,
		Chains:         snap.Chains,
		SkillsOverride: overrides,
		MCPDisabled:    mcpDisabled,
		Plug:           agents.NewPlugboard(snap.Reg.Slugs(), disabled)}, nil
}

// commitLocked 原子换快照并触发引擎重建（须持 mu）。
func (s *ExpertSvc) commitLocked(next *agents.Snapshot) error {
	s.store.Store(next)
	if s.rebuild != nil {
		return s.rebuild(next)
	}
	return nil
}

// swapPlugLocked 重建视图 + 换快照（SetEnabled/SetExpertSkills 等原位换图路径；须持 mu）。
// 血缘 Resync 在提交成功后执行（同 Reload 脱钩防御）。
func (s *ExpertSvc) swapPlugLocked(snap *agents.Snapshot) error {
	next, err := s.buildNextLocked(snap)
	if err != nil {
		return err
	}
	if err := s.commitLocked(next); err != nil {
		return err
	}
	s.lineage.Resync(next)
	return nil
}

// ErrUnknownSkill 引用了技能库中不存在的技能（页面挂摘 400）。
var ErrUnknownSkill = errors.New("unknown skill")

// SetExpertSkills 页面技能挂摘：覆盖集写 DB（reset=true 清除覆盖回文件基座）→ 换快照 → 重建。
// 技能名须在技能库中存在；非法 slug 404；基座锁定同样允许挂摘（技能组合与启停是两个维度）。
func (s *ExpertSvc) SetExpertSkills(ctx context.Context, slug string, skillNames []string, reset bool, operator string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	snap := s.store.Load()
	if snap == nil {
		return fmt.Errorf("引擎快照未就绪")
	}
	if _, ok := snap.Reg.Get(slug); !ok {
		return ekiterrors.NewNotFoundError(fmt.Sprintf("未注册的专家: %s", slug))
	}
	if !reset {
		for _, sn := range skillNames {
			if !snap.Skills.Has(sn) {
				return fmt.Errorf("%w: %s", ErrUnknownSkill, sn)
			}
		}
	}
	row, err := repo.GetExpertToggle(ctx, s.db, slug)
	if err != nil || row == nil { // 未命中覆盖行：从零建（nil row 是合法返回，不是错误）
		row = &model.ExpertToggle{Slug: slug}
	}
	if reset {
		row.SkillsOverride = nil
	} else {
		raw, jerr := json.Marshal(skillNames)
		if jerr != nil {
			return jerr
		}
		row.SkillsOverride = raw
	}
	row.UpdatedAt = time.Now()
	row.UpdatedBy = operator
	if err := repo.UpsertExpertToggle(ctx, s.db, row); err != nil {
		return fmt.Errorf("写技能覆盖失败: %w", err)
	}
	if err := s.swapPlugLocked(snap); err != nil {
		return err
	}
	s.emit(eventbus.EventExpertToggled, "info", map[string]any{
		"slug": slug, "skills": skillNames, "reset": reset, "operator": operator, "kind": "skills",
	})
	return nil
}

// emit 系统级审计事件（无会话归属）：委托 PublishEvent 唯一出口（批次二十七收敛）。
func (s *ExpertSvc) emit(typ, level string, payload map[string]any) {
	common.PublishEvent(s.db, s.bus, "", "", nil, typ, level, payload, nil)
}
