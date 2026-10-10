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
      # 模型熔断打开（该模型持续不可用，已切备——观察恢复）。
      - alert: BianqueLLMBreakerOpen
        expr: bianque_llm_breaker_open > 0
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

> 注：`bianque_llm_breaker_open` / `bianque_audit_forward_failed_total` 若当前
> 指标面未暴露，规则先落无害（no data=no fire），暴露后自动生效——指标补点挂账。

## 配套抓取配置要点

```yaml
scrape_configs:
  - job_name: bianque
    metrics_path: /metrics
    authorization:
      credentials: <security.metrics_token>   # 配了 token 时必带（批162 匿名 401）
    static_configs: [{ targets: ['bianque:8900'] }]
  - job_name: bianque-readyz
    metrics_path: /readyz
    static_configs: [{ targets: ['bianque:8900'] }]
```

SIEM 侧告警（审计语义层）见 docs/SIEM_FORWARDING.md §5——与本档的 Prometheus
资源层告警互补：前者管「谁干了什么」，本档管「平台健不健康」。
