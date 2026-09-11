// Package metrics Prometheus 指标（PHASE3_PLAN WP-E2）：会话/审批/LLM tokens 三域。
// 采集经事件订阅与 obsx OnUsage 回调驱动——引擎与审批逻辑零侵入；
// 指标统一注册进 ekit metrics.Registry（与中间件 HTTP 指标同源），/metrics 由 ekit hertz/metrics 暴露。
package metrics

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"

	ekitmetrics "git.enjoye.top/enjoydream/ekit/observability/metrics"
)

var (
	sessionTotal = promauto.With(ekitmetrics.Registry).NewCounterVec(prometheus.CounterOpts{
		Name: "bianque_sessions_total",
		Help: "会话终态计数（按入口 entry 与终态 status）",
	}, []string{"entry", "status"})

	approvalTotal = promauto.With(ekitmetrics.Registry).NewCounterVec(prometheus.CounterOpts{
		Name: "bianque_approvals_total",
		Help: "审批单生命周期计数（requested / decided / expired）",
	}, []string{"type", "status"})

	llmTokens = promauto.With(ekitmetrics.Registry).NewCounterVec(prometheus.CounterOpts{
		Name: "bianque_llm_tokens_total",
		Help: "LLM token 用量（kind=prompt|completion，按 obsx stage=agent slug）",
	}, []string{"stage", "kind"})

	llmCalls = promauto.With(ekitmetrics.Registry).NewCounterVec(prometheus.CounterOpts{
		Name: "bianque_llm_calls_total",
		Help: "LLM 调用次数（按模型与 stage）",
	}, []string{"model", "stage"})

	intentTotal = promauto.With(ekitmetrics.Registry).NewCounterVec(prometheus.CounterOpts{
		Name: "bianque_intents_total",
		Help: "意图路由决策计数（source=keyword|keyword-hard|disambig|fallback|llm；priority=P0-P6；target=agent slug 或 self）",
	}, []string{"source", "priority", "target"})

	busDropped = promauto.With(ekitmetrics.Registry).NewGauge(prometheus.GaugeOpts{
		Name: "bianque_eventbus_dropped_total",
		Help: "事件总线慢订阅丢弃累计（订阅缓冲满被丢的事件数；持续增长=订阅侧消费过慢）",
	})

	automationTotal = promauto.With(ekitmetrics.Registry).NewCounterVec(prometheus.CounterOpts{
		Name: "bianque_automations_total",
		Help: "自动化拍触发计数（result=created|skipped_overlap|failed）",
	}, []string{"result"})

	automationQueue = promauto.With(ekitmetrics.Registry).NewGauge(prometheus.GaugeOpts{
		Name: "bianque_automation_queue_pending",
		Help: "自动化定时任务队列待处理数（timertask PendingCount；持续增长=消费侧停摆）",
	})
)

// SetBusDropped 暴露事件总线丢弃计数（此前 Dropped() 无任何消费点，丢帧不可见）。
func SetBusDropped(n int64) { busDropped.Set(float64(n)) }

// ObserveAutomation 自动化拍触发结果。
func ObserveAutomation(result string) { automationTotal.WithLabelValues(result).Inc() }

// SetAutomationQueue 暴露定时任务队列积压（sweep 周期采样）。
func SetAutomationQueue(n int64) { automationQueue.Set(float64(n)) }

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
