// Package scheduler 调度器：意图路由（混合双面之智能面）+ 环节编排（确定性代码，PHASE1_PLAN §4.2）。
// 路由算法实现《路由表设计规范》三层匹配：① 消歧（二阶）→ ② 优先级 P0→P6（一阶关键词）→ ③ P6 分组兜底
// （symptoms 细分）→ 降级自答。路由数据全部来自 agents.RoutingTable（agents.yaml 唯一事实源），
// 新增专家只改注册表，本文件无需变更；仅治理硬规则（处置/执行意图确定性命中）留在代码。
package scheduler

import (
	"context"
	"errors"
	"fmt"
	"strings"

	agentkitrouter "git.enjoye.top/enjoydream/agentkit/router"
	"github.com/cloudwego/eino/components/model"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
)

// errFallback router 低置信/解析失败信号——由 Classify 捕获后落关键词兜底。
var errFallback = errors.New("intent: 低置信或解析失败，落关键词兜底")

// minLLMConfidence LLM 分类置信度门槛（与 agentkit Config.MinConfidence 保持一致）。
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
	TargetSelf              = "self" // 调度自答（P5 概念类）——Phase① 给引导话术
)

// Decision 意图决策（对齐 agentkit router.Decision 形态，全量落 bq_event）。
type Decision struct {
	Priority string `json:"priority"`           // P0-P6
	Target   string `json:"target"`             // agent slug 或 self
	WantPlan bool   `json:"want_plan"`          // 用户明确要方案/处置 → 故障链必进方案环节
	Action   string `json:"action,omitempty"`   // 空=路由；clarify=消歧失败，需向用户澄清
	Question string `json:"question,omitempty"` // clarify 时的澄清话术
	Reason   string `json:"reason"`
	Source   string `json:"source"` // keyword|keyword-hard|disambig|fallback|llm
}

// keywordRule 硬规则（治理铁律）：处置/执行意图不咨询 LLM/消歧/关键词表——必须确定性命中。
type keywordRule struct {
	keywords []string
	priority string
	target   string
	reason   string
}

var hardRules = []keywordRule{
	{[]string{"执行", "kill ", "提交运行", "立即运行"}, "P1", TargetFault, "明确处置/执行意图（硬规则）"},
}

// llmTarget LLM 路由名 → 表条目映射（同源生成，Classify 时回查）。
type llmTarget struct {
	slug     string
	priority string
}

// IntentRouter 意图路由：消歧（确定性）→ LLM 选路（agentkit router，路由描述同源生成）→
// 优先级关键词 → P6 分组兜底。mock/无 LLM 时直接走确定性路径（测试可重放）。
type IntentRouter struct {
	router    *agentkitrouter.Router
	table     *agents.RoutingTable
	llmByPath map[string]llmTarget
	minConf   float64 // LLM 分类置信度门槛（只取 Classify 时不经过 router.Do 的门槛，需自守）
}

// NewIntentRouter 构造；chatModel 为 nil 时确定性路径直判。
// 路由表由 registry 启动校验过（目标已注册、调度可达、stub 不直路由等）。
func NewIntentRouter(chatModel model.BaseChatModel, tbl *agents.RoutingTable) (*IntentRouter, error) {
	if tbl == nil {
		return nil, errors.New("intent: 缺少路由表（registry 未加载 agents.yaml）")
	}
	ir := &IntentRouter{table: tbl, llmByPath: map[string]llmTarget{}, minConf: minLLMConfidence}
	// LLM 路由面同源生成：条目有路由词或描述即生成一条 Route（名称=slug 尾段，唯一性已在表校验保证）。
	var routes []agentkitrouter.Route
	for _, e := range tbl.Entries() {
		if len(e.RouteKeywords) == 0 && e.RouteDesc == "" {
			continue
		}
		desc := e.RouteDesc
		if desc == "" {
			desc = fmt.Sprintf("%s（触发词：%s）", strings.Join(e.Domain, "/"), strings.Join(e.RouteKeywords, "/"))
		}
		name := routeTail(e.Slug)
		ir.llmByPath[name] = llmTarget{slug: e.Slug, priority: e.RoutePriority}
		routes = append(routes, agentkitrouter.Route{Name: name, Description: desc})
	}
	// concept：P5 概念自答（无 agent），不属于路由表条目。
	routes = append(routes, agentkitrouter.Route{
		Name:        "concept",
		Description: "纯概念问答（如'什么是 LVM'），不产出脚本/命令，也不涉及具体主机",
	})
	if chatModel == nil {
		return ir, nil
	}
	// router.New 强制每条 Route 带 Handle；本编排器只取 Classify 的 Decision（执行由状态机接管），
	// Handle 永不触发——统一给占位实现。
	for i := range routes {
		r := routes[i]
		routes[i].Handle = func(ctx context.Context, input string) (string, error) {
			return "", fmt.Errorf("intent: 路由 %q 的 Handle 不应被调用（只取 Decision）", r.Name)
		}
	}
	r, err := agentkitrouter.New(&agentkitrouter.Config{
		Model:         chatModel,
		ModelName:     "intent",
		Routes:        routes,
		MinConfidence: minLLMConfidence,
		// 低置信/解析失败：返回 errFallback，由 Classify 落确定性兜底路径。
		Fallback: func(ctx context.Context, input string, reason string) (string, error) {
			return "", errFallback
		},
	})
	if err != nil {
		return nil, err
	}
	ir.router = r
	return ir, nil
}

// Classify 意图分类（三层递进，规范 §3）：治理硬规则 → ① 消歧 → LLM → ② 优先级 → ③ P6 兜底 → 降级。
func (r *IntentRouter) Classify(input string) Decision {
	lower := strings.ToLower(input)
	// 0 硬规则：处置/执行意图确定性命中（不咨询 LLM）。
	for _, rule := range hardRules {
		for _, kw := range rule.keywords {
			if strings.Contains(lower, strings.ToLower(kw)) {
				return Decision{Priority: rule.priority, Target: rule.target, WantPlan: true,
					Reason: "硬规则命中「" + kw + "」", Source: "keyword-hard"}
			}
		}
	}
	// ① 消歧匹配（二阶，优先级最高）。
	if d, ok := r.classifyDisambig(lower); ok {
		return d
	}
	// LLM 语义选路：门槛自守（agentkit 的置信度门槛在 Do()，我们只取 Classify）；
	// 未达门槛/解析失败/未知名 → 落确定性兜底。
	if r.router != nil {
		dec, err := r.router.Classify(context.Background(), input)
		if err == nil && dec.Confidence >= r.minConf {
			if t, ok := r.llmByPath[dec.Route]; ok {
				return Decision{Priority: t.priority, Target: t.slug,
					Reason: fmt.Sprintf("llm 分类 conf=%.2f %s", dec.Confidence, dec.Reason), Source: "llm"}
			}
			if dec.Route == "concept" {
				return Decision{Priority: "P5", Target: TargetSelf,
					Reason: fmt.Sprintf("llm 概念类 conf=%.2f", dec.Confidence), Source: "llm"}
			}
		}
	}
	// ② 优先级路由：P0→P6 遍历条目关键词（want_plan_keywords 命中即带方案意图）。
	for _, e := range r.table.Entries() {
		for _, kw := range e.RouteKeywords {
			if strings.Contains(lower, strings.ToLower(kw)) {
				return Decision{Priority: e.RoutePriority, Target: e.Slug,
					Reason: "关键词命中「" + kw + "」（" + e.RoutePriority + "）", Source: "keyword"}
			}
		}
		for _, kw := range e.WantPlanKeywords {
			if strings.Contains(lower, strings.ToLower(kw)) {
				return Decision{Priority: e.RoutePriority, Target: e.Slug, WantPlan: true,
					Reason: "方案/处置意图命中「" + kw + "」（" + e.RoutePriority + "）", Source: "keyword"}
			}
		}
	}
	// ③ P6 分组兜底：route_keywords 未中时按 symptoms 组内细分（symptoms 允许泛词）。
	for _, e := range r.table.Entries() {
		if e.RoutePriority != "P6" {
			continue
		}
		for _, s := range e.Symptoms {
			if strings.Contains(lower, strings.ToLower(s)) {
				return Decision{Priority: "P6", Target: e.Slug,
					Reason: "P6 兜底命中症状「" + s + "」（组:" + e.RouteGroup + "）", Source: "fallback"}
			}
		}
	}
	return Decision{Priority: "P5", Target: TargetSelf, Reason: "无匹配规则，按概念类自答", Source: "keyword"}
}

// classifyDisambig 消歧层：命中 keyword 后按 rules 顺序取 context 交集非空者；
// "*" 兜底；action=clarify 时返回澄清决策。
func (r *IntentRouter) classifyDisambig(lower string) (Decision, bool) {
	for _, rule := range r.table.DisambigRules() {
		if !strings.Contains(lower, strings.ToLower(rule.Keyword)) {
			continue
		}
		for _, c := range rule.Rules {
			if !matchContext(lower, c.Context) {
				continue
			}
			if c.Action == "clarify" {
				return Decision{Priority: "P5", Target: TargetSelf, Action: "clarify", Question: c.Note,
					Reason: "消歧「" + rule.Keyword + "」无法判定：" + c.Note, Source: "disambig"}, true
			}
			priority := "-"
			if e, ok := r.table.BySlug(c.Target); ok {
				priority = e.RoutePriority
			}
			return Decision{Priority: priority, Target: c.Target,
				Reason: "消歧命中「" + rule.Keyword + "」（" + c.Note + "）", Source: "disambig"}, true
		}
	}
	return Decision{}, false
}

// matchContext context 与输入取交集非空即命中；"*" 为兜底。
func matchContext(lower string, context []string) bool {
	if len(context) == 1 && context[0] == "*" {
		return true
	}
	for _, w := range context {
		if strings.Contains(lower, strings.ToLower(w)) {
			return true
		}
	}
	return false
}

// routeTail slug 尾段（LLM 路由名）。
func routeTail(slug string) string {
	if i := strings.LastIndex(slug, "/"); i >= 0 {
		return slug[i+1:]
	}
	return slug
}
