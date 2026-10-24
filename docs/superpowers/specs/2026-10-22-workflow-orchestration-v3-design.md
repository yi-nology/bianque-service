# 工作流编排 v3（对标 Dify 的图编排内核）设计

- 日期：2026-10-22
- 状态：**设计稿**（实施范围待拍板，见 §9）
- 前置：`docs/superpowers/specs/2026-09-18-chain-v2-workflow-design.md`（诊断链 v2）、
  `docs/PRODUCT_EVOLUTION_20261020.md`（台账 §8.x）
- 用户令：「好好地重新做一下工作流编排这块 请你学习参考dify」

---

## 1. 一句话结论

现有编排**是一棵伪装成图的树**：数据模型是嵌套 `steps`、画布是树布局成 DAG 的样子、
数据流只有 4 个固定占位、错误处理只有一种全局语义。Dify 的编排内核是**真正的图**：
节点 + 边 + 变量池 + 节点级错误策略。本轮把这四件结构事实补齐，**不扩节点类型**。

---

## 2. 现状诊断（结构性问题，带锚点）

| # | 问题 | 事实 | 后果 |
|---|---|---|---|
| D1 | **模型是树不是图** | `internal/agents/packs_types.go:60` `ChainStep` 里 `Then/Else []ChainStep`、`Branches []ChainBranch` 递归嵌套 | 「多上游汇入一个节点」无法表达；画布叫 `ChainDagEditor` 但数据是树（`web/src/utils/chainGraph/layout.ts` 把树排成图形状） |
| D2 | **数据流只有 4 个固定占位** | `internal/engine/scheduler/flow/chain_eval.go:98` `chainRender` 硬编码 `{{input}}/{{host}}/{{summary}}/{{followups}}`，且后两个都指向「最近一份报告」 | 下游步骤**无法引用指定上游步骤的产出**；`{{summary}}` 语义随执行顺序漂移（并行时是木桶最低者，见 `chain_nodes.go:335`） |
| D3 | **条件判定域硬编码 3 个** | `internal/engine/scheduler/flow/chain_eval.go:20` `evalChainWhen` 只认 `confidence`/`has_exec_advice`/`keyword` | 想按「某工具的输出」「某专家的结论」分支，必须改 Go 代码 |
| D4 | **错误策略只有一种** | `chain_nodes.go` 各节点失败一律降级占位继续（`runToolNode` 的 `fail()`、`runAgentNode` 的 degraded）；作者**无法表达**「这步失败就终止」或「失败走另一条路」 | 运维诊断最需要的能力——「采集失败与判定失败语义不同」——写不出来 |
| D5 | **无节点级重试/超时** | 全仓链执行面无 retry 概念（`llm/retry_model.go` 只覆盖裸 LLM 调用） | 瞬态失败直接降级，链级没有重试语义 |
| D6 | **无图级校验** | `internal/agents/chain_v2.go:54` `ValidateChainSteps` 只做单节点 + 扁平数 ≤ 12 | 无环检测、无可达性、无悬空边、无孤岛节点 |
| D7 | **路径寻址不稳定** | 事件与续跑按 path 寻址（`chain_nodes.go:47` `path := prefix + fmt.Sprintf("%d", i)`，如 `2/then/0`） | 中间插一个节点，后面所有 path 全变 ⇒ 断点续跑锚点（`internal/repo/repo_chain_resume.go`）与画布高亮全部漂 |
| D8 | **并行只能是容器内** | `parallel` 节点内 `branches[].steps`（`chain_nodes.go:281` `runParallelNode`） | 「A 和 B 并行，都完成后汇到 C」要用容器嵌套表达，且分支内**只能用 agent/tool**（`chain_v2.go:120`）——收敛到多分支汇聚写不出来 |

**已存在但被低估的两条**：
- 画布早就有了（`web/src/components/chains/ChainDagEditor.tsx` 29KB，双 Tab 画布+YAML 同步），
  但 2026-10-02 对标结论 `docs/OPEN_SOURCE_GAP_20261002.md:127` 仍写「**不必做**：可视化画布低代码」——
  **结论已与事实漂移**（画布在仓，spec §9「不做画布」也早已漂移）；
- 台账 `§8.5` 明确「链编排**不是** `oekit/workflow` 那一层」——本轮仍守这条边界：**不引外部编排引擎**，
  自己实现图内核。

---

## 3. Dify 对标：取什么、不取什么

Dify 工作流内核（`api/core/workflow/`，分层 `graph_engine → graph_events → graph → nodes → node_events → entities`）
的可借结构事实：

| Dify 事实 | 本轮是否取 | 取法 |
|---|---|---|
| **DAG：nodes[] + edges[]**，序列化为 `{nodes, edges, viewport}` | ✅ 取 | DSL v3 图模型 |
| **VariablePool 命名空间寻址**：`pool.add(["node1","output"], v)` / `pool.get([...])` | ✅ 取 | 变量池按 `node_id` 隔离 |
| **节点级 error_strategy**：fail-branch / default-value / continue-on-error / terminate | ✅ 取 | 四种全取 |
| **节点级 retry**（指数退避） | ✅ 取 | 受现有瞬态判定纪律约束（走 error 链，不做文本匹配） |
| **ExecutionLimitsLayer(max_nodes)** 执行预算 | ✅ 取 | 引擎级预算闸 |
| **图校验**：环检测（Loop 容器内除外）、可达性 | ✅ 取 | 保存期与装载期同一条法律 |
| **事件族**：NodeRunStarted/Succeeded/Failed、GraphRunStarted/Completed | ✅ 取 | 扩充 `chain_node` 契约 + 新增图级事件 |
| **容器节点**（Iteration / Loop，`isInIteration`/`iteration_id`） | ❌ 不取 | 任意循环与本仓治理闭环冲突（见 §6） |
| **25 类节点**（Code / HTTP / QuestionClassifier / KnowledgeRetrieval / Template …） | ❌ 不取 | 见 §6「不扩节点类型」 |
| **ReactFlow 画布栈** | ❌ 不取 | 本仓已有 `chainGraph/layout.ts` 自研布局，不引第三方 |
| **Queue-based 分布式执行**（Redis command channel） | ❌ 不取 | 本仓单进程调度器，外部中断面已有停机/恢复通道 |

---

## 4. 目标架构

```
        控制台（画布 = 真图编辑）              引擎（图执行器）            观测
 ┌─────────────────────────────┐   ┌──────────────────────────┐   ┌──────────────┐
 │ nodes[] / edges[] 画布编辑   │   │ 1. 编译：树/图 → 执行图   │   │ chain_node   │
 │  变量选择器（上��输出可选）  │──▶│ 2. 拓扑分层 + 汇聚/发散    │──▶│ chain_graph_* │
 │  节点属性（on_error/retry）  │   │ 3. 变量池（node_id 命名）  │   │ 环节行/指标  │
 └─────────────────────────────┘   │ 4. 节点级错误策略         │   └──────────────┘
                                   │ 5. 预算闸（节点数/深度）   │
                                   └──────────────────────────┘
```

---

## 5. 详细设计

### 5.1 DSL v3（数据模型：树 → 图）

```yaml
slug: workflow/custom/disk-triage
name: 磁盘告警分诊
description: 告警进来自动分诊，低置信才人工介入
version: 3                 # 图模型版本号；缺省=2（旧树，读取期迁移）
nodes:
  - id: n1                 # 稳定 id：画布节点 id、事件、续跑锚点同一口径
    type: agent
    title: 采集磁盘 IO
    agent: specialists/io-analysis
    instruction: "针对 {{sys.input}} 做磁盘 IO 分析"
  - id: n2
    type: tool
    title: 读性能快照
    tool: ask-ops.get_performance_snapshot
    args: {host: "{{sys.host}}"}
  - id: n3
    type: condition
    title: 置信度闸
    cases:
      - id: low_conf
        when: {field: "n1.output.confidence", op: eq, value: low}
      - id: default                                  # 兜底 case，必须存在
  - id: n4
    type: approval
    title: 人工确认
    prompt: "上段结论见时间线，是否继续深度诊断？"
    on_error: terminate
  - id: n5
    type: notify
    title: 完成通知
    message: "磁盘分诊完成：{{n1.output.summary}}"
edges:
  - {from: n1, to: n2}          # n1 是入口（入口规则见下：允许多个 = 并行起跑）
  - {from: n1, to: n3}          # n1 的两条出边 = 并行发散
  - {from: n3, port: low_conf, to: n4}
  - {from: n3, port: default,  to: n5}
  - {from: n2, to: n4}          # n4 的两条入边 = 汇聚等待
  - {from: n4, to: n5}
```

> ⚠️ **入口可以多个**（2026-10-24 批次四百三十一改判，用户拍板方案 B）——
> 多个无入边节点 = **并行起跑**，这正是 v2「链首 parallel」的图模型表达
> （⇒ 迁移器迁得动 ⇒ 沉淀通道对多专家会话恢复可用，见 §5.9 与台账 §8.76）。
>
> **牙口怎么保住的**：唯一性换成「**每个节点都必须从某个入口可达**」——
> 孤立节点/不可达分支照样报 ⇒「图不连通」仍有唯一且有牙齿的表达
> （**不被任何入口覆盖即报**）。
>
> ⚠️ 早先的「入口必须唯一」曾以「多根时『不可达』『孤立节点』两条校验恒不触发」
> 为由——那是因为可达性当时只从**唯一**入口出发；现在可达性从**全部**入口出发
> ⇒ 多根不再误伤，另一根的分支照常可达，而真正孤立的节点仍被报。

**模型要点**：

1. **节点 id 稳定**：`n1` 这类 id 不随插删漂移 ⇒ 修 D7（路径寻址漂移）。断点续跑锚点
   从「path+ref」升级为「node_id+ref」。
2. **边 = 控制流**：
   - 普通节点出边 `port` 缺省 = `out`；**多条出边 ⇒ 并行发散**（D8：并发不再需要容器）。
   - `condition` 节点的出边 `port` 必须命中某个 `case.id`；必须有 `default` case。
   - 节点**多条入边 ⇒ 汇聚**（等全部上游完成）。
   - ⭐ **多条入边的「全部上游」只含被激活的那些**：未命中的 case 的出边永不激活
     ⇒ **不同 case 不得汇入同一节点**（否则该节点永远等不齐 = 静默截断，
     见 §5.2 规则表与批次四百三十一）。
3. **`parallel` 节点与 `condition.then/else` 内嵌结构在新模型中退役**（v2 树模型读取期自动迁移，见 §5.9）。
4. **节点类型集合不变**：`agent|tool|condition|approval|notify|execute`（`parallel` 退役）。
5. **`version` 字段是模型版本闸**：`version: 3` 走图内核；缺省走 v2 树内核（读取期双轨，
   迁移后写回 v3）。**DB 表结构零变更**——`bq_chain_template.spec` 存 YAML 文本（`internal/model/chain.go:8`）。

### 5.2 图级校验（装载期与保存期同一条法律）

新增 `ValidateGraph`（与 `ValidateChainSteps` 并列，装载/保存两个调用点共用）：

| 规则 | 级别 |
|---|---|
| 节点 id 唯一且非空；id 字符集 `[a-zA-Z0-9_-]{1,64}` | error |
| 边的 `from`/`to` 必须指向存在的节点（悬空边） | error |
| 无环（Kahn 拓扑；本轮不支持回边 ⇒ 严格无环） | error |
| **至少一个入口节点**（无入边的节点 ≥ 1 个；**允许多个** = 并行起跑，批次四百三十一） | error |
| **每个节点都必须从某个入口可达**（不被任何入口覆盖即报＝「图不连通」的有牙齿表达） | error |
| `condition` 节点：cases 非空、必有 `default` case、每个 case id 至少一条出边 | error |
| ⭐ **不同 case 的出边不得汇入同一节点**（批次四百三十一）：AND 汇聚等**全部**入边激活，而未命中的 case 的出边永不激活 ⇒ 汇入同一下游 = 永远等不齐（静默截断） | error |
| 变量引用：`{{nX...}}` 的 `nX` 必须是图内节点，且是**引用者的上游**（并行分支互引拒） | error |
| 变量引用解析：`{{nX.output...}}` 里的 `nX` 必须是**图内已存在的节点**且在引用者上游 | error |
| 节点总数 ≤ 上限（现 12，图模型下建议 20，见 §9 待拍板项） | error |

### 5.3 变量池与模板寻址（D2/D3 的解法）

```go
// internal/engine/scheduler/flow/varpool.go（新增）
type VarPool struct { mu sync.RWMutex; m map[string]map[string]any } // node_id → key → value
func (p *VarPool) Set(nodeID, key string, v any)
func (p *VarPool) Get(nodeID, key string) (any, bool)
```

- **命名空间 = node_id**（Dify 同构）：节点执行完把产出写入自己名下。
- **产出键位**：
  - `agent` 节点 → `output`（报告）、`output.confidence` / `output.summary` /
    `output.conclusion` / `output.evidence` / `output.has_exec_advice`；
  - `tool` 节点 → `output`（工具原文）、`output.snippet`、`output.artifact_id`；
  - `condition` 节点 → `output.case`（命中的 case id）。
- **系统变量**：`sys.input` / `sys.host` / `sys.session_id` / `sys.chain` / `sys.now`。
- **模板语法**：`{{n1.output.confidence}}`（点路径，最多 3 段）；解析失败 ⇒ 该占位符渲染为空串
  并在节点事件里带 `unresolved_vars`（**不静默**——静默空串是「模板写错但看起来正常」的经典形态）。
- **兼容面**：`{{input}}` / `{{host}}` / `{{summary}}` / `{{followups}}` **保留**
  （映射到 `sys.input` / `sys.host` / 最近报告）⇒ 存量包链与自定义模板零改动可跑。
- **判定面升级**：`when.field` 从固定 3 域扩为**任意变量路径**（`n1.output.confidence`）
  + 保留原 3 域短名（`confidence` / `has_exec_advice` / `keyword`）作为 sugar。

### 5.4 节点级错误策略（D4 的解法）

```yaml
    on_error: terminate | continue-on-error | default-value | fail-branch
    default_value: "…"        # on_error=default-value 时写入变量池的值
```

| 策略 | 行为 |
|---|---|
| `continue-on-error` | 降级占位继续（**= 现有语义**） |
| `terminate` | 终止整条链，后续节点全 skipped |
| `default-value` | 用 `default_value` 写进变量池继续（下游拿到确定值，不是空） |
| `fail-branch` | 走 `port: fail` 的出边；无该边 ⇒ 退化为 `terminate` |

**缺省按节点类型给**（与现状语义对齐，存量模板行为不变）：

| 节点类型 | 缺省 on_error | 理由 |
|---|---|---|
| agent / tool / notify | `continue-on-error` | 现状语义（降级不阻塞） |
| condition | `terminate` | 判定失败没有「降级继续」的业务语义 |
| approval | `terminate` | 闸门等待失败/超时 = deny by default |
| execute | `terminate` | 写操作失败不得默认继续 |

### 5.5 节点级重试与超时（D5 的解法）

```yaml
    retry: {max_attempts: 2, backoff_ms: 500}
    timeout_sec: 120
```

- **瞬态判定必须走 error 链**（`errors.As` + `errors.Is` 哨兵），**禁文本匹配**——
  沿用 `internal/llm/retry_model.go` 与 `internal/engine/scheduler/dispatch.go` 已收紧的纪律
  （裸数字 `429`/`413` 一律当真，不叠加上下文词要求）。
- 默认 `max_attempts: 1`（= 不重试，存量行为不变）。

### 5.6 图执行器

```
编译：nodes+edges → 执行图（邻接表 + 反向依赖计数）
执行：Kahn 分层
  每层内并发（同一层的节点彼此无依赖）
  节点完成 ⇒ 沿出边传播；目标节点入边全部完成 ⇒ 进入下一层
终止：任一节点 on_error=terminate ⇒ 全图终止，余下节点逐个 skipped 留痕
预算：max_nodes（conf，缺省 64）、max_depth（conf，缺省 16）——超限 ⇒ 终止并留痕
```

- **跳过语义**：条件未命中的分支节点必须落 `skipped` 环节行（现状 `markBranchSkipped`
  已做，图模型下改为「从可达集合里排除的节点」统一处理）。
- **续跑**：锚点从 `path+ref` 改为 `node_id+ref`（`bq_chain_resume` 表加一列 `node_id`，
  老行 path 兼容读取——**只加列不改语义**）。

### 5.7 事件契约

| 事件 | 载荷 | 说明 |
|---|---|---|
| `chain_node`（扩） | `{chain, node_id, node_type, status, title?}` | `path` 字段保留（v2 兼容），v3 以 `node_id` 为准 |
| `chain_graph_started`（新） | `{chain, node_count, edge_count}` | 对标 Dify `GraphRunStartedEvent` |
| `chain_graph_completed`（新） | `{chain, status, executed, skipped, duration_ms}` | 对标 Dify `GraphRunCompletedEvent` |
| `chain_node_var_unresolved`（新） | `{chain, node_id, var}` | 模板引用未解析变量（不静默） |

### 5.8 存储与 API

- **DB 零变更**（`bq_chain_template.spec` 存 YAML 文本；`bq_chain_resume` 加一列 `node_id`）。
- **IDL 零变更**：`ChainTemplateView.spec_yaml` 已是全量 YAML 文本，透传即可。
- `internal/service/chain/chain_svc.go:501` `ValidateSpec` 增调 `ValidateGraph`（图模型分支）。
- `internal/service/chain/chain_svc.go:575` `ParseChainSpec` 按 `version` 分派 v2/v3 解析。
- 新增端点：`POST /api/v1/chains/migrate`（v2 树 → v3 图预览，返回迁移后 YAML，不落库）。

### 5.9 存量迁移（一次性工具，幂等）

```bash
go run ./cmd/tool chainmigrate --apply     # 读 bq_chain_template 的 v2 spec，写回 v3
```

映射规则（v2 树 → v3 图）：
- 顺序节点 `steps[0..n]` ⇒ `n1..nk`，边 `n_i → n_{i+1}`。
- `condition` 节点 ⇒ 一个 condition 节点 + `cases:[{id: "then", when: 原when}, {id:"default"}]`；
  原 `then` 子树接到 `port: then`，原 `else` 子树接到 `port: default`（**else 原本是「未命中」**，
  迁成 default case 语义一致）。
- `parallel` 节点 ⇒ **拆成并行的多条出边**：parallel 节点本身不落节点，其各分支首节点
  由前驱节点多出边指向（发散），各分支末节点多出边指向后继（汇聚）。
  - ⭐ **链首 parallel（无前驱）** ⇒ 各分支首节点**各自成为入口**（多入口图 = 并行起跑，
    批次四百三十一）。此前此处是 spec 空洞（规则假设 parallel **有前驱**）⇒ 迁移器
    报「入口必须唯一」⇒ **链首并行的 v2 链/包链一律迁不动** ⇒ 沉淀通道对任何多专家
    会话不可用（台账 §8.69）。
- 节点 id 由路径派生（`n1`、`n2/then/0` → `n2_then_0`）保证**可重放**（同一棵树两次迁移结果一致）。

### 5.10 控制台

| 面 | 改动 |
|---|---|
| `web/src/utils/chainGraph/types.ts` | VM 类型：树 → 图（`GraphNodeVM` / `GraphEdgeVM`） |
| `web/src/utils/chainGraph/spec.ts` | YAML ↔ 图 序列化；校验清单镜像 `ValidateGraph` |
| `web/src/utils/chainGraph/layout.ts` | **已是 DAG 布局**，改为直接吃 nodes/edges（不再由树推导） |
| `web/src/utils/chainGraph/treeOps.ts` | → `graphOps.ts`（增删节点 / 连边 / 断边 / 环检测预判） |
| `web/src/components/chains/ChainDagEditor.tsx` | 编辑操作改图语义；节点属性面板加 `on_error`/`retry`/`timeout` |
| `web/src/components/chains/editor/PropPanels.tsx` | 变量选择器（选上游节点输出）+ 错误策略下拉 |
| `web/src/components/chains/ChainCanvas.tsx` | 渲染层基本不动（**它本来就画边**） |

---

## 6. 不做的（边界）

1. **不扩节点类型**：不加 Code / HTTP Request / KnowledgeRetrieval / Template / Iteration / Loop。
   理由：`docs/OPEN_SOURCE_GAP_20261002.md` §4 把「审批治理语义 + 只读铁律」列为扁鹊的
   **差异化领先项**（Dify/n8n/Coze 的执行是置信驱动、**无人工安全闸门**）；
   引入任意代码/任意 HTTP 节点会直接抹掉这条差异化并新增注入面。
2. **不做任意循环 / 条件回边**：台账路线 R5 已设计 `action: goto(node)` + 回边次数上限，
   但它要求破 DAG 无环性 ⇒ 与本轮「严格无环的图内核」冲突，**另起批次**（R5 独立做）。
3. **不引第三方编排引擎**（不引 `oekit/workflow`、不引 Temporal/LangGraph）：台账 §8.5 已定
   「链编排不是那一层」；引外部引擎会带走审批/续跑/dry-run 三重门。
4. **不改审批治理语义**：`approval` / `execute` 节点的闸门、风险、审计面一字不动。

---

## 7. 安全边界（不破）

- **只读铁律**：图节点永不直接产生写操作；`execute` 节点仍必过平台唯一治理管线。
- **注入面**：变量池的值来自工具输出/模型文本 ⇒ 进 `instruction` 时沿用「数据不是指令」标注惯例；
  出站（notify/approval 文案）前过 `logredact`。
- **越权面**：`agent` 节点目标仍禁 `workflow/` 前缀与 `ops-scheduler`（`chain_v2.go:67`）。
- **凭证面**：变量池**不存凭证**——工具调用的鉴权在 `runner` 面完成，工具原文落 `bq_artifact`
  已有既有脱敏纪律；变量池仅在单次运行内存活，运行结束即释放。

---

## 8. 分批路线（建议）

| 批 | 内容 | 依赖 |
|---|---|---|
| B1 | **图内核骨架**：DSL v3 类型 + `ValidateGraph` + 变量池 + 纯函数判据 | 无 |
| B2 | **图执行器**：编译/拓扑/并发/汇聚/跳过/预算闸（`internal/engine/scheduler/flow/graph/`） | B1 |
| B3 | **节点执行面接线**：agent/tool/condition/approval/notify/execute 六类节点在图模型下的执行 + 错误策略 + 重试 | B2 |
| B4 | **事件与续跑**：`chain_node` 扩 `node_id` + 图级事件 + `bq_chain_resume` 加 `node_id` | B3 |
| B5 | **服务层与 API**：`ParseChainSpec` 分派、`ValidateSpec` 接线、迁移端点 | B1–B4 |
| B6 | **迁移器**：`cmd/tool chainmigrate` + v2→v3 映射 + 幂等 | B5 |
| B7 | **控制台图编辑**：`chainGraph` 图模型 + `graphOps` + 画布/属性面板/变量选择器 | B1（模型一致即可并行） |
| B8 | **收尾**：删 v2 树执行路径、台账、CHANGELOG、存量模板实迁 | B5–B7 |

---

## 9. 待拍板（实施前需确认）

1. **本轮切面**：只做 B1–B4（后端内核），还是含 B7（控制台画布）？
2. **存量模板**：写一次性迁移器迁完即删 v2 路径（**减少历史债务**，但存量模板会经历一次转换），
   还是长期双轨保留？
3. **节点预算上限**：图模型下从 12 提到 20？（图模型节点更碎，12 可能偏紧）

---

## 10. 测试计划

- **纯函数判据**（B1）：`ValidateGraph` 逐条规则（环/悬空边/孤岛/不可达/缺 default case/
  变量引用未解析）；变量池 Set/Get/命名空间隔离；模板点路径解析 + 未解析留痕。
- **图执行器判据**（B2）：拓扑分层顺序、发散并发、汇聚等待、未命中分支 skip 留痕、
  terminate 终止后余下节点全 skipped、预算超限终止。
- **节点面判据**（B3）：四种 `on_error` 各一路；`fail-branch` 走对边；
  `default-value` 写入变量池且下游取到；重试只对瞬态（走 error 链）生效。
- **变异验证**（纪律）：每个判据回退实现后必须变红——「变异没打到点上」的三种形态
  （假红/假绿/skip 冒充红）本轮继续按 `internal/tooling/` 的既有纪律处理。
- **e2e**：新增「图工作流」段（v3 模板建图 → 运行 → 事件含 node_id → 变量引用生效
  → 失败分支策略生效 → 迁移器幂等）。
