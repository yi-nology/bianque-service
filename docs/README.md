# 扁鹊文档索引（按角色）

> 本仓 `docs/` 的**活文档**索引：按「你是谁、你要干什么」组织，而不是按时间。
> 2026-11-19 文档整理：删掉 7 份已执行完的施工单/旧蓝图（Phase①~④ 计划、
> 控制台前端重构蓝图、专家调度设计、extapi 派发被拒诊断），并清掉全仓悬空引用；
> 台账里的历史路径统一标注「已归档」（原文可在 git 历史查）。
> 根目录另有四份必读：[`../README.md`](../README.md)（上手）、
> [`../CHANGELOG.md`](../CHANGELOG.md)（逐批变更）、[`../BATCHES.md`](../BATCHES.md)（批次台账）、
> [`../bianque-pending.md`](../bianque-pending.md)（未完成项）。

## 目录

- [值班 / 运维（SRE oncall）](#值班--运维sre-oncall)
- [部署与交付](#部署与交付)
- [平台开发（改代码）](#平台开发改代码)
- [产品与商业化](#产品与商业化)
- [进度与台账](#进度与台账)
- [门禁与机器读取件（改前必读）](#门禁与机器读取件改前必读)
- [决策记录与目录件](#决策记录与目录件)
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
| [EXTERNAL_INTEGRATION.md](EXTERNAL_INTEGRATION.md) | 外部接入面：挂件 + REST + Go SDK |

## 平台开发（改代码）

先读 [ENGINEERING.md](ENGINEERING.md)（人读版工程约定），再按需查。

| 文档 | 内容 |
|---|---|
| [ARCHITECTURE.md](ARCHITECTURE.md) | 架构梳理：模块边界与数据流 |
| [CONFIG_REFERENCE.md](CONFIG_REFERENCE.md) | 配置项全集（含缺省值与语义） |
| [PACK_GUIDE.md](PACK_GUIDE.md) | **写领域包**（专家包 / 技能包）的契约 |
| [ROUTING_DESIGN.md](ROUTING_DESIGN.md) | 路由表设计规范：关键词、优先级、置信度、仲裁 |
| [SYSTEM_ONE_TWO_DESIGN.md](SYSTEM_ONE_TWO_DESIGN.md) | **双系统分工契约**：S1（判定，Jev/Laya 等非自回归决策模型）↔ S2（生成，LLM 链）的边界、置信口径、升级/回落规则、逐面归属、标定门禁与分期路线 |
| [CONSOLE_WORKBENCH_DESIGN.md](CONSOLE_WORKBENCH_DESIGN.md) | 控制台工作台（运行面板）设计 |
| [KNOWLEDGE_PLANE_P2_DESIGN_20261008.md](KNOWLEDGE_PLANE_P2_DESIGN_20261008.md) | 知识平面二期：管理面 → 治理闭环 |
| [COMPETENCE_UPLIFT_SPEC.md](COMPETENCE_UPLIFT_SPEC.md) | 能力对标迭代规划（附件/产物/webhook/用量各面 spec，代码注释溯源引用） |
| [KERNEL_DEATHLIST_REVIEW_20261116.md](KERNEL_DEATHLIST_REVIEW_20261116.md) | goagent-kernel 判死清单复审证据表（AGENTS「编排内核外仓」段的判据来源） |
| [BIANQUE_VS_SINGLE_MACHINE_AGENTS.md](BIANQUE_VS_SINGLE_MACHINE_AGENTS.md) | **单机 Agent 对照**：分布式四机制与双路回落条件（架构汇报配套） |
| [reports/](reports/) | **五份取证汇报**：三框架调用关系 / 语义识别与意图路由 / 置信度 / 工具调用 / 多专家决策共识 |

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

## 门禁与机器读取件（改前必读）

**这些文件被脚本/工具直接读取，删改会让门禁变红或工具失效。**
改内容前先看读它的那个脚本在判什么。

| 文件 | 谁读它 | 判什么 |
|---|---|---|
| [architecture-policy.yaml](architecture-policy.yaml) | `make architecture-check`（harness archcheck） | 模块清单 / 依赖方向 / 禁入规则 |
| [ALERT_RULES.md](ALERT_RULES.md) | `scripts/check-alert-metrics.sh` | 告警表达式里的指标名必须在代码里存在 |
| [CONFIG_REFERENCE.md](CONFIG_REFERENCE.md) | `scripts/check-deploy-preflight.sh` 等 | 配置项与代码结构体对齐 |
| [PRODUCT_EVOLUTION_20261020.md](PRODUCT_EVOLUTION_20261020.md) | `scripts/check-ledger-sections.sh` | §8.N 段号连续无缺口 |
| [EVENT_PAYLOAD_ALLOWLIST.txt](EVENT_PAYLOAD_ALLOWLIST.txt) | 事件面门禁 | 事件 payload 键白名单 |
| [PKGCOV_NO_TEST.txt](PKGCOV_NO_TEST.txt) | `scripts/check-pkg-coverage.sh` | 豁免「无测试」的包清单 |
| [pkgcov.baseline.tsv](pkgcov.baseline.tsv) | `scripts/check-pkg-coverage.sh` | 覆盖率 ratchet 基线 |
| [VULN_ALLOWLIST.txt](VULN_ALLOWLIST.txt) | `scripts/check-vuln.sh` | 漏洞扫描豁免登记 |
| [ci-modes.tsv](ci-modes.tsv) | `scripts/check-ci-modes.sh` | CI 模式清单 |
| [prompt-budget.tsv](prompt-budget.tsv) | `internal/tooling/promptsurface` | 提示词预算基线 |
| [write-owners.yaml](write-owners.yaml) | write-owner 门禁 | 表/字段的写者单源登记 |
| [superpowers/specs/2026-10-07-promotion-channel-generalexec-design.md](superpowers/specs/2026-10-07-promotion-channel-generalexec-design.md) | `scripts/e2e-acceptance.sh` | e2e 段契约锚点 |

### 前端判据随代码迁走（批六四六拆仓）

前端派生逻辑单源门禁与其豁免 ratchet 清单随前端代码迁至 **bianque-frontend** 仓
（`scripts/check-legacy-projection-paths.sh` + `docs/LEGACY_PROJECTION_ALLOWLIST.txt`）——
本仓 Makefile 对应目标为占位回显，**不执行**该判据；本仓原脚本副本已删（其判定面
`web/src` 随拆仓迁走，留着只会让人误以为门禁在本仓）。

★ 豁免清单必须与判定它的门禁**同仓**：清单留在本仓而门禁在前端仓 ⇒ 门禁读不到 ⇒
未来新增的豁免被静默放过，ratchet 形同虚设。

## 决策记录与目录件

| 位置 | 内容 |
|---|---|
| [decisions/](decisions/) | ADR 决策档（取舍不落档 = 半年后翻三个 commit 才拼出答案） |
| [governance/](governance/) | 四个 manager 工具（file/config/package/system）的治理评审与上线前置 |
| [examples/](examples/) | 示例：自动化后置健康检查、k8s 包骨架（`docs/examples/k8s-pack-skeleton/`） |
| [superpowers/specs/](superpowers/specs/) | 在册设计 spec（会话页重构 / 后端对齐 / 工作流自动化 / IM 通道等） |

## 不在 docs/ 下的必读

| 文件 | 内容 |
|---|---|
| [../README.md](../README.md) | 上手、快速开始、API 速览、自助排障 |
| [../AGENTS.md](../AGENTS.md) | 纪律与教训（**先读 [ENGINEERING.md](ENGINEERING.md) 导览再进**） |
| [../BATCHES.md](../BATCHES.md) | 批次台账 |
| [../bianque-pending.md](../bianque-pending.md) | 未完成项清单（P0/P1 分级） |
| [../oss-sync-policy.yaml](../oss-sync-policy.yaml) | 开源出口同步策略单源（`internal/tooling/ossync` 消费） |
