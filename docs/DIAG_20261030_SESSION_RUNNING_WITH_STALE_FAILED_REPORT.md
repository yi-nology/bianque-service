# 诊断：会话 `sess-1030-2amnmbwh` 显示「会话失败…请重新发起」但实际在运行（2026-10-30）

## 现象

控制台会话页 `sess-1030-2amnmbwh` 顶部显示失败终报：

```
## 会话失败

会话中断且审批已终态（expired）：按 deny by default 收敛，请重新发起
```

但同一时刻：

- `bq_session.status = running`
- 第 6 步 `specialists/k8s-health` = `running`
- 事件流持续产出（793 条 `reasoning_delta`、29 次 `tool_call`）
- `GET /v1/runs/{id}`（extapi 视图）同样返回那句失败终报（55 字符）

⇒ **会话在真跑，报告却写着「已失败，请重新发起」**。

## 时序还原（生产库实证）

| 时刻 | 事件 | 说明 |
|---|---|---|
| 05:22:37 | `turn_started` | 第 1 轮开始（extapi 启动 106 链） |
| 05:28:54 | `chain_node` | 走到处置建议阶段，自提 `config_change` 审批 |
| 05:31:26 | 审批单创建 | 审批 TTL 30 分钟 → 06:01:26 到期 |
| 06:01:26 | 审批 `expired` | 无人批（extapi 无审批面） |
| 06:01:59 | `turn_ended` + `session_finished` | 恢复循环 `RecoverApproved` 收敛为 failed |
| — | 终报写入 | `## 会话失败…请重新发起`（55 字符），status=failed |
| **06:02:24** | `turn_started` | **用户追问注入** → 会话重开 running，第 6 步跑起来 |
| 06:09+ | 持续事件 | 第 6 步 `specialists/k8s-health` 真跑 k8s 巡检 |

⇒ 不一致态的成因：**上一轮失败收敛写的终报，被新一轮的运行态"借用"了**——
新一轮在跑，但它的终报要等**本轮成功收尾**才写（`FinalizeSession(from=running → to=succeeded)`）。

## 根因定位

`internal/engine/scheduler/recovery/recovery.go`：

1. `RecoverApproved`（:145-152）：审批 expired/cancelled/rejected ⇒
   会话 `waiting_approval → running` ⇒ `finishSessionFailed` 写失败终报。
2. `finishSessionFailed`（:417）：`FinalizeSession(from=running → to=failed)`
   ⇒ **status 与终报同一条 UPDATE**，status 被改成 failed（一致性正确）。
3. 用户追问注入（`InjectInput` 终态续跑路）⇒ 会话重置为 running 跑新一轮。
   **但终报仍是上一轮那句失败文案**——新一轮的终报要等收尾才写。

⇒ 这不是「状态与终报打架」（那是批次三百七十四已修的缺陷），而是
**「新一轮在跑期间，读者看到的是上一轮的终报」**。

## 影响面

- 全库扫描：`status ∈ {running, created}` 且终报写着「## 会话失败」的会话
  **只有这 1 个**（正在跑，会自愈）。
- 表现面：控制台会话页 + extapi `GET /v1/runs/{id}` 都会显示那句失败文案。
- **误导点**：用户看到「请重新发起」，实际这一轮正在跑且第 1、2 步都成功了。

## 是否本次修复引入

**否**。本轮修复（`7fd8dd27`）只动：

- `Registry.WithExtraDefsLenient`（坏链不塌全局）
- extapi 追问的 `waiting_approval` 前置判定（回吐正文）

本不一致态的成因（恢复循环失败收敛 + 追问重开）在两处修复之前即存在，
且该会话的第 1 轮失败原因（`not_allowed`）正是本轮修复的对象。

## 自愈路径

本轮成功收尾 ⇒ `FinalizeSession(from=running → to=succeeded)` **同时覆盖终报**
⇒ 失败文案被真实报告替换。已核实 `finishRecoveredSession`（:405）走同一写边界。

## 建议（可另起批次）

1. **追问重开时清/标记旧终报**：续跑轮开始时把 `final_report` 置空或标注
   「（上一轮结论，正在重新分析）」，避免读者把旧终报当本轮结论。
   ⚠️ 注意 `questions.go` 已有 `preReport` 快照对比机制（终态续跑不清 final_report
   ⇒ 不比对会把上一轮报告当本轮答复）⇒ 清终报需同步核对该处。
2. **extapi 视图同源**：运行中会话的 `report` 字段应标注轮次，或在
   `status != 终态` 时不返回旧终报。
3. **恢复循环的失败终报带上轮次标记**：「会话失败（该轮已结束；后续追问会重开新轮）」。

## 附：同一会话的第一轮失败原因（已由本轮修复解决）

```
step 2: specialists/k8s-health → failed
        派发被拒绝: workflow/custom/106-k8s-daily-health-inspection
                   → specialists/k8s-health (depth=2, reason=not_allowed)
```

根因见 [DIAG_20261030_EXTAPI_106_CHAIN_DISPATCH_DENY.md](DIAG_20261030_EXTAPI_106_CHAIN_DISPATCH_DENY.md)
（`chain-starter` 包被停用 ⇒ 悬空 allow ⇒ 注册表整体失败 ⇒ 全体自定义链瘫）。
修复后同链第 2 步 = `succeeded`。
