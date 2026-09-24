// 资产只读校验入口（完整版规划 Phase F 作者工具链）：与 Reload 同一资产矩阵，
// 不触 DB/引擎/MCP 进程——供 cmd/pack-lint CLI 与外部 CI 在本地/流水线跑。
// 区间校验按「无挂摘」语义从严（lint 对象是文件基座本身）。
package service

import (
	"fmt"
	"io/fs"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/conf"
)

// LintResult 校验输出（CLI 人读渲染用）。
type LintResult struct {
	Packs    int      `json:"packs"`
	Experts  int      `json:"experts"`
	Skills   int      `json:"skills"`
	Manifest int      `json:"manifests"`
	Warnings []string `json:"warnings"`
}

// collectUsedSkills 注册表 → 技能名 → 引用它的专家 slug 列表（弃用窗口检查的入参；
// reload 与 lint 双消费点，骨架曾逐份手写两份）。
func collectUsedSkills(reg *agents.Registry) map[string][]string {
	used := map[string][]string{}
	for _, slug := range reg.Slugs() {
		def, _ := reg.Get(slug)
		for _, n := range def.Skills {
			used[n] = append(used[n], slug)
		}
	}
	return used
}

// LintAssets 只读校验 experts FS：结构（LoadExperts 校验矩阵）+ 技能库 + 契约清单 +
// 版本区间（无挂摘语义）+ 包依赖 + 弃用窗口。mcpConf 可为 nil（跳过配置存在性类警告——
// conf 在运行机 etc/ 里，CI 环境通常没有）。校验失败返回 error（fail 语义与 reload 一致）。
func LintAssets(fsys fs.FS, mcpConf map[string]conf.MCPServer) (*LintResult, error) {
	if mcpConf == nil {
		mcpConf = map[string]conf.MCPServer{}
	}
	out, err := agents.LoadExperts(fsys, agents.DefaultMaxDepth)
	if err != nil {
		return nil, err
	}
	reg, metas := out.Reg, out.Metas
	lib := out.Skills
	warns := out.Warnings()
	manifests := out.Manifests
	declared := make(map[string]bool, len(out.MCPDecls))
	for name := range out.MCPDecls { // 包声明 server：激活可选是设计语义，豁免 conf 缺失告警
		declared[name] = true
	}
	// 弃用窗口到期仍被引用 → 失败（与 reload 同语义）。
	usedSkills := collectUsedSkills(reg)
	if expired := lib.DeprecatedExpiredInUse(usedSkills, time.Now()); len(expired) > 0 {
		return nil, fmt.Errorf("技能弃用窗口已过且仍被引用: %v", expired)
	}
	if err := validateSkillRanges(reg, lib, map[string]bool{}); err != nil {
		return nil, err
	}
	depWarns, err := validatePackDeps(metas, lib, manifests, mcpConf)
	if err != nil {
		return nil, err
	}
	warns = append(warns, depWarns...)
	warns = append(warns, providesDupWarn(lib)...)
	warns = append(warns, reconcileToolContracts(reg, lib, manifests, mcpConf, declared)...)
	return &LintResult{
		Packs: len(metas), Experts: len(reg.Slugs()), Skills: len(lib.Names()),
		Manifest: len(manifests), Warnings: warns,
	}, nil
}
