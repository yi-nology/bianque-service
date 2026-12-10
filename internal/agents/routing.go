// 路由注册表（agents.yaml，唯一路由事实源）——对齐《路由表设计规范》。
// 数据与算法分离：本文件只管数据结构与启动校验（校验矩阵），三层匹配算法在 scheduler/intent.go。
package agents

import (
	_ "embed"
	"fmt"
	"slices"
	"strings"

	ekiterrors "github.com/oekit/pkg/errors"

	"gopkg.in/yaml.v3"

	clarify "github.com/oagentkit/agent/clarify"
	routerkit "github.com/oagentkit/agent/router"
)

// 路由优先级（规范 §4：P0 安全红线 … P5 概念自答，P6 专业层兜底）。
var priorityRank = map[string]int{
	"P0": 0, "P1": 1, "P2": 2, "P3": 3, "P4": 4, "P5": 5, "P6": 6,
}

// routeGroup 枚举（规范 §2.3：OS 领域分组）。
var validGroups = map[string]bool{
	"system": true, "storage": true, "network": true, "middleware": true,
	"infra": true, "security": true, "offline": true, "tooling": true,
	"knowledge": true, "status_query": true, "-": true,
}

// bareWords 裸泛词表（规范 §6：单独出现区分度≈0，P6 条目 route_keywords 禁用，须复合限定）。
// 仅约束 P6：P0-P4 为流程/工具入口词，入口词即功能名（如 日志→日志分析），不在此列。
var bareWords = []string{
	"应用", "故障", "性能", "源", "驱动", "温度", "磁盘", "连接", "内核", "存储",
	"线程", "中断", "异常", "服务", "资源", "问题", "cpu", "内存", "进程", "端口",
	"网络", "文件", "io",
}

// 词表匹配内核（否定守门/词边界/排除构式）已沉淀 agentkit/router v0.9.4。
// bianque 保留原 API 薄转发——全仓调用面（硬规则/消歧/关键词/症状/巡检裁剪）不动；
// 否定守门观测钩子直接注册到 agentkit/router.OnNegationHit（main 装配）。
// KeywordHit 词表命中判定（子串 + 否定前置守门）。
func KeywordHit(lowerInput, keyword string) bool {
	return routerkit.KeywordHit(lowerInput, keyword)
}

// KeywordHitBoundary 词边界变体：拉丁词（kill）杜绝 skill/killed 误命中；中文词不受影响。
func KeywordHitBoundary(lowerInput, keyword string) bool {
	return routerkit.KeywordHitBoundary(lowerInput, keyword)
}

// KeywordHitBoundaryExcept 词边界 + mask 构式 + 否定守门三重判定（硬规则边界词用）。
func KeywordHitBoundaryExcept(lowerInput, keyword string, masks []string) bool {
	return routerkit.KeywordHitBoundaryExcept(lowerInput, keyword, masks)
}

// KeywordHitExcept 排除构式变体：命中落在 mask 短语（怎么执行/可执行文件）内部该处作废。
func KeywordHitExcept(lowerInput, keyword string, masks []string) bool {
	return routerkit.KeywordHitExcept(lowerInput, keyword, masks)
}

// HardRule 治理硬规则（处置/执行意图确定性命中，不咨询 LLM/消歧/关键词表）。
// 数据外置：experts/_shared/hard_rules.yaml（词面调优不发版）；缺文件时用 DefaultHardRules。
// BoundaryKeywords 走词边界判定（KeywordHitBoundary）：kill 这类拉丁词防「skill/killed」
// 误命中；Keywords 保持子串语义（CJK 词不受边界影响，且「ssh执行」这类混排不受牵连）。
type HardRule struct {
	Keywords         []string `yaml:"keywords"`          // 子串匹配（含否定守门）
	BoundaryKeywords []string `yaml:"boundary_keywords"` // 词边界匹配（拉丁词）
	Excludes         []string `yaml:"excludes"`          // 非处置构式表：处置词落在构式内部该处作废
	Priority         string   `yaml:"priority"`
	Target           string   `yaml:"target"`
	Reason           string   `yaml:"reason"`
}

// DefaultHardRules 内置硬规则基座（领域包 _shared/hard_rules.yaml 缺失/旧单文件装配时的兜底，
// 与 2026-09-12 意图加固批次的代码版语义一致，仅 kill 改词边界判定）。
func DefaultHardRules() []HardRule {
	return []HardRule{{
		Keywords:         []string{"执行", "提交运行", "立即运行"},
		BoundaryKeywords: []string{"kill"},
		Excludes: []string{
			// 问句构式：询问执行方式而非下达执行指令。
			"怎么执行", "如何执行", "咋执行", "能否执行", "能不能执行", "可不可以执行",
			"可以执行吗", "执行吗", "执行么",
			// 名词性短语：执行是宾语/定语（计划、结果、日志……），不是祈使。
			"可执行", "执行计划", "执行方案", "执行历史", "执行记录", "执行结果",
			"执行日志", "执行进度", "执行状态", "执行方式", "执行方法",
			"执行报告", "执行说明", "执行文档", "执行教程",
		},
		Priority: "P1", Target: "workflow/fault-diagnosis", Reason: "明确处置/执行意图（硬规则）",
	}}
}

// TermClarify 标准化反问模板（term_map 条目 vague=true 时必填）：选项即可枚举回答
// （确定性衔接按序数/包含匹配回填细分维度），fallback 是必带的逃生选项（「不清楚，全面查」）。
// 已沉淀 agentkit/clarify（v0.9.7），此处别名维持引用稳定。
type TermClarify = clarify.Options

// TermEntry 口语→标准症状术语映射条目（输入标准化层，spec 2026-09-14-input-standardization §3）。
// 归一只补充语义不改路由：词表命中产出 standard_symptom 槽位（词表治本，LLM 同名槽位不可推翻）。
// Word 子串匹配（KeywordHit 含否定守门）；声明序即匹配优先级——specific 词条须声明在泛词之前。
// 已沉淀 agentkit/clarify（v0.9.7），此处别名维持引用稳定。
type TermEntry = clarify.Entry

// DisambigContext 消歧上下文规则：context 与用户输入取交集，非空即命中；"*" 为兜底。
type DisambigContext struct {
	Context []string `yaml:"context"` // 显式词表；context_from_symptoms 非空时与其派生词合并
	// ContextFromSymptoms 派生源 slug：加载期展开为该条目 symptoms+route_keywords（单一事实源，
	// 消歧词表不再与专家 symptoms 双份维护）。与 Context 显式词表叠加（extras 语义）。
	ContextFromSymptoms string `yaml:"context_from_symptoms"`
	Target              string `yaml:"target"` // action=clarify 时可空
	Action              string `yaml:"action"` // 空=路由到 target；clarify=向用户澄清（note 为话术）
	Note                string `yaml:"note"`
}

// DisambigRule 一条消歧规则（冲突关键词 + 有序上下文分流）。
type DisambigRule struct {
	Keyword string            `yaml:"keyword"`
	Rules   []DisambigContext `yaml:"rules"`
}

// DispatchPolicy 专家调度策略（专家调度设计 2026-09-24 阶段一）：意图选路之后「失败怎么
// 容错」的数据面。指针字段区分「未声明」（回落表级/代码缺省）与「显式声明（含显式关闭）」。
type DispatchPolicy struct {
	// SameDomainFailover 同 route_group 改派次数上限；0=禁用改派；nil=回落缺省（1）。
	SameDomainFailover *int `yaml:"same_domain_failover"`
	// CrossDomain 瞬态错误（超时/连接类）在同域改派耗尽后允许跨 route_group 兜底一次；
	// 权限/审批类错误永不跨域。nil=回落缺省（false）。
	CrossDomain *bool `yaml:"cross_domain"`
}

// Effective 解析指针语义：本条目声明优先，未声明字段回落表级缺省，再回落代码缺省 (1,false)。
func (p DispatchPolicy) Effective(def DispatchPolicy) DispatchPolicy {
	out := DispatchPolicy{SameDomainFailover: def.SameDomainFailover, CrossDomain: def.CrossDomain}
	if p.SameDomainFailover != nil {
		out.SameDomainFailover = p.SameDomainFailover
	}
	if p.CrossDomain != nil {
		out.CrossDomain = p.CrossDomain
	}
	return out
}

// Resolved 解析完成的策略值（指针已落定）。
func (p DispatchPolicy) Resolved() (sameDomain int, crossDomain bool) {
	n := 1 // 代码缺省：同域一次（存量行为）
	if p.SameDomainFailover != nil {
		n = *p.SameDomainFailover
	}
	if n < 0 {
		n = 0
	}
	if p.CrossDomain != nil {
		return n, *p.CrossDomain
	}
	return n, false
}

// RouteEntry 单个 agent 的路由条目。
type RouteEntry struct {
	Slug             string          `yaml:"slug"`
	RoutePriority    string          `yaml:"route_priority"`     // P0-P6（登记即参与路由，"-" 条目不应出现在本表）
	RouteKeywords    []string        `yaml:"route_keywords"`     // 高区分度复合词，路由入口
	WantPlanKeywords []string        `yaml:"want_plan_keywords"` // bianque 扩展：命中即带方案意图（进故障链方案环节）
	RouteGroup       string          `yaml:"route_group"`        // OS 领域分组，P6 兜底粗筛
	Domain           []string        `yaml:"domain"`             // 专业域，组内细分
	Symptoms         []string        `yaml:"symptoms"`           // 详细症状词（允许泛词），P6 组内精确匹配
	RouteDesc        string          `yaml:"route_desc"`         // LLM 路由描述覆盖；缺省由 slug+keywords 生成
	Dispatch         *DispatchPolicy `yaml:"dispatch"`           // 调度策略覆盖（改派次数/跨域；nil=回落表级缺省）

	pack string `yaml:"-"` // 来源领域包（跨包冲突判定与名册归属）
}

// RoutingTable 路由注册表（只读，并发安全；entries 已按 P0→P6 排序，同优先级保持登记序）。
type RoutingTable struct {
	Disambiguation   []DisambigRule  `yaml:"disambiguation"`
	Agents           []*RouteEntry   `yaml:"agents"`
	HardRules        []HardRule      `yaml:"-"`                 // 治理硬规则（_shared/hard_rules.yaml，LoadExperts 装载；空 = 用 DefaultHardRules）
	TermMap          []TermEntry     `yaml:"-"`                 // 口语→标准症状术语（_shared/term_map.yaml，LoadExperts 装载；缺文件 = nil）
	DispatchDefaults *DispatchPolicy `yaml:"dispatch_defaults"` // 表级调度策略缺省（_shared/agents.yaml；条目未声明段回落至此）

	entries []*RouteEntry
	bySlug  map[string]*RouteEntry
}

// Entries 返回全部条目（P0→P6 排序）。
func (t *RoutingTable) Entries() []*RouteEntry { return t.entries }

// EffectiveHardRules 生效的治理硬规则：领域包声明优先，缺省用内置基座。
func (t *RoutingTable) EffectiveHardRules() []HardRule {
	if len(t.HardRules) > 0 {
		return t.HardRules
	}
	return DefaultHardRules()
}

// BySlug 按目标 slug 查条目。
func (t *RoutingTable) BySlug(slug string) (*RouteEntry, bool) {
	e, ok := t.bySlug[slug]
	return e, ok
}

// DisambigRules 返回消歧规则（原序）。
func (t *RoutingTable) DisambigRules() []DisambigRule { return t.Disambiguation }

// TermDimensions 全部标准维度键（去重、字典序）：LLM standard_symptom 槽位的合法菜单，
// 由词表数据派生，不另维护一份清单。空词表返回空——调度器据此不加槽位（零行为变化）。
func (t *RoutingTable) TermDimensions() []string {
	seen := make(map[string]bool, len(t.TermMap))
	dims := make([]string, 0, len(t.TermMap))
	for _, e := range t.TermMap {
		if !seen[e.Dimension] {
			seen[e.Dimension] = true
			dims = append(dims, e.Dimension)
		}
	}
	slices.Sort(dims)
	return dims
}

// SymptomsHit 输入（须已小写）命中该 slug 条目的任一 symptoms 词即 true。
// 巡检域裁剪判据（scheduler patrolFlow 用）：词表仍以 agents.yaml 为唯一事实源，
// 调度器不硬编码领域词。条目不存在或无 symptoms → false。走 KeywordHit（含否定守门：
// 「磁盘没有问题」的全身体检不裁掉 IO 域之外的域，也不因这句把 IO 域强留下来——
// 被否定的症状词不作数）。
func (t *RoutingTable) SymptomsHit(slug, lowerInput string) bool {
	e, ok := t.bySlug[slug]
	if !ok {
		return false
	}
	for _, s := range e.Symptoms {
		if KeywordHit(lowerInput, s) {
			return true
		}
	}
	return false
}

// LoadRoutingTable 解析并按校验矩阵全量校验路由表；任何一项不过即返回错误（启动失败）。
// 仅供测试装配（agents_test 校验矩阵用例）；生产装配走 LoadExperts → ValidateAndBuild。
// 校验矩阵（规范 §8 + bianque 补充）：
//  1. 悬空目标：路由/消歧 target 必须已在 defs 注册
//  2. 调度可达：target 必须在调度主节点（layer=primary）dispatch_allow 内（登记后须开权限）
//  3. 不路由 stub：P0-P5 条目目标 kind 不得为 stub
//  4. 关键词无重叠：P0-P5 关键词跨条目重叠时必须有同名消歧规则
//  5. 消歧有兜底：每条消歧规则必须含 context "*"
//  6. 每级有覆盖：P0-P4 各至少一个条目
//  7. 分组合法：route_group ∈ OS 领域枚举
//  8. 泛词已复合化：P6 条目 route_keywords 无裸泛词
//  9. 派生源在表：消歧 context_from_symptoms 必须指向已登记条目（展开为其 symptoms+route_keywords）
//
// 约定（不机器强制）：本仓库路由表不把消歧关键词同时写进 route_keywords——消歧层先行，重复登记是死词。
func LoadRoutingTable(data []byte, reg *Registry) (*RoutingTable, error) {
	var tbl RoutingTable
	if err := yaml.Unmarshal(data, &tbl); err != nil {
		return nil, ekiterrors.Wrap(err, "路由表解析失败")
	}
	return ValidateAndBuild(&tbl, reg, nil, nil)
}

// ValidateAndBuild 对已解析的路由表做校验矩阵并构建索引（LoadRoutingTable 的结构体直传
// 入口——领域包加载器 packs.go 解析出 entries/disamb 后复用）。groups=nil 用默认组合法
// 清单（旧单文件装配路径）；dgs 非 nil 时接收非致命警告（批次五十三：诊断码协议）。
func ValidateAndBuild(tbl *RoutingTable, reg *Registry, groups []string, dgs *diagSink) (*RoutingTable, error) {
	// 调度主节点 allow 边（新增专家三步之③的机器检查）。
	var allow map[string]struct{}
	for _, slug := range reg.Slugs() {
		def, _ := reg.Get(slug)
		if def.Layer == "primary" {
			allow = make(map[string]struct{}, len(def.DispatchAllow))
			for _, t := range def.DispatchAllow {
				allow[t] = struct{}{}
			}
			break
		}
	}
	if allow == nil {
		return nil, ekiterrors.New("路由表校验失败: 注册表缺少 layer=primary 的调度主节点")
	}

	// 组合法性清单（平台化：数据化到 _shared/agents.yaml，新包可扩组；nil=内置默认）。
	// "-"（未分组）是结构值而非领域组，任何清单下都合法（规范：flow 层可不分组）。
	groupSet := validGroups
	if groups != nil {
		groupSet = make(map[string]bool, len(groups)+1)
		for _, g := range groups {
			groupSet[g] = true
		}
		groupSet["-"] = true
	}

	if err := validateRouteEntries(tbl, reg, allow, groupSet); err != nil {
		return nil, err
	}
	if err := validateDisambiguation(tbl, reg, allow); err != nil {
		return nil, err
	}
	if err := validateHardRules(tbl, reg, allow); err != nil {
		return nil, err
	}
	if err := validateTermMap(tbl, reg, dgs); err != nil {
		return nil, err
	}

	// 排序（稳定：同优先级保持登记序）+ LLM 路由名唯一性。
	tbl.entries = slices.Clone(tbl.Agents)
	slices.SortStableFunc(tbl.entries, func(a, b *RouteEntry) int {
		return priorityRank[a.RoutePriority] - priorityRank[b.RoutePriority]
	})
	tails := map[string]string{}
	for slug := range tbl.bySlug {
		tail := RouteTail(slug)
		if prev, hit := tails[tail]; hit {
			return nil, ekiterrors.Newf("路由表校验失败: LLM 路由名冲突 %q（%s / %s）", tail, prev, slug)
		}
		tails[tail] = slug
	}
	return tbl, nil
}

// validateRouteEntries 路由条目校验矩阵（ValidateAndBuild 拆出）：优先级合法/条目唯一/
// 悬空目标/allow 边可达/非 stub/P0 锁定/分组合法/P6 裸泛词/P0-P5 关键词重叠须消歧/
// P0-P4 每级有覆盖；顺带建 bySlug 索引。
func validateRouteEntries(tbl *RoutingTable, reg *Registry, allow map[string]struct{},
	groupSet map[string]bool) error {
	disambigKw := make(map[string]bool, len(tbl.Disambiguation))
	for _, d := range tbl.Disambiguation {
		disambigKw[d.Keyword] = true
	}
	tbl.bySlug = make(map[string]*RouteEntry, len(tbl.Agents))
	kwOwner := map[string]string{} // P0-P5 关键词 → 首个条目 slug（重叠检测）
	covered := map[string]bool{}   // P0-P4 覆盖
	for _, e := range tbl.Agents {
		rank, ok := priorityRank[e.RoutePriority]
		if !ok {
			return ekiterrors.Newf("路由表校验失败: %s 优先级非法 %q（P0-P6）", e.Slug, e.RoutePriority)
		}
		if _, dup := tbl.bySlug[e.Slug]; dup {
			return ekiterrors.Newf("路由表校验失败: 条目重复 %s", e.Slug)
		}
		def, registered := reg.Get(e.Slug)
		if !registered {
			return ekiterrors.Newf("路由表校验失败: 悬空路由目标 %s（未在 defs 注册，先完成三步之①）", e.Slug)
		}
		if _, ok := allow[e.Slug]; !ok {
			return ekiterrors.Newf("路由表校验失败: 目标 %s 不在调度主节点 allow 边（登记后须开权限，三步之③）", e.Slug)
		}
		if rank <= 5 && def.Kind == KindStub {
			return ekiterrors.Newf("路由表校验失败: P0-P5 不得路由 stub 专家: %s（kind=stub）", e.Slug)
		}
		if e.RoutePriority == "P0" && !def.Locked() {
			return ekiterrors.Newf("路由表校验失败: P0 红线条目 %s 必须声明 pluggable: false（安全红线不插拔）", e.Slug)
		}
		if e.RouteGroup == "" {
			e.RouteGroup = "-" // 流程层条目可不分组（规范：flow 层 route_group "-"）
		}
		if !groupSet[e.RouteGroup] {
			return ekiterrors.Newf("路由表校验失败: %s route_group 非法 %q（合法清单见 _shared/agents.yaml route_groups）", e.Slug, e.RouteGroup)
		}
		if rank == 6 {
			for _, kw := range e.RouteKeywords {
				if slices.Contains(bareWords, strings.ToLower(kw)) {
					return ekiterrors.Newf("路由表校验失败: P6 条目 %s route_keywords 含裸泛词 %q（须复合限定，如 磁盘满>磁盘）", e.Slug, kw)
				}
			}
		}
		if rank <= 5 {
			for _, kw := range e.RouteKeywords {
				if prev, hit := kwOwner[kw]; hit && prev != e.Slug && !disambigKw[kw] {
					return ekiterrors.Newf("路由表校验失败: 关键词 %q 在 P0-P5 重叠（%s / %s）且无同名消歧规则（规范：重叠必须补充消歧）", kw, prev, e.Slug)
				} else if !hit {
					kwOwner[kw] = e.Slug
				}
			}
		}
		if rank <= 4 {
			covered[e.RoutePriority] = true
		}
		tbl.bySlug[e.Slug] = e
	}
	for _, p := range []string{"P0", "P1", "P2", "P3", "P4"} {
		if !covered[p] {
			return ekiterrors.Newf("路由表校验失败: %s 层无任何路由条目（校验矩阵：每级有覆盖）", p)
		}
	}
	return nil
}

// validateDisambiguation 消歧规则校验矩阵（ValidateAndBuild 拆出）：兜底必填、目标合法、
// context_from_symptoms 派生展开（slug 必须已在表中——展开就地写回规则体）。
func validateDisambiguation(tbl *RoutingTable, reg *Registry, allow map[string]struct{}) error {
	for di, d := range tbl.Disambiguation {
		if len(d.Rules) == 0 {
			return ekiterrors.Newf("路由表校验失败: 消歧规则 %q 无 context 规则", d.Keyword)
		}
		hasFallback := false
		for ci, c := range d.Rules {
			if c.ContextFromSymptoms != "" {
				src, ok := tbl.bySlug[c.ContextFromSymptoms]
				if !ok {
					return ekiterrors.Newf("路由表校验失败: 消歧规则 %q 派生源 %s 不在路由表（context_from_symptoms 须指向已登记条目）", d.Keyword, c.ContextFromSymptoms)
				}
				// 派生 = 派生源 symptoms + route_keywords，追加在显式词之后（显式词作 extras 补充）。
				merged := slices.Clone(c.Context)
				merged = append(merged, src.Symptoms...)
				merged = append(merged, src.RouteKeywords...)
				tbl.Disambiguation[di].Rules[ci].Context = merged
				c = tbl.Disambiguation[di].Rules[ci]
			}
			if slices.Equal(c.Context, []string{"*"}) {
				hasFallback = true
			}
			if c.Action == "clarify" {
				if c.Note == "" {
					return ekiterrors.Newf("路由表校验失败: 消歧规则 %q 的 clarify 分支缺 note（澄清话术）", d.Keyword)
				}
				continue
			}
			if c.Target == "" {
				return ekiterrors.Newf("路由表校验失败: 消歧规则 %q 存在无 target 且非 clarify 的分支", d.Keyword)
			}
			if _, ok := reg.Get(c.Target); !ok {
				return ekiterrors.Newf("路由表校验失败: 消歧规则 %q 悬空目标 %s", d.Keyword, c.Target)
			}
			if _, ok := allow[c.Target]; !ok {
				return ekiterrors.Newf("路由表校验失败: 消歧规则 %q 目标 %s 不在调度主节点 allow 边", d.Keyword, c.Target)
			}
		}
		if !hasFallback {
			return ekiterrors.Newf("路由表校验失败: 消歧规则 %q 缺 context:\"*\" 兜底（校验矩阵：消歧有兜底）", d.Keyword)
		}
	}
	return nil
}

// validateHardRules 治理硬规则校验（ValidateAndBuild 拆出）：目标可达、非 stub、优先级
// 合法、词表非空（处置意图是确定性兜底，空词表等于红线裸奔）；目标必须与条目登记
// 一致可达（与路由条目同一 allow 边）。
func validateHardRules(tbl *RoutingTable, reg *Registry, allow map[string]struct{}) error {
	for _, hr := range tbl.HardRules {
		if len(hr.Keywords) == 0 && len(hr.BoundaryKeywords) == 0 {
			return ekiterrors.Newf("路由表校验失败: 硬规则 %q 无任何命中词（keywords/boundary_keywords 至少一项）", hr.Reason)
		}
		if _, ok := priorityRank[hr.Priority]; !ok {
			return ekiterrors.Newf("路由表校验失败: 硬规则 %q 优先级非法 %q（P0-P6）", hr.Reason, hr.Priority)
		}
		def, registered := reg.Get(hr.Target)
		if !registered {
			return ekiterrors.Newf("路由表校验失败: 硬规则悬空目标 %s", hr.Target)
		}
		if def.Kind == KindStub {
			return ekiterrors.Newf("路由表校验失败: 硬规则不得路由 stub 专家: %s", hr.Target)
		}
		if _, ok := allow[hr.Target]; !ok {
			return ekiterrors.Newf("路由表校验失败: 硬规则目标 %s 不在调度主节点 allow 边", hr.Target)
		}
	}
	return nil
}

// validateTermMap 输入标准化词表校验（ValidateAndBuild 拆出）：内在校验（word 唯一/
// 维度键规范/vague⟺clarify 完整）已沉淀 agentkit/clarify（v0.9.7），此处委托并保留
// 「路由表校验失败」前缀；宿主拓扑面留在此——domain 已注册、vague 词条与专家
// route_keywords 同词告警不阻塞（该词会被反问劫持已能确定性路由的输入，属词面维护
// 失误但可运行；路由优先级不变，反问只发生在故障链/方案意图场景）。
func validateTermMap(tbl *RoutingTable, reg *Registry, dgs *diagSink) error {
	if err := clarify.Validate(tbl.TermMap); err != nil {
		return ekiterrors.Wrap(err, "路由表校验失败")
	}
	for i := range tbl.TermMap {
		e := &tbl.TermMap[i]
		if e.Domain != "" {
			if _, ok := reg.Get(e.Domain); !ok {
				return ekiterrors.Newf("路由表校验失败: term_map %q domain 悬空 %s（须为已注册 slug）", e.Word, e.Domain)
			}
		}
		if e.Vague {
			for _, entry := range tbl.Agents {
				if slices.Contains(entry.RouteKeywords, e.Word) {
					dgs.warn(DiagContractWarning, "_shared", "term_map %q 与专家 %s 的 route_keywords 同词且 vague——该词路由会被标准化反问劫持，建议改词或去 vague", e.Word, entry.Slug)
				}
			}
		}
	}
	return nil
}

// RouteTail slug 尾段（LLM 路由名：specialists/memory-analysis → memory-analysis）。
// 导出供 scheduler/intent.go 同源生成 LLM 路由名时复用（原先两包各持一份私有实现）。
func RouteTail(slug string) string {
	if _, after, ok := strings.CutLast(slug, "/"); ok {
		return after
	}
	return slug
}

// PriorityRank 优先级权重（P0=0 … P6=6；非法优先级 ok=false）。导出供调度器
// LLM/词表分歧仲裁比较优先级。
func PriorityRank(p string) (int, bool) {
	rank, ok := priorityRank[p]
	return rank, ok
}

// ValidRoutePriority 优先级合法性（P0-P6 都合法；P0 的禁用语义在调用方——链入口红线）。
func ValidRoutePriority(p string) bool {
	_, ok := priorityRank[p]
	return ok
}

// WithExtraEntries 克隆路由表并追加条目（诊断链模板路由词表并入，spec
// 2026-09-18-chain-v2-workflow §13.1）。纪律与包装载同法（packs.go kwOwner 先例）：
// slug 冲突 / LLM 路由名尾段冲突 / 关键词同优先级冲突 = 错误（真歧义，拒绝入表）；
// 跨优先级冲突 = 警告（高优先级胜出，运行期仲裁 + 分歧指标兜底）；P6 关键词同受
// 裸泛词复合化纪律。追加条目之间互相也查（顺序处理，后者见前者）。合并后按 P0→P6
// 稳定重排（同优先级保持「既有在前、追加在后」的登记序）。
func (t *RoutingTable) WithExtraEntries(extra []*RouteEntry) (*RoutingTable, []string, error) {
	if len(extra) == 0 {
		return t, nil, nil
	}
	var warns []string
	working := slices.Clone(t.entries)
	seen := map[string]bool{}
	for _, e := range extra {
		if e.Slug == "" || e.RoutePriority == "" {
			return nil, nil, ekiterrors.Newf("追加路由条目缺 slug/route_priority: %s", e.Slug)
		}
		if !ValidRoutePriority(e.RoutePriority) {
			return nil, nil, ekiterrors.Newf("追加条目 %s 优先级非法: %q", e.Slug, e.RoutePriority)
		}
		if _, dup := t.bySlug[e.Slug]; dup || seen[e.Slug] {
			return nil, nil, ekiterrors.Newf("路由条目 slug 冲突: %s", e.Slug)
		}
		seen[e.Slug] = true
		for _, kw := range append(slices.Clone(e.RouteKeywords), e.Symptoms...) {
			if e.RoutePriority == "P6" && slices.Contains(bareWords, strings.ToLower(kw)) {
				return nil, nil, ekiterrors.Newf("追加条目 %s 的 P6 关键词 %q 是裸泛词（须复合限定）", e.Slug, kw)
			}
			for _, ex := range working {
				if !kwInEntry(ex, kw) {
					continue
				}
				if ex.RoutePriority == e.RoutePriority {
					return nil, nil, ekiterrors.Newf("关键词/症状 %q 在 %s 与 %s 同优先级 %s 重复（真歧义，拒绝入表）", kw, ex.Slug, e.Slug, e.RoutePriority)
				}
				warns = append(warns, fmt.Sprintf("关键词/症状 %q 跨层重复（%s@%s 与 %s@%s），高优先级胜出", kw, ex.Slug, ex.RoutePriority, e.Slug, e.RoutePriority))
			}
		}
		working = append(working, e)
	}
	out := &RoutingTable{
		Disambiguation: t.Disambiguation,
		Agents:         append(slices.Clone(t.Agents), extra...),
		HardRules:      t.HardRules,
		TermMap:        t.TermMap,
	}
	out.entries = working
	slices.SortStableFunc(out.entries, func(a, b *RouteEntry) int {
		return priorityRank[a.RoutePriority] - priorityRank[b.RoutePriority]
	})
	out.bySlug = make(map[string]*RouteEntry, len(out.entries))
	tails := map[string]string{}
	for _, e := range out.entries {
		out.bySlug[e.Slug] = e
		tail := RouteTail(e.Slug)
		if prev, hit := tails[tail]; hit {
			return nil, nil, ekiterrors.Newf("LLM 路由名冲突 %q（%s / %s）", tail, prev, e.Slug)
		}
		tails[tail] = e.Slug
	}
	return out, warns, nil
}

// kwInEntry 条目是否声明了该关键词/症状词。
func kwInEntry(e *RouteEntry, kw string) bool {
	return slices.Contains(e.RouteKeywords, kw) || slices.Contains(e.Symptoms, kw)
}
