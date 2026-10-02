# 扁鹊 vs 开源同类项目差距分析（2026-10-02）

全网对标调研：三圈层约 20 个开源项目（AIOps/AI SRE 同赛道、通用 LLM Agent 平台、国产运维开源），
叠加既有源码级调研（Octop `docs/OCTOP_RESEARCH.md`、CubePlex 2026-10-01）与 2026-09-18 差距清单清账结果。
本文只收**当前仍然成立**的差距——09-18 清单中生态分发/插件市场/IM 入站/附件/Artifacts/通用
webhook/Helm/模型策略+token 预算等已在批次 53~89 落地，不再列。

## 0. 结论速览

扁鹊在「LLM 诊断链治理」维度（审批闸门/断点续跑/dry-run/成本台账/契约血缘/e2e 纪律）领先本次对标的
**所有**开源项目；但在运维平台的另一半——**数据面（遥测接入）、组织面（SSO/多租户/RBAC）、
闭环面（修复执行）**——落后成熟开源 1~2 个身位。数据面是「名不副实」级缺口：全部运维向竞品都以
观测数据为诊断输入，扁鹊是其中唯一零遥测的。

## 1. 对标对象总览

| 圈层 | 项目 | 星级(约) | 现状 | 一句话定位 |
|---|---|---|---|---|
| AI SRE | k8sgpt-ai/k8sgpt | 8.2k | CNCF，活跃 | 确定性 analyzer 扫集群 + LLM 解释 |
| AI SRE | HolmesGPT/holmesgpt | 3.5k | CNCF「SRE Agent」，极活跃 | agentic loop 查 30+ 数据源做 RCA，可开 PR 修复 |
| AI SRE | keephq/keep | 12.4k | CNCF，活跃 | 告警单屏/去重/关联/富化 + workflow 引擎 |
| AI SRE | Robusta-dev/robusta | 3.1k | 重定位为 Classic | 告警富化 + self-healing playbook |
| Agent 框架 | kagent-dev/kagent | 3.9k | CNCF，v1.0-alpha | K8s 原生 agent 框架：Agent=CRD、checkpoint/fork、A2A |
| AI SRE | kubeshop/botkube | 2.3k | **弃维护近两年，商业版 EOL** | 纯 IM chatops 前车之鉴 |
| AI SRE | nudgebee/nudgebee | ~400 | 活跃，BSL 1.1 | SRE copilot：观测摄取+FinOps+Temporal 工作流 |
| AI SRE | incidentfox | ~655 | 2026-03 后失速 | IM 为家：告警关联 3 层分析 + RAPTOR RAG |
| 国内 | aiyiyi121/sxdevops | 小 | 活跃 | 「带底盘的智能运维 Agent」：可观测+任务+工单+容器 |
| 通用 | langgenius/dify | 145k | 活跃 | 画布工作流+插件市场+企业 SSO |
| 通用 | infiniflow/ragflow | 55k | 活跃 | 深度文档理解 RAG + 知识编译（文档→Skills） |
| 通用 | n8n | 130k | 活跃 | 422+ 集成 + AI 工作流评测工具链 |
| 通用 | coze-dev/coze-studio | 15k | 活跃，**Go+React 同栈** | 低代码 Agent/工作流 + Coze Loop 评测观测 |
| 通用 | 1Panel-dev/MaxKB | 15k | 活跃 | 知识库问答+双向 MCP；曾曝 MCP 越权 CVE-2026-77518 |
| 通用 | dataelement/bisheng | 8.5k | 活跃 | 企业级：**开源即含复杂 RBAC+SSO** |
| 国产运维 | TencentBlueKing 蓝鲸 | 数千/仓 | 腾讯官方持续 | CMDB→作业→标准运维→bk-monitor→故障自愈全底盘；新线 BlueKing Lite |
| 国产运维 | WeOps-Lab/OpsPilot | 数百 | 中小活跃 | 知识库+技能托管编排+多渠道，与扁鹊同构度高的直接竞品 |
| 国产运维 | chaterm/Chaterm | 数千 | 上升期 | AI 原生运维终端（运维版 Cursor），SSH 层与扁鹊重叠 |

## 2. 扁鹊当前基线（盘点确认）

多专家领域包+市场（211 SKILL.md、OpenOcta 三注册表、seed 单源+pack-lint 门禁）；诊断链 v2
（DAG/锚点断点续跑/审批 deny-by-default/dry-run 三重门/合议层）；MCP 出向（含 OAuth）+ 告警
Alertmanager 兼容 webhook（幂等/风暴合并/链路由/回写）+ 通用 webhook 事件源 + 飞书 WS 入站
（含群聊）+ 附件/版本化 Artifacts；分层记忆（原子/召回/蒸馏/主题页）；RAG 经 `tools/servers/kbx`
（缺省 local TF-IDF，Milvus 可选，`internal/conf/config.go:139`）；SSE 思维流+token 成本台账+
模型定价+用户 token 预算；凭证平面（密钥不进 LLM）+netguard SSRF+审计；cron|run_at 自动化
（`internal/service/automation_svc.go:130`）+ 匿名/用户双层日限额；Helm chart（批次八十八）；
e2e 85 段 600+ 断言 + 金标准评测 + architecture-check 可执行门禁。

## 3. 差距清单

### P0 —— 挡企业落地/名不副实级

**G1 遥测数据面：零原生接入（最大鸿沟）**
- 现状：唯一数据入口是告警 webhook 与主动取证（SSH/kubectl/ask-ops）；datasources 仅
  Prometheus/Alertmanager/Nightingale 三只读查询工具（经 MCP 渲染，非一等数据源）；无 Loki/ES
  原生客户端、无 Trace。
- 对手：HolmesGPT 30+ toolset、Keep 100+ provider、k8sgpt 20+ analyzer、蓝鲸 bk-monitor 多源采集、
  Coroot eBPF——**没有一家像扁鹊这样零遥测**。
- 动作：①Prometheus/Loki/ES 三个查询 toolset（走 tools/servers MCP 形态，现有架构直接承载；
  k8sgpt/holmesgpt 的 toolset 本身可经 MCP 挂进来）；②告警降噪关联层（已有风暴合并，补
  时间+拓扑+语义关联——Keep/incidentfox 证明此层缺失则告警风暴淹没诊断链）。

**G2 组织面：SSO/OIDC/LDAP + 多租户/团队 + 细粒度 RBAC**
- 现状：本地用户名密码 JWT，角色仅 admin/user/anonymous 三态；无 org/team/tenant 字段；
  专家/知识库/凭证全局共享。
- 对手：毕昇**开源即含**复杂 RBAC+SSO；Dify/n8n/MaxKB 全部内建 workspace+SSO；CubePlex
  org/workspace/成员三层+凭证三档作用域。
- 动作：OIDC 登录先行（自托管交付刚需），团队/工作区隔离随后（专家/知识库/凭证按团队作用域）。

**G3 修复闭环：半步之遥**
- 现状：审批通过→人工执行；automation 明文「不提供绕过审批的通道」。审批闸门+断点续跑+dry-run
  恰是闭环最缺的安全底座，但底座之上的「成环」没做。
- 对手：HolmesGPT 接 GitHub MCP 开 PR 修复、robusta self-healing playbook、蓝鲸故障自愈、
  Kubernaut「调查→选工作流→执行」。
- 动作：审批通过→受限自动执行→事后验证（前后快照已有）→结果回写事件/告警。先只读后写，
  复用现有审批链零新增旁路——这是扁鹊最该做且竞品做不了那么安全的闭环。

### P1 —— 竞争力代差

**G4 上下文/token 预算治理工程化**：ask-ops 有 1MB 缓冲上界与输出预算，但缺全链 per-tool 内存
限额、大结果流式落盘（holmesgpt）、智能日志采样（incidentfox「先统计后定向采样」）。接真实
日志后（G1）此项立即变成硬需求。

**G5 评测平台化**：golden 评测（20 工单）是脚本资产；n8n evals/Coze Loop 把评测做成产品能力
（回归对比/提示漂移检测/模型间对比/成本-质量曲线）。扁鹊 token 台账可直接复用作成本轴。

**G6 MCP 双向之 Server 形态**：k8sgpt `serve --mcp`、MaxKB/RAGFlow 双向、kagent A2A 已是标配；
扁鹊只有 client 方向。补 MCP Server 后诊断链可被 IDE/IM/外部平台编排。沿用「缺省硬关」纪律
（MaxKB 越权 CVE-2026-77518 是反例教材）。

**G7 K8s 原生声明式深化**：Helm 已有；kagent 把 Agent/模板/模型配置全 CRD 化（GitOps 友好）+
checkpoint/fork。扁鹊专家/技能是自研目录+seed 同步，可渐进：专家包→ConfigMap/CRD 渲染。

**G8 双向工单/ITSM**：告警 callback 回写已有；Jira/ServiceNow/PagerDuty 双向（取单+回写结论）
全竞品标配、扁鹊无。

### P2 —— 生态广度（按定位取舍）

- **G9 集成广度**：3 datasources vs 55 toolset/100+ provider/422 集成。不必追平，挑高频
  （云厂商凭证/对象存储/CDN）即可。
- **G10 IM 通道广度**：wecom/dingtalk 入站标注 Phase④ 未落地（`internal/conf/config.go:286`）；
  CubePlex 6 平台。注意 botkube 教训：通道价值必须绑诊断闭环，不做纯转发。
- **G11 远程技能注册表**：hub seed-sync 是离线单源；CubePlex 支持 GitHub 在线安装+
  skills-lock.json 哈希钉版——哈希钉版可直接借给 seed-sync 做完整性校验。
- **G12 沙箱/浏览器/文档解析**：无容器化代码执行沙箱、无 Playwright、无 docling 级解析
  （CubePlex/NudgeBee/RAGFlow 有）。扁鹊执行面=目标机，本地沙箱需求弱，但文档解析影响知识库摄入。
- **G13 RAG 深度**：缺省 TF-IDF 够用但朴素；RAGFlow 55k★ 的深度文档理解+「知识编译→SKILL.md
  候选」是知识飞轮方向——扁鹊知识库+分层记忆可自动蒸馏为技能候选，让「经验→技能」滚动。
- **G14 事件→记忆自动沉淀**：webhook 事件源与记忆平面两件资产已各自建成，未连线——告警/变更
  事件自动写事实卡并影响召回权重（参照 HolmesGPT 变更追踪、robusta「告警关联最近发布」），
  低成本高收益。
- **G15 FinOps**（NudgeBee）：闲置资源/超配分析。看产品定位，可不做。

## 4. 扁鹊领先项（守差异化，勿被通用平台带偏）

1. **审批治理语义**：deny-by-default、双人双确认、提审人分离、签名 token、fast-track——本次
   对标的 18 个项目中**独一无二**（SxDevOps 的 Pending Action 最接近但简单得多）。
2. **链 DAG + 断点续跑锚点复用 + dry-run 三重门**：通用平台（Dify/Coze/n8n）的执行是置信驱动、
   无人工安全闸门。
3. **工程纪律**：契约/血缘/semver/pack-lint/architecture-check + e2e 85 段 600+ 断言——对照
   botkube（弃维护）与 incidentfox（半年失速），可持续性本身是差异化资本。
4. **安全纵深**：凭证平面（密钥永不进 LLM 上下文）+ netguard SSRF + 提示注入防御。
5. **观测**：SSE 思维流真流式 + token 成本台账 + 模型定价（对手多仅 OTel trace 或无）。
6. **内容生态**：SKILL.md 开放格式 + OpenOcta 三注册表市场（384+ 技能）+ hub 单源同步。
7. **合议层/多模型策略/failover**（对手多仅同模型重试）；**信创多平台 Linux**（竞品全无）。

**不必做**：可视化画布低代码（Dify/n8n/Coze 已卷死）；DAG 只读可视化（观测/审计用）即可。

## 5. 赛道教训（战略判断）

- **botkube 之死**：纯 IM 命令/告警转发无护城河，2.3k★ 商业版 EOL、社区建议 fork。
- **incidentfox/Skyflo 失速**：独立 AI SRE 商业化失败潮，幸存路径=CNCF 化或带底盘或深耕单场景。
- **SxDevOps 启示**：国内客户预期的是「带底盘的 Agent」（可观测/任务/工单/容器一体），纯 Agent
  不成立——扁鹊底盘恰恰是最弱一环（G1/G8）。
- **MaxKB CVE**：MCP 面=新攻击面，扁鹊「装包≠开洞、definition 缺省硬关」方向正确，保持。
- **robusta 自我瘦身**：规则引擎 Classic 化、AI 能力移交 HolmesGPT——平台分层（数据面/智能面）
  是赛道共识。

## 6. 建议路线

1. **第一步·数据面最小可用**：Prometheus/Loki/ES 三个查询 toolset（tools/servers MCP 形态）+
   告警时间/拓扑关联降噪 + 事件→事实卡沉淀（G1+G14）。现有架构全可承载，无存储自研。
2. **第二步·企业门槛**：OIDC 登录 → 团队/工作区作用域（专家/知识库/凭证）→ 修复半闭环
   （审批→受限执行→验证→回写）（G2+G3）。
3. **第三步·生态位**：MCP Server 形态+A2A、评测在线化（token 台账复用）、知识编译→SKILL.md
   飞轮、远程技能注册表+哈希钉版（G5/G6/G11/G13）。

## 7. 调研勘误记录（防再踩）

- 「向量 RAG 无业务消费」**误报**：消费在 `tools/servers/kbx`（独立 MCP 工具进程），internal/ 无
  milvus 引用是分层设计非缺失（`internal/conf/config.go:139` backend=local 缺省 TF-IDF）。
- 「定时触发缺失」**误报**：automation_svc 已有 cron|run_at 双触发（`automation_svc.go:130`）。
- 「匿名限额未见」**误报**：auth.anon_quota 双层日限额在（`user_svc.go:109`）。
- botkube 引用须用 `kubeshop/botkube`（`botkube/botkube` 已 404）。

## Sources

[k8sgpt](https://github.com/k8sgpt-ai/k8sgpt) · [HolmesGPT](https://github.com/HolmesGPT/holmesgpt) ·
[keep](https://github.com/keephq/keep) · [robusta](https://github.com/Robusta-dev/robusta) ·
[kagent](https://github.com/kagent-dev/kagent) · [botkube](https://github.com/kubeshop/botkube)（[EOL 公告](https://botkube.io/blog/announcing-end-of-life-for-botkube-cloud)） ·
[nudgebee](https://github.com/nudgebee/nudgebee) · [incidentfox](https://github.com/incidentfox/incidentfox) ·
[SxDevOps](https://github.com/aiyiyi121/sxdevops) · [dify](https://github.com/langgenius/dify) ·
[ragflow](https://github.com/infiniflow/ragflow) · [n8n](https://n8n.io/features) ·
[coze-studio](https://github.com/coze-dev/coze-studio) · [MaxKB](https://github.com/1Panel-dev/MaxKB)（[CVE](https://avd.aliyun.com/detail?id=AVD-2026-77518)） ·
[bisheng](https://github.com/dataelement/bisheng) · [bk-monitor](https://github.com/TencentBlueKing/bk-monitor) ·
[bk-sops](https://github.com/TencentBlueKing/bk-sops) · [BlueKing Lite](https://bklite.ai) ·
[OpsPilot](https://github.com/WeOps-Lab/OpsPilot) · [Chaterm](https://github.com/chaterm/Chaterm) ·
[Kubernaut](https://github.com/jordigilh/kubernaut) · [2026 AIOps 选型（OSCHINA）](https://my.oschina.net/u/9370313/blog/19764476)
