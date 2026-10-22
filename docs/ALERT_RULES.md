# Prometheus 告警规则包（批次二百七十五，企业级 P1）

> 2026-10-10。指标面=/metrics（抓取令牌见 conf security.metrics_token，批162）；
> 指标名单源 internal/metrics。本档给可直接落 prometheus rules 的 YAML + 每条的
> 语义注释；阈值按内部部署 2~8 副本规模标定，按实测调。

```yaml
groups:
  - name: bianque-availability
    rules:
      # 存活探针失联（kube-probe 或 blackbox 探 /healthz；进程死/端口死）。
      - alert: BianqueDown
        expr: up{job="bianque"} == 0
        for: 2m
        labels: {severity: critical}

      # 就绪探针持续失败（DB 不可达——依赖故障，非进程故障，勿重启 pod）。
      - alert: BianqueNotReady
        expr: probe_success{job="bianque-readyz"} == 0
        for: 5m
        labels: {severity: critical}

  - name: bianque-data-plane
    rules:
      # 事件落库失败（SSE/审计共源；丢事件=游标缺口）。
      - alert: BianqueEventInsertFailing
        expr: increase(bianque_events_insert_failed_total[10m]) > 5
        for: 5m
        labels: {severity: warning}

      # 行为日志批量丢弃（写满丢弃是降级不是错误，但持续丢=容量问题）。
      - alert: BianqueAccessLogDropping
        expr: increase(bianque_accesslog_dropped_total[15m]) > 100
        for: 15m
        labels: {severity: warning}

      # eventbus 广播积压丢帧（hub 消费跟不上）。
      - alert: BianqueEventBusDropping
        expr: increase(bianque_eventbus_dropped_total[10m]) > 50
        for: 10m
        labels: {severity: warning}

  - name: bianque-llm
    rules:
      # **LLM 限流重试耗尽**（该模型在退避重试后仍失败：凭证/额度/网关故障）。
      # 为什么必须是这条而不是别的（2026-10-22 215 实弹）：整场 LLM 不可用的故障在
      # 事件面（只有 attempt_retried 与报告正文）、指标面（llm_calls 只在**成功**时
      # 自增 ⇒ 一次都没成功就完全不出现；单一模型无备时 failovers/breaker 也不出现）、
      # 告警面（215 无 Prometheus 抓取）**三处全静默**——只有「重试耗尽」这个失败
      # 定型点能直接表达「LLM 不可用」。
      - alert: BianqueLLMRetryExhausted
        expr: increase(bianque_llm_retry_exhausted_total[10m]) > 0
        for: 5m
        labels: {severity: critical}

      # 模型熔断打开（该模型持续不可用，已切备——观察恢复）。
      - alert: BianqueLLMBreakerOpen
        expr: bianque_llm_breaker_opens_total > 0
        for: 5m
        labels: {severity: warning}

      # 备切换频繁（端点不稳）。
      - alert: BianqueLLMFailoverStorm
        expr: increase(bianque_llm_failovers_total[15m]) > 10
        for: 15m
        labels: {severity: warning}

      # 工具 schema 违约面（模型输出不符 outputSchema；持续=提示词/模型退化信号）。
      - alert: BianqueToolSchemaViolations
        expr: increase(bianque_tool_schema_violations_total[1h]) > 20
        for: 1h
        labels: {severity: warning}

      # 成本账目缺口：有 LLM 调用**没配单价**（运维没在「设置 → LLM」按模型名配
      # 输入/输出单价）→ 该调用成本恒记 0。「价格未知」≠「免费」：不告警则账单
      # 空着没人知道（这正是 §3.1 阻塞项 #6「成本漏配静默记 0」的观测面）。
      # 与启动 WARN（run.go 的 warnLLMPricing）互补：那个只在**启动时**点名在用
      # 模型，这个盯**运行期**实际发生的未配价调用（含启动后才切过去的模型）。
      - alert: BianqueLLMUnpricedCalls
        expr: increase(bianque_llm_unpriced_calls_total[30m]) > 0
        for: 5m
        labels: {severity: warning}

  - name: bianque-intent
    rules:
      # 语义层状态非 ok（off/failed/uncalibrated——路由退化到确定性兜底）。
      - alert: BianqueSemanticLayerDegraded
        expr: bianque_intent_semantic_state != 3
        for: 15m
        labels: {severity: warning}

      # 仲裁/分歧激增（路由质量漂移信号，配合 golden 趋势看）。
      - alert: BianqueIntentArbitrationSpike
        expr: increase(bianque_intent_arbitrations_total[1h]) > 30
        for: 1h
        labels: {severity: info}

  - name: bianque-automation
    rules:
      # 自动化队列积压（执行副本跟不上触发节奏）。
      - alert: BianqueAutomationQueuePending
        expr: bianque_automation_queue_pending > 20
        for: 15m
        labels: {severity: warning}

  - name: bianque-audit   # 批266 审计面观测（外发游标停摆以缺口告警，见 SIEM_FORWARDING §5.3）
    rules:
      # 审计外发失败持续（游标不推进=at-least-once 在堆积；SIEM 侧缺口也会告）。
      - alert: BianqueAuditForwardStalled
        expr: increase(bianque_audit_forward_failed_total[30m]) > 0
        for: 30m
        labels: {severity: warning}
```

> 注：`bianque_llm_breaker_opens_total` / `bianque_audit_forward_failed_total`
> 此前均为**空壳**——前者文档写成了 `bianque_llm_breaker_open`（漏 `_total`，
> 实际指标名带后缀），后者**指标根本不存在**（no data = no fire，规则永不触发）。
> 2026-10-20 两者均已修：文档改正指标名，审计外发失败计数补点
> （`internal/metrics` + `internal/service/audit_svc.go` 埋点）。新增规则引用的
> 指标若未落地，`make alert-metrics-check` 会红（防再犯）。
>
> 2026-10-20 补 `BianqueLLMUnpricedCalls`（成本账目缺口面）：`bianque_llm_unpriced_calls_total`
> 是「价格未知≠免费」的**唯一**信号面（台账 §4.3 #19），指标此前**只落地未被盯**——
> 指标在 `/metrics` 里躺着却没规则消费，等于「账有洞但没人知道」。

## 配套抓取配置要点

```yaml
scrape_configs:
  - job_name: bianque
    metrics_path: /metrics
    authorization:
      credentials: <security.metrics_token>   # 配了 token 时必带（批162 匿名 401）
    static_configs: [{ targets: ['bianque:8900'] }]
  # 就绪探针：**不可直抓 /readyz**（此前如此配置）——/readyz 返回的是 JSON
  # （{"status":"ready"} / 503 {"status":"not_ready"}），不是 Prometheus 文本
  # 格式，直抓必然失败（就绪告警因而抓不到数据）。正确形态是把 blackbox 的
  # /probe 端点当抓取目标，探针目标经 relabel 传参——/readyz 的 200/503 语义
  # 正好被 http_2xx 模块表达（503 → probe_success=0）。
  # 前置依赖：blackbox_exporter 已部署（本条抓取依赖它，不是平台自带能力）。
  - job_name: bianque-readyz
    metrics_path: /probe
    params: {module: [http_2xx]}
    static_configs:
      - targets: ['http://bianque:8900/readyz']
    relabel_configs:
      - source_labels: [__address__]
        target_label: __param_target
      - source_labels: [__param_target]
        target_label: instance
      - target_label: __address__
        replacement: blackbox-exporter:9115
```

SIEM 侧告警（审计语义层）见 docs/SIEM_FORWARDING.md §5——与本档的 Prometheus
资源层告警互补：前者管「谁干了什么」，本档管「平台健不健康」。
