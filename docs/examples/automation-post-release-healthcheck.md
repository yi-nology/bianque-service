# 发布后健康验证（entry=healthcheck）自动化模板

> A6 改进项（spec docs/superpowers/specs/2026-09-14-aiops-uplift-design §6，对标 HolmesGPT Operator 模式）。
> 前置：目标专家包已声明 `analyzers.yaml`（参考包内映射），实例 mcp.servers 已启用 `sysprobe`。

## 场景

发布/升级完成后对目标主机跑一轮**确定性**健康检查（sysprobe 检查器全组采集）：

- **零 findings** → 会话静默 succeeded（报告「零异常，静默归档」）——无事不扰，不打扰值班；
- **有 findings** → 仅涉事域解释子步（findings 是证据，解释禁止新增），报告逐条对应 analyzer_id，可衔接方案审批。

## 创建无人值守自动化（控制台/等价 API）

```bash
curl -X POST "$BASE/api/v1/automations/create" -H 'Content-Type: application/json' -d '{
  "title": "发布后健康验证：每 30 分钟一轮（发布窗口临时启用）",
  "trigger_type": "cron",
  "cron_expr": "@every 30m",
  "entry": "healthcheck",
  "input": "发布后健康验证：检查本轮发布目标机系统健康状态",
  "host": "target-host-01",
  "policy_mode": "auto",
  "overlap": "skip",
  "max_runs": 12
}'
```

要点：

1. **entry 必须是 `healthcheck`**——该入口是确定性管道（检查器采集→异常才解释），不经意图路由、零 LLM 采集调用；
2. `policy_mode` 建议 `auto`：健康检查本身只读，涉事解释也是 readonly；若解释后给出方案需执行，auto 档按风险矩阵代批（L3+ 仍升人审）；
3. `max_runs` 与发布观察窗口对齐（示例 12×30m=6 小时后自动 completed）；
4. 静默归档不产生通知噪音；异常会话走常规审批/通知面。

## 手动单次验证（等价 API）

```bash
curl -X POST "$BASE/api/v1/sessions" -H 'Content-Type: application/json' -d '{
  "entry": "healthcheck",
  "input": "发布后健康验证",
  "host": "target-host-01"
}'
```

时间线形态：`session_created → step_started(workflow/healthcheck, groups=[...]) → （有异常时）step_finished(specialists/<域>) → report_validated`。
