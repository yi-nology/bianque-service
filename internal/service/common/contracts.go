// 三平面契约对账（完整版规划 Phase A/B/D，spec 2026-09-10-expert-skill-mcp-full-plan）：
//   - tool_manifest：MCP 工具面的契约事实源（conf 仍是装配事实源）——可选声明，无清单=现状；
//     加载规则已沉淀 agentkit/pack.LoadToolManifests（v0.9.2：_shared 基线/整文件覆盖/字典序冲突）；
//   - 对账全部警告级（纸面契约记录不打挂 reload，与「真实装配缺失仅警告」轻重对齐）；
//   - 技能版本区间：文件基座显式声明才校验（挂摘覆盖整专家跳过——挂摘优先的彻底化）；
//     区间求解已沉淀 agentkit/skill.VersionInRange；
//   - pack.depends_on：环境前提（skills 悬空/区间不满足=失败；mcp 未配置/版本不满足=警告）。
//
// 分层注记：对账逻辑留在 service 层——这里同时持有 Registry、技能库、manifest 与 conf，
// 是唯一能交叉验证的位置；agents 包不依赖技能库实例（构建耦合铁律）。
package common

import (
	"fmt"
	"sort"
	"strings"

	ekiterrors "github.com/oekit/pkg/errors"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/conf"
	"git.enjoye.top/enjoydream/bianque/internal/skills"
	"github.com/oagentkit/skillkit/pack"
)

// ToolManifest MCP 工具面契约清单（沉淀注记 2026-09-11）：类型与加载规则
// 单一源在 agentkit/pack，此别名保持既有调用点签名不变。
type ToolManifest = pack.ToolManifest

// ReconcileToolContracts 清单对账（全警告级）：
//   - manifest 存在但 conf 未配置 → 警告（包可装、能力降级）；包声明 server 豁免
//     （declared：definition 随包、激活可选是设计语义——装包≠开洞）；
//   - 专家 tools.allow ⊄ manifest → 警告；
//   - 专家 tools.min_version > manifest.version → 警告；
//   - 技能 requires_mcp.tools ⊄ manifest → 警告；min_version 同上。
func ReconcileToolContracts(reg *agents.Registry, lib *skills.Library,
	manifests map[string]*ToolManifest, conf map[string]conf.MCPServer, declared map[string]bool) []string {
	var warns []string
	for server := range manifests {
		if _, ok := conf[server]; !ok && !declared[server] {
			warns = append(warns, fmt.Sprintf("tool_manifest %q 存在但 mcp.servers 未配置（包可装、能力降级）", server))
		}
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
				if !m.Has(t) {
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
					if !m.Has(t) {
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

// ValidateSkillRanges 技能引用版本区间求解（Phase A，失败级）：
// 区间语法非法或（无挂摘时）库内版本 ∉ 区间 → 失败；挂摘覆盖的专家整跳过（挂摘优先）；
// 区间为空=不约束。技能缺失由 agents 层负责（optional 警告/非 optional 失败），此处跳过。
func ValidateSkillRanges(reg *agents.Registry, lib *skills.Library, overridden map[string]bool) error {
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
				return ekiterrors.Newf("%s: 技能 %s 版本 %s 不满足声明区间 %q（挂摘覆盖可临时绕过；根治请改 agent.yaml 或升技能版本）",
					slug, ref.Name, lib.Describe(ref.Name).Version, ref.Version)
			}
		}
	}
	return nil
}

// ValidatePackDeps 包级环境前提校验（Phase D）：skills 悬空/区间不满足=失败；
// mcp 未配置/min_version 漂移=警告。返回追加警告。
func ValidatePackDeps(metas []agents.PackMeta, lib *skills.Library,
	manifests map[string]*ToolManifest, conf map[string]conf.MCPServer) ([]string, error) {
	var warns []string
	for _, meta := range metas {
		dep := meta.DependsOn
		if dep == nil {
			continue
		}
		for _, ref := range dep.Skills {
			if !lib.Has(ref.Name) {
				return nil, ekiterrors.Newf("包 %s depends_on 技能 %q 不存在（环境前提不成立）", meta.Dir, ref.Name)
			}
			if ref.Version == "" {
				continue
			}
			ok, err := skills.VersionInRange(lib.Describe(ref.Name).Version, ref.Version)
			if err != nil {
				return nil, ekiterrors.Wrapf(err, "包 %s depends_on 技能 %s", meta.Dir, ref.Name)
			}
			if !ok {
				return nil, ekiterrors.Newf("包 %s depends_on 技能 %s 版本 %s 不满足区间 %q",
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

// ProvidesDupWarn 跨技能重复 provides 能力标签 → 警告（Phase A 仅登记；重复会误导人工选型）。
func ProvidesDupWarn(lib *skills.Library) []string {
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
