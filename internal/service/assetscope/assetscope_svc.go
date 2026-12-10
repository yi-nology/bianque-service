// 用户资产作用域服务（批次六百二十六）：按用户启停插件（包/专家/MCP/技能）。
//
// 语义单源见 spec docs/superpowers/specs/2026-11-20-per-user-asset-scope-design.md：
// 有效可用 = 全局启用 ∧ 未被管理员禁用（天花板）∧ 未被本人禁用（自助收窄）。
// 两层都是**黑名单**（缺省全允许），所以"用户只能在天花板剩余集内再关"是构造性保证
// ——不存在"用户把管理员关掉的东西打开"的路径。
//
// 判定面在引擎：本服务只负责解析（读两层 + 包级展开 + 锁定校验）与视图/写面。
// 解析结果（*agents.AssetScope）由调度器挂进轮次 ctx，runner/intent 从 ctx 读。
//
// 依赖注入纪律（service 不 import 装配面）：包目录与 MCP 有效视图都是 provider 函数
// （run.go 注入）——包目录的真相在 PluginSvc（登记 × 磁盘）、MCP 的真相在有效配置
// 视图，本服务不自行扫盘/读 conf。
package assetscope

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/oekit/pkg/canon"
	"github.com/oekit/pkg/slicex"
	"sync"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/audit"
)

// ErrNoUser 未登录/匿名/机器身份没有"本人可用面"可读写（写面 400）。
var ErrNoUser = errors.New("该身份没有用户资产作用域")

// ErrUnknownAsset 键不在当前资产目录里（拼错/已卸载——写面 400，拒绝静默存无用行）。
var ErrUnknownAsset = errors.New("未知资产")

// ErrUnknownUser 管理员写天花板时目标账号不存在（批 680；拼错/已删除一律拒，
// 防幽灵行在之后同名账号注册时生效）。
var ErrUnknownUser = errors.New("目标用户不存在")

// ErrLockedAsset 基座锁定项不可停用（平台执行链必需或 _shared 平台骨架）。
var ErrLockedAsset = errors.New("基座锁定资产不可停用")

// Sets 一层的禁用集（四类资产的稳定键）。
type Sets struct {
	Packs   []string
	Experts []string
	MCPs    []string
	Skills  []string
}

// Empty 无禁用项。
func (s Sets) Empty() bool {
	return len(s.Packs) == 0 && len(s.Experts) == 0 && len(s.MCPs) == 0 && len(s.Skills) == 0
}

// PackInfo 包目录条目（run.go 从 PluginSvc.List 适配；Disabled=全局包级停用）。
type PackInfo struct {
	Name        string
	Description string
	Disabled    bool
}

// MCPInfo MCP 有效视图条目（run.go 从 inventory 有效视图适配；Enabled=配置启用 ∧
// 运行时未禁用；Pack=声明来源包，空=conf 原生条目）。
type MCPInfo struct {
	Name    string
	Pack    string
	Enabled bool
}

// Item 单个资产的可用面视图项（控制台一页渲染 + 悬停解释的来源）。
type Item struct {
	Kind             string `json:"kind"`
	Key              string `json:"key"`
	Label            string `json:"label"`
	Pack             string `json:"pack,omitempty"`
	GlobalEnabled    bool   `json:"global_enabled"`
	AdminDenied      bool   `json:"admin_denied"`
	SelfDisabled     bool   `json:"self_disabled"`
	Locked           bool   `json:"locked"`
	EffectiveEnabled bool   `json:"effective_enabled"`
}

// Surface 四类资产的作用域视图（固定分组顺序：包/专家/MCP/技能）。
type Surface struct {
	Packs   []Item `json:"packs"`
	Experts []Item `json:"experts"`
	MCPs    []Item `json:"mcps"`
	Skills  []Item `json:"skills"`
}

// Svc 用户资产作用域服务。
type Svc struct {
	db    *gorm.DB
	store *agents.SnapshotStore
	audit *audit.AuditSvc

	mu    sync.RWMutex
	packs func(ctx context.Context) ([]PackInfo, error)
	mcps  func(ctx context.Context) ([]MCPInfo, error)
}

// New 构造（provider 经 SetPackProvider/SetMCPProvider 注入；audit 经 SetAudit）。
func New(db *gorm.DB, store *agents.SnapshotStore) *Svc {
	return &Svc{db: db, store: store}
}

// SetAudit 注入管理操作审计（nil=no-op）。
func (s *Svc) SetAudit(a *audit.AuditSvc) { s.audit = a }

// SetPackProvider 注入包目录（PluginSvc.List 适配；nil=回落快照 Metas——单测/极简部署）。
func (s *Svc) SetPackProvider(fn func(ctx context.Context) ([]PackInfo, error)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.packs = fn
}

// SetMCPProvider 注入 MCP 有效视图（nil=MCP 面无校验/无视图项）。
func (s *Svc) SetMCPProvider(fn func(ctx context.Context) ([]MCPInfo, error)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.mcps = fn
}

// ── 解析（引擎判定面）──

// Resolve 解析用户有效禁用集（两层合并 + 包级展开）。
//
// 空用户名 / 机器身份 ⇒ nil（无作用域=全可用，与存量行为一致）。DB 错误上抛——
// 调用方（run.go 注入缝）fail-open 为空作用域并 WARN，不让偏好存储抖动掐死会话
// （本能力是测试隔离面，不是安全边界）。
func (s *Svc) Resolve(ctx context.Context, username string) (*agents.AssetScope, error) {
	if !humanUser(username) {
		return nil, nil
	}
	rows, err := repo.ListUserAssetToggles(ctx, s.db, username)
	if err != nil {
		return nil, err
	}
	return s.scopeFromRows(ctx, rows), nil
}

// humanUser 是否有"本人可用面"的身份（空/机器前缀=没有）。
func humanUser(username string) bool {
	u := strings.TrimSpace(username)
	return u != "" && !model.IsMachineCreator(u)
}

// requireUser 管理员天花板写面的目标存在性校验（批 680）：拼错/已删除的用户名不得
// 静默落行（否则之后同名账号注册即继承一套看不见的禁用/天花板）。
func (s *Svc) requireUser(ctx context.Context, username string) error {
	if _, err := repo.GetUserByUsername(ctx, s.db, username); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return fmt.Errorf("%w: %q", ErrUnknownUser, username)
		}
		return err
	}
	return nil
}

// scopeFromRows 两层行 → 有效作用域（union + 包级展开）。
func (s *Svc) scopeFromRows(ctx context.Context, rows []model.UserAssetToggle) *agents.AssetScope {
	sets := Sets{}
	for _, r := range rows {
		if !r.Disabled {
			continue
		}
		switch r.Kind {
		case model.AssetKindPack:
			sets.Packs = append(sets.Packs, r.AssetKey)
		case model.AssetKindExpert:
			sets.Experts = append(sets.Experts, r.AssetKey)
		case model.AssetKindMCP:
			sets.MCPs = append(sets.MCPs, r.AssetKey)
		case model.AssetKindSkill:
			sets.Skills = append(sets.Skills, r.AssetKey)
		}
	}
	if sets.Empty() {
		return nil
	}
	sc := &agents.AssetScope{
		Packs:   toSet(sets.Packs),
		Experts: toSet(sets.Experts),
		Skills:  toSet(sets.Skills),
		MCPs:    toSet(sets.MCPs),
		Chains:  map[string]bool{},
	}
	s.applyPackExpansion(ctx, sc)
	return sc
}

// applyPackExpansion 关包 ⇒ 包内专家/技能/内置链/声明 MCP 一并不可用（派生，不另维护清单）。
func (s *Svc) applyPackExpansion(ctx context.Context, sc *agents.AssetScope) {
	if sc == nil || len(sc.Packs) == 0 {
		return
	}
	if snap := s.store.Load(); snap != nil {
		for _, m := range snap.Metas {
			if !sc.Packs[m.Name] {
				continue
			}
			for _, slug := range m.Experts {
				sc.Experts[slug] = true
			}
			for _, sk := range m.Skills {
				sc.Skills[sk] = true
			}
		}
		// 包声明的内置链（批 680）：链不是独立可勾选资产，随包派生禁用——否则用户
		// 关了包，工作流页仍能绑定/触发该链，跑到步骤才被 skip（半残报告）。
		for slug, c := range snap.Chains {
			if c == nil {
				continue
			}
			if pack := c.Pack(); pack != "" && sc.Packs[pack] {
				sc.Chains[slug] = true
			}
		}
	}
	if mcps, err := s.mcpCatalog(ctx); err == nil {
		for _, m := range mcps {
			if m.Pack != "" && sc.Packs[m.Pack] {
				sc.MCPs[m.Name] = true
			}
		}
	}
}

// ── 视图 ──

// Surface 某用户的作用域视图（含两层状态与锁定位；控制台内嵌开关/专页/天花板编辑器
// 共用同一份数据，避免三处各算一遍）。
func (s *Svc) Surface(ctx context.Context, username string) (*Surface, error) {
	out := &Surface{Packs: []Item{}, Experts: []Item{}, MCPs: []Item{}, Skills: []Item{}}
	admin, self := Sets{}, Sets{}
	if humanUser(username) {
		rows, err := repo.ListUserAssetToggles(ctx, s.db, username)
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			if !r.Disabled {
				continue
			}
			dst := &self
			if r.Layer == model.AssetLayerAdmin {
				dst = &admin
			}
			switch r.Kind {
			case model.AssetKindPack:
				dst.Packs = append(dst.Packs, r.AssetKey)
			case model.AssetKindExpert:
				dst.Experts = append(dst.Experts, r.AssetKey)
			case model.AssetKindMCP:
				dst.MCPs = append(dst.MCPs, r.AssetKey)
			case model.AssetKindSkill:
				dst.Skills = append(dst.Skills, r.AssetKey)
			}
		}
	}
	adminPacks, selfPacks := toSet(admin.Packs), toSet(self.Packs)
	adminExperts, selfExperts := toSet(admin.Experts), toSet(self.Experts)
	adminMCPs, selfMCPs := toSet(admin.MCPs), toSet(self.MCPs)
	adminSkills, selfSkills := toSet(admin.Skills), toSet(self.Skills)

	snap := s.store.Load()
	var reg *agents.Registry
	if snap != nil {
		reg = snap.Reg
	}

	// ① 包（目录来自 provider；未注入回落快照 Metas）。
	packs, _ := s.packCatalog(ctx)
	metaOf := map[string]agents.PackMeta{}
	if snap != nil {
		for _, m := range snap.Metas {
			metaOf[m.Name] = m
		}
	}
	for _, p := range packs {
		locked := false
		if m, ok := metaOf[p.Name]; ok && reg != nil {
			for _, slug := range m.Experts {
				if def, ok := reg.Get(slug); ok && def.Locked() {
					locked = true
					break
				}
			}
		}
		adminDenied, selfDenied := adminPacks[p.Name], selfPacks[p.Name]
		global := !p.Disabled
		out.Packs = append(out.Packs, Item{Kind: model.AssetKindPack, Key: p.Name, Label: p.Name,
			GlobalEnabled: global, AdminDenied: adminDenied, SelfDisabled: selfDenied, Locked: locked,
			EffectiveEnabled: global && !adminDenied && !selfDenied && !locked})
	}

	// ② 专家（注册表在册 = 全局已装载；被全局停用的专家仍在册，由 Plug 标记）。
	if reg != nil {
		for _, slug := range reg.Slugs() {
			def, ok := reg.Get(slug)
			if !ok {
				continue
			}
			pack := reg.PackOf(slug)
			global := true
			if snap.Plug != nil {
				global = snap.Plug.Enabled(slug)
			}
			locked := def.Locked() || pack == "" || pack == "_shared"
			adminDenied := adminExperts[slug] || adminPacks[pack]
			selfDenied := selfExperts[slug] || selfPacks[pack]
			out.Experts = append(out.Experts, Item{Kind: model.AssetKindExpert, Key: slug, Label: def.Name,
				Pack: pack, GlobalEnabled: global, AdminDenied: adminDenied, SelfDisabled: selfDenied,
				Locked: locked, EffectiveEnabled: global && !adminDenied && !selfDenied && !locked})
		}
	}

	// ③ MCP（provider 未注入 = 未装配视图，返回空组而不是假条目）。
	mcps, _ := s.mcpCatalog(ctx)
	for _, m := range mcps {
		adminDenied := adminMCPs[m.Name] || (m.Pack != "" && adminPacks[m.Pack])
		selfDenied := selfMCPs[m.Name] || (m.Pack != "" && selfPacks[m.Pack])
		out.MCPs = append(out.MCPs, Item{Kind: model.AssetKindMCP, Key: m.Name, Label: m.Name,
			Pack: m.Pack, GlobalEnabled: m.Enabled, AdminDenied: adminDenied, SelfDisabled: selfDenied,
			EffectiveEnabled: m.Enabled && !adminDenied && !selfDenied})
	}

	// ④ 技能（全局无启停；包归属由装载期 PackMeta.Skills 反查）。
	if snap != nil && snap.Skills != nil {
		skillPack := map[string]string{}
		for _, m := range snap.Metas {
			for _, sk := range m.Skills {
				skillPack[sk] = m.Name
			}
		}
		for _, name := range snap.Skills.Names() {
			meta := snap.Skills.Describe(name)
			label := meta.Title
			if label == "" {
				label = name
			}
			pack := skillPack[name]
			adminDenied := adminSkills[name] || (pack != "" && adminPacks[pack])
			selfDenied := selfSkills[name] || (pack != "" && selfPacks[pack])
			out.Skills = append(out.Skills, Item{Kind: model.AssetKindSkill, Key: name, Label: label,
				Pack: pack, GlobalEnabled: true, AdminDenied: adminDenied, SelfDisabled: selfDenied,
				EffectiveEnabled: !adminDenied && !selfDenied})
		}
	}

	sortItems(out.Packs)
	sortItems(out.Experts)
	sortItems(out.MCPs)
	sortItems(out.Skills)
	return out, nil
}

// ── 写面 ──

// SetSelf 本人收窄（整层全量替换）。只能写 self 层——管理员层在 SetForUser。
func (s *Svc) SetSelf(ctx context.Context, username string, sets Sets) error {
	if !humanUser(username) {
		return ErrNoUser
	}
	if err := s.validate(ctx, sets); err != nil {
		return err
	}
	if err := repo.ReplaceUserAssetToggles(ctx, s.db, username, model.AssetLayerSelf, rowsOf(sets)); err != nil {
		return err
	}
	s.record(audit.AuditAssetScopeSelfSet, username, username, sets)
	return nil
}

// SetForUser 管理员天花板（整层全量替换；operator=操作者，用于审计）。
func (s *Svc) SetForUser(ctx context.Context, operator, username string, sets Sets) error {
	if !humanUser(username) {
		return ErrNoUser
	}
	if err := s.requireUser(ctx, username); err != nil {
		return err
	}
	if err := s.validate(ctx, sets); err != nil {
		return err
	}
	if err := repo.ReplaceUserAssetToggles(ctx, s.db, username, model.AssetLayerAdmin, rowsOf(sets)); err != nil {
		return err
	}
	s.record(audit.AuditAssetScopeAdminSet, operator, username, sets)
	return nil
}

// validate 键存在性 + 锁定项校验（两类拒绝必须区分：拼错 vs 不许关）。
func (s *Svc) validate(ctx context.Context, sets Sets) error {
	snap := s.store.Load()
	var reg *agents.Registry
	if snap != nil {
		reg = snap.Reg
	}

	// 包：必须在目录里；含锁定专家的包拒绝（关包会隐式停掉平台执行链成员）。
	packs, _ := s.packCatalog(ctx)
	knownPacks := map[string]bool{}
	for _, p := range packs {
		knownPacks[p.Name] = true
	}
	metaOf := map[string]agents.PackMeta{}
	if snap != nil {
		for _, m := range snap.Metas {
			metaOf[m.Name] = m
		}
	}
	for _, name := range dedupe(sets.Packs) {
		if !knownPacks[name] {
			return fmt.Errorf("%w: 包 %q 未登记", ErrUnknownAsset, name)
		}
		if m, ok := metaOf[name]; ok && reg != nil {
			for _, slug := range m.Experts {
				if def, ok := reg.Get(slug); ok && def.Locked() {
					return fmt.Errorf("%w: 包 %q 含平台执行链必需专家 %q", ErrLockedAsset, name, slug)
				}
			}
		}
	}

	// 专家：必须在册；pluggable:false 与 _shared 平台骨架拒绝。
	if reg != nil {
		for _, slug := range dedupe(sets.Experts) {
			def, ok := reg.Get(slug)
			if !ok {
				return fmt.Errorf("%w: 专家 %q 未注册", ErrUnknownAsset, slug)
			}
			if def.Locked() || reg.PackOf(slug) == "" || reg.PackOf(slug) == "_shared" {
				return fmt.Errorf("%w: 专家 %q 是平台骨架或基座锁定项", ErrLockedAsset, slug)
			}
		}
	}

	// 技能：必须在库；无全局启停概念（包归属的校验在包层）。
	if snap != nil && snap.Skills != nil {
		for _, name := range dedupe(sets.Skills) {
			if !snap.Skills.Has(name) {
				return fmt.Errorf("%w: 技能 %q 不在技能库", ErrUnknownAsset, name)
			}
		}
	}

	// MCP：provider 已装配则校验存在性（未装配=不校验，极简部署不堵写面）。
	if mcps, err := s.mcpCatalog(ctx); err == nil && len(mcps) > 0 {
		known := map[string]bool{}
		for _, m := range mcps {
			known[m.Name] = true
		}
		for _, name := range dedupe(sets.MCPs) {
			if !known[name] {
				return fmt.Errorf("%w: MCP server %q 不在有效视图", ErrUnknownAsset, name)
			}
		}
	}
	return nil
}

// ── 内部 ──

// packCatalog 包目录（provider 优先；未注入回落快照 Metas=仅全局已装载包）。
func (s *Svc) packCatalog(ctx context.Context) ([]PackInfo, error) {
	s.mu.RLock()
	fn := s.packs
	s.mu.RUnlock()
	if fn != nil {
		return fn(ctx)
	}
	snap := s.store.Load()
	if snap == nil {
		return nil, nil
	}
	out := make([]PackInfo, 0, len(snap.Metas))
	for _, m := range snap.Metas {
		out = append(out, PackInfo{Name: m.Name, Description: m.Description})
	}
	return out, nil
}

// mcpCatalog MCP 有效视图（未注入 = 空）。
func (s *Svc) mcpCatalog(ctx context.Context) ([]MCPInfo, error) {
	s.mu.RLock()
	fn := s.mcps
	s.mu.RUnlock()
	if fn == nil {
		return nil, nil
	}
	return fn(ctx)
}

// record 审计留痕（只记禁用键名集——值与资产内容不进永久留存面）。
func (s *Svc) record(action, actor, username string, sets Sets) {
	if s.audit == nil {
		return
	}
	s.audit.Record(audit.AuditEntry{
		Actor: actor, Action: action, ResourceType: "user", ResourceID: username,
		Detail: map[string]any{
			"packs":   dedupe(sets.Packs),
			"experts": dedupe(sets.Experts),
			"mcps":    dedupe(sets.MCPs),
			"skills":  dedupe(sets.Skills),
		},
	})
}

// rowsOf Sets → 仓储行（层/用户由仓储覆写；Disabled 同理）。
func rowsOf(sets Sets) []model.UserAssetToggle {
	var out []model.UserAssetToggle
	add := func(kind string, keys []string) {
		for _, k := range dedupe(keys) {
			out = append(out, model.UserAssetToggle{Kind: kind, AssetKey: k})
		}
	}
	add(model.AssetKindPack, sets.Packs)
	add(model.AssetKindExpert, sets.Experts)
	add(model.AssetKindMCP, sets.MCPs)
	add(model.AssetKindSkill, sets.Skills)
	return out
}

// toSet 切片 → 集合（去空/去重）。
func toSet(keys []string) map[string]bool {
	out := make(map[string]bool, len(keys))
	for _, k := range keys {
		if k = strings.TrimSpace(k); k != "" {
			out[k] = true
		}
	}
	return out
}

// dedupe 去空去重且保持字典序（审计/写面稳定输出）：
// Trim → 去空（slicex）→ 排序去重（canon.SortDedup），手写循环不再留存。
func dedupe(keys []string) []string {
	trimmed := slicex.Filter(slicex.Map(keys, strings.TrimSpace), func(s string) bool { return s != "" })
	return canon.SortDedup(trimmed)
}

// sortItems 稳定排序：先包归属再键（专家按包分组展示）。
func sortItems(items []Item) {
	sort.Slice(items, func(i, j int) bool {
		if items[i].Pack != items[j].Pack {
			return items[i].Pack < items[j].Pack
		}
		return items[i].Key < items[j].Key
	})
}
