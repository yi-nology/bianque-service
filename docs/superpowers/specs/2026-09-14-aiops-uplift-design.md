# 巡检分析器层与告警驱动面改进总设计（对标 K8sGPT / HolmesGPT / OpsAgent）

> 状态：部分实施——A1 分析器层/A2 告警 webhook 等七项中 A1–A7 已落地；告警回写/IM 入站/评测基准未做（2026-09-19 登记复核）

> 日期：2026-09-14。背景：全网同类项目调研（2026-09-14 会话，见文末来源）确认「智能运维 Agent 平台」赛道正从传统 AIOps（告警降噪关联）转向 Agentic AI SRE（自主调查+受控修复）。与扁鹊形态最接近的项目各占两三块能力，无一完整覆盖扁鹊的「专家包可插拔 + 四模式权限门 + 自动化续跑 + 凭证/契约治理」组合；但三个项目在**扁鹊的既有短板**上各有成熟设计值得取材：K8sGPT 的「确定性 analyzer 层（发现靠代码、LLM 只解释）+ 脱敏掩码回填」，HolmesGPT 的「双向告警集成 + Operator 常驻巡检 + 大输出治理 + 声明式 toolset」，OpsAgent 的「RAG 减幻觉 + 多目标批量」。本设计是**总纲**：七项改进逐项给落点、结构与验收口径；逐项实施计划按 `docs/superpowers/plans/` 惯例在各 Phase 启动时另立。

**拍板建议**（未拍板项按此缺省执行，有异议再改）：
① 七项分三期：P1=A1 分析器层+A2 告警入口（本季实弹）、P2=A3 脱敏回填+A4 输出预算、P3=A5 集成平面+A6 发布验证+A7 K8s 捷径（需单独立项拍板）。
② A1 检查器放 **bianque-tools 仓**（新增 sysprobe server），不进 bianque 进程内——工具面治理（自检/审计门/信封）现成，且 bianque-tools 是工具生态唯一归属（2026-09-13 归属裁决）。
③ A2 一期只做**入站 webhook**（Alertmanager 兼容格式），IM/工单回写出站通道放二期。
④ A3 分两级：低敏感掩码回填、高敏感维持现 Redact 永不回填；下沉 agentkit（满足复制判据）。
⑤ A7 挂 k8sgpt serve --mcp，**不自研 client-go**。

## 0. 七项总览

| # | 改进项 | 对标出处 | 落点 | 期 |
|---|---|---|---|---|
| A1 | 巡检确定性分析器层 | K8sGPT analyzers | bianque-tools（sysprobe server）+ scheduler patrolFlow | P1 |
| A2 | 告警 webhook 驱动入口 | HolmesGPT 告警双向集成 | bianque（alert 域 IDL + service + 幂等） | P1 |
| A3 | 脱敏升级：掩码+令牌回填 | K8sGPT anonymize | agentkit logredact 升级 + bianque 消费侧 | P2 |
| A4 | 工具输出预算与大结果落盘 | HolmesGPT output transformer | bianque runner 装饰器 | P2 |
| A5 | 声明式数据源集成平面 | HolmesGPT toolset | 与 2026-09-11 集成配置平面提议合并拍板 | P3 |
| A6 | 发布后自动健康验证 | HolmesGPT Operator 模式 | automation 模板 + upgradeassessor + A1 | P3 |
| A7 | K8s 场景扩展捷径 | k8sgpt serve --mcp | bianque-tools 挂载 + k8s-pack | P3 |

**不取材清单**（含理由）：OpsAgent 整体架构引入（权限/审计仍在「规划中」，平台性弱于扁鹊，只取其 RAG 注入与多目标点子，随 A5/A2 顺带评估）；HolmesGPT Python 栈引入（语言异构，只取设计）；自研 K8s 采集面（k8sgpt CNCF 毕业级，重复造轮子）；Keep 的 100+ provider 集成生态（一期贪多，按 A5 范围收窄）。

---

## 1. A1 巡检确定性分析器层（P1）

**动机**：现状巡检 = LLM 判域（intent）→ `patrolFlow`（flows.go:99）按 `SymptomsHit`（routing.go:176）裁剪域 → 并行子域 agent **全量**跑工具 → LLM 归纳。三个老问题：域粒度粗（负载误判即 5 域全量，2026-09-10 实弹）；发现逻辑依赖 LLM 归纳（mock/real 不一致、结果不稳）；每次巡检固定烧 N 个子域 agent 调用。K8sGPT 的解法是「SRE 经验代码化为 analyzer，扫描产出结构化 Result，LLM 只做 `--explain`」——把发现从 LLM 手里拿回来。

**结构（bianque-tools 侧，新增 sysprobe server）**：
- 检查器 = 纯代码单元：`{id, group, platforms[], collect（模板化只读命令）, judge（阈值/正则判定）, severity 映射 L1-L4}`。检查器清单随 bianque-tools 版本发布，一期覆盖 CPU 负载/内存/磁盘空间/inode/磁盘 IO/僵尸进程/top 进程/网络连接/服务存活/证书到期 十组。
- 工具面暴露两个**只读**工具：
  - `list_analyzers()` → 检查器清单（id/group/platforms/severity 规则摘要），LLM 与调度器均可发现；
  - `run_analyzers({groups?, analyzers?, host_ref?})` → `{findings[], elapsed_ms_per_analyzer}`。**命令模板化，不接受 LLM 传命令**（无 shell 注入面）；走凭证平面 host_ref 引用既有 SSH 凭据。
- Finding 统一 schema：`{analyzer_id, severity(L1-L4), title, evidence(采集原文摘要), suggestion, platform}`。**findings 是证据不是结论**。
- mock 形态：`BQ_LLM_MOCK=1` 或 `BQ_SYSPROBE_MOCK=1` 时返回固化 findings 样例（e2e 与控制台演示用，照 mock 样例先例）。

**消费（bianque 侧，patrolFlow 新路径 analyzerFirst）**：
- 专家包声明 `provides.analyzers: [group...]`（pack.yaml 已有 provides 结构，加键）；包内 `analyzers.yaml` 声明 域 slug → 检查器 group 映射（数据化，照 agents.yaml 唯一源先例；seed 基座 `internal/agents/seed/` 同步——experts/ 不入库的坑已知）。
- patrolFlow 改造：①域裁剪沿用 SymptomsHit 不动；②裁剪后的域映射出检查器并集 → 一次 `run_analyzers` 调用；③findings 全空 → 直接聚合「无异常」报告（**零 LLM 调用路径**，step 直达 succeeded）；④findings 非空 → 单个解释子步（一个 agent prompt 注入 findings JSON，要求逐项解释+跨项关联，禁止新增 finding）。
- 收益兑现：巡检成本从「N 域×全量工具+归纳」降为「1 次采集+1 次解释（仅异常时）」；检查器粒度天然消解「负载误判 5 域全量」。
- post-verify 接入：verify 步骤改用同一 `run_analyzers` 做前后快照对比（findings diff），替换/复用现有步骤级快照判定。
- 与四模式门交互：两工具均只读 → 审计门 `auto_proceed`（readonly_allowlist 路径，零新规则）；`operation_audited` 照常留痕。
- **不变式**：①检查器只读白名单，任何写操作出不了 sysprobe；②LLM 消费 findings 只解释不扩充（prompt 硬约束+报告校验）；③无 sysprobe server/包未声明 analyzers 时 patrolFlow 回落现状全量路径（存量包零破坏）。

**e2e 预留 A49-A52**：findings 全空零 LLM 路径；异常 findings→解释步引用 analyzer_id；包未声明回落全量；审计事件断言。

---

## 2. A2 告警 webhook 驱动入口（P1）

**动机**：巡检是主动式，扁鹊缺被动驱动入口——所有同类（Keep/HolmesGPT/Skyflo）都以告警为第一触发源。HolmesGPT 的「AlertManager 告警→调查→结果写回」正是缺的那块。

**结构**：
- IDL 新域 `idl/alert.thrift`（照 12 域拆分惯例）：`POST /api/v1/alerts/webhook`，请求体 Alertmanager 兼容：`{source, fingerprint, severity, title, labels{}, annotations{}, starts_at}` + 响应 `{session_id, deduped, merged}`。
- 落库 `bq_alert`（models.go）：fingerprint+starts_at 联合幂等锚点（照 automation 锚点防双跑先例）；状态机 `received → session_created → resolved/merged`。
- **治理链零旁路**：告警→`SessionSvc.Create` 同一入口（policy_mode 缺省 confirm；P0 红线守门、审计门、标准化层全程生效）。severity 映射：critical → 故障诊断链 + confirm；warning → ask-ops/巡检裁剪域。`labels.host` → host 槽位；`annotations` 拼进 input 后走输入标准化层（term_map/反问全套复用——标准化层已就位，这正是它的第一外部输入源）。
- **风暴保护（必须，否则告警风暴=会话风暴）**：①同 fingerprint 已有活跃会话 → 返回既有 session_id（`deduped:true`）不重开；②合并窗口（conf `alert.merge_window: 5m`、`alert.merge_max: 10`）内同源多条 → 聚合为一个会话输入；③conf `alert.webhook_token` 鉴权（Bearer），payload 落库前 logredact 脱敏。
- 事件与前端：`EventAlertReceived = "alert_received"`（eventbus 常量块尾追加）；意图卡加「来源告警」chip（fingerprint/severity）；Overview 聚合计数。
- 出站回写（IM/工单/webhook response 推送）放二期，接口上 AlertRecord 预留 `notified_at` 字段即可。

**e2e 预留 A53-A55**：critical 告警→会话创建+confirm 审批链；同 fingerprint 去重；风暴合并窗口。

---

## 3. A3 脱敏升级：掩码+令牌回填（P2）

**动机**：K8sGPT 的 anonymize 设计是「敏感对象掩码为带序号令牌 → LLM → 结果按令牌回填原名」。扁鹊现用 agentkit `logredact.RedactValue` 纯删除/替换，四个消费点（approval_svc.go:111、systevent.go:24、expert_svc.go:485、credential_svc.go:104），LLM 的解释/报告里无法引用原名，报告可用性受损。

**设计（agentkit 沉淀，bianque 薄消费——满足复制判据）**：
- logredact 增 `Masker`：`Mask(v any) (masked any, tokens *TokenMap)` / `(t *TokenMap) Restore(s string) string`。令牌格式 `«T1»`（全角书名号+序号，LLM 难仿造难混淆；Restore 对未知令牌原样保留，不猜）。
- **两级分治（拍板④）**：低敏感（主机名/IP/路径/用户名/实例名）→ Mask 后回填，报告可读；高敏感（密码/密钥/token/凭据全文）→ 维持现 RedactValue 语义**永不回填**。分级的词表在 logredact 内外置（照词表内核先例）。
- 应用点：专家 prompt 的工具结果注入链路（mask→LLM→报告 Render 后 restore）；四个审计落库消费点**不改**（审计存掩码是特性不是缺陷）。
- 边界：Restore 只用于最终报告展示，不回灌二次 LLM 输入（避免掩码词表被 prompt 注入探测绕过）；跨轮历史存掩码原文（与「原始输入永不改写」不变式对齐——掩码的是工具输出不是用户输入）。

---

## 4. A4 工具输出预算与大结果落盘（P2）

**动机**：MCP 工具输出（shell 信封、日志类）直接进上下文，大日志一次顶爆 token/上下文。HolmesGPT 的工程答案是 per-tool 内存限制+大结果落盘+服务端过滤保上下文。

**设计（runner 装饰器，照 WithAuditGate 形态——policy 批次已验证该插点）**：
- 新增 `WithOutputBudget(budget int, spillDir string, t tool.InvokableTool)`（internal/engine/runner/output.go）：输出超阈值 → 头尾截断保留（各 40%）+ 中段省略标注 + 全文落盘 `data/spills/<session_id>/<step_id>-<tool>.txt` + 附加一行「已截断（原 N 字节），全文: <路径>；建议用工具过滤参数缩小范围重查」。
- 装配点：toolsFor 的 mcpTools 循环，与 WithTimeoutFor/WithAuditGate 叠加（顺序：timeout → audit → budget，budget 在最内层看最终输出）。
- conf：`tools.output_budget_bytes`（缺省 64KB，0=关闭）；spill 目录随 data 根派生（照凭证 staging 派生先例，多实例隔离）。
- 落盘文件纳入会话生命周期（会话清理钩子顺带删，防残留堆积——凭证残留审计教训对齐）。

---

## 5. A5 声明式数据源集成平面（P3，与既有提议合并拍板）

HolmesGPT 的 toolset = YAML 声明数据源（类型/端点/凭据引用/查询模板）→ 平台自动生成只读查询工具。这正是 2026-09-11 已评估未拍板的「集成配置平面」（SSH/K8s/RAG/S3/JumpServer + skill 级 requires_config）的落地形态佐证。**两案合并为一个拍板**，收窄一期范围：只做 Prometheus / Alertmanager / 夜莺 三种**只读**源（直接服务 A2 告警面的上下文 enrich：告警进来后可顺带查指标佐证），凭据引用走凭证平面既有 host_ref/credential_ref。RAG 默认注入与多目标批量两个 OpsAgent 点子并入此项一并评估。

---

## 6. A6 发布后自动健康验证（P3）

HolmesGPT Operator 模式（24/7 健康检查+发布后验证+异常才通知）在扁鹊的对应物几乎全是现成件：upgradeassessor 工具（已上线）+ automation 链式续约与锚点 + A1 findings 管道。只差一个**自动化模板**：`post_release_healthcheck` —— 触发（发布完成事件或 cron）→ 对目标主机跑 A1 检查器组 → findings 全空则静默归档（降噪），非空才建会话/发通知。spec 2026-09-11-automation 的 spec/request_type 枚举加一档，e2e 照 automation 批次先例。

---

## 7. A7 K8s 场景扩展捷径（P3）

不自研 client-go。k8sgpt 官方 `k8sgpt serve --mcp`（12 个工具）直接挂 `etc/config-*.yaml` 的 `mcp.servers`（形态现成：command/timeout/enabled），bianque-tools 治理面对其做自检与健康检查接入（照 4532c5e 自检先例）。专家侧新增 k8s-pack（`docs/examples/k8s-pack-skeleton/` 骨架已在仓），route_keywords→K8s 域、analyzers 组映射→k8sgpt 工具、symptoms 对齐输入标准化层词表。A1 的 findings schema 与 k8sgpt Result 结构对齐（analyzer_id/severity/evidence/suggestion 字段一一映射），届时 K8s 巡检直接复用 analyzerFirst 路径。

---

## 8. 实施顺序与回归底线

- **Phase 1（P1）**：A1（bianque-tools sysprobe → bianque patrolFlow analyzerFirst）→ A2（alert 域）。两者独立可并行；A1 先行可为 A7/A6 打地基。
- **Phase 2（P2）**：A3（agentkit 发版 + bianque 消费，照 v0.9.4/v0.9.6 下沉惯例）→ A4（runner 装饰器，纯本仓）。
- **Phase 3（P3）**：A5/A6/A7 各自立 spec+plan 拍板后启动。
- **e2e 编号**：现占用至 A48（253 断言）；本总纲预留 A49-A58（A1×4、A2×3、A4×1、A3 冒烟×1、机动×2）。跑 e2e 必设 `BQ_E2E_PORT=8933`；8900 常有用户实例勿动。
- **回归底线**：A1 无 sysprobe/包未声明时回落现状路径；A2 不改变 SessionSvc.Create 任何语义（webhook 只是新调用方）；A3 高敏感路径逐字节等价现状；A4 budget=0 时输出逐字节一致。

## 9. 风险与实弹注意

1. **sysprobe 命令面**是新增攻击面：命令全部模板化常量+参数化阈值，代码评审按白名单审；绝不接受 LLM/用户传入命令串。
2. **A2 风暴保护先行**：合并窗口与 fingerprint 去重是 A2 的验收前置项，没有它 webhook 不能上生产。
3. go:embed seed（`internal/agents/seed`）与 `experts/_shared/` 双份 yaml 同步坑；`analyzers.yaml` 照 hard_rules/term_map 的豁免与校验矩阵先例处理。
4. 工作树现状：批次十七+四模式门+输入标准化层未提交，与本总纲 Phase 1 在 flows.go/scheduler 等文件**同文件交叠**——实施全程不做 git commit，收尾交清单由用户统一提交。
5. 中文写入后 `grep -rn $'\uFFFD'` 自检。

## 10. 调研来源

[K8sGPT](https://github.com/k8sgpt-ai/k8sgpt) · [K8sGPT docs](https://docs.k8sgpt.ai/) · [HolmesGPT](https://github.com/robusta-dev/holmesgpt) · [HolmesGPT Operator](https://holmesgpt.dev/operator/) · [OpsAgent](https://ops.agentgo.tech/) · [Skyflo.ai](https://github.com/skyflo-ai/skyflo) · [Keep](https://github.com/keephq/keep) · [SxDevOps](https://github.com/aiyiyi121/sxdevops) · [Wuhr-AI-ops](https://github.com/st-lzh/Wuhr-AI-ops) · [awesome-ai-sre](https://github.com/agamm/awesome-ai-sre) · [HolmesGPT vs K8sGPT](https://www.aurorasre.ai/blog/holmesgpt-vs-k8sgpt) · [kubectl-ai vs K8sGPT vs kagent](https://kubernetes.qa/blog/kubectl-ai-vs-k8sgpt-vs-kagent/)
