// Package scheduler 调度器：意图路由（混合双面之智能面）+ 环节编排（确定性代码，PHASE1_PLAN §4.2）。
package scheduler

import (
	"context"
	"errors"
	"fmt"
	"strings"

	agentkitrouter "git.enjoye.top/enjoydream/agentkit/router"
	"github.com/cloudwego/eino/components/model"
)

// errFallback router 低置信/解析失败信号——由 Classify 捕获后落关键词表。
var errFallback = errors.New("intent: 低置信或解析失败，落关键词兜底")

// 路由目标（Phase① 拓扑内存在的节点）。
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
	Priority string `json:"priority"`  // P0|P1|P4|P5
	Target   string `json:"target"`    // agent slug 或 self
	WantPlan bool   `json:"want_plan"` // 用户明确要方案/处置 → 故障链必进方案环节
	Reason   string `json:"reason"`
	Source   string `json:"source"` // keyword|llm
}

// keywordRule 关键词兜底规则（有序，先命中先得；表源自 kyaiops ops-scheduler §1.1 原表裁剪至 Phase① 拓扑）。
type keywordRule struct {
	keywords []string
	priority string
	target   string
	plan     bool // 用户明确要方案/处置
	reason   string
}

var keywordRules = []keywordRule{
	// P0 安全优先（"检查"+"安全/合规"、"审计"+"安全/等保"归安全，不绕巡检）。
	{[]string{"安全", "等保", "cis", "合规", "入侵", "暴力破解", "后门", "挖矿", "漏洞", "root登录", "基线"}, "P0", TargetSecurity, false, "安全专属任务，直派安全检测"},
	// P3/P1 方案与执行意图（链路内含诊断→方案→审批）。
	{[]string{"修复方案", "自愈", "恢复方案", "给方案", "处理方案", "kill", "重启", "隔离", "扩容"}, "P1", TargetFault, true, "处置意图，走故障链（诊断→方案→审批）"},
	// P1 巡检（"检查"+安全/合规 已被 P0 先命中）。
	{[]string{"巡检", "检查", "健康", "变更前", "变更后"}, "P1", TargetPatrol, false, "例行巡检，只读编排"},
	// P2 日志/根因直达。
	{[]string{"日志", "dmesg", "journal", "时间线"}, "P2", TargetLogAnalysis, false, "日志时间线分析"},
	{[]string{"为什么", "根因", "原因"}, "P2", TargetRootCause, false, "根因定论"},
	// P1 故障。
	{[]string{"告警", "故障", "排障", "不可用", "报错", "oom", "挂了", "异常", "宕机", "卡顿"}, "P1", TargetFault, false, "故障链"},
	// P4 事实查询。
	{[]string{"什么配置", "内存够不够", "当前负载", "现在状态", "磁盘使用", "cpu", "内存", "进程", "端口", "日志"}, "P4", TargetAskOps, false, "事实查询，直派问答"},
	// P4 工具类：脚本生成 / 命令解释 / 知识检索。
	{[]string{"写脚本", "脚本", "自动化脚本", "批量脚本"}, "P4", TargetScriptAssistant, false, "脚本生成，只生成不执行"},
	{[]string{"解释命令", "怎么写命令", "命令是什么", "命令解释"}, "P4", TargetTerminalAssistant, false, "命令解释/生成"},
	{[]string{"查案例", "历史案例", "手册", "知识库"}, "P4", TargetKnowledgeBase, false, "知识库检索"},
}

// IntentRouter 意图路由：LLM 选路（agentkit router）+ 关键词 Fallback。
// mock/无 LLM 时直接走关键词（确定性，测试可重放）。
type IntentRouter struct {
	router *agentkitrouter.Router
}

// NewIntentRouter 构造；chatModel 为 nil 时关键词直判。
func NewIntentRouter(chatModel model.BaseChatModel) (*IntentRouter, error) {
	if chatModel == nil {
		return &IntentRouter{}, nil
	}
	routes := []agentkitrouter.Route{
		{Name: "security", Description: "安全基线/安全审计/等保/CIS/入侵检测/漏洞风险类任务"},
		{Name: "fault", Description: "告警/故障/排障/服务不可用/报错，或需要修复方案、执行处置的任务"},
		{Name: "log", Description: "针对系统日志/报错记录/dmesg/journal 的专门分析任务"},
		{Name: "rootcause", Description: "追问故障根因/为什么出问题的定论任务"},
		{Name: "patrol", Description: "例行巡检/变更前后的全面健康体检：需要并行检查性能、安全、服务、日志等多个维度并输出巡检报告"},
		{Name: "query", Description: "查询单项即时事实（如：现在负载多少、磁盘还剩多少空间、装的什么版本）——单一维度的快速问答，不需要多维度体检"},
		{Name: "script", Description: "生成运维脚本/自动化代码/清理脚本的交付任务（产出物是脚本）"},
		{Name: "terminal", Description: "解释某条命令含义，或把自然语言转成一条命令"},
		{Name: "knowledge", Description: "检索历史案例/处理手册/知识库文档"},
		{Name: "concept", Description: "纯概念问答（如'什么是 LVM'），不产出脚本/命令，也不涉及具体主机"},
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
		MinConfidence: 0.6,
		// 低置信/解析失败：返回 errFallback，由 Classify 落关键词兜底表。
		Fallback: func(ctx context.Context, input string, reason string) (string, error) {
			return "", errFallback
		},
	})
	if err != nil {
		return nil, err
	}
	return &IntentRouter{router: r}, nil
}

// hardRules 硬规则：处置/执行意图不咨询 LLM——治理敏感意图必须确定性命中。
var hardRules = []keywordRule{
	{[]string{"执行", "kill ", "提交运行", "立即运行"}, "P1", TargetFault, true, "明确处置/执行意图（硬规则）"},
}

// Classify 意图分类：硬规则 → LLM（低置信落兜底表）→ 关键词表。
func (r *IntentRouter) Classify(input string) Decision {
	lower := strings.ToLower(input)
	for _, rule := range hardRules {
		for _, kw := range rule.keywords {
			if strings.Contains(lower, strings.ToLower(kw)) {
				return Decision{Priority: rule.priority, Target: rule.target, WantPlan: true,
					Reason: "硬规则命中「" + kw + "」", Source: "keyword-hard"}
			}
		}
	}
	if r.router != nil {
		dec, err := r.router.Classify(context.Background(), input)
		if err == nil {
			if d, ok := mapLLMRoute(dec.Route, dec.Confidence, dec.Reason); ok {
				return d
			}
		}
	}
	return classifyKeyword(input)
}

func mapLLMRoute(route string, confidence float64, reason string) (Decision, bool) {
	m := map[string]Decision{
		"patrol":    {Priority: "P1", Target: TargetPatrol},
		"security":  {Priority: "P0", Target: TargetSecurity},
		"fault":     {Priority: "P1", Target: TargetFault, WantPlan: true},
		"log":       {Priority: "P2", Target: TargetLogAnalysis},
		"rootcause": {Priority: "P2", Target: TargetRootCause},
		"query":     {Priority: "P4", Target: TargetAskOps},
		"script":    {Priority: "P4", Target: TargetScriptAssistant},
		"terminal":  {Priority: "P4", Target: TargetTerminalAssistant},
		"knowledge": {Priority: "P4", Target: TargetKnowledgeBase},
		"concept":   {Priority: "P5", Target: TargetSelf},
	}
	if d, ok := m[route]; ok {
		d.Source = "llm"
		d.Reason = fmt.Sprintf("llm 分类 conf=%.2f %s", confidence, reason)
		return d, true
	}
	return Decision{}, false
}

// classifyKeyword 有序关键词表（kyaiops 生产验证过的原表裁剪版）。
func classifyKeyword(input string) Decision {
	lower := strings.ToLower(input)
	for _, rule := range keywordRules {
		for _, kw := range rule.keywords {
			if strings.Contains(lower, strings.ToLower(kw)) {
				return Decision{Priority: rule.priority, Target: rule.target, WantPlan: rule.plan,
					Reason: "关键词命中「" + kw + "」", Source: "keyword"}
			}
		}
	}
	return Decision{Priority: "P5", Target: TargetSelf, Reason: "无匹配规则，按概念类自答", Source: "keyword"}
}
