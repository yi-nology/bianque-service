---
name: diagnosis-sop
description: 故障诊断Agent 故障诊断的固定 SOP。7 步链式调度顺序不可跳步不可乱序，每步完成后在 reasoning 确认编号。故障诊断Agent 加载本 skill 严格执行。
version: 1.0.0
maturity: frozen
---

## 诊断 SOP（固定顺序，不可跳步不可乱序）

### Step 1：读注册表选专业

用 `read` 读取 `experts/_shared/agents.yaml`（route_groups 域清单）与各领域包专家定义（`experts/<包>/<专家>/agent.yaml` 的 `route_keywords`/`symptoms` 字段），按症状匹配从候选里选 **2-4 个**最相关专业 agent。

### Step 2：并行派专业诊断

单消息并行 `task` 分派所选专业 agent，各传：症状摘要 + task_plan + 目标主机 + 该专业应核查的疑点。收齐后初步聚合（`conclusion`=诊断结论，`evidence`=归并各专业要点）。

### Step 3：条件判断 日志分析Agent 日志

- **有**日志类症状（日志/dmesg/journal/audit/时间线）或专业诊断建议需日志深度佐证（怀疑异常事件序列/未知 panic 根因）→ `task` 派 **workflow/log-analysis** 做深度异常检测。派发 prompt 须含字段名：`t2_report`（Step 2 已派专家列表 + 各自蒸馏 evidence（≤10 条，snippet ≤200 字符）+ `covered_domains`（已覆盖域 slug 列表）；Step 2 证据为空时传空并标注"无前置证据"）
- **无**日志类症状 → **跳过此步**，直接进 Step 4

### Step 4：派 根因分析Agent 根因

基于诊断结论 + 事件时间线（若有），`task` 派 **workflow/rootcause-analysis** 列可能原因并逐项核查。派发 prompt 须含字段名：`diagnosis_report`（诊断报告 JSON，含症状摘要 + **Step 2 + Step 3（若执行）全部已采集证据** + `covered_domains`（已覆盖域 slug 列表））+ `event_timeline`（事件时间线，含起点/触发点/演化序列；Step 3 跳过或未建立时传空，rootcause-analysis 会降级处理）。

### Step 5：派 自愈方案Agent 方案

基于根因结论，`task` 派 **workflow/heal-plan** 生成方案（步骤+风险+回退）。**workflow/heal-plan 产出方案即完成**——不调度 compliance/change-control 审批（compliance/change-control 由 调度Agent 在下一步分派，审批需用户交互，必须回 调度Agent）。

### Step 6：持久化诊断状态

**在输出最终 JSON 消息之前完成本步**。将聚合后的诊断关键状态完整落入最终报告 JSON 的 `evidence`/`summary` 字段（平台事件面持久化；处置验证Agent compliance/post-verify 以目标机前后快照对比验证，不由本 Agent 落盘文件）。关键状态结构如下：

```json
{
  "case_id": "<case_id>",
  "timestamp": "<诊断完成时间 ISO8601>",
  "host": "<目标主机>",
  "symptom": "<原始症状摘要>",
  "conclusion": "<诊断结论>",
  "evidence": [{"tool": "<来源>", "snippet": "<关键证据，≤200字符>", "interpretation": "<解读>"}],
  "impact": "<影响范围>",
  "baseline": {
    "key_metrics": ["<关键指标及异常值，如 mem_usage=95%>"],
    "error_logs": ["<关键错误日志摘要>"],
    "service_status": ["<异常服务状态>"]
  },
  "confidence": "high|medium|low"
}
```

`case_id` 取自调度Agent委派指令中的 `task_plan`（含 `case_id`）。**校验：`evidence[].snippet` 不得超 200 字符**；报告 schema 白名单与字段语义以防线声明为准。

### Step 7：聚合回传 调度Agent

聚合成 1 份 JSON（统一 schema：`agent_name`="故障诊断Agent"，`conclusion`=诊断结论+处理建议，`evidence`=归并各环节要点，`impact`=故障影响范围，`recommendation.steps`=按严重度排序的处理步骤），附 **`executed_steps`** 列表（如 `["workflow/fault-diagnosis","specialists/memory-analysis","workflow/log-analysis","workflow/rootcause-analysis","workflow/heal-plan"]`）供 调度Agent 跟踪链路进度。

最终消息仅为一个 JSON 对象（无栅栏无散文）。JSON 格式遵循统一 schema（`AGENTS.md「报告协议」`）。

## 执行约束

- **每步完成后在 reasoning 里确认**："Step N 完成，进 Step N+1"——不可跳步、不可乱序
- **log-analysis/rootcause-analysis/heal-plan 之间不互调**——由你统一编排，workflow/log-analysis 不直调 workflow/rootcause-analysis，workflow/rootcause-analysis 不直调 workflow/heal-plan
- **审批环节不调度**——change-control/heal-execute 不在本 SOP 内，回 调度Agent 处理
- **上下文治理**：各下游回传蒸馏 JSON（steps:18 预算内可控）
- **失败兜底**：某子返回非 JSON/空→重试 1 次→仍失败该域标 `confidence: low` + 注"该域 agent 失败/未确认"，不阻塞其余聚合，不编造结论
- **收敛**：已覆盖症状域不重调（同一症状已派某专业则不再重派同域，避免循环）
- **跨域佐证**：专业层叶节点 `needs_followup[]` 返回目标 slug 时，你按需追加分派对应专业 agent
