# 扁鹊文档索引（按角色）

> 本仓 `docs/` 有 50+ 篇文档。**按「你是谁、你要干什么」索引**，而不是按时间。
> 根目录另有三份必读：[`../README.md`](../README.md)（上手）、
> [`../CHANGELOG.md`](../CHANGELOG.md)（逐批变更）、[`../BATCHES.md`](../BATCHES.md)（批次台账）。

## 目录

- [值班 / 运维（SRE oncall）](#值班--运维sre-oncall)
- [部署与交付](#部署与交付)
- [平台开发（改代码）](#平台开发改代码)
- [产品与商业化](#产品与商业化)
- [研究与对标](#研究与对标)
- [进度与台账](#进度与台账)
- [不在 docs/ 下的必读](#不在-docs-下的必读)

---

## 值班 / 运维（SRE oncall）

出故障时按这个顺序读。

| 文档 | 什么时候看 |
|---|---|
| [ALERT_RULES.md](ALERT_RULES.md) | 告警规则包：每条告警的表达式、指标名、严重级、处置入口 |
| [OBSERVABILITY_RUNBOOK.md](OBSERVABILITY_RUNBOOK.md) | 观测面整体（Langfuse / OTel / Jaeger 三条出口） |
| [OBSERVABILITY_EXIT_20261006.md](OBSERVABILITY_EXIT_20261006.md) | 观测出口缺失时看：哪条链路该通到哪、没通怎么查 |
| [BACKUP_DR_RUNBOOK.md](BACKUP_DR_RUNBOOK.md) | 备份与灾难恢复：备份在哪、恢复演练怎么做 |
| [UPGRADE_ROLLBACK_RUNBOOK.md](UPGRADE_ROLLBACK_RUNBOOK.md) | 发版与回滚：滚动升级承诺、按形态二分 |
| [KEY_ROTATION_RUNBOOK.md](KEY_ROTATION_RUNBOOK.md) | 凭证主密钥轮换 |
| [EMBEDDING_RUNBOOK.md](EMBEDDING_RUNBOOK.md) | 语义路由层（embedding）运维 |
| [SIEM_FORWARDING.md](SIEM_FORWARDING.md) | 审计外发到 SIEM：配置、去重语义、失败重试 |
| [CONTROL_PLANE_LEADER.md](CONTROL_PLANE_LEADER.md) | **多副本部署**：谁在跑控制面作业、怎么查当前 leader |
| [DIAG_DOCKER_E2E_20261020.md](DIAG_DOCKER_E2E_20261020.md) | 诊断链路在真实容器主机的实测记录（排障时看形态对不对） |
| [CREDENTIALS_GUIDE.md](CREDENTIALS_GUIDE.md) | 凭证平面：怎么配、改完何时生效（ssh 免重启 / kubeconfig 需重启） |

## 部署与交付

| 文档 | 内容 |
|---|---|
| [../DEPLOY.md](../DEPLOY.md) | 部署形态（standalone / cluster）、目录约定、compose 与 k8s |
| [SCALE_DESIGN.md](SCALE_DESIGN.md) | 水平扩展就绪度：哪些面已可多副本、哪些还没 |
| [CONTROL_PLANE_LEADER.md](CONTROL_PLANE_LEADER.md) | 多副本下的控制面单例化（全局作业只让 leader 跑） |
| [PLUGIN_CONTAINER_SPEC.md](PLUGIN_CONTAINER_SPEC.md) | 技能 / 插件 / MCP 的容器模型 |
| [OO_DEVOPS_MIGRATION_RUNBOOK.md](OO_DEVOPS_MIGRATION_RUNBOOK.md) | oo-devops 迁 hub 的迁移流程（已执行） |
| [OPS_N8N_ACL_20261005.md](OPS_N8N_ACL_20261005.md) | n8n 数据源不可达的网络归因材料 |
| [LICENSE.md](LICENSE.md) | 私有化授权机制：签发、校验、档位与到期行为 |
| [MCP_REMOTE.md](MCP_REMOTE.md) | 远程 MCP 接入（url / headers） |

## 平台开发（改代码）

先读 [ENGINEERING.md](ENGINEERING.md)（人读版工程约定），再按需查。

| 文档 | 内容 |
|---|---|
| [ARCHITECTURE.md](ARCHITECTURE.md) | 架构梳理：模块边界与数据流 |
| [ARCHITECTURE_REVIEW_20261017.md](ARCHITECTURE_REVIEW_20261017.md) | 架构深度评估（找问题用） |
| [HARNESS_MEMORY_COMPOSITION_20261020.md](HARNESS_MEMORY_COMPOSITION_20261020.md) | **两个内核的配合面**（agent-harness × agent-memory）：平级关系、已接/未接的包、单入口门禁、接入清单 |
| [PACK_GUIDE.md](PACK_GUIDE.md) | **写领域包**（专家包 / 技能包）的契约 |
| [ROUTING_DESIGN.md](ROUTING_DESIGN.md) | 路由表设计规范：关键词、优先级、置信度、仲裁 |
| [SYSTEM_ONE_TWO_DESIGN.md](SYSTEM_ONE_TWO_DESIGN.md) | **双系统分工契约**：S1（判定，Jev/Laya 等非自回归决策模型）↔ S2（生成，LLM 链）的边界、置信口径、升级/回落规则、逐面归属、标定门禁与分期路线 |
| [TOOL_PERMISSION_AUDIT_20261010.md](TOOL_PERMISSION_AUDIT_20261010.md) | 工具权限标注与 Linux 能力专家审计 |
| [MCP_UPLIFT_DESIGN.md](MCP_UPLIFT_DESIGN.md) | MCP 面改进设计（A/B/C 已全量实施） |
| [PTC_RUNTIME_DESIGN_20261011.md](PTC_RUNTIME_DESIGN_20261011.md) | 程序化工具编排（PTC）设计 |
| [FRONTEND_DESIGN.md](FRONTEND_DESIGN.md) | Web 控制台重构蓝图 |
| [KNOWLEDGE_PLANE_P2_DESIGN_20261008.md](KNOWLEDGE_PLANE_P2_DESIGN_20261008.md) | 知识平面二期：管理面 → 治理闭环 |
| [CONVERSATION_UPLIFT_SPEC.md](CONVERSATION_UPLIFT_SPEC.md) | 对话引擎改进规划（对标 ZCode） |
| [COMPETENCE_UPLIFT_SPEC.md](COMPETENCE_UPLIFT_SPEC.md) | 能力对标迭代规划 |
| [TEAM_SCOPE_PLAN_20261003.md](TEAM_SCOPE_PLAN_20261003.md) | 团队能力深化规划 |

## 产品与商业化

| 文档 | 内容 |
|---|---|
| [PRODUCT_EVOLUTION_20261020.md](PRODUCT_EVOLUTION_20261020.md) | **产品演进设计**（易用性 / 商业性 / 运维三维审视 + 迭代路线图 + 逐轮进展台账） |
| [SYSTEM_INTRO.md](SYSTEM_INTRO.md) | 系统介绍（演讲版）：扁鹊是什么、怎么卖 |
| [OPEN_SOURCE_GAP_20261002.md](OPEN_SOURCE_GAP_20261002.md) | vs 开源同类项目的差距分析 |
| [AGENT_OSS_GAP_ROADMAP_20261006.md](AGENT_OSS_GAP_ROADMAP_20261006.md) | 对话 Agent 能力路线图 |
| [RAG_ASSESSMENT_20261008.md](RAG_ASSESSMENT_20261008.md) | RAG 现状评估与行业对标 |

## 研究与对标

| 文档 | 内容 |
|---|---|
| [OCTOP_RESEARCH.md](OCTOP_RESEARCH.md) | Octop（腾讯云）调研 |
| [OPENOCTA_RESEARCH.md](OPENOCTA_RESEARCH.md) | OpenOcta（八爪鱼）调研 |
| [ZCODE_RESEARCH.md](ZCODE_RESEARCH.md) | ZCode 对话中断/续接/思考的实现原理 |
| [ZCODE_WAVE2_SPEC.md](ZCODE_WAVE2_SPEC.md) | 跨轮上下文记忆面（ZCode 对标第二波） |
| [BENCHMARK_RENOVATION.md](BENCHMARK_RENOVATION.md) | 对标改造清单 |

## 进度与台账

| 文档 | 内容 |
|---|---|
| [DONE_CHECKLIST.md](DONE_CHECKLIST.md) | 完成度检查清单（功能是否可用、验收在哪） |
| [../CHANGELOG.md](../CHANGELOG.md) | 逐批变更（Keep a Changelog 格式，日期倒序） |
| [../BATCHES.md](../BATCHES.md) | 批次号台账（并行会话共用 master，开新批次先领号） |
| [../AGENTS.md](../AGENTS.md) | **工程纪律与实弹教训**（900 行现场记录；`docs/ENGINEERING.md` 是它的导览） |
| [architecture-policy.yaml](architecture-policy.yaml) | 架构治理策略（模块清单 / 依赖方向 / 禁入规则，**可执行**） |

## 不在 docs/ 下的必读

| 文件 | 内容 |
|---|---|
| [../README.md](../README.md) | 上手、快速开始、API 速览、自助排障 |
| [../AGENTS.md](../AGENTS.md) | 纪律与教训（**先读 [ENGINEERING.md](ENGINEERING.md) 导览再进**） |
| [../BATCHES.md](../BATCHES.md) | 批次台账 |
| [../bianque-pending.md](../bianque-pending.md) | 未完成项清单（P0/P1 分级） |
