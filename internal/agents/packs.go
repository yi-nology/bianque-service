// 领域包加载器（平台化：专家=外置内容包，spec §2/§3）。
// 目录契约：experts 根下 _shared/（全局配置+平台级 def+共享 prompt 段）+ 各领域包目录
// （pack.yaml + disambiguation.yaml + N 个专家子目录 agent.yaml[+prompt.md+ui.yaml]）。
// 校验铁律：api_version 门、路径逃逸拦截、workflow/ 保留命名空间、跨包冲突分层判定
// （同层失败/跨层警告）、消歧 keyword 跨包唯一、引用闭包锁、注册即授权（主调度器 allow 边）。
package agents

import (
	"fmt"
	"io/fs"
	"path"
	"slices"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// PackAPIVersion 当前平台领域包契约版本（agent.yaml/pack.yaml 的 api_version 门）。
const PackAPIVersion = 1

// HardRuleTarget 硬规则（处置/执行意图，intent.go 代码级治理铁律）固定引用的治理链入口
// ——引用闭包锁定的锚点之一（spec §2.1）。
const HardRuleTarget = "workflow/fault-diagnosis"

// packKnownChains 包内允许声明的 workflow/ 白名单：编排实现在 scheduler 硬编码，包声明
// 其它 workflow/ slug 会落通用直派语义错位——workflow/ 前缀保留命名空间，白名单制（spec §2.2）。
// - system-patrol：平台已知链入口（patrolFlow）；
// - perf-tuning：历史 P2 入口，叶子语义（无专属编排），slug 前缀为历史命名不迁移。
// fault-diagnosis 等其余链条成员属平台治理，固定在 _shared/。
var packKnownChains = map[string]bool{
	"workflow/system-patrol": true,
	"workflow/perf-tuning":   true,
}

// PackManifest 包清单（pack.yaml）。
type PackManifest struct {
	APIVersion  int    `yaml:"api_version"`
	Name        string `yaml:"name"`
	Version     string `yaml:"version"`
	Description string `yaml:"description"`
}

// PackMeta 包元数据（名册 API 与 reload 反馈用）。
type PackMeta struct {
	Name        string   `json:"name"`
	Dir         string   `json:"dir"`
	Description string   `json:"description"`
	APIVersion  int      `json:"api_version"`
	Experts     []string `json:"experts"`
}

// LoadExperts 扫描 experts 根（fsys）全量校验后构建注册表+路由表（fail-fast）。
// 返回 warnings=非致命问题（跨层重复词、闭包自动锁）。任何硬校验失败整体报错，旧快照不受影响。
func LoadExperts(fsys fs.FS, maxDepth int) (*Registry, *RoutingTable, []PackMeta, []string, error) {
	sharedRaw, err := fs.ReadFile(fsys, path.Join("_shared", "agents.yaml"))
	if err != nil {
		return nil, nil, nil, nil, fmt.Errorf("读取 _shared/agents.yaml: %w", err)
	}
	var shared struct {
		APIVersion  int      `yaml:"api_version"`
		RouteGroups []string `yaml:"route_groups"`
	}
	if err := yaml.Unmarshal(sharedRaw, &shared); err != nil {
		return nil, nil, nil, nil, fmt.Errorf("_shared/agents.yaml 解析: %w", err)
	}
	if shared.APIVersion != PackAPIVersion {
		return nil, nil, nil, nil, fmt.Errorf("_shared/agents.yaml api_version=%d 与平台 %d 不兼容", shared.APIVersion, PackAPIVersion)
	}

	dirs, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, nil, nil, nil, err
	}
	var packs []string
	for _, d := range dirs {
		if d.IsDir() && !strings.HasPrefix(d.Name(), "_") {
			packs = append(packs, d.Name())
		}
	}
	// 包名字典序：跨包判定与条目排序都与文件系统遍历顺序无关（确定性排序契约）。
	sort.Strings(packs)

	var defs []*AgentDef
	var entries []*RouteEntry
	var disamb []DisambigRule
	var metas []PackMeta
	packOf := map[string]string{}
	kwOwner := map[string]kwFirst{}     // 关键词/症状 → 首登（优先级+包）
	disambOwner := map[string]string{}  // 消歧 keyword → 首登包
	var warns []string

	for _, pack := range packs {
		meta, err := loadPack(fsys, pack, &defs, &entries, &disamb, packOf, kwOwner, disambOwner, &warns)
		if err != nil {
			return nil, nil, nil, nil, fmt.Errorf("包 %s: %w", pack, err)
		}
		metas = append(metas, *meta)
	}
	// 平台级 def（_shared/）：scheduler/change-control/post-verify/链条成员等——不属于任何领域包。
	sharedDefs, sharedEntries, err := loadSharedDefs(fsys, packOf, kwOwner, &warns)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	defs = append(defs, sharedDefs...)
	entries = append(entries, sharedEntries...)

	reg, err := NewRegistry(defs, maxDepth)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	reg.assets = fsys
	reg.packOf = packOf

	// kind=llm 的 prompt 及其 includes 必须存在（缺失=启动失败；路径已被逃逸校验约束在包内）。
	for _, slug := range reg.Slugs() {
		def, _ := reg.Get(slug)
		if def.Kind != KindLLM {
			continue
		}
		if _, err := resolveAsset(fsys, def, def.PromptFile); err != nil {
			return nil, nil, nil, nil, fmt.Errorf("%s: %w", slug, err)
		}
		for _, inc := range def.PromptIncludes {
			if _, err := resolveAsset(fsys, def, inc); err != nil {
				return nil, nil, nil, nil, fmt.Errorf("%s: %w", slug, err)
			}
		}
	}

	// 注册即授权（平台化语义：路由登记即权限边，包作者免改平台文件）：主调度器
	// （layer=primary）dispatch_allow 自动并入全部路由条目 slug。静态最深链校验在
	// NewRegistry 已做——autoGrant 发生在其后，新增边全部指向叶子专家（depth+1），
	// 由 MaxDepth 闸门在运行时兜底。
	autoGrantPrimary(reg, entries)

	// 引用闭包锁（spec §2.1）：硬规则 target + 全部消歧 target 必须存在且锁定；
	// 未显式声明 pluggable:false 的自动闭锁并警告（引用即基座，不 fail 装包）。
	if err := closureLock(reg, entries, disamb, &warns); err != nil {
		return nil, nil, nil, nil, err
	}

	tbl := &RoutingTable{Disambiguation: disamb, Agents: entries}
	if _, err := ValidateAndBuild(tbl, reg, shared.RouteGroups, &warns); err != nil {
		return nil, nil, nil, nil, err
	}
	return reg, tbl, metas, warns, nil
}

// kwFirst 关键词首登记录（跨包冲突分层判定用）。
type kwFirst struct{ prio, pack string }

// loadPack 解析单领域包：pack.yaml（api_version 门）→ 专家子目录（agent.yaml+ui.yaml）
// → disambiguation.yaml。逐词做跨包冲突分层判定。
func loadPack(fsys fs.FS, pack string, defs *[]*AgentDef, entries *[]*RouteEntry, disamb *[]DisambigRule,
	packOf map[string]string, kwOwner map[string]kwFirst, disambOwner map[string]string, warns *[]string) (*PackMeta, error) {
	manifest, err := readYAML[PackManifest](fsys, path.Join(pack, "pack.yaml"))
	if err != nil {
		return nil, err
	}
	if manifest.APIVersion != PackAPIVersion {
		return nil, fmt.Errorf("%s pack.yaml api_version=%d 与平台契约 %d 不兼容（须升/降级包或平台）", pack, manifest.APIVersion, PackAPIVersion)
	}
	meta := &PackMeta{Name: orDefault(manifest.Name, pack), Dir: pack, Description: manifest.Description, APIVersion: manifest.APIVersion}

	subDirs, err := fs.ReadDir(fsys, pack)
	if err != nil {
		return nil, err
	}
	for _, d := range subDirs {
		if !d.IsDir() {
			continue
		}
		baseDir := path.Join(pack, d.Name())
		raw, err := fs.ReadFile(fsys, path.Join(baseDir, "agent.yaml"))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", baseDir, err)
		}
		def := &AgentDef{baseDir: baseDir}
		if err := yaml.Unmarshal(raw, def); err != nil {
			return nil, fmt.Errorf("%s/agent.yaml 解析: %w", baseDir, err)
		}
		if strings.HasPrefix(def.Slug, "workflow/") && !packKnownChains[def.Slug] {
			return nil, fmt.Errorf("%s: slug %q 触碰 workflow/ 保留命名空间（编排链为平台内置；包内仅允许平台已知链入口 %v）", baseDir, def.Slug, packKnownChains)
		}
		if def.Kind == KindLLM && def.PromptFile != "" {
			if _, err := resolveAsset(fsys, def, def.PromptFile); err != nil {
				return nil, fmt.Errorf("%s: %w", baseDir, err)
			}
		}
		// ui.yaml 可选：extra_fields 声明（spec §6 卡片三层递进第二层）。
		if ui, err := readYAML[map[string]string](fsys, path.Join(baseDir, "ui.yaml")); err == nil {
			def.Extras = ui
		}
		entry := &RouteEntry{}
		if err := yaml.Unmarshal(raw, entry); err != nil {
			return nil, fmt.Errorf("%s/agent.yaml 路由段解析: %w", baseDir, err)
		}
		entry.pack = pack

		// 跨包冲突分层判定（spec §2.2）：消歧 keyword 无优先级可仲裁→重复即失败；
		// route_keywords/symptoms 同层重复→失败、跨层→警告。
		for _, kw := range append(slices.Clone(entry.RouteKeywords), entry.Symptoms...) {
			first, hit := kwOwner[kw]
			if !hit {
				kwOwner[kw] = kwFirst{prio: entry.RoutePriority, pack: pack}
				continue
			}
			if first.pack == pack {
				continue
			}
			if first.prio == entry.RoutePriority {
				return nil, fmt.Errorf("关键词/症状 %q 在 %s 与 %s 同优先级 %s 重复（真歧义，校验失败）", kw, first.pack, pack, entry.RoutePriority)
			}
			*warns = append(*warns, fmt.Sprintf("关键词/症状 %q 跨层重复（%s@%s 与 %s@%s），高优先级胜出", kw, first.pack, first.prio, pack, entry.RoutePriority))
		}

		packOf[def.Slug] = pack
		meta.Experts = append(meta.Experts, def.Slug)
		*defs = append(*defs, def)
		if entry.Slug != "" && entry.RoutePriority != "" {
			*entries = append(*entries, entry)
		}
	}

	if raw, err := fs.ReadFile(fsys, path.Join(pack, "disambiguation.yaml")); err == nil {
		var dd struct {
			Disambiguation []DisambigRule `yaml:"disambiguation"`
		}
		if err := yaml.Unmarshal(raw, &dd); err != nil {
			return nil, fmt.Errorf("disambiguation.yaml 解析: %w", err)
		}
		for _, d := range dd.Disambiguation {
			if prev, hit := disambOwner[d.Keyword]; hit {
				return nil, fmt.Errorf("消歧 keyword %q 跨包重复（%s / %s）——消歧无优先级可仲裁", d.Keyword, prev, pack)
			}
			disambOwner[d.Keyword] = pack
			*disamb = append(*disamb, d)
		}
	}
	return meta, nil
}

// loadSharedDefs 平台级 def（_shared/*.yaml，不含 agents.yaml 与 prompts/）。
// 与领域包 def 同构：def + 路由条目同文件声明，一并解析（链条成员 ask-ops/fault-diagnosis
// /heal-plan 等的路由登记都在这里）。
func loadSharedDefs(fsys fs.FS, packOf map[string]string, kwOwner map[string]kwFirst, warns *[]string) ([]*AgentDef, []*RouteEntry, error) {
	infos, err := fs.ReadDir(fsys, "_shared")
	if err != nil {
		return nil, nil, err
	}
	var defs []*AgentDef
	var entries []*RouteEntry
	for _, info := range infos {
		if info.IsDir() || !strings.HasSuffix(info.Name(), ".yaml") || info.Name() == "agents.yaml" {
			continue
		}
		raw, err := fs.ReadFile(fsys, path.Join("_shared", info.Name()))
		if err != nil {
			return nil, nil, err
		}
		def := &AgentDef{baseDir: "_shared"}
		if err := yaml.Unmarshal(raw, def); err != nil {
			return nil, nil, fmt.Errorf("_shared/%s 解析: %w", info.Name(), err)
		}
		if def.Slug == "" {
			return nil, nil, fmt.Errorf("_shared/%s: 缺少 slug", info.Name())
		}
		packOf[def.Slug] = "_shared"
		defs = append(defs, def)

		entry := &RouteEntry{}
		if err := yaml.Unmarshal(raw, entry); err != nil {
			return nil, nil, fmt.Errorf("_shared/%s 路由段解析: %w", info.Name(), err)
		}
		entry.pack = "_shared"
		if entry.Slug != "" && entry.RoutePriority != "" {
			for _, kw := range append(slices.Clone(entry.RouteKeywords), entry.Symptoms...) {
				if first, hit := kwOwner[kw]; hit && first.prio == entry.RoutePriority {
					return nil, nil, fmt.Errorf("关键词/症状 %q 在 %s 与 _shared 同优先级 %s 重复（真歧义，校验失败）", kw, first.pack, entry.RoutePriority)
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
		return "", fmt.Errorf("空路径引用")
	}
	if strings.HasPrefix(ref, "/") || strings.Contains(ref, "..") || !fs.ValidPath(ref) {
		return "", fmt.Errorf("非法路径引用 %q（禁绝对路径与 ..）", ref)
	}
	p := ref
	if !strings.HasPrefix(ref, "_shared/") {
		p = path.Join(def.baseDir, ref)
	}
	if _, err := fs.Stat(fsys, p); err != nil {
		return "", fmt.Errorf("引用 %q 不存在", ref)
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

// closureLock 引用闭包锁：硬规则 target 与全部消歧 target 必须存在且锁定；
// 未显式锁定的自动闭锁+警告（数据迁移容错，语义="被引用即基座"）。
func closureLock(reg *Registry, entries []*RouteEntry, disamb []DisambigRule, warns *[]string) error {
	lock := func(target, why string) error {
		def, ok := reg.Get(target)
		if !ok {
			return fmt.Errorf("引用闭包校验失败: %s 引用的 %s 未注册", why, target)
		}
		if !def.Locked() {
			f := false
			def.Pluggable = &f
			*warns = append(*warns, fmt.Sprintf("引用闭包自动锁定 %s（被%s引用，未显式声明 pluggable:false）", target, why))
		}
		return nil
	}
	if err := lock(HardRuleTarget, "硬规则（处置/执行意图）"); err != nil {
		return err
	}
	for _, d := range disamb {
		for _, r := range d.Rules {
			if r.Target != "" {
				if err := lock(r.Target, "消歧规则「"+d.Keyword+"」"); err != nil {
					return err
				}
			}
		}
	}
	// P0 红线条目必须锁定（安全语义不静默弱化，spec §2.1）。
	for _, e := range entries {
		if e.RoutePriority != "P0" {
			continue
		}
		def, ok := reg.Get(e.Slug)
		if !ok || !def.Locked() {
			return fmt.Errorf("P0 红线条目 %s 必须声明 pluggable: false（安全红线不插拔）", e.Slug)
		}
	}
	_ = entries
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
		return out, fmt.Errorf("%s 解析: %w", p, err)
	}
	return out, nil
}

func orDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
}
