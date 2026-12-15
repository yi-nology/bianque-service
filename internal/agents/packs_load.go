// 领域包装载主流程（自 packs.go 拆出）：LoadExperts 编排 + packLoader 分段（逐包/链合成/
// 技能校验/巡检映射/引用闭包）+ loadPack 及其 chain/analyzers 子段 + _shared def 装载。
package agents

import (
	"encoding/json"
	"errors"
	"io/fs"
	"net/url"
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"

	ekiterrors "github.com/oekit/pkg/errors"
	"github.com/oekit/pkg/pathx"

	ekitstringx "github.com/oekit/pkg/stringx"
	"gopkg.in/yaml.v3"

	"github.com/oagentkit/skillkit/pack"

	"git.enjoye.top/enjoydream/bianque/internal/skills"
)

// LoadExperts 扫描 experts 根（fsys）全量校验后构建组件流（fail-fast；批次五十三起
// 返回 LoadOutcome 容器：注册表+路由表+技能库+契约清单+结构化诊断单点装配——
// 对标 ZCode PluginLoadOutcome，service/engine 只消费容器不感知逐包解析）。
// 任何硬校验失败整体报错，旧快照不受影响；警告级问题落 Diag（诊断码协议）。
// 装载分段见 packLoader 各方法（本函数只保序编排）。
func LoadExperts(fsys fs.FS, maxDepth int, opts ...LoadOption) (*LoadOutcome, error) {
	o := &loadOpts{}
	for _, fn := range opts {
		fn(o)
	}
	// 技能库单源先行（批次五十三：引用存在性校验与运行时注入同一份扫描，
	// 收编原 collectSkillNames 双扫描）；重名/坏 frontmatter 在此 fail-fast。
	skillLib, err := skills.LoadFromFS(fsys)
	if err != nil {
		return nil, ekiterrors.Wrap(err, "技能库加载失败")
	}
	// 契约清单（Phase B）：`_shared/mcp/` 基线 + 各包 `mcp/` 覆盖。
	manifests, mWarns, err := pack.LoadToolManifests(fsys)
	if err != nil {
		return nil, ekiterrors.Wrap(err, "tool_manifest 加载失败")
	}
	// 包声明 MCP server（批次五十三）：`definition` 段（定义面；激活仍归 conf）。
	decls, dWarns, err := LoadMCPDecls(fsys)
	if err != nil {
		return nil, ekiterrors.Wrap(err, "MCP 声明加载失败")
	}
	out := &LoadOutcome{Skills: skillLib, Manifests: manifests, MCPDecls: decls}
	for _, w := range mWarns {
		out.Warn(DiagContractWarning, "", "%s", w)
	}
	for _, w := range dWarns {
		out.Warn(DiagContractWarning, "", "%s", w)
	}

	sharedRaw, err := fs.ReadFile(fsys, path.Join("_shared", "agents.yaml"))
	if err != nil {
		return nil, ekiterrors.Wrap(err, "读取 _shared/agents.yaml")
	}
	var shared struct {
		APIVersion       int             `yaml:"api_version"`
		RouteGroups      []string        `yaml:"route_groups"`
		DispatchDefaults *DispatchPolicy `yaml:"dispatch_defaults"`
	}
	if err := yaml.Unmarshal(sharedRaw, &shared); err != nil {
		return nil, ekiterrors.Wrap(err, "_shared/agents.yaml 解析")
	}
	if shared.APIVersion != PackAPIVersion {
		return nil, ekiterrors.Newf("_shared/agents.yaml api_version=%d 与平台 %d 不兼容", shared.APIVersion, PackAPIVersion)
	}

	dirs, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, err
	}
	var packs []string
	for _, d := range dirs {
		if d.IsDir() && !strings.HasPrefix(d.Name(), "_") {
			packs = append(packs, d.Name())
		}
	}
	// 包名字典序：跨包判定与条目排序都与文件系统遍历顺序无关（确定性排序契约）。
	sort.Strings(packs)

	l := newPackLoader()
	l.graphBudget = o.graphBudget
	if err := l.loadAllPacks(fsys, packs, o.disabledPacks); err != nil {
		return nil, err
	}
	knowledge, renderRules, err := l.loadAssets(fsys)
	if err != nil {
		return nil, err
	}
	// 平台级 def（_shared/）：scheduler/change-control/post-verify/链条成员等——不属于任何领域包。
	sharedDefs, sharedEntries, err := loadSharedDefs(fsys, l.packOf, l.kwOwner, l.dgs)
	if err != nil {
		return nil, err
	}
	l.defs = append(l.defs, sharedDefs...)
	l.entries = append(l.entries, sharedEntries...)
	// 写工具治理（fail-fast）：包声明 write_tools 的工具不得出现在任何 agent.yaml 的
	// tools.allow——写操作唯一通道是 changes kind=mcp_tool + 审批（P2）。
	if err := validateWriteToolGrants(l.defs, decls); err != nil {
		return nil, err
	}

	if err := l.synthesizeChainDefs(); err != nil {
		return nil, err
	}
	if err := l.checkChainSkills(out, skillLib); err != nil {
		return nil, err
	}
	l.grantAnalyzerSourceEdges()

	reg, err := NewRegistry(l.defs, maxDepth)
	if err != nil {
		return nil, err
	}
	reg.assets = fsys
	reg.packOf = l.packOf
	reg.renderRules = indexRenderRules(renderRules)
	reg.changes = l.changeDefs // 编目变更块（批次九十四）：包级禁用即整包不可见（构造期已过滤）
	if err := l.collectAnalyzerMaps(reg); err != nil {
		return nil, err
	}
	if err := l.resolveSkillRefs(skillLib); err != nil {
		return nil, err
	}
	if err := l.checkPromptAssets(fsys, reg); err != nil {
		return nil, err
	}

	// 注册即授权（平台化语义：路由登记即权限边，包作者免改平台文件）：主调度器
	//（layer=primary）dispatch_allow 自动并入全部路由条目 slug。静态最深链校验在
	// NewRegistry 已做——autoGrant 发生在其后，新增边全部指向叶子专家（depth+1），
	// 由 MaxDepth 闸门在运行时兜底。
	autoGrantPrimary(reg, l.entries)

	// 包链顶自动授予合议派发边（spec 2026-09-15-verdict-judge-design §7）：chains 此时已
	// 填充完毕、注册表已建——链顶 slug 追加对 verdict-judge 的边，Task 9 runPackChain
	// 合议接线依赖此边过 Guard。
	autoGrantVerdictJudge(reg, l.chains, l.dgs)

	// 引用闭包锁 + 平台执行链必需校验（spec §2.1）：消歧 target 不闭锁——闸门 2 对被禁
	// 分支跳过落 "*" 兜底已自洽（禁用=接受兜底语义，trace 留痕可查）；锁死它们会让
	// 「巡检 5 域禁 2 域」落空。
	if err := closureLock(reg, l.packOf, l.dgs); err != nil {
		return nil, err
	}

	// 治理硬规则（_shared/hard_rules.yaml，可选）：词面外置，调优不发版；缺文件用内置基座。
	hardRules, err := loadHardRules(fsys)
	if err != nil {
		return nil, err
	}
	// 输入标准化词表（_shared/term_map.yaml，可选）：口语→标准症状术语，缺文件=零归一。
	termMap, err := loadTermMap(fsys)
	if err != nil {
		return nil, err
	}
	// 平台灵魂段覆盖 + 环境事实速查（均可选外置；缺文件/纯注释=内置基座或不注入）。
	soulOverride, err := loadSoulOverride(fsys)
	if err != nil {
		return nil, err
	}
	envNotes, err := loadEnvNotes(fsys)
	if err != nil {
		return nil, err
	}

	tbl := &RoutingTable{Disambiguation: l.disamb, Agents: l.entries, HardRules: hardRules, TermMap: termMap, DispatchDefaults: shared.DispatchDefaults}
	built, err := ValidateAndBuild(tbl, reg, shared.RouteGroups, l.dgs)
	if err != nil {
		return nil, err
	}
	reg.routing = built // Routing() 消费方（patrolFlow 域裁剪）与旧装配路径同语义
	reg.soulOverride, reg.envNotes = soulOverride, envNotes
	// 禁用包的资产不进组件流：契约清单与 MCP 声明按归属包过滤（技能库为全局名字空间，
	// 被跨包引用的技能保持可用——共享库语义；无引用即惰性元数据，不注入任何专家）。
	if len(o.disabledPacks) > 0 {
		for server, m := range manifests {
			if o.disabledPacks[m.From] {
				delete(manifests, server)
			}
		}
		for server, d := range decls {
			if o.disabledPacks[d.Pack] {
				delete(decls, server)
			}
		}
	}
	out.Reg, out.Table, out.Metas, out.Chains = reg, built, l.metas, l.chains
	out.Knowledge = knowledge
	out.RenderRules = renderRules
	out.WriteTools = applyWriteTools(l.metas, decls)
	out.Diag = append(out.Diag, l.dgs.items...)
	return out, nil
}

// packLoader 装载累积器（LoadExperts 分段共享）：专家/路由/消歧/链/编目变更块与跨包
// 判重账本（关键词首登、消歧首登、变更块首登）——分段方法只读写本结构，编排顺序由
// LoadExperts 保序。
type packLoader struct {
	defs        []*AgentDef
	entries     []*RouteEntry
	disamb      []DisambigRule
	metas       []PackMeta
	chains      map[string]*ChainDef
	packOf      map[string]string
	kwOwner     map[string]kwFirst // 关键词/症状 → 首登（优先级+包）
	disambOwner map[string]string  // 消歧 keyword → 首登包
	changeOwner map[string]string  // 变更块 slug → 首登包（跨包唯一）
	changeDefs  map[string]*ChangeDef
	dgs         *diagSink
	// graphBudget 图模型校验预算（批次四百二十）：包链装载期与控制台保存期、
	// 引擎执行期共用同一份口径（零值=缺省常量）。
	graphBudget GraphBudget
}

// newPackLoader 构造装载累积器。
func newPackLoader() *packLoader {
	return &packLoader{
		chains:      map[string]*ChainDef{},
		packOf:      map[string]string{},
		kwOwner:     map[string]kwFirst{},
		disambOwner: map[string]string{},
		changeOwner: map[string]string{},
		changeDefs:  map[string]*ChangeDef{},
		dgs:         &diagSink{},
	}
}

// loadAllPacks 逐包装载（专家/路由/消歧/链/编目变更块；包级禁用整包跳过）。
func (l *packLoader) loadAllPacks(fsys fs.FS, packs []string, disabledPacks map[string]bool) error {
	for _, pack := range packs {
		if disabledPacks[pack] { // 包级禁用（bq_plugin.disabled）：整包跳过加载
			continue
		}
		meta, err := loadPack(fsys, pack, &l.defs, &l.entries, &l.disamb, l.graphBudget, l.packOf, l.kwOwner, l.disambOwner, l.dgs, &l.chains)
		if err != nil {
			return ekiterrors.Wrapf(err, "包 %s", pack)
		}
		l.metas = append(l.metas, *meta)
		// 编目变更块（批次九十四）：slug 跨包唯一（编目引用键全局名字空间）。
		cdefs, err := loadPackChanges(fsys, pack)
		if err != nil {
			return ekiterrors.Wrapf(err, "包 %s", pack)
		}
		for _, cd := range cdefs {
			if prev, dup := l.changeOwner[cd.Slug]; dup {
				return ekiterrors.Newf("变更块 slug %q 跨包重复（%s 与 %s）", cd.Slug, prev, pack)
			}
			l.changeOwner[cd.Slug] = pack
			l.changeDefs[cd.Slug] = cd
		}
	}
	return nil
}

// synthesizeChainDefs 链 → 合成 def（engine/flow，页面可插拔）+ 路由条目；步骤叶子跨包解析。
func (l *packLoader) synthesizeChainDefs() error {
	for slug, ch := range l.chains {
		if _, dup := l.packOf[slug]; dup {
			return ekiterrors.Newf("链 slug 与专家重复: %s", slug)
		}
		l.packOf[slug] = ch.pack
		pluggable := true
		// 链→步骤叶子的派发权限边（Guard 校验用）——统一遍历面：
		// 图模型下 ch.Steps 为空（单表示），按 Steps 取会**静默丢掉全部派发边**
		// ⇒ 链顶派发到叶子被 Guard 拒（not_allowed），且症状是「链跑不出专家」。
		allow := make([]string, 0, len(ch.Steps))
		for _, v := range chainNodeViews(ch) {
			if v.Type == "agent" && v.Agent != "" {
				allow = append(allow, v.Agent)
			}
		}
		l.defs = append(l.defs, &AgentDef{Slug: slug, Name: ch.Name, Layer: "flow", Kind: KindEngine,
			Pluggable: &pluggable, DispatchAllow: allow, baseDir: ch.Dir})
		entry := &RouteEntry{
			Slug: slug, RoutePriority: ch.RoutePriority, RouteGroup: ch.RouteGroup,
			RouteKeywords: ch.RouteKeywords, Symptoms: ch.Symptoms, RouteDesc: ch.RouteDesc,
			pack: ch.pack,
		}
		// 链路由词与专家同规则：跨包同层冲突失败/跨层警告（不能因链声明绕过冲突纪律）
		for _, kw := range append(slices.Clone(entry.RouteKeywords), entry.Symptoms...) {
			if err := registerRouteKeyword(l.kwOwner, kw, ch.pack, entry.RoutePriority, l.dgs); err != nil {
				return err
			}
		}
		l.entries = append(l.entries, entry)
	}
	return nil
}

// checkChainSkills 链钉技能联动校验（spec 2026-09-30-chain-skill-pin §2.2）：技能库先行构建，
// 此处全量 defs 已就位——存在性/版本=error fail-fast；未挂步骤专家文件基座技能集
// =warning 落 Diag（chain_skill_unattached）。链 slug 排序保证错误确定性。
func (l *packLoader) checkChainSkills(out *LoadOutcome, skillLib *skills.Library) error {
	if len(l.chains) == 0 {
		return nil
	}
	order := make([]string, 0, len(l.chains))
	for slug := range l.chains {
		order = append(order, slug)
	}
	sort.Strings(order)
	bySlug := make(map[string]*AgentDef, len(l.defs))
	for _, d := range l.defs {
		bySlug[d.Slug] = d
	}
	var skillErr error
	for _, slug := range order {
		if skillErr != nil {
			break
		}
		ch := l.chains[slug]
		for _, v := range chainNodeViews(ch) {
			if skillErr != nil || v.Skill == nil || v.Type != "agent" {
				continue
			}
			var attached []string
			if def := bySlug[v.Agent]; def != nil {
				attached = def.Skills
				if attached == nil {
					attached = []string{} // 专家在册但零技能=空集检查（nil 哨兵=专家不在册跳过）
				}
			}
			p := ChainSkillProblem(skillLib, attached, *v.Skill)
			if p == "" {
				continue
			}
			if strings.HasPrefix(p, "⚠ ") {
				out.Warn(DiagChainSkillUnattached, ch.pack, "链 %s 步骤 %s:%s", slug, v.Agent, strings.TrimPrefix(p, "⚠"))
			} else {
				skillErr = ekiterrors.Newf("链 %s 步骤 %s: %s", slug, v.Agent, p)
			}
		}
	}
	return skillErr
}

// grantAnalyzerSourceEdges A7 检查源适配器授权（注册即授权的对称面）：analyzerFirst 分区
// 采集的解释子步由巡检链顶派发——声明 k8sgpt 检查源的域自动获得 workflow/system-patrol →
// 本域权限边。未装包=零新边，存量拓扑逐字节不变。
func (l *packLoader) grantAnalyzerSourceEdges() {
	for i := range l.defs {
		if l.defs[i].Slug != "workflow/system-patrol" {
			continue
		}
		for _, m := range l.metas {
			for slug := range m.AnalyzerSources {
				if !slices.Contains(l.defs[i].DispatchAllow, slug) {
					l.defs[i].DispatchAllow = append(l.defs[i].DispatchAllow, slug)
				}
			}
		}
	}
}

// collectAnalyzerMaps A1 确定性巡检映射收集：域 slug → 检查器组（各包 analyzers.yaml 经
// meta 汇出）；组跨包唯一（findings 按组键归并回声明域），k8sgpt 适配器 v1 仅支持单域。
func (l *packLoader) collectAnalyzerMaps(reg *Registry) error {
	reg.analyzers = make(map[string][]string)
	reg.analyzerSource = make(map[string]string)
	groupOwner := map[string]string{} // 组 → 域 slug（跨包唯一：findings 按组键归并回声明域）
	k8sgptSources := 0                // k8sgpt 适配器 v1 单域映射：多域并存会全部记到 groups[0]
	for i := range l.metas {
		for slug, gs := range l.metas[i].AnalyzerMap {
			for _, g := range gs {
				if prev, dup := groupOwner[g]; dup {
					return ekiterrors.Newf("检查器组 %q 跨包重复声明（%s 与 %s）——组→域归并会串域", g, prev, slug)
				}
				groupOwner[g] = slug
			}
			reg.analyzers[slug] = gs
		}
		for slug, src := range l.metas[i].AnalyzerSources {
			if src == "k8sgpt" {
				k8sgptSources++
				if k8sgptSources > 1 {
					return ekiterrors.Newf("k8sgpt 检查源域多于一个（%s 等）——适配器 v1 仅支持单域", slug)
				}
			}
			reg.analyzerSource[slug] = src
		}
	}
	return nil
}

// resolveSkillRefs 技能引用解析（spec 技能解耦 + 完整版 Phase A）：def.SkillRefs 引用的
// 技能必须存在于技能库（批次五十三起与运行时注入同一份 Library 单源）；跨包引用合法
// （全局唯一名字空间）。optional 技能缺失 → 警告 + 从有效集（def.Skills）剔除，专家照常
// 装配；非 optional 缺失 → 失败（reload 400 旧视图继续）。版本区间求解在 service 层。
func (l *packLoader) resolveSkillRefs(skillLib *skills.Library) error {
	for _, def := range l.defs {
		refs := def.SkillRefs
		if len(refs) == 0 { // 直接构造（无 skills 键声明）的 def：名字列表即引用
			refs = make([]SkillRef, 0, len(def.Skills))
			for _, n := range def.Skills {
				refs = append(refs, SkillRef{Name: n})
			}
		}
		effective := make([]string, 0, len(refs))
		for _, ref := range refs {
			if skillLib.Has(ref.Name) {
				effective = append(effective, ref.Name)
				continue
			}
			if ref.Optional {
				l.dgs.warn(DiagSkillRefOptionalDropped, l.packOf[def.Slug], "%s: optional 技能 %q 不存在，已从有效集剔除（专家照常装配）", def.Slug, ref.Name)
				continue
			}
			return ekiterrors.Newf("%s: 引用的技能 %q 不存在（技能放 <包>/skills/%s/SKILL.md 或 _shared/skills/）", def.Slug, ref.Name, ref.Name)
		}
		def.Skills = effective
	}
	return nil
}

// checkPromptAssets kind=llm 的 prompt 及其 includes 必须存在（缺失=启动失败；路径已被
// 逃逸校验约束在包内）。
func (l *packLoader) checkPromptAssets(fsys fs.FS, reg *Registry) error {
	for _, slug := range reg.Slugs() {
		def, _ := reg.Get(slug)
		if def.Kind != KindLLM {
			continue
		}
		if _, err := resolveAsset(fsys, def, def.PromptFile); err != nil {
			return ekiterrors.Wrapf(err, "%s", slug)
		}
		for _, inc := range def.PromptIncludes {
			if _, err := resolveAsset(fsys, def, inc); err != nil {
				return ekiterrors.Wrapf(err, "%s", slug)
			}
		}
	}
	return nil
}

// packSkillNames 包内技能名清单（<pack>/skills/<name>/SKILL.md 的目录名；目录缺失=空）。
// 与技能库装载同一布局约定（skillkit pack.LayoutDirs），只取**存在 SKILL.md** 的子目录
// ——与技能库"无 SKILL.md 的目录跳过"同口径，避免把任意子目录记成技能。
func packSkillNames(fsys fs.FS, pack string) []string {
	prefix := path.Join(pack, "skills")
	entries, err := fs.ReadDir(fsys, prefix)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if _, err := fs.Stat(fsys, path.Join(prefix, e.Name(), "SKILL.md")); err != nil {
			continue
		}
		out = append(out, e.Name())
	}
	sort.Strings(out)
	return out
}

// loadPack 解析单领域包：pack.yaml（api_version 门）→ 专家子目录（agent.yaml+ui.yaml）
// → disambiguation.yaml。逐词做跨包冲突分层判定；provenance.json 判定包来源
// （存在=market，Origin 取 base_url 域名；缺省 core）。
func loadPack(fsys fs.FS, pack string, defs *[]*AgentDef, entries *[]*RouteEntry, disamb *[]DisambigRule, budget GraphBudget,
	packOf map[string]string, kwOwner map[string]kwFirst, disambOwner map[string]string, dgs *diagSink,
	chains *map[string]*ChainDef) (*PackMeta, error) {
	manifest, err := readYAML[PackManifest](fsys, path.Join(pack, "pack.yaml"))
	if err != nil {
		return nil, err
	}
	if manifest.APIVersion != PackAPIVersion {
		return nil, ekiterrors.Newf("%s pack.yaml api_version=%d 与平台契约 %d 不兼容（须升/降级包或平台）", pack, manifest.APIVersion, PackAPIVersion)
	}
	// 用户配置声明面（批598E）：逐项法度校验 fail-fast（声明非法 ⇒ 包 reload 失败，
	// 旧视图继续服务——与 api_version 门同一失效面）。
	if err := validatePackUserConfig(pack, manifest.UserConfig); err != nil {
		return nil, err
	}
	meta := &PackMeta{Name: ekitstringx.TakeOne(manifest.Name, pack), Dir: pack, Description: manifest.Description, Version: manifest.Version, APIVersion: manifest.APIVersion,
		DependsOn: manifest.DependsOn, Provides: manifest.Provides, Changelog: manifest.Changelog,
		RequiresCredentials: manifest.RequiresCredentials, Source: PackSourceCore, UserConfig: manifest.UserConfig}
	if raw, err := fs.ReadFile(fsys, path.Join(pack, "provenance.json")); err == nil {
		meta.Source = PackSourceMarket
		var prov struct {
			BaseURL string `json:"base_url"`
		}
		if json.Unmarshal(raw, &prov) == nil && prov.BaseURL != "" {
			if u, err := url.Parse(prov.BaseURL); err == nil && u.Host != "" {
				meta.Origin = u.Host
			}
		}
	}

	// 包内技能归属（批次六百二十六）：技能库是全局名空间（loadPrefix 扫描 <pack>/skills），
	// 但"关包 ⇒ 包内技能一并不可用"需要归属推导 ⇒ 装载期按目录记名字（与技能库同源：
	// 目录名即技能名，见 skillkit loadEntry）。
	meta.Skills = packSkillNames(fsys, pack)

	// chain.yaml 可选：包声明的诊断链。workflow/ 保留命名空间的白名单=平台已知链 + 本包链声明。
	if err := loadPackChain(fsys, pack, *chains, budget); err != nil {
		return nil, err
	}
	// analyzers.yaml 可选（A1/A7 检查面）：解析与组内判重在子函数。
	packAnalyzerMap, packAnalyzerSource, err := loadPackAnalyzers(fsys, pack)
	if err != nil {
		return nil, err
	}

	subDirs, err := fs.ReadDir(fsys, pack)
	if err != nil {
		return nil, err
	}
	for _, d := range subDirs {
		if !d.IsDir() {
			continue
		}
		switch d.Name() {
		case "skills": // 包内技能资产目录（<包>/skills/<名>/SKILL.md），非专家
			continue
		case "mcp": // Phase B 契约清单目录（<包>/mcp/<server>.yaml），非专家
			continue
		case "credentials": // 凭证平面 P3：包分发的凭证类型定义（<包>/credentials/<type>.yaml），非专家
			continue
		case "changes": // 编目变更块目录（<包>/changes/<slug>.yaml，批次九十四），非专家
			continue
		case "knowledge": // 包内知识资产（<包>/knowledge/**），非专家；安装时物化进全局 KB
			continue
		case "render": // 包内图表映射规则（<包>/render/charts.yaml），非专家
			continue
		case "runtime":
			// 包自带运行时代码（批697，kylin-insight v0.7.x 起）：`<包>/runtime/` 是
			// 独立 Go 模块（pack 自有 MCP server 源码，构建产物另行部署），不是专家目录。
			// 不跳过的话 loader 会去找 runtime/agent.yaml ⇒ 整个包 reload 失败（旧视图
			// 继续服务）——hub 包先于平台引入新目录时的典型漂移面。
			continue
		case "bin":
			// 包内可执行产物目录（预留：runtime 构建产物落点），非专家。
			continue
		case "data":
			// 包运行时私有数据目录（预留：SQLite/缓存），非专家。
			continue
		}
		baseDir := path.Join(pack, d.Name())
		raw, err := fs.ReadFile(fsys, path.Join(baseDir, "agent.yaml"))
		if err != nil {
			return nil, ekiterrors.Wrapf(err, "%s", baseDir)
		}
		def := &AgentDef{baseDir: baseDir}
		if err := yaml.Unmarshal(raw, def); err != nil {
			return nil, ekiterrors.Wrapf(err, "%s/agent.yaml 解析", baseDir)
		}
		def.deriveSkills()
		if strings.HasPrefix(def.Slug, "workflow/") && !packKnownChains[def.Slug] {
			if ch := *chains; ch[def.Slug] == nil {
				return nil, ekiterrors.Newf("%s: slug %q 触碰 workflow/ 保留命名空间（包内仅允许平台已知链入口 %v 或本包 chain.yaml 声明的链）", baseDir, def.Slug, packKnownChains)
			}
		}
		if def.Kind == KindLLM && def.PromptFile != "" {
			if _, err := resolveAsset(fsys, def, def.PromptFile); err != nil {
				return nil, ekiterrors.Wrapf(err, "%s", baseDir)
			}
		}
		// ui.yaml 可选：extra_fields 声明（spec §6 卡片三层递进第二层）。
		if ui, err := readYAML[map[string]string](fsys, path.Join(baseDir, "ui.yaml")); err == nil {
			def.Extras = ui
		}
		entry := &RouteEntry{}
		if err := yaml.Unmarshal(raw, entry); err != nil {
			return nil, ekiterrors.Wrapf(err, "%s/agent.yaml 路由段解析", baseDir)
		}
		entry.pack = pack

		// 跨包冲突分层判定（spec §2.2）：消歧 keyword 无优先级可仲裁→重复即失败；
		// route_keywords/symptoms 同层重复→失败、跨层→警告。
		for _, kw := range append(slices.Clone(entry.RouteKeywords), entry.Symptoms...) {
			if err := registerRouteKeyword(kwOwner, kw, pack, entry.RoutePriority, dgs); err != nil {
				return nil, err
			}
		}

		packOf[def.Slug] = pack
		meta.Experts = append(meta.Experts, def.Slug)
		*defs = append(*defs, def)
		if entry.Slug != "" && entry.RoutePriority != "" {
			*entries = append(*entries, entry)
		}
	}

	// analyzers.yaml 引用校验：映射只能指向本包专家（跨包映射在包边界上必然失配）。
	for slug := range packAnalyzerMap {
		if packOf[slug] != pack {
			return nil, ekiterrors.Newf("analyzers.yaml 引用非本包专家: %s", slug)
		}
	}
	if len(packAnalyzerMap) > 0 {
		meta.AnalyzerMap = packAnalyzerMap
	}
	if len(packAnalyzerSource) > 0 {
		meta.AnalyzerSources = packAnalyzerSource
	}

	if raw, err := fs.ReadFile(fsys, path.Join(pack, "disambiguation.yaml")); err == nil {
		var dd struct {
			Disambiguation []DisambigRule `yaml:"disambiguation"`
		}
		if err := yaml.Unmarshal(raw, &dd); err != nil {
			return nil, ekiterrors.Wrap(err, "disambiguation.yaml 解析")
		}
		for _, d := range dd.Disambiguation {
			if prev, hit := disambOwner[d.Keyword]; hit {
				return nil, ekiterrors.Newf("消歧 keyword %q 跨包重复（%s / %s）——消歧无优先级可仲裁", d.Keyword, prev, pack)
			}
			disambOwner[d.Keyword] = pack
			*disamb = append(*disamb, d)
		}
	}
	return meta, nil
}

// packUserConfigKeyRe 用户配置键法度（批598E）：小写字母开头，[a-z0-9_]，1~64 字符。
// 键会出现在 wire 面（map 键）、落盘 YAML 与 ${cfg:key} 运行时占位（挂账）——
// 收紧到这一族可避免键形态在各消费面再各自设防。
var packUserConfigKeyRe = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)

// packUserConfigTypes 用户配置值类型封闭词表（string|bool|number）。
var packUserConfigTypes = map[string]bool{"string": true, "bool": true, "number": true}

// validatePackUserConfig 装载期校验 pack.yaml user_config 声明（批598E，fail-fast
// 与既有同款）：key 正则/包内唯一/type 词表/default 类型匹配。声明非法 ⇒ 包 reload
// 失败（旧视图继续服务）。
//
// ⚠️ default 类型匹配按 yaml.v3 解码面判：整数量→int，小数量→float64，其余 bool/string。
// `default: null`/缺省（any=nil）视为「未声明」，不参与匹配。
func validatePackUserConfig(pack string, opts []PackUserConfigOption) error {
	seen := map[string]bool{}
	for i := range opts {
		o := &opts[i]
		if !packUserConfigKeyRe.MatchString(o.Key) {
			return ekiterrors.Newf("%s pack.yaml user_config[%d]: 键 %q 非法（须 ^[a-z][a-z0-9_]{0,63}$）", pack, i, o.Key)
		}
		if seen[o.Key] {
			return ekiterrors.Newf("%s pack.yaml user_config: 键 %q 重复声明", pack, o.Key)
		}
		seen[o.Key] = true
		if !packUserConfigTypes[o.Type] {
			return ekiterrors.Newf("%s pack.yaml user_config[%s]: 类型 %q 非法（词表 string|bool|number）", pack, o.Key, o.Type)
		}
		if o.Default == nil {
			continue
		}
		if !userConfigDefaultMatches(o.Type, o.Default) {
			return ekiterrors.Newf("%s pack.yaml user_config[%s]: default 值 %v 与声明类型 %q 不匹配", pack, o.Key, o.Default, o.Type)
		}
	}
	return nil
}

// userConfigDefaultMatches default 值类型是否与声明类型匹配（yaml.v3 解码面：
// 整数=int、小数=float64；bool/string 直判）。
func userConfigDefaultMatches(typ string, v any) bool {
	switch typ {
	case "string":
		_, ok := v.(string)
		return ok
	case "bool":
		_, ok := v.(bool)
		return ok
	case "number":
		switch v.(type) {
		case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64:
			return true
		}
		return false
	}
	return false
}

// loadPackChain 解析包内可选 chain.yaml（缺失即无链，读失败同缺省语义）。workflow/ 保留
// 命名空间校验、v2 节点规则（与控制台模板同源，两源一条法律）与链入口可路由校验在此。
func loadPackChain(fsys fs.FS, pack string, chains map[string]*ChainDef, budget GraphBudget) error {
	raw, err := fs.ReadFile(fsys, path.Join(pack, "chain.yaml"))
	if err != nil {
		return nil
	}
	// 版本分派（spec 2026-10-22 §5.9）：包链可以是 v2 树模型或 v3 图模型。
	chain, err := ParseChainDefYAML(raw)
	if err != nil {
		return ekiterrors.Wrap(err, "chain.yaml 解析")
	}
	chain.Dir, chain.pack = pack, pack
	if !strings.HasPrefix(chain.Slug, "workflow/") {
		return ekiterrors.Newf("chain slug %q 必须 workflow/ 前缀（链是编排入口，命名空间归平台）", chain.Slug)
	}
	if !chain.IsGraph() {
		// v2 节点规则与控制台模板同源（chain_v2.go）：包作者写 condition/approval/notify
		// 也走同一套校验——两源一条法律（spec 2026-09-18-chain-v2-workflow §3）。
		//
		// **先按 v2 原样校验再迁移**：包作者写的是 v2，错误文案要保持他熟悉的那些
		// （图级文案对他没有参照物）。
		if len(chain.Steps) == 0 {
			return ekiterrors.Newf("chain %s 无步骤", chain.Slug)
		}
		if probs := ValidateChainSteps(chain.Slug, chain.Steps); len(probs) > 0 {
			return ekiterrors.Newf("chain %s 步骤校验失败: %s", chain.Slug, strings.Join(probs, "; "))
		}
		// **v2 存量在装载期自动迁移成图**：包内容单源在上游仓（bianque-hub），本仓
		// 不能逐包改内容；而图模型让包链也拿到变量池/节点级错误策略/node_id 留痕。
		// 迁移是确定性且幂等的（节点 id 由路径派生）⇒ 同一份包每次装载得到同一张图。
		g, probs := MigrateChainToGraphWithBudget(chain, budget)
		if len(probs) > 0 {
			return ekiterrors.Newf("chain %s 迁移到图模型失败: %s", chain.Slug, strings.Join(probs, "; "))
		}
		chain.Graph = g
		chain.Version = g.Version
		chain.Steps = nil // 单表示：图模型下不保留树（否则两处表示各算各的）
	}
	if ChainNodeCount(chain) == 0 {
		return ekiterrors.Newf("chain %s 无节点", chain.Slug)
	}
	// 叶子专家约束（链步骤只能是叶子专家，治理闭环由平台衔接）——统一遍历面，
	// v2 树与 v3 图同一套规则。
	for _, v := range chainNodeViews(chain) {
		if v.Type == "agent" && strings.HasPrefix(v.Agent, "workflow/") {
			return ekiterrors.Newf("chain %s 步骤 %s 非法：链步骤只能是叶子专家（治理闭环由平台衔接）", chain.Slug, v.Agent)
		}
	}
	if chain.IsGraph() {
		// 图级校验（环/悬空边/入口覆盖/变量引用/预算）——迁移结果自带校验，
		// 这里是 v3 原生包链（包作者直接写图模型）的入口校验。
		if probs := ValidateGraphWithBudget(chain.Graph, budget); len(probs) > 0 {
			return ekiterrors.Newf("chain %s 图校验失败: %s", chain.Slug, strings.Join(probs, "; "))
		}
	}
	if chain.RoutePriority == "" {
		return ekiterrors.Newf("chain %s 缺 route_priority（链入口须可路由）", chain.Slug)
	}
	if chain.RoutePriority == "P0" {
		return ekiterrors.Newf("chain %s 禁用 P0（红线是专家域，链入口从 P1 起）", chain.Slug)
	}
	if chains[chain.Slug] != nil {
		return ekiterrors.Newf("chain slug 跨包重复: %s", chain.Slug)
	}
	chains[chain.Slug] = chain
	return nil
}

// loadPackAnalyzers 解析包内可选 analyzers.yaml（A1 确定性巡检，spec 2026-09-14-aiops-
// uplift-design §1）：包声明 域 slug → 检查器组映射。缺失=零映射（patrolFlow 回落存量
// 全量路径）；存在但解析失败/空壳即报错（fail-fast，拒绝半份映射静默上线）。组键合法性
// 由检查源在调用时报错兜底（平台不耦合工具面组清单）。source 可选（A7）：缺省 sysprobe；
// k8sgpt=该域 findings 由 k8sgpt analyze 采集（经检查源适配器映射为统一 Finding 信封，
// 见 scheduler/flows_k8sgpt.go）。
func loadPackAnalyzers(fsys fs.FS, pack string) (map[string][]string, map[string]string, error) {
	packAnalyzerMap := map[string][]string{}
	packGroupOwner := map[string]string{}
	packAnalyzerSource := map[string]string{}
	raw, err := fs.ReadFile(fsys, path.Join(pack, "analyzers.yaml"))
	if err != nil {
		return nil, nil, nil
	}
	var doc struct {
		Analyzers []struct {
			Slug   string   `yaml:"slug"`
			Groups []string `yaml:"groups"`
			Source string   `yaml:"source"`
		} `yaml:"analyzers"`
	}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return nil, nil, ekiterrors.Wrap(err, "analyzers.yaml 解析")
	}
	if len(doc.Analyzers) == 0 {
		return nil, nil, ekiterrors.New("analyzers.yaml 存在但为空（删除文件=零映射，不留空壳）")
	}
	for _, e := range doc.Analyzers {
		if e.Slug == "" {
			return nil, nil, ekiterrors.New("analyzers.yaml 条目缺 slug")
		}
		switch e.Source {
		case "", "sysprobe", "k8sgpt": // 白名单：新检查源显式扩表
		default:
			return nil, nil, ekiterrors.Newf("analyzers.yaml 条目 %s source 非法: %q（sysprobe|k8sgpt）", e.Slug, e.Source)
		}
		if _, dup := packAnalyzerMap[e.Slug]; dup {
			return nil, nil, ekiterrors.Newf("analyzers.yaml slug 重复: %s", e.Slug)
		}
		gs := make([]string, 0, len(e.Groups))
		seen := map[string]bool{}
		for _, g := range e.Groups {
			g = strings.TrimSpace(g)
			if g == "" || seen[g] {
				continue
			}
			seen[g] = true
			gs = append(gs, g)
		}
		if len(gs) == 0 {
			return nil, nil, ekiterrors.Newf("analyzers.yaml 条目 %s 无有效 groups", e.Slug)
		}
		// 组→域必须一一对应（实弹审计）：findings 按组键归并回声明域，同名组被两个
		// 域声明会串域解释/静默吞掉后声明域的检查面。
		for _, g := range gs {
			if prev, dup := packGroupOwner[g]; dup && prev != e.Slug {
				return nil, nil, ekiterrors.Newf("analyzers.yaml 检查器组 %q 被 %s 与 %s 重复声明（组→域归并会串域）", g, prev, e.Slug)
			}
			packGroupOwner[g] = e.Slug
		}
		packAnalyzerMap[e.Slug] = gs
		if e.Source != "" && e.Source != "sysprobe" {
			packAnalyzerSource[e.Slug] = e.Source
		}
	}
	return packAnalyzerMap, packAnalyzerSource, nil
}

// loadSharedDefs 平台级 def（_shared/*.yaml，不含 agents.yaml 与 prompts/）。
// 与领域包 def 同构：def + 路由条目同文件声明，一并解析（链条成员 ask-ops/fault-diagnosis
// /heal-plan 等的路由登记都在这里）。
func loadSharedDefs(fsys fs.FS, packOf map[string]string, kwOwner map[string]kwFirst, dgs *diagSink) ([]*AgentDef, []*RouteEntry, error) {
	infos, err := fs.ReadDir(fsys, "_shared")
	if err != nil {
		return nil, nil, err
	}
	var defs []*AgentDef
	var entries []*RouteEntry
	for _, info := range infos {
		if info.IsDir() || !strings.HasSuffix(info.Name(), ".yaml") {
			continue // agents.yaml（组枚举）与 hard_rules.yaml（治理硬规则）单独装载
		}
		if info.Name() == "agents.yaml" || info.Name() == "hard_rules.yaml" || info.Name() == "operation_policy.yaml" ||
			info.Name() == "term_map.yaml" {
			continue // agents.yaml（组枚举）/ hard_rules.yaml（治理硬规则）/ operation_policy.yaml（审计门策略）/ term_map.yaml（归一词表）单独装载
		}
		raw, err := fs.ReadFile(fsys, path.Join("_shared", info.Name()))
		if err != nil {
			return nil, nil, err
		}
		def := &AgentDef{baseDir: "_shared"}
		if err := yaml.Unmarshal(raw, def); err != nil {
			return nil, nil, ekiterrors.Wrapf(err, "_shared/%s 解析", info.Name())
		}
		def.deriveSkills()
		if def.Slug == "" {
			return nil, nil, ekiterrors.Newf("_shared/%s: 缺少 slug", info.Name())
		}
		packOf[def.Slug] = "_shared"
		defs = append(defs, def)

		entry := &RouteEntry{}
		if err := yaml.Unmarshal(raw, entry); err != nil {
			return nil, nil, ekiterrors.Wrapf(err, "_shared/%s 路由段解析", info.Name())
		}
		entry.pack = "_shared"
		if entry.Slug != "" && entry.RoutePriority != "" {
			for _, kw := range append(slices.Clone(entry.RouteKeywords), entry.Symptoms...) {
				if first, hit := kwOwner[kw]; hit && first.prio == entry.RoutePriority {
					return nil, nil, ekiterrors.Newf("关键词/症状 %q 在 %s 与 _shared 同优先级 %s 重复（真歧义，校验失败）", kw, first.pack, entry.RoutePriority)
				}
			}
			entries = append(entries, entry)
		}
	}
	// 平台级专家目录（_shared/<dir>/agent.yaml：POST /experts pack=_shared 的落点）。
	// 与包内专家同构（def + prompt 文件 + 路由条目）；非专家目录（prompts/skills/...）
	// 没有 agent.yaml，直接跳过。缺这一轮时创建接口会写盘成功、reload 成功，但专家
	// 永远不进注册表（列表看不到、路由派发不到）。
	for _, info := range infos {
		if !info.IsDir() {
			continue
		}
		baseDir := path.Join("_shared", info.Name())
		raw, err := fs.ReadFile(fsys, path.Join(baseDir, "agent.yaml"))
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return nil, nil, err
		}
		def := &AgentDef{baseDir: baseDir}
		if err := yaml.Unmarshal(raw, def); err != nil {
			return nil, nil, ekiterrors.Wrapf(err, "%s/agent.yaml 解析", baseDir)
		}
		def.deriveSkills()
		if def.Slug == "" {
			return nil, nil, ekiterrors.Newf("%s/agent.yaml: 缺少 slug", baseDir)
		}
		if def.Kind == KindLLM && def.PromptFile != "" {
			if _, err := resolveAsset(fsys, def, def.PromptFile); err != nil {
				return nil, nil, ekiterrors.Wrapf(err, "%s", baseDir)
			}
		}
		packOf[def.Slug] = "_shared"
		defs = append(defs, def)

		entry := &RouteEntry{}
		if err := yaml.Unmarshal(raw, entry); err != nil {
			return nil, nil, ekiterrors.Wrapf(err, "%s/agent.yaml 路由段解析", baseDir)
		}
		entry.pack = "_shared"
		if entry.Slug != "" && entry.RoutePriority != "" {
			for _, kw := range append(slices.Clone(entry.RouteKeywords), entry.Symptoms...) {
				if first, hit := kwOwner[kw]; hit && first.prio == entry.RoutePriority {
					return nil, nil, ekiterrors.Newf("关键词/症状 %q 在 %s 与 _shared 同优先级 %s 重复（真歧义，校验失败）", kw, first.pack, entry.RoutePriority)
				}
			}
			entries = append(entries, entry)
		}
	}
	return defs, entries, nil
}

// resolveAsset 解析包内/共享资产引用并验证存在：_shared/ 前缀=根相对，否则包目录相对。
// 逃逸拦截（FS 化后这是用户输入，embed 时代不存在此攻击面）：fs.ValidPath + 禁 .. 与绝对路径。
func resolveAsset(fsys fs.FS, def *AgentDef, ref string) (string, error) {
	if ref == "" {
		return "", ekiterrors.New("空路径引用")
	}
	// 逃逸判定单源 = pathx.SanitizeRelStrict（..\ 反斜杠形态也拒），
	// fs.ValidPath 保留（拒绝尾斜杠/空段等 fs.FS 附加约束）。
	if _, ok := pathx.SanitizeRelStrict(ref); !ok || !fs.ValidPath(ref) {
		return "", ekiterrors.Newf("非法路径引用 %q（禁绝对路径与 ..）", ref)
	}
	p := ref
	if !strings.HasPrefix(ref, "_shared/") {
		p = path.Join(def.baseDir, ref)
	}
	if _, err := fs.Stat(fsys, p); err != nil {
		return "", ekiterrors.Newf("引用 %q 不存在", ref)
	}
	return p, nil
}

// autoGrantPrimary 注册即授权：主调度器 dispatch_allow 自动并入全部路由条目 slug。
func autoGrantPrimary(reg *Registry, entries []*RouteEntry) {
	for _, slug := range reg.Slugs() {
		def, _ := reg.Get(slug)
		if def.Layer != "primary" {
			continue
		}
		for _, e := range entries {
			if !slices.Contains(def.DispatchAllow, e.Slug) {
				def.DispatchAllow = append(def.DispatchAllow, e.Slug)
			}
		}
		return
	}
}

// autoGrantVerdictJudge 结论合议链顶授权（spec 2026-09-15-verdict-judge-design §7）：
// 包链顶 slug 装载期自动获得对 verdict-judge 的派发边，包作者无感、包拓扑零改动
// （沿 autoGrantPrimary「注册即授权」先例）。边只是许可，是否调用由 conf
// verdict_judge.flows 门控；合议未注册（裁剪包）时静默跳过。
func autoGrantVerdictJudge(reg *Registry, chains map[string]*ChainDef, dgs *diagSink) {
	if _, ok := reg.Get(JudgeWorkflowSlug); !ok {
		return
	}
	for slug := range chains {
		top, ok := reg.Get(slug)
		if !ok {
			continue
		}
		if !slices.Contains(top.DispatchAllow, JudgeWorkflowSlug) {
			top.DispatchAllow = append(top.DispatchAllow, JudgeWorkflowSlug)
			dgs.warn(DiagVerdictJudgeGrant, chains[slug].pack, "包链顶 %s 自动授予合议派发边（verdict-judge）", slug)
		}
	}
}

// closureLock 引用闭包锁 + 平台执行链必需校验：
//   - platformChainEssentials 成员缺失=失败（执行/审批链硬引用，缺了运行时必断）；
//     存在但未显式锁定=自动闭锁+警告（治理铁律不被静默插拔，spec §2.1）。
//   - 消歧 target 不闭锁——闸门 2 对被禁分支跳过落 "*" 兜底已自洽。
func closureLock(reg *Registry, packOf map[string]string, dgs *diagSink) error {
	for _, target := range platformChainEssentials {
		def, ok := reg.Get(target)
		if !ok {
			return ekiterrors.Newf("平台执行链校验失败: 必需成员 %s 未注册（scheduler 硬编码直派，缺了链路必断；检查 _shared/ 包内容）", target)
		}
		if !def.Locked() {
			f := false
			def.Pluggable = &f
			dgs.warn(DiagClosureAutoLock, packOf[target], "平台治理节点自动锁定 %s（执行/审批链必需，未显式声明 pluggable:false）", target)
		}
	}
	return nil
}

// readYAML 读取并解析 YAML 文件的泛型小工具。
func readYAML[T any](fsys fs.FS, p string) (T, error) {
	var out T
	raw, err := fs.ReadFile(fsys, p)
	if err != nil {
		return out, err
	}
	if err := yaml.Unmarshal(raw, &out); err != nil {
		return out, ekiterrors.Wrapf(err, "%s 解析", p)
	}
	return out, nil
}
