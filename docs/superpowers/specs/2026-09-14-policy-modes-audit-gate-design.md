# 执行策略四模式与操作审计门（OperationGate）设计

> 状态：已实施——四模式权限+审计门，门核心下沉 agentkit/policy v0.9.6（2026-09-19 登记复核）

> 日期：2026-09-14。背景：bianque 的门禁骨架已相当完整——从输入到落地共 11 个门禁点（输入校验、路由硬规则/P0 红线、协议闸、提审前三拦、风险合成只升不降、审批闸、一次性 token、server 端第二层 safety 门、verify 软人门、恢复 deny-by-default），但「是否需要人参与」是**分散裁决**的：①没有统一的操作审计抽象，审计上答不了「这次放行是谁裁的、依据什么」；②没有会话级策略——全仓无 permission mode / auto-approve 概念（最接近的 `fast_track` 只调超时档不改决策语义），人参与与否只由全局配置+风险等级决定；③LLM ReAct 采集面的工具调用只有「白名单+超时+事后观测」，裁决不留痕。本设计把散点收敛为一个**操作审计门**：每次操作必过、裁决三值、全程留痕；四种执行模式是这套裁决之上的策略预设，而非审计的豁免。

**拍板记录**（2026-09-14）：①路线=方案 A（统一审计门+模式作为策略预设），LLM 灰区仲裁作为 A 的**可选插件**（conf 开关，默认关）；②L4 双确认短语**任何模式不豁免**；③审计留痕走事件流，不建独立审计表；④一期纯规则裁决，LLM 插件只做灰区仲裁且**只升不降**（不得把 need_human 降为 auto）。

## 1. 范围与非目标

**做**：
1. `OperationGate`（操作审计门）：策略引擎组件，三值裁决 `auto_proceed | need_human | deny`，裁决者四值 `rule | llm | human | system_policy`。
2. 四种执行模式：`confirm`（变更前确认，默认，=现状）/ `auto`（低风险自动执行）/ `plan`（计划模式）/ `full`（完全访问），会话级+自动化任务级挂载。
3. 系统代批路径：auto/full 模式下审批单照常创建、事件照发、token 照发，仅决策者变为 `system_policy`（审批单加 `decided_by` 列，审批中心展示「系统代批」来源）。
4. 采集面 per-call 审查装饰器（照 `timeoutTool` 范式）+ 真执行面步骤级审查，全量 `operation_audited` 留痕。
5. 规则外置：`experts/_shared/operation_policy.yaml`（模式×风险矩阵阈值 + 例外规则），seed 基座同步（experts/ 不入库，改外置文件须同步 `internal/agents/seed/_shared/`——批次十五已踩过的坑）。
6. 前端：创建会话/自动化时选模式、模式徽章、审批卡「系统代批」标签、时间线裁决角标。

**不做**（含理由）：
- **运行中切换模式**：一期只在创建时设定。运行中放松会产生悬空审批竞态（已发审批单按旧模式裁决），收紧又要处理「已批准待执行」的中间语义；等真实需求再立项。
- 全量 LLM 审查（方案 C 全量形态）：一次诊断几十次工具调用，成本/延迟不可接受；LLM 只做规则层的灰区仲裁插件。
- 独立审计窄表：审计查询走事件流（`operation_audited` + tool_call 裁决角标），出现报表需求再建表。
- 跨会话「带方案执行」的后端便利端点：前端用 FinalReport 方案文本组装新会话（confirm 模式）即可，不新增 API。
- 任何模式绕过红线（见 §3 底线清单）。

## 2. 核心语义

1. **审计与放行解耦**：模式改变裁决策略，不移除审计点。任何模式下每个操作都有裁决记录（裁决者、依据、模式）。
2. **自动批准 ≠ 跳过审批**：代批走 `ApprovalSvc.DecideSystem(approvalID, approved, reason)`——审批单、`approval_requested/decided` 事件、HMAC token 全部照旧，`decided_by=system_policy`。审计完整性零降级。
3. **分层裁决、只升不降**：规则层先行（外置 yaml）→ 灰区交 LLM 仲裁插件（可选，只能维持 need_human 或升级，不能放行；超时/失败按 need_human，fail-safe 与全局 deny-by-default 同向）→ 人审兜底。
4. **模式是预设不是旁路**：`auto/full` 的代批范围由「模式×风险矩阵」决定，矩阵外的裁决与 confirm 完全一致。

## 3. 四模式裁决矩阵与红线

| 操作类型 | `confirm`（默认） | `auto` | `plan` | `full` |
|---|---|---|---|---|
| 只读采集（白名单内） | 自动 | 自动 | 自动 | 自动 |
| L1/L2 变更 | 人工审批 | **系统代批** | 只出方案不执行 | **系统代批** |
| L3 变更 | 人工审批 | 人工审批 | 只出方案不执行 | **系统代批** |
| L4 变更 | 双确认 | 双确认 | 只出方案 | 双确认 |
| 黑名单/P0 命中 | 拒绝 | 拒绝 | 拒绝 | 拒绝 |

- 代批阈值：`auto_max_risk=2`、`full_max_risk=3`，外置于 operation_policy.yaml 可调（只能调低不能调高——调高等于扩权，须改 seed 基座走评审）。
- 语义映射：「自动编辑/写文件」在运维语境对应「低风险变更自动执行」（bianque 的危险面是 shell 变更而非文件编辑），共用同一套「L1/L2 自动、L3+ 升人」策略。
- **不可绕过底线**（任何模式生效）：`executors/blacklist.go` 提审前拦截（`plan.go:41`）、P0 路由红线（`intent.go:410`）、bianque-tools/terminalx server 端 safety 门（独立进程防线）、L4 双确认（`approval_svc.go:199`）、变更类工具禁整体重试（agentkit `SideEffectTracker`）、超时/中断 deny-by-default（`approval_svc.go:314`、`recovery.go`）。

## 4. 数据模型与 API

| 位置 | 变更 |
|---|---|
| `internal/model/models.go` Session / Automation | 各加 `PolicyMode string` 列（空=confirm，走现有建表/迁移路径） |
| `internal/model/models.go` Approval | 加 `DecidedBy string` 列（空=human，兼容存量单） |
| `internal/conf/config.go` Approval | 加 `DefaultMode string`（缺省 confirm）+ `LLMArbiter{Enabled bool, Model string}`（缺省关） |
| `idl/session.thrift` CreateSessionReq / `idl/automation.thrift` 对应 Req | 加 `optional string policy_mode`（空/缺省 = conf DefaultMode；非空须 ∈ {confirm,auto,plan,full}，非法值 400） |
| SessionView / AutomationView / 审批列表 VO | 透出 `policy_mode`；审批 VO 透出 `decided_by` |
| `internal/engine/eventbus/eventbus.go` | 新事件 `operation_audited`，payload：`{op_type, mode, verdict, decider, rule_id, risk, summary}`，经现有 `pub` 统一脱敏 |

## 5. OperationGate 组件（internal/engine/policy）

纯函数内核 + 两个插件点，不引入常驻 agent：

```
Gate.Decide(ctx, Op{Mode, OpType, Risk, Tool, Steps, Signals}) -> Verdict{auto_proceed|need_human|deny, decider, rule_id, reason}
  ① 红线层：黑名单/P0 命中 → deny（decider=rule）——实际拦截仍在原位（blacklist.go/intent.go），Gate 复读同一信号源，保证留痕与拦截一致
  ② 矩阵层：模式×风险矩阵 → auto_proceed / need_human / plan_only
  ③ 例外层：operation_policy.yaml 例外规则（工具名动词段/主机标签/时段 → 强制 need_human）优先于矩阵层的 auto
  ④ 灰区仲裁（可选插件）：仅当②③返回 unknown——工具不在 allowlist 评级表且未命中变异动词段、或例外规则匹配冲突——才触发 LLM 仲裁（只升不降，fail-safe=need_human）
```

**插点一：方案执行面**（`scheduler/plan.go:84` Submit 之后）。Gate 裁决：
- `auto_proceed` → `ApprovalSvc.DecideSystem`（decided_by=system_policy，reason 带矩阵/规则依据）→ 现有 `AwaitDecision` 立即返回 approved，token 照签照核销，全链零改动直通执行。
- `need_human` → 现状（人工审批）。
- `plan_only`（会话处于 plan 模式）→ 见 §6。

**插点二：工具调用面**（`runner.go:336` Pool.Tools 返回后，对每个 `tool.InvokableTool` 包审计装饰器，与 `timeoutTool` 同构叠加；`plan.go:183` 真执行面的 `shell_execute` 同样包）。装饰器内调 `Gate.Decide`：
- 采集面白名单内只读工具 → `auto_proceed`（decider=rule，rule_id=allowlist），发 `operation_audited`；
- 命中变异动词段（复用 agentkit `IsMutatingTool`）或例外规则 → 按模式裁决；`deny` 时返回审计错误使该次调用失败（沿工具结果通道留痕，与 `dispatch_denied` 同语义）；
- 全量调用均发 `operation_audited`（payload 极小；量级与 tool_call 同阶，事件表已承受 reasoning 全量，可接受）。

## 6. plan 模式执行流

复用度最高的路径——审批单照发，批准后不执行：

```
plan 模式 + 执行类方案：
  ScreenSteps 黑名单 → 风险合成 → Gate 裁决 plan_only
    → Gate.Submit 审批单照常（审批中心统一体验：可批可驳，拒绝=打回修订）
    → AwaitDecision 返回 approved → 【不进 executeAndVerify】
    → approval 环节落 approved；execute/verify 环节不创建
    → 会话 running→succeeded，FinalReport = 方案全文 + 「计划模式：方案已批准，未执行」标注
    → token 已签不消费，随审批单自然存在（一次性 HMAC，无副作用）
  人工后续动作：会话详情「以此方案执行」→ 前端取方案文本组装新会话（confirm 模式）
```

不选「剪除审批环节」的原因：审批中心是唯一的方案裁决入口，剪掉会让 plan 模式的方案游离在治理面之外；不选「批准后原地二次执行」的原因：执行依赖存活编排协程与 token 生命周期，跨用户决策时间点持有协程不可靠，新会话执行语义最干净。

## 7. 自动化交互

- `Automation.PolicyMode` 缺省 confirm（=现状：无人值守超时 deny）。
- 配 `auto` 后：到点触发 → 低风险方案系统代批自动闭环；L3+ 升人审，审批卡照常推 IM；`needs_review`/failed 经现有 `NotifySessionOutcome`（automation_svc.go:464）推送——无人值守价值最大，且全部复用现有管线，零新机制。
- 自动化不提供任何绕过的既有原则不变：红线层对 automation 会话同等生效。

## 8. 前端

1. 创建会话/自动化表单：模式四选一（默认 confirm），auto/full 附一句风险说明文案。
2. 会话头/自动化列表：模式徽章。
3. 审批中心/审批卡：`decided_by=system_policy` 显示「系统代批」标签 + 裁决依据（rule_id/reason）。
4. 时间线：`operation_audited` 渲染裁决角标（auto 灰 / 代批蓝 / 人审绿 / 拒绝红），复用现有事件卡机制。

## 9. 测试与验收

- 单测：Gate 裁决矩阵全组合（4 模式 × L1-L4 × 黑名单/P0/例外规则）；「只升不降」性质测试（LLM 插件输出含 auto 即失败）；DecideSystem 的 decided_by 落库与事件断言；plan 模式 approved-不执行收尾断言。
- e2e（编号自 A39 起，置于文件末尾轮询段之前，BQ_E2E_PORT=8933）：
  - A39 confirm 缺省回归：不传 policy_mode 行为与现状逐字节一致；
  - A40 auto 代批：policy_mode=auto + 低风险 MOCK_PLAN → 无人工决策自动走完 execute/verify，审批单 decided_by=system_policy；
  - A41 auto 升人审：构造 L3 方案 → waiting_approval 挂起，人工批准后执行；
  - A42 plan 模式：批准后不执行，FinalReport 带「未执行」标注，无 execute 环节；
  - A43 红线不可绕过：full 模式 + 黑名单命令仍 deny；
  - A44 automation policy_mode=auto 无人值守闭环。

## 10. 实现期核实项

1. terminalx confirm_token 与代批的衔接：RealRun 当前直接 `InvokableRun`（realrun.go:132）已通过 server 端 safety 门（e2e 真执行链全绿），核实 shell_execute 的 action 评级/令牌判定路径；若 medium/high 动作需令牌而代批路径无人输入，需定义「已批准 plan_hash」的服务间信任或由 bianque 侧代领令牌——**这是方案 A 唯一可能触到 bianque-tools 仓的点**，实现首日核实。
2. MOCK_PLAN（`llm/mock.go:18`）的固定方案风险档位：A40 需 ≤2，必要时调整 MOCK_PLAN 步骤构成。
3. Approval.DecidedBy 存量单回填：空值即 human，应用启动不做数据迁移，查询层 COALESCE。
