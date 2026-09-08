// Package metrics Prometheus 指标（PHASE3_PLAN WP-E2）：会话/审批/LLM tokens 三域。
// 采集经事件订阅与 obsx OnUsage 回调驱动——引擎与审批逻辑零侵入；
// 抓取端点 /metrics 由 main 装配（expfmt 文本协议，SkipPaths 已免鉴权免日志）。
package metrics

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

var (
	sessionTotal = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "bianque_sessions_total",
		Help: "会话终态计数（按入口 entry 与终态 status）",
	}, []string{"entry", "status"})

	approvalTotal = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "bianque_approvals_total",
		Help: "审批单生命周期计数（requested / decided / expired）",
	}, []string{"type", "status"})

	llmTokens = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "bianque_llm_tokens_total",
		Help: "LLM token 用量（kind=prompt|completion，按 obsx stage=agent slug）",
	}, []string{"stage", "kind"})

	llmCalls = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "bianque_llm_calls_total",
		Help: "LLM 调用次数（按模型与 stage）",
	}, []string{"model", "stage"})

	intentTotal = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "bianque_intents_total",
		Help: "意图路由决策计数（source=keyword|keyword-hard|disambig|fallback|llm；priority=P0-P6；target=agent slug 或 self）",
	}, []string{"source", "priority", "target"})
)

// ObserveIntent 意图路由决策（intent_routed 事件驱动）——路由面运营观测：
// 哪层命中多（关键词/LLM/兜底）、哪些专家高频被路由。
func ObserveIntent(source, priority, target string) {
	intentTotal.WithLabelValues(source, priority, target).Inc()
}

// ObserveSession 会话终态（session_finished 事件驱动）。
func ObserveSession(entry, status string) {
	if entry == "" {
		entry = "unknown"
	}
	sessionTotal.WithLabelValues(entry, status).Inc()
}

// ObserveApproval 审批生命周期（approval_requested/decided/expired 事件驱动）。
func ObserveApproval(typ, status string) {
	approvalTotal.WithLabelValues(typ, status).Inc()
}

// ObserveLLM 单次 LLM 调用用量（obsx OnUsage 回调驱动；供单案例成本核算）。
func ObserveLLM(model, stage string, prompt, completion int) {
	if prompt <= 0 && completion <= 0 {
		return
	}
	llmCalls.WithLabelValues(model, stage).Inc()
	if prompt > 0 {
		llmTokens.WithLabelValues(stage, "prompt").Add(float64(prompt))
	}
	if completion > 0 {
		llmTokens.WithLabelValues(stage, "completion").Add(float64(completion))
	}
}
