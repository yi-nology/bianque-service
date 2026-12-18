# bianque（扁鹊）· 智能

> 声明纪律：本 README 只写已被测试/实弹钉住的能力；设计未实施的能力只在
> `docs/superpowers/specs/`（头部带状态行），待办与已知缺口在 [`bianque-pending.md`](bianque-pending.md)。

基于 **agentkit + ekit + Hertz + Eino** 的多智能体协作平台（专业角色 + 工作流 + 治理闸门），取代 OpenCode 版 `kyaiops-agents`。
内置运维场景覆盖 Linux 服务器（Ubuntu/CentOS/麒麟 V10 服务器与桌面/openEuler 等），也支持研发交付、产品数据等通用专业角色。**角色与流程资产外置**：专家=外置领域包（`experts/` 目录，首次启动自动落盘种子参考包；`_shared/<dir>/` 存放平台级角色），新领域接入=放包+挂 MCP 工具，平台代码零改动（包格式契约见 [`docs/PACK_GUIDE.md`](docs/PACK_GUIDE.md)）；控制台扩展中心（「专家/技能/MCP/凭证」页+插件市场）可启停/重载/编辑/装包；凭证为第四平面（SSH/K8s 凭证声明式类型+加密存储+MCP 注入；`llm_api` 类型=用户自带 LLM 端点直连推理链（批次二百五十七），见 [`docs/CREDENTIALS_GUIDE.md`](docs/CREDENTIALS_GUIDE.md) §6）。平台画像见种子包 `internal/agents/seed/_shared/prompts/platform-matrix.md`。
望闻问切——采集、判读、根因、方案；治理前置，权限即拓扑。

**四条对外通路**：控制台（人用）｜MCP 工具面（模型用）｜OpenAI 兼容端点（SDK 用）｜
**外部接入面**（把工作流嵌进别的程序：挂件 + REST + Go SDK，见 [`docs/EXTERNAL_INTEGRATION.md`](docs/EXTERNAL_INTEGRATION.md)）。

- 设计文档：[`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md)（模块边界与数据流）｜工程约定：[`docs/ENGINEERING.md`](docs/ENGINEERING.md)
- 完成度检查：[`docs/DONE_CHECKLIST.md`](docs/DONE_CHECKLIST.md)（9 维 gate）｜待办：[`bianque-pending.md`](bianque-pending.md)
- 近期能力面（批次四百一十三~四百五十一）见下方「近期能力面」；逐批明细见 [`CHANGELOG.md`](CHANGELOG.md) 与 [`BATCHES.md`](BATCHES.md)

## 快速开始（standalone，零外部依赖）

```bash
# 单测 / 门禁（依赖面全为公开 GitHub 模块，见下方「依赖面」说明）
go test ./... -count=1
make verify        # 提交前门禁聚合（= ci-verify 22 项 + lint）
make check         # 完成度聚合（= ci-verify + race + tools-test）

# 自检（一条命令看全貌：工具面二进制 / 领域包 / 架构门禁 / IDL 漂移 / 配置）
# 有问题即非零退出，CI 可感知
make doctor

# mock 模式启动（不花 LLM 钱；意图走关键词表，agent 回复为占位报告。
# 注意：不配 API key 时等价于 mock——总览页会出现常驻 MOCK 横幅，报告结论带「占位」字样）
make tools-dist                             # 构建工具面二进制（tools/ 随仓 → tools/dist/）
BQ_LLM_MOCK=1 make run                     # ← 用 make run，不要直接 go run（见下）

# ⚠️ 必须用 `make run` 而不是 `go run ./cmd/bianque`：make run 会注入 BQ_TOOLS_BIN。
#    直接 `go run ./cmd/bianque -env local` 时该变量为空 → etc/config-local.yaml 里 6 个
#    enabled 的 MCP server 的 ${BQ_TOOLS_BIN} 展开为空 → 整 server 被剔除并打
#    ERROR 日志 → **平台能起、界面能点，但第一次诊断的每一项证据都写
#    「工具不可用，未能采集」**。用户会判定「平台是坏的」，实际只差一个变量。

# mock 审批演练（默认占位回复无执行类方案，审批闸门链在 mock 上黑盒不可达；
# 置位后故障链会话确定性产出审批单，可端到端验收 提审→决策/超时 deny/L4 双确认。
# 1=风险 2 档（restart）；4=风险 4 档（delete，触发 L4 双确认短语）。BQ_MOCK_PLAN 显式方案优先）
BQ_LLM_MOCK=1 BQ_MOCK_FORCE_APPROVAL=1 go run ./cmd/bianque -env local

# 实弹：真实 LLM（key 走 env 注入，名字由 etc/config-local.yaml 的 llm.api_key_env 决定）
export OPENAI_API_KEY=sk-...
go run ./cmd/bianque -env local
```

> 依赖面：**全部为公开 GitHub 模块**（oekit / oagentkit / yi-nology）——`go.mod` 里
> `git.enjoye.top` 只出现在模块路径自身，**无私有域依赖**。别为拉本仓模块配
> `GOPRIVATE=git.enjoye.top/*`：那会绕过校验和（AGENTS.md「不要用 GOPRIVATE 绕过」纪律），
> 且对 CI 与其他开发者都是倒退。
> 工具生态（原 bianque-tools 仓）已于 2026-09-19 **并入本仓 `tools/`**（monorepo）——
> fresh clone 即完整可构建，无 replace、无第二仓依赖；历史存档于开发机 attic/（2026-09-22 MCP 工程收敛，独立仓 bianque-tools/aiops-tools 归档）。

控制台（React + antd，默认构建回退单文件页）：

```bash
make build-console        # 从前端兄弟仓 dist 注入 cmd/bianque/web/dist 并嵌入二进制（前端构建在 bianque-frontend 跑 pnpm build）
./bin/bianque -env local  # 打开 http://127.0.0.1:8900/console
```

开发热更：`cd web && pnpm dev`（vite :5173，`/api` 代理到 :8900）。

> 生产部署（docker compose 单机 / Kubernetes Helm、镜像发布、离线安装）见部署仓
> [yi-nology/bianque](https://github.com/yi-nology/bianque)。

## 专家可插拔（平台化）

- 专家定义外置于 `experts/` 领域包（文件管定义、页面管状态）；改包文件后控制台「专家」页点重载即热生效
- 启停立即生效：路由 miss 留痕（决策树「插拔闸门」节点）、扇出剔除、链内兜底拦截；基座/安全红线锁定不可禁用
- API：`GET /api/v1/experts` · `POST /api/v1/experts/enabled` `{slug,enabled}` · `POST /api/v1/experts/skills` `{slug,skills,reset}`（页面挂摘技能，立即生效） · `GET/POST /api/v1/experts/content`（角色定义读写：agent.yaml + 提示词；写回原文件 + reload 热生效，失败自动回滚） · `POST /api/v1/experts`（新建，`pack=_shared` 落平台级角色目录） · `POST /api/v1/experts/reload`
- 技能组合：专家 `skills:` 跨包自由引用包内/`_shared` 技能，页面挂摘覆盖文件基座（`reset:true` 恢复）；`--init-experts` 可强制补缺种子文件（不覆盖已有）
- 三平面契约（完整版已落地）：SKILL.md frontmatter `version`/`maturity`/`requires_mcp`/`provides`/`deprecated`（`_shared` 缺省 frozen；弃用到期仍被引用 → reload 400）；专家 `skills` 支持 `{name, version 区间, optional}`（无挂摘时区间不满足 → 400，有挂摘整专家跳过）；`<包>/mcp/<server>.yaml` 工具面契约清单（对账全警告级）；pack.yaml `depends_on`/`provides`/`requires_credentials`。装配血缘单源 `Lineage`：`GET /api/v1/lineage?focus=&depth=` 邻接子图，reload 响应带结构化 `impact`（版本/成熟度/弃用/工具面/引用边跃迁），控制台血缘跨页跳转 + 影响面 Drawer。作者工具链 `make pack-lint`（与 reload 同一校验矩阵，已并入 `make check`）+ k8s 骨架包 `docs/examples/k8s-pack-skeleton/`。契约见 [`docs/PACK_GUIDE.md`](docs/PACK_GUIDE.md) §2–§4/§8
- 技能/MCP 管理页：技能 mode 切换 + 正文编辑（frontmatter 平台保留，保存即热生效）；MCP 清单（工具列=授予关系推导）+ server 运行时启停——禁用=派发时工具不可见（进程保留、agent 会话内如实降级），conf 层 `enabled: false` 仍是硬关
- API：`GET /api/v1/skills` · `POST /api/v1/skills/mode` · `POST /api/v1/skills/content` · `GET /api/v1/mcp` · `POST /api/v1/mcp/enabled` `{name,enabled}` · `GET /api/v1/lineage?focus=&depth=` · `GET /api/v1/audit?type_prefix=`（系统级审计分页：expert_toggled/skill_updated/mcp_toggled/credential_*）
- 凭证平面 API：`GET /api/v1/credential-types` · `GET /api/v1/credentials` · `POST /api/v1/credentials/{create,update,delete,enabled,test,resync}`——任何响应永不回明文（掩码/指纹视图）；注入由 conf `mcp.servers.<name>.credentials` 声明（缺省不注入）；主密钥轮换 `BQ_CREDENTIAL_KEY_NEW=… go run ./cmd/cred-rotate -env local`

## API 速览（统一响应 `{code,data,message,trace_id}`）

```bash
# 创建会话（报障入口；POST 须显式 JSON Content-Type）
# 输入决定路由：域词+「检查」直派对应专家单域检查；故障/告警词走故障链；「巡检/健康/体检」走全量巡检；
# 目标类型（主机/K8s 集群）由意图识别承接，缺目标/模糊时创建期主动反问（目标待确认），回答后自动续跑
curl -X POST -H 'Content-Type: application/json' :8900/api/v1/sessions \
  -d '{"entry":"incident","input":"系统出现内存OOM告警，排查一下","host":"localhost"}'

# 会话详情（状态机 + 环节树） / SSE 事件流（断线续看 ?after=<event_id>，历史回放含 payload）
curl :8900/api/v1/sessions/<sid>
curl -N :8900/api/v1/sessions/<sid>/events

# 审批（治理闸门：批准才执行；30min 超时 deny by default；L4 需双确认短语）
# operator 一律取自 JWT sub claim（鉴权关闭时记 anonymous）——请求体 operator 字段已废弃
curl :8900/api/v1/approvals/<aid>
curl -X POST -H 'Content-Type: application/json' :8900/api/v1/approvals/<aid>/decide \
  -d '{"decision":"approved"}'

# 取消会话（created/waiting_approval 直接 cancelled；running 协作式中止编排；cancelled 可注入续跑）
curl -X POST :8900/api/v1/sessions/<sid>/cancel

# 案例最终报告（Markdown） / Prometheus 指标（会话/审批/LLM tokens/事件丢弃）
curl :8900/api/v1/cases/<case_id>/report
curl :8900/metrics

# 被诊断资源知识图谱（平台诊断过哪些机器/集群及其关系；?days= 统计窗口，缺省 7、上限 30）
curl :8900/api/v1/resource-graph

# 知识平面治理（检索观测 / 知识组 / 案例→手册）
curl :8900/api/v1/knowledge/insights
curl :8900/api/v1/knowledge/groups
curl -X POST -H 'Content-Type: application/json' :8900/api/v1/knowledge/doc/promote \
  -d '{"path":"cases/xxx.md","name":"某手册"}'
```

外部接入面（**独立端口**，缺省硬关；Bearer 鉴权；详见 [`docs/EXTERNAL_INTEGRATION.md`](docs/EXTERNAL_INTEGRATION.md)）：

```bash
# 启动工作流运行（工作流标识放请求体，slug 含斜杠不宜放路径）
curl -X POST -H "Authorization: Bearer $BQ_EXT_API_TOKEN" -H 'Content-Type: application/json' \
  :8990/v1/runs -d '{"workflow":"workflow/custom/x","input":"看下这个集群的节点压力","cluster":"106"}'

# 基于这次工作流的结论继续追问（走同会话续跑）
curl -X POST -H "Authorization: Bearer $BQ_EXT_API_TOKEN" -H 'Content-Type: application/json' \
  :8990/v1/runs/<run_id>/questions -d '{"question":"哪个节点的内存最紧张？","wait":true}'
```

入参约束：`input` ≤ 8000 字节；`entry` ∈ `incident|patrol|query`；`host` 仅主机名/IP 字符集。
敏感配置可经环境变量覆盖（优先级高于 yaml）：`BQ_APPROVAL_SECRET` / `BQ_PG_DSN` / `BQ_JWT_SECRET` / `BQ_NATS_URL` / `BQ_SERVER_PORT`。

## 自助排障（装完先跑这条）

平台把排障能力收成**一个词**。出问题时按顺序跑：

```bash
make doctor        # 一条命令看全貌：工具面二进制 / 领域包 / 架构门禁 / IDL 漂移 / 配置
```

`make doctor` 逐项给「通过 / 失败 / 跳过」三态结论，失败项附**可直接复制的修复命令**，
有任何一项失败即**非零退出**（CI 可感知）。它会抓出最常见的那个坑：
`BQ_TOOLS_BIN` 未导出时 7 个 enabled MCP server 全被剔除——平台照常起、界面能点，
但首次诊断的每一项证据都写「工具不可用，未能采集」，看着像平台坏了。

其他自检工具（内容资产作者面；`bianque tool <子命令>` 与 `go run ./cmd/tool <子命令>` 同一份实现）：

```bash
bianque tool pack-lint     # 领域包静态校验（与 reload 同一矩阵）
bianque tool archcheck     # 架构治理门禁（依赖方向；判据复用 agent-harness）
bianque tool routecheck    # 路由 golden 回归
bianque tool decisioncheck # 决策面门槛标定（扫门槛档位给推荐值）
bianque tool ragbench      # 知识检索对拍（sparse/dense/hybrid）
bianque tool kbclean       # 知识库 e2e/mock 残留清点（缺省 dry-run）
bianque tool chain-migrate # 链模板迁移（v2 树 → v3 图；缺省 dry-run，--apply 才写库）
bianque tool ts-gen --check # IDL → 前端类型漂移
bianque tool config-check  # 配置预检（升级前查配置与当前版本兼容性）
bianque tool config-ref --check # 配置参考文档漂移
bianque tool rbac-check    # 权限矩阵反漂移（能力词须有生产消费点）
bianque tool tenant-manifest -o docs/tenant_tables.txt # 租户表清单重生成（登记面三条在 archcheck 判）
bianque tool guard-check   # 纪律门禁（锁纪律/迁移兼容/runbook 可执行性）
bianque tool deploy        # 一键部署与自检（渲染配置→拉起→探活验收）
```

**出故障要打包给厂商/上级时**：

```bash
curl -H "Authorization: Bearer $TOKEN" http://127.0.0.1:8900/api/v1/diagnostics/bundle > bundle.json
```

返回版本/配置摘要（白名单，不含密钥）、8 张表行数、迁移账本、审计链校验、健康状态、
近期错误与 24h 会话统计——**出故障时不必手工拼 curl**。

## 双运行模式

| 模式 | 存储 | 定时任务 | 依赖 | 状态 |
|---|---|---|---|---|
| `standalone`（默认） | SQLite（glebarez 纯 Go，无 CGO） | 进程内 | **零依赖**，单文件交叉编译 linux arm64/amd64 | **已实现** |
| `cluster` | PostgreSQL | timertask RedisBackend + distlock | PG / Redis / NATS（可选）/ worker 选主 | **Phase③ 已实现**（C1/C2 实弹通过；双副本审批语义已单测锁住，进程级实弹记录待补） |

## 术语表（第一次用先看这些词）

> 与控制台的人话化词表同源（`web/src/utils/vocab.ts` 是界面侧的映射单源）。
> 更完整的文档索引见 [`docs/README.md`](docs/README.md)，工程约定见 [`docs/ENGINEERING.md`](docs/ENGINEERING.md)。

| 词 | 人话 | 平台里的名字 / 落点 |
|---|---|---|
| **会话** | 你的一次报障/巡检/提问，从头到尾的编排过程 | `bq_session`（`internal/service/session`） |
| **环节** | 会话里的一步（调一次专家、跑一次工具、建一次审批） | `bq_case_step`（`internal/engine/scheduler` 的 flow 簇） |
| **专家** | 干活的 Agent（如「K8s 健康专家」），有提示词、工具白名单、最大迭代数 | `internal/agents`；技能在 `internal/skills` |
| **专家包** | 一次装一批专家/技能/MCP 的扩展包（平台化分发单元） | 领域包（[docs/PACK_GUIDE.md](docs/PACK_GUIDE.md)） |
| **决策链 / 工作流** | 多环节串起来的编排（跑链、审批节点、并行分支） | `internal/agents` 的链声明；执行在 scheduler 的 flow 簇 |
| **故障链** | 平台内置的「诊断 → 方案 → 执行 → 验证」四段式编排 | `workflow/fault-diagnosis` 等内置链 |
| **审批闸** | 处置类动作的人工闸：批准才执行，超时按拒绝 | `bq_approval`；`internal/service/approval` |
| **执行凭据** | 审批通过后签发的一次性执行令牌，用完即销 | `ApprovalGate.ConsumeToken`（执行侧逐字校验） |
| **风险档 L1–L4** | 动作的危险等级；L4（删除类）要人工双确认短语 | `plan.risk_level`；L4 需双确认 |
| **执行策略** | 四档：执行前需我确认（默认）/ 低风险自动 / 只出方案 / 仅高危需确认 | `policy_mode`（`confirm`/`auto`/`plan`/`full`） |
| **挂起态** | 会话因缺信息/待审批而暂停，等你回答或决策后接着跑 | `pending`（澄清/目标/术语三类） |
| **事件** | 编排过程的流水记录（唯一出口，SSE 与回放同源） | `bq_event`（`internal/engine/scheduler/publish`） |
| **图节点** | 工作流 v3 图模型里的一个节点（agent/tool/condition/approval/notify/execute），有独立错误策略、重试与超时 | `bq_chain_template.spec`（`version: 3`）+ `internal/agents/graph_v3.go` |
| **变量池** | 图运行时的变量空间，命名空间 = `node_id`；下游可引用指定上游产出 | `internal/engine/scheduler/flow/graph_vars.go` |
| **能力矩阵** | 角色能做什么的**单源表**（点分能力词，如 `expert.manage`），门禁保证它接在执行体上而非装饰 | `internal/auth/rbac.go` + `bianque tool rbac-check` |
| **令牌代次** | 用户行的 token 版本号；改密/停用即递增 ⇒ 该账号所有存量 JWT 一次性作废 | `token_epoch`（JWT claim 对账） |
| **挂件** | 嵌进别的程序的小气泡 + 对话面板，背后是扁鹊的工作流 | `internal/extapi/assets/widget.js` |

## Phase③ 已落地能力（详见 [`bianque-pending.md`](bianque-pending.md)）

| 能力 | 说明 |
|---|---|
| Web 控制台 | 会话列表/环节树/SSE 实时进度/审批卡片（L4 短语框）/报告渲染/多轮续跑/决策深链（`/console#approval=<id>`） |
| 控制台可观测性 | DeepSeek harness 式过程透出：SessionHeader token/成本栏（按 agent 分解）；执行过程按"LLM 轮次"卡片（思考→工具调用/返回+耗时→中间答复，每轮挂 token 小计）；时间线"流式/树形/思维流"三视图（树形按 parent_step_id 真实拓扑，思维流跨步骤聚合 reasoning 按 agent 过滤）。后端配套：`llm_usage` 事件全量落 bq_event（prompt/completion/cached/reasoning tokens+finish_reason+耗时）、会话用量汇总三列+`cost_usd`（`conf llm.pricing` 定价计价）、tool_call/tool_result 按 call_id 配对防并行专家张冠李戴 |
| 集群底座 | PG 主存储 + 选主（worker 拉起语义）+ NATS 事件外发 + JWT 鉴权（`bianque -mint <user>`） |
| 审批通知 | IM 卡片推送（wecom/dingtalk/feishu/raw 四通道，octopus 走 raw）+ 决策回链；快速通道（低风险短超时档，缺省关，超时仍 deny by default）；手工会话终态报告卡（`notify.session_reports`，缺省开，url 非空才发送——**真实 IM 收卡联调待办**，见 bianque-pending.md） |
| 知识飞轮 | 会话成功后自动归档 `knowledge/cases/`，rag.Rescan 增量索引 |
| 可观测 | obsx stage 贯穿 + `/metrics`（会话/审批/LLM tokens 指标，事件订阅驱动零侵入）+ 日志脱敏（logredact） |
| 专家面 | **种子 5 领域包 / 11 专家 / 16 技能**（os-basics 基座域 7 专家含 K8s 域（原 k8s-pack 已并入）+ argus-review / chain-starter / om-gitlab-ci / zentao-mini 各 1 专家；`_shared` 另带 19 个平台专家与 15 份共享提示词）；**oo-devops（归一数字员工+技能管家）是 market 管线产物、fresh clone 不存在**——装上后运行时为 55 专家/197 技能（员工↔技能亲和匹配自动补挂工具面）；`post-verify` 处置验证升级：步骤级留痕比对（缺留痕/非零退出即未通过）+ 执行前后性能快照证据 + 负载自动判定（翻倍降级+跟进提示，不翻转成功）；e2e A25 直达专家全覆盖（8 专家）+ A26 可观测性事件链 + A27 概念类降级 |
| 专家调度 | 调度策略数据化 + 改派泛化（粘性失败同域自动改派）+ 能力画像（专家画像透出，会话头入口标签）；合议泛化（直派二次意见）+ Supervisor-lite 低置信派发复审（`scheduler.supervisor_enabled` 门控缺省关）；A2A 出向适配器（`tools/servers/a2ax` + `bq-markettool a2a-import` 导入外部 agent 卡，非流式最小闭环） |
| 决策模型面（Jev / Laya） | **非自回归决策模型接入**（System One 协议：TypeSafe 托管 Jev 与自托管 Apache-2.0 Laya 同协议同载荷，换端点即换模型）：`internal/decision` 客户端（叶子包，零外部依赖）+ `tools/servers/decisionx` 的 `decide` 工具面（专家可用；一次前向 pass 答完 choice/score/noul 全部题，输出带概率分布与校准置信度，低置信列 `uncertain` 按「未决」处理）+ **意图分类快路径**（先问决策模型，路由题达门槛即采纳省一次 LLM 分类调用；未达门槛/端点故障/影子模式一律回落 LLM 面，fail-open）。配置 `decision:` 段（`base_url`/`api_key_env`/`model`/`timeout`/`min_confidence`/`mode`），**三态模式**：`off`（缺省）/ `shadow`（只记不采，先量一致率与延迟）/ `active`；指标 `bianque_decision_total{result}` / `bianque_decision_latency_seconds` / `bianque_decision_state`；**双系统分工契约**（S1 判定 ↔ S2 生成的边界、置信口径、升级/回落、逐面归属、标定门禁）见 [`docs/SYSTEM_ONE_TWO_DESIGN.md`](docs/SYSTEM_ONE_TWO_DESIGN.md) |
| 意图驱动创建 | 诊断创建去手选：目标类型由意图识别+主动反问承接（`Session.TargetPending` 三态反问状态机，`@target:` 直改）；主机名直取（形状规则）+ 概念题守卫；多轮目标迁移（保守闸）；SlotProbe 语义探针补全意图槽；K8s 集群目标全链；「目标待确认」列表/侧栏/composer 多面呈现 |
| 插件市场/扩展中心 | 控制台市场页（对标 ZCode marketplace 形态）+ 扩展中心三 Tab（技能/MCP 收编内嵌）；`bq_plugin` 包运行时+管理 API（安装/启停/卸载）；**包声明 MCP definition 缺省硬关**（装包≠开洞，激活=conf 覆盖）；插件容器诊断码协议+技能预算；契约见 [`docs/PACK_GUIDE.md`](docs/PACK_GUIDE.md) §4.2 |
| 身份与安全 | 简易登录（admin 播种+JWT role）+ 会话隔离（403/分享豁免/admin 全见）+ 行为日志（异步批量+30 天清扫）+ 匿名限额（5 问/天）+ 邀请码注册；`auth.enabled` 缺省开+28 端点 requireAdmin+netguard SSRF 防护+登录限频（批次五十四）；分享走 JWT 只读通道（匿名分享页可用） |
| P5 概念类兜底 | 配置 `websearch.base_url`（SearXNG 自建实例，免 API key）后，概念/方法论类问题派发 `platform/websearch` 调研——检索公开资料、带源作答（多源一致才 high 置信）；未配置时走单次无工具 LLM 直答（知识/概念问题直接回答，零派发零执行，直答失败才降级引导话术）。检索接口可插拔（`internal/search.Service`） |
| 执行面灰度 | file/config/package/system_manager 四工具治理就绪（评审文档 + 灾难黑名单 + 用例）；**现状：RealRun 主路径仅 shell_execute 实弹**，其余三工具待目标机绑定（见 bianque-pending.md） |
| 诊断链 v2（workflow 模板） | spec 2026-09-18-chain-v2 已实施（批次二十四）：五类节点（agent/tool/condition/approval/notify）引擎执行器、`bq_chain_template` 模板服务（校验清单/启停/删除前置裁决）、三入口（粘性链直派/告警 labels.chain/entry=chain）、包链 v1 全兼容；控制台编排视图批次在途 |
| 审批中断恢复 | 周期扫描搁浅会话：approved 未核销重入执行；expired/rejected 按 deny by default 收敛；running 搁浅收敛 failed——**两档阈值**（本副本/孤儿 10min；他副本死主 30min，跨副本不再永久搁浅） |
| 会话取消 | `POST /sessions/:id/cancel`：审批挂起即取消审批单；执行中协作式中止编排；取消后可注入续跑 |
| 三平面契约与血缘 | 技能 frontmatter 版本/成熟度/依赖/弃用两段式、专家技能版本区间硬约束（挂摘豁免）、MCP 工具面契约清单对账（警告级）、pack `depends_on`；装配血缘单源 `Lineage` + reload 结构化 `impact` + `GET /lineage` 邻接查询；控制台血缘跨页跳转/影响面 Drawer/成熟度总览；`pack-lint` CLI 并入 `make check`（e2e P9–P11） |
| 凭证平面 | 声明式类型（内建 ssh/kubeconfig + `<包>/credentials/*.yaml` 随包分发热替换）+ AES-256-GCM 信封加密存储（AAD 绑定 type+name；API 永不回明文）+ Stager 注入 MCP server（0600 文件/env，缺省不注入=安全默认；`resync` 免重启生效）+ SSH 密码认证 + 主密钥轮换 CLI + 六类审计事件 + 泄密复检；pack `requires_credentials` 前提警告与 `used_by_packs` 血缘（e2e P12–P23） |
| 工程门禁 | **门禁清单单源**（批次四百二十三）：清单只写在 Makefile 的 `ci-verify` 依赖行（22 项）⇒ 本地 `make verify`（= ci-verify + lint）与 CI 跑同一份清单；`ci-gate-parity-check` 机械拦住再次分叉。`ci-verify` 含 fmt-check / vet / architecture-check（含租户门六条）/ web-test / web-lint / api-body-types-check / ledger-sections-check / makefile-refs-check / doctor-env-check / deploy-gate-check / cover-gate / rbac-check / guard-check / probe-check / alert-metrics-check / scheduler-pkg-check / config-ref-check / config-check / pack-lint / ci-gate-parity-check / shell-var-boundary-check；lint 由 golangci-lint action 承担（判据源 `.golangci.yml`）、race 与 tools-test 单独跑（并行双跑有竞态）。`make check` = ci-verify + race + tools-test（完成度聚合）；Gitea Actions CI（`.gitea/workflows/ci.yml`） |

## Phase④ 已落地能力（2026-10-05~10-26 批次一百四十四~四百五十一；逐批明细见 [`CHANGELOG.md`](CHANGELOG.md) 与 [`BATCHES.md`](BATCHES.md) 台账，规划与实施状态见 [`docs/AGENT_OSS_GAP_ROADMAP_20261006.md`](docs/AGENT_OSS_GAP_ROADMAP_20261006.md)）

| 能力 | 说明 |
|---|---|
| 工作流统一面 | 诊断链+定时任务收敛「工作流」侧栏面（双 Tab+触发器徽标/抽屉+全局运行 Tab+失败重跑）；触发来源徽标（机器/人工/告警三族）+内置工作流卡直达发起；自然语言创建（nl-draft 草稿人工确认制+自修轮，工作流/定时任务/凭证三面通用） |
| 对话决策双轨 | task_nature 槽位分流：运维域确定性轨（领域专家/链直派）+通用轨（通用顾问三棱镜勘探流）；`dispatch_explore` 受限并行勘探原语（≤3 路/只读成员/深度 1/预算四笼子代码钉死）+勘探子任务卡/技能卡 UI 显形 |
| 凭证 OAuth2 动态授权 | `oauth2` 类型（授权码流+PKCE+refresh 自动续期+到期审计事件）+凭证页授权状态 Tag/去授权/重新授权；`http_query` 只读平台工具消费（目标 URL 钉死实例 base_url+GET-only+64KB 截断+出站守卫） |
| 意图路由量化治理 | intent_routed `track` 轨道标记（确定性/通用落点可观测=误路由率地基）+`min_confidence`/`min_score` 可配+`bq-routecheck` 扫阈值+golden 门禁+`bq-golden-harvest` 生产路由日志收割管道（收割→人工确认→导入） |
| 记忆检索语义化 | memory_search 双轨（语义余弦+词面兜底并集归并）+atom 向量随写随存（rag.embedding 实例三主共用注入：意图语义/RAG 索引/记忆检索，缺配置旁路） |
| 知识检索混合化 | agentkit v0.14.0 Hybrid：向量路+Local TF-IDF 词料路 RRF 融合（融合分回填 Score 供观测）；milvus 分支接线+知识飞轮复合（Rescan=词料重建+milvus 全量）；local 模式零变化 |
| MCP 治理面 DB 化 | 包声明 server 激活位+per-server 凭证绑定 conf→DB 覆盖层**热生效**（装包≠开洞，激活走治理面 Popconfirm）；MCP 页包来源/激活/绑定覆盖三态显形 |
| 观测出口 | gen_ai.* semconv 指标（token/操作/时延）+OTLP http 通道（Langfuse 对接 runbook：docs/OBSERVABILITY_EXIT_20261006.md）+`eval_auto` 定期在线评测+总览跟进率卡；诊断大脑观测台（九脑区+scrubber+脑形剪影）；总览页行业差距清偿（成功率同环比/时延分位/失败归因/活动流 SSE/CSV 报表） |
| 会话派发优先级 | 人工 > IM/工单 > 告警 > webhook > 自动化/评测——告警风暴不挤人工、人工不排巡检队尾；bq_session priority 列+认领排序双方言同模板 |
| prompt injection 检测 | 七构式中英词表 WARN 面双路径接线（MCP 装饰链最外层+InvokeTool 直调），命中只计数不阻断；消费端 structuredContent 校验收口（InvokeTool 直调路径） |
| IM 通道广度收官 | 企微/钉钉/飞书/QQ/企微智能机器人/raw 六 kind 全落地+IM 通道 DB 化生命周期管理（Resync 动态+凭证绑定+管理页+团队作用域挂接） |
| 控制台体验 | Ant Design X 深度接入（Prompts 建议卡/流式 Think+XMarkdown/证据溯源卡/打字机流式）；thrift→TS 类型生成链（IDL=前后端唯一契约单源，`web/src/types/api/` 禁手编） |
| 攻击面收敛 | 匿名四族预鉴权 per-IP 限流+API no-store+COOP+分享 token 钉会话/恒时验签+`register_disabled`/`metrics_token` 双配置闸+登录 IP 级窗 |
| 对话模式体系（ZCode 对标） | 权限档运行中可切（`POST /sessions/:id/policy-mode` 四档+审计留痕；「按计划执行」出口=引擎侧先原子切回 confirm 再进审批进场，前端先切档后发构式有次序悖论已避）；`ask_user` 结构化提问卡（审批同管道 request_type 分族、超窗按声明假设续跑、IM 纯文本推送=告知形态回答仍走控制台）；斜杠命令面板（路由档/权限档白名单确定性本地动作，不进 LLM 不进路由）+会话级草稿+@专家运行中钉扎（`POST /sessions/:id/pinned` 空=解钉，校验复用创建面 `ValidateExpertSlugFor` 单源）；轮汇总行/气泡复制编辑重发呈现密度 |
| 会话级选模与自带端点 | 粒度=平台模型档案名（`SetModel` 写面校验与路由器快照同源，悬空拒 400/存量回落 `model_fallback` 事件显形不炸轮次，匿名强制缺省）；`/api/v1/models`=平台档案+可见 `llm_api` 自带端点条目（`cred:<实例名>` 形态「（自带）」标注，密钥零外露）；执行期 `BYOCache` 现场装链（与平台档案同款装饰链+独立并发闸——自带慢端点不侵占平台在飞额度；轮换密钥→键变重装）；五闸=类型存在启用/使用作用域逐轮/字段齐/出站守卫/写面可见；judge 合议链不随选模漂移；凭证面零新端点，详见 [`docs/CREDENTIALS_GUIDE.md`](docs/CREDENTIALS_GUIDE.md) §6 |
| 诊断大脑体验演进 | 病灶链确定性归因（error∪失败收口∪warn 高信号，末轮窗防跨轮串线）+AI 病灶叙述（终态缓存/续跑失效）+token 量纲触面分摊+参照系基线云同步+失败时间线瀑布图（环节章回行/审批等待琥珀带/链节红旗标，与回放轴双向联动）；易用性轮（二百五十九）：过程读出当前帧处境句「第N环·专家·正在思考·工具×N」（确定性词表零 LLM，点处境句跳回章首）+详情卡思考全文展开+分组头名词化+病灶链话术节可点落回放+空链终态会话「这次会话干了什么」过程解读 |

## 近期能力面（批次四百一十三~四百五十一）

上表是 Phase④ 的累计视图；本节只列 **2026-10-23 之后新增**的能力面，
每条都对应已提交的批次（判据与反例见 [`CHANGELOG.md`](CHANGELOG.md) 同批次条目）。

| 能力面 | 说明 |
|---|---|
| **工作流编排 v3（图编排内核）** | 从「一棵树伪装成图」重做为**真图**（`nodes[] + edges[]`，DB/IDL 零变更）：节点级错误策略四态（terminate / continue-on-error / default-value / fail-branch）+ 节点级重试（`retry.max_attempts`/`backoff_ms`）+ 节点级超时（`timeout_sec`）；**运行时变量池**（命名空间 = `node_id`，可引用指定上游产出 `{{n1.output.confidence}}`，未解析引用**不静默**）；**波次调度 + AND 汇聚**（全入边激活才跑——与 Dify 的 OR 汇聚有意不同，否则「条件选了另一条分支」的下游照样运行）；图级校验（环/悬空边/**多入口**〔批次四百三十一拍板：允许多入口，但每个节点仍须从**某个**入口可达——「不可达」这条检查仍有牙〕/变量须上游）+ **「死边族」**三条规则（fail-branch 必须有 fail 出边 / condition 每个 case 至少一条出边 / 端口合法性）；**「不同 case 不得汇入同一节点」规则化**（批次四百三十一）；**校验期与执行期共用同一份预算**（`chain.max_graph_nodes`/`max_graph_depth`，深度按最长路径算）；断点续跑锚点 path → `node_id`（插删节点不再让后续锚点全废）；迁移器 `bianque tool chain-migrate`（幂等、缺省 dry-run、结果必过图级校验否则不写库）；**v2 树执行路径已退役** |
| **决策面下沉与标定** | 决策模型客户端**下沉上游**（本仓自造实现删除，改用上游包）；门槛标定三件套（golden 决策集 + `bianque tool decisioncheck` + 门槛回归门禁）；补「配了却不生效」两处漏洞（`min_confidence` 未配置 ⇒ 整条面静默失效；决策端点需配两处 ⇒ 声明 `BQ_DECISION_BASE_URL` 白名单的 server 自动注入平台配置端点）；决策面 mock 模式（`BQ_DECISION_MOCK=1`，验接线不验质量）。分工契约见 [`docs/SYSTEM_ONE_TWO_DESIGN.md`](docs/SYSTEM_ONE_TWO_DESIGN.md) |
| **决策面配套（Laya 自托管）** | 决策面是 **HTTP 端点**形态（`POST {base}/v1/systemone`；Jev 托管与 Laya 自托管**同协议同载荷**）⇒ 配套服务独立于本仓。`deploy/compose/Dockerfile.laya` + compose 服务段 `laya`（`profiles: ["decision"]` 缺省关，**不对宿主暴露端口**——内部判定面只该容器网络内可达，对外那层是 `extapi`）；模型走独立卷（**数据不是镜像的一部分**⇒ 改依赖不重下 3.7G，镜像 9.07GB→1.62GB）；**215 生产已以 `mode: shadow` 启用**（只记不采 ⇒ 路由行为零变更）。⚠️ 生产配置里 `decision.model` 须配 `multilingual`（english checkpoint 读不了汉字）；观察 `bianque_decision_total{result=shadow\|low\|error}` / `bianque_decision_state{shadow}`。⚠️ **形态 A（路由直答）实测准确率仅 55~60%、各门槛档都有误接管 ⇒ 不贸然升 `active`** |
| **权限矩阵接上执行体** | `internal/auth/rbac.go` 的能力矩阵此前是「装饰性单源」（能力词生产零消费）⇒ 四处接线 + 域级守卫 `requirePerm` 把 57 个管理面端点接到精确能力词（能力词共 24 条：平台级 11 + 域级 13〔变更 8 + 读 5〕，全 admin 专属）；**伞例外清单门禁** `rbac-check`（禁 handler 裸角色比较 / 能力词须有生产消费点 / 矩阵单调 / 词表闭合）；**队内角色判定面**亦纳入可审计范围；**令牌代次（epoch）全量吊销**——改密/停用/恢复启用使该账号所有存量 JWT 一次性作废（存量无 epoch claim 读作 0 ⇒ 首次升级不误杀；匿名分享 token 不参与对账）；**初始口令强制改密**（改密入口迁入侧栏菜单，顶栏只留「默认口令」红标） |
| **插件供应链闸（防半边）** | 包带入**变更面（破坏性）工具授权**时，装之前即拦并点名到工具一级（`ask-ops/run_approved_command`），知情同意标记 `allow_destructive_tools` 缺省即拒、确认后放行；装包前的工具面来自 `agents.PackToolGrants`（只解析 agent.yaml 的 tools 段，不经全量装载）与已装包快照**共用同一聚合函数** ⇒ 口径不漂移；配套**插件依赖校验**（`depends_on` 缺失/冲突即拒装） |
| **知识平面治理闭环** | A1 **检索观测**（`GET /api/v1/knowledge/insights`：文档热度榜 / 零命中查询榜 / 检索趋势；「未配对」单列——工具异常 ≠ 语料缺口）；A2 **知识组治理台**（`GET /knowledge/groups` + `POST /knowledge/groups/collapse`，折叠=保最新删其余、复用既有删除通道、保留数可配）；A3 **案例→手册提升**（`POST /knowledge/doc/promote`，会话脚手架服务端剥除，同名拒绝）；`/knowledge/docs` 补服务端分页与过滤（生产 5998 篇 ⇒ 原「量级 ~10^3 无需分页」假设失效，5.5s/1.4MB 直接崩页）；语料扫描合并单次读 + 短 TTL 缓存 + 单飞（1.8 万次 open ⇒ 2.7s → 0.043s） |
| **被诊断资源知识图谱** | `GET /api/v1/resource-graph`：平台诊断过哪些机器/集群、彼此的诊断关系（节点 + 边），把「这台机器上次谁诊断过、跟哪些集群同案」显性化 |
| **外部接入面（工作流 × 挂件）** | `internal/extapi`（独立端口，**缺省硬关**，Bearer 鉴权）：`GET /v1/workflows` / `POST /v1/runs` / `GET /v1/runs/{id}`(+`/report`/`/events?after=N`) / `POST /v1/runs/{id}/questions`（**同会话续跑** ⇒ 问的是「基于这次工作流的结论」）；**可嵌入聊天挂件**（右下角小气泡 → 右侧对话面板，零构建零依赖，Shadow DOM 隔离宿主样式）；**Go SDK** `sdk/bianque`（零第三方依赖）；治理口径同款「装包≠开洞」：token 必填（enabled 而 token 空 ⇒ 启动失败）/ 机器身份不进配额 / **policy 钉 plan**（外部程序无审批面，confirm 类工具只出方案不执行）/ CORS 缺省不放行。文档见 [`docs/EXTERNAL_INTEGRATION.md`](docs/EXTERNAL_INTEGRATION.md) |
| **前端易用性与总览重整** | 耗时可见 + 零曝光能力补入口（会话/MCP/审计等面统一补齐「用得着但看不见」的入口）；24h 会话摘要人话化；总览页布局四根因修复（窄列中文逐字竖排 / 卡体未撑满行高 / 栅格 `8+10+8=26` 溢出 24 改 `7+9+8`）；⭐ **卡片不等高的真根因是 antd 栅格**（`Col` 是 `display:block` 不随行高拉伸 ⇒ `height:100%` 无参照物 ⇒ Row 必须显式 `align="stretch"`；antd Card 无 `root` 插槽 ⇒ 根 flex 只能走 `style`、body 用 `styles.body` 的 `flex:1` 而非 `height:100%`） |
| **门禁面单源化** | 此前 `check` 与 `verify` **互为盲区**、CI 又只跑自己手搓的 6 步 ⇒ 仓内门禁一个都不进 CI（`makefile-refs-check` 实测红了 37 个提交无人知）。现门禁清单**只写一处**：Makefile 的 `ci-verify` 依赖行（22 项）⇒ 本地 `make verify`（= ci-verify + lint）与 CI 跑同一份清单；`ci-gate-parity-check` 机械拦住再次分叉（CI 必须调 `make ci-verify` / 不得直接调脚本 / 不得静默跳过 / 依赖数 ≥ 10） |
| **上游原语收编（单源化）** | 仓内重复实现与自造副本收归上游：`oekit/pkg/shellx`（shell 转义）、`oekit/pkg/convert`（数值解析 + 客户端 IP 采信）、`oekit/pkg/cache`（能力画像/配置缓存）、`oekit/concurrency/retry`（图节点退避）、`oekit/pkg/jsonrepair`（LLM-JSON 解析）、`oekit/pkg/pagination`（条数钳制）；`agent-memory` 跟进 v0.9.0（契约面冻结，宿主适配层零改动仍编译）；**零 replace** 纪律（go.mod 写真版本号，禁 `replace` / `go.work` 覆盖） |
| **租户隔离与行级安全** | P0 租户行级安全基座（PostgreSQL RLS 策略 + GUC 上下文化）+ 租户过滤漏拼门禁（`architecture-check` 的 tenant_gate 六条：读面隔离证据 / Viewer 丢弃 / 共享面漂移 / 租户表登记面双向核对，漏拼即红） |

## 目录速览

```
internal/
├── engine/        # 编排引擎核心（protocol 报告协议 / dispatch 守卫 / runner 运行时 / scheduler 编排：core+dialogue+usage+steps+flows+plan+recovery / eventbus / executors）
├── credentials/   # 凭证平面（类型 Registry/Store 信封加密/Stager 注入/内建渲染器 + defs 类型定义）
├── agents/        # 领域包加载器 packs.go（experts/ 扫描+校验矩阵）+ registry/routing + snapshot/plugboard（原子快照/插拔视图）+ seed/（内嵌种子包，首次启动落盘）
├── skills/        # 技能库加载（SKILL.md 随领域包外置）+ DecisionProvider（static / on_demand 渐进披露）
├── llm/           # 模型链路由（缺省快链 + 强模型前缀链）+ 用量采集 callbacks（llm_usage）+ mock 桩
├── search/        # 公开资料检索抽象（Service 接口 + SearXNG 实现 + web_search 内置工具）
├── service/       # 审批闸门（含 IM 推送/快速通道）+ 会话管理 + 专家/技能/MCP 管理（ExpertSvc / InventorySvc）+ 知识面（检索观测/知识组/手册提升）+ 资源图谱
├── repo/          # GORM（SQLite / PostgreSQL 双方言）+ 租户行级安全（rls.go：PG RLS 策略 + GUC 上下文化）
├── auth/          # JWT 鉴权（console/metrics 匿名前缀放行）+ 能力矩阵 rbac.go（接执行体，非装饰）+ 令牌代次吊销
├── extapi/        # 外部接入面（独立端口，缺省硬关）：工作流 REST/SSE + 可嵌入聊天挂件 assets/（go:embed）
├── metrics/       # Prometheus 指标（事件订阅驱动）
├── logredact/     # 日志脱敏（URL 凭据/键值对/Bearer 打码）
├── tooling/       # 工具面族实现（各工具导出 Main(args) int；门面 tooling.go 分发，子命令表是单一事实源）
├── console/       # 控制台页面伺服（embedded_console 嵌入 cmd/bianque/web/dist，缺省回退单文件页）
└── conf/          # 配置
deploy/compose/    # 生产运行时定义（**单源**：rsync 与 --image 两条发版路径共用同一份）
                   #   Dockerfile.laya  决策模型（Laya）运行时：CPU torch + 模型走独立卷
                   #   laya-entrypoint.sh  模型齐⇒离线起；缺⇒先拉齐（失败响亮退出）
experts/           # 运行时领域包目录（gitignore；首次启动自动落盘种子：_shared + 5 个领域包
                   #   os-basics / argus-review / chain-starter / om-gitlab-ci / zentao-mini）
                   #   ——专家的唯一事实源，格式见 docs/PACK_GUIDE.md；
                   #   种子内容在 internal/agents/seed/（提交源），experts/ 是运行时落盘副本；
                   #   oo-devops（归一数字员工+技能管家）为 market 管线构建产物，fresh clone 不存在，
                   #   由 `bianque markettool` 收割归化生成（见 docs/superpowers/specs/2026-09-18-openocta-market-compat-design.md）
cmd/               # CLI 族入口（**实现主体在 internal/ 下**，此处只做装配）：
                   #   tool/  工具面族（实现主体在 internal/tooling/）：
                   #          archcheck（架构门禁，含租户门六条）/ pack-lint（领域包静态校验）/ routecheck（路由阈值扫描）/
                   #          decisioncheck（决策门槛标定）/ ragbench（检索对拍）/ kbclean（知识库残留清理）/
                   #          chain-migrate（链 v2→v3 迁移）/ ts-gen（IDL→前端类型）/ config-check / config-ref /
                   #          tenant-manifest（租户表清单重生成）/ rbac-check / guard-check / deploy（一键部署与自检）
                   #   eval/  评测面族：golden（金标准评测）/ grade（路由自动判分）
                   #   e2e/   e2e 夹具面族：fakeidp / fakeoidc / jx / mcpcall
                   #   同一份实现另有主二进制形态：`bianque tool <子命令>` / `bianque eval <子命令>`
sdk/bianque/        # Go SDK（零第三方依赖）：外部接入面的程序化调用（Workflows/Run/Wait/Ask/Events）
tools/             # MCP 工具面（bianque-tools 整树并入主仓：terminalx/os-basics/serverkit 等 + aiops-tools 对拍基线）
biz/               # API 层：hz 全量生成（`make idl-gen` 产出 router/model）+ handler 手写填肉（SSE/报告直写）
web/               # React 控制台源码（pnpm + vite + antd + zustand）
```

## 治理铁律（不可绕过，测试钉住）

1. 执行单点：`workflow/heal-execute` 仅 `compliance/change-control` 审批后可达（`dispatch` 治理双断言）。
2. 执行类动作 `requires_approval` 恒 true（`protocol.Validate` 拦截 + approval_subject 强化）。
3. 审批凭据一次性核销（`decide_token`），超时 deny by default（快速通道只改超时档，不改语义）。
4. L4 高危变更双确认：两次批准均须精确携带确认短语（`确认执行 <request_type>`）。
5. 真执行逐步骤原样执行已批准方案；非命令形态步骤 fail-fast 拒绝；执行成败以 shell 结果结构化契约（success/exit_code）为准，解析不出即按失败收口（杜绝"假成功"）。
6. 处置验证步骤级：`post-verify` 按已批准方案逐步骤比对执行留痕，任一步骤缺留痕/非零退出即**未通过**（不以"留痕非空"整体放行）；执行前后性能快照作对比证据，处置后负载翻倍自动降级+跟进提示（只降级不翻转成功判定）。
7. 中断恢复不改治理语义：仅重入"已批准未核销"的执行；终态审批按 deny by default 收敛。
