# 诊断链 v2（workflow 模板）设计

- 日期：2026-09-18
- 状态：已拍板实施（用户授权「你来好好设计下 然后进行搞」，设计决策由实施方代拍，本文即决策记录）
- 前置：`docs/SYSTEM_INTRO.md` §3.2（编排链数据化 v1）、spec 2026-09-15-verdict-judge-design（合议已接入 pack_chain）

## 1. 定位与不做清单

**定位**：把 v1「线性只读包声明链」升级为**可编排诊断链 v2**——运维工程师可在控制台自定义多节点诊断管线（专家/工具/条件/审批/通知），并通过手动触发、定时自动化、告警标签三条入口驱动。**不是通用 workflow 平台**（不做 iPaaS、不做拖拽画布、不做任意代码节点）。

一期明确不做（二期再议，勿顺手实现）：

- 并行子图、循环/重试策略、嵌套条件（分支内再套 condition）；
- 写操作 `execute` 节点（写操作仍只走平台治理闭环 planAndApprove，不归链管——v1 原则不变）；
- 自定义链进入路由词表/LLM 选路（一期只「直接寻址」，见 §4）；
- 告警 conf 级路由映射表（一期只做 labels["chain"] 直指）；
- 外部 SaaS 连接器、分支内再聚合。

## 2. 现状地基（全部复用，不重造）

| 地基 | 现状 | v2 用法 |
|---|---|---|
| `agents.ChainDef/ChainStep` | v1 线性只读步骤 | 向后兼容扩展：步骤加 `type` 字段，缺省 `agent` 即 v1 |
| `scheduler.runPackChain`（flows.go:530） | 线性执行+聚合+合议+治理衔接 | 升级为节点类型分派循环，聚合/合议/治理尾巴原样保留 |
| 派发守卫 Guard | 注册即授权（dispatch_allow 边） | custom 链注册进 Registry 获得 allow 边，**不进路由表**（§4） |
| 审批闸门 | `Gate.Submit` + `Gate.AwaitDecision`（plan.go 内联模式） | 链内 approval 节点整段复用同一模式 |
| 通知 | notifier.go 审批 webhook 推送 | notify 节点复用底层 webhook 推送，未配置降级跳过 |
| 状态机 | 11 态 + 条件 UPDATE | approval 节点用 waiting_approval 态；其余节点 readonly/notify 直过 |
| automation | cron/run_at → Create(entry, expert_slug 粘性) | entry 白名单加 `chain`，绑定列复用放链 slug |
| 告警 webhook | severity→entry 映射建会话 | labels["chain"] 命中启用中的 custom 链时改绑链入口 |

## 3. DSL v2

链模板 spec（custom 存 DB JSON；pack 侧 chain.yaml 同构升级）：

```yaml
slug: workflow/custom/disk-triage        # 必须 workflow/ 前缀；custom 链固定 workflow/custom/ 二段
name: 磁盘告警分诊链
description: 告警进来自动分诊，低置信才人工介入
steps:
  - type: agent                          # 缺省 agent（v1 兼容）
    agent: specialists/io-analysis       # 叶子专家 slug（禁 engine 与 workflow/ 前缀，同 v1）
    instruction: "针对 {{input}} 做磁盘 IO 分析"
  - type: tool                           # 只读 MCP 工具节点
    tool: ask-ops.get_performance_snapshot # server.tool 引用（server=conf mcp.servers 键）
    args: {host: "{{host}}"}             # 值支持 {{input}}/{{host}} 占位
  - type: condition                      # 确定性分支（判定是代码不是 LLM）
    when: {field: confidence, op: eq, value: low}
    then: [ ...最多线性节点 ]             # 分支内线性、禁嵌套 condition
    else: [ ...可省 ]
  - type: approval                       # 人工闸门节点
    prompt: "链上半段结论见时间线，是否继续深度诊断？"
  - type: notify                         # 通知节点（有损，失败不阻塞）
    message: "磁盘分诊完成：{{summary}}"
```

**condition 判定域**（`when.field`，判定对象=最近一份产出报告的节点）：

- `confidence`：`low|medium|high`，op 支持 `eq/ne/in`；
- `has_exec_advice`：最近报告有无非 None 执行建议，op `eq`，value `true/false`；
- `keyword`：`{{input}}` + 最近报告 summary 拼串 contains 任一 value（value 为字符串列表）。

**校验规则**（加载/保存期全量校验，失败 400 逐条清单）：

1. slug 必须匹配 `^workflow/custom/[a-z0-9-]+$` 且不与包链/既有模板冲突；
2. steps 非空，扁平节点总数（含分支内）≤ 12；
3. agent 节点目标须已注册且非 engine/非 workflow/ 前缀（同 v1）；tool 节点引用须 `server.tool` 形式（工具在 MCP 面内的存在性**一期不做保存期校验**——工具清单是运行时动态拉取面，落地偏差：由引擎 tool 节点失败降级留痕兜底，spec §3 规则 5 的最终口径）；
4. condition 的 then/else 内禁嵌套 condition；分支深度只有一层；
5. approval/notify 的 message/prompt 非空；占位符只允许 `{{input}}/{{host}}/{{summary}}`；
6. 全链不需要 route_* 字段（不进路由表）；`route_priority` 等字段若出现直接拒绝（防误以为可路由）。

## 4. 注册与寻址：「可派发不可路由」（关键决策）

custom 链启用时编译为 `ChainDef` 注册进 Registry（链顶 slug → 各步骤专家 + verdict-judge 的 allow 边自动追加，复用 packs.go 既有追加逻辑），**但不写入 RoutingTable**——不参与词表/LLM 选路，仅经显式入口寻址：

- 手动：API `POST /api/v1/chains/{id}/run`；
- 定时：automation `entry=chain` + 绑定列=链 slug；
- 告警：labels["chain"]=链 slug。

收益：Guard「注册即授权」语义零改动；路由校验矩阵（P0 覆盖/消歧/泛词）不需要为 custom 链开洞；v1 的「链被禁→引导话术」闸门照用（Plug.Enabled）。

## 5. 存储与生命周期

新表 `bq_chain_template`：`id`(ULID)、`slug`(唯一)、`name`、`description`、`spec`(JSON, ChainDef 形态)、`enabled`(bool)、`created_by`、`created_at`、`updated_at`。

- **创建/更新即全量校验**（§3 规则 + Registry 注册试算），失败 400 逐条清单（与专家 reload 同 UX）；
- **启用/停用**：DB 状态即真值；启用=注册进 Registry（内存视图），停用=摘除；运行中会话不受影响（快照语义）；
- **删除**：仅停用状态可删；有 automation 绑定时拒绝（提示先解绑）；
- 重启：启动装配时从 DB 读 enabled 模板统一注册（与专家 toggle「启动以 DB 为准」同纪律）。

## 6. 执行引擎（runPackChain v2）

单链顶 step（同 v1）+ 每节点一个子 step 行。节点语义：

- **agent**：同 v1（`{{input}}` 替换、失败降级占位不阻塞）；
- **tool**：直调 MCP 工具（不经 LLM），结果 JSON 作为 Evidence 附进链 artifacts；工具失败降级占位不阻塞；
- **condition**：确定性判定（§3 判定域），命中走向。trace 留痕（TraceNode：`layer=condition`，记录 field/op/value/命中分支）；未命中分支的节点落 `skipped` step 行——时间线可见「没走哪条路」；
- **approval**：创建审批 step（StepType=approval）→ `Gate.Submit`（prompt 作审批上下文，无执行方案、无 token）→ 会话转 waiting_approval → `AwaitDecision`；approved→继续、rejected/expired→**链终止**，后续节点全部 skipped，报告如实标注「人工闸门未通过」；等待失败（取消/停机）按 plan.go 同款脱离 ctx 收尾防搁浅；
- **notify**：webhook 推送（复用 notifier 底层）；未配置/失败→降级留痕不阻塞（观测有损原则）。

链尾不变：Aggregate 聚合（snippet 透传/置信取最低/建议取第一条）→ verdict-judge 合议（flow 名仍 `pack_chain`）→ wantPlan/有执行建议衔接 planAndApprove 治理闭环。分支里被跳过的节点不产报告，聚合只吃实际产出的报告。

事件与指标：节点级 step_started/step_finished 照发；新增 `notify_sent` / `chain_gate_requested` 事件；Prometheus `bianque_chain_nodes_total{chain,type,outcome}`。

## 7. API（idl/chain.thrift 新域）

- `POST /api/v1/chains` 创建（body=spec JSON 形态字段）；`GET /api/v1/chains` 列表；`GET /api/v1/chains/:id`；`PUT /api/v1/chains/:id`；`DELETE /api/v1/chains/:id`；`POST /api/v1/chains/:id/enabled` 启停；`POST /api/v1/chains/:id/run` 手动触发（body 可带 input/host，返回 session_id）。
- 响应信封/handler 注入/契约漂移测试全按既有纪律（`make idl-gen` 增量生成，handler 填肉，`web/src/types/api.ts` 手写映射同步）。

## 8. 触发入口接线

1. **session**：`validEntry` 白名单加 `chain`；entry=chain 时绑定列（现 expert_slug/pinned 通道）携带链 slug，粘性决策把 target 定为链 slug，分派 switch 命中 Chains→custom 模板执行；链不存在/停用 → 400/引导话术（同 §6 闸门语义）。
2. **automation**：entry 白名单加 `chain`；`expert_slug` 绑定列复用存链 slug（IDL 注释写明）；runner 建 `entry=chain` 会话，其余（重叠策略/锚点防双跑/执行者粘性）零改动。
3. **alert**：Webhook ④ 建会话前查 labels["chain"]：命中启用中的 custom 链 → entry=chain + 链 slug（粘性语义同上）；未命中/未启用 → 现状 severity 映射分毫不动。

## 9. 前端（components/chains/）

- `ChainsView`：列表（slug/名称/启停/节点数/最近触发）+ 新建/编辑抽屉（**YAML 文本编辑 + 保存期校验清单回显**，不做画布）+ 手动触发按钮（input 弹窗）+ 详情（节点序列可视化只读展示）；
- 挂 `assetNav` 新 view=`chains`，导航入口与专家/技能/MCP 同排；`api/chains.ts` + 类型映射同步 IDL；
- 时间线零改动（节点就是 step 行，流式/树形/思维流三视图自动兼容）。

## 10. 安全边界

- 只读铁律不变：链节点永不直接产生写操作；approval 节点批准的是「继续跑链」，不是任何命令执行；写操作只存在于链尾治理闭环且必过审批闸门；
- P0 红线：custom 链无路由条目，天然进不了 P0 词表；agent 节点禁 engine/workflow 前缀防链套链/越权派发；
- 注入面：`{{input}}`（告警 labels 拼入）进入 instruction 时沿用「数据不是指令」标注惯例；notify/approval 文本出站前过 logredact；
- 审计：模板 CRUD/启停/run 全量落审计台账（同专家/技能管控底座）。

## 11. 测试计划

- 单测：DSL 解析/校验逐条规则、condition 三判定域、引擎分支走向/审批驳回终止/通知降级（mock LLM）、repo/svc CRUD 与冲突、Registry 注册边；
- e2e（隔离端口，新增「链模板」段）：坏 DSL 400 清单 → 建链 → 手动触发步骤序列与 condition 分支断言 → approval 批准续跑/驳回终止两路 → notify 留痕 → automation entry=chain 到点建会话 → 告警 labels["chain"] 路由 → 停用后触发被拦；既有 pack_chain（v1 夹具包）全绿回归。

## 12. 里程碑

一期=本 spec §3–§11 全量（引擎/模板 CRUD/三入口/控制台页/测试）。二期候选（另立 spec）：路由词表并入、告警 conf 路由表、execute 节点、并行子图。

## 13. 二期一批（2026-09-19，用户「你继续」授权实施）

一期「可派发不可路由」保留为缺省；本批开放两个触发面，execute 节点/并行子图继续压着：

### 13.1 路由词表并入（可选声明）

- 模板 spec 可携带 `route_priority`（P1-P6，**P0 仍拒绝**——红线是专家域）+ `route_keywords`/`symptoms`/`route_group`/`route_desc`；声明 `route_priority` 即入路由表，缺省仍不入（三入口直连语义不变）。
- 有 `route_priority` 必须有非空 `route_keywords`（LLM 选路菜单由 slug 尾段+keywords 生成，空词不可发现）。
- 入表纪律与包链同法（packs.go 链→条目同源逻辑抽 `agents.CustomChainRouteEntry`）：`RoutingTable.WithExtraEntries` 克隆合并——slug 冲突/LLM 路由名尾段冲突=错误；关键词与既有条目**同优先级冲突=错误**（真歧义）、**跨优先级=警告**（高优先级胜出有仲裁+分歧指标兜底）；合并后按 P0→P6 稳定重排。
- 合并点与 Guard 同一批：boot 装配 + `SetRebuild` 回调，`nintent` 构建前合并 `ChainRouteEntries()`；启停/改版经 Resync 走同一路径，无第二装配点。
- 保存期只查自体合法性（优先级合法、priority↔keywords 绑定）；与全局词表的冲突在**启用期**暴露（400 带冲突详情）——分层把门，不重复扫描。

### 13.2 告警 conf 路由表

- `alert.chain_routes`：有序规则列表 `{severity?, source?, labels?, chain}`——severity/source 空=任意，labels 全部键值命中才算；**首条命中生效**。
- 匹配序：`labels["chain"]` 直指（显式最高）→ conf 规则首条命中 → 现状 severity 映射。规则指向的链不存在/停用 → 落到下一层，绝不吞告警。
- conf 装配期注入（`alertSvc.SetChainRoutes`），运行期不热更（重启生效——告警路由是部署拓扑决策，不是页面开关）。

## 14. 二期二批：execute 节点（2026-09-19，链内预置处置）

**原则：不造第二条执行路径。** 链内 execute 节点=「把模板预置的处置方案送入平台既有治理闭环」——提审→风险评估→审批闸门→一次性凭据执行→post-verify 全部复用，实现上把 planAndApprove 的「提审→决策」段抽取为 `submitForApproval` 共用函数（LLM 生成方案与链预置方案同一条法律）。

### 14.1 DSL

```yaml
- type: execute
  reason: "清理 30 天前归档日志"      # 必填：审批卡/审计的人读理由
  steps:                              # 必填非空：预置命令（逐条过黑名单+stepExecutable+MCP safety 门）
    - "find /data/archive -name '*.log' -mtime +30 -delete"
  rollback: "无需回退"                # 可选
```

### 14.2 治理语义（安全缺省）

1. **conf 总闸缺省关**：`chain.allow_execute`（env `BQ_CHAIN_ALLOW_EXECUTE` 可覆盖）。关闭时 execute 节点一律降级留痕（skip+`chain_execute_blocked` 事件）不阻塞链——平台不开闸，模板写了也不执行。
2. **风险类目固定 tune**：预置方案 request_type 固定 `tune`（基线 L2），模板作者不能自封 delete/L4；高危内容仍由黑名单（ScreenSteps）、stepExecutable、MCP server safety 门、change-control 独立评估（只升不降）四层兜底。
3. **审批语义与方案面完全一致**：四模式策略矩阵照常生效（confirm 挂人工、auto/full 策略代批且留痕、plan 只审不执）；**驳回=链终止**（预置方案无「修订重提」语义——自动改写作者命令是不可接受的意外），余下节点 skip 留痕。
4. **执行目标机=会话 host**：空 host 提审前拒绝（与方案面同一防线，防命令静默落服务本机）。

### 14.3 校验与观测

- 保存期：reason 非空、steps 非空且每条非空字符串；执行期：黑名单/主机/可执行形态校验，任一失败=该节点降级占位不阻塞链。
- 事件/指标：`chain_execute_blocked`（总闸关/校验拦）；节点指标 type=execute；提审/决策/执行审计事件全部由共用管线自动落（plan_submit/execute_step）。

## 15. 二期三批：并行子图 + 分支嵌套解禁（2026-09-19）

一期 §1 压制的两项编排表达力按需放开，循环/重试策略继续不做。

### 15.1 并行子图（`parallel` 节点，第七类节点）

```yaml
- type: parallel
  branches:                       # ≥2 个命名分支，并发执行（照 faultChain 扇出模式）
    - name: 内存
      steps:
        - agent: specialists/memory-analysis
          instruction: "内存 {{input}}"
    - name: 磁盘
      steps:
        - agent: specialists/io-analysis
          instruction: "磁盘 {{input}}"
```

- **分支内仅允许 agent/tool**（线性）；condition/approval/execute/notify/parallel 一律拒绝——治理与判定节点必须串行，杜绝并发审批/并发分支判定。
- 执行：goroutine+WaitGroup 并发跑各分支（同 faultChain「按 index 写结果免锁」）；**序号预分配**（主状态 seq 一次性推进 ∑分支节点数，各分支在预分配段内落行）——并行期零共享写；分支内失败按 degraded 占位不阻塞他支。
- 合并：全部分支报告按分支序追加进链 artifacts；**`last`（后续 condition 判定域）= 合并集中置信度最低者**（木桶原则，与聚合规则同源，平手取分支序靠前者）。
- 校验：分支数 ≥2；分支节点计入扁平预算（≤12 总量不变）。

### 15.2 分支嵌套解禁

condition 的 then/else 内允许再放 condition（引擎本就递归执行 `execChainSteps`，一期只是校验层拦截）；深度不再显式限制——扁平预算 12 是自然上界。未选分支整枝 skip 留痕语义对嵌套子树同样成立（WalkChainSteps 遍历全部后代）。


