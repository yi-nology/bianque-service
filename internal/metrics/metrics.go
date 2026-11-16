// Package metrics Prometheus 指标（PHASE3_PLAN WP-E2）：会话/审批/LLM tokens 三域。
// 采集经事件订阅与 obsx OnUsage 回调驱动——引擎与审批逻辑零侵入；
// 指标统一注册进 ekit metrics.Registry（与中间件 HTTP 指标同源），/metrics 由 ekit hertz/metrics 暴露。
package metrics

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"

	ekitmetrics "github.com/oekit/metrics"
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

	// admissionRejected 准入/容量拒绝计数（批次五百八十五，kernel scheduling 的
	// Decision.Reason 驱动）。
	//
	// 为什么要有：三处「满了就拒」此前**只有本进程的诊断快照**（spawn 的 Stats()），
	// Prometheus 面完全看不见——「拒了多少、因为容量还是因为排队」在故障复盘里
	// 只能靠猜。reason 是 kernel 的**机器可判词表**，两值处置不同：
	//   in_flight_full —— 容量问题（重试无用，要加容量/收敛在途）；
	//   queue_full     —— 拥塞问题（退避重试有意义，等本轮消化）。
	admissionRejected = promauto.With(ekitmetrics.Registry).NewCounterVec(prometheus.CounterOpts{
		Name: "bianque_admission_rejected_total",
		Help: "准入拒绝计数（gate=spawn|input_queue，reason=in_flight_full|queue_full；非零=该面在拒活儿，按 reason 定处置）",
	}, []string{"gate", "reason"})

	// spawnQuotaErrors spawn 跨副本配额账本交互失败（批次五百八十八，kernel
	// scheduling.QuotaStore）。非零 = 全局配额面在退化（fail-open / 租约泄漏）。
	spawnQuotaErrors = promauto.With(ekitmetrics.Registry).NewCounterVec(prometheus.CounterOpts{
		Name: "bianque_spawn_quota_errors_total",
		Help: "spawn 跨副本配额账本交互失败（op=reserve|release；非零=全局配额在退化，reserve 失败已 fail-open 放行）",
	}, []string{"op"})

	// sessionStatusWriteFailed 会话状态迁移写失败计数（from→to），批次五百四十四。
	//
	// 为什么必须有：挂起期（waiting_approval）的会话状态迁移写此前**丢弃返回值**——
	// 「写不进去」（DB 故障）与「他方已处理」（零行竞态）都无声 ⇒ 会话状态可能与事实
	// 不符，而面板上什么都看不出来。非零即 DB 面异常。
	sessionStatusWriteFailed = promauto.With(ekitmetrics.Registry).NewCounterVec(prometheus.CounterOpts{
		Name: "bianque_session_status_write_failures_total",
		Help: "会话状态迁移写失败计数（from→to；非零=DB 面异常导致迁移未落，会话状态可能与事实不符）",
	}, []string{"from", "to"})

	// sessionStalledWaitConverged 从滞留等待审批态收敛到终态的会话数，批次五百四十四。
	//
	// 正常路径恒 0：等待审批态在决策落地后毫秒级回迁 running，终态写从 running 起。
	// 非零 = 有会话的挂起期迁移写丢失过、靠终态收敛的修复路径救回——这是**曾经搁浅**
	// 的计数，不是当前搁浅数（当前搁浅数看诊断面 sessions.stalled_waiting）。
	sessionStalledWaitConverged = promauto.With(ekitmetrics.Registry).NewCounterVec(prometheus.CounterOpts{
		Name: "bianque_session_stalled_wait_converged_total",
		Help: "从滞留等待审批态收敛到终态的会话数（to=终态；正常路径恒 0，非零=此前有会话状态迁移写丢失）",
	}, []string{"to"})

	// sessionOrphanStepsSettled 终态收敛时结算滞留环节行的行数（按终态 status），批次五百四十五。
	//
	// 正常路径恒 0：环节行都随自己的迁移写收口。非零 = 有环节迁移写丢失过（DB 抖动或
	// 编排 ctx 已死）⇒ 残留的 created/running 环节被终态兜底收 failed。
	sessionOrphanStepsSettled = promauto.With(ekitmetrics.Registry).NewCounterVec(prometheus.CounterOpts{
		Name: "bianque_session_orphan_steps_settled_total",
		Help: "终态收敛时结算滞留环节行的行数（status=会话终态；正常路径恒 0，非零=此前有环节迁移写丢失）",
	}, []string{"status"})

	// sessionOrphanStepsSettleFailed 滞留环节行结算写失败次数（批次五百四十五）：非零即
	// DB 面异常——此时残留环节行仍会滞留在库里（诊断面 sessions.orphan_steps 能看到残留）。
	sessionOrphanStepsSettleFailed = promauto.With(ekitmetrics.Registry).NewCounter(prometheus.CounterOpts{
		Name: "bianque_session_orphan_steps_settle_failures_total",
		Help: "滞留环节行结算写失败次数（非零=DB 面异常，残留环节行未被收口）",
	})

	llmTokens = promauto.With(ekitmetrics.Registry).NewCounterVec(prometheus.CounterOpts{
		Name: "bianque_llm_tokens_total",
		Help: "LLM token 用量（kind=prompt|completion，按 obsx stage=agent slug）",
	}, []string{"stage", "kind"})

	llmCalls = promauto.With(ekitmetrics.Registry).NewCounterVec(prometheus.CounterOpts{
		Name: "bianque_llm_calls_total",
		Help: "LLM 调用次数（按模型与 stage）",
	}, []string{"model", "stage"})

	// llmUnpricedCalls 「价格未知」的 LLM 调用计数（台账 §4.3 #19 成本完备性）。
	//
	// 为什么单独一指标：本仓计价口径是「**只认运维显式配过的键**」，没配价的模型
	// 成本恒记 0——而 0 与「免费模型」在账单上**不可区分**。此指标非零 = 成本账有洞
	// （账是空的，且没有任何其他信号能说清是「没花钱」还是「没计价」）。
	llmUnpricedCalls = promauto.With(ekitmetrics.Registry).NewCounterVec(prometheus.CounterOpts{
		Name: "bianque_llm_unpriced_calls_total",
		Help: "LLM 调用中「价格未知」的次数（按模型）——非零=该模型未配价，成本恒记 0（价格未知≠免费）",
	}, []string{"model"})

	// intentTotal 意图路由决策计数（批次五百八十三：target → target_kind）。
	//
	// ⚠️ **agent slug 不进 label**：slug 取值随专家目录增长（kernel
	// metrics.ForbiddenLabels 的 agent_slug 条：无界基数会让指标时序数按目录规模
	// 膨胀）。逐专家的明细在 `intent_routed` 事件面（控制台路由卡渲染决策树），
	// 指标面只留**有界**的粗档：self=直答（未派专家）/ agent=派给某专家。
	// 三值封闭词表（none 只覆盖 payload 缺 target 的存量/异常事件）。
	intentTotal = promauto.With(ekitmetrics.Registry).NewCounterVec(prometheus.CounterOpts{
		Name: "bianque_intents_total",
		Help: "意图路由决策计数（source=keyword|keyword-hard|disambig|fallback|llm|decision；priority=P0-P6；target_kind=self|agent|none；逐专家明细见 intent_routed 事件）",
	}, []string{"source", "priority", "target_kind"})

	// intentTrack 轨道分布计数（批次二百四十一，批 196 R3 track 字段的 Prometheus 面）：
	// general 占比异常抬升/骤降=分界漂移的告警地基（看板面走 /overview intent_track 聚合，
	// 两者同事件源不同出口）。track 缺失（批 196 部署前存量轮）不计数。
	intentTrack = promauto.With(ekitmetrics.Registry).NewCounterVec(prometheus.CounterOpts{
		Name: "bianque_intent_track_total",
		Help: "意图路由轨道计数（track=deterministic|general，intent_routed payload.track 驱动）",
	}, []string{"track"})

	busDropped = promauto.With(ekitmetrics.Registry).NewGauge(prometheus.GaugeOpts{
		Name: "bianque_eventbus_dropped_total",
		Help: "事件总线慢订阅丢弃累计（订阅缓冲满被丢的事件数；持续增长=订阅侧消费过慢）",
	})

	// 事件落库失败与会话 Hub 丢帧（2026-10-03 会话平面审计）：落库失败=审计+SSE 双丢
	// （非零即 DB 面异常）；Hub 丢帧由 event-tail 1s 兜底补灌，持续增长=某会话连接消费过慢。
	eventsDropped = promauto.With(ekitmetrics.Registry).NewGauge(prometheus.GaugeOpts{
		Name: "bianque_events_insert_failed_total",
		Help: "事件落库失败累计（审计+SSE 双丢；非零即 DB 面异常）",
	})

	hubDropped = promauto.With(ekitmetrics.Registry).NewGauge(prometheus.GaugeOpts{
		Name: "bianque_session_hub_dropped_total",
		Help: "会话 Hub 慢订阅丢帧累计（event-tail 兜底补灌；持续增长=某会话连接消费过慢）",
	})

	accessLogDropped = promauto.With(ekitmetrics.Registry).NewGauge(prometheus.GaugeOpts{
		Name: "bianque_accesslog_dropped_total",
		Help: "访问日志写满丢弃累计（channel 1024 满被丢的条数；持续增长=落库侧消费过慢）",
	})

	accessLogFlushFailed = promauto.With(ekitmetrics.Registry).NewGauge(prometheus.GaugeOpts{
		Name: "bianque_accesslog_flush_failed_total",
		Help: "访问日志批量落库失败累计（DB 抖动/关停时序异常；非零=面板存在对应缺口）",
	})

	// auditForwardFailed 审计外发失败计数（2026-10-20 补点）：告警规则
	// docs/ALERT_RULES.md 的 BianqueAuditForwardStalled 引用本指标，而指标此前
	// **根本不存在**——规则永不 fire（no data = no fire），「外发游标停摆」这个
	// 缺口告警是空壳。补点后该告警才可能触发。
	auditForwardFailed = promauto.With(ekitmetrics.Registry).NewCounterVec(prometheus.CounterOpts{
		Name: "bianque_audit_forward_failed_total",
		Help: "审计外发失败计数（sink=webhook|syslog；持续非零=外发游标停摆，事件在堆积）",
	}, []string{"sink"})

	// auditPersistFailed 审计**落库**失败计数（2026-10-22 实弹补点）：管理动作写审计链
	// 失败时只留一条 WARN 日志 ⇒ 链上缺一行但 verify 仍报 ok（链自洽，缺口不可见）
	// ⇒ 「管理动作有没有留痕」这件事在面板上完全看不出来。补点后缺口才有暴露面。
	auditPersistFailed = promauto.With(ekitmetrics.Registry).NewCounterVec(prometheus.CounterOpts{
		Name: "bianque_audit_persist_failed_total",
		Help: "审计落库失败计数（action=管理动作名；持续非零=审计链存在缺口，verify 不会报出来）",
	}, []string{"action"})

	automationTotal = promauto.With(ekitmetrics.Registry).NewCounterVec(prometheus.CounterOpts{
		Name: "bianque_automations_total",
		Help: "自动化拍触发计数（result=created|skipped_overlap|failed）",
	}, []string{"result"})

	automationQueue = promauto.With(ekitmetrics.Registry).NewGauge(prometheus.GaugeOpts{
		Name: "bianque_automation_queue_pending",
		Help: "自动化定时任务队列待处理数（timertask PendingCount；持续增长=消费侧停摆）",
	})

	intentDisagreements = promauto.With(ekitmetrics.Registry).NewCounterVec(prometheus.CounterOpts{
		Name: "bianque_intent_disagreements_total",
		Help: "意图路由 LLM/词表分歧计数（llm_target=LLM 分类落点，keyword_target=被抢跑词表命中落点）",
	}, []string{"llm_target", "keyword_target"})

	intentArbitrations = promauto.With(ekitmetrics.Registry).NewCounterVec(prometheus.CounterOpts{
		Name: "bianque_intent_arbitrations_total",
		Help: "意图路由词表仲裁计数（LLM 分类被严格更高优先级词表命中推翻：from=LLM 落点，to=仲裁落点）",
	}, []string{"from", "to"})

	intentClarify = promauto.With(ekitmetrics.Registry).NewCounterVec(prometheus.CounterOpts{
		Name: "bianque_intent_clarify_total",
		Help: "澄清计数（result=asked 消歧反问挂起|resolved 下一轮确定性衔接成功|term_asked 标准化反问挂起|term_resolved 标准化反问消解成功）",
	}, []string{"result"})

	intentSemantic = promauto.With(ekitmetrics.Registry).NewCounterVec(prometheus.CounterOpts{
		Name: "bianque_intent_semantic_total",
		Help: "embedding 语义路由层计数（result=hit 过线接管|miss 不过线落 LLM 面|error 向量化失败旁路）",
	}, []string{"result"})

	// intentSemanticState 语义面装配态仪表盘（批次二百三十八）：语义层是覆盖增益件，
	// 装配失败/未校准只落 WARN 日志——生产实弹一次「新条目超 TEI 上限致 boot 装配与治理
	// 热更双失败、层静默关闭数日仅 WARN 无告警」。四态互斥 gauge（当前值恒一为 1 其余 0），
	// Prometheus 可告警面 state{failed}=1 直连值班。
	intentSemanticState = promauto.With(ekitmetrics.Registry).NewGaugeVec(prometheus.GaugeOpts{
		Name: "bianque_intent_semantic_state",
		Help: "语义面装配态（state=ok 已装配可接管|failed 配置在但构建失败=静默降级|uncalibrated 已装配未设阈值|off 未配置/关闸；四态互斥恒一为 1）",
	}, []string{"state"})

	intentMemoryHint = promauto.With(ekitmetrics.Registry).NewCounterVec(prometheus.CounterOpts{
		Name: "bianque_intent_memory_hint_total",
		Help: "记忆先读路由提示面计数（批次一百六十一；result=hit 经验接管|miss 无达限经验|error 查询失败；持续为零=总闸未开）",
	}, []string{"result"})

	termNormalized = promauto.With(ekitmetrics.Registry).NewCounterVec(prometheus.CounterOpts{
		Name: "bianque_intent_normalized_total",
		Help: "输入标准化归一计数（source=rule 词表命中|llm 语义面槽位；持续为零=词表覆盖不足）",
	}, []string{"source"})

	llmFailovers = promauto.With(ekitmetrics.Registry).NewCounterVec(prometheus.CounterOpts{
		Name: "bianque_llm_failovers_total",
		Help: "LLM 主备切换计数（主模型请求失败切备份模型重放：from/to=模型名；持续增长=主模型不健康）",
	}, []string{"from", "to"})

	llmBreakerOpens = promauto.With(ekitmetrics.Registry).NewCounterVec(prometheus.CounterOpts{
		Name: "bianque_llm_breaker_opens_total",
		Help: "LLM 主模型熔断打开计数（model=模型名；非零=主模型持续故障，failover 已由熔断直切备模型）",
	}, []string{"model"})

	// llmBreakerTransitions 熔断**状态迁移**计数（批次五百八十二：吃 concurrency v0.38.0
	// 的 WithBreakerStateChangeHandler 红利，concurrency#351 上游已收）。
	//
	// 与 opens 的关系：opens 只记「闭合→打开」且靠宿主比对前后态（上次态在锁外读，
	// 半开探测失败的「重新打开」记不到）；本指标由熔断内核在**状态机锁内**逐次真实
	// 迁移回调一次 ⇒ 三态往返（closed→open / open→half-open / half-open→closed /
	// half-open→open）全部可见。持续 half-open→open = 备模型也在抖；出现
	// half-open→closed 才是真正恢复。
	llmBreakerTransitions = promauto.With(ekitmetrics.Registry).NewCounterVec(prometheus.CounterOpts{
		Name: "bianque_llm_breaker_transitions_total",
		Help: "LLM 熔断状态迁移计数（model=模型名，from/to=closed|open|half-open；half-open→open 持续=探测仍失败，half-open→closed=已恢复）",
	}, []string{"model", "from", "to"})

	// llmRetryExhausted LLM 限流重试**耗尽**计数（2026-10-22 生产实弹补）。
	//
	// 为什么必须单独一条：llm_calls/llm_tokens 只在**调用成功**时自增 ⇒ LLM 整体不可用时
	// 它们一次都不出现（0 与「没跑过」不可区分）；llm_failovers/llm_breaker_opens 只在
	// 「主备切换/熔断打开」时自增 ⇒ 单一模型无备、或未配熔断时同样不出现。
	// ⇒ 「限流重试耗尽」是失败**定型**的那个点，它的计数是唯一能直接表达
	// 「LLM 不可用」的指标（生产实弹：整场故障在事件/指标/告警三处全静默）。
	llmRetryExhausted = promauto.With(ekitmetrics.Registry).NewCounterVec(prometheus.CounterOpts{
		Name: "bianque_llm_retry_exhausted_total",
		Help: "LLM 限流重试耗尽计数（model=模型名；非零=该模型的调用在退避重试后仍失败，LLM 不可用/额度不足/网关故障）",
	}, []string{"model"})

	chainNodes = promauto.With(ekitmetrics.Registry).NewCounterVec(prometheus.CounterOpts{
		Name: "bianque_chain_nodes_total",
		Help: "诊断链节点执行计数（type=agent|tool|condition|approval|notify|execute；outcome=succeeded|skipped|degraded|rejected|expired|gate_wait；spec 2026-09-18-chain-v2-workflow §6）",
	}, []string{"type", "outcome"})

	mcpToolCalls = promauto.With(ekitmetrics.Registry).NewCounterVec(prometheus.CounterOpts{
		Name: "bianque_mcp_tool_calls_total",
		Help: "MCP 工具调用计数（批次五十六 B；server/tool=调用目标，outcome=ok|error；error=传输/超时类——isError 业务失败已由 errorAsObservation 降级为观察，不计 outcome）",
	}, []string{"server", "tool", "outcome"})

	mcpToolLatency = promauto.With(ekitmetrics.Registry).NewHistogramVec(prometheus.HistogramOpts{
		Name:    "bianque_mcp_tool_latency_seconds",
		Help:    "MCP 工具调用时延（批次五十六 B；含并发档排队外的真实调用时长）",
		Buckets: []float64{0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60, 120},
	}, []string{"server", "tool"})

	negationHits = promauto.With(ekitmetrics.Registry).NewCounter(prometheus.CounterOpts{
		Name: "bianque_intent_negation_total",
		Help: "词表否定守门作废计数（「不要执行」类命中被作废；异常增长=词面误判风险信号）",
	})

	verdictJudgeTotal = promauto.With(ekitmetrics.Registry).NewCounterVec(prometheus.CounterOpts{
		Name: "bianque_verdict_judge_total",
		Help: "结论合议触发计数",
	}, []string{"flow", "result"})

	verdictStanceTotal = promauto.With(ekitmetrics.Registry).NewCounterVec(prometheus.CounterOpts{
		Name: "bianque_verdict_stance_total",
		Help: "合议逐份裁决计数",
	}, []string{"stance"})

	verdictDeltaTotal = promauto.With(ekitmetrics.Registry).NewCounterVec(prometheus.CounterOpts{
		Name: "bianque_verdict_confidence_delta_total",
		Help: "合议校准相对取最低基线的偏移（up/down/same）",
	}, []string{"delta"})

	verdictTriggerTotal = promauto.With(ekitmetrics.Registry).NewCounterVec(prometheus.CounterOpts{
		Name: "bianque_verdict_trigger_total",
		Help: "合议触发门分布（action_conflict/confidence_split/low_confidence/semantic_conflict/benign_conflict/no_conflict_signal/actionable_no_conflict/single_source；批次一百二十八/一百二十九/一百三十）",
	}, []string{"trigger"})

	// decisionCalls 决策模型（System One 协议：Jev 托管 / Laya 自托管）调用计数。
	// result 五态：hit=达门槛采纳|shadow=影子模式只记不采|low=置信度不足回落|
	// error=端点失败回落|off=未启用（连调用都没有）。**持续为 off=配了不用或没配**。
	decisionCalls = promauto.With(ekitmetrics.Registry).NewCounterVec(prometheus.CounterOpts{
		Name: "bianque_decision_total",
		Help: "决策模型调用计数（result=hit 达门槛采纳|shadow 影子模式只记不采|low 置信不足回落|error 端点失败回落|warmup 预热成功|warmup_error 预热失败|off 未启用）",
	}, []string{"result"})

	// decisionLatency 决策模型调用耗时（秒）——决策模型本地跑是毫秒级，
	// 耗时分布是「端点退化成串行慢服务」的最早信号。
	decisionLatency = promauto.With(ekitmetrics.Registry).NewHistogramVec(prometheus.HistogramOpts{
		Name:    "bianque_decision_latency_seconds",
		Help:    "决策模型调用耗时（秒；本地 Laya 毫秒级，托管 Jev 百毫秒级）",
		Buckets: []float64{0.01, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10},
	}, []string{"result"})

	// decisionState 决策面装配态（四态互斥 gauge，恒一为 1）——「配了决策模型但
	// 路由一点没变」靠 state{off/unconfigured} 与 decision_total{off} 两面自证。
	decisionState = promauto.With(ekitmetrics.Registry).NewGaugeVec(prometheus.GaugeOpts{
		Name: "bianque_decision_state",
		Help: "决策面装配态（state=active 生效|shadow 影子|off 已关|unconfigured 开了却没端点；四态互斥恒一为 1）",
	}, []string{"state"})
)

// SetBusDropped 暴露事件总线丢弃计数（此前 Dropped() 无任何消费点，丢帧不可见）。
func SetBusDropped(n int64) { busDropped.Set(float64(n)) }

// SetEventsDropped 暴露事件落库失败累计（pub 失败=审计+SSE 双丢）。
func SetEventsDropped(n int64) { eventsDropped.Set(float64(n)) }

// SetHubDropped 暴露会话 Hub 慢订阅丢帧累计。
func SetHubDropped(n int64) { hubDropped.Set(float64(n)) }

// SetAccessLogDropped 暴露访问日志丢弃/落库失败计数（丢=面板缺口，失败=DB 异常信号）。
func SetAccessLogDropped(dropped, flushFailed int64) {
	accessLogDropped.Set(float64(dropped))
	accessLogFlushFailed.Set(float64(flushFailed))
}

// ObserveAuditForwardFailed 审计外发失败计数（sink 维度：webhook|syslog）。
// 告警规则 docs/ALERT_RULES.md 引用本指标——指标不存在时那条告警是永不触发的
// 空壳（no data = no fire），补点后告警才真正可用。
func ObserveAuditForwardFailed(sink string) { auditForwardFailed.WithLabelValues(sink).Inc() }

// ObserveAuditPersistFailed 审计落库失败计数（action 维度）。
// 落库失败只留 WARN 日志 ⇒ 链缺行但 verify 自洽（报 ok）⇒ 缺口不可见 ⇒ 必须有指标。
func ObserveAuditPersistFailed(action string) { auditPersistFailed.WithLabelValues(action).Inc() }

// PreseedSessionStatus 预播种会话状态迁移的两族计数（批次五百四十四）。
//
// 为什么必须播种：带 label 的 Vec 指标在首个 WithLabelValues 前**不产生任何输出**
// （client_golang 语义——无子序列=无 metric family）⇒ 面板上「无数据」与「0 次」不可
// 分辨，告警规则的 absent() 判据也永远不触发。播种后 /metrics 从 t0 即完整可见。
//
// 播种的 label 空间是**代码里真实会用到的迁移对**（逐条登记，不是笛卡尔积）：
// 挂起期两笔（进入等待审批态 / 回迁运行态）+ 终态收敛四笔（成功/失败/取消 × 两个起点）。
// 幂等（WithLabelValues 返回既有子序列）。
func PreseedSessionStatus() {
	for _, p := range [][2]string{
		{"running", "waiting_approval"},
		{"waiting_approval", "running"},
		{"running", "succeeded"},
		{"running", "failed"},
		{"running", "cancelled"},
		{"waiting_approval", "succeeded"},
		{"waiting_approval", "failed"},
		{"waiting_approval", "cancelled"},
	} {
		sessionStatusWriteFailed.WithLabelValues(p[0], p[1])
	}
	for _, to := range []string{"succeeded", "failed", "cancelled", "timed_out"} {
		sessionStalledWaitConverged.WithLabelValues(to)
	}
}

// init 预播种会话状态迁移计数（静态 label 空间，编译期已知 ⇒ 无需等首样本）。
func init() { PreseedSessionStatus() }

// ObserveSessionStatusWriteFailure 会话状态迁移写失败计数（from→to）。
// 迁移写此前丢弃返回值 ⇒ 写失败与「他方已处理」不可分辨 ⇒ 无此计数则缺口不可见。
func ObserveSessionStatusWriteFailure(from, to string) {
	sessionStatusWriteFailed.WithLabelValues(from, to).Inc()
}

// ObserveSessionStalledWaitConverged 从滞留等待审批态收敛到终态计数（to=终态）。
// 正常路径恒 0；非零=挂起期会话状态迁移写曾丢失、终态收敛靠修复路径救回。
func ObserveSessionStalledWaitConverged(to string) {
	sessionStalledWaitConverged.WithLabelValues(to).Inc()
}

// ObserveSessionOrphanStepsSettled 终态收敛时结算滞留环节行的行数（status=会话终态）。
// 正常路径恒 0；非零=此前有环节迁移写丢失（批次五百四十五）。
func ObserveSessionOrphanStepsSettled(status string, n int64) {
	if n <= 0 {
		return
	}
	sessionOrphanStepsSettled.WithLabelValues(status).Add(float64(n))
}

// ObserveSessionOrphanStepsSettleFailed 滞留环节行结算写失败计数（批次五百四十五）。
func ObserveSessionOrphanStepsSettleFailed() { sessionOrphanStepsSettleFailed.Inc() }

// ObserveAutomation 自动化拍触发结果。
func ObserveAutomation(result string) { automationTotal.WithLabelValues(result).Inc() }

// ObserveChainNode 链节点执行计数（v2 五类节点 × 结局）。
func ObserveChainNode(nodeType, outcome string) { chainNodes.WithLabelValues(nodeType, outcome).Inc() }

// ObserveToolSchemaViolation structuredContent 违反声明 schema 计数（批次一百一十一）。
func ObserveToolSchemaViolation(server, toolName string) {
	toolSchemaViolations.WithLabelValues(server, toolName).Inc()
}

// toolSchemaViolations structuredContent 违反声明 outputSchema 计数（批次一百一十一
// 客户端 SHOULD 校验；漂移=服务端信号，不阻断主流程）。
var toolSchemaViolations = promauto.With(ekitmetrics.Registry).NewCounterVec(prometheus.CounterOpts{
	Name: "bianque_tool_schema_violations_total",
	Help: "工具 structuredContent 违反声明 outputSchema 计数（按 server/tool）",
}, []string{"server", "tool"})

// ObserveMCPTool MCP 工具调用计数+时延（批次五十六 B；采集面与编排直调双路统一挂点）。
func ObserveMCPTool(server, toolName, outcome string, seconds float64) {
	mcpToolCalls.WithLabelValues(server, toolName, outcome).Inc()
	mcpToolLatency.WithLabelValues(server, toolName).Observe(seconds)
}

// PreseedMCPTool 启动期按血缘授予面预播种 0 值序列（批次五十六 C 收尾）：带 label 的
// Vec 指标在首个 WithLabelValues 前不产生任何输出（client_golang 语义——无子序列=
// 无 metric family），而 MCP 工具面是确定的部署清单（=授予并集），播种后 /metrics
// 从 t0 即完整可见，告警 absent() 与看板不再有空窗。幂等（WithLabelValues 返回既有
// 子序列）；histogram 只创建子序列不观测（count=0 语义准确，不引入 0s 样本）。
// 只播 outcome=ok（error 序列首错自现，播种两态徒增基数）。
func PreseedMCPTool(server, toolName string) {
	mcpToolCalls.WithLabelValues(server, toolName, "ok")
	mcpToolLatency.WithLabelValues(server, toolName)
}

// SetAutomationQueue 暴露定时任务队列积压（sweep 周期采样）。
func SetAutomationQueue(n int64) { automationQueue.Set(float64(n)) }

// ObserveIntent 意图路由决策（intent_routed 事件驱动）——路由面运营观测：
// 哪层命中多（关键词/LLM/兜底）、直答 vs 派专家各占多少。
//
// targetKind 必须是**有界词表**（self|agent|none，由调用方的 IntentTargetKind
// 收敛）：专家 slug 本身不进 label（无界基数），逐专家明细见事件面。
func ObserveIntent(source, priority, targetKind string) {
	intentTotal.WithLabelValues(source, priority, targetKind).Inc()
}

// ObserveIntentTrack 路由轨道分布计数（批次二百四十一，R3 track 观测的告警面）：
// 空 track（批 196 部署前存量事件）不计数，防「未知轨道」序列污染看板。
func ObserveIntentTrack(track string) {
	if track == "" {
		return
	}
	intentTrack.WithLabelValues(track).Inc()
}

// ObserveIntentDisagreement LLM 与词表路由分歧（被抢跑词表命中落点 ≠ LLM 落点）。
func ObserveIntentDisagreement(llmTarget, keywordTarget string) {
	intentDisagreements.WithLabelValues(llmTarget, keywordTarget).Inc()
}

// ObserveIntentArbitration 词表仲裁翻案（LLM 被更高优先级词表命中推翻）。
func ObserveIntentArbitration(from, to string) {
	intentArbitrations.WithLabelValues(from, to).Inc()
}

// ObserveIntentClarify 消歧澄清（asked=反问挂起，resolved=下一轮确定性衔接成功；
// term_asked/term_resolved = 标准化反问的挂起与消解；auto_resolved/term_autoskip =
// 批次一百六十一 自主压缩交互——机器身份首轮反问自动消解/跳过）。
func ObserveIntentClarify(result string) {
	intentClarify.WithLabelValues(result).Inc()
}

// ObserveIntentMemoryHint 记忆先读路由提示面（批次一百六十一）：hit=经验接管路由，
// miss=窗口内无达下限经验（旁路），error=查询失败旁路（持续性 error=库异常）。
func ObserveIntentMemoryHint(result string) {
	intentMemoryHint.WithLabelValues(result).Inc()
}

// ObserveIntentSemantic embedding 语义路由层（批次一百一十八）：hit=过线接管路由（省一次
// LLM 分类调用），miss=不过线落 LLM 语义面，error=向量化失败旁路（持续性 error=embedding
// 端点异常，语义层事实失效）。
func ObserveIntentSemantic(result string) {
	intentSemantic.WithLabelValues(result).Inc()
}

// SetIntentSemanticState 语义面装配态四态互斥 gauge（批次二百三十八）。每次调用先清零
// 全部 label 再置目标=1，避免状态迁移后旧态残留双 1（gauge 不随重启自动清，boot/gov
// 热更两处都会重设）。state ∈ {ok,failed,uncalibrated,off}。
func SetIntentSemanticState(state string) {
	intentSemanticState.Reset()
	intentSemanticState.WithLabelValues(state).Set(1)
}

// ObserveTermNormalized 输入标准化归一（attachStandard 出口驱动：rule=词表命中，llm=语义面）。
func ObserveTermNormalized(source string) {
	termNormalized.WithLabelValues(source).Inc()
}

// ObserveLLMFailover LLM 主备切换（agentkit/llm.FailoverModel 切换回调驱动）。
func ObserveLLMFailover(from, to, _ string) {
	llmFailovers.WithLabelValues(from, to).Inc()
}

// ObserveAdmissionRejected 准入拒绝（gate=spawn|input_queue；reason 取 kernel
// scheduling.Decision.Reason 的字面值）。调用点是**拒绝分支**，不是每次判定。
func ObserveAdmissionRejected(gate, reason string) {
	admissionRejected.WithLabelValues(gate, reason).Inc()
}

// ObserveSpawnQuotaError spawn 跨副本配额账本交互失败（op=reserve|release）。
//
// 非零 = 全局配额面在退化（reserve 失败走 fail-open：本次放行但只剩本地闸；
// release 失败=租约泄漏，靠 TTL sweep 回收）。静默降级的形态是「跨副本上限悄悄
// 退回 N×limit」，从其它指标上完全看不出来——所以这条必须有。
func ObserveSpawnQuotaError(op string) {
	spawnQuotaErrors.WithLabelValues(op).Inc()
}

// ObserveLLMBreakerOpen LLM 主模型熔断打开（llm.OnModelBreakerOpen 钩子驱动）。
func ObserveLLMBreakerOpen(modelName string) {
	llmBreakerOpens.WithLabelValues(modelName).Inc()
}

// ObserveLLMBreakerTransition 熔断状态迁移（llm.OnModelBreakerTransition 钩子驱动，
// 上游 WithBreakerStateChangeHandler 在状态机锁内逐次回调——三态往返全可见）。
func ObserveLLMBreakerTransition(modelName, from, to string) {
	llmBreakerTransitions.WithLabelValues(modelName, from, to).Inc()
}

// ObserveLLMRetryExhausted LLM 限流重试耗尽（llm.OnLLMRetryExhausted 钩子驱动）。
// 非零 = 该模型在退避重试后仍失败 ⇒ LLM 不可用/额度不足/网关故障（**唯一**能直接
// 表达「LLM 全挂」的指标：llm_calls 只在成功时自增，单模型无备时 failovers/breaker 也不出现）。
func ObserveLLMRetryExhausted(modelName string) {
	llmRetryExhausted.WithLabelValues(modelName).Inc()
}

// ObserveNegationHit 词表否定守门作废（agentkit/router.OnNegationHit 钩子驱动）。
func ObserveNegationHit() {
	negationHits.Inc()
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

// ObserveLLM 单次 LLM 调用用量（internal/llm usage sink 驱动；供单案例成本核算）。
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

// ── GenAI 语义约定别名面（批次一百八十八 R6a，OTel gen_ai.* semconv 对齐）──
// 外部生态（Grafana GenAI 看板/Langfuse 指标映射）按标准名抓取；房式 bianque_llm_*
// 缺模型维度且 usage sink 未接线（死指标在案），本面为 LLM 用量指标的现役单源——
// 由 scheduler.PublishUsage 写入（单源：llm_usage 事件唯一出口）。
var (
	genAITokens = promauto.With(ekitmetrics.Registry).NewCounterVec(prometheus.CounterOpts{
		Name: "gen_ai_client_token_usage_total",
		Help: "GenAI token usage by model and type (OTel semconv; type=input|output|cached)",
	}, []string{"gen_ai_request_model", "gen_ai_token_type"})
	genAIOperations = promauto.With(ekitmetrics.Registry).NewCounterVec(prometheus.CounterOpts{
		Name: "gen_ai_client_operation_total",
		Help: "GenAI chat operations by model (OTel semconv)",
	}, []string{"gen_ai_request_model", "gen_ai_operation_name"})
	genAIDuration = promauto.With(ekitmetrics.Registry).NewHistogramVec(prometheus.HistogramOpts{
		Name:    "gen_ai_client_operation_duration_seconds",
		Help:    "GenAI chat operation duration by model (OTel semconv)",
		Buckets: []float64{.5, 1, 2.5, 5, 10, 30, 60, 120},
	}, []string{"gen_ai_request_model"})
)

// ObserveGenAIUsage 单次 LLM 调用用量（gen_ai 语义约定维度；cached 单列便于缓存命中率
// 观测——R11 prompt 缓存利用的前置基线）。
func ObserveGenAIUsage(model string, prompt, cached, completion int, seconds float64) {
	if model == "" {
		model = "unknown"
	}
	if prompt > 0 {
		genAITokens.WithLabelValues(model, "input").Add(float64(prompt))
	}
	if cached > 0 {
		genAITokens.WithLabelValues(model, "cached").Add(float64(cached))
	}
	if completion > 0 {
		genAITokens.WithLabelValues(model, "output").Add(float64(completion))
	}
	genAIOperations.WithLabelValues(model, "chat").Inc()
	genAIDuration.WithLabelValues(model).Observe(seconds)
}

// ObserveLLMUnpriced 记一笔「价格未知」的 LLM 调用（按模型）。
//
// 「价格未知」与「成本为 0」必须可区分：前者是**账目缺口**（运维没配价），后者
// 可能是「免费模型」。两者在 cost_usd 上长得一样——这里补一条可告警的信号面。
func ObserveLLMUnpriced(model string) {
	if model == "" {
		model = "unknown"
	}
	llmUnpricedCalls.WithLabelValues(model).Inc()
}

// evalAutoTotal 定期在线评测发起计数（批次一百八十八 R6c；result=started|skip_running|error）。
var evalAutoTotal = promauto.With(ekitmetrics.Registry).NewCounterVec(prometheus.CounterOpts{
	Name: "bianque_eval_auto_total",
	Help: "定期在线评测发起结果（result=started|skip_running|error）",
}, []string{"result"})

// ObserveEvalAuto 定期评测发起留痕。
func ObserveEvalAuto(result string) { evalAutoTotal.WithLabelValues(result).Inc() }

// sessionFollowupTotal 会话级跟进信号（批次一百八十九 R5 第一步）：成功收尾的会话终报
// 是否携带 followups——「本轮结论未闭环」端到端率，链级条件回边（R5 二步）拍板数据源。
var sessionFollowupTotal = promauto.With(ekitmetrics.Registry).NewCounterVec(prometheus.CounterOpts{
	Name: "bianque_session_followup_total",
	Help: "成功会话终报跟进信号（followup=true|false；R5 回边拍板数据源）",
}, []string{"followup"})

// ObserveSessionFollowup 会话级跟进信号留痕。
func ObserveSessionFollowup(followup bool) {
	v := "false"
	if followup {
		v = "true"
	}
	sessionFollowupTotal.WithLabelValues(v).Inc()
}

// injectionSuspectTotal 注入嫌疑计数（批次一百九十一 R13；检测性防御 WARN 起步，
// 只计数不阻断——误报率 golden 积累后再定拦截面）。
var injectionSuspectTotal = promauto.With(ekitmetrics.Registry).NewCounterVec(prometheus.CounterOpts{
	Name: "bianque_injection_suspect_total",
	Help: "工具产出注入特征嫌疑计数（检测性防御 WARN 面，不阻断）",
}, []string{"server", "tool"})

// ObserveInjectionSuspect 注入嫌疑留痕。
func ObserveInjectionSuspect(server, tool string) {
	injectionSuspectTotal.WithLabelValues(server, tool).Inc()
}

// VerdictJudgeInc 结论合议触发计数（result ∈ run|skip_off|skip_gate|skip_error）。
func VerdictJudgeInc(flow, result string) { verdictJudgeTotal.WithLabelValues(flow, result).Inc() }

// VerdictStanceInc 合议逐份裁决计数（stance=adopt|dispute|reject）。
func VerdictStanceInc(stance string) { verdictStanceTotal.WithLabelValues(stance).Inc() }

// VerdictDeltaInc 合议校准相对取最低基线的偏移计数（delta=up|down|same）。
func VerdictDeltaInc(delta string) { verdictDeltaTotal.WithLabelValues(delta).Inc() }

// VerdictTriggerInc 合议触发门分布计数（批次一百二十八；run/skip 各路径统一计数——
// 回答「线上冲突来自哪类门」「语义冲突盲区有多大」）。
func VerdictTriggerInc(trigger string) { verdictTriggerTotal.WithLabelValues(trigger).Inc() }

// ObserveDecision 决策模型调用观测（result 见 decisionCalls 的五态口径）。
func ObserveDecision(result string, seconds float64) {
	decisionCalls.WithLabelValues(result).Inc()
	decisionLatency.WithLabelValues(result).Observe(seconds)
}

// SetDecisionState 决策面装配态四态互斥 gauge（state ∈ {active,shadow,off,unconfigured}）。
func SetDecisionState(state string) {
	decisionState.Reset()
	decisionState.WithLabelValues(state).Set(1)
}
