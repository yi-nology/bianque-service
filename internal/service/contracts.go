// 三平面契约对账（完整版规划 Phase A/B/D，spec 2026-09-10-expert-skill-mcp-full-plan）：
//   - tool_manifest：MCP 工具面的契约事实源（conf 仍是装配事实源）——可选声明，无清单=现状；
//     同名规则：包清单整文件替换 _shared 基线；包间同名 → 警告 + 包名字典序第一生效；
//   - 对账全部警告级（纸面契约记录不打挂 reload，与「真实装配缺失仅警告」轻重对齐）；
//   - 技能版本区间：文件基座显式声明才校验（挂摘覆盖整专家跳过——挂摘优先的彻底化）；
//   - pack.depends_on：环境前提（skills 悬空/区间不满足=失败；mcp 未配置/版本不满足=警告）。
//
// 分层注记：区间/对账都在 service 层——agents 包不依赖 skills 包（构建耦合铁律），
// 这里同时持有 Registry、技能库、manifest 与 conf，是唯一能交叉验证的位置。
package service

import (
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strings"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/conf"
	"git.enjoye.top/enjoydream/bianque/internal/skills"
	"gopkg.in/yaml.v3"
)

// ManifestTool 清单声明的单工具（契约面；desc 仅供人读）。
type ManifestTool struct {
	Name string `yaml:"name" json:"name"`
	Desc string `yaml:"desc" json:"desc,omitempty"`
}

// ToolManifest MCP server 工具面契约清单（<dir>/mcp/<server>.yaml）。
type ToolManifest struct {
	Server      string         `yaml:"-" json:"-"` // 文件名（<server>.yaml），加载期填
	Name        string         `yaml:"name" json:"name"`
	Version     string         `yaml:"version" json:"version,omitempty"`
	Description string         `yaml:"description" json:"description,omitempty"`
	Tools       []ManifestTool `yaml:"tools" json:"tools"`
	From        string         `yaml:"-" json:"from,omitempty"` // 生效来源（"_shared" 或包名；同名词冲突提示用）
}

// loadToolManifests 扫描 experts FS 的契约清单：_shared/mcp/*.yaml 基线 + 各包 mcp/*.yaml
// 覆盖。返回 server→manifest 与警告；目录不存在=无清单（合法，恒返回非 nil map）。
func loadToolManifests(fsys fs.FS) (map[string]*ToolManifest, []string, error) {
	out := map[string]*ToolManifest{}
	var warns []string
	parse := func(dir, owner string) error {
		sub, err := fs.ReadDir(fsys, dir)
		if err != nil {
			return nil // 目录不存在=无清单，合法
		}
		for _, f := range sub {
			if f.IsDir() || !strings.HasSuffix(f.Name(), ".yaml") {
				continue
			}
			server := strings.TrimSuffix(f.Name(), ".yaml")
			raw, err := fs.ReadFile(fsys, path.Join(dir, f.Name()))
			if err != nil {
				return fmt.Errorf("%s/%s: %w", dir, f.Name(), err)
			}
			var m ToolManifest
			if err := yaml.Unmarshal(raw, &m); err != nil {
				return fmt.Errorf("%s/%s 解析: %w", dir, f.Name(), err)
			}
			m.Server, m.From = server, owner
			if prev, dup := out[server]; dup {
				if prev.From == "_shared" {
					// 包覆盖 _shared 基线：合法整文件替换。
					out[server] = &m
					continue
				}
				// 包间同名冲突：警告 + 字典序第一生效（迭代按字典序，先到先得）。
				warns = append(warns, fmt.Sprintf("tool_manifest %q 在 %s 与 %s 同名冲突，按包名字典序 %s 生效",
					server, prev.From, owner, prev.From))
				continue
			}
			out[server] = &m
		}
		return nil
	}
	// _shared 基线先入；包按字典序覆盖（与 LoadExperts 的确定性排序契约一致）。
	if err := parse(path.Join("_shared", "mcp"), "_shared"); err != nil {
		return nil, nil, err
	}
	dirs, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, nil, err
	}
	var packs []string
	for _, d := range dirs {
		if d.IsDir() && !strings.HasPrefix(d.Name(), "_") {
			packs = append(packs, d.Name())
		}
	}
	sort.Strings(packs)
	for _, pack := range packs {
		if err := parse(path.Join(pack, "mcp"), pack); err != nil {
			return nil, nil, err
		}
	}
	return out, warns, nil
}

// reconcileToolContracts 清单对账（全警告级）：
//   - manifest 存在但 conf 未配置 → 警告（包可装、能力降级）；
//   - 专家 tools.allow ⊄ manifest → 警告；
//   - 专家 tools.min_version > manifest.version → 警告；
//   - 技能 requires_mcp.tools ⊄ manifest → 警告；min_version 同上。
func reconcileToolContracts(reg *agents.Registry, lib *skills.Library,
	manifests map[string]*ToolManifest, conf map[string]conf.MCPServer) []string {
	var warns []string
	for server := range manifests {
		if _, ok := conf[server]; !ok {
			warns = append(warns, fmt.Sprintf("tool_manifest %q 存在但 mcp.servers 未配置（包可装、能力降级）", server))
		}
	}
	manifestHas := func(m *ToolManifest, tool string) bool {
		for _, t := range m.Tools {
			if t.Name == tool {
				return true
			}
		}
		return false
	}
	versionWarn := func(ctx, server, min, mv string) {
		ok, err := skills.VersionInRange(mv, min)
		switch {
		case err != nil:
			warns = append(warns, fmt.Sprintf("%s: min_version 对账失败（server %q）: %v", ctx, server, err))
		case !ok:
			warns = append(warns, fmt.Sprintf("%s: min_version %q > tool_manifest %q version %s（契约记录漂移，请更新清单或约束）", ctx, min, server, mv))
		}
	}
	for _, slug := range reg.Slugs() {
		def, _ := reg.Get(slug)
		for _, g := range def.Tools {
			m := manifests[g.Server]
			if m == nil {
				continue // 无清单=现状（授予反查推导），不对账
			}
			for _, t := range g.Allow {
				if !manifestHas(m, t) {
					warns = append(warns, fmt.Sprintf("%s: tools.allow 引用 %q/%s 未在 tool_manifest 声明", slug, g.Server, t))
				}
			}
			if g.MinVersion != "" {
				versionWarn(fmt.Sprintf("专家 %s", slug), g.Server, g.MinVersion, m.Version)
			}
		}
	}
	if lib != nil {
		for _, n := range lib.Names() {
			meta := lib.Describe(n)
			for _, dep := range meta.RequiresMCP {
				m := manifests[dep.Server]
				if m == nil {
					continue
				}
				for _, t := range dep.Tools {
					if !manifestHas(m, t) {
						warns = append(warns, fmt.Sprintf("技能 %s: requires_mcp 工具 %q/%s 未在 tool_manifest 声明", n, dep.Server, t))
					}
				}
				if dep.MinVersion != "" {
					versionWarn(fmt.Sprintf("技能 %s", n), dep.Server, dep.MinVersion, m.Version)
				}
			}
		}
	}
	return warns
}

// validateSkillRanges 技能引用版本区间求解（Phase A，失败级）：
// 区间语法非法或（无挂摘时）库内版本 ∉ 区间 → 失败；挂摘覆盖的专家整跳过（挂摘优先）；
// 区间为空=不约束。技能缺失由 agents 层负责（optional 警告/非 optional 失败），此处跳过。
func validateSkillRanges(reg *agents.Registry, lib *skills.Library, overridden map[string]bool) error {
	if lib == nil {
		return nil
	}
	for _, slug := range reg.Slugs() {
		def, _ := reg.Get(slug)
		if overridden[slug] {
			continue // 页面挂摘覆盖：版本约束未校验（卡片标注），挂摘优先原则
		}
		for _, ref := range def.SkillRefs {
			if ref.Version == "" {
				continue
			}
			if !lib.Has(ref.Name) {
				continue // 存在性归 agents 层；optional 剔除后有效集不含它
			}
			ok, err := skills.VersionInRange(lib.Describe(ref.Name).Version, ref.Version)
			if err != nil {
				return fmt.Errorf("%s: 技能 %s %w", slug, ref.Name, err)
			}
			if !ok {
				return fmt.Errorf("%s: 技能 %s 版本 %s 不满足声明区间 %q（挂摘覆盖可临时绕过；根治请改 agent.yaml 或升技能版本）",
					slug, ref.Name, lib.Describe(ref.Name).Version, ref.Version)
			}
		}
	}
	return nil
}

// validatePackDeps 包级环境前提校验（Phase D）：skills 悬空/区间不满足=失败；
// mcp 未配置/min_version 漂移=警告。返回追加警告。
func validatePackDeps(metas []agents.PackMeta, lib *skills.Library,
	manifests map[string]*ToolManifest, conf map[string]conf.MCPServer) ([]string, error) {
	var warns []string
	for _, meta := range metas {
		dep := meta.DependsOn
		if dep == nil {
			continue
		}
		for _, ref := range dep.Skills {
			if !lib.Has(ref.Name) {
				return nil, fmt.Errorf("包 %s depends_on 技能 %q 不存在（环境前提不成立）", meta.Dir, ref.Name)
			}
			if ref.Version == "" {
				continue
			}
			ok, err := skills.VersionInRange(lib.Describe(ref.Name).Version, ref.Version)
			if err != nil {
				return nil, fmt.Errorf("包 %s depends_on 技能 %s: %w", meta.Dir, ref.Name, err)
			}
			if !ok {
				return nil, fmt.Errorf("包 %s depends_on 技能 %s 版本 %s 不满足区间 %q",
					meta.Dir, ref.Name, lib.Describe(ref.Name).Version, ref.Version)
			}
		}
		for _, m := range dep.MCP {
			if _, ok := conf[m.Name]; !ok {
				warns = append(warns, fmt.Sprintf("包 %s depends_on mcp %q 未在 mcp.servers 配置（能力降级不挡加载）", meta.Dir, m.Name))
				continue
			}
			if m.MinVersion != "" && manifests[m.Name] != nil {
				ok, err := skills.VersionInRange(manifests[m.Name].Version, m.MinVersion)
				switch {
				case err != nil:
					warns = append(warns, fmt.Sprintf("包 %s depends_on mcp %q: %v", meta.Dir, m.Name, err))
				case !ok:
					warns = append(warns, fmt.Sprintf("包 %s: depends_on min_version %q > tool_manifest %q version %s",
						meta.Dir, m.MinVersion, m.Name, manifests[m.Name].Version))
				}
			}
		}
	}
	return warns, nil
}

// providesDupWarn 跨技能重复 provides 能力标签 → 警告（Phase A 仅登记；重复会误导人工选型）。
func providesDupWarn(lib *skills.Library) []string {
	if lib == nil {
		return nil
	}
	owner := map[string][]string{}
	for _, n := range lib.Names() {
		for _, p := range lib.Describe(n).Provides {
			owner[p] = append(owner[p], n)
		}
	}
	var warns []string
	for p, names := range owner {
		if len(names) > 1 {
			sort.Strings(names)
			warns = append(warns, fmt.Sprintf("provides 能力 %q 由 %d 个技能重复声明（%s）——仅登记不选型，请人工确认", p, len(names), strings.Join(names, ", ")))
		}
	}
	return warns
}
