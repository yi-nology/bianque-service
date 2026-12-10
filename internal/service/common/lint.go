// 资产只读校验入口（完整版规划 Phase F 作者工具链）：与 Reload 同一资产矩阵，
// 不触 DB/引擎/MCP 进程——供 cmd/pack-lint CLI 与外部 CI 在本地/流水线跑。
// 区间校验按「无挂摘」语义从严（lint 对象是文件基座本身）。
package common

import (
	"fmt"
	"io/fs"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	ekiterrors "github.com/oekit/pkg/errors"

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

// CollectUsedSkills 注册表 → 技能名 → 引用它的专家 slug 列表（弃用窗口检查的入参；
// reload 与 lint 双消费点，骨架曾逐份手写两份）。
func CollectUsedSkills(reg *agents.Registry) map[string][]string {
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
//
// actual 是「server → 实际注册的工具名清单」（工具面第三面对账的注入面，nil=跳过）：
// 唯一权威来源是 tools/manifest，而本层 requires 不含 tools/manifest（policy 单向），
// 故由调用方（internal/tooling/packlint CLI 层）注入。详见 surface.go。
func LintAssets(fsys fs.FS, mcpConf map[string]conf.MCPServer, actual map[string][]string) (*LintResult, error) {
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
	usedSkills := CollectUsedSkills(reg)
	if expired := lib.DeprecatedExpiredInUse(usedSkills, time.Now()); len(expired) > 0 {
		return nil, ekiterrors.Newf("技能弃用窗口已过且仍被引用: %v", expired)
	}
	if err := ValidateSkillRanges(reg, lib, map[string]bool{}); err != nil {
		return nil, err
	}
	depWarns, err := ValidatePackDeps(metas, lib, manifests, mcpConf)
	if err != nil {
		return nil, err
	}
	warns = append(warns, depWarns...)
	warns = append(warns, ProvidesDupWarn(lib)...)
	warns = append(warns, ReconcileToolContracts(reg, lib, manifests, mcpConf, declared)...)
	warns = append(warns, ReconcileToolSurface(reg, lib, actual)...)
	warns = append(warns, lintRouteWordFace(out.Table)...)
	warns = append(warns, lintLeastPrivilege(reg)...)
	return &LintResult{
		Packs: len(metas), Experts: len(reg.Slugs()), Skills: len(lib.Names()),
		Manifest: len(manifests), Warnings: warns,
	}, nil
}

// overBroadRouteWords 词面卫生黑名单（批次一百一十八 C 项）：历史实弹反复在案的过广
// 中文泛词——裸词进 route_keywords 会跨域劫持（「健康」P1 劫持「k8s集群诊断」、「Kubernetes」
// 裸词劫持概念题）。领域自有高区分度 2 字词（宕机/丢包/入侵/后门）不在列——判据是
// 「动词/通用名词跨域出没」，不是词长。P0 条目豁免（红线词面刻意广，守门在 LLM 之前）。
var overBroadRouteWords = map[string]bool{
	"检查": true, "执行": true, "查看": true, "查询": true,
	"异常": true, "错误": true, "告警": true, "重启": true,
	"日志": true, "报告": true, "内存": true, "磁盘": true, "网络": true, "健康": true,
}

// routeWordOwner 词面命中属主（slug+优先级，重复/交叠告警文案用）。
type routeWordOwner struct{ slug, prio string }

func routeWordSlugs(os []routeWordOwner) string {
	slugs := make([]string, 0, len(os))
	for _, o := range os {
		slugs = append(slugs, o.slug)
	}
	return strings.Join(slugs, "、")
}

// lintRouteWordFace 路由词面卫生（warning 级——不阻断安装/reload，CI 可 grep 提升为门禁）：
// ① 跨条目 route_keywords / want_plan_keywords 重复（命中顺序=优先级序的隐式 precedence，
// 词面演进时极易变成「改 A 崩 B」）；② route∩want_plan 跨条目交叠（路由词同时是别家的
// 方案词，槽位与目标语义纠缠）；③ 裸泛词：拉丁词 rune<4（k8s/pod 级，与消歧短路
// longestDomainKeyword 的 rune≥4 同一判据），中文词落黑名单。
func lintRouteWordFace(tbl *agents.RoutingTable) []string {
	if tbl == nil {
		return nil
	}
	var warns []string
	route := map[string][]routeWordOwner{}
	plan := map[string][]routeWordOwner{}
	for _, e := range tbl.Entries() {
		for _, kw := range e.RouteKeywords {
			lower := strings.ToLower(kw)
			route[lower] = append(route[lower], routeWordOwner{e.Slug, e.RoutePriority})
		}
		for _, kw := range e.WantPlanKeywords {
			lower := strings.ToLower(kw)
			plan[lower] = append(plan[lower], routeWordOwner{e.Slug, e.RoutePriority})
		}
	}
	dupe := func(m map[string][]routeWordOwner, kind string) {
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if os := m[k]; len(os) > 1 {
				warns = append(warns, fmt.Sprintf("路由词面跨条目重复：%s「%s」同属 %s（命中顺序=优先级序隐式裁决，建议改词消歧）",
					kind, k, routeWordSlugs(os)))
			}
		}
	}
	dupe(route, "route_keyword")
	dupe(plan, "want_plan_keyword")
	for k, os := range route {
		if ps, ok := plan[k]; ok {
			warns = append(warns, fmt.Sprintf("路由词与方案词交叠：「%s」既是 %s 的 route_keyword 又是 %s 的 want_plan_keyword（槽位与目标语义纠缠）",
				k, routeWordSlugs(os), routeWordSlugs(ps)))
		}
	}
	for _, e := range tbl.Entries() {
		if e.RoutePriority == "P0" {
			continue // 红线条目豁免（安全词面刻意广，确定性守门在 LLM 之前）
		}
		for _, kw := range e.RouteKeywords {
			lower := strings.ToLower(kw)
			latinOnly := true
			for _, r := range lower {
				if r > 127 {
					latinOnly = false
					break
				}
			}
			switch {
			case latinOnly && utf8.RuneCountInString(lower) < 4:
				warns = append(warns, fmt.Sprintf("疑似裸泛词路由：%s 的 route_keyword「%s」为短拉丁词（rune<4，k8s/pod 级裸词有概念题劫持实弹），建议复合限定",
					e.Slug, kw))
			case !latinOnly && overBroadRouteWords[lower]:
				warns = append(warns, fmt.Sprintf("疑似裸泛词路由：%s 的 route_keyword「%s」在过广词黑名单（跨域劫持实弹在案），建议复合限定或降为 symptoms",
					e.Slug, kw))
			}
		}
	}
	return warns
}

// DestructiveTools server → 破坏性工具清单快照（与 tools 侧 serverkit.ReadOnly()
// 注解同源对账：manifest 子命令的 readonly 标注是运行面事实源，本表是 lint 静态
// 快照——lint 在无 live MCP server 的环境跑（CI/内嵌 seed），读不到在线注解。
// 新增破坏性工具须两处同步；对账测试 TestDestructiveToolsMatchManifest 钉住）。
var DestructiveTools = map[string]map[string]bool{
	"ask-ops": {"run_approved_command": true, "run_approved_commands": true},
	"terminal-assistant": {
		"shell_execute": true, "ssh_execute": true, "terminal_session": true,
		"service_manager": true, "file_manager": true, "config_manager": true,
		"package_manager": true, "system_manager": true,
	},
	"browser-ops": {"browser_click": true, "browser_type": true, "browser_eval": true},
}

// lintLeastPrivilege 专家工具授权最小权限（warning 级——运行时策略门对变异类
// OpToolCall 任何模式一律拒绝，超授不是安全洞；但授权面是能力/路由的事实源：
// 超授污染工具清单、浪费 ReAct 迭代、诱使模型试探被拒调用，且使 agentrun 重试
// 守卫对整步骤收紧——RetryAfterMutation=false 有 429 限流拒重试环节 failed 实弹，
// 批次二百六十二）。规则：非处置主体（approval_subject=false）的 llm 专家不得
// 持有破坏性工具——allow 空（=该 server 全量授予）或显式命中都告警。
func lintLeastPrivilege(reg *agents.Registry) []string {
	var warns []string
	for _, slug := range reg.Slugs() {
		def, ok := reg.Get(slug)
		if !ok || def.ApprovalSubject || def.Kind != "llm" {
			continue // 处置主体（产出恒进审批）与 engine/stub 环节豁免
		}
		for _, g := range def.Tools {
			destr, known := DestructiveTools[g.Server]
			if !known {
				continue // 未知 server（k8sgpt/自定义 MCP）无破坏面快照，跳过
			}
			if len(g.Allow) == 0 {
				names := make([]string, 0, len(destr))
				for n := range destr {
					names = append(names, n)
				}
				sort.Strings(names)
				warns = append(warns, fmt.Sprintf(
					"最小权限：%s 对 %s 用空 allow 全量授予工具（含破坏性 %s）——非处置主体专家应显式只读采集面白名单（变更恒走方案审批面，破坏性工具授予即能力面失真）",
					slug, g.Server, strings.Join(names, "/")))
				continue
			}
			for _, t := range g.Allow {
				if destr[t] {
					warns = append(warns, fmt.Sprintf(
						"最小权限：%s 显式授予破坏性工具 %s.%s——运行时闸门拒绝自主调用，授予只污染能力面；建议移出 allow（变更恒走方案审批面）",
						slug, g.Server, t))
				}
			}
		}
	}
	return warns
}
