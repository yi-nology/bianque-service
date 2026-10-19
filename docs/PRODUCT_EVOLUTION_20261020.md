# 扁鹊（bianque）· 产品演进设计（易用性 / 商业性 / 运维）— 2026-10-20

> 三维审视的结论与迭代路线图。全部技术判断带 `文件:行` 证据；
> 标「实测」= 直接读到的代码/文档/命令输出，标「推测」= 需运行验证。
> 竞品与价格事实标 URL 来源，检索不到的明确写「未检索到」。

---

## 0. 结论先行

1. **技术差异化是真实的、且在竞品中稀缺**——「审批治理语义 + 专家包外置 + 凭证平面」
   在对标的 18 个项目里，审批治理这一条**独一无二**（仓内自评 §4；
   本轮独立核对 RunWhen / Robusta / incident.io / SxDevOps / k8sgpt / HolmesGPT / k8s，
   确认「LLM 诊断 + 人工审批硬闸 + 权限即拓扑」这一组合在公开产品中无同类）。
2. **但它现在是一个"能自证的工程系统"，不是"能卖的商品"**——缺的不是功能，
   是三样：**授权/计量/结算层**（授权校验代码完全不存在）、
   **对外交付证据**（真机验收记录、IM 真实收卡记录、认证资质）、
   **一个真实案例的成本实测数字**。
3. **仓内自评已经给出最锋利的战略约束**：`docs/OPEN_SOURCE_GAP_20261002.md` §5
   记着 incidentfox / Skyflo 失速 = 独立 AI SRE 商业化失败潮，
   幸存路径 = CNCF 化 / 带底盘 / 深耕单场景；且「国内客户预期带底盘的 Agent，
   而扁鹊底盘恰恰是最弱一环」。**这条约束应当当作边界，不是参考。**
4. **本轮同时发现一个更基础的问题**：仓内 `AGENTS.md:37` 写着
   「fresh clone 即完整可构建，**无 replace、无第二仓依赖**」，
   而 `go.mod` 里就写着 `replace github.com/yi-nology/agent-harness => ../agent-harness`。
   **外部用户 clone 后根本编不出来**——这是第一接触用户的头号硬阻断，
   本轮已修（见 §4.1）。

---

## 1. 易用性

### 1.1 总体判断

**内核易用性比大多数同类平台好**——以下五项已落地且设计到位，不需要动：

| 正面项 | 证据 |
|---|---|
| 首屏零概念（4 张场景卡 + 直发输入框） | `web/src/components/session/Welcome.tsx:73-93` |
| 对话式凭证接入引导（双锚定构式出卡 + 深链） | `internal/engine/scheduler/config_guide.go:39-79` |
| 工具面缺失的诚实纪律（明说「属环境事实，不是需要你弥补的空缺」） | `internal/engine/runner/tools_plane.go:311-317` |
| 审批卡有倒计时（deny-by-default 对用户可见） | `web/src/components/timeline/ApprovalCard.tsx:18-21,111` |
| 术语人话化机制已成体系 | `web/src/utils/vocab.ts` |

**但外壳是给平台作者写的，不是给运维写的。**
本轮在 `docs/`、`README.md`、`etc/`、`web/src/` 四处共定位到 30+ 个摩擦点。

### 1.2 头号摩擦：README 快速开始跑出来的实例没有采集工具

- `README.md:22-23` 教 `make tools-dist` 后 `BQ_LLM_MOCK=1 go run . -env local`（**不导出 `BQ_TOOLS_BIN`**）
- `Makefile:17,24` 只有 `make run` 才注入 `BQ_TOOLS_BIN='$(CURDIR)/tools/dist/bianque-tools'`
- `etc/config-local.yaml:23-68` 六个 enabled server 的 command 全是 `["${BQ_TOOLS_BIN}", …]`
- `internal/conf/config_mcp.go:150-165` 展开为空 → 整 server 被剔除 + ERROR 日志

**后果**：用户按 README 走完全流程，平台能起、界面能点，但**第一次诊断的每一项证据
都写「工具不可用，未能采集」**。用户判定「平台是坏的」，实际只差一个 export。

配套的第二处：`etc/config-local.yaml:5` 的注释写
`export BQ_TOOLS_BIN="$PWD/tools/dist/bianque-tools-darwin-arm64"`，
而 `tools/Makefile:3,20` 的产物叫 `bianque-tools`（`-darwin-arm64` 是 `cross` 矩阵产物名）。

**修法（2 行）**：`README.md:23` 改 `make run`；`etc/config-local.yaml:5` 注释改真实产物名。

### 1.3 配置面：209 个字段，且未知键静默忽略

- `internal/conf/config.go` Config 结构体 **209** 个 yaml 字段
- `internal/conf/config.go:776` 用的是 `yaml.Unmarshal(data, cfg)`——**非严格**，
  拼错的键**静默丢弃**，无日志、无提示
- 同仓**已经**给 `mcp.servers` 段实现了严格模式
  （`internal/conf/config_mcp.go:78-119`，注释明写「拼错的键静默忽略会以
  『看似生效实则缺省』的形态潜伏」），**顶层却没有**
- `etc/` 下 13 个 `config-*.yaml`，其中 a7/x7/y7/analyzer/uiopt 是 e2e 与沙箱产物
- `internal/conf/config_env.go` 有 30+ 个 `BQ_*` 覆盖，README 只列了 5 个
- `docs/` 46 篇，README 只索引 10 篇；**无术语表**（全库 grep 零命中）

**修法（按 ROI）**：① 顶层推广严格模式（错误信息带合法键清单 + 嵌套路径）；
② 新增 `etc/config-standalone-minimal.yaml`（约 15 行）作推荐起点；
③ 自动生成 `docs/CONFIG_REFERENCE.md`（从 conf 结构体反射导出 + CI 校验不漂移）。

### 1.4 反馈回路：成本与耗时都不可见

- 成本：`web/src/components/session/SessionHeader.tsx:59` 是
  `usage.costUsd > 0 && …` 才渲染；`etc/config-local.yaml:127-130` 的 `pricing:` 整段**注释掉**
  → 控制台空白。而 `internal/conf/config.go:69-71` 明写「未配价的调用成本记 0（不阻塞）」
- 耗时：`web/src/components/timeline/StepNode.tsx:132` 只有**步骤级**耗时，
  会话头无总耗时。而诊断段实测约 45s/工单、端到端约 8min（含人工审批等待）
- 置信度：`web/src/components/report/PlanReportView.tsx:158`、
  `StepNode.tsx:122`、`VerdictCard.tsx:26` 三处直接插值英文枚举 `high/medium/low`，
  而 `vocab.ts` 没有 confidence 映射 → 运维要自己翻译，且与 L1-L4 风险档混读

**修法**：`vocab.ts` 加 `CONFIDENCE_PLAIN`（3 处消费，零后端改动）；
未配价时显式显示「未配置定价」而非隐藏；会话头加总耗时。

### 1.5 已实现但零曝光的能力（纯文档/纯曝光，ROI 最高）

| 能力 | 证据 | 现状 |
|---|---|---|
| **一键诊断包** | `internal/service/diag_svc.go`（版本/配置摘要白名单/8 张表行数/迁移账本/审计链校验/健康/近期错误/24h 会话统计）；路由 `biz/router/bianque/bianque.go:251` `GET /api/v1/diagnostics/bundle`；IDL `idl/bianque.thrift:107` | README / docs / DEPLOY **全部零提及**。出故障时运维只能手工拼 curl（要 admin token、要 trace_id、不知返回结构） |
| **自助工具链** | `cmd/` 下 12 个 CLI（pack-lint / archcheck / bq-routecheck / bq-kbclean / bq-markettool …） | 只出现在 README 的「工程门禁」一行。用户真正的场景是「我装了个包，坏了，怎么自检」——`make pack-lint` 正是这个工具 |
| **凭证保存后的生效说明** | `docs/CREDENTIALS_GUIDE.md:92`（ssh 免重启 / kubeconfig 需重启） | 控制台改完凭证**没有即时提示**何时生效 |

**建议新增 `make doctor`**：依次跑 `pack-lint` + `archcheck --report` + 检查
`BQ_TOOLS_BIN` 可执行性 + 打印启动摘要 + 打印 `/health` 各项。
**把已有能力打包成用户能记住的一个词**——这是本轮 ROI 最高的一条。

### 1.6 README 与实现对不上的 5 处

| # | 位置 | 文档说 | 实际 |
|---|---|---|---|
| 1 | `README.md:37` | 「无 replace、无第二仓依赖」 | `go.mod` 有 replace（**本轮已修**） |
| 2 | `README.md:161` | 「需 `make market` 收割归化生成」 | Makefile **无 market 目标** |
| 3 | `README.md:158` | 「首次启动自动落盘种子：_shared+os-basics」 | `internal/agents/seed/` 实有 **7 包** |
| 4 | `README.md:162` | 「现役 2 包/55 专家/197 技能」 | 运行时 `experts/` = 18 包/216 def/504 SKILL.md；种子 = 7 包/34 slug/18 技能 |
| 5 | `DEPLOY.md:13` | 目录约定 `etc/config-prod.yaml` | `etc/` 下**无此文件** |

---

## 2. 商业性

### 2.1 目标客户

| 画像 | 付费触发点 | 匹配度 | 结论 |
|---|---|---|---|
| **金融/政企 IT** | 等保 2.0 三/四级要求「高危操作双人复核 + 操作留痕」；《数安法》要求敏感操作可审计 | **高** | **主攻**。审批治理恰好是这类客户**明文要的东西**而不是加分项；麒麟 V10 / openEuler / aarch64 已覆盖（`DEPLOY.md:6`） |
| **软件厂商 OEM** | 嵌入 license + 生态分成 | 中低 | **最快变现**：白标基础有（cluster lease + RBAC），只需补 license 机制 + 嵌入式 API |
| **MSP / 托管** | 降低单单交付成本 | 中 | 渠道，不直销。他们要白标 + 批量多租户 + 分账 |
| **甲方运维团队** | MTTR / 人力 | 中 | 慎入。通用引擎是红海（见 §2.4） |

**缺口**：无等保/信创认证资质（仓内零证据）；无 SLA 与责任边界文档；
无真机交付验收记录；无真实 IM 渠道联调记录。

### 2.2 竞品与价格锚点（本轮实际检索）

| 竞品 | 定价模式 | 检索到的价格 | 来源 |
|---|---|---|---|
| **RunWhen** | 席位/年费 + 结果付费 | ~$5/ticket；professional $30k 一次性；FDE 30 天 $25k/yr；$45k/yr；含自托管 license **$115k/yr**；结果导向合同起价 $150k | https://runwhen.com/pricing |
| **Robusta** | 按次调查 | **$2.50/investigation**（其自述的 DIY 对比基准，**非其对外报价**）；分组前后 $350,000/yr → $3,500/yr；SOC 2 compliant | https://robusta.dev/ |
| **incident.io** | 每用户/月 | Team $19（年付 $15）/ Pro $25 / On-call +$20 | https://incident.io/pricing |
| **Rootly** | 每用户/月 | IR 与 On-Call 各起 $20/用户/月 | https://rootly.com/pricing |
| **BigPanda** | 不公开 | **未检索到公开价格** | https://www.bigpanda.io/pricing |
| **NetBrain** | 不公开 | **未检索到公开价格** | https://www.netbrain.io/pricing |
| **Datadog** | **AI Credits 积分制** | 500 credits 打包、月度重置不滚存、超额 on-demand；单次功能 ~0.3/0.5/1/5/6.5 credits；**美元单价未检索到** | https://www.datadoghq.com/pricing/ |
| **阿里云 STAROps** | **AI_Credits 积分制** | 统一计量单位 + 资源包；每月 2500 积分免费额度 | https://www.alibabacloud.com/help/zh/starops/product-overview/billing-information |
| **k8sgpt / HolmesGPT / kagent** | 免费 OSS | Apache-2.0；HolmesGPT 3,637★、kagent 4,053★、k8sgpt CNCF Sandbox | GitHub |
| **SxDevOps** | 免费 OSS | Apache-2.0，359★，自述「含工单审批、RBAC 的智能运维 Agent 平台」，最后 push 2026-09-06 | https://github.com/aiyiyi121/sxdevops |
| **botkube** | **已 EOL** | MIT，2,314★，商业版 EOL（2024-12-11） | https://botkube.io/blog/announcing-end-of-life-for-botkube-cloud |
| **ZCode** | OSS | **不是运维产品**（AI 编程工作台），是同团队的工程参照实现，不构成价格竞品 | https://github.com/zai-org/ZCode |

**三条跨竞品规律**：
① AI 运维侧一律走「积分/次」，事故管理侧一律走「每用户/月」；
② 可信的「人」很便宜（RunWhen 也就 $5/ticket）——把 AI 调查卖到工程师时薪级是危险的；
③ 私有化企业段量级在 $25k–$150k/yr，中国市场需下调。

### 2.3 价值量化——一个必须讲清楚的洞察

仓内实测（`scripts/eval-golden/out/baseline-20260924/ROUTING_SCORE.md`、`scripts/eval-golden/score.md`）：

- 20 条金标准工单全轮 **902 秒** → **≈45 秒/工单**（诊断段）
- 最重单例（docker-restart）**85 次 LLM 调用，诊断段 ≈18 分钟**
- 端到端（含人工审批）**≈8 分钟**（审批单 ≈7.5 分钟出现即被批准）
- 终态成功率 r1 20/20、r2 19/20；路由质量 r2 **38/40 = 95%**
- 质量波动 **±2~3 条**（置信度门槛边缘摇摆）——单轮分数不可作回归红线

**由此得出一个仓内文档从未点出的结论**：

> **45 秒是诊断时间，8 分钟是端到端时间，两者之差（约 7 分钟）全部是人工审批等待。**
> 也就是说：扁鹊**不能**主张「端到端更快」——审批闸门是**故意**引入的成本；
> 正确主张是「**首次定位耗时**从小时级压到分钟级，且执行不越权」。
> 反过来说，**审批闸门是扁鹊最大的"效率税"，也正是客户要买的那道闸**。
> 销售话术必须把这两件事绑在一起讲，否则客户会拿「8 分钟 vs 人工 30 分钟」来砍价，
> 而真正该对比的是「首次定位耗时」。

**人工排障基线：仓内零数据**（未验证假设）。定价谈判的事实底座必须补：
3 家目标客户现场导过去 6 个月 P1/P2 工单，统计「告警→首次定位」「告警→恢复」两个时长分布，n ≥ 30。

### 2.4 三个候选商业模型

| | A 席位订阅 | B 专家包市场分成 | C 用量/执行次数积分 | D 私有化 license 年费 |
|---|---|---|---|---|
| 假设验证成本 | 低 | **高**（双边冷启动） | **低（代码已备 80%）** | 中 |
| 仓内缺口 | 席位实体、账单 | 在线注册表、分账、授权 | **积分账本、幂等扣减、跨副本一致性** | **license 校验、离线激活、版本约束** |
| 竞品价锚 | $15–25/用户/月 | 无直接锚 | $2.5/次、¥0.05/积分 | $25k–$115k/yr |
| 与产品形态契合 | **低**（IM 入口 ≠ 人头） | 中 | **高** | 中高 |
| 主要风险 | 形态错配 | 冷启动 + **平台不掌握内容所有权**（内容在 hub 仓） | 定价被锚死 | 无 license 机制、交付证据欠账 |

**建议：D 为主（私有化 license，政企/信创）+ C 为辅（用量积分，云上/弹性场景）；
B 延后到有真实第三方作者再启动；A 不做。**

理由（决定性的一条）：**扁鹊的交互入口是 IM（6 通道）+ 控制台，不是"人打开的 seat"**。
按人头收费会惩罚「少人管 500 台机器」的运维现实——而这恰恰是扁鹊的价值所在。

### 2.5 定价建议

| 档位 | 建议价 | 依据 |
|---|---|---|
| 社区版（自建） | **¥0** | k8sgpt / HolmesGPT / kagent 全 Apache-2.0；botkube 教训 = 纯工具无护城河，靠社区 + 内容复利 |
| 企业私有化版（年费） | **¥18万 / ¥30万 / ¥45万**（≤50 节点 / ≤200 节点含实施 / 含信创适配 + 年度升级 + 有限支持） | RunWhen $25k/yr（≈¥18万）；下限不设更低——低于 ¥15 万覆盖不了「实施 + 真机适配 + 一年内答疑」的人力 |
| 用量附加层 | **¥3–¥8 / 次「完整诊断会话」**（含合议），或 **¥0.05–¥0.15 / AI 积分** | Robusta $2.50/investigation；阿里云 STAROps 积分制。**按"次"不按"token"**——token 价会被客户看着缩水，且单案例 85 次调用、token 成本方差大 |

**明确不推荐**：纯按席位；纯按 token 成本加成；低于 ¥10 万/年的私有化单子；市场分成先行。

### 2.6 已实现但没接线的商业能力（最高 ROI 的商业化路径）

| # | 能力 | 仓内状态 | 缺的那一段 |
|---|---|---|---|
| 1 | **成本核算** | 完整：计价 → `cost_usd` → 会话列 → 窗口聚合 → 按专家归段 → 指标（`internal/engine/scheduler/usage.go:19-57`、`internal/repo/repo_usage.go:39-59`、`internal/metrics/metrics.go:26`） | **积分账本**（发放/消耗/幂等扣减/对账）+ 真实样本 |
| 2 | **配额闸门** | 三层：anon（日问题数 + IP 日）、user（当日 token）、session（累计 token）（`internal/conf/config.go:464-466,581-594`） | 无需新代码，只需接到发票上 |
| 3 | **多租户（团队）** | `bq_team` + 9 张表带 `team_id`；团队角色 owner/admin/member 正交于全局四角色 | **租户级配额/限额/结算**（现在只聚合不执行） |
| 4 | **插件市场** | hub 仓 + 离线 seed-sync + index.json + 装卸升卸 + provenance + pack-lint；镜像里 314 个技能 JSON（实测） | **在线注册表服务** + 作者归属/分账 + **包的商业授权与 hash 完整性分离** |
| 5 | **审批流对接外部工单** | `bq_ticket_link` 已建模「取单→会话→结论回写状态」（`internal/model/ticket.go:28`）；告警 `CallbackURL` 回推已有；禅道包 12 只读工具 | **通用双向适配层 + 结论回写实现**（回写状态列有了，回写动作没有） |
| 6 | **凭证平面 + 一次性执行凭据** | 全套（信封加密/掩码/HMAC/绑定 cmd_hash/nonce 一次性）（`internal/approvaltoken/approvaltoken.go:29-46`） | 无重大缺口——**这是最接近"可售成品"的资产** |
| 7 | **事件→记忆沉淀** | 两件资产（webhook 事件源、记忆平面）各自已建成 | **两者连线**（仓内自评 G14 判为"低成本高收益"） |

### 2.7 真缺口（从零开始，不是接线）

**授权/许可机制完全不存在**——无 LICENSE 文件、无 license key 生成/校验/离线激活/版本约束/到期行为/防篡改。
仓内 `internal/markettool/derive.go:246` 的 `"edition": "community"` 是唯一字面量，无机制。
**这是私有化 license 商业模型的全部工作量。**

其余：账单与结算、在线包注册表服务、数据面/可观测底座（3 datasources vs 竞品 55 toolset）、
席位/租户实体与订阅生命周期、质量回归的可持续供给（当前金标准评测是人工打分，且复跑被 token 订阅卡住）、
交付证据链、知识库/向量的纯离线内网方案（hybrid 检索依赖 Milvus+TEI，**政企内网能不能装未验证**）。

### 2.8 商业化的第一号阻塞项

**"一个真实案例花多少钱"至今没有任何一份实测数字。**

- 代码链路完整（`llm.UsageRecord` → `PriceOf` → `cost_usd` → 会话列 + `llm_usage` 事件 + 指标）
- 但 `data-eval/bianque.db` 实测：23 会话，`llm_calls`/`prompt_tokens`/`cost_usd` **全为 0**，
  `llm_usage` 事件 **0 条**（该库是 2026-10-12 的无 LLM 运行）
- 且金标准复跑被阿里云 MaaS token-plan 订阅到期卡住（`AccessDenied.Unpurchased`）

**这是定价模型 C 落地的第一号阻塞项，也是最容易被投资人/客户当场问倒的一问。**
解法成本很低：恢复订阅 → 跑 20 工单 → 读 `bq_session.cost_usd` → **影子计费 30 天**。

---

## 3. 运维

### 3.1 生产就绪阻塞项 Top 10

| # | 阻塞项 | 证据 | 影响 |
|---|---|---|---|
| **1** | **滚动升级在交付物料上不可能，但 runbook 承诺"零停机"** | `deploy/kubernetes/helm/bianque/templates/deployment.yaml:8-12`（`strategy: Recreate` + `replicas: 1`）；`deploy/compose/docker-compose.yml:1-8` 单副本；`docs/UPGRADE_ROLLBACK_RUNBOOK.md:17-29` 写「标准升级序（滚动，零停机）」 | 所有生产升级实际是停机窗口；客户按 runbook 排期会误判可用性承诺 |
| **2** | **DB 连接池无任何生产配置入口** | `internal/repo/open.go:32,34` 仅 `gormx.Open(dsn)`；全仓 `SetMaxOpenConns` 只出现在 `internal/repo/*_test.go` | PG 缺省 `MaxOpenConns=0`（不限）→ 故障链并发下打满 `max_connections`（默认 100）→ 全站 `too many clients`。**最可能的上线首日事故** |
| **3** | **告警规则 2/10 条指标名不存在 + 1 条抓取配置错误** | `docs/ALERT_RULES.md:47` 用 `bianque_llm_breaker_open`，实际是 `bianque_llm_breaker_opens_total`（`internal/metrics/metrics.go:129`）；`:89` 的 `bianque_audit_forward_failed_total` **全仓不存在**；`:106-108` 对 `/readyz` 直抓，但 `/readyz` 返回 JSON 非 Prometheus 格式 | 熔断告警、审计外发告警**永不触发**；就绪探针告警**抓不到数据**。3 条关键告警是空壳 |
| **4** | **多副本下控制面无 leader 门** | `isLeader` 只注入 Dispatcher（`run_services.go:115` → `internal/service/dispatcher.go:59-61`）；`internal/service/background.go:62-307` 的 20+ 后台循环**无一检查 leader**；`event-tail` 每秒（`background.go:217-243`）、`approval-sweep` 每秒（`:91`）、dispatcher 每 300ms（`dispatcher.go:38`） | N 副本 = N×常驻 SQL 压力。`docs/SCALE_DESIGN.md:34` 自认「全局上限=N×副本数」 |
| **5** | **`/health` 深检被用作容器存活探针** | `deploy/compose/docker-compose.yml:39-44` healthcheck 打 `/health`；`/health` 含 mcp-tools selfcheck + mcp-url ping（`internal/console/run_http.go:143-160`）。k8s chart 已正确分离（`/healthz` + `/readyz`） | MCP 工具子进程崩溃 → `/health` 503 → compose 标记 unhealthy → `restart: unless-stopped` 触发重启 → 重启又拉起工具 → **依赖故障被放大成平台故障**（正是 `run_http.go:161-164` 注释说要避免的事） |
| **6** | **成本漏配静默记 0** | `internal/conf/config.go:69-71`；`run_services.go:163-170` | 换模型没同步改定价 → `cost_usd` 全零 → 成本看板/容量决策失真，**无任何告警** |
| **7** | **选主切换不移交在飞会话** | 选主只影响 dispatcher；在飞会话靠心跳租约过期（60s）被回收（`internal/engine/scheduler/recovery.go:161-178`），且 **deny-by-default 收敛为 failed、不重跑** | leader 切换（扩缩容/网络分区/PG 抖动）期间，所有在飞诊断会话直接判 failed，用户侧表现为「会话莫名失败」 |
| **8** | **多租户隔离是应用层过滤，非数据面隔离** | `team_id` 是 `bq_session` 的一列；可见性 SQL `creator = ? OR team_id IN ?`（`internal/repo/repo_session.go:335-344`）；写面守卫 `biz/handler/bianque/common.go:222-233`；**全仓无 `tenant` 概念** | 多租户共享一个 PG 库，隔离完全靠应用层 WHERE——**任何一处漏拼 `team_id` 即跨租户越权**。无 RLS、无独立 schema。这是**架构级缺口** |
| **9** | **无 SQLite→PG 形态切换工具** | `internal/repo/open.go:22-38` 双方言同构但无跨形态搬迁；`docs/BACKUP_DR_RUNBOOK.md` 只给两形态各自的备份/恢复 | 升 cluster 只能手工导数据；漏字段/漏附件/漏向量时无法发现 |
| **10** | **LLM 并发缺省不限流** | `internal/conf/config.go:72-75` `call_concurrency` 缺省 0 = 不限；`scheduler.max_inflight` 8 是**单副本**口径 | 缺省下不是「N×副本数」而是「无限」。`docs/SCALE_DESIGN.md:34` 未说明这一点 |

### 3.2 文档与实现不一致清单（点名）

| # | 文档声称 | 实现实际 | 证据 | 严重度 |
|---|---|---|---|---|
| 1 | `ALERT_RULES.md:47` `bianque_llm_breaker_open` | 实际是 `bianque_llm_breaker_opens_total`（CounterVec 带 `model` 标签，不是 gauge） | `internal/metrics/metrics.go:129-132` | **高**（告警永不触发） |
| 2 | `ALERT_RULES.md:89` `bianque_audit_forward_failed_total` | **该指标全仓不存在** | grep 零命中 | **高** |
| 3 | `ALERT_RULES.md:106-108` scrape `/readyz` | `/readyz` 返回 JSON，非 Prometheus 文本格式，直抓必失败；`probe_success` 只有 blackbox_exporter 产出 | `run_http.go:168-174` | **高** |
| 4 | `UPGRADE_ROLLBACK_RUNBOOK.md:17-29` 滚动零停机 | Helm 是 `Recreate` + 单副本 | `deployment.yaml:8-12` | **高** |
| 5 | `BACKUP_DR_RUNBOOK.md:59-60` 恢复验收「`/health` 三绿」 | `/health` 的 checker 数量**动态**（db + 可选 mcp-url + 可选 mcp-tools），且响应是 ekit 信封不是裸 status 数组 | `run_http.go:133-160` | 中（验收脚本误判） |
| 6 | `BACKUP_DR_RUNBOOK.md:14` 附件备份 / `:26` 只拷 `credentials.key` 与 `etc/` | 附件有独立目录 `data/attachments/`（`internal/conf/config.go:166`），备份步骤**没提它**，也未定义「库行 vs 磁盘文件」一致性快照方法 | `internal/service/attachment_svc.go:67` | 中（附件 404 风险） |
| 7 | `BACKUP_DR_RUNBOOK.md:8-16` 备份对象清单 | **清单无 Milvus/向量数据**；向量可重建但依赖 `rag.embedding`（与意图语义层、记忆检索**三主共享**） | `internal/conf/config.go:187-191` | 中 |
| 8 | `KEY_ROTATION_RUNBOOK.md:41` `bianque credentials rekey -env prod` | CLI 与参数对，但 `-env prod` 走 `conf.LoadFrom` 读**相对当前工作目录**的 `etc/config-prod.yaml`（`internal/conf/config.go:768-770`），运维在任意目录执行会「读取配置失败」 | 同上 | 中（易踩） |
| 9 | `DEPLOY.md` §5 `curl /health` → `{"status":"ok"}` | 实际 `/health` 返回 ekit 信封 `{"code":0,"data":{...}}`；裸形态是 `/healthz` | `run_http.go:165-166` | 中（验收脚本误判） |
| 10 | `DEPLOY.md` §6 cluster「推荐 docker compose 一键部署」 | compose 也是**单副本**；双副本只在 systemd 段提 | `docker-compose.yml:1-8` | 中 |
| 11 | `AGENTS.md:13-14` 「web HTTP 唯一例外是 `hooks/useSessionEvents.ts`」 | policy 实际注册 **2 个**例外文件（多 `useOverviewActivity.ts`） | `docs/architecture-policy.yaml:253-262` | 中（纪律文档与机器策略脱节，下个代理会误判） |
| 12 | `AGENTS.md:55-57` 「内容资产唯一编辑点 = yi-nology/bianque-hub」 | **7 个 seed 包中有 4 个**（`argus-review` / `kylin-insight` / `om-gitlab-ci` / `zentao-mini`）的实际来源是**另一个仓 `bianque-hub-inner`**（commit 记录明写），而该仓**不可达**（`Repository not found`） | `internal/agents/seed/` 逐包比对 + `CHANGELOG.md:515` | 中（内容资产无法自检） |

> **纪律**：第 11、12 条属 `AGENTS.md` 与事实脱节，但该文件本轮有并发会话在途，
> **未由本轮修改**（避免与在途工作撞车）。建议在并发会话收口后单独一批订正。

### 3.3 建议补的门禁（可自动化）

| 门禁 | 落点 | 拦截什么 |
|---|---|---|
| 告警指标名一致性 | `cmd/archcheck` 或新 `cmd/lint-alerts` | 解析 `docs/ALERT_RULES.md`，比对 `internal/metrics/metrics.go` 的 `Name:` 全集；引用了不存在的指标 → 非零退出 |
| Runbook 命令可执行性 | 新 `cmd/lint-runbook` | 抽 `docs/*.md` 里的 `bianque <subcommand>`，核对 `main.go` 已注册该 argv[1] 位 |
| 文档端点存在性 | 同上 | 抽文档里的 `/api/v1/...` 与 `/health*`，比对 `idl/*.thrift` 路由集 + `run_http.go` 硬编码端点 |
| 探针语义一致性 | `cmd/lint-probe` | 扫 `deploy/` 下所有 healthcheck/liveness 路径，**禁止出现 `/health`**（只允许 `/healthz`/`/readyz`） |
| DB 连接池必配 | `internal/conf` validate | `storage.mode=postgres` 且 `max_open_conns` 未配 → 启动 WARN；cluster 模式 → ERROR |
| leader 门覆盖检查 | `cmd/archcheck` | `background.go` 新增 `app.GoBackground` 必须在同批 PR 声明该循环是「每副本」还是「仅 leader」 |
| 迁移兼容矩阵 | `internal/repo/migrate_test.go` | 每笔新迁移必须兼容 N-1 二进制（可退化为 DDL 白名单：禁 DROP COLUMN / ALTER TYPE / ADD NOT NULL 无默认） |
| 热重载锁内回调检查 | `cmd/archcheck` | `internal/service/*.go` 中持 `mu.Lock()` 后调用注入回调（reload/resync/govApply）的路径 → 报错（AGENTS.md 已记此教训，尚未自动化） |
| 成本口径完备性 | 启动期 + 运行时 | `llm.pricing` 未覆盖但已调用的模型 → WARN + `bianque_llm_unpriced_calls_total` 指标 |

### 3.4 运维工具链分层

**客户运维面**（必须随二进制分发）：`bianque credentials rekey`、`bianque migrate status/up/down`、
`bianque tool kbclean`、未来的 `bianque tool deploy`。
**内容资产作者面**：`pack-lint`、`bq-markettool install`。
**内部自用**（保持 `cmd/` 独立二进制，不进主二进制）：`archcheck`、`bq-ts-gen`、
`eval-golden` / `evalgolden` / `evalgrade` / `bq-golden-harvest` / `bq-ragbench` / `bq-routecheck`、
`fakeidp` / `fakeoidc` / `jx` / `mcpcall`。

---

## 4. 迭代路线图

### 4.1 本轮已落地（2026-10-20）

| 项 | 内容 | 验证 |
|---|---|---|
| **拆掉本地 replace** | `go.mod` 删 `replace github.com/yi-nology/agent-harness => ../agent-harness`；require 从 v0.3.2 抬到 **v0.5.0** | `go build -mod=readonly ./...` 离线 **EXIT=0**；`(cd tools && go build ./...)` EXIT=0；`go list -m` 现在报真话（此前报 v0.3.2，实际编的是工作树） |
| **可追溯性** | agent-harness v0.5.0 已在 GitHub 发布，proxy `Origin.Hash` = tag commit `9039d2dd27d1` ✅，sumdb 已收录 module 与 /go.mod 两条 h1 ✅ | 按 AGENTS.md 三步法核过：tag 未被移动，校验和面干净 |
| **行为中性** | 拆 replace 前的 harness 工作树 HEAD = `9039d2dd27d1` = v0.5.0 tag commit，且工作树 clean → 拆前拆后**解析到完全相同的代码** | 实测 `git -C ../agent-harness rev-parse HEAD` + `git status --porcelain` 计数 0 |
| **向外仓提 issue** | 见 §5 | 5 条已提 + 1 条补证据 |

> **未提交**：本轮只改了 `go.mod` / `go.sum` 两个文件，**未 commit**——
> 当前工作树有并发会话的在途重构（`cmd/bq-kbclean` → `internal/tooling/kbclean`、
> 新增 `cmd/bq-deploy` / `cmd/tool` / `internal/deploy/`），提交纪律要求不把在途卷进来。
> 建议由在途会话收口后一并提交，或单独成批。

### 4.2 第一批：零代码或近零代码（合计 ≈1 人周，收益最高）

| # | 事项 | 落点 | 量 |
|---|---|---|---|
| 1 | README 快速开始改 `make run`；`etc/config-local.yaml:5` 注释改真实产物名 | README + 1 行 yaml | 2 行 |
| 2 | 删 README 的 `make market` 引用；订正 3 处数字；删过期私有模块段（require 全是公开 GitHub） | README | ~6 行 |
| 3 | `vocab.ts` 加 `CONFIDENCE_PLAIN`，3 处消费 | web 前端 | 30 min |
| 4 | 未配价时显式显示「未配置定价」而非隐藏 | web 前端 | 30 min |
| 5 | README 加「自助排障」节（4 条命令）+「诊断包导出」1 行 +「提问与反馈」 | README | 半天 |
| 6 | `make doctor` 聚合目标（pack-lint + archcheck + BQ_TOOLS_BIN 检查 + 启动摘要 + /health） | Makefile | 半天 |
| 7 | `internal/console/index.html` 顶部加「简化版控制台，完整版请用 `make build-console`」 | 1 段 HTML | 5 min |
| 8 | 修 `docs/ALERT_RULES.md` 三处（指标名 ×2 + scrape 配置 ×1） | docs | 半天 |
| 9 | 修 `UPGRADE_ROLLBACK_RUNBOOK.md` 的滚动升级承诺（按形态二分） | docs | 半天 |
| 10 | 修 `DEPLOY.md` §5 的 `/health` 返回形态、§6 的「compose=cluster」表述 | docs | 20 min |

### 4.3 第二批：架构性（≈1~2 周）

| # | 事项 | 量 |
|---|---|---|
| 11 | **顶层配置严格模式**（推广 `config_mcp.go:78-119` 的严格矩阵）+ 错误信息带合法键清单与嵌套路径 | 2–3 d（含迁移期宽松收集） |
| 12 | **`storage.postgres.max_open_conns` / `max_idle_conns` / `conn_max_lifetime` 入 conf** + 生产模板预置 | 0.5 d |
| 13 | **控制面 leader 门**（event-tail / event-prune / audit-forward / knowledge-flywheel / eval-auto / approval-sweep） | 1 d |
| 14 | compose healthcheck 改 `/readyz`；`/health` 留作人工诊断面 | 0.5 d |
| 15 | **`etc/config-standalone-minimal.yaml`**（≈15 行）+ `etc/README.md`（13 个配置各是什么）+ 自动生成 `docs/CONFIG_REFERENCE.md` | 1.5 d |
| 16 | **README 术语表（12 词）** + `docs/README.md`（按角色索引 46 篇）+ `docs/ENGINEERING.md`（人读版约定） | 1 d |
| 17 | 补 `ActivityItemView` 到 `idl/overview.thrift` + `make idl-gen && make ts-gen` 成对跑（ContractKeeper P1） | 0.5 d |
| 18 | `client.ts` 的 `post(url, body: unknown)` 加请求体类型参数（138 个请求结构中 68 个无编译期保护） | 1 d |
| 19 | 成本完备性：未配价模型 → 启动 WARN + `bianque_llm_unpriced_calls_total` 指标 | 1 d |

### 4.4 第三批：商业化前置（按 ROI）

| # | 事项 | 量 | 说明 |
|---|---|---|---|
| 20 | **恢复 MaaS 订阅 → 跑 20 工单 → 产出第一份成本实测** | 0.5 d | 定价模型 C 的第一号阻塞项 |
| 21 | **影子计费 30 天**（`cost_usd` + `UsageReport(teamSlug)` 已有，只差映射层） | 1 d | 产出第一份客户级成本报表 = ROI 材料 |
| 22 | **补三份交付证据**（真机验收记录 / 六通道真实收卡记录 / 认证资质路径） | 视资质周期 | `bianque-pending.md` P0 已标「对外前必收」 |
| 23 | **license 校验机制**（签发/校验/离线激活/版本约束/到期行为） | 5–8 d | 私有化模型的地基，当前为零 |
| 24 | 3 家客户现场导 6 个月 P1/P2 工单 → 人工排障时长基线（n≥30） | 商务动作 | 所有定价的事实底座 |

### 4.5 明确不做

- ❌ **按席位收费**（形态错配：IM 入口 ≠ 人头）
- ❌ **市场分成先行**（平台不掌握内容所有权 + 双边冷启动）
- ❌ **通用 AI SRE 引擎化**（仓内自评已记：独立 AI SRE 商业化失败潮）
- ❌ **单为凑数改 god object 阈值**（`Scheduler` 49 / `Runner` 47 / `SessionSvc` 46 列入观察名单，不动阈值）

---

## 5. 外仓 issue 台账（本轮已提）

| 仓 | issue | 主题 | 证据 |
|---|---|---|---|
| **oekit/timertask** | [#19](https://github.com/oekit/timertask/issues/19) | v0.2.0 CHANGELOG「import 路径替换即可」误导——`timertask/redis` 是**独立 module**，须新增 require；与同仓 README 的说法矛盾 | 实测复现：`no required module provides package github.com/oekit/timertask/redis`；嵌套模块有独立 go.mod（proxy `.mod` 可见） |
| **oekit/core** | [#20](https://github.com/oekit/core/issues/20) | `config` 需要严格模式：未知键拒载 + 错误信息带合法键清单与嵌套路径 | `config/loader.go:61` 用非严格 `yaml.Unmarshal`；下游已自研一遍严格模式（仅 `mcp.servers` 段） |
| **oagentkit/llm** | [#9](https://github.com/oagentkit/llm/issues/9) | 成本计价要求调用方自带价格：建议内建模型价表（或模型档案带 pricing），并让「价格未知」不再静默记 0 | `cost.go` 的 `Record(..., costPer1K [2]float64)` 价格由调用方传；下游的 `llm.pricing` 整段注释掉 → 成本恒 0 |
| **oagentkit/mcpkit** | [#8](https://github.com/oagentkit/mcpkit/issues/8) | 需要统一的 server 自检 / 工具目录快照与差异（健康聚合 + 错误分类） | 仓内只有 `mcp/` 一个子包，无 selfcheck/health/toolcatalog；下游已自研 3 处 |
| **yi-nology/agent-harness** | [#10](https://github.com/yi-nology/agent-harness/issues/10) | 缺 CHANGELOG.md：v0.5.0 抬高 6 个依赖地板是**隐式 breaking**，下游构建直接红但报错不提原因 | 实测 tag 上 CHANGELOG.md → 404；两条下游断裂（obsx / timertask/redis）的报错均不指向迁移说明 |
| **oagentkit/matrix-tools** | [#17 补证据](https://github.com/oagentkit/matrix-tools/issues/17#issuecomment-6273162929) | 补 zip 层实测：问题分**两种形态**——①tag 树里根本没有 CHANGELOG.md（agent/runtime/skillkit）②有但缺自己版本段（其余 8 个）；前者「在 tag 上补段」无效，必须把生成放在打 tag 之前 | 11 模块逐个 curl + unzip 实测；另附 zip 层自查脚本 |

---

## 6. 明确未验证项

1. **未跑 `go test ./...`**——本轮只做了 `go build`（离线 EXIT=0）。全量测试未执行。
2. **未启动二进制观测**——所有 HTTP 端点/探针/告警的结论均为读码所得。
3. **告警规则的实际 fire 行为未实跑**——只做了「指标名是否存在于 `internal/metrics/metrics.go`」的静态比对。
4. **DB 连接池「缺省不限」一项未终证**——`gormx.Open` 内部是否设置池参数未读到源码（`gormx@v0.6.1`），倾向成立但未终证。
5. **`bianque-hub-inner` 不可达**——4 个 seed 包是否与其真实上游同步，未验证；本轮只验证了它们**不在**公开 hub 中。
6. **人工排障基线、真实案例成本、Datadog/阿里云积分单价**——均未验证（见 §2.3、§2.8、§2.2）。
7. **改造工时估算偏乐观**——§4.3 第 11 项实际可能 2–3 天，且有回归风险（现有 e2e 配置若含历史拼写会突然拒载）。
8. **`go mod verify` 报 2 个模块「dir has been modified」**（`jsonschema/v6`、`swaggo/files`）——是仓内 `.gomodcache-mavis` 工作区缓存的既有状态，非本轮引入；**未追查**。若要保「离线可复现缓存」这条纪律，需单独清一次。

---

## 7. 一句话总结

**架构成熟度已经很高，外表面欠账很重，商业化前置条件缺三样（授权/计量/交付证据）。**
最该做的三件事，本轮都已落到具体位置：
① **拆 replace**（已做，fresh clone 可编了）；
② **修 3 条空壳告警 + 连接池上限**（0.5 d × 2，挡住最可能的首日事故）；
③ **产出第一份真实案例成本数字**（0.5 d，挡住最容易被问倒的一问）。

至于「让平台更好用」——**最高 ROI 的不是加功能，是把已经存在但没人知道的能力接出来**
（诊断包、pack-lint、make doctor、术语表、置信度中文化）。
