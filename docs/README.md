# 扁鹊文档索引（按角色）

> 本仓 `docs/` 的**活文档**索引：按「你是谁、你要干什么」组织，而不是按时间。
> 历史调研/评估/施工单已清理（git 历史可查）。
> 根目录另有三份必读：[`../README.md`](../README.md)（上手）、
> [`../CHANGELOG.md`](../CHANGELOG.md)（逐批变更）、[`../BATCHES.md`](../BATCHES.md)（批次台账）。

## 目录

- [值班 / 运维（SRE oncall）](#值班--运维sre-oncall)
- [部署与交付](#部署与交付)
- [平台开发（改代码）](#平台开发改代码)
- [产品与商业化](#产品与商业化)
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
| [CREDENTIALS_GUIDE.md](CREDENTIALS_GUIDE.md) | 凭证平面：怎么配、改完何时生效（ssh 免重启 / kubeconfig 需重启） |

## 部署与交付

| 文档 | 内容 |
|---|---|
| [../DEPLOY.md](../DEPLOY.md) | 部署形态（standalone / cluster）、目录约定、compose 与 k8s |
| [SCALE_DESIGN.md](SCALE_DESIGN.md) | 水平扩展就绪度：哪些面已可多副本、哪些还没 |
| [CONTROL_PLANE_LEADER.md](CONTROL_PLANE_LEADER.md) | 多副本下的控制面单例化（全局作业只让 leader 跑） |
| [PLUGIN_CONTAINER_SPEC.md](PLUGIN_CONTAINER_SPEC.md) | 技能 / 插件 / MCP 的容器模型 |
| [OO_DEVOPS_MIGRATION_RUNBOOK.md](OO_DEVOPS_MIGRATION_RUNBOOK.md) | oo-devops 迁 hub 的迁移流程（已执行） |
| [LICENSE.md](LICENSE.md) | 私有化授权机制：签发、校验、档位与到期行为 |
| [MCP_REMOTE.md](MCP_REMOTE.md) | 远程 MCP 接入（url / headers） |

## 平台开发（改代码）

先读 [ENGINEERING.md](ENGINEERING.md)（人读版工程约定），再按需查。

| 文档 | 内容 |
|---|---|
| [ARCHITECTURE.md](ARCHITECTURE.md) | 架构梳理：模块边界与数据流 |
| [PACK_GUIDE.md](PACK_GUIDE.md) | **写领域包**（专家包 / 技能包）的契约 |
| [ROUTING_DESIGN.md](ROUTING_DESIGN.md) | 路由表设计规范：关键词、优先级、置信度、仲裁 |
| [SYSTEM_ONE_TWO_DESIGN.md](SYSTEM_ONE_TWO_DESIGN.md) | **双系统分工契约**：S1（判定，Jev/Laya 等非自回归决策模型）↔ S2（生成，LLM 链）的边界、置信口径、升级/回落规则、逐面归属、标定门禁与分期路线 |
| [FRONTEND_DESIGN.md](FRONTEND_DESIGN.md) | Web 控制台重构蓝图 |
| [CONSOLE_WORKBENCH_DESIGN.md](CONSOLE_WORKBENCH_DESIGN.md) | 控制台工作台（运行面板）设计 |
| [EXPERT_DISPATCH_DESIGN.md](EXPERT_DISPATCH_DESIGN.md) | 专家派发与交接设计 |
| [KNOWLEDGE_PLANE_P2_DESIGN_20261008.md](KNOWLEDGE_PLANE_P2_DESIGN_20261008.md) | 知识平面二期：管理面 → 治理闭环 |
| [COMPETENCE_UPLIFT_SPEC.md](COMPETENCE_UPLIFT_SPEC.md) | 能力对标迭代规划（附件/产物/webhook/用量各面 spec，代码注释溯源引用） |

## 产品与商业化

| 文档 | 内容 |
|---|---|
| [SYSTEM_INTRO.md](SYSTEM_INTRO.md) | 系统介绍（演讲版）：扁鹊是什么、怎么卖 |
| [PRODUCT_EVOLUTION_20261020.md](PRODUCT_EVOLUTION_20261020.md) | **产品演进设计**（易用性 / 商业性 / 运维三维审视 + 迭代路线图 + 逐轮进展台账；`check-ledger-sections.sh` 门禁输入） |
| [AGENT_OSS_GAP_ROADMAP_20261006.md](AGENT_OSS_GAP_ROADMAP_20261006.md) | 对话 Agent 能力路线图 |
| [RAG_ASSESSMENT_20261008.md](RAG_ASSESSMENT_20261008.md) | RAG 现状评估与行业对标 |

## 进度与台账

| 文档 | 内容 |
|---|---|
| [DONE_CHECKLIST.md](DONE_CHECKLIST.md) | 完成度检查清单（功能是否可用、验收在哪） |
| [../CHANGELOG.md](../CHANGELOG.md) | 逐批变更（Keep a Changelog 格式，日期倒序） |
| [../BATCHES.md](../BATCHES.md) | 批次号台账（并行会话共用 master，开新批次先领号） |
| [../AGENTS.md](../AGENTS.md) | **工程纪律与实弹教训**（现场记录；`docs/ENGINEERING.md` 是它的导览） |
| [architecture-policy.yaml](architecture-policy.yaml) | 架构治理策略（模块清单 / 依赖方向 / 禁入规则，**可执行**） |

## 不在 docs/ 下的必读

| 文件 | 内容 |
|---|---|
| [../README.md](../README.md) | 上手、快速开始、API 速览、自助排障 |
| [../AGENTS.md](../AGENTS.md) | 纪律与教训（**先读 [ENGINEERING.md](ENGINEERING.md) 导览再进**） |
| [../BATCHES.md](../BATCHES.md) | 批次台账 |
| [../bianque-pending.md](../bianque-pending.md) | 未完成项清单（P0/P1 分级） |