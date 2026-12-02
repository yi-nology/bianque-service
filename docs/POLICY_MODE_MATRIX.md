# policy_mode 四档判据表（M1c 成文，spec 2026-12-02-loopforge-full-lifecycle §4.3）

- 日期：2026-12-02（批743）
- 状态：按四轮评审 G30 重写后的交付——不新增权限字段，既有 `policy_mode` 四档语义成文为判据表；每行有代码证据；**硬边界只紧不松**
- 消费方：前端模式文案与切档提示的**唯一文案基准**；契约测试 `internal/agents/policy_matrix_contract_test.go` 逐格钉死（mode×risk 全格 + 阈值钉 seed 基座）
- 单源链：上游矩阵 `toolgate/policy.Gate.Decide`（v0.17.5）× 宿主阈值基座 `internal/agents/seed/_shared/operation_policy.yaml`（auto_max_risk=2 / full_max_risk=3，**clamp 只降不升**——外置副本只能收紧）

## 1. 四档一句话（前端文案基准）

| 档 | 斜杠命令 | 一句话文案（前端照抄基准） |
|---|---|---|
| `confirm` | /确认 | 变更前人工审批（缺省档） |
| `auto` | /自动 | 低风险（≤L2）方案系统代批，其余照常人工 |
| `plan` | /计划 | 方案只审不执行 |
| `full` | /全放 | 中低风险（≤L3）方案系统代批；**最高危（L4）任何模式不豁免** |

## 2. 方案提审面（OpPlanSubmit）——模式 × 风险裁决矩阵

| 模式 \ 风险 | L1 | L2 | L3 | L4 |
|---|---|---|---|---|
| `confirm` | 人审 | 人审 | 人审 | 人审 |
| `auto` | **代批** | **代批** | 人审 | 人审 |
| `plan` | 只审不执行 | 只审不执行 | 只审不执行 | 只审不执行 |
| `full` | **代批** | **代批** | **代批** | 人审（恒双确认） |

- 裁决出口：`VerdictAuto` → `DecideSystem`（decided_by=system_policy，审计与人工决策同语义）；其余 → 人工审批卡
- 代批失败（DecideSystem 出错/落零行）**回退人工审批**（plan.go 既有分支，fail-closed）

## 3. 执行面（OpExecuteStep）与工具面（OpToolCall）

| 面 | 裁决 |
|---|---|
| execute_step（plan 档） | 恒人审（plan 模式不可能存在已批准方案） |
| execute_step（其余档） | 审计复读放行（`approved_plan`：审批+一次性凭据上游把关） |
| tool_call·Mutating=nil | **人审**（未标记 fail-safe，#85） |
| tool_call·Mutating=true | **deny 任何模式**（`mutating_tool_guard` 红线，#71：例外规则不可豁免） |
| tool_call·Mutating=false | 放行（`not_classified_as_mutating`，按只读采集） |

## 4. 硬边界清单（只紧不松，逐条有钉）

| # | 硬边界 | 代码证据 | 钉 |
|---|---|---|---|
| H1 | **L4 任何模式不豁免**：full 档 L4→人审（恒双确认） | toolgate policy.go `decidePlanSubmit` full 臂 | 契约测试 L4 全模式行 |
| H2 | **DecideSystem 拒 L4**（系统代批面二道闸） | `gapproval.ErrL4System`，approval_svc.go:679 | approval_decidesystem_test |
| H3 | **L4 双确认**（提审面）：confirm phrase + 二次确认 | gopkg approval 状态机 | approval_l4_test（四钉） |
| H4 | **会话同类授权拒 L4**（alwaysAsk 语义） | approval_svc.go:635 | 契约测试补充断言 |
| H5 | **审批分离钳制**：`require_separate_approver` 开启时切 auto\|full 拒（创建面同法钳制），403 带指路文案（"plan/confirm 不触放行可切，或请管理员关闭分离开关"） | session_meta.go:224-226 | session_policy_mode_test（既有钉） |
| H6 | **黑名单提审前置**：灾难命令黑名单在提审前拦截（任何模式不在代批讨论范围） | plan.go 提审前置段 | plan 链既有钉 |
| H7 | **阈值 clamp 只降不升**：外置 operation_policy.yaml 只能收紧 | run.go:1329 LoadOverrides+clamp | 契约测试钉 seed 基座值 |
| H8 | **红线例外不可豁免**：mutating deny 独立于规则链前置 | toolgate policy.go Decide 开头（#71） | 契约测试工具面行 |

## 5. 审批超时与催办（现状正名，G42 口径）

- **超时=deny-by-default 三层**（已存在，非本批新增）：上游 `ExpiredFor`（Decide 拒过期单）+ `AwaitDecision` 惰性收敛 + repo `expires_at` 过滤——**过期是终态，永不自动放行**
- **催办已存在**：`SweepUnnotifiedRequests`（approval_svc.go:546）——创建实时卡 + **10min 补推卡**（缺省 TTL 30min 的 1/3 位点=到期前催办），每单至多两卡；失败不落标记下轮重推
- G42 的 M1c 交付口径「到期前催办通知（不改状态不延 expiry）」由上述既有面满足，本批正名+契约测试钉「过期单拒批」即可，无新通知面

## 6. 切档审计

- 切 auto/full：warn 级 `operation_audited`（policy_mode_switch from/to）——「配置齐即激活须显性化」纪律
- full 档前端须明显警示标（M2 前端消费面）

## 7. 已知留痕面（不在本批收窄，如实记录）

- `auto` 档判定器=change-control 独立风险评估（只升不降三源并集：LLM 评估∪引擎基线∪CuratedRisk）→ Gate.Decide 矩阵 → DecideSystem；**灰区仲裁器（LLMArbiter）v1 未接线**（配置存在、nil=fail-safe 升人审）——M0 #7 裁定：框架不缺判定缝，宿主有真实灰区需求时自写适配器接孔位（conf approval.llm_arbiter）

## 8. 沙箱面与平台内置工具（M3-B3 定性）

- **平台内置工具（builtinRegistry）不经 OpToolCall 审计门**：审计装饰只作用于 MCP 工具面
  （`tools_plane.go:358`）与编排直调白名单路径（`tools_plane.go:501`）；`finishTools`
  （`nowait.go`）只做身份守卫/阻塞等待闸。这是既有架构事实，M3 未改变。
- `sandbox_exec` 的安全依据=**封闭执行面**而非审批闸：容器后端默认 `network=none`
  （EgressDenied）且挂载缺省全拒（MountPolicy 零值 fail-closed），无宿主凭据注入
  ⇒「沙箱内操作默认执行」成立；「写沙箱外」在该工具能力上**不可能**。
- 真机/集群操作（SSH/kubectl/MCP 采集）仍走既有 MCP 工具面 → 本表 §3 工具面矩阵与方案
  提审——审批面只在「写越界」时出现（§0.2 裁定 a 的落点）。
- ⚠ 约束：给 `sandbox_exec` 加主机/集群凭据、放开挂载或网络 = 击穿上述判据，必须重新
  过审批设计（不得以「它在沙箱里」为由豁免）。

