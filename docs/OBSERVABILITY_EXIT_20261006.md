# 观测出口 Runbook（批次一百八十八，路线图 R6）

> 对话 agent 的外部观测互通三件：GenAI 语义约定指标、OTLP http 导出通道（Langfuse 等）、
> 定期在线评测趋势。R6c 的运行面在 admin 设置→评测（运行留痕 bq_eval_run 带时间戳）。

## 1. 接入 Langfuse（trace 面）

conf（etc/config-<env>.yaml）：

```yaml
otel:
  enable: true
  protocol: http                      # 缺省 grpc（自建 collector）；Langfuse 走 OTLP/HTTP
  endpoint: https://<langfuse-host>/api/public/otel/v1/traces
  headers:
    Authorization: "Basic ${BQ_LF_BASIC}"   # base64(<public_key>:<secret_key>)，env 注入不落盘
  # sample_ratio: 1.0
```

- `Authorization` 值支持 `$VAR`/`${VAR}` 环境引用，空展开=剔除该头+启动 WARN（密钥不落
  配置文件纪律，同 mcp.headers）。
- `protocol: http` 形态下 headers 才生效；grpc 形态（缺省）保持存量 collector 语义。
- 导出惰性建连：endpoint 不可达只影响导出不影响业务（obs.go 既有纪律）。
- span 属性词表（bq.call_id/bq.identity.verdict 等）是检测面契约，见 scheduler/observe.go。

## 2. GenAI 语义约定指标（Prometheus /metrics）

LLM 用量指标的现役单源（`scheduler.PublishUsage` 写入；OTel gen_ai.* semconv 对齐，
Grafana GenAI 看板可直接抓）：

| 指标 | 维度 | 说明 |
|---|---|---|
| `gen_ai_client_token_usage_total` | gen_ai_request_model, gen_ai_token_type(input/output/cached) | token 用量；cached 单列=缓存命中率基线（R11 前置） |
| `gen_ai_client_operation_total` | gen_ai_request_model, gen_ai_operation_name=chat | 调用次数 |
| `gen_ai_client_operation_duration_seconds` | gen_ai_request_model | 调用时延直方图（0.5s~120s 桶） |

注：旧 `bianque_llm_calls_total`/`bianque_llm_tokens_total` 为死指标（usage sink 从未
接线），保留不删（外部看板兼容），新看板一律用 gen_ai 面。

## 3. 定期在线评测趋势（eval_auto）

```yaml
eval_auto:
  enabled: true        # 缺省关；开启即 boot WARN（真实 LLM 额度消耗面）
  interval: 24h        # 缺省 24h；显式非正值拒载
  set_id: 1            # 目标案例集（admin 设置→评测创建；五列 TSV/JSON 导入）
```

- 到点自动发起一轮评测（逐案回放+路由自动判分），上轮未完自动跳过（ListRuns 预检 +
  StartRun TryLock 双保险）。
- 趋势数据=bq_eval_run（status/route_hits/created_at），admin 设置→评测页即时间线；
  发起面指标 `bianque_eval_auto_total{result=started|skip_running|error}`。
- 配置齐即激活显性化：`eval_auto.enabled=true` 启动日志 WARN 提示（额度消耗面纪律）。
