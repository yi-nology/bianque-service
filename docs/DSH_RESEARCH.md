# dsh（DeepSeek Harness）对标调研与差距清单

> 调研时间：2026-11-09。对象：本机 `~/my_project/deepseek-harness`（DeepSeek 官方开源 agent harness，v0.2.2-rc.1，pnpm monorepo，60+ package）。
> 方法：一名只读侦察代理做九面广读（插件/会话/工具/事件/子代理/契约/门禁/分发/文档），主会话**逐条复核**——凡写进本文的事实，均由主会话独立打开源码或配置确认过（复核清单见 §7）；未经复核的推断一律标注「代理读」且不进入结论表。
> 结论定位：dsh 与扁鹊**不是竞品**（通用编码 harness vs 运维诊断平台），但**机制同源**——扁鹊的 agent-harness 概念（ptc / spill / guard / compaction / subagent）与 dsh 的包名几乎一一对应。因此对标的价值在于：**同一批机制，dsh 用另一种栈做到了什么程度、哪些做法我们还没做**。

## 1. 速览

| 维度 | dsh 现状（已复核） | 扁鹊现状 |
|---|---|---|
| 架构范式 | 一切皆插件、无特权内核；profile → bundle → patch 分层组合（`docs/architecture.md`） | 单体 Go 服务 + 专家包/MCP 工具面；组合面靠 seed/pack 装载（`internal/agents/seed`） |
| 会话真相源 | 只追加事件日志；**Model-visible ⟺ logged**；版本化格式 v0→v4 迁移链，已提交代际永不重命名 | `bq_event` 表存在，但「模型可见输入」无归属纪律（配置段双主人问题仍在） |
| 审批面 | `ctx.approval` 能力缝：缺答者失败关闭 + 策略进 session log + **给模型的确定性政策陈述** | 审批面成熟（决策/过期/审计齐备），但**未向模型陈述当前审批政策** |
| 门禁 | 单一 runner + DAG + **mode 分层**（`scripts/run-gates.ts`），CI 按面拆 job（static 与 coverage 分离）；per-file 100% 覆盖率 | 单一聚合 `ci-verify`（批次四百二十三）+ **四道门禁面与机器可读清单**（批次五百四十八：`docs/ci-modes.tsv` + `ci-modes-check` 双向判据）；**剩余差距 = CI 未按面拆并行 job**（仍整体跑一次） |
| 架构声明面 | 包级不变式脚本一族，无「模块声明自己允许依赖谁」拓扑面 | `docs/architecture-policy.yaml` 的 `requires` **已接执行体**（批次三百五十六），外部域逐条登记 |
| 契约 | 无 IDL；Typert 构建期生成，**表达不了就构建失败** | `idl/*.thrift` 单一真相源 + `make idl-gen && make ts-gen` 成对跑，漂移由契约测试拦截 |
| 内容资产 | bundle = 配置行 + 代码同体发布；插件详情文档读 CDN/钉住 commit | **hub 单源 + seed-sync + skills-lock**（内容与代码分离，有内容锁） |
| 自检面 | 无 doctor/health（grep 全仓无 `doctor`，host 无 `/health`） | `pb doctor` 单一入口 + 诊断包分节 |
| 决策记录 | `.agents/notes/{implemented,proposed,rejected,archived}` 四态，2692 篇，格式/分类有门禁 | `BATCHES.md` 台账 + `AGENTS.md` 纪律条目 + `docs/DIAG_*.md` |
| 变异测试 | **只有提案**（`.agents/notes/proposed/testing/2026-06-11-mutation-testing.md`） | 已有可执行纪律（能编译/立即还原/锚点命中恰为 1/双向变异） |

## 2. dsh 的九个机制面（事实清单）

### 2.1 插件与组合面

- **无特权内核**：模型适配器、工具注册表、会话日志、agent loop 全部是插件，可从配置替换（`docs/architecture.md`）。
- **注册即 effect，注册必须返回 disposer**：`ctx.tools.register()` 走 `this.ctx.effect(...)` 并返回「the exact disposer that unregisters the tool」（`packages/core/tools/src/index.ts:126,148`；权限限制注册同理 `:184`）。
- **分层组合**：profile（`web`/`headless`/`sdk`/`sdk-minimal`/`acp`）→ ordered bundles → `cordis.patch.yml` → home patch → `--patch` overlay，逐层可替换（`docs/architecture.md` Profiles and bundles）。
- **Cordis 被 vendor 进仓**：`vendor/cordis` 4.0.0-rc.11，钉住 upstream commit `0b96d9fd…`，本地改动逐条记账 V1–V27（`vendor/README.md`）。
- **按 agent 隔离注册是底层原语**：`packages/core/scope/src/index.ts`（scopeTarget / 父链环检测 / 事件准入 / 注册视图继承）。
- **隔离只覆盖三处**，插件本身同进程同权限：子进程文件约束（bwrap/Landlock/Seatbelt）、PTC 把「模型写的程序」放进独立 Node 进程、动态生成插件的 sandbox。

### 2.2 会话与上下文面

- **Model-visible means logged**：每个模型请求必须能从日志重建；新增模型可见输入必须加 session event（`docs/architecture.md` Session log 段）。
- **事件三域**：session events（持久事实）/ `agent/*`（在飞观察与拦截）/ capability events（`fs/*`、`tools/*`、`telemetry/*`，挂策略不进 loop）。
- **turn / step 状态机**：`turn/start → step/start → agent/request → llm/stream → tool/call* → step/end → turn/end`；`tools/*` 是 waterfall（不调 `next()` 即短路）。
- **checkpoint 三屏障 + 失败关闭**：模型请求前 flush、可能产生外部副作用的顶层工具前 flush、下一个 step 前 flush；「Checkpoint failures are fail-closed: a model adapter or top-level tool body does not run until the durable write succeeds」（`packages/session/session-checkpoint-policy/README.md:12,48,52`）。
- **上下文预算是可测量的**：`ctx.tokenMeter` 回放日志算 `tokenUsage`/`contextPressure`/`contextBreakdown`，**不调模型**（`packages/llm/token-meter/README.md:12`）。
- **溢出外置**：`ctx.spillStore.saveText()` 落盘超大工具结果，模型只拿到「预览 + locator + 字节数 + 取回指引」（`packages/spill/spill/README.md:12`）。
- **压缩是 seam 而非实现**：`CompactionTrigger = 'pressure' | 'context-overflow'`（`packages/compaction/compaction/src/index.ts:32`），被遮蔽内容**仍留在日志里**，回放可复现同一压缩后对话。
- **会话格式版本链**：v0→v1…v3→v4 相邻迁移包，每包只负责一步；已提交代际永不重命名/替换/删除；事件词表与钉住的历史 writer 比对（`scripts/verify-v3-event-vocabulary.ts`）。

### 2.3 工具与审批面

- **工具失败不终止 turn**：「return finalized results without ending a turn on ordinary tool failures」（`packages/core/tools/README.md:12`）。
- **审批是能力缝，三件套**：`ApprovalPolicy='ask'|'never'`；缺答者**失败关闭**；策略切换落 durable event `'approval/policy'`；并给模型两句确定性陈述——`NEVER_SENTENCE`「…are rejected automatically — do not request sandbox escalation」/ `ASK_SENTENCE`「…without an available answerer, the request fails closed」（`packages/interaction/user-approval/src/index.ts:41,74,76`）。
- **沙箱默认最严**：`SandboxMode = 'read-only' | 'workspace-write' | 'danger-full-access'`，默认 read-only（`packages/sandbox/sandbox/src/index.ts:25-30`）。
- **沙箱拒绝方言按后端分离**：bwrap 的 EROFS、Landlock 的 EACCES、Seatbelt 的 EPERM，**不得用跨后端并集推断拒绝**（`packages/sandbox/sandbox/src/index.ts:110-111`）。
- **失败分类靠码不靠文本**：LLM 重试按 provider failure code——`EMPTY_RESPONSE`/`RATE_LIMIT`/`SERVER`/`TIMEOUT`/`TRANSPORT`，退避 500ms→10s + 10% 抖动（`packages/llm/llm-retry/README.md:50`）。

### 2.4 事件与可观测面

- **传输是 WebSocket 多路复用**，不是 SSE：`REMOTE_STREAM_MUX_PATH = '/api/remote.mux'`（`packages/api/gateway/src/index.ts:274,310`）；仓内 `text/event-stream` 只出现在客户端 HMR、webserver 的 content-type 判断与发往供应商的 accept 头（`packages/host/webserver/src/index.ts:248`）。
- **实时流只服务 UI 增量，真相在日志**：`agent/assistant-stream` 发 start/chunk/end 三帧，loop 在提交 end 帧前把完整紧凑流落库（`docs/architecture.md`）。
- **事件派发模式是公开契约的一部分**：emit / waterfall / parallel / serial / bail（代理读：`docs/cordis-primer.md`）。
- **遥测不装全局 provider**：`ctx.otel` 建独立 OTLP 通道，普通事件与 session 日志分开队列与预算（代理读：`packages/telemetry/otel/README.md`）。

### 2.5 子代理与编排面

- **容量与深度是硬策略**：`maxDepth` 默认 1、`maxActiveSubagents` 默认 8（root 不占槽）、到容量抛 `ACTIVATION_LIMIT_REACHED`，**准入不排队**（「a parent waiting for descendants must not wait for its own occupied slot」）（`packages/subagent/subagent/README.md:49,53,57`）。
- **Team 用 CAS 分配任务**：共享任务板 + 「Every change is compare-and-set, so stale updates cannot overwrite newer work」（`packages/team/agent-team/README.md:12,75`）。
- **Workflow 让模型写编排脚本**（plain-JS，`agent()`/`parallel()`/`pipeline()`/`phase()`），阻塞父 turn、模型只看一个最终结果（代理读：`packages/workflow/workflow/README.md`）。

### 2.6 契约与类型面

- **无 IDL**：真相源是 TS 公开类型 + Typert 生成器，**表达不了就让构建失败**（`TypertEmitError`），不降级（代理读：`packages/typert/generator/README.md`）。
- **生成器自带 `--check` 形成漂移门族**：`scripts/gen-{tool,config,cordis,cordis-api,client,dependency,persistence,session-format,cli-help,tsconfig-paths,module-graph,official-bundle}-catalog.ts`。

### 2.7 门禁与质量面

- **单一门禁 runner + DAG**：`scripts/run-gates.ts:20-24` 定义 `ci-primary`/`ci-static`/`ci-coverage` 等 mode，CI 只调 `check:ci:*`，配 `DSH_GATE_FAIL_FAST`。
- **per-file 100% 覆盖率**：注释写明「per-file 100% gate must not fail on their Linux-uncovered paths」（`vitest.config.ts:85,106,114`），CI 覆盖率门是 `test:coverage` 而非 `test`。
- **只许减不许增的基线文件**：`scripts/no-unknown-casts.baseline.json`。
- **70+ 个 `verify-*` 脚本**：含 `check-workspace-constraints`（包级不变式）、`verify-client-domain-graph`、`verify-runtime-closure`、`verify-config-source-ownership`、`verify-default-product-isolation`、`verify-application-entrypoints`、`verify-no-bare-dispatcher`、文档族 `verify-doc-refs`/`verify-md-links`/`verify-doc-budgets`、i18n 族 `verify-client-ui-i18n`/`verify-translation-pairing`/`verify-locale-metadata`。
- **变异测试只有提案**：`.agents/notes/proposed/testing/2026-06-11-mutation-testing.md`，归档笔记自述「100%-coverage pressure can produce assertion-free tests — mutation testing is the planned counterweight」（代理读）。

### 2.8 分发与版本治理

- **安装面单一**：plugin-manager 走 pnpm，spec 四形态 registry/path/tarball/git（`packages/boot/plugin-manager/src/install-spec.ts:16-18`）；profile 级 lockfile，兼容拒绝时恢复 manifest 与 lockfile 并按原版本重装（代理读）。
- **市场只读**：market 读索引 + 标注兼容性 + 给安装参数，安装始终由 plugin-manager 执行（代理读：`packages/boot/plugin-market/README.md`）。
- **成熟度分层**：`packages/experimental/*` 的 status 与「是否可选交付」相互独立；非 experimental 包必须有产品使用或显式分类（代理读：`AGENTS.md`）。

### 2.9 文档与开发者体验

- **one home per fact + 字数额度**：`docs/AGENTS.md:15`「The tier taxonomy: one home per fact」，配 `scripts/doc-budgets.manifest.json` 强制上限（代理读）。
- **i18n 是结构化契约**：每篇文档配 `.md` + `.zh.md` + `.i18n.yaml`（按 heading 小节记录 en/zh 块哈希），`verify-translation-pairing` 校验（实证：`docs/testing.i18n.yaml` 每节两条哈希）。
- **决策记录四态**：`.agents/notes/{implemented,proposed,rejected,archived}`，2692 篇；**归档笔记冻结**，不再编辑也不作为当前权威（实证目录树）。
- **事故复盘编号化**：`docs/postmortem/0001-…md` 起，每篇配 `.zh.md` + `.i18n.yaml`。

## 3. 逐项差距表

| # | 差距 | dsh 做法（路径） | 扁鹊现状 | 代价 | 可迁移性 |
|---|---|---|---|---|---|
| G1 | **门禁无 mode 分层与依赖图** | `scripts/run-gates.ts` 一份 runner + DAG（`needs`/`after` + 并发上限 + `DSH_GATE_FAIL_FAST`），CI 按面拆 job | **已收敛为单一聚合 `ci-verify`**（批次四百二十三：check/verify 合流、CI 只调它、`ci-gate-parity-check` 校验声明面 ≡ 聚合面）；**剩余差距**：无 mode 分层（静态/覆盖率/单测/e2e 捆在一次聚合）、无 DAG（门禁无法按依赖并行、快慢分离） | 中（Makefile 侧加 mode 目标 + CI 拆 job） | 中高 |
| G2 | **「模型可见输入」无归属纪律** | Model-visible ⟺ logged（`docs/architecture.md`） | RAG/意图层「配置段双主人」、审计面归属靠自觉 | 中（先定义模型可见输入清单） | 高 |
| G3 | **审批政策未告诉模型** | `NEVER_SENTENCE`/`ASK_SENTENCE` + `approval/policy` 事件（`packages/interaction/user-approval/src/index.ts:41,74,76`） | 无对应物 | 低-中 | 高 |
| G4 | **无 checkpoint 屏障（崩溃后副作用可能重跑）** | 三屏障 + fail-closed（`packages/session/session-checkpoint-policy/README.md`） | 审批/工具副作用前无「已持久化」保证 | 中（需事务性屏障） | 中高 |
| G5 | **上下文预算不可测** | `ctx.tokenMeter` 回放日志算 pressure/breakdown，不调模型（`packages/llm/token-meter/README.md:12`） | 有 prompt-budget.tsv 与静态估算，缺按会话的实时压力面 | 中 | 中高 |
| G6 | **无会话格式版本链/迁移链** | v0→v4 相邻迁移包 + 钉住历史 writer 比对（`scripts/verify-v3-event-vocabulary.ts`） | `bq_event` 结构随版本演进，无代际承诺 | 高（成本随历史增长） | 中 |
| G7 | **错误分类仍靠文本的部分未收口** | 失败码分类（`packages/llm/llm-retry/README.md:50`）+ 类型化错误链 | 13 处文本判定、5 处驱动真实决策（`AGENTS.md` 自述） | 中 | 高 |
| G8 | **子代理容量/深度无硬策略** | maxDepth=1 / maxActiveSubagents=8 / 准入不排队（`packages/subagent/subagent/README.md:49,53,57`） | 未见等价硬策略 | 中 | 中高 |
| G9 | **无「注册即 effect / 必须返回 disposer」纪律** | `packages/core/tools/src/index.ts:126,148,184` | 曾有「持本锁调注入回调自锁死锁」实弹 | 低 | 高 |
| G10 | **生成器/漂移门只有一面** | `gen-*-catalog.ts` 一族（各自 `--check`） | 只有 `make ts-gen`（IDL→TS） | 中-高 | 中高 |
| G11 | **文档层缺「一处一事」与体量门禁** | `docs/AGENTS.md:15` + `scripts/doc-budgets.manifest.json` | `docs/` 40+ 篇混放，无体量/归属门禁 | 低-中 | 高 |
| G12 | **决策记录无分类与冻结规则** | 四态 notes + 格式/分类门禁（2692 篇） | `BATCHES.md` 台账 + `AGENTS.md` 条目，缺「拒绝/提案」留档 | 低-中 | 中高 |

## 4. 最值得借鉴的 8 条（排序）

1. **门禁 mode 分层 + 依赖图**（G1）——扁鹊**已有**单一聚合 `ci-verify`（批次四百二十三收敛 check/verify、CI 只调它、`ci-gate-parity-check` 校验一致）；**批次五百四十八补上 dsh 那层**：四道可独立调用的门禁面（`ci-static`/`ci-web`/`ci-go-test`/`ci-deps`）+ 机器可读清单 `docs/ci-modes.tsv` + 双向判据门禁 `ci-modes-check`（清单与 Makefile 目标双向钉死）。**剩余差距**：CI 仍整体调 `make ci-verify`（未按面拆并行 job，慢门禁仍拖累快门禁），留待下轮。⚠️ 本条初稿写作「check/verify 两份清单互为盲区」——那是批次四百二十三**已修掉**的老问题，已按现状更正。
2. **Model-visible ⟺ logged**（G2）——把「模型看得见的东西必须落事件」写成纪律 + 门禁候选；先在 RAG/意图双主人问题上试点。
3. **注册即 effect + disposer**（G9）——成本最低、正对症自锁死锁实弹；落成一条「注册必须返回可撤销句柄」的纪律 + 抽查门禁。
4. **失败分类靠码不靠文本**（G7）——与扁鹊既有 `BareErrorCode` 先例同路，把剩余 5 处行为性文本判定收口。
5. **给模型一句确定性的审批政策陈述**（G3）——把「本会话审批是否可用、缺答是否失败关闭」写进模型可见面，成本低、收益直接（模型少做无用审批请求）。
6. **checkpoint 三屏障 + 失败关闭**（G4）——在有外部副作用的审批/工具路径前加持久化屏障，堵住「崩溃后重跑副作用」。
7. **上下文预算可测量**（G5）——用日志回放算 pressure/breakdown，不调模型；比现在的静态 prompt-budget.tsv 更接近真实占用。
8. **决策记录四态 + 一处一事 + 体量门禁**（G11/G12）——把 BATCHES 台账升级为「已实现/提案/拒绝/归档」四态知识层，并给 `docs/` 加上归属与体量门禁。

> 附注（不进前八但值得看）：子代理容量/深度硬策略且准入不排队（G8）；市场只读、安装单一权限面；会话格式版本链（G6，成本高、宜缓）。

## 5. dsh 明确不如扁鹊的地方

1. **缺「模块级依赖拓扑声明」层**：dsh 只有包级不变式脚本与生成的 module-graph 文档；扁鹊的 `architecture-policy.yaml` 有 `requires` + 四域矩阵 + 「声明不合法即 policy 解析失败非零退出」，且执行体已下沉 harness（批次三百五十六）。
2. **无跨语言 IDL 单一真相源**：Typert 只覆盖 TS↔Remote，Python SDK 靠「同一 PR 更新期望输出」对齐；扁鹊 `idl/*.thrift` + `make idl-gen && make ts-gen` 成对跑是更强契约。
3. **变异测试只有提案**（`.agents/notes/proposed/testing/2026-06-11-mutation-testing.md`）——扁鹊已有可执行变异纪律（能编译/立即还原/锚点恰为 1/双向变异）。
4. **内容资产无独立管线与内容锁**：bundle 把配置与代码同体发布；扁鹊的 hub 单源 + `seed-sync` + `skills-lock.json` 是更完整的「内容/代码分离」。
5. **无统一 doctor/health 自检面**：dsh 全仓无 `doctor`、host 无 `/health`；扁鹊有 `pb doctor` 单一入口与分节诊断包。
6. **无 per-plugin 权限边界**：插件同进程同权限，只能靠沙箱与 PTC 隔离「模型写的代码」；扁鹊有 MCP 工具面审计门 + 审批面可承载更细权限判定。

## 6. 建议的落地顺序

| 批次 | 主题 | 说明 |
|---|---|---|
| 五百四十六 | 本调研文档入仓 | 事实与差距清单沉淀 |
| 五百四十七 | 模型可见面：权限与审批政策陈述给模型 + 模型可见段落归属登记 | G3 + G2 的一段（已落地，见本仓 BATCHES 台账） |
| 五百四十八 | 门禁 mode 分层 + 依赖图 | G1 的**剩余**部分——**已于批次五百四十八落地**（清单 `docs/ci-modes.tsv` + 四道面 + `ci-modes-check` 门禁；CI 分 job 留待下轮） |
| 五百四十九 | **发版连通性预检**（已落地，见本仓 BATCHES 台账） | ⚠️ 原规划为「模型可见输入清单登记」（G2 剩余），但该批次号被**发版连通性预检**占用（215 部署实弹带出的缺口）⇒ 规划顺延 |
| 五百五十 | **spawn 全局并发容量闸**（已落地，见本仓 BATCHES 台账） | G8（dsh 的 maxActive=8 + 准入不排队）——⚠️ 原规划为「剩余行为性文本判定收口」（G7），G7 生产面已基本收口（余下两处只影响诊断/压测统计，价值低）⇒ 换成本轮实弹读码坐实的 G8 缺口 |
| 五百五十一 | 「模型可见输入」归属纪律的另一半：模型可见输入清单登记 | G2 的剩余部分（RAG 双主人问题与提示面登记）——**顺延自五百四十九** |
| 五百五十二 | 剩余行为性文本判定收口（靠生产者给码） | G7，承既有 `BareErrorCode` 先例——**顺延自五百五十** |
| 五百五十一 | 决策记录四态化 + 文档归属/体量门禁 | G11/G12 |

## 7. 复核记录

本节记录主会话**独立打开源码/配置确认过**的论断（其余标「代理读」的仅为线索，不作结论依据）：

- `packages/core/tools/src/index.ts:126,148,184`（disposer 与 effect 包装）✔ 亲自打开
- `packages/session/session-checkpoint-policy/README.md:12,48,52`（三屏障 + fail-closed 原文）✔
- `packages/interaction/user-approval/src/index.ts:41,74,76`（`approval/policy`、两句政策陈述原文）✔
- `packages/sandbox/sandbox/src/index.ts:25-30,110-111`（三档模式 + 后端拒绝方言）✔
- `packages/subagent/subagent/README.md:49,53,57`（深度/容量/不排队）✔
- `packages/team/agent-team/README.md:12,75`（CAS 任务板）✔
- `packages/llm/llm-retry/README.md:50`（失败码枚举与退避）✔
- `packages/compaction/compaction/src/index.ts:32`（压缩触发源）✔
- `packages/llm/token-meter/README.md:12`（回放测量、不调模型）✔
- `packages/spill/spill/README.md:12`（预览 + locator + 字节数）✔
- `packages/boot/plugin-manager/src/install-spec.ts:16-18`（四种安装 spec）✔
- `packages/api/gateway/src/index.ts:274,310` + `packages/host/webserver/src/index.ts:248`（WebSocket mux；SSE 仅三处）✔
- `scripts/run-gates.ts:20-24`、`vitest.config.ts:85,106`、`scripts/no-unknown-casts.baseline.json`、`scripts/doc-budgets.manifest.json`、`docs/AGENTS.md:15` ✔
- `scripts/verify-v3-event-vocabulary.ts`（钉住历史 writer 比对事件词表）✔
- `.agents/notes/{implemented,proposed,rejected,archived}` 目录树 + 2692 篇计数 + `docs/postmortem/` ✔
- `docs/testing.i18n.yaml`（按节 en/zh 哈希配对）✔
- `docs/architecture.md`（无特权内核、profiles/bundles/patch 分层、事件三域、turn/step 序列、Model-visible means logged、Where new behavior goes 表）✔ 全文读过
- 「dsh 无 doctor/health」：grep 全仓 `doctor` 仅命中一处测试文件，host 无 `/health` ✔
