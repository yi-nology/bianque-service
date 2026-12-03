# 对话 Agent 能力路线图 2026-10-06（对标主流开源差距清偿）

> 来源：《对话 agent 对标主流开源全面评估 2026-10-06》（16 模块逐一对标）。
> 用户拍板（2026-10-06）：① spawn 通用工具推翻早前「明确不做」，纳入路线（治理笼子约束下做）；
> ② 其余全部差距规划入本路线。
> 纪律：批次号以 `BATCHES.md` 领用为准，本路线只排阶段**不占号**；每件落地仍走
> 「确定性优先 / LLM 增益件缺省关可旁路 / golden 必配 / 显性化开关」项目纪律。

## 实施状态（2026-10-06 滚动更新）

| # | 状态 | 批次/说明 |
|---|---|---|
| R1 记忆检索语义化 | ✅ | 一百九十五（d969975）：memory_search 双轨（语义余弦 0.45+词面兜底）+atom 向量随写随存+rag.embedding 三主注入；min_sim 校准等生产回灌 |
| R2 MCP 治理面 conf→DB | ✅ | 一百八十七（452c450），沙盘四连实弹+重启持久化 |
| R3 双校准+track | ✅ 消费闭环 | 一百九十四 收割管道+一百九十六（df336ac）track 轨道标记+二百四十一 消费面（意图卡轨道徽标/总览「路由观察」卡/bianque_intent_track_total 指标，误路由纠偏原料显形）；校准动作=bq-routecheck 真 LLM 扫阈值（等 golden 案例量，数据动作） |
| R4 spawn 两期 | ✅ | 一期=一百九十二（ba9a392）dispatch_explore+platform/explore（四笼子代码钉死）；二期=二百零九（770b81f）dispatch_agent 拓扑内通用化（spawnable_by 声明制/深度 1 代码钉死/子面不放大；seed 内容面暂只读集四专家）；笼子四事件留痕补账=二百四十一（spawn_started/spawn_finished 进 eventbus+前端进行式卡+子任务归因父环节） |
| R5 链级回边 | ◐ 第一步✅ | 一百八十九（4301f41）跟进率卡+指标落地；二步等 needs_followup 率数据+chain_eval.go WIP 清 |
| R6 观测出口三件 | ✅ | 一百八十八（142b7bc）：gen_ai 指标+OTLP http 通道（runbook docs/OBSERVABILITY_EXIT_20261006.md）+eval_auto 定期评测；真实 Langfuse 对接挂账 215 |
| R7 通用轨 | ◐ | A/B1/C 已在 183/184 落地，dispatch_explore 已随 R4 一期（一百九十二）落地；余=B2 通用顾问+nl-draft 草稿交接 |
| R8 OAuth 动态凭证 | ✅ | 一百九十七（f913e8f）引擎面全量+一百九十八（0f3137b）授权状态显形（零 regen 形态：masked 明文透出判 UL，IDL 扩展判不必要）；真 IdP 实弹随 215 发版 |
| R9 消费端校验 | ✅ | 大半已被批 111 清偿；一百九十（2bc65f6）收 InvokeTool 最后一口 |
| R10 RAG 混合检索 | ✅ | 一百九十九（f972f5e）+**agentkit v0.14.0**（5c3ecf8 已推 origin）：Hybrid 双路 RRF（共识加权/确定性/单路降级）+milvus 分支接线+飞轮复合；质量对拍挂 215 真环境；rerank=TEI 部署挂运维 |
| R11 成本路由+缓存 | 审计✅ | 前缀序已缓存友好（soul→skills→memory→envnotes，无时间戳）+cached 指标已就绪（188）；成本路由需拍板（质量/成本权衡） |
| R12 优先级调度 | ✅ | 一百九十三（ff84980）认领排序（人工>通道>告警>webhook>自动化）；dispatcher.go 零触 |
| R13 注入检测 | ✅ | 一百九十一（4539991）WARN 面：七构式词表双路径接线，不阻断 |
| R14 hub 生态放量 | ◐ | gitlab-ops 0.2.0（mcp/gitlab 治理面消费）+**nginx-ops 0.1.0**（hub e3d1226 已推，gitlab-ops 模板复刻第二例）；内容轴持续 |
| R15 生成中快照 | 维持不做 | 批 133 判定不变 |

### 后续更新（2026-10-30 批次四百六十后刷新）

| # | 变化 | 批次/说明 |
|---|---|---|
| R6 | 观测出口**补上面**：`oekit/tracing` v0.3.2 新增 `Config.DisableMetrics`（自家仓直接实现并发版），扁鹊侧 `conf.otel.metrics`（**缺省关**）⇒ 215 上「collector 无 metrics 管线 ⇒ 每 15s 一条 Unimplemented 报错」止噪（台账 §8.104） | 四百六十二 |
| R11 | 成本路由**仍未拍板**（质量/成本权衡）——「系统段前缀稳定化吃供应商缓存」那一半是纯代码项，本轮未动；需与 R11 拍板一起做（诊断链 85 次调用，缓存收益可观） | 挂账 |
| R5 | 二步（链级回边）仍等 `needs_followup` 率数据积累；`chain_eval.go` WIP 未清 | 挂账 |
| R7 | 余项未动：B2 通用顾问 + nl-draft 草稿交接 | 挂账 |
| R14 | hub 生态放量持续（内容轴） | 挂账 |

### ⭐ 验收面补一条（批次四百六十一）

`bianque-pending.md` 的 P0 首项「真机交付验收记录」此前**盖不了章**（e2e 只在开发机
macOS 上跑 ⇒ 验不到「Linux 上的二进制 + 运行时」）。本轮补上容器化跑法
（`scripts/e2e-linux-container.sh`，linux/arm64 容器内跑全量 e2e + RSS 探针），
并**顺带在容器里实测出 e2e 自身三个只在小环境暴露的可移植性缺陷**（kill_port 空输入
自杀 / 私网 IP 取法不兼容 busybox / sqlite3 CLI 缺 busy_timeout）——三者都已在
本轮修复 ⇒ 「真机验收」这件事本身产出了真实修复，不是 paperwork。

## 治理不变量（全线适用，spawn 尤其）

1. 审批门不破：任何新执行面（回边重跑、spawn 派工、OAuth 刷新）携带变更动作必过审批+执行凭据。
2. 权限即拓扑：专家能力边界由 AgentDef 拓扑裁定（`internal/engine/scheduler/dispatch/guard.go`），
   新原语只允许「拓扑内派工」，不允许自由对象创建；slug 单源在 `internal/agents` 禁字面量副本。
3. 预算收敛：新增扇出/循环必须接入 AutoContinues 同源预算（`finalize.go`），上限代码或 conf 钉死。
4. 事件留痕：新原语生命周期必进 eventbus（时间线可回放），决策树 TraceNode 不缺位。

---

## 阶段一 P0（小件，可立即领号）

### R1 记忆召回语义化（全表性价比最高）

- **差距**：memory atom 召回=Go 侧字符串包含匹配（`internal/service/memory_svc.go`
  `memorySearchScan=300` 扫描取 top10，明注「记忆库规模小无索引需求」），无语义/时序/衰减。
  主流参照：Zep(时间性 KG)/Mem0(向量+图)/Letta(自编辑记忆)。
- **设计**：向量召回为主+包含匹配兜底双轨——复用 `rag.embedding`（TEI bge-small-zh 512 维，
  215 已上线）或 `BQ_RAG_BACKEND=local`；embedding 未配置/失败静默旁路走包含匹配（增益件纪律）；
  召回预算 1200 rune/12 条与防回声标记不变；`memory_search` 平台工具与管理面同步升级；
  蒸馏提取/规则晋升/签名去重协议**不动**（是资产）。
- **顺手项**：`rag.embedding` 双主人互指注释补反向（AGENTS.md 要求，config-plane 评估发现的单行欠账）。
- **验收**：同义改写召回 golden 用例 ≥3 例；包含匹配旁路路径单测；215 实弹。
- **量级**：小（一批）。

### R2 MCP server 治理面 conf→DB

- **差距**：唯一「高频+必须 ssh 改文件+重启」的治理面（包声明 server 激活 conf 硬关
  ErrConfDisabled 无写通道；per-server 凭证绑定声明同样不可热改），卡 GitLab 闭环最后一公里。
- **设计**：照 IM 通道/告警路由先例——定义事实源不动（包声明+conf 基座）→ 激活态/绑定态 DB
  覆盖层 → Resync+restageAll 热生效；boot fail-fast（类型未声明即败 `run.go:258-265`）改温和降级+WARN；
  **治理红线：激活=开洞，走表单+确认制，不走 NL 草稿**（nl-draft 只配多字段低危实体）。
- **验收**：控制台开启包声明 server 全链（激活→restage→工具面出现→停用）；conf 覆盖优先级单测。
- **量级**：中（一批）。

### R3 路由双校准 + 误路由可观测

- **差距**：embedding 快层 min_score 缺省 0.5、LLM 置信门槛 0.6（`intent_types.go:15`）均为未校准
  自报值；语义层接管质量只有生产轶事无回归数据。
- **设计**：golden 集上重定两阈值（`bq_eval` 路由判分现成）；**生产路由日志回灌 golden**——
  从 215 路由日志收割分流样本建 golden case 常规化（改词面必跑）；顺带落双轨方案批 A 的
  `intent_routed.track` 字段（误路由率可观测，分界线质量的量化地基）。
- **依赖**：golden 案例量（收割动作本批完成）。
- **量级**：小。

---

## 阶段二 P1（结构性件，按序领号）

### R4 spawn 通用工具（用户拍板纳入，治理化设计）

> 早前双轨方案「明确不做：专家通用 spawn 工具（破坏权限即拓扑）」由用户 2026-10-06 拍板推翻；
> 但**无上限自由扇出**与**「何时派/派几个」完全交给模型**两条维持不做——spawn 在四笼子内做。

- **定位**：新平台原语 `dispatch_agent`（挂受授专家工具面），通用轨 spawn 能力的推广形态。
  分两期：**一期=dispatch_explore**（只读勘探原语，即双轨方案 B2 的受限扇出：2~3 路只读白名单
  勘探专家、成员受限菜单、上限代码钉死）；**二期=拓扑内通用化**（受授专家可 spawn 拓扑允许的
  任意专家，不限只读）。
- **四笼子**（继承双轨方案+spawn 扩展）：
  1. **可 spawn 名单=拓扑裁定**：被 spawn 者在 AgentDef 声明 `spawnable`（或 `spawnable_by`
     白名单），`dispatch/guard.go` 权限即拓扑延伸到 spawn 面；未声明=拒（权限逃逸负例进单测）。
  2. **子工具面=子 AgentDef 自身授权面**：不继承父面、不放大；只读 profile 优先授出。
  3. **预算钉死**：每会话在飞子 agent 上限+spawn 深度上限（一期禁孙辈 spawn）+token 预算走
     预算收敛同源；超限报告显形（对标 ZCode 后台代理 task-notification 形态）。
  4. **接力单源**：结果走 `protocol.Report`/artifacts 分级摘要+120KB 预算（现成，勿另起自然语言
     final message 通道）；spawned/completed 生命周期事件进 eventbus，前端复用勘探子任务卡形状
     （批 C 已落地）+「进行中 spawn」进行式卡。
- **锚点**：`internal/engine/runner/runner.go` buildAgentRunConfig（按 def 现场装配）、
  `internal/engine/scheduler/flows_helpers.go` FanIn、`internal/engine/runner/assemble.go`
  技能钉扎（spawn profile 可钉技能，不违反 engine 不消费技能裁决——经专家载体注入）。
- **依赖**：通用轨 B2 通用顾问专家（seed 只读 profile）先行=一期的宿主。
- **验收**：评估流 golden（「能不能 X」→勘探扇出→聚合报告）；权限负例；预算耗尽路径；
  时间线卡端到端。
- **量级**：中大（一期一批+二期一批）。

### R5 链级条件回边/重试环

- **差距**：链=静态 DAG，无条件回边/失败重试环/动态重规划——LangGraph 2026 核心卖点
  （有限状态机+循环自纠正）；「诊断→修复→复测→不达标再修」现只能靠 needs_followup 开新轮。
- **节奏（先观测后拍板）**：第一步只做 needs_followup 端到端率指标进 overview；数据成立再动第二步。
- **设计（第二步）**：链 when 条件扩展 `action: goto(node)`+全局回边次数上限（conf，缺省 2）；
  回边目标限上游节点（保 DAG 有向性破环）；携带执行建议的回边轮**仍强制过审批门**
  （judgeBlocksAutoExec 语义不破——静态性是安全属性，回边不牺牲它）；chain_resume 机制衔接。
- **拍板点**：needs_followup 率阈值多少值得动（观测后定）。
- **量级**：中。

### R6 观测出口三件（各一小批，可拆散插队）

- **R6a OTel GenAI semconv metrics**：`gen_ai.client.token.usage` 等计数面+metrics 导出器
  （现 `internal/obs/otel.go` 仅 trace OTLP；span 代码路径 scheduler/observe.go 恒走，加面零开销纪律不变）。
- **R6b Langfuse 桥**：优先验证 OTLP 直连（Langfuse 支持 OTLP ingest）——零适配即白捡；
  不行再做 attributes 映射适配器。目标=用户默认问题「能不能接 Langfuse 看」答案是能。
- **R6c 定期在线 eval job**：golden 集 cron 定跑+趋势入库 overview（回归对比曲线）；
  与 R3 的 golden 收割共用 bq_eval 判分。
- **量级**：各小。

### R7 通用轨 B2 + 草稿交接（双轨方案既有序，纳入路线对齐）

- 落地序维持双轨方案拍板序：**A（已含 R3 的 track）→ B2（通用顾问专家=R4 一期宿主）→
  交接（nl-draft 草稿确认回流确定性轨）→ B1（运维域确定性评估链）→ C（UI 形状收尾）**。
- 本路线不再重复展开，见 [[bianque-zcode-dialog-decision-assessment-20261006]] 方案文。

---

## 阶段三 P2（补强件，按需领号）

| # | 件 | 差距要点 | 设计要点 | 量级 |
|---|---|---|---|---|
| R8 | 凭证 OAuth 动态授权 | 凭证全静态实例+token，无 OAuth 流（Composio/Smithery 主流形态），长尾 SaaS 卡 | credentials 扩 `oauth2` 类型（授权码流+刷新+到期审计+前端授权弹窗）；netguard 出站配合；secret 红线不变 | 中 |
| R9 | 消费端 structuredContent 运行时校验 | 工具结构化输出消费端校验留白（批 108 在案） | serverkit 校验器下沉消费端；漂移 WARN 起步不阻断（对齐批 111 口径） | 小 |
| R10 | RAG 混合检索+rerank | 未见 BM25+向量混合与 rerank 面；runbook/告警模板关键词性强收益大；知识分片跨仓挂账（119/120）未清 | 先 grep 核实检索管线现状再设计；混合检索+可选 bge-reranker；分片挂账同批清偿 | 中 |
| R11 | LLM 网关成本路由+prompt 缓存 | governor/breaker/failover 齐（LiteLLM 弹性核心已内嵌），缺成本感知路由与缓存利用 | 档位路由加成本权重；系统段前缀稳定化吃供应商缓存（诊断链 85 次调用收益可观） | 小 |
| R12 | 会话优先级调度/背压 | dispatcher 认领只有量限无优先级——P0 告警与普通巡检同队排队 | 认领 ORDER BY 优先级列；**拍板点：优先级语义**（建议 人工交互 > P0 告警 > 机器巡检/定时）；在飞上限退避 | 小 |
| R13 | prompt injection 检测专项 | 现防线=段头纪律+报告净化器+secret 剥离（纪律性），无检测性防御；通用轨放量前置件 | 工具产出/报告注入特征扫描（指令冒充段头/工具描述仿冒/越权请求），WARN 起步；误报率 golden 必配 | 中 |
| R14 | hub 生态放量 | 治理面领先但真实包≈1——分界自维护前提是包厚 | 内容运营主轴（k8s/监控/CMDB/日志…运维场景收割）；可选件=包签名验签 | 持续 |
| R15 | 生成中 token 快照 | checkpoint 批 133 判不排期 | 维持观察项，无现场压力不动 | — |

---

## 明确不做（维持裁决，勿再评估）

- peer-to-peer 专家自由对话（中心化编排+协议报告是资产）；
- 无上限自由扇出、「何时调技能/派几个」完全交给模型（spawn 的笼子 3/4 就是为这条设的）；
- 全自动 remediation（行业共识红旗，审批链正确）；
- 迁移 LangGraph/Agents SDK 类框架（Go 自研引擎+agentkit 是资产）。

## 批次映射建议（领号时对表）

1. 阶段一：R1、R2、R3 三批（相互独立可乱序）。
2. 阶段二：R7（A→B2→交接）→ R4 一期 → R6a/R6b/R6c（小件插队）→ R5 观测 → R5 回边 → R4 二期。
3. 阶段三：R8/R10 优先（真实闭环需求拉动），其余按现场压力。
