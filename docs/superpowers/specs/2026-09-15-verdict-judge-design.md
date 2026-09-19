# 诊断结论合议层（Verdict Judge）设计

> 状态：已实施——合议层缺省开，flows 可按流回退（2026-09-19 登记复核）

> 日期：2026-09-15。背景：bianque 的多专家结论目前由确定性聚合器（`scheduler/aggregate.go`）N→1 合并：confidence **取最低**、结论**字符串拼接**、evidence 透传。专家各自自报 confidence（`report_types.go:290`，协议层只做枚举校验），**没有第二双眼睛**——多专家结论互相矛盾时聚合层无感知，直接并排呈现给用户；唯一的再推理环节 rootcause-analysis 只在 wantPlan/有执行建议时运行，只读诊断路径零复核。本设计在聚合之后插入一个**结论合议 Agent**：逐份裁决各专家报告（采信/存疑/否决）、校准综合置信度、写面向用户的综合总结——即「主 LLM 审判结论置信度 + 汇总输出」的正式化。

**拍板记录**（2026-09-15）：①一、二期同做——`fault_chain`、`pack_chain`、`patrol`、`healthcheck` 四条链路全量接入，默认开、按流可关；②`reject` 否决执行类建议时**阻塞自动进入方案**，`dispute` 存疑不阻塞只降置信+留痕；③允许合议做少量只读补采（max_iterations=8 兜底），不是纯盲评。

## 1. 范围与非目标

**做**：
1. 新 agent `workflow/verdict-judge`（结论合议Agent，layer=flow/kind=llm，只读）：输入为参与合议的各专家原始报告数组（非聚合报告）+ 用户原始诉求，输出统一报告 JSON + 逐专家裁决 `verdicts`。
2. 确定性触发门 `needJudge`（纯函数）：单源/全 high 无分歧/确定性零 findings 路径**不触发**，合议不是每诊断必跑的固定税。
3. 故障链接线：合议位于诊断环节末尾（rootcause 之后或只读路径的聚合之后），其综合置信度与总结成为最终报告的置信度与总结。
4. 门禁语义：合议对「是否自动进入 planAndApprove」有否决权（仅 reject 生效）；对审批闸、P0 红线、post-verify **零影响**——合议无执行权限，只影响诊断结论的采信与呈现。
5. 协议扩展：`Report.Verdicts []VerdictItem`（宽容解码，仿 ChartSpec 先例：非法 stance 丢弃该条不炸整报）。
6. 新事件 `verdict_judged` + 前端时间线合议卡（采信绿/存疑黄/否决红）+ 报告卡合议区块；指标 3 个计数器。
7. 包声明链接线：`runPackChain` 聚合后同门同协议插入合议；包拓扑零改动——装载期对全部链顶 slug 自动授予 `workflow/verdict-judge` 边（沿 `autoGrantPrimary`「注册即授权」先例），包作者无感。
8. 巡检/健康检查接线：两条流聚合后同门插入；`system-patrol/agent.yaml` 静态加边。
9. **存量缺陷修复（healthcheck 接线的前置）**：`workflow/healthcheck` 全仓（含 gitignored 的 `experts/`）无 agent 定义、无任何 Guard 边，而 Guard allow 矩阵构建期物化、未知 caller 必拒——healthcheckFlow 的 findings 解释子步（`runFanoutChild(caller="workflow/healthcheck")` → steps.go:91 `Guard.Assert`）必被 `not_allowed` 拒绝、降级占位。工作树未提交的 e2e A58 已断言「specialists/memory-analysis succeeded」，按现拓扑推演必红（实现首日实跑证实）。新增 `workflow/healthcheck` engine 定义（边：4 域 specialists + ask-ops + verdict-judge），A58 随本设计转绿。

**不做**（含理由）：
- **简单直派流（ask-ops 等单 agent）不接**：单源无分歧可裁，触发门天然为 false，不特判。
- **巡检 analyzer_first 零 findings 路径不进合议**：零 LLM 卖点不动；合议只可能出现在有 findings 的解释聚合之后，且仍受触发门约束（无人值守场景不为「无分歧」付合议成本）。
- **合议不做根因推理**：rootcause-analysis 是域内推理（假设→证伪→定论），合议是元评审（一致性/证据支撑/分歧消解），职责不合并；wantPlan 路径两者都跑，各一次 LLM，故障链是高风险路径可接受。
- **合议不能上调超过一级置信度**（见 §3 校准规则）——防止评审者变成洗高分者；也不能产生/修改执行建议。

## 2. 现状与问题（设计依据）

1. `Aggregate()` 的 confidence=取最低是**保守下确界**，不区分「诚实的低置信」与「未被采信的分歧」；结论拼接 `[专家] 结论；[专家] 结论` 把矛盾原样交给用户。
2. `hasExec` 判据（`flows.go:77`）取**第一个**子报告的可执行建议，谁先跑完谁说了算，无质量裁决。
3. 只读故障诊断路径（wantPlan=false 且无执行建议）在 rootcause 之前就返回，全程无复核。
4. 根因纪律（「宁可低置信绝不编造」）只约束 rootcause 一个 agent 的 prompt，不是链级机制。

## 3. 核心语义

1. **三值裁决**：对每份参与合议的报告输出 `adopt`（采信）/ `dispute`（存疑：列疑点与建议补采事实，进 needs_followup）/ `reject`（否决：结论缺证据支撑或与证据冲突，须引用具体证据说理）。裁决必须逐条说理，禁止无理由的 adopt。
2. **冲突消解**：两份结论互斥时按证据强度裁决（具体数据点 > 泛泛描述）；无法裁决时综合置信度强制 low 并列明待补采项，**不和稀泥、不臆测排序**（与 rootcause 纪律同源）。
3. **置信度校准规则**（引擎侧硬约束，非 prompt 约束）：
   - 默认值 = 所有 **adopt** 报告置信度的最低值（无 adopt 则 low）；
   - 允许上调**至多一级**，且仅当依据是「低值报告自述证据不足/未采集」类诚实信号（如 scope=out、采集失败），不得因「多数派都说 high」上调；
   - 可自由下调；超限上调由**调度器在合议报告落地时**统一钳制回限值并在 summary 追加校准注记（协议解码层拿不到子报告置信度，钳制只能在调度侧做；宽容处理，不炸报告）。
4. **权限边界**：合议层 readonly、`dispatch_allow` 为空（链的终点，不派发任何子 agent）；其唯一「牙齿」是否决权（§4 门禁语义）；裁决与依据全部进事件流与决策 trace，可审计。
5. **与路由层仲裁的命名切割**：`intent.go` 的分歧仲裁是**路由层**（LLM vs 词表争「派谁去」），本层是**结论层**（评审「结论可不可信」），互不相交，文档与事件名不混用。

## 4. 触发门与门禁语义

`needJudge(reports []protocol.Report) (bool, reason)`（纯函数，单测全组合）：

```
有效报告 = conclusion 非空 且 confidence ∈ 枚举 且非 degraded/stub 占位
（占位报告的低置信是「没跑」不是「存疑」，参与合议会浪费一轮评审——
占位判定沿 degradedReport/StubReport 的现有标记，实现时核实）
len(有效) < 2                          → false "single_source"
任一低置信（low）                      → true  "low_confidence"
置信度跨度 ≥ 2 级（如 high 与 low 并存）→ true  "confidence_split"
≥2 份可执行建议且 action 互斥           → true  "action_conflict"
其余（全 high/medium 无建议冲突）       → false "no_conflict_signal"
```

门禁语义（改 `flows.go` 的 `hasExec` 判据）：
- 记录聚合建议的**来源 slug**（`Aggregate` 返回 sourceSlug，现取第一个命中者）；
- 合议裁决 `reject` 该来源 → `hasExec=false`：只读收尾，最终报告结论注明「合议否决执行建议（理由）」，理由与补采项进 needs_followup；**用户显式 wantPlan 仍进 planAndApprove**（用户要方案是显式意图，但合议报告在 chain artifacts 里，heal-plan/change-control prompt 可见——heal-plan.md 增一行「若合议否决了上游结论，方案须含核实步骤或保守替代」）；
- `dispute` 该来源 → hasExec 不变，但最终置信度被钳制 ≤ medium；
- 合议环节自身失败/超时 → **跳过合议按现状聚合输出**（评审是增强不是依赖，fail-open 与巡检 analyzer_first 回落同哲学），事件留痕 `skipped=judge_error`。

## 5. 链路位置与数据流

```
faultChain（改造后）：
① 专项并行 fanout（现状不变，保留各子报告原_results）
② Aggregate（现状不变；新增返回 sourceSlug）
③ log-analysis（现状不变）
④ rootcause-analysis（现状触发条件不变；wantPlan/hasExec 时运行）
⑤ verdict-judge（新增，parent=diagID，Seq=7，readonly）
   输入 artifacts = 原始子专家报告数组 + log + rootcause（非聚合报告——
   逐份独立置信度与结论正是合议对象），经 clipForJudge 截断（每报告 evidence
   前 6 条、executed_steps 末 8 条、总数上限 conf max_artifacts=8，低置信与
   含执行建议者优先保留）
   ↓ 触发门 false → 本步整体不创建，链为现状逐字节
⑥ 最终报告组装：
   - 合议运行：final = 合议报告 + 合并 Evidence（diag+plan 透传）+ 合并 ExecutedSteps
     （Conclusion/Summary/Confidence 以合议为准 → 用户看到的是总结后的综合定论）
   - 合议跳过：final = 现状逻辑（聚合报告 / 方案为中心），零变化
```

### 5.1 其余链路接线（同一触发门、同一协议、同一 fail-open）

| 链路 | 插入点 | 合议 caller（Guard 边来源） | 输入 artifacts |
|---|---|---|---|
| fault_chain | §5 ⑤ | workflow/fault-diagnosis（yaml 加边） | 子专家原始报告 + log + rootcause |
| pack_chain | `runPackChain` Aggregate 之后、hasExec 判据之前 | 链顶 slug（装载期自动授权，§7） | 链内各步报告（降级占位已被门排除） |
| patrol | 两条路径（analyzer_first 有 findings / 全量回落）Aggregate 之后 | workflow/system-patrol（yaml 加边） | 涉事域解释报告 + ask-ops 采集报告 |
| healthcheck | Aggregate 之后 | workflow/healthcheck（新增 engine 定义，§1 第 9 条） | 同 patrol |

语义差异仅一处：patrol/healthcheck 无执行建议链路，reject 不产生门禁效果，只落在最终报告的裁决与置信度上（某域解释被否决 = 报告如实标注「该域结论证据不足」并进 needs_followup，不阻塞任何东西）。

## 6. 协议扩展（internal/engine/protocol）

```go
// VerdictItem 合议对单份报告的裁决（verdict-judge 专属可选字段）。
type VerdictItem struct {
    Agent  string `json:"agent"`
    Stance string `json:"stance"` // adopt|dispute|reject
    Reason string `json:"reason,omitempty"`
}
// Report 增：Verdicts []VerdictItem `json:"verdicts,omitempty"`
```

- 解码宽容（仿 ChartSpec）：stance 非法/agent 未知 → 丢弃该条返回 nil error，绝不影响整报解析；`confidenceAll`/`actionWhitelist` 同款白名单风格。
- `report_validate.go` 增校验：verdicts 中 stance 必须 ∈ 三值（畸形条目已在解码层丢弃，此处兜底拦截整报级伪造）；`report_render.go` 渲染「合议」区块（逐条 stance+reason）。
- 聚合器 `Aggregate` 签名变更：`Aggregate(parentSlug string, reports []protocol.Report) (protocol.Report, string)`——第二返回值为执行建议来源 slug（空=无建议）；调用方 3 处同步。

## 7. Agent 定义与 Prompt

`internal/agents/seed/_shared/verdict-judge.yaml`：

```yaml
slug: workflow/verdict-judge
name: 结论合议Agent
layer: flow
kind: llm
status: active
temperature: 0.1
max_iterations: 8          # 迭代上限即补采上限：约 4 轮只读复核 + 4 轮裁决输出
prompt_file: _shared/prompts/verdict-judge.md
prompt_includes:
- _shared/prompts/platform-matrix.md
tools:
- server: ask-ops
  allow:
  - get_performance_snapshot
  - get_logs
  - get_processes
  - get_system_inventory
dispatch_allow: []          # 合议不派发任何 agent——链的终点
pluggable: false
```

- **拓扑边**（`runAgentStep` 在 steps.go:91 强制 `Guard.Assert(caller, slug, depth)`，缺边即派发被拒）：
  - `fault-diagnosis.yaml` 与 `os-basics/system-patrol/agent.yaml` 的 `dispatch_allow` 静态增 `workflow/verdict-judge`；
  - 包链动态边：`packs.go` 装载期对全部 `ChainDef` 顶 slug 自动追加该边（沿 `autoGrantPrimary` 注册即授权先例，追加时打 warn 日志；边只是许可，是否调用仍由 conf.flows 门控，包作者无感）；
  - `workflow/healthcheck` 新定义自带全部所需边（§1 第 9 条）。
- **不进意图路由**：用户不应直达合议。若注册校验矩阵要求路由字段齐备，则加 `route_priority` 最低档 + 无 route_keywords（永不命中），实现时按 `registry.go`/`routing.go` 校验矩阵的最低要求办（§10 核实项 1）。`workflow/healthcheck` 同理（engine 层与 fault-diagnosis 同型，不配路由词）。
- prompt 要点（`_shared/prompts/verdict-judge.md`）：角色=评审者非诊断者（不重新诊断、不改写建议）；输入=专家报告数组+原始诉求；逐份三值裁决且必须引用证据说理；冲突按证据强度裁决、不可决则 low+补采；输出统一报告 JSON，verdicts 逐条给出；综合置信度规则复述（上调限一级且仅限诚实信号场景）；「宁可低置信绝不编造」同款纪律收尾。

## 8. 配置与观测

```yaml
# etc/config-*.yaml
verdict_judge:
  enabled: true                       # 总开关；false 时所有链路为现状逐字节（回归基准）
  flows: [fault_chain, pack_chain, patrol, healthcheck]  # 四链全开（2026-09-15 拍板）；裁剪 flows 可按流回退
  max_artifacts: 8       # 合议输入报告数上限
```

`internal/conf/config.go` 增 `VerdictJudge{Enabled bool; Flows []string; MaxArtifacts int}`，缺省即上述值（`config_test.go` 补缺省断言）。

事件：`eventbus.go` 增 `EventVerdictJudged = "verdict_judged"`，payload `{stances:[{agent,stance}], confidence, source_slug, skipped?}`（skipped=judge_error/gate_off 等留痕）；随现有 `pub` 脱敏。

指标（`internal/metrics/metrics.go`）：`verdict_judge_total{flow,result}`（run/skip）、`verdict_stance_total{stance}`、`verdict_confidence_delta`（合议置信度 − 取最低基线，值域 {-1,0,1}，观测校准行为漂移）。

前端：①时间线 `verdict_judged` 事件卡（逐 agent 徽章：采信绿/存疑黄/否决红，失败灰）；②报告卡合议区块（复用 Verdicts 渲染）；③最终置信度旁标注「合议校准」角标。均走现有事件卡/报告卡机制，无新页面。

## 9. 测试与验收

**单测**：
- `needJudge` 真值表全组合（含 disabled/config off 短路）；
- 置信度校准钳制：超限上调→钳回+注记；诚实信号上调一级→放行；多数派 high 逼宫低值→拒绝上调；
- `Aggregate` sourceSlug 返回与「第一个建议」语义回归；
- reject 阻塞 hasExec：mock 合议 reject → 会话只读收尾、无 approval_requested 事件；dispute → 置信度钳 medium；
- 合议失败 fail-open：LLM 报错 → 现状聚合输出 + skipped 留痕。

**e2e**（`scripts/e2e-acceptance.sh`，编号接当前末尾（实现时确认，预计 A49 起），`BQ_E2E_PORT=8933`，置于轮询段之前）：
- 合议触发：mock 冲突脚本（两专家 confidence 分歧）→ `verdict_judged` 事件在案、最终报告 Conclusion=合议总结、置信度=校准值；
- 合议跳过回归：单源 ask-ops 直派 + 全 high 巡检零 findings → 无合议环节，输出与现状逐字节一致；
- reject 门禁：合议否决执行建议 → 无审批单产生，needs_followup 含否决理由；
- 包链：触发路径由单测覆盖（包链步骤指令来自包 yaml，无法携带 mock 分歧标记，e2e 无内置声明链夹具）；e2e 断言自动授权边无副作用——存量包链会话事件序列与现状逐字节一致；
- reject 门禁语义由单测承载（e2e 观测门禁需专家 mock 携带执行建议，会使主服全部故障链进入审批等待）；e2e A60 以 `BQ_MOCK_VERDICT` 钉值验证 reject 裁决管道与留痕；
- patrol findings 冲突：两域解释置信度分离 → 合议运行；零 findings 零 LLM 路径不受影响；
- healthcheck findings 回归（§1 第 9 条修复验证）：解释子步报告非 degraded（真实解释而非占位），合议按门触发；
- 配置关闭：`verdict_judge.enabled=false` → 故障链行为与现状逐字节一致（含事件序列）。

**mock 支撑**：`internal/llm/mock.go` 增合议分支（按 prompt 特征返回固定 verdicts 报告），冲突场景需两专家 mock 报告置信度可分离——实现时核实 mock 按轮次/按 agent 的分派机制是否够用，不够则加最小钩子（§10 核实项 3）。

## 10. 实现期核实项与待拍板

**核实项**：
1. 合议 agent 不进意图路由的注册姿势：`registry.go` 校验矩阵是否允许无 route_priority/keywords 的 active agent；不行则最低档+空词表。
2. `Aggregate` 签名变更的 5 处调用方（faultChain、patrolFlow 两条路径、healthcheckFlow、runPackChain）同步与既有聚合单测适配。
3. mock LLM 按 agent/轮次分派合议固定报告的机制（mock.go 现按 prompt 特征分支）；冲突场景需两专家 mock 报告置信度可分离。
4. e2e 编号占用与「置末尾轮询段之前」惯例复核（A38+ 惯例，input-standardization 已用至 A48）。
5. `workflow/healthcheck` 新定义与注册校验矩阵的兼容性（engine 层不配路由词，与 fault-diagnosis 同型）；存量 findings 路径子步被 Guard 静默降级的影响面（历史会话回放/报告中该域报告均为占位文案，无需迁移）。
6. `autoGrantVerdictJudge` 在 `LoadExperts` 的插入位置（chains 装载完成后、closureLock 之前）与 pack-lint/golden 测试的拓扑快照更新。

**待拍板**（默认按本文推荐实施；接入范围已拍板，见头部记录）：
1. dispute 是否阻塞自动进方案：推荐不阻塞（仅钳 medium+留痕）；更保守可 dispute 也阻塞。
2. 合议是否允许只读补采：推荐允许（max_iterations=8 兜底、补采预算由 prompt 约束）；零工具纯盲评更便宜但裁决力弱，且需另删 tools 段。
3. healthcheck 定义修复的发布口径：随本设计一并提交（推荐——findings 解释路径反正要靠它才能跑通）还是拆独立批次先行。
