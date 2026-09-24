# 专家调度优化设计（提案待拍板）

> 状态：**已拍板全量实施**（2026-09-24，用户「全部都做」）。阶段一 6a2c287（策略数据化
> /改派泛化/能力画像/交接结构化）、阶段二 7645f93（合议泛化+Supervisor-lite，conf
> scheduler.supervisor_enabled 门控缺省关）、阶段三（能力画像调度落用 + A2A 出向适配器
> tools/servers/a2ax + bq-markettool a2a-import）。A2A 仅非流式最小闭环（card+
> message/send），流式/推送按真需求另立。意图驱动创建落地后（目标确认/意图补全，见
> git log 01cc857..b91f1e1），用户诉求的下一环即「意图定了之后，专家怎么被调度」。
> 本文盘现状、对市面主流、给分阶段方案与决策点；未拍板前不动代码。

## 1. 现状盘点（调度面事实，file:line）

| 能力 | 现状 | 位置 |
|---|---|---|
| 意图→专家选路 | 词表三层匹配（P1-P6 关键词/症状/LLM 语义）+ 消歧 + 概念守卫 | intent.go classifyAll |
| 直派 | 单 agent 直派（simpleAgentFlow） | flows.go:19 |
| 确定性编排 | 故障链（诊断→方案→执行）、巡检域扇出、包声明链、健康检查 | flows.go:28/367 |
| 专家粘性 | PinnedExpert 锚点 + 出域判定 + 集群粘死 | scheduler.go classifyFor/updatePinned |
| 失败改派 | 粘性失败→同 route_group 兄弟改派**一次**（a 方案），二次失败即终态 | steps.go:57/303 |
| 结论合议 | 多源低置信分裂 → judge 校准（conf verdict_judge.enabled 门控，故障链/健康检查已接） | verdict_flow |
| 交接载荷 | **裸 flowInput 字符串**（标准化段/历史摘要文本拼接，rawInput hash 作断点身份） | flows.go:377 |
| 预算治理 | MaxAutoContinues 轮数 + SessionTokenBudget 累计 token + 会话级超时 | scheduler.go:92-98 |
| 插拔治理 | Plugboard 启停 + stub 禁路由 + 插拔闸门（澄清衔接同样受闸） | agents/plugboard |
| 观测 | 决策树 trace/llm_usage/step_finished 全留痕 | obs 面 |

**一句话定性**： bianque 已有「确定性 SOP 流水线 + 单专家直派 + 粘性容错」，
= CrewAI sequential + handoff-lite 的 Go 内嵌版；缺的是**结构化交接、可配置调度策略、
失败后重规划（supervisor）、泛化合议、能力画像调度**。

## 2. 市面主流方案盘点（2026-09 调研）

| 模式 | 代表 | 核心机制 | 适用 |
|---|---|---|---|
| Supervisor | LangGraph Supervisor 库 | 中枢 agent 用工具调用法把任务派给子专家，可回收再派 | 任务边界模糊、需重规划 |
| Handoff | OpenAI Agents SDK | 专家间直接移交控制权（transfer as tool），SDK 管护栏/会话 | 轻量、边界清晰的多专家 |
| Ledger 编排 | MS Magentic-One | Orchestrator 维护 Task Ledger（事实/猜测/计划）+ Progress Ledger（卡滞检测→重规划）；消融实验：去 ledger 掉 ~31% | 计划未知、需动态重规划 |
| 层级委派 | CrewAI hierarchical | manager 逐任务决定委派或追问 | 角色固定、经理只协调 |
| SOP 流水线 | CrewAI sequential / 各家 workflow | 固定节点顺序 | **可预测流程（bianque 故障链即此类）** |
| 重试策略共识 | Towards AI / naitive.cloud | 瞬态错误（429/503/超时）重试+退避；400/401/权限类**不重试**；跨 agent 统一策略，否则「在接缝处失败」 | 一切生产 agent |
| 交接载荷共识 | xtrace/DeepLake/augmentcode | 交接失败主因=丢决策/丢证据/上下文塞爆（context collapse）；要结构化、最小充分 | 一切多专家系统 |
| 联邦协议 | A2A（Linux 基金会 AAIF，150+ 组织） | 分层互补：MCP 管 Agent↔工具，A2A 管 Agent↔Agent | 外部专家/跨系统联邦 |

**2026 共识一句话**：可预测流程用 SOP 流水线（便宜可靠）；计划未知才上 supervisor/ledger
（贵且难调试）；交接载荷结构化与统一重试策略是所有模式的前置基建；A2A 是联邦远期标准。

## 3. 差距分析（现状 vs 主流）

| 维度 | 主流做法 | bianque 现状 | 差距 |
|---|---|---|---|
| 交接载荷 | 结构化最小充分（决策+证据+槽位） | flowInput 字符串拼接 | **高**：下游专家只见拼接文本，槽位证据（target_kind/standard_symptom）未结构化下发 |
| 重试/改派策略 | 数据化、分错误类别、统一跨 agent | 硬编码「同域一次」 | **高**：不可配置、不分类别、跨域不兜 |
| 重规划 | supervisor/ledger 卡滞检测 | 无（AutoContinues 固定轮数续跑） | 中：开放型会话无重规划 |
| 合议 | 评估者泛化 | 故障链/健康检查已接，多源直派未接 | 中 |
| 调度画像 | 按历史成功率/成本选家 | 无（纯词表/语义匹配） | 低（有数据基础：bq_case_step+usage） |
| 联邦 | A2A | 无 | 远期 |

## 4. 方案（三阶段，每阶段独立可交付可回退）

### 阶段一：调度基建确定性补齐（建议 1 批，低风险）

1. **交接载荷结构化（DispatchContext）**：新类型承载 {症状槽(target_kind/standard/plan)、
   目标端点、标准术语集、历史摘要、上游结论摘要}；flows 下发时随 flowInput 原文**追加结构段**
   （不替换，向后兼容），专家 prompt 模板声明消费。解决「交接丢槽位证据」。
2. **调度策略数据化**：agent.yaml 增可选 `dispatch:` 段（改派次数/是否跨域/重试错误类别
   瞬态白名单/并行度上限），包缺省→_shared 缺省→conf 三级回落。把「同域一次」变成数据。
3. **改派策略泛化**：同域 N 次（可配，缺省维持 1）+ 瞬态错误（超时/5xx）允许跨域兜一次 +
   权限类错误不重试（直接终态）——对齐主流重试共识。
4. **验收**：单测（策略三级回落/错误分类）+ e2e 断言（改派次数随配置变化）。

### 阶段二：Supervisor-lite（建议 1-2 批，门控灰度）

1. **LLM 调度员（仅开放型会话启用）**：多轮目标驻留/多源故障会话在每轮收尾时，由调度员
   以结构化 Progress Ledger（=现状 compact 摘要+todo 面，不新表）做四选一决策：
   续当前专家 / 改派（给理由）/ 升级合议 / 建议结束。决策留 trace 与审计，与 AutoContinues
   预算双闸。**不碰确定性链**——故障链/巡检流水线保持 SOP（这是 bianque 的可靠性地基）。
2. **合议泛化**：多源直派低置信场景复用 judge（门控同现状），不只限链内。
3. **验收**：沙盘对比（有/无调度员的收敛轮数与改派正确率）+ 金标准 eval 跑分对照基线。

### 阶段三：画像调度与联邦（远期，另立 spec）

1. **能力画像**：bq_case_step+usage 聚合各专家（成功率/均值延迟/均次成本），路由同级冲突
   时画像优先（数据已有，零采集成本）。
2. **A2A 出向适配器**：外部 agent 作为「专家」接入 pack 体系（agent card → expert manifest
   映射），复用插拔/审计/闸门——等 A2A Go 生态成熟再动。

### 明确不做

- **不引第三方编排运行时**（LangGraph/CrewAI 均为 Python 生态；bianque 是 Go 内嵌引擎，
  借鉴模式、不引运行时——与「通用件沉淀 agentkit」的既定裁决一致）。
- 不做全自主 agent 群聊（AutoGen group chat 形态）：运维场景审计与确定性要求优先。

## 5. 决策点（请拍板）

1. **阶段一四件是否全做**（建议：全做，均为确定性改造，e2e 可锁）。
2. **Supervisor-lite 是否立项**（建议：立项但门控灰度，仅开放型会话；确定性链不碰）。
3. **改派缺省档**：维持「同域一次」为缺省、新策略仅数据可配？还是缺省放宽为「同域 2 次」？
   （建议：缺省不变，行为变更走配置——存量用户零感知。）
4. **A2A 是否挂账**（建议：挂账远期，不排期）。
