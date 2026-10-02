// 领域包加载器（平台化：专家=外置内容包，spec §2/§3）。
// 目录契约：experts 根下 _shared/（全局配置+平台级 def+共享 prompt 段）+ 各领域包目录
// （pack.yaml + disambiguation.yaml + N 个专家子目录 agent.yaml[+prompt.md+ui.yaml]）。
// 校验铁律：api_version 门、路径逃逸拦截、workflow/ 保留命名空间、跨包冲突分层判定
// （同层失败/跨层警告）、消歧 keyword 跨包唯一、引用闭包锁、注册即授权（主调度器 allow 边）。
package agents

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"

	ekitstringx "git.enjoye.top/enjoydream/ekit/pkg/stringx"

	"gopkg.in/yaml.v3"

	"git.enjoye.top/enjoydream/agentkit/clarify"
	"git.enjoye.top/enjoydream/agentkit/pack"

	"git.enjoye.top/enjoydream/bianque/internal/skills"
)

// 包来源（批次五十三：手写核心包与市场导入包统一身份，市场运行时按此裁决可卸载性）。
const (
	PackSourceCore   = "core"   // 手写/种子包：随平台治理，不可卸载不可禁用
	PackSourceMarket = "market" // 市场导入包：可升级/卸载/包级启停（bq_plugin 面裁决）
)

// PackAPIVersion 当前平台领域包契约版本（agent.yaml/pack.yaml 的 api_version 门）。
const PackAPIVersion = 1

// DefaultMaxDepth 静态派发深度上限缺省（conf.Scheduler.MaxDepth 为 0 时同取此值；
// pack-lint 等离线校验器无 conf，用本缺省做最深链校验）。
const DefaultMaxDepth = 5

// HardRuleTarget 硬规则（处置/执行意图，intent.go 代码级治理铁律）固定引用的治理链入口
// ——引用闭包锁定的锚点之一（spec §2.1）。
const HardRuleTarget = "workflow/fault-diagnosis"

// JudgeWorkflowSlug 结论合议链 slug（spec 2026-09-15-verdict-judge-design）：包链顶装载期
// 自动授予的派发边目标。平台 slug 单源（批次五十三续：scheduler 消费本常量，不再自持副本
// ——engine 依赖 agents 是合法方向，反向才禁止）。
const JudgeWorkflowSlug = "workflow/verdict-judge"

// 平台治理/执行链成员 slug（批次五十三续：单源化，scheduler 编排代码一律引用常量）。
const (
	HealPlanSlug      = "workflow/heal-plan"        // 方案环节（失败即链断）
	HealExecuteSlug   = "workflow/heal-execute"     // 执行器（engine，代码直驱）
	ChangeControlSlug = "compliance/change-control" // 风险评估（只升不降）+ 审批/验证治理边 caller
	PostVerifySlug    = "compliance/post-verify"    // 处置验证（前后快照对比，fail-open 防线）
	AskOpsSlug        = "platform/ask-ops"          // 兜底自答 + 工具服务底座 + 采集扇出成员
)

// platformChainEssentials 平台执行/审批链必需成员（scheduler 代码硬编码直派，spec §2.1）：
// 禁用即断链（风险评估/方案/执行器）或执行无验证（post-verify fail-open）——治理铁律的
// 组成部分，不是可插拔专家。缺失=启动失败（执行链会运行时断）；未锁定=自动闭锁+警告。
var platformChainEssentials = []string{
	HardRuleTarget,    // 硬规则处置意图入口
	HealPlanSlug,      // 方案环节（失败即链断）
	HealExecuteSlug,   // 执行器（engine，代码直驱）
	ChangeControlSlug, // 风险评估（只升不降）+ 审批/验证治理边 caller
	PostVerifySlug,    // 处置验证（前后快照对比，fail-open 防线）
	AskOpsSlug,        // 兜底自答 + 工具服务底座 + 采集扇出成员
}

// packKnownChains 包内允许声明的 workflow/ 白名单：编排实现在 scheduler 硬编码，包声明
// 其它 workflow/ slug 会落通用直派语义错位——workflow/ 前缀保留命名空间，白名单制（spec §2.2）。
// - system-patrol：平台已知链入口（patrolFlow）；
// - perf-tuning：历史 P2 入口，叶子语义（无专属编排），slug 前缀为历史命名不迁移。
// fault-diagnosis 等其余链条成员属平台治理，固定在 _shared/。
var packKnownChains = map[string]bool{
	"workflow/system-patrol": true,
	"workflow/perf-tuning":   true,
}

// ChainStep 链步骤（v2：节点六类 agent|tool|condition|approval|notify|execute；type 缺省 agent
// 即 v1 线性只读链，老 chain.yaml 零改动可跑）。校验规则见 chain_v2.go ValidateChainSteps。
type ChainStep struct {
	Type        string `yaml:"type"`        // agent(缺省)|tool|condition|approval|notify|execute|parallel
	Agent       string `yaml:"agent"`       // agent 节点：叶子专家 slug（禁 engine 与 workflow/ 前缀）
	Instruction string `yaml:"instruction"` // agent 节点：委派指令模板，{{input}} 占位用户输入
	// Skill agent 节点专用可选（链钉技能，spec 2026-09-30-chain-skill-pin）：钉扎技能=
	// 该步强制 static 注入技能全文执行（不靠 LLM 自觉 use_skill）；instruction 可留空
	//（技能即指令）。YAML 兼容裸串与 {name,version} 双形态（SkillRef）。技能库联动
	// 校验（存在性/版本=error、未挂专家=warning）在装载/保存两调用点，不在本结构体。
	Skill    *SkillRef      `yaml:"skill,omitempty"`
	Tool     string         `yaml:"tool"`     // tool 节点：MCP 工具真名（只读面）
	Args     map[string]any `yaml:"args"`     // tool 节点：参数模板（值支持 {{input}}/{{host}}）
	When     *ChainWhen     `yaml:"when"`     // condition 节点：判定条件
	Then     []ChainStep    `yaml:"then"`     // condition 节点：命中分支（可嵌套 condition，spec §15.2）
	Else     []ChainStep    `yaml:"else"`     // condition 节点：未命中分支（可省）
	Prompt   string         `yaml:"prompt"`   // approval 节点：闸门问语（批准=继续跑链，不是命令执行）
	Message  string         `yaml:"message"`  // notify 节点：通知文案模板
	Reason   string         `yaml:"reason"`   // execute 节点：处置理由（审批卡/审计人读）
	Steps    []string       `yaml:"steps"`    // execute 节点：预置命令（必过黑名单/审批闸门，spec §14）
	Rollback string         `yaml:"rollback"` // execute 节点：回退说明（可选）
	Branches []ChainBranch  `yaml:"branches"` // parallel 节点：并发分支（仅 agent/tool，spec §15.1）
}

// ChainBranch 并行分支（spec 2026-09-18-chain-v2-workflow §15.1）：线性 agent/tool 节点，
// goroutine+WaitGroup 并发执行（照 faultChain 扇出模式）；治理与判定节点必须串行。
type ChainBranch struct {
	Name  string      `yaml:"name"`
	Steps []ChainStep `yaml:"steps"`
}

// ChainWhen 条件判定域（spec 2026-09-18-chain-v2-workflow §3）：判定对象=最近一份产出
// 报告的节点；判定是确定性代码不是 LLM（engine 侧 evalChainWhen）。
type ChainWhen struct {
	Field string `yaml:"field"` // confidence|has_exec_advice|keyword
	Op    string `yaml:"op"`    // eq|ne|in|contains
	Value any    `yaml:"value"` // 字符串 / []string / bool
}

// ChainDef 领域包声明的诊断链（chain.yaml；spec 编排链数据化 v1）。
// 语义：链=诊断流水线（线性只读步骤 + 聚合报告）；wantPlan 或聚合建议执行时，
// 平台自动衔接治理闭环（planAndApprove：方案→风险评估→审批→执行→验证）——治理不归包管。
type ChainDef struct {
	Slug          string      `yaml:"slug"` // workflow/ 前缀（chain.yaml 声明即白名单）
	Name          string      `yaml:"name"`
	RoutePriority string      `yaml:"route_priority"` // 必填（链入口须可路由）；禁 P0（红线是专家域）
	RouteGroup    string      `yaml:"route_group"`
	RouteKeywords []string    `yaml:"route_keywords"`
	Symptoms      []string    `yaml:"symptoms"`
	RouteDesc     string      `yaml:"route_desc"`
	Steps         []ChainStep `yaml:"steps"`
	Dir           string      `yaml:"-"`
	pack          string      `yaml:"-"`
}

// Pack 来源包名（消费方禁读私有字段；custom 链为 "custom"）。
func (c *ChainDef) Pack() string { return c.pack }

// PackMCPDep 包级 MCP 环境前提（Phase D depends_on.mcp）。
type PackMCPDep struct {
	Name       string `yaml:"name"`
	MinVersion string `yaml:"min_version"`
}

// PackDepends 包声明的环境前提（Phase D）：装这个包需要什么。与专家实例装配
// （agent.yaml skills/tools）职责不同，不注入、不替代——二者都校验，漂移靠血缘可见。
type PackDepends struct {
	Skills []SkillRef   `yaml:"skills"` // 裸串或 {name,version}（SkillRef 兼容；optional 无意义忽略）
	MCP    []PackMCPDep `yaml:"mcp"`
}

// PackProvides 包声明的能力产出（Phase D）：仅索引/展示，无自动选型消费者（决策锁死）。
type PackProvides struct {
	Skills  []string `yaml:"skills"`
	Experts []string `yaml:"experts"`
}

// PackManifest 包清单（pack.yaml）。
type PackManifest struct {
	APIVersion  int           `yaml:"api_version"`
	Name        string        `yaml:"name"`
	Version     string        `yaml:"version"`
	Description string        `yaml:"description"`
	DependsOn   *PackDepends  `yaml:"depends_on"` // 可选；nil=无环境前提
	Provides    *PackProvides `yaml:"provides"`   // 可选
	Changelog   string        `yaml:"changelog"`  // 可选；包内相对路径（展示字段）
	// RequiresCredentials 包声明的凭证类型前提（凭证平面 P2，spec §16）：声明本包专家
	// 采集需要哪类凭证（如 [ssh]）。警告级——实例是运行数据，缺失只提示不阻塞 reload。
	RequiresCredentials []string `yaml:"requires_credentials"`
}

// PackMeta 包元数据（名册 API 与 reload 反馈用）。
type PackMeta struct {
	Name                string              `json:"name"`
	Dir                 string              `json:"dir"`
	Description         string              `json:"description,omitempty"`
	Version             string              `json:"version,omitempty"`
	APIVersion          int                 `json:"api_version"`
	Source              string              `json:"source"`           // core|market（批次五十三：包身份）
	Origin              string              `json:"origin,omitempty"` // 市场来源（provenance.json base_url 域名）
	Experts             []string            `json:"experts"`
	DependsOn           *PackDepends        `json:"depends_on,omitempty"` // Phase D：环境前提（service 层校验用 + 展示）
	Provides            *PackProvides       `json:"provides,omitempty"`
	RequiresCredentials []string            `json:"requires_credentials,omitempty"` // 凭证类型前提（警告级）
	Changelog           string              `json:"changelog,omitempty"`
	AnalyzerMap         map[string][]string `json:"analyzers,omitempty"`        // A1 确定性巡检：域 slug → 检查器组（analyzers.yaml）
	AnalyzerSources     map[string]string   `json:"analyzer_sources,omitempty"` // A7：域 slug → 检查源（缺省 sysprobe；k8sgpt）
}

// loadOpts LoadExperts 装载选项（variadic 保持既有调用点零改动）。
type loadOpts struct {
	disabledPacks map[string]bool // 包级禁用（批次五十三市场运行时）：整包跳过加载
}

// LoadOption 装载选项函数。
type LoadOption func(*loadOpts)

// WithDisabledPacks 包级禁用集（bq_plugin.disabled）：跳过的包整体不进组件流
// （专家/技能/链/契约清单/MCP 声明一并消失——技能库与清单按包前缀过滤不了，
// 故这里的语义是「禁用包的资产不参与校验与注入」；跨包引用被禁包 = 引用失败，
// 由既有校验暴露，属治理预期）。
func WithDisabledPacks(names map[string]bool) LoadOption {
	return func(o *loadOpts) { o.disabledPacks = names }
}

// LoadExperts 扫描 experts 根（fsys）全量校验后构建组件流（fail-fast；批次五十三起
// 返回 LoadOutcome 容器：注册表+路由表+技能库+契约清单+结构化诊断单点装配——
// 对标 ZCode PluginLoadOutcome，service/engine 只消费容器不感知逐包解析）。
// 任何硬校验失败整体报错，旧快照不受影响；警告级问题落 Diag（诊断码协议）。
func LoadExperts(fsys fs.FS, maxDepth int, opts ...LoadOption) (*LoadOutcome, error) {
	o := &loadOpts{}
	for _, fn := range opts {
		fn(o)
	}
	// 技能库单源先行（批次五十三：引用存在性校验与运行时注入同一份扫描，
	// 收编原 collectSkillNames 双扫描）；重名/坏 frontmatter 在此 fail-fast。
	skillLib, err := skills.LoadFromFS(fsys)
	if err != nil {
		return nil, fmt.Errorf("技能库加载失败: %w", err)
	}
	// 契约清单（Phase B）：`_shared/mcp/` 基线 + 各包 `mcp/` 覆盖。
	manifests, mWarns, err := pack.LoadToolManifests(fsys)
	if err != nil {
		return nil, fmt.Errorf("tool_manifest 加载失败: %w", err)
	}
	// 包声明 MCP server（批次五十三）：`definition` 段（定义面；激活仍归 conf）。
	decls, dWarns, err := LoadMCPDecls(fsys)
	if err != nil {
		return nil, fmt.Errorf("MCP 声明加载失败: %w", err)
	}
	out := &LoadOutcome{Skills: skillLib, Manifests: manifests, MCPDecls: decls}
	for _, w := range mWarns {
		out.Warn(DiagContractWarning, "", "%s", w)
	}
	for _, w := range dWarns {
		out.Warn(DiagContractWarning, "", "%s", w)
	}
	dgs := &diagSink{}

	sharedRaw, err := fs.ReadFile(fsys, path.Join("_shared", "agents.yaml"))
	if err != nil {
		return nil, fmt.Errorf("读取 _shared/agents.yaml: %w", err)
	}
	var shared struct {
		APIVersion       int             `yaml:"api_version"`
		RouteGroups      []string        `yaml:"route_groups"`
		DispatchDefaults *DispatchPolicy `yaml:"dispatch_defaults"`
	}
	if err := yaml.Unmarshal(sharedRaw, &shared); err != nil {
		return nil, fmt.Errorf("_shared/agents.yaml 解析: %w", err)
	}
	if shared.APIVersion != PackAPIVersion {
		return nil, fmt.Errorf("_shared/agents.yaml api_version=%d 与平台 %d 不兼容", shared.APIVersion, PackAPIVersion)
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

	var defs []*AgentDef
	var entries []*RouteEntry
	var disamb []DisambigRule
	var metas []PackMeta
	chains := map[string]*ChainDef{}
	packOf := map[string]string{}
	kwOwner := map[string]kwFirst{}    // 关键词/症状 → 首登（优先级+包）
	disambOwner := map[string]string{} // 消歧 keyword → 首登包
	changeOwner := map[string]string{} // 变更块 slug → 首登包（跨包唯一）
	changeDefs := map[string]*ChangeDef{}

	for _, pack := range packs {
		if o.disabledPacks[pack] { // 包级禁用（bq_plugin.disabled）：整包跳过加载
			continue
		}
		meta, err := loadPack(fsys, pack, &defs, &entries, &disamb, packOf, kwOwner, disambOwner, dgs, &chains)
		if err != nil {
			return nil, fmt.Errorf("包 %s: %w", pack, err)
		}
		metas = append(metas, *meta)
		// 编目变更块（批次九十四）：slug 跨包唯一（编目引用键全局名字空间）。
		cdefs, err := loadPackChanges(fsys, pack)
		if err != nil {
			return nil, fmt.Errorf("包 %s: %w", pack, err)
		}
		for _, cd := range cdefs {
			if prev, dup := changeOwner[cd.Slug]; dup {
				return nil, fmt.Errorf("变更块 slug %q 跨包重复（%s 与 %s）", cd.Slug, prev, pack)
			}
			changeOwner[cd.Slug] = pack
			changeDefs[cd.Slug] = cd
		}
	}
	// 平台级 def（_shared/）：scheduler/change-control/post-verify/链条成员等——不属于任何领域包。
	sharedDefs, sharedEntries, err := loadSharedDefs(fsys, packOf, kwOwner, dgs)
	if err != nil {
		return nil, err
	}
	defs = append(defs, sharedDefs...)
	entries = append(entries, sharedEntries...)

	// 链 → 合成 def（engine/flow，页面可插拔）+ 路由条目；步骤叶子跨包解析。
	for slug, ch := range chains {
		if _, dup := packOf[slug]; dup {
			return nil, fmt.Errorf("链 slug 与专家重复: %s", slug)
		}
		packOf[slug] = ch.pack
		pluggable := true
		allow := make([]string, 0, len(ch.Steps))
		for _, st := range ch.Steps {
			allow = append(allow, st.Agent) // 链→步骤叶子的派发权限边（Guard 校验用）
		}
		defs = append(defs, &AgentDef{Slug: slug, Name: ch.Name, Layer: "flow", Kind: KindEngine,
			Pluggable: &pluggable, DispatchAllow: allow, baseDir: ch.Dir})
		entry := &RouteEntry{
			Slug: slug, RoutePriority: ch.RoutePriority, RouteGroup: ch.RouteGroup,
			RouteKeywords: ch.RouteKeywords, Symptoms: ch.Symptoms, RouteDesc: ch.RouteDesc,
			pack: ch.pack,
		}
		// 链路由词与专家同规则：跨包同层冲突失败/跨层警告（不能因链声明绕过冲突纪律）
		for _, kw := range append(slices.Clone(entry.RouteKeywords), entry.Symptoms...) {
			if err := registerRouteKeyword(kwOwner, kw, ch.pack, entry.RoutePriority, dgs); err != nil {
				return nil, err
			}
		}
		entries = append(entries, entry)
	}

	// 链钉技能联动校验（spec 2026-09-30-chain-skill-pin §2.2）：技能库先行构建（上文），
	// 此处全量 defs 已就位——存在性/版本=error fail-fast；未挂步骤专家文件基座技能集
	// =warning 落 Diag（chain_skill_unattached）。链 slug 排序保证错误确定性。
	if len(chains) > 0 {
		order := make([]string, 0, len(chains))
		for slug := range chains {
			order = append(order, slug)
		}
		sort.Strings(order)
		bySlug := make(map[string]*AgentDef, len(defs))
		for _, d := range defs {
			bySlug[d.Slug] = d
		}
		var skillErr error
		for _, slug := range order {
			if skillErr != nil {
				break
			}
			ch := chains[slug]
			WalkChainSteps(ch.Steps, func(st ChainStep) {
				if skillErr != nil || st.Skill == nil || ChainStepType(st) != "agent" {
					return
				}
				var attached []string
				if def := bySlug[st.Agent]; def != nil {
					attached = def.Skills
					if attached == nil {
						attached = []string{} // 专家在册但零技能=空集检查（nil 哨兵=专家不在册跳过）
					}
				}
				p := ChainSkillProblem(skillLib, attached, *st.Skill)
				if p == "" {
					return
				}
				if strings.HasPrefix(p, "\u26a0 ") {
					out.Warn(DiagChainSkillUnattached, ch.pack, "链 %s 步骤 %s:%s", slug, st.Agent, strings.TrimPrefix(p, "\u26a0"))
				} else {
					skillErr = fmt.Errorf("链 %s 步骤 %s: %s", slug, st.Agent, p)
				}
			})
		}
		if skillErr != nil {
			return nil, skillErr
		}
	}

	// A7 检查源适配器授权（注册即授权的对称面）：analyzerFirst 分区采集的解释子步由
	// 巡检链顶派发——声明 k8sgpt 检查源的域自动获得 workflow/system-patrol → 本域
	// 权限边。未装包=零新边，存量拓扑逐字节不变。
	for i := range defs {
		if defs[i].Slug != "workflow/system-patrol" {
			continue
		}
		for _, m := range metas {
			for slug := range m.AnalyzerSources {
				if !slices.Contains(defs[i].DispatchAllow, slug) {
					defs[i].DispatchAllow = append(defs[i].DispatchAllow, slug)
				}
			}
		}
	}

	reg, err := NewRegistry(defs, maxDepth)
	if err != nil {
		return nil, err
	}
	reg.assets = fsys
	reg.packOf = packOf
	reg.changes = changeDefs // 编目变更块（批次九十四）：包级禁用即整包不可见（构造期已过滤）
	// A1 确定性巡检映射收集：域 slug → 检查器组（各包 analyzers.yaml 经 meta 汇出）。
	reg.analyzers = make(map[string][]string)
	reg.analyzerSource = make(map[string]string)
	groupOwner := map[string]string{} // 组 → 域 slug（跨包唯一：findings 按组键归并回声明域）
	k8sgptSources := 0                // k8sgpt 适配器 v1 单域映射：多域并存会全部记到 groups[0]
	for i := range metas {
		for slug, gs := range metas[i].AnalyzerMap {
			for _, g := range gs {
				if prev, dup := groupOwner[g]; dup {
					return nil, fmt.Errorf("检查器组 %q 跨包重复声明（%s 与 %s）——组→域归并会串域", g, prev, slug)
				}
				groupOwner[g] = slug
			}
			reg.analyzers[slug] = gs
		}
		for slug, src := range metas[i].AnalyzerSources {
			if src == "k8sgpt" {
				k8sgptSources++
				if k8sgptSources > 1 {
					return nil, fmt.Errorf("k8sgpt 检查源域多于一个（%s 等）——适配器 v1 仅支持单域", slug)
				}
			}
			reg.analyzerSource[slug] = src
		}
	}

	// 技能引用解析（spec 技能解耦 + 完整版 Phase A）：def.SkillRefs 引用的技能必须存在于
	// 技能库（批次五十三起与运行时注入同一份 Library 单源）；跨包引用合法（全局唯一
	// 名字空间）。optional 技能缺失 → 警告 + 从有效集（def.Skills）剔除，专家照常装配；
	// 非 optional 缺失 → 失败（reload 400 旧视图继续）。版本区间求解在 service 层。
	for _, def := range defs {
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
				dgs.warn(DiagSkillRefOptionalDropped, packOf[def.Slug], "%s: optional 技能 %q 不存在，已从有效集剔除（专家照常装配）", def.Slug, ref.Name)
				continue
			}
			return nil, fmt.Errorf("%s: 引用的技能 %q 不存在（技能放 <包>/skills/%s/SKILL.md 或 _shared/skills/）", def.Slug, ref.Name, ref.Name)
		}
		def.Skills = effective
	}

	// kind=llm 的 prompt 及其 includes 必须存在（缺失=启动失败；路径已被逃逸校验约束在包内）。
	for _, slug := range reg.Slugs() {
		def, _ := reg.Get(slug)
		if def.Kind != KindLLM {
			continue
		}
		if _, err := resolveAsset(fsys, def, def.PromptFile); err != nil {
			return nil, fmt.Errorf("%s: %w", slug, err)
		}
		for _, inc := range def.PromptIncludes {
			if _, err := resolveAsset(fsys, def, inc); err != nil {
				return nil, fmt.Errorf("%s: %w", slug, err)
			}
		}
	}

	// 注册即授权（平台化语义：路由登记即权限边，包作者免改平台文件）：主调度器
	// （layer=primary）dispatch_allow 自动并入全部路由条目 slug。静态最深链校验在
	// NewRegistry 已做——autoGrant 发生在其后，新增边全部指向叶子专家（depth+1），
	// 由 MaxDepth 闸门在运行时兜底。
	autoGrantPrimary(reg, entries)

	// 包链顶自动授予合议派发边（spec 2026-09-15-verdict-judge-design §7）：chains 此时已
	// 填充完毕、注册表已建——链顶 slug 追加对 verdict-judge 的边，Task 9 runPackChain
	// 合议接线依赖此边过 Guard。
	autoGrantVerdictJudge(reg, chains, dgs)

	// 引用闭包锁 + 平台执行链必需校验（spec §2.1）：消歧 target 不闭锁——闸门 2 对被禁
	// 分支跳过落 "*" 兜底已自洽（禁用=接受兜底语义，trace 留痕可查）；锁死它们会让
	// 「巡检 5 域禁 2 域」落空。
	if err := closureLock(reg, packOf, dgs); err != nil {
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

	tbl := &RoutingTable{Disambiguation: disamb, Agents: entries, HardRules: hardRules, TermMap: termMap, DispatchDefaults: shared.DispatchDefaults}
	built, err := ValidateAndBuild(tbl, reg, shared.RouteGroups, dgs)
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
	out.Reg, out.Table, out.Metas, out.Chains = reg, built, metas, chains
	out.Diag = append(out.Diag, dgs.items...)
	return out, nil
}

// kwFirst 关键词首登记录（跨包冲突分层判定用）。
type kwFirst struct{ prio, pack string }

// registerRouteKeyword 路由词/症状的跨包冲突分层判定单源（spec §2.2）：首见登记；
// 同层重复→真歧义校验失败，跨层→警告高优先级胜出。kwOwner 跨条目累积；dgs 追加
// 诊断。两处语义变体刻意不走此函数：_shared 只查同层失败不写 owner（兜底目录不参与
// 竞争）、WithExtraEntries 按既有条目列表扫描（非 kwOwner 累积面）。
func registerRouteKeyword(kwOwner map[string]kwFirst, kw, pack, prio string, dgs *diagSink) error {
	first, hit := kwOwner[kw]
	if !hit {
		kwOwner[kw] = kwFirst{prio: prio, pack: pack}
		return nil
	}
	if first.pack == pack {
		return nil
	}
	if first.prio == prio {
		return fmt.Errorf("关键词/症状 %q 在 %s 与 %s 同优先级 %s 重复（真歧义，校验失败）", kw, first.pack, pack, prio)
	}
	dgs.warn(DiagRouteKeywordCrossLayer, pack, "关键词/症状 %q 跨层重复（%s@%s 与 %s@%s），高优先级胜出", kw, first.pack, first.prio, pack, prio)
	return nil
}

// readSharedOptional 读 _shared 下可选文本资产：缺失返回空串（各面落内置基座/零值），
// 读失败（权限等）即报错——半份配置不允许静默降级。
func readSharedOptional(fsys fs.FS, rel string) (string, error) {
	raw, err := fs.ReadFile(fsys, rel)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", nil
		}
		return "", fmt.Errorf("读取 %s: %w", rel, err)
	}
	return string(raw), nil
}

// loadHardRules 读取 _shared/hard_rules.yaml（治理硬规则外置面）。文件缺失返回 nil
// （RoutingTable.EffectiveHardRules 落到内置基座）；存在但解析失败即报错（fail-fast，
// 拒绝半份处置意图词表静默上线）。
func loadHardRules(fsys fs.FS) ([]HardRule, error) {
	raw, err := readSharedOptional(fsys, path.Join("_shared", "hard_rules.yaml"))
	if err != nil {
		return nil, err
	}
	var doc struct {
		HardRules []HardRule `yaml:"hard_rules"`
	}
	if err := yaml.Unmarshal([]byte(raw), &doc); err != nil {
		return nil, fmt.Errorf("_shared/hard_rules.yaml 解析: %w", err)
	}
	return doc.HardRules, nil
}

// loadTermMap 读取 _shared/term_map.yaml（输入标准化词表外置面）。加载内核已沉淀
// agentkit/clarify（v0.9.7：缺文件=零词表零行为；存在但解析失败即报错，fail-fast
// 拒绝半份归一词表静默上线），此处只固化路径约定。
func loadTermMap(fsys fs.FS) ([]TermEntry, error) {
	return clarify.LoadVocab(fsys, path.Join("_shared", "term_map.yaml"))
}

// loadSoulOverride 读取 _shared/prompts/soul.md（平台灵魂段外置覆盖面）。文件缺失返回
// 空串（Registry.Soul 落到内置基座 DefaultSoul）；存在则为整段覆盖——剥离 HTML 注释后
// 空白同样视为未覆盖（模板态不产生注入）。
func loadSoulOverride(fsys fs.FS) (string, error) {
	raw, err := readSharedOptional(fsys, path.Join("_shared", "prompts", "soul.md"))
	if err != nil {
		return "", err
	}
	return stripHTMLComments(raw), nil
}

// loadEnvNotes 读取 _shared/env-notes.md（环境事实速查：部署侧静态备注，防把已知固化
// 现象误判为故障）。文件缺失或剥离注释后为空=未配置（运行时不注入）；读失败即报错。
func loadEnvNotes(fsys fs.FS) (string, error) {
	raw, err := readSharedOptional(fsys, path.Join("_shared", "env-notes.md"))
	if err != nil {
		return "", err
	}
	return stripHTMLComments(raw), nil
}

// htmlCommentRe HTML 注释块（含跨行）：模板说明与用户注释不进提示词。
var htmlCommentRe = regexp.MustCompile(`(?s)<!--.*?-->`)

// stripHTMLComments 剥离 HTML 注释块并去首尾空白。
func stripHTMLComments(s string) string {
	return strings.TrimSpace(htmlCommentRe.ReplaceAllString(s, ""))
}

// loadPack 解析单领域包：pack.yaml（api_version 门）→ 专家子目录（agent.yaml+ui.yaml）
// → disambiguation.yaml。逐词做跨包冲突分层判定；provenance.json 判定包来源
// （存在=market，Origin 取 base_url 域名；缺省 core）。
func loadPack(fsys fs.FS, pack string, defs *[]*AgentDef, entries *[]*RouteEntry, disamb *[]DisambigRule,
	packOf map[string]string, kwOwner map[string]kwFirst, disambOwner map[string]string, dgs *diagSink,
	chains *map[string]*ChainDef) (*PackMeta, error) {
	manifest, err := readYAML[PackManifest](fsys, path.Join(pack, "pack.yaml"))
	if err != nil {
		return nil, err
	}
	if manifest.APIVersion != PackAPIVersion {
		return nil, fmt.Errorf("%s pack.yaml api_version=%d 与平台契约 %d 不兼容（须升/降级包或平台）", pack, manifest.APIVersion, PackAPIVersion)
	}
	meta := &PackMeta{Name: ekitstringx.TakeOne(manifest.Name, pack), Dir: pack, Description: manifest.Description, Version: manifest.Version, APIVersion: manifest.APIVersion,
		DependsOn: manifest.DependsOn, Provides: manifest.Provides, Changelog: manifest.Changelog,
		RequiresCredentials: manifest.RequiresCredentials, Source: PackSourceCore}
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

	// chain.yaml 可选：包声明的诊断链。workflow/ 保留命名空间的白名单=平台已知链 + 本包链声明。
	var chain *ChainDef
	if raw, err := fs.ReadFile(fsys, path.Join(pack, "chain.yaml")); err == nil {
		chain = &ChainDef{}
		if err := yaml.Unmarshal(raw, chain); err != nil {
			return nil, fmt.Errorf("chain.yaml 解析: %w", err)
		}
		chain.Dir, chain.pack = pack, pack
		if !strings.HasPrefix(chain.Slug, "workflow/") {
			return nil, fmt.Errorf("chain slug %q 必须 workflow/ 前缀（链是编排入口，命名空间归平台）", chain.Slug)
		}
		if len(chain.Steps) == 0 {
			return nil, fmt.Errorf("chain %s 无步骤", chain.Slug)
		}
		for _, st := range chain.Steps {
			if strings.HasPrefix(st.Agent, "workflow/") {
				return nil, fmt.Errorf("chain %s 步骤 %s 非法：链步骤只能是叶子专家（治理闭环由平台衔接）", chain.Slug, st.Agent)
			}
		}
		// v2 节点规则与控制台模板同源（chain_v2.go）：包作者写 condition/approval/notify
		// 也走同一套校验——两源一条法律（spec 2026-09-18-chain-v2-workflow §3）。
		if probs := ValidateChainSteps(chain.Slug, chain.Steps); len(probs) > 0 {
			return nil, fmt.Errorf("chain %s 步骤校验失败: %s", chain.Slug, strings.Join(probs, "; "))
		}
		if chain.RoutePriority == "" {
			return nil, fmt.Errorf("chain %s 缺 route_priority（链入口须可路由）", chain.Slug)
		}
		if chain.RoutePriority == "P0" {
			return nil, fmt.Errorf("chain %s 禁用 P0（红线是专家域，链入口从 P1 起）", chain.Slug)
		}
		if (*chains)[chain.Slug] != nil {
			return nil, fmt.Errorf("chain slug 跨包重复: %s", chain.Slug)
		}
		(*chains)[chain.Slug] = chain
	}

	// analyzers.yaml 可选（A1 确定性巡检，spec 2026-09-14-aiops-uplift-design §1）：
	// 包声明 域 slug → 检查器组映射。缺失=零映射（patrolFlow 回落存量全量路径）；
	// 存在但解析失败/空壳即报错（fail-fast，拒绝半份映射静默上线）。组键合法性由
	// 检查源在调用时报错兜底（平台不耦合工具面组清单）。
	// source 可选（A7）：缺省 sysprobe；k8sgpt=该域 findings 由 k8sgpt analyze 采集
	//（经检查源适配器映射为统一 Finding 信封，见 scheduler/flows_k8sgpt.go）。
	packAnalyzerMap := map[string][]string{}
	packGroupOwner := map[string]string{}
	packAnalyzerSource := map[string]string{}
	if raw, err := fs.ReadFile(fsys, path.Join(pack, "analyzers.yaml")); err == nil {
		var doc struct {
			Analyzers []struct {
				Slug   string   `yaml:"slug"`
				Groups []string `yaml:"groups"`
				Source string   `yaml:"source"`
			} `yaml:"analyzers"`
		}
		if err := yaml.Unmarshal(raw, &doc); err != nil {
			return nil, fmt.Errorf("analyzers.yaml 解析: %w", err)
		}
		if len(doc.Analyzers) == 0 {
			return nil, fmt.Errorf("analyzers.yaml 存在但为空（删除文件=零映射，不留空壳）")
		}
		for _, e := range doc.Analyzers {
			if e.Slug == "" {
				return nil, fmt.Errorf("analyzers.yaml 条目缺 slug")
			}
			switch e.Source {
			case "", "sysprobe", "k8sgpt": // 白名单：新检查源显式扩表
			default:
				return nil, fmt.Errorf("analyzers.yaml 条目 %s source 非法: %q（sysprobe|k8sgpt）", e.Slug, e.Source)
			}
			if _, dup := packAnalyzerMap[e.Slug]; dup {
				return nil, fmt.Errorf("analyzers.yaml slug 重复: %s", e.Slug)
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
				return nil, fmt.Errorf("analyzers.yaml 条目 %s 无有效 groups", e.Slug)
			}
			// 组→域必须一一对应（实弹审计）：findings 按组键归并回声明域，同名组被两个
			// 域声明会串域解释/静默吞掉后声明域的检查面。
			for _, g := range gs {
				if prev, dup := packGroupOwner[g]; dup && prev != e.Slug {
					return nil, fmt.Errorf("analyzers.yaml 检查器组 %q 被 %s 与 %s 重复声明（组→域归并会串域）", g, prev, e.Slug)
				}
				packGroupOwner[g] = e.Slug
			}
			packAnalyzerMap[e.Slug] = gs
			if e.Source != "" && e.Source != "sysprobe" {
				packAnalyzerSource[e.Slug] = e.Source
			}
		}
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
		def.deriveSkills()
		if strings.HasPrefix(def.Slug, "workflow/") && !packKnownChains[def.Slug] {
			if chain == nil || def.Slug != chain.Slug {
				return nil, fmt.Errorf("%s: slug %q 触碰 workflow/ 保留命名空间（包内仅允许平台已知链入口 %v 或本包 chain.yaml 声明的链）", baseDir, def.Slug, packKnownChains)
			}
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
			return nil, fmt.Errorf("analyzers.yaml 引用非本包专家: %s", slug)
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
			return nil, nil, fmt.Errorf("_shared/%s 解析: %w", info.Name(), err)
		}
		def.deriveSkills()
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
			return fmt.Errorf("平台执行链校验失败: 必需成员 %s 未注册（scheduler 硬编码直派，缺了链路必断；检查 _shared/ 包内容）", target)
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
		return out, fmt.Errorf("%s 解析: %w", p, err)
	}
	return out, nil
}
