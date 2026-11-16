# KylinInsight AI 插件（扁鹊）设计

> 状态：设计稿（待评审）
> 日期：2026-11-16
> 范围：bianque 平台通用插件能力 + bianque-hub `kylin-insight` 包 + `apps/insights-mcp` 聚合改造
> 决策记录：能力范围=13 查询诊断 + 18 AI 工具合并；知识库=包内携带 + 平台扩展（两层内容、全局可见、来源标注）；渲染=包内 `render/charts.yaml` 确定性图表映射；交互=复用扁鹊会话；交付=hub 包 + 平台扩展；MCP=全部并入 insights-mcp；专家=主专家 + 子专家；写工具=走审批。

## 0. 一句话

把 KylinInsight 的 18 个 AI 工具与 13 个查询诊断工具合并成一个 MCP server，通过 bianque-hub 的 `kylin-insight` 包交付：包内自带主/子专家、技能、两层知识库、确定性图表映射与写操作变更块；扁鹊平台只新增**通用**插件能力（pack knowledge / render rules / mcp_tool changes），不出现 Kylin 专用代码。

## 1. 现状与问题

### 1.1 扁鹊侧

- `experts/kylin-insight/` 是**本地运行时包**（`.gitignore` 忽略、不在 `internal/agents/seed/`、不在 bianque-hub、无 `provenance.json`），不可作为交付物。
- 该包只有 13 个只读查询/诊断工具 + 2 个技能 + 1 个专家；`mcp/kylin-insight.yaml` 默认 `enabled: false`。
- 扁鹊包契约（`docs/PACK_GUIDE.md`）没有 `knowledge/` 与 `render/` 资产；知识库是全局 `knowledge.dir` + RAG（local TF-IDF / Milvus），包不能携带知识文档。
- 报告渲染在平台侧：`Report.Charts`（`ChartSpec`：pie/line/bar/topo/timeline）+ Markdown；包只能通过技能/prompt 约定输出。
- 运行时审计门对 LLM 自主调用的变更类工具一律 deny；变更执行唯一通道是「方案 → 审批 → `run_approved_command`」，`changes/*.yaml` 目前只支持命令模板。

### 1.2 KylinInsight 侧

- `apps/insights-mcp` 是 18 个 AI 工具的 MCP 适配层（异常扫描、一句话大盘、NL 查询、分层结论、知识库检索、巡检、抓包等），知识库在 `insights-ai-server` 的 SQLite，不在 MCP 包内。
- 13 个查询诊断工具由现有 KylinInsight MCP Gateway 提供，HTTP + Bearer，与 AI MCP 是两个独立 server。
- AI 工具输出已包含图表数据：`AgentChart { title, subtitle, metricKey, unit, kind: bar|line, series[{name, points[[ms, value]]}], threshold }`；Gateway 工具输出含 `series[{labels, points[{t,v}]}]`、`anomalies[]` 等结构化字段。
- 写工具：`insights_kb_add_case`、`insights_pcap_start`、`insights_update_brief`。

## 2. 目标与非目标

### 2.1 目标

1. 一个可安装的扁鹊插件，覆盖 KylinInsight 的查询诊断与 AI 分析两类能力。
2. 调用、渲染、知识库都在插件内容面内：包声明工具、图表映射规则、知识文档；平台只消费通用契约。
3. 写操作可控：LLM 不能直接调用写工具，只能给出参数；平台审批后代执行并审计。
4. 内容单源：包内容只在上游 `bianque-hub` 维护，主仓不复制。
5. 可独立验证：包 validator、平台单测、e2e 假 MCP 都能在不依赖真实 KylinInsight 的情况下跑通。

### 2.2 非目标

- 不做独立 AI 工作台/看板页面（复用现有会话、时间线、报告卡）。
- 不做报告 Markdown 模板引擎（只做确定性图表映射）。
- 不做包内知识按团队/租户隔离（全局可见 + 来源标注）。
- 不重新实现 13 个 Gateway 工具（insights-mcp 只做聚合转发）。
- 不改变 KylinInsight 前端与 `insights-ai-server` 的现有业务接口。

## 3. 关键决策

| 决策点 | 结论 |
| --- | --- |
| 能力范围 | 13 查询诊断 + 18 AI 工具合并为一个插件 |
| 工具拓扑 | 全部并入 `insights-mcp`；13 工具由它反向聚合现有 Gateway |
| 专家结构 | 主专家 `kylin-insight-analyst` + 子专家 `kylin-insight-query` / `kylin-insight-ai` |
| 交互入口 | 复用扁鹊会话与报告渲染，不新增前端页面 |
| 知识库 | 包内 `knowledge/` 携带；安装时物化到全局 KB；全局可见 + `pack` 来源标注 |
| 知识内容 | 两层：上游 builtin KB 子集 + 扁鹊专用工具/报告知识 |
| 渲染 | 包内 `render/charts.yaml` 确定性映射到 `ChartSpec`；LLM 不参与图表结构 |
| 写工具 | 不授予 LLM；通过 `changes kind=mcp_tool` 走审批，平台代执行 |
| 交付 | 内容在 bianque-hub；平台只加通用能力；不做 seed 内置 |

## 4. 总体架构

```
┌─────────────────────────────────────────────────────────────┐
│ bianque-hub   packs/kylin-insight/  （内容单源）             │
│  pack.yaml / 主专家+子专家 / skills / mcp 声明(31 工具)      │
│  knowledge/（上游子集 + 扁鹊专用）  render/charts.yaml       │
│  changes/（3 个写工具变更块）                                 │
└──────────────────────────┬──────────────────────────────────┘
                           │ markettool install / upgrade
┌──────────────────────────▼──────────────────────────────────┐
│ bianque 平台（通用能力，不出现 kylin 字样）                   │
│  1. 包加载器：解析 knowledge/ render/ write_tools 声明        │
│  2. 插件生命周期：安装/升级/启停/卸载 → 知识物化 + 索引同步    │
│  3. 渲染引擎：render/charts.yaml → Report.ChartSpec（确定性） │
│  4. 变更执行器：changes kind=mcp_tool → 审批 → 平台代执行      │
│  5. 治理：工具授权白名单、写工具不授予 LLM、审计/一次性凭据     │
└──────────────────────────┬──────────────────────────────────┘
                           │ MCP (Streamable HTTP, Bearer)
┌──────────────────────────▼──────────────────────────────────┐
│ insights-mcp（单 MCP server，31 工具）                       │
│  18 个 AI 工具（insights_*）                                 │
│  + 13 个查询诊断工具（聚合 KylinInsight Gateway）             │
│  按需拉取 Gateway tools/list，原样转发 + 保留 JSON Schema     │
└─────────────────────────────────────────────────────────────┘
```

边界：

- **内容只在 hub**：专家、技能、知识、图表规则、变更块全部在 `packs/kylin-insight/`。
- **平台只认通用契约**：`knowledge/`、`render/charts.yaml`、`changes kind=mcp_tool`、`write_tools` 都是通用能力，第二个 AI 包可复用。
- **写工具永不授予 LLM**：子专家只拿只读工具；写操作只通过变更块声明。
- **insights-mcp 只做协议适配**：不复制 Gateway 业务逻辑，不改变 13 工具语义。
- **交互复用扁鹊会话**：报告走现有时间线、报告卡、图表组件、审批卡。

## 5. bianque-hub 包契约

### 5.1 目录布局

```
packs/kylin-insight/
  pack.yaml
  README.md
  CHANGELOG.md
  disambiguation.yaml
  mcp/kylin-insight.yaml
  kylin-insight-analyst/          # 主专家（路由 + 汇总）
    agent.yaml
    prompt.md
  kylin-insight-query/            # 子专家（13 查询诊断工具）
    agent.yaml
    prompt.md
  kylin-insight-ai/               # 子专家（15 只读 AI 工具）
    agent.yaml
    prompt.md
  skills/
    kylin-insight-routing/SKILL.md
    kylin-insight-query/SKILL.md
    kylin-insight-ai/SKILL.md
    kylin-insight-report/SKILL.md
  knowledge/
    manifest.yaml
    upstream/*.md                 # 由 KylinInsight builtin KB 导出的子集
    bianque/*.md                  # 扁鹊专用工具/报告/证据知识
  render/
    charts.yaml                   # 确定性图表映射规则
  changes/
    insights-pcap-start.yaml
    insights-kb-add-case.yaml
    insights-update-brief.yaml
```

`knowledge/` 与 `render/` 是新增保留目录：加载器不得把它们当专家目录。

### 5.2 pack.yaml

```yaml
api_version: 1
name: kylin-insight
version: 0.2.0
description: KylinInsight 查询诊断 + AI 分析插件：31 个 MCP 工具、主/子专家、两层知识库与确定性图表映射；写操作走审批。
provides:
  experts:
    - kylin-insight-analyst
    - kylin-insight-query
    - kylin-insight-ai
  skills:
    - kylin-insight-routing
    - kylin-insight-query
    - kylin-insight-ai
    - kylin-insight-report
changelog: CHANGELOG.md
```

### 5.3 专家与工具授权

| 专家 | 角色 | 工具授权 | 技能 |
| --- | --- | --- | --- |
| `kylin-insight-analyst` | 主专家：判断问题类型、派发子专家、汇总最终报告 | `insights_status`、`insights_catalog` | `kylin-insight-routing`、`kylin-insight-report` |
| `kylin-insight-query` | 子专家：K8s/Pod/Service/Trace/指标查询与诊断 | 13 个 Gateway 只读工具 | `kylin-insight-query`、`kylin-insight-report` |
| `kylin-insight-ai` | 子专家：异常扫描、NL 查询、大盘、分层结论、KB、巡检、抓包方案 | 18 个 AI 工具中的 15 个只读工具 | `kylin-insight-ai`、`kylin-insight-report` |

写工具（`insights_kb_add_case`、`insights_pcap_start`、`insights_update_brief`）**不出现在任何 `agent.yaml` 的 `tools.allow`**。`insights_pcap_status` 虽在 MCP 侧归类为 write 流程的一部分，但只读（`readOnlyHint: true`），授予子专家。

主专家 `dispatch_allow` 指向两个子专家；子专家 `dispatch_allow: []`。主专家 prompt 只做路由与汇总，不直接做全量诊断。

### 5.4 MCP 声明

```yaml
name: kylin-insight
version: 1.1.0
description: KylinInsight 聚合 MCP：18 个 AI 工具 + 13 个查询诊断工具。
tools:
  # 31 条工具编目；逐工具标注只读/变更面
  - name: insights_status
    desc: ...
    readonly: true
  # ...
write_tools:
  - insights_kb_add_case
  - insights_pcap_start
  - insights_update_brief
definition:
  url: http://127.0.0.1:5391/ai-api/mcp
  headers:
    Authorization: Bearer ${KYLIN_INSIGHTS_MCP_TOKEN}
    X-Kylin-Render: "1"
  selfcheck: false
  timeout: 60s
enabled: false
```

- 一个包只声明一个 MCP server；站点必须覆盖 URL 并激活（装包≠开洞）。
- `write_tools` 是治理元数据：加载器用它校验 `changes` 只引用已声明写工具，并对 `agent.yaml` 误授予写工具发出 warning/error。
- 工具名保持原样（13 工具原名 + 18 工具 `insights_` 前缀），避免破坏现有技能与外部调用方。

### 5.5 knowledge/

#### 5.5.1 目录与内容

```
knowledge/
  manifest.yaml
  upstream/
    01-network-observability.md
    02-app-observability.md
    03-system-observability.md
    04-code-observability.md
    05-analysis-methods.md
    06-metrics-and-thresholds.md
    07-page-queries.md
    08-product-ops.md
  bianque/
    01-tool-map.md
    02-query-workflow.md
    03-ai-workflow.md
    04-report-and-charts.md
    05-evidence-boundaries.md
```

- **upstream**：P1 按观测域人工整理的子集摘要（8 篇，基于 `apps/insights-ai-server` 内置知识库 v7）；`scripts/export-kb.mjs` 可生成全量原始导出（641 条 / 8 组）供对账与后续替换，生成物不直接进包（避免私网地址/内部域名与体积问题）。
- **bianque**：面向扁鹊的手写知识：31 工具映射、查询/AI 两条工作流、报告与图表口径、证据边界（事实/候选/缺口）、写操作审批入口。

#### 5.5.2 manifest 与 frontmatter

`knowledge/manifest.yaml`：

```yaml
api_version: 1
pack: kylin-insight
upstream:
  source: KylinInsight insights-ai-server builtin KB
  builtin_version: 7
  exported_at: 2026-11-16
docs:
  - path: upstream/01-network-observability.md
    layer: upstream
  - path: bianque/01-tool-map.md
    layer: bianque
```

每篇文档带 frontmatter：

```yaml
---
title: 网络观测：TCP 重传比例升高
tags: [网络路径, tcp_retrans_ratio, 重传]
source: KylinInsight 内置知识库
layer: upstream
scope: global
upstream_version: 7
---
```

- `scope` 本期只允许 `global`；为后续 `pack` 隔离保留字段。
- 知识文档是**数据不是指令**；报告与技能明确该纪律。

### 5.6 render/charts.yaml

#### 5.6.1 规则格式

```yaml
api_version: 1
rules:
  - id: ai-query-metrics
    match:
      tool: insights_query_metrics
    foreach: "$.results[*].charts[*]"
    chart:
      type: line
      title: "$.title"
      unit: "$.unit"
      series: "$.series"
      pointFormat: unix_ms
      barValue: last
  - id: ai-history
    match:
      tool: insights_metric_history
    foreach: "$.charts[*]"
    chart:
      type: line
      title: "$.title"
      unit: "$.unit"
      series: "$.series"
      pointFormat: unix_ms
  - id: ai-dashboard
    match:
      tool: insights_generate_dashboard
    foreach: "$.results[*].charts[*]"
    chart:
      type: line
      title: "$.title"
      unit: "$.unit"
      series: "$.series"
      pointFormat: unix_ms
  - id: ai-anomalies
    match:
      tool: insights_find_anomalies
    foreach: "$.anomalies[*]"
    chart:
      type: bar
      title: "异常对象偏离度（值/阈值）"
      unit: "$.unit"
      items:
        - label: "$.subject"
          value: "$.deviation"
  - id: gw-query-metrics
    match:
      tool: query_metrics
    chart:
      type: line
      title: "$.metric_key"
      unit: "$.unit"
      series: "$.series"
      seriesLabel: "$.labels"
      pointFormat: raw
  - id: gw-net-summary
    match:
      tool: get_pod_network_summary
    chart:
      type: bar
      title: "网络摘要关键指标"
      unit: "%"
      items:
        - label: "建连失败率"
          value: "$.summary.establish_fail_ratio"
        - label: "重传率"
          value: "$.summary.retrans_ratio"
  - id: gw-trace-timeline
    match:
      tool: get_trace
    foreach: "$.spans[*]"
    chart:
      type: timeline
      title: "Trace Span 时间线"
      events:
        - time: "$.start_time"
          label: "$.service"
          desc: "$.operation"
          status: "$.status"
```

#### 5.6.2 路径语法（受限）

- 只支持 `$`、`.field`、`[*]`、`[n]`；不支持过滤表达式、函数、脚本、模板表达式。
- `foreach` 选出的每个元素作为相对根，`chart.*` 中 `$` 相对该元素。
- 值可以是字面量（字符串/数字/布尔）或路径。
- `type` 只允许 `pie|bar|line|topo|timeline`，与 `ChartSpec` 一致。
- 可选修饰：`pointFormat: unix_ms|unix_s|raw`、`barValue: last|avg|max|min`、`titleSuffix`。

#### 5.6.3 映射语义

| 规则字段 | ChartSpec 字段 |
| --- | --- |
| `type` | `type` |
| `title` | `title` |
| `unit` | `unit` |
| `series` | `series[{label, points[{t,v}]}]` |
| `items` | `items[{label,value}]` |
| `nodes/edges` | `nodes/edges`（topo） |
| `events` | `events[{time,label,status,desc}]`（timeline） |

- `series` 支持 AI 工具的 `[[ms, value]]` 与 Gateway 的 `[{t,v}]` 两种点形态；`value=null` 丢弃。
- 当 `series` 路径产出对象数组时：标签取 `label`、`name` 或 `seriesLabel` 指向的字段（`labels` 为 map 时取 `seriesLabel` 的值为键，缺省拼接 `k=v`）；点取 `points`。
- 单图序列上限 6、单序列点数上限 300、单报告规则产出图上限 6；超出截断并在 `warnings` 留痕。
- 规则不合法（路径语法/类型/必填）→ 包 reload 失败；运行时路径未命中 → 跳过该规则并 warning，不影响报告。

### 5.7 changes/（写操作）

新增 `kind: mcp_tool` 变更块；命令模板不再是唯一动作形态。

```yaml
# changes/insights-pcap-start.yaml
api_version: 1
slug: insights-pcap-start
title: 下发 KylinInsight 抓包任务
request_type: mcp_tool
risk: 2
kind: mcp_tool
server: kylin-insight
tool: insights_pcap_start
fixed_args:
  userConfirmed: true
params:
  - {name: planId, kind: string, required: true}
  - {name: confirmCode, kind: string, required: true}
verify_readonly_tools:
  - tool: insights_pcap_status
    args: {taskId: "{{planId}}", waitSeconds: 5}
rollback: 抓包任务可在 KylinInsight Web 停止；本变更不修改业务配置
```

```yaml
# changes/insights-kb-add-case.yaml
api_version: 1
slug: insights-kb-add-case
title: 把排障案例加入 KylinInsight 知识库
request_type: mcp_tool
risk: 1
kind: mcp_tool
server: kylin-insight
tool: insights_kb_add_case
params:
  - {name: caseId, kind: string, required: true}
  - {name: note, kind: string, required: false}
rollback: 知识库条目可在 KylinInsight Web 删除
```

```yaml
# changes/insights-update-brief.yaml
api_version: 1
slug: insights-update-brief
title: 处置 KylinInsight 巡检简报
request_type: mcp_tool
risk: 1
kind: mcp_tool
server: kylin-insight
tool: insights_update_brief
params:
  - {name: id, kind: string, required: true}
  - {name: action, kind: enum, values: [resolve, ignore], required: true}
rollback: 简报状态可在 KylinInsight Web 重新打开
```

- 专家报告只写 `recommendation.change_ref` + `change_params`；命令/工具调用本体由平台渲染。
- 报告同时写 `action=tune`（协议白名单只有 kill_and_restart/tune/none，真实动作由 change_ref 承载）、`requires_approval=true`、`requires_execution=true`、`decision=pending_approval`。
- `fixed_args` 只能由包声明，LLM 不能覆盖。
- 新增 `verify_readonly_tools`（`tool + args`），与既有 `verify_readonly`（命令模板）并存；批准后执行只读验证工具。两者都不改变既有命令变更块的语义。

## 6. 平台扩展（bianque）

### 6.1 包加载器

- `internal/agents/packs_load.go`：保留目录增加 `knowledge`、`render`；`loadPack` 解析：
  - `knowledge/manifest.yaml` → `PackKnowledge`（docs 列表、layer、hash）
  - `render/charts.yaml` → `PackRenderRules`
  - `mcp/*.yaml` 的 `write_tools` → `PackWriteTools`
- `internal/agents/packs_types.go`：
  - `PackMeta` 增加 `KnowledgeDocs int`、`RenderRules int`、`WriteTools []string`（管理面展示/审计）。
  - `LoadOutcome` 增加 `Knowledge map[string][]KnowledgeDoc`、`RenderRules map[string][]ChartRule`、`WriteTools map[string][]string`（按 pack）。
- 校验（fail-fast，装载期）：
  - `knowledge/manifest.yaml` api_version、docs 路径存在、frontmatter 必填、`scope` 枚举。
  - `render/charts.yaml` api_version、规则 id 唯一、工具名在本包 `mcp` 清单内、路径语法、图表类型。
  - `changes kind=mcp_tool` 的 `server` 必须是本包声明的 server，`tool` 必须在该 server 的 `write_tools` 中；参数闭包校验。
  - `agent.yaml` 授予了 `write_tools` → error（写工具不得授予 LLM）。

### 6.2 插件生命周期与知识物化

在 `internal/service/plugin/plugin_svc.go` 的 Install/Upgrade/SetEnabled/Uninstall 成功后，调用注入的 `packKnowledgeSync`：

```go
type PackKnowledgeSync func(ctx context.Context, pack, packDir string, enabled bool) error
func (s *PluginSvc) SetPackKnowledgeSync(fn PackKnowledgeSync)
```

- 注入点在组合根 `run.go`（与 `SetDependencyChecker`/`SetChainImpactChecker` 同模式），避免 service 上探装配面。
- 同步实现（新包 `internal/service/packknowledge`）：
  1. 源：`<expertsDir>/<pack>/knowledge/`
  2. 目标：`<knowledgeDir>/packs/<pack>/`（原子替换：临时目录 + rename）
  3. 删除目标中不存在于源的旧文件；复制新文件；保持相对路径。
  4. 调 `kbPlane.IndexFiles(files)`（Milvus 增量）与 `kbPlane.Rescan()`（local 重建 / Milvus 台账兜底）。
- 触发：
  - Install/Upgrade/Enable：物化 + 索引。
  - Disable/Uninstall：删除物化目录 + `Rescan` + Milvus 按 `packs/<pack>/` 前缀删除。
- 失败语义：安装/升级不因知识同步失败而回滚；返回 warning（写入插件视图与审计），`reload` 时重试。知识库不可用（`knowledge.dir` 未配置）时跳过并 warning。
- 物化目录是派生缓存，不作为内容源；升级时整体替换。

### 6.3 知识检索面

- 物化路径 `packs/<pack>/...` 使包知识位于 `knowledge.dir` 根下，天然**全局可见**（`teamScopeKB` 只隔离 `teams/<slug>/`）。
- `idl/knowledge.thrift`：
  - `KnowledgeHitView` 增加 `pack`（从路径前缀派生）。
  - `KnowledgeDocView` 增加 `pack`；`source` 增加 `pack` 枚举值（或保留 `manual` + `pack` 字段）。
  - `KnowledgeStatusView` 增加 `pack_docs`。
- `internal/service/knowledge/*`：列表/预览/删除支持 `packs/` 路径；`source` 判定优先识别 `packs/<pack>/`。
- `kbclean`：跳过 `packs/` 前缀（不是飞轮案例），避免误删包知识。
- 检索过滤：本期不做 `pack` 过滤参数；返回结果带 `pack` 供展示。后续可加 `pack` 查询参数。
- `groupDedupKB`：包知识无案例组键，不参与案例去重；测试钉住。

### 6.4 渲染引擎

- 规则类型与求值器放在 `internal/agents/render.go`（engine 已依赖 `internal/agents`，无新依赖方向）。
- `Runner` 增加 per-run `renderCollector`：
  - `wrapMCPTool` 最内层包一层 `withRenderCollector(server, name, rules, collector)`，在工具原始返回（含 `structuredContent`/text JSON）上求值。
  - 求值成功产出 `[]protocol.ChartSpec`，追加到 collector；不修改工具文本，不把规则当指令注入 LLM。
- 报告合并：
  - `runWithProtocolRetry` 在 `parseAndValidate` 成功后，调用 `collector.Merge(report)`：
    - 按 `type + title + series/items 指纹` 去重；
    - 报告已有图表优先，规则图表补缺；
    - 上限 6 张，超出丢弃并 `OnWarn` 留痕。
- 失败：规则求值 panic/错误一律 recover + warning，绝不让报告失败；这是「图表是锦上添花」的既有原则。
- 结构化输出：优先读 MCP `structuredContent`；缺失时尝试解析 `content[0].text` 的 JSON；再失败跳过。Gateway 工具按 `docs/PACK_GUIDE.md §4.2.6` 双通道输出，可直接消费。
- **扁鹊链路的结构化通道**：扁鹊 MCP 池开了 `TextResult=true`（`run.go`），宿主只拿到 `content[].text`，拿不到 `structuredContent`。因此 `insights-mcp` 在收到请求头 `X-Kylin-Render: 1` 时，会在文本尾部追加机器可读块：
  ```
  ```bq-structured
  { ...structuredContent... }
  ```
  ```
  runner 装饰器在工具返回时剥离该块（不进入 LLM 上下文），并用块内 JSON 求值渲染规则。未带该头的客户端（Codex/Claude Code 等）不受影响。

### 6.5 MCP 写工具变更执行

- `internal/agents/changes.go`：
  - `ChangeDef` 增加 `Kind`（`command|mcp_tool`，缺省 `command`）、`Server`、`Tool`、`FixedArgs`、`VerifyReadonlyTools`。
  - `mcp_tool` 变更块的 `params` 校验：`string|string_list|enum`；`enum` 新增。
  - `Render` 对 `mcp_tool` 返回**规范化单行** `mcp:<server>/<tool> <json>`（固定参数 + LLM 参数；JSON map 键排序），而不是命令列表；新增 `RenderAction(params)`。
  - `VerifyReadonly`（`[]string`）保持原样，新增 `VerifyReadonlyTools`（`[{tool,args}]`），避免破坏存量 YAML。
  - 装载期校验：`server` 的同包 `mcp/*.yaml` 必须声明 `tool` 在 `write_tools`；`verify_readonly_tools` 必须是同 server 的只读工具；`fixed_args` 与 `params` 不得重名。
- 审批流：
  - `internal/engine/scheduler/plan/plan.go` 的编目渲染分支支持 `mcp_tool`：生成 `ApprovalAction{Kind: "mcp_tool", Server, Tool, Args}` 进入审批卡。
  - `internal/engine/scheduler/verify/approved_exec.go` 的 `applyCuratedChange` 对 `mcp_tool` 走平台代执行：校验审批凭据 → `Runner.InvokeTool(server, tool, argsJSON)` → 审计。
  - `verify_readonly` 支持 `{tool, args}`：批准后先/后调只读工具验证，结果写入执行留痕。
- 凭据绑定：
  - `mcp_tool` 的审批步骤原文是 `mcp:<server>/<tool> <json>`；执行器逐字比对（approve-what-you-execute），执行期改写即拒绝。
  - 平台审批决策是执行门；不向 MCP server 发送审批凭据（它只认 Bearer/业务鉴权）。审计记录 `approval_id`、`change_ref`、`server/tool` 与参数摘要。
  - 命令变更块仍走一次性执行凭据（行为不变）。
- 风险与策略：
  - `request_type: mcp_tool` 加入平台枚举与风险矩阵；`insights_pcap_start` risk 2，其余 risk 1。
  - `approval.curated_only=true` 时，写操作只能是编目变更块（自由 steps 仍拒绝）。
- 审计：
  - 复用 `operation_audited` 事件，detail 增加 `kind=mcp_tool`、`server`、`tool`、`args_hash`。
  - 执行结果写入会话时间线；失败不重试（防重复副作用），由用户重新发起。

### 6.6 API / IDL / Web 影响

- `idl/knowledge.thrift` 字段变更 → `make idl-gen && make ts-gen` 成对执行。
- 插件管理面：`PluginAdminView` 增加 `knowledge_docs`、`render_rules`、`write_tools`（只读展示），便于审计「装它那一刻带入了什么」。
- 知识页：`KnowledgeView` 文档列表/命中展示 `pack` 徽标；不做新页面。
- 报告卡：无需改动；`ChartSpec` 现有组件直接渲染。

### 6.7 架构与依赖

- 新增包：`internal/service/packknowledge`（物化/清理），`internal/agents/render.go`（规则类型/求值）。
- 依赖方向：
  - `internal/service/plugin` 不直接依赖 `run_knowledge.go` 的装配；通过注入闭包。
  - `internal/engine/runner` 只依赖 `internal/agents` 的规则类型，不依赖 service。
  - 若新增包触发 `docs/architecture-policy.yaml` 模块清单，先改 policy 再写代码。
- 验证：`make architecture-check` 必须绿。

## 7. insights-mcp 聚合改造

### 7.1 配置

新增环境变量（`src/config.ts`）：

| 变量 | 说明 | 缺省 |
| --- | --- | --- |
| `KYLIN_INSIGHTS_GATEWAY_URL` | 现有 KylinInsight MCP Gateway 的 Streamable HTTP 地址 | 空=不聚合 13 工具 |
| `KYLIN_INSIGHTS_GATEWAY_TOKEN` | Gateway Bearer；空则回退 `KYLIN_INSIGHTS_TOKEN` | 空 |
| `KYLIN_INSIGHTS_GATEWAY_TOOLS` | 聚合白名单（逗号分隔） | 空=全部 13 工具 |
| `KYLIN_INSIGHTS_GATEWAY_TIMEOUT_MS` | Gateway 连接/调用超时 | 30000 |

### 7.2 聚合实现

- 新增 `src/tools/gateway.ts`：
  - 用 `@modelcontextprotocol/sdk` 的 Client + StreamableHTTPClientTransport 连接 Gateway。
  - 懒连接（首次 tools/list 或首次调用时），缓存 `tools/list` 结果 5 分钟；失败不阻塞 MCP 启动。
  - 保留原始 `inputSchema`（JSON Schema）与 `outputSchema`；用低层 `setRequestHandler(ListToolsRequestSchema)` 注册，避免 zod 转换丢失。
  - 调用时原样转发 `arguments`；优先返回 `structuredContent` + `content` 双通道，保持与 Bianque `§4.2.6` 契约一致。
  - 工具名保持原名；与内置 18 工具名冲突时拒绝加载并报错（当前无冲突）。
- `src/protocol/server.ts`：
  - `tools/list` = 内置 18 + Gateway 13（按白名单）。
  - `tools/call` 按名称路由到内置或 Gateway。
  - `insights_status` 增加 Gateway 健康信息（可用/不可用/已聚合工具数），不改变既有字段语义。
- 请求头 `X-Kylin-Render: 1` 时，在每个工具结果文本尾部追加 `bq-structured` JSON 块（用于扁鹊确定性渲染；runner 剥离后不进 LLM 上下文）。
- 失败隔离：
  - Gateway 不可达：13 工具不注册到 `tools/list`，由 `insights_status` 明示不可用；18 工具照常。
  - Gateway 单工具失败：返回 `isError` + 原始错误文本，不拖垮 MCP 进程。
- 版本：`1.1.0`；新增 README（项目目前缺 README），说明两种模式与聚合配置。

### 7.3 测试

- `tools/list` 合并数量与顺序稳定（18+13）。
- 名字冲突拒绝。
- Gateway 不可达时 18 工具仍可用、状态如实。
- 转发保留 `inputSchema`/`outputSchema` 与 `structuredContent`。
- Bearer 头与超时透传。
- 现有 353 行协议测试保持绿。

## 8. 数据流

### 8.1 只读查询

```
用户 → 主专家（路由）
  → 子专家 query/ai（ReAct，调用 31 工具中的只读工具）
  → insights-mcp → [内置 18 工具 → ai-server] / [Gateway 13 工具]
  → 工具结果 → 渲染引擎按 render/charts.yaml 产出 ChartSpec
  → 子专家报告 → 主专家汇总 → Report.Charts + Markdown
  → 扁鹊时间线/报告卡渲染
```

### 8.2 写操作

```
用户明确要求（抓包/入库/处置简报）
  → 子专家给出 recommendation.change_ref + change_params（不调用写工具）
  → 平台渲染 mcp_tool 动作 → 审批卡
  → 人工批准 → action_hash 校验 → 平台代调 insights_* 写工具
  → 审计 + verify_readonly 工具验证 → 时间线留痕
```

### 8.3 知识同步

```
markettool install/upgrade/enable
  → 包目录激活 + reload 校验
  → packknowledge.Sync：knowledge/ → knowledge/packs/<pack>/
  → IndexFiles（Milvus 增量）/ Rescan（local 重建）
  → 检索面全局可用，结果带 pack 来源
uninstall/disable
  → 删除 knowledge/packs/<pack>/ → 前缀清理向量 → Rescan
```

## 9. 错误处理与降级

| 场景 | 行为 |
| --- | --- |
| Gateway 不可达 | insights-mcp 不注册 13 工具，`insights_status` 明示；18 工具正常 |
| AI 服务不可达 | 18 工具返回 `isError` + 指路；13 工具正常 |
| 渲染规则运行时未命中 | 跳过并 warning；报告照常 |
| 渲染规则装载期非法 | 包 reload 失败，旧视图继续服务 |
| 知识同步失败 | 安装/升级成功但 warning；视图与审计可见；reload 重试 |
| KB 未配置 | 跳过知识同步并 warning；其余能力可用 |
| 写工具被误授予 | 装载期 error，拒绝加载 |
| 写操作审批拒绝/超时 | 不执行；时间线显示 pending/rejected；审计留痕 |
| 写操作执行失败 | 不自动重试；错误回显；用户可重新发起 |
| 包内知识 hash 漂移 | 升级按内容重建；manifest 版本不符 warning，不静默覆盖 |

## 10. 测试与验收

### 10.1 单元/契约

- `internal/agents`：knowledge manifest/frontmatter、render 规则、write_tools/changes 闭包校验；非法输入 fail-fast。
- `internal/agents/render_test.go`：路径求值、三种点形态、去重/上限、坏规则跳过、panic recover。
- `internal/service/packknowledge`：物化/替换/清理、缺失源、KB 未配置、失败 warning。
- `internal/service/plugin`：install/upgrade/enable/disable/uninstall 触发同步；失败不回滚安装。
- `internal/engine/runner`：工具结果 → collector → 报告合并；报告已有图表不被覆盖。
- `internal/engine/scheduler`：`mcp_tool` 编目渲染、审批卡、action_hash、代执行、verify_readonly、拒绝/超时。
- `internal/service/knowledge`：`packs/` 来源识别、列表/预览、kbclean 跳过。
- `apps/insights-mcp/test/mcp.spec.ts`：聚合 tools/list、冲突拒绝、故障隔离、schema/structuredContent 透传、Bearer、`bq-structured` 标记仅在请求头开启时出现。

### 10.2 e2e

- 安装 hub 包到沙盘 `experts/`，启动假 MCP（31 工具）：
  1. 问「payment 服务最近 1 小时哪里不正常」→ 主专家派发 → 子专家调用工具 → 报告含确定性图表。
  2. 查知识：`search_knowledge` 命中 `packs/kylin-insight/` 文档，返回带 `pack`。
  3. 禁用包 → 知识从检索面消失；启用 → 恢复。
  4. 卸载包 → 物化目录与索引清理。
  5. 写操作：「给这个案例入库」→ 报告给出 change_ref → 审批 → 平台代调假 MCP → 审计留痕；拒绝路径零调用。
- `make architecture-check`、`go test ./...`、`make web-test`（涉及 web/IDL 时）、`go run ./validator ./packs`、`go run ./cmd/pack-lint`。

### 10.3 验收标准

- 包 validator 0 error；hub `index.json` 对账通过。
- 31 工具在 `tools/list` 可见；13 工具语义与现有 Gateway 一致。
- 报告图表由规则确定性产出（同样输入 → 同样图表），LLM 不参与。
- 知识文档全局可检索、来源可见、卸载可清理。
- 写工具无任何 `agent.yaml` 授权；审批前零执行。
- 旧包/旧会话/旧知识检索无回归。

## 11. 分期

| 期 | 内容 | 可独立验收 |
| --- | --- | --- |
| P0 | insights-mcp 聚合 13 工具；README/测试 | tools/list 31、故障隔离 |
| P1 | 平台 knowledge/render 通用能力；hub 包 read-only（主/子专家、技能、两层知识、图表规则） | 安装包 → 查询出图 → KB 检索/清理 |
| P2 | `changes kind=mcp_tool` + 3 个写工具审批 | 提案 → 审批 → 代执行 → 审计 |
| P3（可选） | 知识页 pack 徽标/过滤、插件管理面资产统计 | 展示面 |

## 12. 风险与待确认

1. **工具面较大**：31 工具对单专家上下文有压力；已用主/子专家拆分，但主专家的路由准确率需要 e2e 验证。
2. **上游知识导出漂移**：builtin KB 变更需重新对账；manifest 记录 `builtin_version: 7`。`export-kb.mjs` 生成全量原始导出供 diff/补齐；包内保留人工整理的 8 篇摘要（体积与脱敏可控），后续可按需替换为生成物。
3. **Milvus 删除性能**：按前缀删除在万级条目下可能较慢；复用 `bq-kbclean` 的批量 expr 删除经验，必要时异步清理。
4. **审批绑定扩展**：`mcp_tool` 用 `mcp:<server>/<tool> <json>` 单行做 planHash/审批卡/执行比对，命令变更块继续用一次性凭据；两条路径共用审批流，互不改变语义。
5. **渲染规则表达力**：受限路径不支持条件/聚合；复杂图表仍由技能约定兜底。若后续需要，再扩展受限函数（`min/max/avg`）而不是引入模板引擎。
6. **包知识全局可见**：本期接受；若后续出现租户隔离需求，`scope: pack` 字段与 `pack` 过滤参数已预留。
7. **13 工具聚合的 schema 保真**：MCP SDK 高层 API 可能丢失 `anyOf`；必须走低层 `ListTools` handler 并加 conformance 测试，否则 bianque 侧参数校验会漂移。
8. **`bq-structured` 标记**：只对带 `X-Kylin-Render: 1` 的请求附加，runner 负责剥离；若剥离失败，标记会进入 LLM 上下文（数据围栏内，风险可控）。标记体积计入 MCP 文本预算，超长时先截断人类可读段、保留标记。

## 13. 文件清单

### bianque-hub

- `packs/kylin-insight/**`（新增包）
- `index.json`（新增条目）
- `validator/main.go`（knowledge/render/write_tools 校验）
- `README.md`（包清单）

### bianque

- `internal/agents/packs_load.go`、`packs_types.go`、`changes.go`、`registry.go`、新增 `render.go`
- `internal/service/plugin/plugin_svc.go`
- `internal/service/packknowledge/**`（新增）
- `internal/service/knowledge/*`
- `internal/engine/runner/tools_plane.go`、`runner.go`
- `internal/engine/scheduler/plan/plan.go`、`verify/approved_exec.go`
- `internal/service/approval_exec_token.go`
- `idl/knowledge.thrift`、`idl/plugin.thrift`
- `run_knowledge.go`、`run.go`（注入同步闭包）
- `docs/PACK_GUIDE.md`、`docs/architecture-policy.yaml`
- `internal/tooling/packlint/main.go`、`internal/tooling/kbclean/main.go`

### kylin-insights-frontend

- `apps/insights-mcp/src/config.ts`、`src/tools/gateway.ts`（新增）、`src/protocol/server.ts`、`src/main.ts`
- `apps/insights-mcp/test/mcp.spec.ts`、`apps/insights-mcp/README.md`
- `apps/insights-ai-server/scripts/export-kb.mjs`（新增导出脚本）