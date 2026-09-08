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

//go:embed agents.yaml
var routingYAML []byte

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

// DisambigContext 消歧上下文规则：context 与用户输入取交集，非空即命中；"*" 为兜底。
type DisambigContext struct {
	Context []string `yaml:"context"`
	Target  string   `yaml:"target"` // action=clarify 时可空
	Action  string   `yaml:"action"` // 空=路由到 target；clarify=向用户澄清（note 为话术）
	Note    string   `yaml:"note"`
}

// DisambigRule 一条消歧规则（冲突关键词 + 有序上下文分流）。
type DisambigRule struct {
	Keyword string            `yaml:"keyword"`
	Rules   []DisambigContext `yaml:"rules"`
}

// RouteEntry 单个 agent 的路由条目。
type RouteEntry struct {
	Slug             string   `yaml:"slug"`
	RoutePriority    string   `yaml:"route_priority"` // P0-P6（登记即参与路由，"-" 条目不应出现在本表）
	RouteKeywords    []string `yaml:"route_keywords"` // 高区分度复合词，路由入口
	WantPlanKeywords []string `yaml:"want_plan_keywords"` // bianque 扩展：命中即带方案意图（进故障链方案环节）
	RouteGroup       string   `yaml:"route_group"`        // OS 领域分组，P6 兜底粗筛
	Domain           []string `yaml:"domain"`             // 专业域，组内细分
	Symptoms         []string `yaml:"symptoms"`           // 详细症状词（允许泛词），P6 组内精确匹配
	RouteDesc        string   `yaml:"route_desc"`         // LLM 路由描述覆盖；缺省由 slug+keywords 生成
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

// LoadRoutingTable 解析并按校验矩阵全量校验路由表；任何一项不过即返回错误（启动失败）。
// 校验矩阵（规范 §8 + bianque 补充）：
//  1. 悬空目标：路由/消歧 target 必须已在 defs 注册
//  2. 调度可达：target 必须在调度主节点（layer=primary）dispatch_allow 内（登记后须开权限）
//  3. 不路由 stub：P0-P5 条目目标 kind 不得为 stub
//  4. 关键词无重叠：P0-P5 关键词跨条目重叠时必须有同名消歧规则
//  5. 消歧有兜底：每条消歧规则必须含 context "*"
//  6. 消歧词不重复：消歧关键词不得同时作为路由关键词（会被消歧层遮蔽）
//  7. 每级有覆盖：P0-P4 各至少一个条目
//  8. 分组合法：route_group ∈ OS 领域枚举
//  9. 泛词已复合化：P6 条目 route_keywords 无裸泛词
func LoadRoutingTable(data []byte, reg *Registry) (*RoutingTable, error) {
	var tbl RoutingTable
	if err := yaml.Unmarshal(data, &tbl); err != nil {
		return nil, fmt.Errorf("路由表解析失败: %w", err)
	}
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
		if !validGroups[e.RouteGroup] {
			return nil, fmt.Errorf("路由表校验失败: %s route_group 非法 %q", e.Slug, e.RouteGroup)
		}
		if e.RouteGroup == "" {
			e.RouteGroup = "-"
		}
		for _, kw := range append(slices.Clone(e.RouteKeywords), e.WantPlanKeywords...) {
			if disambigKw[kw] {
				return nil, fmt.Errorf("路由表校验失败: 消歧关键词 %q 不得同时作为路由关键词（%s）——会被消歧层遮蔽", kw, e.Slug)
			}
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
				if prev, hit := kwOwner[kw]; hit && prev != e.Slug {
					return nil, fmt.Errorf("路由表校验失败: 关键词 %q 在 P0-P5 重叠（%s / %s）且无消歧规则（规范：重叠必须补充消歧）", kw, prev, e.Slug)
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

	// 消歧规则：兜底必填、目标合法。
	for _, d := range tbl.Disambiguation {
		if len(d.Rules) == 0 {
			return nil, fmt.Errorf("路由表校验失败: 消歧规则 %q 无 context 规则", d.Keyword)
		}
		hasFallback := false
		for _, c := range d.Rules {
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
		tail := routeTail(slug)
		if prev, hit := tails[tail]; hit {
			return nil, fmt.Errorf("路由表校验失败: LLM 路由名冲突 %q（%s / %s）", tail, prev, slug)
		}
		tails[tail] = slug
	}
	return &tbl, nil
}

// routeTail slug 尾段（LLM 路由名：specialists/memory-analysis → memory-analysis）。
func routeTail(slug string) string {
	if i := strings.LastIndex(slug, "/"); i >= 0 {
		return slug[i+1:]
	}
	return slug
}

// loadEmbeddedRouting 加载内嵌路由表并挂到注册表（LoadFS 启动路径）。
func loadEmbeddedRouting(reg *Registry) (*RoutingTable, error) {
	return LoadRoutingTable(routingYAML, reg)
}
