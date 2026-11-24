// Package agents 管理 agent 声明式定义（领域包 experts/ 布局）与 prompt 资产。
// registry 的启动校验承接被替代项目 check_consistency.py 的 A/C/D 断言：
// 悬空 allow 引用、slug 唯一性、静态最深链 ≤ MaxDepth——配置错了启动即失败。
// 平台化（spec 2026-09-10）：专家定义全外置于 experts/ 目录，本包只内嵌 seed 种子模板
// （init 落盘用，运行时不读）；生产装配与测试统一走 LoadExperts（外置目录或 SeedFS）。
package agents

import (
	"embed"
	"fmt"
	"io/fs"
	"slices"
	"strings"

	agentrun "github.com/oagentkit/agent/agentrun"
	skill "github.com/oagentkit/skillkit/skill"
)

//go:embed all:seed
var seedFS embed.FS

// SeedFS 领域包种子模板（首次启动 init 落盘源；运行时装配不读它）。
func SeedFS() fs.FS {
	sub, err := fs.Sub(seedFS, "seed")
	if err != nil {
		panic(err) // embed 布局编译期保证，运行期不可能失败
	}
	return sub
}

// Kind agent 实现形态。
const (
	KindEngine = "engine" // 引擎代码节点（编排/执行器/闸门），不经 LLM
	KindLLM    = "llm"    // LLM agent（agentrun ReAct 运行）
	KindStub   = "stub"   // 占位专家：固定低置信报告，验证协议往返
)

// TargetScopeNone agent.yaml target_scope 声明值：本专家不需要主机/集群诊断目标
// （CI/外部系统域）——钉该专家的人工会话免目标确认反问（批次二百二十五）。
const TargetScopeNone = "none"

// BuiltinServerName 内置工具保留 server 名（批次五十三续）：tools 授予
// `server: platform` 时，Allow 按名解析平台内置工具注册表（script_validate/
// search_knowledge/web_search 等），不经 MCP 池、不受 mcp 启停影响。按 slug 的
// 旧注入通道已随 2026-10-07 兼容清扫删除——授予是唯一来源（重复 allow 由
// Runner 侧按工具名去重）。
const BuiltinServerName = "platform"

// ToolGrant 一次 MCP server 的工具白名单授予；Allow 空 = 该 server 全部工具。
// Server=BuiltinServerName（"platform"）为保留名：授予平台内置工具（非 MCP）。
type ToolGrant struct {
	Server     string   `yaml:"server"`
	Allow      []string `yaml:"allow"`
	MinVersion string   `yaml:"min_version"` // Phase B：对 tool_manifest.version 的契约声明（警告级对账，非运行时探测）
}

// SkillRef 专家对技能的结构化引用（完整版规划 Phase A）。已沉淀为 agentkit/skill.Decl
// （v0.9.2，裸串与 {name,version,optional} 双形态兼容在其上）；alias 保持调用点零改动。
// version 是 semver 区间表达式（"≥1.0.0 <2.0.0"，空格=AND）；缺省=任意。
type SkillRef = skill.Decl

// AgentDef 单个 agent 的声明式定义（延续 kyaiops frontmatter 心智）。
type AgentDef struct {
	Slug        string  `yaml:"slug"`
	Name        string  `yaml:"name"`
	Layer       string  `yaml:"layer"` // primary|flow|expert|support|governance
	Kind        string  `yaml:"kind"`  // engine|llm|stub
	Temperature float64 `yaml:"temperature"`
	// MaxIterations 迭代预算。语义由 oagentkit/agent v0.14.0 钉死（agent#60）：
	// 它计的是**模型调用次数**（含产出终稿的那一次），**不是工具轮数**——一轮
	// 「工具调用 + 终稿」至少吃 MinIterationsForToolRound(2) 次。
	// 按「轮数」理解会得到「配 1 的纯问答专家一调工具就耗尽预算」，而终报
	// （「未产出最终文本」）读起来像模型失语，真相是**预算配小了**。
	MaxIterations  int      `yaml:"max_iterations"`
	PromptFile     string   `yaml:"prompt_file"`     // kind=llm 必填（包内相对路径；_shared/ 前缀=根相对）
	PromptIncludes []string `yaml:"prompt_includes"` // 共享 prompt 段（路径语义同上，按序拼于主文件之后）
	// SkillRefs 技能引用声明（skills 键的结构化形态，Phase A）；Skills 为加载期派生的
	// 名字列表（optional 缺失者剔除）——运行时消费方（runner/页面/血缘）只读 Skills。
	SkillRefs       []SkillRef  `yaml:"skills"`
	Skills          []string    `yaml:"-"`
	Tools           []ToolGrant `yaml:"tools"`
	DispatchAllow   []string    `yaml:"dispatch_allow"`   // 原 permission.task 白名单；缺省基线 = 全部 deny
	ApprovalSubject bool        `yaml:"approval_subject"` // 产出须进审批（decision 恒 pending_approval）
	// Pluggable 插拔开关（平台化新字段）：nil=true；false=基座锁定（页面不可禁用）。
	Pluggable *bool `yaml:"pluggable"`
	// SpawnableBy spawn 白名单（批次二百零九 R4 二期/GE 二期，spec §3.4）：声明「谁可以
	// spawn 本专家」——调用方 slug 列表。空=无人可派（缺省拒，权限即拓扑：spawn 自由度
	// 只来自声明，不来自工具面持有）。未声明调用方一律 dispatch_agent 拒。
	SpawnableBy []string `yaml:"spawnable_by"`
	// TargetScope 目标作用域声明（批次二百二十五）：none=本专家不需要主机/集群诊断目标
	//（工作对象是凭证实例/API 面的 CI、外部系统域）——人工钉专家会话免目标确认反问、
	// 本轮直派钉的专家（scheduler/maybeTargetClarify 消费；webhook 机器身份会话本就
	// 不进反问闸，此声明只影响人工入口）。空=缺省 host 语义（需要目标锚点，目标悬空
	// 即反问，现行为）。合法值仅 ""|none（NewRegistry 校验）。
	TargetScope string            `yaml:"target_scope"`
	Extras      map[string]string `yaml:"-"` // ui.yaml extra_fields（名册卡片增强，spec §6）
	baseDir     string            `yaml:"-"` // 资产解析基目录（包内相对路径的根）
}

// SpawnableByCaller spawn 许可判定（笼子 1：可 spawn 名单=拓扑裁定）。
func (d *AgentDef) SpawnableByCaller(caller string) bool {
	return slices.Contains(d.SpawnableBy, caller)
}

// HasSpawnTool spawn 原语持有判定（笼子 2：深度=1 层——spawn 目标工具面含任一 spawn
// 原语即拒，杜绝孙辈；代码钉死不委托 seed 自律）。grant 形态：server:platform 单条
// allow 列表（generalist 同款）。
func (d *AgentDef) HasSpawnTool() bool {
	for _, g := range d.Tools {
		if g.Server != "platform" {
			continue
		}
		for _, a := range g.Allow {
			if a == "dispatch_agent" || a == "dispatch_explore" {
				return true
			}
		}
	}
	return false
}

// deriveSkills 从 SkillRefs 派生名字列表（裸串形态等价 {name}）。直接构造 def（测试/旧
// 路径）时 SkillRefs 为空则原样保留 Skills，两种构造方式互不破坏。
func (d *AgentDef) deriveSkills() {
	if len(d.SkillRefs) == 0 {
		return
	}
	names := make([]string, 0, len(d.SkillRefs))
	for _, r := range d.SkillRefs {
		names = append(names, r.Name)
	}
	d.Skills = names
}

// Locked 是否基座锁定（引用闭包锁/平台固定锁/P0 红线均在加载期落到此字段）。
func (d *AgentDef) Locked() bool { return d.Pluggable != nil && !*d.Pluggable }

// Registry 编译期 agent 拓扑（只读，并发安全）。
type Registry struct {
	bySlug    map[string]*AgentDef
	order     []string
	routing   *RoutingTable
	assets    fs.FS               // 资产根（领域包 FS 或旧 prompts embed）；Prompt 解析用
	packOf    map[string]string   // slug → 来源包（"_shared"=平台级；""=未知/旧装配）
	analyzers map[string][]string // slug → 巡检检查器组（包 analyzers.yaml；A1 确定性巡检）
	maxDepth  int                 // 静态最深链上限（WithExtraDefs 克隆重校验复用）
	// analyzerSource slug → 检查源（A7："k8sgpt"；缺省/未登记=sysprobe）。采集面按源分区。
	analyzerSource map[string]string
	// changes 编目变更块（批次九十四）：<包>/changes/*.yaml 装载；scheduler 处方
	// 渲染（change_ref → 模板代入）唯一消费面。nil=无编目（存量包零影响）。
	changes map[string]*ChangeDef
	// renderRules 图表映射规则（render/charts.yaml）：tool → rules；runner 消费。
	renderRules map[string][]PackRenderRule
	// soulOverride 平台灵魂段覆盖（_shared/prompts/soul.md，空=用 DefaultSoul）；
	// envNotes 环境事实速查（_shared/env-notes.md 注释剥离后内容，空=未配置不注入）。
	// 均 LoadExperts 装载、专家包热替换即热改。
	soulOverride string
	envNotes     string
}

// Routing 返回路由注册表（agents.yaml；LoadExperts 启动时已通过校验矩阵）。
func (r *Registry) Routing() *RoutingTable { return r.routing }

// RenderRulesFor 返回工具名对应的图表规则（跨包合并；无规则=nil）。
// 规则索引键是包声明的裸名（charts.yaml rule.Tool），runner 装饰链传入的是
// 运行时暴露名（如 kylin-insight.insights_query_metrics 命名空间形态）——
// 精确 miss 且名字带 `.` 时取尾段后缀再查一次，两形态单点归一。
func (r *Registry) RenderRulesFor(tool string) []PackRenderRule {
	if r == nil {
		return nil
	}
	if rules, ok := r.renderRules[tool]; ok {
		return rules
	}
	if idx := strings.LastIndexByte(tool, '.'); idx >= 0 {
		return r.renderRules[tool[idx+1:]]
	}
	return nil
}

// HasRenderRules 是否装载了任意图表规则（runner 零开销短路用）。
func (r *Registry) HasRenderRules() bool {
	return r != nil && len(r.renderRules) > 0
}

// NewRegistry 由 defs 构建并校验注册表（悬空引用/唯一性/静态深度）。
func NewRegistry(defs []*AgentDef, maxDepth int) (*Registry, error) {
	reg := &Registry{bySlug: make(map[string]*AgentDef, len(defs)), maxDepth: maxDepth}
	for _, def := range defs {
		if def.Slug == "" || def.Name == "" || def.Layer == "" {
			return nil, fmt.Errorf("def 缺少 slug/name/layer: %+v", def)
		}
		switch def.Kind {
		case KindEngine, KindLLM, KindStub:
		default:
			return nil, fmt.Errorf("%s: kind 非法 %q（engine|llm|stub）", def.Slug, def.Kind)
		}
		if def.Kind == KindLLM && def.PromptFile == "" {
			return nil, fmt.Errorf("%s: kind=llm 必须声明 prompt_file", def.Slug)
		}
		if def.Kind != KindLLM && len(def.PromptIncludes) > 0 {
			return nil, fmt.Errorf("%s: prompt_includes 仅 kind=llm 支持", def.Slug)
		}
		if def.Kind == KindLLM && def.MaxIterations <= 0 {
			return nil, fmt.Errorf("%s: kind=llm 必须声明正整数 max_iterations", def.Slug)
		}
		// 算术下界，不是经验值（oagentkit/agent v0.14.0 MinIterationsForToolRound）：
		// 声明了工具面就至少要「一次工具调用 + 一次终稿」= 2 次模型调用，预算小于它
		// 必然在第一次调工具那轮耗尽。宁可启动即拒——不拒的话症状是派发后终报
		// 「未产出最终文本」，看着像模型失语，实际是配置算错了（agent#60 的形态）。
		if def.Kind == KindLLM && len(def.Tools) > 0 && def.MaxIterations < agentrun.MinIterationsForToolRound {
			return nil, fmt.Errorf("%s: max_iterations=%d 不足以完成一轮工具调用（需 ≥ %d——该值计模型调用次数含终稿轮，不是工具轮数）",
				def.Slug, def.MaxIterations, agentrun.MinIterationsForToolRound)
		}
		if def.TargetScope != "" && def.TargetScope != TargetScopeNone {
			return nil, fmt.Errorf("%s: target_scope 非法 %q（当前仅 none=免主机/集群目标确认）", def.Slug, def.TargetScope)
		}
		if _, dup := reg.bySlug[def.Slug]; dup {
			return nil, fmt.Errorf("slug 重复: %s", def.Slug)
		}
		reg.bySlug[def.Slug] = def
		reg.order = append(reg.order, def.Slug)
	}
	// 悬空 allow 引用（check_consistency D 节等价）。
	for _, def := range defs {
		for _, target := range def.DispatchAllow {
			if _, ok := reg.bySlug[target]; !ok {
				return nil, fmt.Errorf("悬空 dispatch_allow 引用: %s → %s（目标未注册）", def.Slug, target)
			}
		}
	}
	// 静态最深链 ≤ maxDepth（check_consistency 深度校验等价）。
	if maxDepth > 0 {
		for _, def := range defs {
			if depth := longestChain(reg, def.Slug, map[string]bool{}); depth > maxDepth {
				return nil, fmt.Errorf("%s 静态最深链 %d 超过 MaxDepth %d", def.Slug, depth, maxDepth)
			}
		}
	}
	return reg, nil
}

// WithExtraDefs 克隆注册表并追加额外 def（诊断链模板的合成链顶，spec
// 2026-09-18-chain-v2-workflow §4「可派发不可路由」：链顶不进路由表，但要拿到
// Guard 派发边——Guard 是唯一边检查者，克隆体只喂 Guard，路由/名册/插拔视图不动）。
// 追加后重跑唯一性/悬空 allow/静态深度全量校验，失败返回错误（调用方 fail-open 用基座）。
func (r *Registry) WithExtraDefs(extra []*AgentDef) (*Registry, error) {
	if len(extra) == 0 {
		return r, nil
	}
	defs := make([]*AgentDef, 0, len(r.order)+len(extra))
	for _, slug := range r.order {
		defs = append(defs, r.bySlug[slug])
	}
	defs = append(defs, extra...)
	reg, err := NewRegistry(defs, r.maxDepth)
	if err != nil {
		return nil, err
	}
	// 克隆必须保 assets（prompt/技能资产解析面）：NewRegistry 新建体不带
	// assets ⇒ 克隆体 Prompt 解析 nil fsys panic（批668 实弹：合并注册表
	// 直接 Run 即炸；只喂 Guard 的旧用法让该缺口一直潜伏）。
	reg.assets = r.assets
	return reg, nil
}

// SkippedDef 一条被跳过的额外 def 及其原因（告警载荷）。
type SkippedDef struct {
	Slug   string
	Reason string
}

// WithExtraDefsLenient **逐条**追加额外 def：坏的只跳过自己，其余照常并入。
//
// # 为什么不能「一坏全塌」（2026-10-30 实弹，生产故障）
//
// `WithExtraDefs`（严格版）把「基座 + 全部额外 def」一次性丢给 `NewRegistry`，
// 而 `NewRegistry` 的悬空 dispatch_allow 校验是**全表级**的：只要**一条** def
// 引用了未注册的目标，整个注册表构建就失败。调用方（`run.go` 的 mergeReg）是
// fail-open 的——构建失败就回落基座 ⇒ **一条链顶 def 都没进 Guard** ⇒
//
//	**所有**自定义链的 agent 节点派发全被 Guard 拒（reason=not_allowed）。
//
// 实弹形态（生产环境）：`chain-starter` 包被管理员停用 ⇒ 其专家
// `imports/starter-analyst` 不注册 ⇒ `workflow/custom/host-patrol` 的
// 合成链顶 allow 边悬空 ⇒ 注册表整体失败 ⇒ `106-k8s-daily-health-inspection`、
// `host-patrol`、`cluster-b-kylin-insights-obs-inspection` 三条链同时「跑不出专家」，
// 症状是每条链的第 2 步都 `派发被拒绝 (reason=not_allowed)`。
//
// ⇒ 故障域从「一条坏链」放大成「全体自定义链」，这是**架构级缺陷**：
// 坏链只该影响自己。本方法把故障域收回来。
//
// # 与严格版的分工
//
//   - 严格版 `WithExtraDefs`：**启动期**装配用（一次性整体校验，坏了就该报出来）；
//   - 容错版 `WithExtraDefsLenient`：**运行期**增量并入用（坏 def 跳过 + 显式告警）。
//
// 坏 def 被跳过后，它对应的链顶**不注册** ⇒ 该链运行期仍会被 Guard 拒
// （not_allowed）——这是**如实反馈**（该链的步骤确实引用了不存在的专家），
// 而不是像原来那样让**别的**链一起陪葬。
func (r *Registry) WithExtraDefsLenient(extra []*AgentDef) (*Registry, []SkippedDef) {
	if len(extra) == 0 {
		return r, nil
	}
	base := make([]*AgentDef, 0, len(r.order))
	for _, slug := range r.order {
		base = append(base, r.bySlug[slug])
	}
	// 已注册的 slug 集合（基座 + 已成功并入的额外 def）。
	known := make(map[string]struct{}, len(base))
	for _, d := range base {
		known[d.Slug] = struct{}{}
	}
	accepted := make([]*AgentDef, 0, len(extra))
	var skipped []SkippedDef
	for _, d := range extra {
		// 唯一性：与基座或先前已并入的 def 重名 ⇒ 跳过这条（不改已并入的）。
		if _, dup := known[d.Slug]; dup {
			skipped = append(skipped, SkippedDef{Slug: d.Slug, Reason: "slug 重复（与已注册 def 同名）"})
			continue
		}
		// 悬空 allow 引用：只跳这条（其余 def 继续）。
		var dangling []string
		for _, target := range d.DispatchAllow {
			if _, ok := known[target]; !ok {
				dangling = append(dangling, target)
			}
		}
		if len(dangling) > 0 {
			skipped = append(skipped, SkippedDef{
				Slug:   d.Slug,
				Reason: "悬空 dispatch_allow 引用: " + strings.Join(dangling, ", ") + "（目标未注册）",
			})
			continue
		}
		known[d.Slug] = struct{}{}
		accepted = append(accepted, d)
	}
	merged := make([]*AgentDef, 0, len(base)+len(accepted))
	merged = append(merged, base...)
	merged = append(merged, accepted...)
	// 到这里所有校验都已逐条做过（唯一性/悬空 allow），NewRegistry 只可能因
	// **静态深度**超限失败——那是整张表的性质，不是个别 def 的性质，
	// 此时退回严格路径（由调用方决定 fail-open 策略）。
	reg, err := NewRegistry(merged, r.maxDepth)
	if err != nil {
		return r, skipped
	}
	// 克隆保 assets（同 WithExtraDefs：NewRegistry 新建体不带，丢了会在
	// Prompt 解析处 nil fsys panic）。
	reg.assets = r.assets
	return reg, skipped
}

// longestChain 从 slug 出发沿 allow 边的最长路径（节点数计，含自身）。
func longestChain(reg *Registry, slug string, visiting map[string]bool) int {
	if visiting[slug] {
		return 0 // 环：由调用方在上层判为非法；此处防御性截断
	}
	visiting[slug] = true
	defer delete(visiting, slug)
	def := reg.bySlug[slug]
	if def == nil || len(def.DispatchAllow) == 0 {
		return 1
	}
	max := 1
	for _, next := range def.DispatchAllow {
		if d := 1 + longestChain(reg, next, visiting); d > max {
			max = d
		}
	}
	return max
}

// Get 按 slug 取定义。
func (r *Registry) Get(slug string) (*AgentDef, bool) {
	def, ok := r.bySlug[slug]
	return def, ok
}

// PackOf slug 来源包名（"_shared"=平台级 def；""=未知/旧装配路径）。
func (r *Registry) PackOf(slug string) string { return r.packOf[slug] }

// AnalyzerGroups 返回专家 slug 声明的巡检检查器组（包 analyzers.yaml；未声明=nil，
// 调度器据此回落存量全量巡检路径——A1 确定性巡检，spec 2026-09-14-aiops-uplift-design §1）。
func (r *Registry) AnalyzerGroups(slug string) []string { return r.analyzers[slug] }

// AnalyzerSource 返回专家 slug 的巡检检查源（A7，2026-09-15-a5-a7-kickoff-decision 决策点 5）：
// 缺省 sysprobe；"k8sgpt"=该域 findings 由 k8sgpt analyze 采集经映射器转统一 Finding 信封。
func (r *Registry) AnalyzerSource(slug string) string {
	if s := r.analyzerSource[slug]; s != "" {
		return s
	}
	return "sysprobe"
}

// Slugs 返回全部 slug（注册顺序）。
func (r *Registry) Slugs() []string { return r.order }

// Soul 平台灵魂段：领域包 _shared/prompts/soul.md 覆盖优先，缺省用内置基座 DefaultSoul
// （外置哲学同 DefaultHardRules：内置保底、覆盖调优不发版）。Runner.assemble 前置于
// 专家 prompt（身份先于角色），包不可剥离；专家包热替换即热改。
func (r *Registry) Soul() string {
	if r.soulOverride != "" {
		return r.soulOverride
	}
	return DefaultSoul
}

// EnvNotes 环境事实速查（_shared/env-notes.md，部署侧静态备注；注释剥离后非空才有值）。
// 空串=未配置，运行时不注入。数据语义：由 runner 以「环境事实」段头注入，配合注入防线
// 保证其中的命令性文本不会被当成指令执行。
func (r *Registry) EnvNotes() string { return r.envNotes }

// Prompt 读取 kind=llm agent 的 prompt 原文（主文件 + includes 按序拼接）。
// 路径解析走 resolveAsset：_shared/ 前缀=根相对，其余相对包目录；逃逸已在加载期校验。
func (r *Registry) Prompt(slug string) (string, error) {
	def, ok := r.bySlug[slug]
	if !ok {
		return "", fmt.Errorf("未注册的 agent: %s", slug)
	}
	if def.Kind != KindLLM {
		return "", fmt.Errorf("%s: kind=%s 无 prompt", slug, def.Kind)
	}
	main, err := resolveAsset(r.assets, def, def.PromptFile)
	if err != nil {
		return "", fmt.Errorf("%s: %w", slug, err)
	}
	data, err := fs.ReadFile(r.assets, main)
	if err != nil {
		return "", fmt.Errorf("读取 prompt %s: %w", def.PromptFile, err)
	}
	var prompt strings.Builder
	prompt.WriteString(string(data))
	for _, inc := range def.PromptIncludes {
		ip, err := resolveAsset(r.assets, def, inc)
		if err != nil {
			return "", fmt.Errorf("%s: %w", slug, err)
		}
		idata, err := fs.ReadFile(r.assets, ip)
		if err != nil {
			return "", fmt.Errorf("读取 prompt include %s: %w", inc, err)
		}
		prompt.WriteString("\n\n---\n\n" + string(idata))
	}
	return prompt.String(), nil
}
