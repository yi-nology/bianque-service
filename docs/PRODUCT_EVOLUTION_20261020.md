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
| 3 | `ALERT_RULES.md:106-108` scrape `/readyz` | `/readyz` 返回 JSON，非 Prometheus 文本格式，直抓必失败；`probe_success` 只有 blackbox_exporter 产出 | `run_http.go:165-176`（行号已随 service 拆包订正：该文件现驻**仓库根**） | **高** |
| 4 | `UPGRADE_ROLLBACK_RUNBOOK.md:17-29` 滚动零停机 | Helm 是 `Recreate` + 单副本 | `deployment.yaml:8-12` | **高** |
| 5 | `BACKUP_DR_RUNBOOK.md:59-60` 恢复验收「`/health` 三绿」 | `/health` 的 checker 数量**动态**（db + 可选 mcp-url + 可选 mcp-tools），且响应是 ekit 信封不是裸 status 数组 | `run_http.go:160`（health 注册处） | 中（验收脚本误判）→ **✅ 本轮已修**（§8.7.4：改为「全绿，判据 `data.status=ok`」，并注明 checker 数动态） |
| 6 | `BACKUP_DR_RUNBOOK.md:14` 附件备份 / `:26` 只拷 `credentials.key` 与 `etc/` | 附件有独立目录 `data/attachments/`（`internal/conf/config.go:166`），备份步骤**没提它**，也未定义「库行 vs 磁盘文件」一致性快照方法 | `internal/service/attachment_svc.go:67` | 中（附件 404 风险） |
| 7 | `BACKUP_DR_RUNBOOK.md:8-16` 备份对象清单 | **清单无 Milvus/向量数据**；向量可重建但依赖 `rag.embedding`（与意图语义层、记忆检索**三主共享**） | `internal/conf/config.go:187-191` | 中 |
| 8 | `KEY_ROTATION_RUNBOOK.md:41` `bianque credentials rekey -env prod` | CLI 与参数对，但 `-env prod` 走 `conf.LoadFrom` 读**相对当前工作目录**的 `etc/config-prod.yaml`（`internal/conf/config.go:812-813`），运维在任意目录执行会「读取配置失败」 | 同上 | 中（易踩）→ **✅ 本轮已修**（§8.7.4：runbook 写明先 `cd` 到配置目录，或用 `-data` 指定数据目录） |
| 9 | `DEPLOY.md` §5 `curl /health` → `{"status":"ok"}` | 实际 `/health` 返回 ekit 信封 `{"code":0,"data":{"status":"ok","checks":[...]},"message":"success","trace_id":"..."}`；裸形态是 `/healthz`（存活），`/readyz`（就绪）另有其形 | `run_http.go:160`（注册）、`:165-176`（两个探针端点） | 中（验收脚本误判）→ **✅ 本轮已修**（§8.7.4） |
| 10 | `DEPLOY.md` §6 cluster「推荐 docker compose 一键部署」 | compose 也是**单副本**；双副本只在 systemd 段提 | `docker-compose.yml:1-8` | 中 |
| 11 | `AGENTS.md:13-14` 「web HTTP 唯一例外是 `hooks/useSessionEvents.ts`」 | policy 实际注册 **2 个**例外文件（多 `useOverviewActivity.ts`） | `docs/architecture-policy.yaml:370-373`（行号已随 policy 改写更新） | 中（纪律文档与机器策略脱节，下个代理会误判）→ **仍未修**：`AGENTS.md` 在并发会话在途面内 |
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
| **oekit/timertask** | [#19](https://github.com/oekit/timertask/issues/19) | v0.2.0 CHANGELOG「import 路径替换即可」误导——`timertask/redis` 是**独立 module**，须新增 require；与同仓 README 的说法矛盾 | 实测复现：`no required module provides package github.com/oekit/timertask/redis`；嵌套模块有独立 go.mod（proxy `.mod` 可见）。**✅ 已修复并发布 v0.2.1**：CHANGELOG 改为「API 不变，但 import 路径与 go.mod require **两处都要改**…需 `go get github.com/oekit/timertask/redis@v0.2.0` 新增 require 行」 |
| **oekit/core** | [#20](https://github.com/oekit/core/issues/20) | `config` 需要严格模式：未知键拒载 + 错误信息带合法键清单与嵌套路径 | `config/loader.go:61` 用非严格 `yaml.Unmarshal`；下游已自研一遍严格模式（仅 `mcp.servers` 段） |
| **oagentkit/llm** | [#9](https://github.com/oagentkit/llm/issues/9) | 成本计价要求调用方自带价格：建议内建模型价表（或模型档案带 pricing），并让「价格未知」不再静默记 0 | `cost.go` 的 `Record(..., costPer1K [2]float64)` 价格由调用方传；下游的 `llm.pricing` 整段注释掉 → 成本恒 0。**#13 正在本仓实现**（新增 `pricing.go`：`PriceTable`/`DefaultPriceTable`/`LookupPrice`/`ErrPriceUnknown` + 归一化 + 14 用例；`cost.go` 增 `PriceStatus`/`UnpricedCount`）→ 本条保留为需求单 |
| ~~oagentkit/llm~~ | ~~[#12](https://github.com/oagentkit/llm/issues/12)~~ **已撤回关闭** | 原提「缺结构化 HTTP 状态码通道」——**前提不成立**：llm 早就有 `httpStatus(err)`（`errors.As` 取 `*openai.RequestError.HTTPStatusCode`，**真 error 链**）+ `classifyByHTTPStatus` + `RetryHint`，注释明说「经 eino/网关包装后仍可穿透」；数字 marker 也早按词边界匹配 | 真正的缺口在**消费侧**（见 §8.6） |
| **oagentkit/mcpkit** | [#8](https://github.com/oagentkit/mcpkit/issues/8) | 需要统一的 server 自检 / 工具目录快照与差异（健康聚合 + 错误分类） | 仓内只有 `mcp/` 一个子包，无 selfcheck/health/toolcatalog；下游已自研 3 处 |
| **yi-nology/agent-harness** | [#10](https://github.com/yi-nology/agent-harness/issues/10) | 缺 CHANGELOG.md：v0.5.0 抬高 6 个依赖地板是**隐式 breaking**，下游构建直接红但报错不提原因 | 实测 tag 上 CHANGELOG.md → 404；两条下游断裂（obsx / timertask/redis）的报错均不指向迁移说明 |
| **oagentkit/matrix-tools** | [#17 补证据](https://github.com/oagentkit/matrix-tools/issues/17#issuecomment-6273162929) | 补 zip 层实测：问题分**两种形态**——①tag 树里根本没有 CHANGELOG.md（agent/runtime/skillkit）②有但缺自己版本段（其余 8 个）；前者「在 tag 上补段」无效，必须把生成放在打 tag 之前 | 11 模块逐个 curl + unzip 实测；另附 zip 层自查脚本 |
| **oekit/concurrency** | [#48](https://github.com/oekit/concurrency/issues/48) | [retry] 缺「带返回值的重试」原语：`Do` 只返回 error，装饰器型调用方只能自己重写退避+抖动（并丢掉 `DelayHint` 语义）；附 `Retry-After` 结构化判定的可用性讨论 | 宿主 `internal/llm/retry_model.go` 自写 122 行退避+抖动，与 `retry.backoff()` 同源另起一份；同仓另一处纯 error 路径用 `retry.Do` 落地顺畅 → 缺的只是「返回值」这一维 |
| **oagentkit/llm** | [#12](https://github.com/oagentkit/llm/issues/12) | 缺「结构化 HTTP 状态码」的传递通道：provider 非 2xx 转 error 时 status 丢失，宿主侧只能退回**裸数字文本匹配**判 429/413 | 宿主 429 判定是纯文本正则（`\b429\b`），误命中与漏判都驱动真实重试决策；外仓 `retry/httpx.RetryableWithHeaders` 已有正确形态但用不上（只认 httpx 自己的错误类型） |
| **yi-nology/agent-memory** | [#9](https://github.com/yi-nology/agent-memory/issues/9) | [recall] 需要「分桶配额 + 三路丢弃可观测」的**独立导出件**：目前与召回实现绑死，自造召回的宿主用不上 | 宿主召回是「词面轨+语义轨并集按 rank 归并+总预算截断」，**无桶**（主机/集群维度占比无区分）、**无丢弃原因计数**（被截掉的是哪一轨事后无法归因） |
| **yi-nology/agent-harness** | [#5 评论](https://github.com/yi-nology/agent-harness/issues/5#issuecomment-6279341841) | 宿主侧进展通报：toolfail/watchdog/delta/pending/reminder/drain 已接，剩余 **commitgate/guardset/toolname** 三包零引用 | 逐包复核（口径 `git ls-files -co --exclude-standard`）；并写明「已定案不引的五包不要重新评估」 |
| **yi-nology/agent-harness** | [#11](https://github.com/yi-nology/agent-harness/issues/11) | `forbid_import_regex` 分支**不应用** `negative_follow`——同一字段在两个分支语义不同，豁免静默失效（假红） | 实测复现（可复制程序 + 输出）：同一规则 + 同一夹具，import 分支 `violations=1`（豁免未生效），改写为 `forbid_regex` 后 `violations=0`。根因推断：import 分支走 AST，判据对象是 import 路径，源码行上的 anchor 无从定位；字段语义未在任何文档/注释中标注 |
| **yi-nology/agent-harness** | [#12](https://github.com/yi-nology/agent-harness/issues/12) | `Rule` 缺 `forbid_call_regex` / `allow_paths`：调用面禁令与路径白名单无法表达，消费方只能改写 policy 绕行 | v0.5.0 与 main 的 `Rule` 字段实测均无此二者；用这两个字段写「只经适配层引入」「web 侧禁裸 fetch」的 policy 在上游自校验里被判「规则无执行体」= 一条都判不了。绕行方案（`forbid_regex` + `scope_exclude`）已由本仓验证可用 |
| **yi-nology/agent-harness** | [#8 评论](https://github.com/yi-nology/agent-harness/issues/8#issuecomment-6279336987) | **前提已变**：archcheck v0.5.0 已下沉为可导入的包，宿主侧「复制实现」的理由消失 | v0.5.0 包头原文「宿主仓 import 它…**不复制一行实现**」；宿主副本与 harness **函数名逐字同形**（`buildModuleIndex`/`longestPrefix`/`ownerOf`/`dependencyViolations`…），且**缺 `facade.go`（门面包判定）+ `unregistered.go`（未登记包当天即红）** 两条规则 |

---

## 6. 明确未验证项

1. ~~**未跑 `go test ./...`**~~——**✅ 本轮关闭**：`CGO_ENABLED=0` + 沙箱缓存变量 + `GOPROXY=off` 全量执行 **EXIT=0、全绿**（含 `internal/tooling/archcheck`、`tools/servers/sshx`、`internal/obs`）。
2. **未启动二进制观测**——所有 HTTP 端点/探针/告警的结论均为读码所得。
3. **告警规则的实际 fire 行为未实跑**——只做了「指标名是否存在于 `internal/metrics/metrics.go`」的静态比对。
4. ~~**DB 连接池「缺省不限」未终证**~~——**✅ 本轮关闭**：`internal/repo/open.go` 现**显式传** `gormx.WithConnectionPool(maxIdle, maxOpen, lifetime)`，注释记录 `gormx` 的 `configurePool` 是 opt-in、缺省 `MaxOpenConns=0`（不限）；缺省值 `max_open=10 / max_idle=5 / lifetime=30m`（`conf.applyDefaults`）。注意参数顺序是 **(maxIdle, maxOpen, connMaxLifetime)**。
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

---

## 8. 本轮进展记录（2026-10-20 06:59–07:20）

### 8.1 已落地并复验

| 项 | 内容 | 复验 |
|---|---|---|
| **Docker 容器当 Linux 主机做诊断实测** | `scripts/diag-docker/run-diag-docker.sh` 全链路跑通：Debian+openssh-server 容器作被诊断主机，注入**真实故障**（tmpfs `/data` 100% 写满 + 服务反复重启 `bind: address already in use`）→ 平台 mock 模式起在 8982（沙盘 `/tmp/bianque-diag-docker`）→ 经**平台凭证平面**建 SSH 凭证 → tool 节点直调 ask-ops 只读采集 → **审批闸门真实触发并批准** → 取证 | **脚本退出码 0；自检 16 PASS + 1 NOTE**。含：SSH 采到容器真实磁盘占用与目录体积排行、采到反复重启日志、坏私钥被拒（旧实现会误报 ok）、连接池有界且生效值留痕（max_open=10 max_idle=5）、采集原文落 `bq_artifact` 且 >400 字符（完整原文非渲染层截断）、容器目标跳过 dmesg（跨租户泄漏面） |
| **置信度中文化** | `web/src/utils/vocab.ts` 新增 `CONFIDENCE_PLAIN` + `confidencePlain()`（未知取值原样透出）；接 3 处消费：`timeline/StepNode.tsx`、`timeline/VerdictCard.tsx`、`timeline/PlanReportView.tsx` | `tsc --noEmit` exit 0；`pnpm test -- --maxWorkers 4` **77 文件 / 585 用例全绿** |
| **成本「未配价」显式化** | `web/src/components/session/SessionHeader.tsx`：原先 `costUsd > 0 &&` 才渲染 → 改为三分支；**token 已消耗但成本为 0** 时显式显示「成本：未配置定价（token 已消耗，成本暂记 0）」并带补价表指引 | 同上（tsc 0 / vitest 585 绿） |
| **简化版控制台自我说明** | `internal/console/index.html` 顶部加黄底提示条：这是无 node 构建时的回退单文件页，完整控制台请用 `make build-console` 或 `bin/release/` 发行二进制 | 静态页，肉眼可验 |
| **README 依赖面陈述订正** | 原「私有模块：ekit/agentkit 已发布，`GOPRIVATE=git.enjoye.top/*` 走 direct 拉取」**已过期且有害**——`go.mod` 里 `git.enjoye.top` 只出现在模块路径自身（`grep` 计数 = 1），全仓依赖为公开 GitHub 模块；而 `GOPRIVATE` 绕过校验和与 AGENTS.md 纪律相悖。改为陈述「全公开 + 别配 GOPRIVATE」 | `grep -c git.enjoye.top go.mod` = 1（仅 module 行） |
| **README 专家面数字订正** | 原「55 专家全真实现（2 包/197 技能）」与 fresh clone 实况矛盾。实测：种子 **6 领域包 / 23 专家 / 18 技能**（`_shared` 另带 15 份共享提示词，**不是专家**）；oo-devops 是 market 产物、fresh clone 不存在 | `find` 逐包计数：os-basics 8 + 其余 5 包各 3 = 23；SKILL.md 18 |
| **2 小时自我唤醒** | cron `7d02e07d-691b-4b49-b284-547973215925`，`0 */2 * * *`（Asia/Shanghai），新会话模式；每轮读本文件作台账，按「查进展→挖新问题→落地改进→提 issue」四步走，纪律段已内嵌（并发会话避让、只读侦察优先、issue 查重、不泄露平台实现） | `cron_create` 返回 `status: active` |

### 8.2 并发会话在本轮已落地（我未重复做）

- `b7c89b87` — 3 条空壳告警修复 + **告警指标名一致性门禁**（对应 §4.2 #8）
- `6c4ff0ac` — **配置严格模式推广到整棵配置树**（未知键启动即拒）+ 抓出两处「配了从未生效」（对应 §4.3 #11）
- `0da0920c` — 凭证「测试」改**真认证探活**（此前 TCP 探活 = 坏私钥也报 ok）+ 采集原文落产物 + 探针语义门禁
- `bd7cd092` — SSH 批处理定界符改走 stdin（env 方案实测不成立）
- `a448787a` — **工具面收拢为单一入口** `bianque tool *` + 一键部署/自检
- `Makefile:113` — `make doctor` 目标（对应 §4.2 #6）；`Makefile:120` `check` 增 `probe-check alert-metrics-check`
- `docs/UPGRADE_ROLLBACK_RUNBOOK.md:17-26` — 滚动升级承诺按「当前交付物料是单副本 → 实际是停机窗口」订正（对应 §3.1 #1 的文档侧）
- `internal/repo/open.go` — **DB 连接池有界**（实测 `max_open=10 max_idle=5`，对应 §4.3 #12）
- README 自检工具链区（`bianque tool pack-lint/archcheck/routecheck/ts-gen --check/kbclean` + 诊断包导出 curl）已补（对应 §4.2 #5）

> **判据复盘**：本轮 §4.2 第一批 10 项里，**8 项已由并发会话完成**，
> 我只接手了剩下 2 项（置信度中文化 + 成本未配价提示）并额外补了 README 两处与
> 简化版控制台提示。**这说明台账路线图本身是有效的指挥棒**——多方并发时它让
> 不同会话落在不同条目上而不撞车。

### 8.3 本轮新暴露的问题（未修，留给下一轮）

1. **~~`internal/license/` 目录在并发会话中出现~~ → 已查实：并发会话正在实现 §2.7 的授权缺口**。
   `internal/license/{license.go,cli.go,license_test.go}` 提供：JSON + **Ed25519 签名**的 license 文件格式、
   **公钥编译进二进制**（改环境变量/换文件/改配置都拿不到企业能力）、无 license = community edition
   且**不阻塞启动**、license 存在但验签失败/过期 → 降级 community **并明确原因（不静默）**、
   以及 `bianque license show|verify|keygen|sign` 四个子命令（私钥不落仓）。
   该包的注释**直接引用了本文件 §2.7**——台账被并发会话读到了并当作待办在执行。
   **本轮未动这些文件**（在途）。**待下一轮复核**：它是否已接进运行期能力门禁
   （`HasFeature` 提到 `docs/LICENSE.md`，该文件本轮尚不存在）、edition 档位如何定义、
   验签失败时的降级是否符合「不静默」纪律。
2. **`scripts/diag-docker/` 脚本未进 `make check`**——它是真实环境验证（单测证明不了的那一层），
   但目前只能手动跑。可考虑加进 CI 的 nightly 或 `make doctor` 的可选深检段。
3. **README「2 包/197 技能」类数字会再次漂移**——本轮手工订正了专家面一处，
   但仓内还有多处硬编码数字（e.g. 技能数、e2e 段数）。正解是
   **从 `internal/agents/seed/` 生成 + CI 校验 README 与 seed 一致**（§4.2 遗留项）。

### 8.4 明确未验证项（本轮新增）

- `pnpm test` 全绿，但**未跑 `go test ./...`**（本轮无 Go 改动；且并发会话在途重构中）
- Docker 诊断实测用的是 **mock LLM 模式**（不花额度）——**真实 LLM 下的诊断质量未验证**
  （金标准评测复跑仍被 MaaS 订阅到期卡住，见 §2.8）
- 容器为 **Debian bookworm**；麒麟 V10 / openEuler / aarch64 目标机**未在本轮验证**

### 8.5 kit / agent-\* 生态深度使用盘点（只读侦察，已提 issue）

**方法与口径**：逐模块核对 oekit 24 个 / oagentkit 16 个 / agent-harness / agent-memory 的
能力面与宿主引用面。引用面统计用 `git ls-files -co --exclude-standard`——
**排除仓内 `.gomodcache-mavis/`**（该目录虽在仓内但已 gitignore，直接 grep 会把第三方源码算进来）。
外仓能力面以 **GitHub main 的 README/CHANGELOG** 为准（`gh api` 读），源码行号引用以仓内缓存版本为准。

**引用面基线（实测）**

| 外仓 | 已直接引用 | 零引用 |
|---|---|---|
| oekit | 13 个直接（pkg/logx/concurrency/bootstrap+metrics/middleware/hertz/gormx/kitx/network/registry/timertask） | core、nns、tracing（go.mod 里是 indirect，仓内零直接 import） |
| oagentkit | 9 个直接（agent/guardx/llm/mcpkit/obs/queue/rag/skillkit/textx） | runtime、toolgate（indirect） |
| agent-harness | 15 个直接 | budget、checkpoint、commitgate、tooldisclose、guardset、offload、toolname、archcheck |
| agent-memory | 4 个直接（types/store/ports/pipeline·entity） | pipeline/recall、pipeline/capture、pipeline/extractor、pipeline/promotion、storage/\*、lifecycle、operations、adapters |

> **完全未出现在 go.mod**（= 未评估）：`oagentkit/promptx`、`oagentkit/tools`、
> `oekit/{data,httpx,k8s,etcdx,redisx,workflow,nns-endpoint,kitex}`。

#### 最重的一条发现：857 行是 harness `archcheck` 的自造副本

`internal/tooling/archcheck/`（deps.go 336 + main.go 521 = **857 行生产码**）与
harness v0.5.0 的 `archcheck` **函数名逐字同形**
（`buildModuleIndex`/`moduleImportPath`/`longestPrefix`/`ownerOf`/`dependencyViolations`/
`scanModuleImports`/`isMatrixOrg`/`extAllowed`/`matchesPrefix`/`firstSegment`），
且**缺两条规则**：`facade.go`（门面包判定）与 `unregistered.go`（**未登记包当天即红**——
这是「policy 拓扑表变成死条文」的直接解药）。

而 harness v0.5.0 的包头原文正是：

> 所以这一层被下沉成包：宿主仓 import 它、喂自己的 policy、拿自己的判定结果，**不复制一行实现**。

**AGENTS.md:296 那句「锁在 `package main` 里不可导入」已过期**（v0.5.0 已下沉为包）。
→ 已在 `agent-harness#8` 追加评论通报前提变更 + 宿主要做的三步（换包 → policy 重新对账 →
预留声明加注释防长回死条文）。

#### 重复实现清单（按接外仓的性价比排序）

| 序 | 宿主自造点 | 外仓对应 | 代价 | 建议 |
|---|---|---|---|---|
| 1 | `internal/tooling/archcheck/`（857 行 → 本轮 1211 行：判据面补齐 + 未登记包兜底） | `agent-harness/archcheck`（v0.5.0 可导入） | **中**（原判「低」**被本轮实测推翻**） | **判据面已对齐、换执行体留待下一轮**：实测 harness v0.5.0 与 main 的 `Rule` 缺 `forbid_call_regex`/`allow_paths`，且 `forbid_import` 分支**不应用** `negative_follow` → 直接换执行体会**静默失去 `repo-no-upward` 的豁免**（→ 上游 #11/#12）。本轮先把 policy 改写成两执行体可判形态，并加**双执行体一致性门禁**（§8.7.3），换执行体随之变成机械动作 |
| 2 | `internal/llm/obs.go:97 NewUsageHandler`（176 行） | `oagentkit/llm.NewUsageHandler` + `WithUsageLabels` + `WithCallCounter` | 低-中 | **接外仓**。宿主版**漏了外仓版的 `OnEndWithStreamOutputFn` 流式分支**与「Client 侧已记账自动跳过」防重标记——**一旦本仓开流式，宿主版一条记录都不产生** |
| 3 | `internal/obs/otel.go:26 InitOTel`（101 行） | `oekit/tracing.Init` + `gormotel`/`redisotel`/`httpotel`/`traceid` | 中 | **接外仓**。额外收益：接 `gormotel` 让 **DB 调用有 span**（当前零 DB span）；`traceid` 确立 trace_id 唯一真相源 |
| 4 | `internal/search/searxng.go`（137 行） | `oagentkit/tools/websearch` | 低 | 接外仓 |
| 5 | `internal/llm/retry_model.go:93`（122 行退避+抖动） | `oekit/concurrency/retry`（缺返回值维 → 已提 #48） | 中 | 换泛型 `DoValue` 后接 |
| 6 | `internal/accesslog/accesslog.go`（231 行） | `oekit/middleware.WithAccessLogSink` | 中 | **部分接**：采集层委托，落库/打码/保留期清扫留本仓（宿主多出 XFF 采信边界、share 路径打码、保留期清扫） |
| 7 | `tools/servers/askops/readonly_parse.go`（360 行 shell 词法层） | `oagentkit/tools/bashguard`（真 shell AST） | 中 | **部分接**：结构层换 bashguard，**域白名单保留本仓**（708 行是领域资产） |
| 8 | `internal/conf/` 全套（1742 行） | `oekit/core/config` | 高 | **保留自造**：env 优先级语义相反（core=yaml>env>default，宿主=env>yaml，改=改安全姿态）；仅严格模式部分与 `oekit/core#20` 对齐 |
| 9 | `internal/service/memory_svc.go`（1019 行记忆三段） | `agent-memory/pipeline/*` | 高 | **保留自造**：宿主记忆是域形状（host/cluster/team），M7-b2 已裁定不接召回链；`internal/memstore/` 已实现 `store.Store` 契约（**持久化面已对齐**）。只评估 recall 的「桶/丢弃」两件套 → 已提 #9 |
| 10 | `internal/engine/runner/tools_plane.go:260` 守卫链 | `agent-harness/guardset` | 中 | **待评估**：宿主各守卫独立拒绝、先拒者收口 → **模型一次只听得到一个理由** |
| 11 | `internal/llm/{breaker_model,governor,auxbudget}.go` | `oekit/concurrency/{breaker,syncx,ratelimit}` | — | **已接外仓**，自造面只是 eino 装饰器适配 → 无需动作 |
| 12 | `internal/cluster/leasestore.go:23 TryAcquire` | `oagentkit/queue/worker` | — | **已接外仓** → 无需动作 |

#### 明确不动（治理设计，非缺陷）

- 链编排（`chain_nodes*.go`，含并行分支 DAG）——与 `oekit/workflow` 不是同一层（与 `checkpoint` 不引同理）
- `internal/llm/router.go`（slug→链路由）——与 `llm.StageRouter`（stage→generator）语义不同
- `internal/conf/config_env.go` 的 env 优先级——**刻意与 core 相反**（生产密钥经环境注入，配置文件只作兜底）
- `readonly_guards.go` 的域白名单（redis 只读表/SQL 首词表/docker·kubectl·systemctl 子命令白/流式挂起黑）——领域资产
- `oekit/httpx` 的重试/熔断面——`BATCHES.md:355` 已裁定不适配（IM 不重试 / markettool 一次式 / OIDC 一次式）
- `oekit/redisx`——锁面已由 `queue/worker` 承担，剩余面本仓无需求
- 已定案不引的 5 个 harness 包（budget/checkpoint/tooldisclose/offload/toolfail）——`AGENTS.md:666-688` 有逐条理由，**不重评**

#### 本轮因盘点新增的外仓 issue（已提）

| 仓 | issue | 主题 |
|---|---|---|
| oekit/concurrency | [#48](https://github.com/oekit/concurrency/issues/48) | [retry] 缺带返回值的重试原语（`DoValue`），装饰器型调用方只能自己重写退避+抖动 |
| oagentkit/llm | ~~[#12](https://github.com/oagentkit/llm/issues/12)~~ **已撤回关闭** | 原提「缺结构化 HTTP 状态码通道」——**前提不成立**，llm 早已有 `httpStatus`/`classifyByHTTPStatus`（真 error 链）+ 词边界数字 marker。已发评论说明并关闭；真正的缺口在宿主侧（§8.6） |
| yi-nology/agent-memory | [#9](https://github.com/yi-nology/agent-memory/issues/9) | [recall] 需要「分桶配额 + 三路丢弃可观测」的独立导出件 |

#### 盘点自身的未验证项（不得当作已核实）

1. ~~切到 harness `archcheck` 后 policy 会不会立刻红~~——**✅ 本轮已实跑并关闭**（§8.7）：
   改写前 harness 跑本仓 policy `blocking=3`（2 条「规则无执行体」+ `internal/license` 未登记）
   → 改写后 `blocking=1`（仅 `internal/license`）→ 补登记后 **blocking=0**；
   `biz/model/*` 由 policy 的 `ignore_dirs` 豁免，未误报；
2. `commitgate` 接入的真实收益——**宿主是否真存在「两条分支都赢」的竞争窗口未逐行核实**；
3. ~~`llm.NewUsageHandler` 切换后是否双计~~——**✅ 本轮已核并关闭**：宿主走
   `agentkitllm.NewOpenAIProvider`（`internal/llm/router.go:124,163,293,320`、
   `internal/service/settings/settings_llm.go:661`），**不走** `akllm.Client`，
   故**不双计**（`oagentkit/llm` 的防重标记只在 `Client.OnUsage` 路径打）；
   宿主 `internal/llm/obs.go` 缺 `OnEndWithStreamOutputFn` 是**潜在**缺口而非当前缺陷
   （流式用量由 `internal/engine/runner/runner.go:184-188,470-471` 的 `cfg.OnUsage` 通道接），本轮不动；
4. `guardset` 切换对 golden 用例的影响——未跑 golden（且 `auth.anon_quota` 缺省 5 问/天、
   runner 须用 admin 身份、单例预算 1800s）；
5. `oekit/tracing.Init` 能否平替 `internal/obs/otel.go`——`Config` 字段未逐条比对；
6. 宿主 20+ 处 `http.Client` 中哪些真需要 SSRF 拨号守卫——只做了静态列举，未逐个判定 URL 可控性；
7. 各外仓仓内缓存版本 ≠ 最新版（能力面以 GitHub main 为准，行号以缓存版本为准）。

### 8.6 自查纠错：本人提的 `oagentkit/llm#12` 前提不成立，已撤回关闭

**这是本轮最重要的一条纪律记录，且错的是我自己。**

我在给 `oagentkit/llm` 提 #12「缺结构化 HTTP 状态码的传递通道」时，
**没有先读完该仓的 `errors.go`**，就基于「宿主侧在用裸数字文本匹配判 429」这个观察
推断「外仓缺这个能力」。提完复核时才发现：

```go
// llm/errors.go
// httpStatus 提取结构化 HTTP 状态码（0 = 未知）。
// 优先 errors.As 提取 go-openai 的 RequestError；错误链经 eino/网关包装后仍可穿透。
func httpStatus(err error) int {
	var re *openai.RequestError
	if errors.As(err, &re) {
		return re.HTTPStatusCode
	}
	return 0
}
```

外仓**早已有**结构化状态码通道（`httpStatus` + `classifyByHTTPStatus` + `RetryHint`），
连数字 marker 的词边界处理都做了（`containsMarker`：注释举例「429 不得命中 failed after 1429ms」）。

**已发评论说明并关闭 #12**（`reason: not planned`），评论里写明「真正的缺口在消费侧」。

**真正的缺口在宿主侧（本仓）**：

- `internal/llm/retry_model.go:80` 仍是自写文本正则
  `var throttleRe = regexp.MustCompile(`(?i)(?:\b429\b|\brate[_-]?limit)`)`；
- 全仓 grep `RetryHint` / `classifyByHTTPStatus` / `RequestError` / `akllm.` → **零命中**，
  即**外仓已有的结构化分类器完全没被接**。

**下一轮建议的改法（安全形态，不在本轮动手）**：

1. **结构化优先 + 文本兜底**（与 `dispatchErrorClass` 的两级形态同款）：
   先 `errors.As` 取 `*openai.RequestError.HTTPStatusCode` 判 429，
   **链上判不出时再回落现有 `throttleRe`**——**兜底必须留**，
   否则一旦某条 provider 路径的 error 链不带该类型，429 会**静默不再重试**
   （漏判方向 = 放弃自愈，代价不对称）。
2. **不要**直接删 `throttleRe`——AGENTS.md 已记三次在此判定式上翻车
   （加上下文词 → 漏判裸 429；加词族 → 把误判源从数字换成单词）。
3. **需要真实 429 才能验**：单测造不出「eino 包装后仍带类型」的 error 链形态，
   必须有真实网关 429 响应（或构造同构 error 链的替身）才敢切。

**教训（已可推广）**：
> **提「某仓缺 X 能力」之前，必须先把那个仓的源码读完**——
> 宿主侧的存在（自造轮子）**不能推出**外仓侧的缺失。
> 两侧都可能是「已经有了没接」或「已经有了但只有一半」。
> 正确问法是「外仓有没有」，不是「宿主没有，外仓大概也没有」。

这条比本轮提的任何一条 issue 都值钱——它同时约束了「侦察结论必须实测复核」
在**跨仓 issue 提报**这个动作上的形态：复核的对象不只是「本仓的说法对不对」，
还包括「**被提仓的事实基础对不对**」。

### 8.7 本轮进展（2026-10-20 08:00–09:20）：archcheck 判据面对齐 + 双执行体一致性门禁

**本轮一句话**：把「宿主执行体 vs agent-harness 执行体」从**两份各判一套的实现**，
收敛成**一份 policy + 两套同构判据面 + 一条会红的差异断言**；顺带把 policy 里两处
死条文（`dependency_direction` 段、宿主专有的 `forbid_call_regex`/`allow_paths` 两字段）
接上执行体。

#### 8.7.1 查进展：台账自身的三处失效结论（本轮订正）

- §8.5 把 `internal/tooling/archcheck/`（857 行）列为「接外仓、**代价低**」——**实测推翻**：
  harness v0.5.0 与 main 的 `Rule` 结构**缺** `forbid_call_regex` / `allow_paths`
  （本仓两条规则正是用这两个字段承载的），且 `forbid_import` 分支**不应用** `negative_follow`
  → 直接换执行体会**静默失去 `repo-no-upward` 的豁免**。代价不是「低」，
  是「换完要重新对账 11 条规则 × 2 种判据面 + 输出格式契约」。
- §3.2 #5 / #8 / #9 三条文档漂移本轮**已修**（§8.7.4）。
- §6 #1（全量 `go test ./...`）本轮**关闭**（EXIT=0 全绿）；#4（连接池缺省）**关闭**。

#### 8.7.2 落地一：宿主执行体的判据面对齐 harness（`internal/tooling/archcheck/`）

| 项 | 改前 | 改后 | 为什么 |
|---|---|---|---|
| `forbid_import_regex` 判据对象 | 源码行文本 | **AST import 路径** | 行文本会漏 `import e "x"` / 块内裸路径（门禁变绿），也会把注释里提到路径的行误判成依赖（门禁变红）；字段名本意就是 import 路径 |
| `forbid_regex` | **不存在** | 新增（逐行；`//` 注释行不判） | harness 已有该字段；调用面禁令（如 web 侧裸 fetch）需要它 |
| `scope_exclude` | **不存在** | 新增（精确文件 / 目录前缀） | harness 已有；替代 `allow_paths` 表达豁免面 |
| `forbid_call_regex` / `allow_paths` | 宿主专有 | **删除** | 两个执行体字段集分叉 = policy 回到「各写一遍」 |
| `severity` | **不存在** | 新增（error 阻断 / warn 仅报告） | 同 harness |
| `only_test` | **不存在** | 新增（三态测试面） | 同 harness；旧实现把 only_test 当「必须等于 isTest」，会整批跳过测试文件 |
| `negative_follow` 生效面 | 两个分支都应用 | **只在文本判据分支** | AST 分支的判据对象是路径，源码行上的锚无从定位——harness 就是这个语义 |
| 规则无执行体 | 静默跳过（活规则） | **硬错误退出 2** | 字段名写错 = 规则永不报警，而门禁看上去一切正常 |
| `dependency_direction` 段 | **死条文**（宿主 struct 无此字段） | 接上：`ext_prefixes` → 受管包面（原先硬编码在 `deps.go` 的矩阵三域）、`ignore_dirs` → 未登记包豁免 | 硬编码 = policy 改了对宿主不知道 |
| 未登记包兜底 | 无（宿主缺 `unregistered.go`） | 新增 `unregistered.go` | 宿主缺这条时，harness 当天抓出的 `internal/license` 缺口在宿主侧**根本看不见** |

policy 侧同步改写 4 条（`docs/architecture-policy.yaml`）：

- `service-subpkg-no-root-import`：尾引号 `internal/service"` → `internal/service$`。
  **旧形态在 AST 判据下是「一条都匹配不上」的活规则**（harness 侧实测 hit=false）。
- `repo-no-upward`：改走文本判据（豁免要生效），anchor 由 `engine/` 改为
  **命中串的完整前缀** `git.enjoye.top/.../internal/engine/`——anchor 落在命中串内部时
  两个执行体的豁免判定会分叉（实测：改回 `engine/` 后两个执行体都**不**豁免）。
- `agent-memory-single-entry`：`forbid_call_regex` + `allow_paths` → `forbid_import_regex` + `scope_exclude`。
- `web-fetch-client-only`：同上 → `forbid_regex` + `scope_exclude`。

modules 段补 `internal/license`（**harness 的未登记包兜底当天抓出的真缺口**：
该包目录含生产 Go 文件却不在任何 root 下，对依赖方向门禁完全隐形）。

#### 8.7.3 落地二：双执行体一致性门禁（`internal/tooling/archcheck/parity_test.go`）

判据面漂移的失效形态是**静默**的：两边各跑一遍、各自报绿，门禁看上去一切正常。
本轮把它变成红灯：

- `TestParityOnRealRepo`：真实仓库上宿主与 harness 对同一份 policy 的**逐条规则**判定必须一致
  （比对 `规则 × 路径 × 行号`）。
- `TestHarnessFullRunIsClean`：harness 全量执行（含未登记包兜底、policy 自检、门面包兜底）
  必须零违规零阻断——覆盖宿主**没有**的那几条，它们只在上游执行体里存在。
- `TestParityRuleFixtures`：11 条规则各一组「**必然违反**」夹具，两个执行体都必须判出；
  另带「合规样本必不报」与「豁免面样本必不报」。
- `TestParityNegativeFollowExemption`：`engine/statemachine` 豁免在两个执行体下都成立
  （该包已迁出本仓，只能靠夹具验）。
- `TestPolicyUsesOnlySharedFields`：policy 不得出现「只有一个执行体认识」的字段。

**变异验证（证明这组测试能红，不是绿的摆设）**：

| 变异 | 期望 | 实测 |
|---|---|---|
| `service-subpkg-no-root-import` 正则回退成尾引号形态 | 红（活规则） | ✅ 红：`规则 … 的「必然违反」夹具没被宿主执行体判出——这条规则现在是活规则` |
| `repo-no-upward` 的 anchor 回退成 `engine/` | 红（豁免失效） | ✅ 红：两个执行体都把豁免样本判成违规 |
| 还原 policy | 绿 | ✅ 绿 |

#### 8.7.4 落地三：文档卫生三处（§3.2 #5 / #8 / #9）

- `DEPLOY.md` §5：`/health` 是**统一信封**
  `{"code":0,"data":{"status":"ok","checks":[...]},"message":"success","trace_id":"..."}`；
  裸 `{"status":"ok"}` 在 `/healthz`（存活），`/readyz`（就绪）另有其形；
  并写明 `checks` 条数**随启用组件动态变化**，核对看 `data.status`。
- `docs/BACKUP_DR_RUNBOOK.md` §4：「`/health` 三绿」→「全绿（`data.status=ok`）」，
  注明不要按固定项数核对。
- `docs/KEY_ROTATION_RUNBOOK.md` §3/§4：`rekey -env prod` 读的是**相对当前工作目录**的
  `etc/config-prod.yaml`（`internal/conf/config.go:812-813`）——部署机上先 `cd` 到配置目录，
  或用 `-data` 指定数据目录。

#### 8.7.5 新提外仓 issue（2 条，带实测复现）

| 仓 | issue | 主题 |
|---|---|---|
| yi-nology/agent-harness | [#11](https://github.com/yi-nology/agent-harness/issues/11) | `forbid_import_regex` 分支**不应用** `negative_follow`——同一字段在两个分支语义不同，豁免静默失效（假红） |
| yi-nology/agent-harness | [#12](https://github.com/yi-nology/agent-harness/issues/12) | `Rule` 缺 `forbid_call_regex` / `allow_paths`——调用面禁令与路径白名单无法表达（附已验证的绕行方案） |

#### 8.7.6 复验

- `make architecture-check` → 11 条规则全 ✅ + `✅ module-dependency-direction`，EXIT=0。
- `go test ./internal/tooling/archcheck/` → 全绿（11 条必触发夹具 + 2 次变异验证）。
- `go test ./...` → EXIT=0 全绿。

#### 8.7.7 遗留（留给下一轮）

1. **换执行体本身仍未做**（宿主 1211 行 → 调 harness 的 `Load`/`Run`）。本轮已把**判据面**对齐
   并加了一致性门禁，换执行体变成机械动作；但**输出格式契约**仍在：
   `scripts/doctor.sh:98-107` 的 `summary_line` 取输出首/末行，且 `AGENTS.md` 里有
   「archcheck 10/10」这类计数表述——换之前要一并处理。
2. **`AGENTS.md` 的两处脱节仍未订正**（§3.2 #11 web 例外数、#12 hub-inner 来源）——
   该文件本轮仍在并发会话在途面内，**未动**。
3. **宿主 `deps.go` 仍是 harness `deps.go` 的实现副本**（本轮只把 policy 的
   `dependency_direction` 段接上了，实现本身仍各写一遍）——换执行体时一并消掉。
4. **§6 #8**（`go mod verify` 报 2 个模块 dir has been modified）仍未追查。

### 8.8 续轮（2026-10-20 09:55–10:25）：上游两个 issue 已修 → 判定执行体整个切过去

**触发**：用户通报「你提的 issue 全部修复」——上游 `agent-harness` 把本轮提的
[#11](https://github.com/yi-nology/agent-harness/issues/11)（`forbid_import` 分支不应用
`negative_follow`）与 [#12](https://github.com/yi-nology/agent-harness/issues/12)
（`Rule` 缺 `forbid_call_regex`/`allow_paths`）都修了，并发了 v0.6.0 / v0.6.1 / v0.6.2
（#11 的修复在 v0.6.1 的 `5c1415e`；#12 按**方案 2** 交付：文档化等价表达，不加字段）。

**为什么这解锁了上一轮留下的活**：§8.7.7 遗留 #1「换执行体」当时的阻塞是两条——
①上游缺两个字段（#12）；②import 分支不认豁免（#11）。两条都修完后，
「**判据面只剩一份**」从「需要小心对齐」变成「机械动作」。
（§8.7.2 / §8.7.3 描述的是**已被本节取代**的中间态：那时宿主与上游各有一份判定实现。）

#### 8.8.1 落地：宿主 `internal/tooling/archcheck` 瘦身为薄壳

| 项 | 改前 | 改后 |
|---|---|---|
| 判定实现 | 宿主自造 1211 行（main.go 757 + deps.go 320 + unregistered.go 134） | **0 行**——判定全在 `agent-harness/archcheck` |
| 模块依赖方向 | 宿主 `deps.go` 自造一份（函数名逐字同形） | 上游 `deps.go` |
| 未登记包兜底 | 宿主 `unregistered.go`（上一轮刚补） | 上游 `unregistered.go` |
| policy 自校验 / 门面包 | 宿主**没有** | 上游有（**覆盖面上游更强**） |
| 宿主职责 | 判定 + 渲染 | **定位仓根 + 加载 policy + 渲染报告**（约 120 行） |
| 依赖 | agent-harness v0.5.0 | **v0.6.2**（连带抬高 4 个依赖地板：obs v0.9.1 / runtime v0.7.1 / textx v0.6.1 / oekit-pkg v0.17.0） |

输出契约保持并加强：`scripts/doctor.sh` 取**末行**作结论行 → 末行仍是
「架构治理检查通过。」；失败时改为「架构治理检查未通过：N 项阻断违规。」
（比改前更明确：改前失败时末行是一条违规明细，医生摘要看到的是明细而不是结论）。
开头新增**覆盖行**「执行体 + 规则条数」——用来证明「门禁确实跑了、跑了多少条规则」，
条数取自执行体清单而非手写（手写的条数会与实际执行的条数漂移）。

#### 8.8.2 policy 随判据面统一再收口两处

- `repo-no-upward` 改回 **import 判据面**（上游 v0.6.1 修好豁免后，import 分支能认
  `negative_follow` 了；收边界用 `(/|$)`，anchor 写在**路径片段**上）。
- 其余 6 条 import 规则的收边界统一成路径面写法 `(/|$)`——原先 `["/]` 里的引号在
  import 路径面里**永远匹配不到**（死分支，留着只会误导下一个改规则的人）。

#### 8.8.3 「活规则」防线改钉在 policy 契约测试上

宿主不再有判定实现，故上一轮的「双执行体一致性测试」**没失去意义、只是换了对象**：
从「宿主判定 vs 上游判定必须一致」变成「**policy 写法没退化成活规则**」——
`internal/tooling/archcheck/policy_contract_test.go`：

- 11 条规则各一组「**必然违反**」夹具，必须真被上游执行体判出（防正则/字段名/判据面用错）；
- 豁免面样本（`scope_exclude`）必须**不**报；
- `negative_follow` 豁免必须真生效（`repo-no-upward` 的 `engine/statemachine`）；
- **新增**：import 判据面上的豁免（上游 v0.6.1 修的那处，用上游 issue 里的原始复现形态钉住）；
- policy 不得使用上游 `Rule` 结构之外的字段；
- 上游执行体跑本仓 policy 必须零违规零阻断（覆盖宿主没有的：policy 自校验 / 未登记包 / 门面包）。

#### 8.8.4 复验

- `make architecture-check` → EXIT=0（上游执行体 13 条规则：policy 11 + 依赖方向 + policy 自检）；
- `go test ./...` → EXIT=0 全绿（**依赖地板抬高 6 个模块之后仍全绿**）；
- `go test ./internal/tooling/archcheck/` → 全绿（11 条必触发夹具 + 2 类豁免）；
- `make fmt-check` / `go vet` → 净。

**复验窗口说明（别把并发中间态算成本轮回归）**：全量 `go test ./...` EXIT=0 是在
**10:05** 测得的（本轮改动落地后、并发会话 10:00 那轮开始拆
`internal/engine/scheduler/intent*` 子包**之前**）。10:15 之后并发会话处于
**中间态**（文件已挪进子包、接线未完成），此时全量 build 会红
（`undefined: IntentRouter` / `ClarifyOption` / `GuideCard` / `Deps` 等）——
**不是本轮改动引入**（这些符号都来自并发会话自己那批重命名，如
`internal/engine/scheduler/scheduler_types.go → contract/deps.go`）。
该中间态下 `make architecture-check` 会 **EXIT=2**，原因是
`go run ./cmd/tool archcheck` **编译不出主二进制**（`go run` 要先编全树），
**不是 policy 判定失败**；本轮改动面本身仍全绿：
`go test ./internal/tooling/archcheck/` 绿（该包不依赖 internal/engine）、
`go build ./internal/tooling/...` 绿。
提交时**只暂存本轮路径**（`internal/tooling/archcheck/` + policy + 文档 + go.mod/go.sum），
不碰并发会话在途的 `internal/engine/**`。

#### 8.8.5 连带订正与遗留

- **AGENTS.md**（该文件已 2 小时无并发在途，本轮可动）：①架构治理段的执行体指向
  （原指 `internal/tooling/archcheck/deps.go`，该文件已删）②harness#7 的「推论（留给下轮）」
  （已落地：v0.5.0 起可导入包，本轮已切换）③web HTTP 豁免面数（§3.2 #11：实际 2 个文件）。
- 遗留：①`internal/llm/obs.go` 仍未接 `oagentkit/llm.NewUsageHandler`（§8.5 清单第 2 项）；
  ②§3.2 的 #12（hub-inner 来源）与 #1–#4/#6–#10 未处理；
  ③`go mod verify` 的 2 个模块「dir has been modified」仍未追查。
