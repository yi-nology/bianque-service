// 路由注册表（agents.yaml，唯一路由事实源）——对齐《路由表设计规范》。
// 数据与算法分离：本文件只管数据结构与启动校验（校验矩阵），三层匹配算法在 scheduler/intent.go。
package agents

import (
	_ "embed"
	"fmt"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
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

// negPhrases 否定前置短语表：关键词紧前方窗口内出现即该处命中作废。
// 只收复合短语不收单字（「无」「没」「未」单字会误伤「无网络时看磁盘」这类正常表述）。
var negPhrases = []string{
	"没有", "不是", "并非", "并无", "不存在", "未发现", "未出现", "无异常", "不要", "不用",
}

// negWindow 否定守门回看窗口（字节，15≈5 个汉字）：覆盖「没有检测到磁盘」这类
// 否定词与关键词之间的常见修饰间隔。只回看不前看——中文否定习惯前置。
const negWindow = 15

// KeywordHit 词表命中判定（路由全层共用：硬规则/消歧/关键词/症状/巡检裁剪）：
// 子串匹配 + 否定前置守门——「磁盘没有问题」「不要执行」不再因包含关键词而误命中；
// 同一输入里关键词多处出现时，任一处未被否定即命中。
func KeywordHit(lowerInput, keyword string) bool {
	return hitAt(lowerInput, keyword, nil)
}

// KeywordHitExcept KeywordHit 的排除构式变体：关键词某处命中若落在任一 mask 复合短语
// （如「怎么执行」「可执行文件」）内部，该处作废、继续找下一处；全部作废即 false。
// 否定守门与 KeywordHit 一致。硬规则用：处置词出现在问句/名词性构式里不触发执行链，
// 而同句真正的处置词（kill）不受「执行结果」这类名词性短语牵连。
func KeywordHitExcept(lowerInput, keyword string, masks []string) bool {
	return hitAt(lowerInput, keyword, masks)
}

// hitAt 逐处扫描关键词命中：否定守门命中作废；masks 非空时命中位置落在任一
// mask 短语内部同样作废——只作废该处，不作废整条词。
func hitAt(lowerInput, keyword string, masks []string) bool {
	kw := strings.ToLower(keyword)
	for start := 0; ; {
		i := strings.Index(lowerInput[start:], kw)
		if i < 0 {
			return false
		}
		pos := start + i
		if !negatedAt(lowerInput, pos) && !maskedAt(lowerInput, pos, len(kw), masks) {
			return true
		}
		start = pos + len(kw) // 该处被否定/被构式排除，继续找下一处
	}
}

// maskedAt pos..pos+kwLen 的关键词命中是否落在任一 mask 短语某处出现的内部。
func maskedAt(lower string, pos, kwLen int, masks []string) bool {
	for _, m := range masks {
		mm := strings.ToLower(m)
		for s := 0; ; {
			i := strings.Index(lower[s:], mm)
			if i < 0 {
				break
			}
			mpos := s + i
			if pos >= mpos && pos+kwLen <= mpos+len(mm) {
				return true
			}
			s = mpos + 1
		}
	}
	return false
}

// negatedAt 判断 lower[pos:] 处的关键词命中是否被紧前方窗口内的否定短语作废。
// 疑问构式（有没有/是不是/要不要）字面包含否定短语——先剥离再判，否则
// 「检查有没有后门」「看看是不是有漏洞」会被误判为否定（实弹 2026-09-10）。
// 剥离窗口额外向前扩 1 个汉字（3 字节）：构式可能横跨 15 字节窗口边界
// （「要不要做一次弱口令检测」的不在窗内、要在窗外）。
func negatedAt(lower string, pos int) bool {
	from := pos - negWindow - 3
	if from < 0 {
		from = 0
	}
	w := strings.ReplaceAll(lower[from:pos], "有没有", "有有")
	w = strings.ReplaceAll(w, "是不是", "是是")
	w = strings.ReplaceAll(w, "要不要", "要要")
	for _, n := range negPhrases {
		if strings.Contains(w, n) {
			return true
		}
	}
	return false
}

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

// RouteEntry 单个 agent 的路由条目。
type RouteEntry struct {
	Slug             string   `yaml:"slug"`
	RoutePriority    string   `yaml:"route_priority"`     // P0-P6（登记即参与路由，"-" 条目不应出现在本表）
	RouteKeywords    []string `yaml:"route_keywords"`     // 高区分度复合词，路由入口
	WantPlanKeywords []string `yaml:"want_plan_keywords"` // bianque 扩展：命中即带方案意图（进故障链方案环节）
	RouteGroup       string   `yaml:"route_group"`        // OS 领域分组，P6 兜底粗筛
	Domain           []string `yaml:"domain"`             // 专业域，组内细分
	Symptoms         []string `yaml:"symptoms"`           // 详细症状词（允许泛词），P6 组内精确匹配
	RouteDesc        string   `yaml:"route_desc"`         // LLM 路由描述覆盖；缺省由 slug+keywords 生成

	pack string `yaml:"-"` // 来源领域包（跨包冲突判定与名册归属）
}

// RoutingTable 路由注册表（只读，并发安全；entries 已按 P0→P6 排序，同优先级保持登记序）。
type RoutingTable struct {
	Disambiguation []DisambigRule `yaml:"disambiguation"`
	Agents         []*RouteEntry  `yaml:"agents"`

	entries []*RouteEntry
	bySlug  map[string]*RouteEntry
}

// Entries 返回全部条目（P0→P6 排序）。
func (t *RoutingTable) Entries() []*RouteEntry { return t.entries }

// BySlug 按目标 slug 查条目。
func (t *RoutingTable) BySlug(slug string) (*RouteEntry, bool) {
	e, ok := t.bySlug[slug]
	return e, ok
}

// DisambigRules 返回消歧规则（原序）。
func (t *RoutingTable) DisambigRules() []DisambigRule { return t.Disambiguation }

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
		return nil, fmt.Errorf("路由表解析失败: %w", err)
	}
	return ValidateAndBuild(&tbl, reg, nil, nil)
}

// ValidateAndBuild 对已解析的路由表做校验矩阵并构建索引（LoadRoutingTable 的结构体直传
// 入口——领域包加载器 packs.go 解析出 entries/disamb 后复用）。groups=nil 用默认组合法
// 清单（旧单文件装配路径）；warns 非 nil 时接收非致命警告。
func ValidateAndBuild(tbl *RoutingTable, reg *Registry, groups []string, warns *[]string) (*RoutingTable, error) {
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
		return nil, fmt.Errorf("路由表校验失败: 注册表缺少 layer=primary 的调度主节点")
	}

	// 组合法清单（平台化：数据化到 _shared/agents.yaml，新包可扩组；nil=内置默认）。
	// "-"（未分组）是结构值而非领域组，任何清单下都合法（规范：flow 层可不分组）。
	groupSet := validGroups
	if groups != nil {
		groupSet = make(map[string]bool, len(groups)+1)
		for _, g := range groups {
			groupSet[g] = true
		}
		groupSet["-"] = true
	}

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
			return nil, fmt.Errorf("路由表校验失败: %s 优先级非法 %q（P0-P6）", e.Slug, e.RoutePriority)
		}
		if _, dup := tbl.bySlug[e.Slug]; dup {
			return nil, fmt.Errorf("路由表校验失败: 条目重复 %s", e.Slug)
		}
		def, registered := reg.Get(e.Slug)
		if !registered {
			return nil, fmt.Errorf("路由表校验失败: 悬空路由目标 %s（未在 defs 注册，先完成三步之①）", e.Slug)
		}
		if _, ok := allow[e.Slug]; !ok {
			return nil, fmt.Errorf("路由表校验失败: 目标 %s 不在调度主节点 allow 边（登记后须开权限，三步之③）", e.Slug)
		}
		if rank <= 5 && def.Kind == KindStub {
			return nil, fmt.Errorf("路由表校验失败: P0-P5 不得路由 stub 专家: %s（kind=stub）", e.Slug)
		}
		if e.RoutePriority == "P0" && !def.Locked() {
			return nil, fmt.Errorf("路由表校验失败: P0 红线条目 %s 必须声明 pluggable: false（安全红线不插拔）", e.Slug)
		}
		if e.RouteGroup == "" {
			e.RouteGroup = "-" // 流程层条目可不分组（规范：flow 层 route_group "-"）
		}
		if !groupSet[e.RouteGroup] {
			return nil, fmt.Errorf("路由表校验失败: %s route_group 非法 %q（合法清单见 _shared/agents.yaml route_groups）", e.Slug, e.RouteGroup)
		}
		if rank == 6 {
			for _, kw := range e.RouteKeywords {
				if slices.Contains(bareWords, strings.ToLower(kw)) {
					return nil, fmt.Errorf("路由表校验失败: P6 条目 %s route_keywords 含裸泛词 %q（须复合限定，如 磁盘满>磁盘）", e.Slug, kw)
				}
			}
		}
		if rank <= 5 {
			for _, kw := range e.RouteKeywords {
				if prev, hit := kwOwner[kw]; hit && prev != e.Slug && !disambigKw[kw] {
					return nil, fmt.Errorf("路由表校验失败: 关键词 %q 在 P0-P5 重叠（%s / %s）且无同名消歧规则（规范：重叠必须补充消歧）", kw, prev, e.Slug)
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
			return nil, fmt.Errorf("路由表校验失败: %s 层无任何路由条目（校验矩阵：每级有覆盖）", p)
		}
	}

	// 消歧规则：兜底必填、目标合法、context_from_symptoms 派生展开（slug 必须已在表中）。
	for di, d := range tbl.Disambiguation {
		if len(d.Rules) == 0 {
			return nil, fmt.Errorf("路由表校验失败: 消歧规则 %q 无 context 规则", d.Keyword)
		}
		hasFallback := false
		for ci, c := range d.Rules {
			if c.ContextFromSymptoms != "" {
				src, ok := tbl.bySlug[c.ContextFromSymptoms]
				if !ok {
					return nil, fmt.Errorf("路由表校验失败: 消歧规则 %q 派生源 %s 不在路由表（context_from_symptoms 须指向已登记条目）", d.Keyword, c.ContextFromSymptoms)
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
					return nil, fmt.Errorf("路由表校验失败: 消歧规则 %q 的 clarify 分支缺 note（澄清话术）", d.Keyword)
				}
				continue
			}
			if c.Target == "" {
				return nil, fmt.Errorf("路由表校验失败: 消歧规则 %q 存在无 target 且非 clarify 的分支", d.Keyword)
			}
			if _, ok := reg.Get(c.Target); !ok {
				return nil, fmt.Errorf("路由表校验失败: 消歧规则 %q 悬空目标 %s", d.Keyword, c.Target)
			}
			if _, ok := allow[c.Target]; !ok {
				return nil, fmt.Errorf("路由表校验失败: 消歧规则 %q 目标 %s 不在调度主节点 allow 边", d.Keyword, c.Target)
			}
		}
		if !hasFallback {
			return nil, fmt.Errorf("路由表校验失败: 消歧规则 %q 缺 context:\"*\" 兜底（校验矩阵：消歧有兜底）", d.Keyword)
		}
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
			return nil, fmt.Errorf("路由表校验失败: LLM 路由名冲突 %q（%s / %s）", tail, prev, slug)
		}
		tails[tail] = slug
	}
	return tbl, nil
}

// RouteTail slug 尾段（LLM 路由名：specialists/memory-analysis → memory-analysis）。
// 导出供 scheduler/intent.go 同源生成 LLM 路由名时复用（原先两包各持一份私有实现）。
func RouteTail(slug string) string {
	if i := strings.LastIndex(slug, "/"); i >= 0 {
		return slug[i+1:]
	}
	return slug
}
