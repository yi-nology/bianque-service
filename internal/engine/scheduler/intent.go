// Package scheduler 调度器：意图路由（混合双面之智能面）+ 环节编排（确定性代码，PHASE1_PLAN §4.2）。
// 路由算法实现《路由表设计规范》决策链：① 治理硬规则 → ② 消歧（二阶）→ ③ P0 红线守门（确定性，
// 先于 LLM）→ LLM 语义选路 → ④ 优先级 P1→P6（一阶关键词）→ ⑤ P6 分组兜底（symptoms 细分）→
// 降级自答。路由数据全部来自 agents.RoutingTable（agents.yaml 唯一事实源），新增专家只改注册表，
// 本文件无需变更；仅治理硬规则（处置/执行意图确定性命中）留在代码。
// 全链路留痕：每层 tried/hit/miss 记入 Decision.Trace，随 intent_routed 事件落台账，
// 控制台渲染为决策树——路由出错从「看结果反推」变成「看分支」。
package scheduler

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	agentkitrouter "git.enjoye.top/enjoydream/agentkit/router"
	"github.com/cloudwego/eino/components/model"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
)

// minLLMConfidence LLM 分类置信度门槛（由 agentkit Classify 自守：未达门槛返回错误）。
const minLLMConfidence = 0.6

// 路由目标（Phase① 拓扑内存在的节点；其余目标由路由表驱动、调度器通用直派）。
const (
	TargetPatrol            = "workflow/system-patrol"
	TargetSecurity          = "specialists/security-assistant"
	TargetFault             = "workflow/fault-diagnosis"
	TargetLogAnalysis       = "workflow/log-analysis"
	TargetRootCause         = "workflow/rootcause-analysis"
	TargetAskOps            = "platform/ask-ops"
	TargetScriptAssistant   = "platform/script-assistant"
	TargetTerminalAssistant = "platform/terminal-assistant"
	TargetKnowledgeBase     = "platform/knowledge-base"
	TargetWebSearch         = "platform/websearch" // P5 概念类兜底（websearch 配置了才派发；调度器内部直达）
	TargetSelf              = "self"               // 调度自答（P5 概念类）——未接检索时给引导话术
)

// TraceNode 决策树节点（intent_routed 事件 payload.trace[] 的元素）：本条输入依次经过的
// 判定分支。miss 分支（hit=false）与被抢跑分支（hit=true 且 winner=false）都留痕——
// 前者看「为什么没走」，后者看「语义面与词表面的分歧」（实弹复盘：负载曲线被 LLM 判进
// 巡检时，词表层本会命中 ask-ops 的「负载」）。
type TraceNode struct {
	Layer  string `json:"layer"`            // hard|disambig|p0|llm|keyword|fallback|self|dispatch
	Label  string `json:"label"`            // 节点说明（规则词/路由名/层名）
	Hit    bool   `json:"hit"`              // 该分支是否命中
	Winner bool   `json:"winner,omitempty"` // 最终路由落点（恰有一个）
	Detail string `json:"detail,omitempty"` // 置信度/命中词/优先级/未命中说明
}

// Decision 意图决策（对齐 agentkit router.Decision 形态，全量落 bq_event）。
type Decision struct {
	Priority string      `json:"priority"`           // P0-P6
	Target   string      `json:"target"`             // agent slug 或 self
	WantPlan bool        `json:"want_plan"`          // 方案意图槽位投影（见 Slots；保留字段兼容既有消费者）
	Action   string      `json:"action,omitempty"`   // 空=路由；clarify=消歧失败，需向用户澄清（action 槽位投影）
	Question string      `json:"question,omitempty"` // clarify 时的澄清话术
	Clarify  string      `json:"clarify,omitempty"`  // clarify 时的消歧关键词（挂起到会话，供下一轮确定性衔接）
	Reason   string      `json:"reason"`
	Source   string      `json:"source"`          // keyword|keyword-hard|disambig|fallback|llm|clarify
	Slots    Slots       `json:"slots,omitempty"` // 意图槽位（plan/action，含来源与证据；空 = 无槽位填充）
	Trace    []TraceNode `json:"trace,omitempty"`
}

// keywordRule 硬规则（治理铁律）：处置/执行意图不咨询 LLM/消歧/关键词表——必须确定性命中。
// excludes 非处置构式表（问句/名词性短语）：同句出现即本条硬规则让位——「怎么执行这个脚本」
// 是 how-to 询问、「查看可执行文件权限」是查询，不是处置命令（实弹 2026-09-12 误报复盘）。
type keywordRule struct {
	keywords []string
	excludes []string
	priority string
	target   string
	reason   string
}

var hardRules = []keywordRule{
	{keywords: []string{"执行", "kill ", "提交运行", "立即运行"},
		excludes: []string{
			// 问句构式：询问执行方式而非下达执行指令。
			"怎么执行", "如何执行", "咋执行", "能否执行", "能不能执行", "可不可以执行",
			"可以执行吗", "执行吗", "执行么",
			// 名词性短语：执行是宾语/定语（计划、结果、日志……），不是祈使。
			"可执行", "执行计划", "执行方案", "执行历史", "执行记录", "执行结果",
			"执行日志", "执行进度", "执行状态", "执行方式", "执行方法",
			"执行报告", "执行说明", "执行文档", "执行教程",
		},
		priority: "P1", target: TargetFault, reason: "明确处置/执行意图（硬规则）"},
}

// routerSlotSpecs LLM 语义面槽位定义（与选路同一分类调用顺带提取，零额外调用；
// 确定性词表始终优先——关键词命中不可被 LLM 槽位值推翻）。
var routerSlotSpecs = []agentkitrouter.SlotSpec{
	{Name: SlotPlan, Description: "用户是否要求产出方案/处置/修复/执行变更动作（true/false）；纯咨询、查询现状、解释概念为 false"},
}

// llmTarget LLM 路由名 → 表条目映射（同源生成，Classify 时回查）。
type llmTarget struct {
	slug     string
	priority string
}

// IntentRouter 意图路由：硬规则 → 消歧（确定性）→ P0 守门 → LLM 选路（agentkit router，
// 路由描述同源生成）→ 优先级关键词 → P6 分组兜底。mock/无 LLM 时直接走确定性路径（测试可重放）。
// plug 插拔视图（平台化）：nil=全启用；各层命中判定前先过闸，被禁条目 miss 留痕 layer=plug。
type IntentRouter struct {
	router    *agentkitrouter.Router
	table     *agents.RoutingTable
	llmByPath map[string]llmTarget
	chatModel model.BaseChatModel // SwapPlug 重建 LLM 候选面用
	plug      atomic.Pointer[agents.Plugboard]
}

// SetPlug 注入插拔视图（nil=全启用）；并按新视图重建 LLM 候选面（被禁专家的
// route_desc 不再进 LLM 面——否则 LLM 会选中被禁专家再被闸门打回，决策树出怪分支）。
// 重建失败保留旧候选面并返回错误（spec §4）。别名 SwapPlug 同义。
func (r *IntentRouter) SetPlug(p *agents.Plugboard) error { return r.SwapPlug(p) }

func (r *IntentRouter) SwapPlug(p *agents.Plugboard) error {
	old := r.plug.Load()
	r.plug.Store(p)
	if r.chatModel == nil {
		return nil // 确定性模式无 LLM 候选面
	}
	routes, byPath := buildRoutes(r.table, r.enabled())
	rr, err := agentkitrouter.New(&agentkitrouter.Config{
		Model: r.chatModel, ModelName: "intent",
		Routes: routes, MinConfidence: minLLMConfidence, Slots: routerSlotSpecs,
	})
	if err != nil {
		r.plug.Store(old) // 回滚：旧候选面继续服务
		return fmt.Errorf("LLM 候选面重建失败（保留旧面）: %w", err)
	}
	r.router = rr
	r.llmByPath = byPath
	return nil
}

// enabled 当前插拔视图的命中判定函数。
func (r *IntentRouter) enabled() func(string) bool {
	return func(slug string) bool { return r.plug.Load().Enabled(slug) }
}

// NewIntentRouter 构造；chatModel 为 nil 时确定性路径直判。
// 路由表由 registry 启动校验过（目标已注册、调度可达、stub 不直路由等）。
// 插拔视图默认全启用（未调 SetPlug 的装配路径零成本兼容）。
func NewIntentRouter(chatModel model.BaseChatModel, tbl *agents.RoutingTable) (*IntentRouter, error) {
	if tbl == nil {
		return nil, errors.New("intent: 缺少路由表（registry 未加载 agents.yaml）")
	}
	ir := &IntentRouter{table: tbl, llmByPath: map[string]llmTarget{}, chatModel: chatModel}
	routes, byPath := buildRoutes(tbl, nil)
	ir.llmByPath = byPath
	// concept：P5 概念自答（无 agent），不属于路由表条目。
	routes = append(routes, agentkitrouter.Route{
		Name:        "concept",
		Description: "纯概念问答（如'什么是 LVM'），不产出脚本/命令，也不涉及具体主机",
		Handle: func(ctx context.Context, input string) (string, error) {
			return "", fmt.Errorf("intent: 路由 %q 的 Handle 不应被调用（只取 Decision）", "concept")
		},
	})
	if chatModel == nil {
		return ir, nil
	}
	r, err := agentkitrouter.New(&agentkitrouter.Config{
		Model:         chatModel,
		ModelName:     "intent",
		Routes:        routes,
		MinConfidence: minLLMConfidence, // 门槛由 Classify 自守（低置信/未知名返回错误）
		Slots:         routerSlotSpecs,
	})
	if err != nil {
		return nil, err
	}
	ir.router = r
	return ir, nil
}

// buildRoutes LLM 路由面同源生成：条目有路由词或描述即生成一条 Route（名称=slug 尾段，
// 唯一性已在表校验保证）。enabled 非 nil 时被禁条目不生成候选——LLM 看不见被禁专家。
// Handle 统一给占位实现（agentkit router.New 强制每条 Route 带 Handle；本编排器只取
// Classify 的 Decision，Handle 永不触发）——构造与 SwapPlug 重建两条路径共用，缺了
// 占位真实模式下启动即失败（实弹 2026-09-10：SwapPlug 直喂无 Handle 路由被拒）。
func buildRoutes(tbl *agents.RoutingTable, enabled func(string) bool) ([]agentkitrouter.Route, map[string]llmTarget) {
	var routes []agentkitrouter.Route
	byPath := map[string]llmTarget{}
	for _, e := range tbl.Entries() {
		if len(e.RouteKeywords) == 0 && e.RouteDesc == "" {
			continue
		}
		if enabled != nil && !enabled(e.Slug) {
			continue
		}
		desc := e.RouteDesc
		if desc == "" {
			desc = fmt.Sprintf("%s（触发词：%s）", strings.Join(e.Domain, "/"), strings.Join(e.RouteKeywords, "/"))
		}
		name := agents.RouteTail(e.Slug)
		byPath[name] = llmTarget{slug: e.Slug, priority: e.RoutePriority}
		routes = append(routes, agentkitrouter.Route{
			Name: name, Description: desc,
			Handle: func(ctx context.Context, input string) (string, error) {
				return "", fmt.Errorf("intent: 路由 %q 的 Handle 不应被调用（只取 Decision）", name)
			},
		})
	}
	return routes, byPath
}

// llmClassifyTimeout 单次意图分类的 LLM 调用上限（会话取消随之生效；挂起的分类不冻结编排）。
const llmClassifyTimeout = 60 * time.Second

// firstWantPlanHit 全表扫 want_plan_keywords（P1→P6），返回首个命中的方案词及属主条目。
// 方案/处置意图词与路由词同句共现时（「nginx 挂了，帮我重启一下」「磁盘满了，给个修复方案」），
// 路由目标照常、方案意图不丢——WantPlan 是跨层意图槽位（故障链/包链据此衔接方案+审批环节），
// 不该被先命中的路由词吞掉（实弹 2026-09-12 复盘：want_plan 全表扫被 route 词抢跑，意图静默丢失）。
func (r *IntentRouter) firstWantPlanHit(lower string) (kw string, e *agents.RouteEntry, ok bool) {
	for _, entry := range r.table.Entries() {
		for _, w := range entry.WantPlanKeywords {
			if agents.KeywordHit(lower, w) {
				return w, entry, true
			}
		}
	}
	return "", nil, false
}

// Classify 意图分类（决策链全留痕）：治理硬规则 → ① 消歧 → P0 红线守门 → LLM →
// ② 优先级 P1→P6 → ③ P6 兜底 → 降级自答。每层 tried/hit 记入 Trace。
// ctx 来自会话编排协程：取消/超时随之传播（此前用 context.Background()，LLM 挂起即会话挂起）。
// history 为可选的跨轮对话历史（多轮续跑）：只进 LLM 语义选路——确定性词表层必须只匹配
// 本轮原始输入，历史里的「执行」「检查」等词会把追问误判成处置/巡检意图。
func (r *IntentRouter) Classify(ctx context.Context, input string, history ...string) Decision {
	lower := strings.ToLower(input)
	var trace []TraceNode
	note := func(layer, label string, detail string) {
		trace = append(trace, TraceNode{Layer: layer, Label: label, Detail: detail})
	}
	win := func(layer, label, detail string) {
		trace = append(trace, TraceNode{Layer: layer, Label: label, Hit: true, Winner: true, Detail: detail})
	}

	en := r.enabled() // 插拔视图（nil=全启用）
	plugSkip := func(slug string) {
		note("plug", "插拔闸门", slug+" 已停用，本层跳过命中判定")
	}

	// 0 硬规则：处置/执行意图确定性命中（不咨询 LLM；否定守门：「不要执行」不命中；
	// 非处置构式守门：处置词落在「怎么执行」「可执行文件」构式内部该处作废——
	// 问句/名词性短语是询问/指称不是处置命令，同句真处置词不受牵连）。
	for _, rule := range hardRules {
		maskedOnly := false
		for _, kw := range rule.keywords {
			if !agents.KeywordHit(lower, kw) {
				continue
			}
			maskedOnly = true // 词在句中，但可能全部落在排除构式内
			if !agents.KeywordHitExcept(lower, kw, rule.excludes) {
				continue
			}
			if !en(rule.target) {
				plugSkip(rule.target)
				continue
			}
			win("hard", "硬规则「"+kw+"」", "处置/执行意图确定性命中（不咨询 LLM）")
			return Decision{Priority: rule.priority, Target: rule.target, WantPlan: true,
				Slots:  Slots{SlotPlan: {Value: "true", Source: "keyword-hard", Evidence: kw}},
				Reason: "硬规则命中「" + kw + "」", Source: "keyword-hard", Trace: trace}
		}
		if maskedOnly {
			if excluded, ex := ruleExcluded(lower, rule); excluded {
				note("hard", "硬规则排除构式「"+ex+"」", "处置词仅出现在问句/名词性构式内，不触发执行链")
			}
		}
	}
	note("hard", "硬规则（执行/kill）", "无处置/执行意图词")

	// 方案槽位·关键词面（want_plan 词表一次全表扫描）：词表命中是治本兜底，
	// 各层胜出时随决策携带、不可被 LLM 槽位值推翻；路由目标由所在层决定，槽位与目标正交。
	wpKw, _, wpHit := r.firstWantPlanHit(lower)
	var kwSlots Slots
	if wpHit {
		kwSlots = Slots{SlotPlan: keywordPlanSlot(wpKw)}
	}

	// ① 消歧匹配（二阶，优先级最高）。
	if d, ok := r.classifyDisambig(lower, &trace, en); ok {
		if wpHit && d.Target != TargetSelf {
			d.Slots = Slots{SlotPlan: keywordPlanSlot(wpKw)}
			d.WantPlan = true
			d.Reason += "；同句方案意图「" + wpKw + "」"
		}
		d.Trace = trace
		return d
	}
	note("disambig", "消歧规则（审计/报错/检查/切换）", "无消歧关键词命中")

	// ② P0 红线守门：安全域确定性命中，先于 LLM——LLM 把安全诉求判给低优先级专家或
	// 概念自答时红线失守，红线域不赌语义面。仅 P0 提前；P1-P6 仍居 LLM 之后
	//（LLM 面优先于词表层的既定拍板不变）。
	for _, e := range r.table.Entries() {
		if e.RoutePriority != "P0" {
			continue
		}
		if !en(e.Slug) {
			plugSkip(e.Slug)
			continue
		}
		for _, kw := range e.RouteKeywords {
			if agents.KeywordHit(lower, kw) {
				win("p0", "P0 红线词「"+kw+"」", "安全域确定性守门（先于 LLM）→ "+e.Slug+planSuffix(kwSlots))
				return Decision{Priority: e.RoutePriority, Target: e.Slug, WantPlan: kwSlots.PlanTrue(),
					Slots: kwSlots, Reason: "P0 红线词命中「" + kw + "」（确定性守门）", Source: "keyword", Trace: trace}
			}
		}
	}
	note("p0", "P0 红线词", "未命中，交 LLM 语义面")

	// LLM 语义选路：agentkit Classify 自守门槛——低置信/未知名（含 none）/解析失败均返回
	// 错误，此处 err != nil 一律落确定性兜底路径。多轮时把对话历史带进选路上下文。
	if r.router != nil {
		llmInput := input
		if len(history) > 0 && strings.TrimSpace(history[0]) != "" {
			llmInput = strings.TrimSpace(history[0]) + "\n\n【本轮用户输入】\n" + input
		}
		lctx, cancel := context.WithTimeout(ctx, llmClassifyTimeout)
		dec, err := r.router.Classify(lctx, llmInput)
		cancel()
		if err == nil {
			if t, ok := r.llmByPath[dec.Route]; ok {
				// 方案槽位·LLM 面（同调用顺带提取）：关键词命中优先，词表静默时采纳 LLM 值。
				llmSlots := kwSlots
				if raw, has := dec.Slots[SlotPlan]; has {
					if s, ok2 := llmPlanSlot(raw); ok2 {
						if _, filled := llmSlots[SlotPlan]; !filled {
							if llmSlots == nil {
								llmSlots = Slots{}
							}
							llmSlots[SlotPlan] = s
						}
					}
				}
				win("llm", "LLM → "+dec.Route, fmt.Sprintf("conf=%.2f %s%s", dec.Confidence, dec.Reason, planSuffix(llmSlots)))
				r.traceSuppressedKeywords(lower, &trace)
				return Decision{Priority: t.priority, Target: t.slug, WantPlan: llmSlots.PlanTrue(),
					Slots:  llmSlots,
					Reason: fmt.Sprintf("llm 分类 conf=%.2f %s", dec.Confidence, dec.Reason), Source: "llm", Trace: trace}
			}
			if dec.Route == "concept" {
				win("llm", "LLM → concept（概念类）", fmt.Sprintf("conf=%.2f", dec.Confidence))
				r.traceSuppressedKeywords(lower, &trace)
				return Decision{Priority: "P5", Target: TargetSelf,
					Reason: fmt.Sprintf("llm 概念类 conf=%.2f", dec.Confidence), Source: "llm", Trace: trace}
			}
			note("llm", "LLM → "+dec.Route, "路由名未映射，落确定性词表层")
		} else {
			note("llm", "LLM 语义面", "分类未过门槛/不可用，落确定性词表层")
		}
	} else {
		note("llm", "LLM 语义面", "未配置（确定性模式）")
	}

	// ③ 优先级路由 P1→P6（P0 已守门）：与既有语义一致，先全表扫 route_keywords
	// 再全表扫 want_plan_keywords（词序不变，避免行为漂移；want_plan 命中即带方案意图）。
	// route 词命中时同步补带 want_plan 槽位（见 firstWantPlanHit）。
	for _, e := range r.table.Entries() {
		if e.RoutePriority == "P0" {
			continue
		}
		if !en(e.Slug) {
			plugSkip(e.Slug)
			continue
		}
		for _, kw := range e.RouteKeywords {
			if agents.KeywordHit(lower, kw) {
				win("keyword", "「"+kw+"」→ "+e.Slug, "优先级 "+e.RoutePriority+planSuffix(kwSlots))
				return Decision{Priority: e.RoutePriority, Target: e.Slug, WantPlan: kwSlots.PlanTrue(),
					Slots:  kwSlots,
					Reason: "关键词命中「" + kw + "」（" + e.RoutePriority + "）", Source: "keyword", Trace: trace}
			}
		}
	}
	for _, e := range r.table.Entries() {
		if e.RoutePriority == "P0" {
			continue
		}
		if !en(e.Slug) {
			plugSkip(e.Slug)
			continue
		}
		for _, kw := range e.WantPlanKeywords {
			if agents.KeywordHit(lower, kw) {
				win("keyword", "方案词「"+kw+"」→ "+e.Slug, "优先级 "+e.RoutePriority+" 带方案意图")
				return Decision{Priority: e.RoutePriority, Target: e.Slug, WantPlan: true,
					Reason: "方案/处置意图命中「" + kw + "」（" + e.RoutePriority + "）", Source: "keyword", Trace: trace}
			}
		}
	}
	note("keyword", "P1-P6 关键词", "未命中")

	// ④ P6 分组兜底：route_keywords 未中时按 symptoms 组内细分（symptoms 允许泛词）。
	for _, e := range r.table.Entries() {
		if e.RoutePriority != "P6" {
			continue
		}
		if !en(e.Slug) {
			plugSkip(e.Slug)
			continue
		}
		for _, s := range e.Symptoms {
			if agents.KeywordHit(lower, s) {
				win("fallback", "症状「"+s+"」→ "+e.Slug, "组:"+e.RouteGroup+planSuffix(kwSlots))
				return Decision{Priority: "P6", Target: e.Slug, WantPlan: kwSlots.PlanTrue(),
					Slots:  kwSlots,
					Reason: "P6 兜底命中症状「" + s + "」（组:" + e.RouteGroup + "）", Source: "fallback", Trace: trace}
			}
		}
	}
	note("fallback", "P6 症状兜底", "未命中")

	// ⑤ 降级自答。
	win("self", "降级自答（P5 概念类）", "无任何规则命中，按概念类引导")
	return Decision{Priority: "P5", Target: TargetSelf, Reason: "无匹配规则，按概念类自答", Source: "keyword", Trace: trace}
}

// ruleExcluded 输入含本条硬规则的任一非处置构式即 true（ex 携带首个命中的构式）。
// 仅作决策树留痕用——命中判定以 KeywordHitExcept 的位置感知结果为准。
func ruleExcluded(lower string, rule keywordRule) (excluded bool, ex string) {
	for _, e := range rule.excludes {
		if agents.KeywordHit(lower, e) {
			return true, e
		}
	}
	return false, ""
}

// traceSuppressedKeywords LLM 胜出后的词表层全量留痕：会命中但被 LLM 抢跑的确定性词
// 全部记为 hit=true、winner=false——决策树上直接可见语义面与词表面的分歧，
// 路由复盘（该信 LLM 还是该调词表）从这里取证。
func (r *IntentRouter) traceSuppressedKeywords(lower string, trace *[]TraceNode) {
	for _, e := range r.table.Entries() {
		if e.RoutePriority == "P0" {
			continue // P0 守门在 LLM 之前，此处不可能再命中
		}
		for _, kw := range e.RouteKeywords {
			if agents.KeywordHit(lower, kw) {
				*trace = append(*trace, TraceNode{Layer: "keyword", Label: "「" + kw + "」→ " + e.Slug,
					Hit: true, Detail: "被 LLM 抢跑（" + e.RoutePriority + "）"})
			}
		}
	}
}

// ResolveClarify 澄清回答的确定性衔接（clarify 有状态化）：按上一轮反问的消歧关键词取
// 规则，跳过 clarify 分支（"*" 兜底反问不是可选答案），逐支与回答做 context 匹配，命中
// 即返回目标。回答不含任何分支上下文 → false（调用方清掉挂起态走正常分类——用户可能
// 已换话题）。此前这类回答全靠 LLM+history 兜，确定性模式下直接降级自答。
func (r *IntentRouter) ResolveClarify(keyword, answer string) (slug, priority string, ok bool) {
	lower := strings.ToLower(answer)
	for _, rule := range r.table.DisambigRules() {
		if rule.Keyword != keyword {
			continue
		}
		for _, c := range rule.Rules {
			if c.Action == "clarify" {
				continue
			}
			if matchContext(lower, c.Context) {
				prio := "-"
				if e, ok2 := r.table.BySlug(c.Target); ok2 {
					prio = e.RoutePriority
				}
				return c.Target, prio, true
			}
		}
		return "", "", false
	}
	return "", "", false // 未知关键词（路由表已变更）：放弃衔接
}

// classifyDisambig 消歧层：命中 keyword 后按 rules 顺序取 context 交集非空者；
// "*" 兜底；action=clarify 时返回澄清决策。分支经过与命中留痕进 trace。
func (r *IntentRouter) classifyDisambig(lower string, trace *[]TraceNode, en func(string) bool) (Decision, bool) {
	if en == nil {
		en = func(string) bool { return true }
	}
	for _, rule := range r.table.DisambigRules() {
		if !agents.KeywordHit(lower, rule.Keyword) {
			continue
		}
		*trace = append(*trace, TraceNode{Layer: "disambig", Label: "消歧「" + rule.Keyword + "」",
			Hit: true, Detail: "命中消歧关键词，按上下文分流"})
		for _, c := range rule.Rules {
			if !matchContext(lower, c.Context) {
				continue
			}
			if c.Action == "clarify" {
				*trace = append(*trace, TraceNode{Layer: "disambig", Label: "上下文不足 → 澄清",
					Hit: true, Winner: true, Detail: c.Note})
				return Decision{Priority: "P5", Target: TargetSelf, Action: "clarify", Question: c.Note,
					Clarify: rule.Keyword,
					Slots:   Slots{SlotAction: {Value: "clarify", Source: "disambig", Evidence: rule.Keyword}},
					Reason:  "消歧「" + rule.Keyword + "」无法判定：" + c.Note, Source: "disambig"}, true
			}
			// 插拔闸门：target 被禁 → 跳过该分支（落 "*" 兜底或下一规则），spec §4 闸门 2。
			if !en(c.Target) {
				*trace = append(*trace, TraceNode{Layer: "plug", Label: "插拔闸门（消歧分支）",
					Detail: c.Target + " 已停用，跳过本分支"})
				continue
			}
			priority := "-"
			if e, ok := r.table.BySlug(c.Target); ok {
				priority = e.RoutePriority
			}
			*trace = append(*trace, TraceNode{Layer: "disambig", Label: "「" + rule.Keyword + "」→ " + c.Target,
				Hit: true, Winner: true, Detail: c.Note})
			return Decision{Priority: priority, Target: c.Target,
				Reason: "消歧命中「" + rule.Keyword + "」（" + c.Note + "）", Source: "disambig"}, true
		}
	}
	return Decision{}, false
}

// matchContext context 与输入取交集非空即命中；"*" 为兜底；逐词走 KeywordHit（含否定守门）。
func matchContext(lower string, context []string) bool {
	if len(context) == 1 && context[0] == "*" {
		return true
	}
	for _, w := range context {
		if agents.KeywordHit(lower, w) {
			return true
		}
	}
	return false
}
