# bianque UX 全面优化（批 D/E/F 范式移植 + 批 G/H 视觉收口）— Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 完成设计稿 §3/§4 第二三梯队：批 D 斜杠命令注册表升级与 @ 资源引用面板、批 E 排队消息交互面与中断回填、批 F 计划模式方案先出后批闭环与 /compact 指示、批 G 硬编码色 token 单源/错误态三态组件/事件行稳定 key、批 H 24 页路由级分包与巨石组件拆分。

**Architecture:** 前端为主。批 D/E 在既有 Composer/composerDraftStore/sessionStore 上扩展：斜杠注册表抽单源文件（为 H2 铺路）、@ 弹层从专家钉扎扩资源分组 chip、sessionStore 增排队域（消费既有 queue API 封装）与中断回填动作（复用 composerDraftStore 预填通道）。批 F 后端增量封顶：plan 档获批转执行 + type=plan 审批单透出 + 批724 缺口契约钉（复用既有 policy.ModePlan 闸与 approval 管线，零 schema 变更）；前端计划卡复用 TodoProgressPanel 清单提取器与 ApprovalCard 管线。批 G/H 纯结构重构：硬编码色进 octop-tokens 单源、三态组件以 BianqueEmpty/ErrorPanel 为基座、key 改事件 ID、VIEW_PANES lazy 化、巨石按语义簇拆文件且 applyEvent 单源不动。

**Tech Stack:** 前端 React 19 / TypeScript / Ant Design v6 / Zustand / Vitest（`pnpm test` / `pnpm build`，仓内依赖零新增）；后端 Go 1.25 / CloudWeGo Hertz / Thrift IDL / GORM（全命令带 `CGO_ENABLED=0`）。

**Spec:** `/private/tmp/bq739-master/docs/superpowers/specs/2026-12-01-ux-overhaul-design.md`（§3 批 D/E/F；§4 批 G/H；§5 依赖；§6 验收；§7 风险）。

**上游资产（批740 契约线，已实弹绿）：** `internal/errcode` 枚举单源与 `error_code` 信封、`internal/engine/events` 帧白名单单源（`events.ReportFrameKinds()` 已导出）、主 API `frames=report` 参数、前端 `ApiError.errorCode` + `isErrorCode` 分派、queue/promote/delete 端点族契约测试。本计划按码分派与帧闸一律复用，不另起炉灶。

## Global Constraints（四红线）

- **红线 1 — 前端不引入新依赖**：不装任何 npm 包（无 react-query/virtual/lint 插件）；视觉/虚拟化/状态需求一律以仓内既有件（antd v6、Zustand、@ant-design/x Sender）+ 手写实现满足；`pnpm build` 通过即门禁。
- **红线 2 — 批 D/E 前端为主、后端近零改动**：D/E 两批不改任何 Go 文件；数据源一律消费既有 REST/SSE 面（sessions.ts 封装清单见底账）；后端行为缺口只记挂账不顺手改。
- **红线 3 — 批 F 后端增量封顶**：`= plan 档获批转执行 + type=plan 审批单透出 + 批724 缺口契约钉` 三件，禁扩面；零 schema 变更（现场已证 plan_mode=既有 `policy_mode=plan`，不加列不加表）；extapi 只加不删；改 IDL 必成对 `make idl-gen && make ts-gen` 并验 activity 手写路由存活（批B5 三保险配方）。
- **红线 4 — 批 G/H 纪律**：G 批硬编码色零新增（评审 grep 自检进 DONE_CHECKLIST，不引入 lint 依赖）；H 批拆分零语义变化——纯文件/模块移动，`applyEvent` 是唯一事件→状态翻译器单源不动，行为前后一致以全量 vitest + build 双绿为准。

## 挂账（本计划不含）

- `[@type:name]` 标记的后端 prompt 组装注入（spec §3.2 批F 后端增量之二）：D2 只落前端 chip 与纯文本标记，注入语义批 F 实弹绿后单独立项评估。
- 162 处 message.error 存量 toast 迁移与 F2b 布局类内联样式大迁移：spec §4.1/§4.2 明文边界外，只规范新增代码。
- SSE fanout 层、审批徽标/总览轮询收编 SSE（spec F4）：契约线挂账延续，不在本计划。

## 批次依赖与开工顺序

- 契约线（批740 A/B/C）实弹绿为 D/E/F 开工前置（spec §5）；G/H 独立可穿插。
- D 与 E 可并行（都只动前端，Composer 与 sessionStore 各自扩面）；F 建议 D/E 之后（F2 计划卡吃 D1 斜杠面板与 E1 排队域的稳定面）。
- H 建议在 D 后：D1 `slashCommands.ts` 与 D2 `atResources.ts` 已从 Composer 抽出，H2 只拆剩余；G1/G2/G3 可随时穿插，与 H 无冲突。
- 每批流程沿用总纪律：现场核实 → 实现 → 测试 → commit → push → memory 记账；43 部署需用户令（hostPath 原地覆盖 + 版本失配闸配方）。

## 任务总览

| 批 | 任务 | 一句话 | 改动面 |
|---|---|---|---|
| D | D1 | 斜杠注册表单源化 + 8 条动作命令扩面 | 前端 |
| D | D2 | @ 资源引用分组面板 + `[@type:name]` chip | 前端 |
| E | E1 | 排队消息交互面（气泡/promote/撤回/自动续跑） | 前端 |
| E | E2 | 取消/失败终态末次输入回填 Composer | 前端 |
| F | F1 | plan 档方案先出后批闭环 + type=plan + 批724 契约钉 | 后端（增量封顶） |
| F | F2 | 计划卡 todo 清单 + 三钮决策 | 前端 |
| F | F3 | 上下文阈值 compact 提示（双模式为存量） | 前端 |
| G | G1 | 硬编码色收编 token 单源 + 暗色装配图修复 | 前端 |
| G | G2 | 错误态三态组件替换六处静默吞错 | 前端 |
| G | G3 | 事件行 key={i} → 事件 ID | 前端 |
| H | H1 | 24 页 React.lazy 分包 + 骨架态 | 前端 |
| H | H2 | EventTimeline/Composer/sessionStore 按域拆分（零语义变化） | 前端 |

## 现场核实底账（2026-12-02 实测，取代 spec 快照行号）

**前端仓** `/Users/zhangyi/my_project/bianque-frontend`（main@e393642e）：

| 核实面 | 实测结论 |
|---|---|
| Composer | 在 `src/components/session/Composer.tsx`（750 行，**非 spec 快照的 timeline/ 目录**）。斜杠命令表批次254 已落：`SLASH_CMDS :47-59` 11 条中文命令（`/分诊/快答/深诊/通用/探索` 模式 + `/确认/自动/计划/全放` 策略 + `/解钉` + `/帮助`），kind=`mode|policy|unpin|help`，执行 `execSlash :331`，面板 UI=Sender header 内 listbox（批次623 键盘导航已齐）——**批 D 是升级扩面，不是从零建** |
| @ 提及 | 批次255 已落：仅专家钉扎语义（`pickExpert`→`setSessionPinned`，@token 从输入剥掉不进消息体）；无 chip、无资源分组 |
| 草稿持久化 | 批次254 已落：`DRAFT_KEY` localStorage + `composerDraftStore` seq/draft/consume 外部预填通道（Composer 已消费）+ 输入历史（批300）——**E2 只补「中断回填」触发面** |
| queue API | 封装已在 `src/api/sessions.ts:151-161`（listSessionQueue/deleteQueueItem/promoteQueueItem），wire 类型 `types/api/sessions.ts:281-300`；**sessionStore 零消费、时间线零气泡——E1 是接线不是新建** |
| 会话配置面 | wire 类型全在（`policy_mode :26 / thinking :28 / conv_mode :42 / model_profile :54`）；操作封装全在（setSessionMode :197 / setSessionPolicyMode :203 / setSessionThinking :192 / setSessionModel :209 / compactSession :242 / renameSession :247 / forkSession :260 / createSessionShare :272）——D1 映射零新增端点 |
| 双模式切换 | **spec §3.6「前端暴露切换入口」已是存量**：Composer footer ModePicker 5+4 档 + SessionTuners（思考档/模型档案）——F3 相应缩水为 /compact + 阈值提示 |
| compact 指示 | `ContextWindowRing.tsx` 已在 Composer footer（octop 环形态，数据源 `contextComposition` 的 useContextReading，消费 llm_usage 投影）；ringTone 硬编码 `#ff4d4f/#faad14`（:13-15，G1 顺带收编）；无阈值主动提示 |
| 静默吞错六站 | 形态漂移现场重扫：WebhooksView.tsx:56-62 `catch { setRoutes([]) }` 纯吞；AuditLogsView.tsx:66-70 `catch { setItems([]) + message.error }` toast+空态不可分辨；MemoryView.tsx:157-163 loadSubjects 纯吞（:95-99 聚合元信息面 catch 属增益面可豁免）；TeamsView.tsx:29-31 `getTeam(slug).catch(() => null)` 逐团队静默丢；ExtApiView.tsx:66-78 `probeExtApi().then` **无 .catch**（失败 loading 永挂） |
| 稳定 key | `EventTimeline.tsx:708` `key={i}`（快照行号未漂移）；`WireEvent.id: number` 在 `types/domain.ts:84`（后端自增主键已透传） |
| 巨石现状 | EventTimeline 766 行（`timelineItems.tsx` 347 行渲染分派批次404 已拆出——H2 拆剩余三职责）；Composer 750 行；sessionStore 638 行（`applyEvent :421` 唯一翻译器） |
| 三态基座 | `shared/BianqueEmpty.tsx`（空态插画 default/compact 两档）与 `shared/ErrorPanel.tsx`（时间线单出口）已在——G2 以其扩展，不另起炉灶 |
| 硬编码色 | 现场行号：PluginDetailDrawer.tsx:129-131 分类色表 + :149/:158/:165/:173-174/:182-183 装配图（`#fff` 白底=暗色模式 bug 本体）；SessionList.tsx:465/474/482 `#d48806`；Tile.tsx:2 TILE_COLORS 混合表 + :15 `#fff`；charts/chartShared.tsx:11 STATUS_COLOR；ChainCanvas.tsx:66-84 EDGE_COLORS+STEP_STATUS（比快照 66-82 宽）；TargetPendingCard.tsx:35 紫边 `#722ed1`；ContextWindowRing.tsx:13-15 |
| 24 页静态 import | App.tsx:28-56 24 视图组件 + `VIEW_PANES :73`（Record 穷尽性由编译器保证——lazy 化保持该结构） |

**后端仓** `/private/tmp/bq739-master`（master@9dc6dfd1 含收尾批）：

| 核实面 | 实测结论 |
|---|---|
| plan 模式 | **spec §3.5「后端会话配置增加 plan_mode」由现场修正**：`policy_mode=plan` 全链路已实弹——IDL `session.thrift:167/:324`、`SetSessionPolicyMode` bianque_api.go:5594（confirm\|auto\|plan\|full）、引擎闸 plan.go:125/:170/:250/:326、recovery.go:452、generalist_handoff.go:94-121（plan 档交接自动回 confirm）；plan 档现状=获批只收尾不执行（FinalizePlanOnly）——**后端真增量=获批转执行 + 拒绝回修订** |
| 批724 缺口 | 引擎侧已清偿大半：`normalizePlanRequestType`（plan.go:81）覆盖 PlanAndApprove（:151）与直派（:329）两条提审路径，request_type 空值缺省 `"plan"` 回写（案底 sess-1120-vc2ezmxx / 1126-vdr34ukn 的「提审 400 打死整轮」）；**剩余=审批面 type=plan 语义透出 + 契约回归钉防复发** |
| approval IDL | `idl/approval.thrift` ApprovalView.request_type 为自由串（:7 无枚举约束）；DecideReq 已有 decision/note/confirm_phrase/scope/approved_steps/delegate_to——`execute` 字段为本次唯一 IDL 增量 |
| todo_updated | `flow/steps_llm.go:161` 发布 `{agent, todos, done, total}`（todos 含 content/status）；前端 eventkinds.ts:85 联合已有、TodoProgressPanel.tsx 已渲染进度清单（latestTodos 倒扫提取器）——F2 计划卡直接复用 |
| llm_usage | `scheduler/usage.go:56` 发布（prompt/completion tokens、cost、finish_reason）；pressure.go:110 已有 ListEventsByType 读法；前端 contextComposition 已消费——F3 阈值提示零新增数据面 |
| queue/compact | 端点族全在：GET /queue（bianque_api.go:2322）、DELETE /queue/:input_id（:2349）、POST /queue/:input_id/promote（:2373）；POST /sessions/:session_id/compact（idl/bianque.thrift:200-201、handler :2575，running/waiting_approval 拒绝、compacted=false 幂等回包） |

## spec 条款对照与现场修正

| spec 条款 | 承接任务 | 现场修正 |
|---|---|---|
| §3.1 斜杠命令 | D1 | 命令表批次254 已在（11 条中文）——本批扩面 8 条动作命令，非从零建 |
| §3.2 @ 引用 | D2 | @ 批次255 已有专家钉扎——扩五类资源分组 + chip；后端注入挂账 |
| §3.3 排队交互面 | E1 | queue API 封装已在、store 零消费——接线任务；Sender 不禁用已是现状 |
| §3.4 中断回填 | E2 | 草稿持久化批次254 已在——只补终态触发面（经 composerDraftStore 预填通道） |
| §3.5 计划模式 | F1/F2 | **plan_mode=既有 policy_mode=plan 全链路实弹**（spec「后端会话配置增加 plan_mode」不成立）——后端真增量=获批转执行+拒绝回修订+type=plan 透出+批724 契约钉 |
| §3.6 双模式+/compact | F3 | 双模式切换入口已是存量（ModePicker 5+4 档+SessionTuners）；上下文环已在——只补阈值提示 |
| §4.1 token 清理 | G1 | 点名清单行号重对（ChainCanvas 实为 66-84、SessionList 465/474/482），新增 ContextWindowRing 点名 |
| §4.2 三态组件 | G2 | 六站点形态漂移重扫（ExtApiView 无 .catch 永挂为最重）；基座用 BianqueEmpty/ErrorPanel 扩展 |
| §4.3 稳定 key | G3 | EventTimeline:708 未漂移；WireEvent.id 已透传 |
| §4.4 分包 | H1 | App.tsx 24 视图静态 import 确认；manualChunks vendor 已有 |
| §4.5 巨石拆分 | H2 | timelineItems.tsx 批次404 已拆渲染分派——H2 拆剩余职责；行数实测 766/750/638 |

## 风险与降级

| 风险 | 降级 / 预案 |
|---|---|
| F1 引擎闸改动触及执行红线（plan 档获批误执行） | execute 字段 deny-by-default（缺省=false=现状不执行）；契约测试钉死非 plan 单拒收；L4 风险方案不受 execute 影响（沿用既有 L4 双确认） |
| idl-gen 吞手写 SSE 路由复发 | F1 改 IDL 后立即跑 TestHandWrittenRoutesRegistered（批B5 三保险配方在位） |
| extapi 回归 | 每批跑批700 判据（body=report 帧口径齐全、零 text_delta 混入）；本计划零 extapi 面改动，F1 仅审批 decide 面 |
| H2 拆分引入行为漂移 | 红线 4 硬判据：拆分前后 vitest 用例集零改动全绿 + build 双绿；小步挪文件每步全绿 |
| 懒加载首屏闪烁 | PaneSuspense 骨架态兜底；首屏路径件（会话主面/登录/总览）留静态 import |

---

## 批 D：斜杠命令升级 + @ 资源引用（前端为主，A-C 实弹绿后开工）

### Task D1: 斜杠命令注册表单源化与动作命令扩面
**Files:** Create `bianque-frontend/src/components/session/slashCommands.ts`, `src/components/session/slashCommands.test.ts`; Modify `src/components/session/Composer.tsx`, `src/components/session/Composer.test.tsx`
**Interfaces:** Produces `SlashCmdDef {key, aliases?, label, desc, kind: 'mode'|'policy'|'unpin'|'help'|'action', target?, action?}`、`SLASH_COMMANDS`、`matchSlash(input): SlashCmdDef[]`、`resolveExact(input)`、`SlashAction` 动作 id 联合（`compact|model|expert|policy|share|fork|rename|export`）；Consumes 既有封装 `compactSession/setSessionModel/setSessionPinned/setSessionPolicyMode/renameSession/forkSession/createSessionShare`（sessions.ts）与 `getCaseReport`（reports.ts）。
```ts
// slashCommands.ts 注册表结构示意（沿用批次254 既有形状，扩 kind 与 aliases）
export interface SlashCmdDef {
  key: string;                       // '/compact' 或存量中文 '/分诊'
  aliases?: string[];                // '/帮助' 与 '/help' 并轨
  label: string; desc: string;
  kind: 'mode' | 'policy' | 'unpin' | 'help' | 'action';
  target?: string;                   // mode/policy 档位值
  action?: SlashAction;              // action 类动作 id
}
```

- [ ] **Step 1: 写失败测试**：`slashCommands.test.ts` 断言：存量 11 条中文命令全保留（key/label/desc/kind 逐条对齐现场底账）；新增 8 条动作命令 `/compact /model /expert /policy /share /fork /rename /export` 与 `/help`（`/帮助` 与 `/help` 并轨别名，aliases 生效）；`matchSlash` 前缀+label 包含匹配不变、`resolveExact` 精确命中含别名。
- [ ] **Step 2: 跑红**：`cd /Users/zhangyi/my_project/bianque-frontend && pnpm vitest run src/components/session/slashCommands.test.ts`
- [ ] **Step 3: 实现注册表单源**：`SLASH_CMDS` 从 Composer.tsx 原样迁入 `slashCommands.ts` 并扩面——action 类命令 `action` 字段携动作 id；`matchSlash/resolveExact` 承接现 Composer 内匹配逻辑（前缀或 label 包含）。动作映射（全部走既有封装，零新增端点）：

  | 命令 | 动作 | 消费封装 |
  |---|---|---|
  | `/compact` | 手动压缩跨轮记忆 | `compactSession`（running 中面板灰显 + 提示「等本轮结束」，后端 running 拒绝是既有闸） |
  | `/model` | 弹模型档案选档 → 会话级选模 | `listModels` + `setSessionModel` |
  | `/expert` | 钉扎专家（等价 @ 专家通道） | 复用 `pickExpert` → `setSessionPinned` |
  | `/policy <mode>` | 带参切执行策略（confirm\|auto\|plan\|full） | 走 `switchPolicy` 既有通道（等价中文 `/确认/自动/计划/全放`） |
  | `/share` | 创建分享链接并复制 | 复用 ShareButton 既有创建+复制链路面 |
  | `/fork` | 复制会话并跳新会话 | `forkSession` |
  | `/rename <名>` | modal 输入改名 | `renameSession` |
  | `/export` | 下载终报 markdown | `getCaseReport(caseID, 'full')` |

- [ ] **Step 4: Composer 接线**：`execSlash` 增 `kind==='action'` 分支（动作分派表 `runSlashAction`）；面板 UI 按 kind 分组渲染（mode/policy 组在上、action 组在下、help 收尾），action 项加图标。
- [ ] **Step 5: Composer 回归测试**：`Composer.test.tsx` 补三用例：「/compact 执行即调 compactSession」「/policy plan 等价既有 /计划」「running 时 compact 灰显」。
- [ ] **Step 6: 跑绿 + Commit**：`pnpm vitest run src/components/session/ && pnpm build`，commit `feat(composer): 批D1——斜杠注册表单源化并扩面 8 条动作命令`。

### Task D2: @ 资源引用面板（chip 注入 + [@type:name] 标记）
**Files:** Create `bianque-frontend/src/components/session/atResources.ts`, `src/components/session/atResources.test.ts`; Modify `src/components/session/Composer.tsx`（@ 弹层扩资源分组）, `src/styles.css`（chip 样式走 token，禁硬编码色）
**Interfaces:** Produces `AtRef {type: 'host'|'cluster'|'chain'|'knowledge'|'automation'|'expert', name, label}`、`buildAtGroups(query)`（按类型分组候选）、`injectAtToken(text, ref)`（剥 @query 插入 `[@type:name]` 纯文本标记）、`AT_TOKEN_RE`（解析回显用）；Consumes 既有列表端点 `hosts.ts/chains.ts/knowledge.ts/automations.ts` + `experts.ts`（专家组保持既有钉扎语义不变）。

- [ ] **Step 1: 写失败测试**：`atResources.test.ts` 断言：`injectAtToken('排查 @', ref)` 产出 `排查 [@host:node-1]` 且 @query 被剥净；`AT_TOKEN_RE` 从含标记文本反解出 type/name（供发送前校验与回显 chip）；分组候选按 query 过滤且每组封顶 8（沿用现名册 ≤8 纪律）。
- [ ] **Step 2: 跑红**：`pnpm vitest run src/components/session/atResources.test.ts`
- [ ] **Step 3: 实现数据源组装**：`atResources.ts` hosts/chains/knowledge/automations 走各列表端点惰性加载——首次 @ 取一次并缓存，失败静默降级为仅专家候选（沿用现名册降级纪律，不炸输入台）。
- [ ] **Step 4: 实现 chip 注入**：Composer @ 弹层从单组专家升级为分组 listbox（专家=钉扎行为原样、其余组=插入 chip）；chip 以 `[@type:name]` 纯文本进输入框（不做 contentEditable——纯文本标记是 spec §3.2 明文形态，发送面零转换）；chip 视觉样式经 `.composer-at-chip` 类走 token（禁硬编码色，对齐 G1 纪律）。
- [ ] **Step 5: 边界处理**：标记不可嵌套/不可含空格（AT_TOKEN_RE 单词边界）；发送前不校验资源存在性（后端注入语义挂账，前端只做纯文本透传）；后端注入语义挂账不顺手改。
- [ ] **Step 6: 跑绿 + 批 D 验收 + Commit**：`pnpm test && pnpm build`，commit `feat(composer): 批D2——@ 资源引用分组面板与 [@type:name] 标记注入`。

**批 D 验收判据**：vitest 全绿 + build 通过；CDP 走查（批727 配方）：斜杠面板分组渲染与键盘导航（↑/↓/Enter/Esc）、`/compact /policy plan /rename` 三命令实弹、@ 面板五分组候选与 chip 注入回显、`[@host:xxx]` 随消息发出后时间线纯文本可见。

---

## 批 E：排队消息交互面 + 中断回填（前端为主，与批 D 可并行）

### Task E1: 排队消息交互面（queue API 接线 + 排队中气泡 + 自动 promote）
**Files:** Modify `bianque-frontend/src/store/sessionStore.ts`（增排队域）, `src/components/timeline/EventTimeline.tsx`（排队中气泡）, `src/App.tsx`（submitInput 后刷新排队面）, `src/store/sessionStore.test.ts`; Create `src/components/timeline/QueueCard.tsx`, `src/components/timeline/QueueCard.test.tsx`
**Interfaces:** Produces sessionStore `queueItems/queueLoading/queueError` 状态与 `loadQueue(sid)/promoteQueue(sid, inputID)/removeQueue(sid, inputID)` 动作；Consumes 既有 `listSessionQueue/deleteQueueItem/promoteQueueItem`（sessions.ts:151-161）与 wire 类型（QueueItemView 等，types/api/sessions.ts:281-300）；运行中 Sender 不禁用为现状（injectInput 缺省即排队续跑），本任务只补可见面与时机优化。

- [ ] **Step 1: 写失败测试**：`sessionStore.test.ts` 断言：`loadQueue` 消费 `SessionQueueView.items` 入状态、promote 成功后重载排队面、`removeQueue` 条目消失；`applyEvent` 收到 `turn_ended` 且会话转非运行态时**边沿触发** `loadQueue` + 定时器（1.5s 延迟，让后端 drain 先走）自动 promote 首条——重复 turn_ended 不重复触发（幂等）；异常（首条已被后端 drain）静默重载不打断。
- [ ] **Step 2: 跑红**：`pnpm vitest run src/store/sessionStore.test.ts`
- [ ] **Step 3: 实现排队域状态与动作**：接入 sessionStore（文件分域暂不动，H2 统一拆）：
```ts
// sessionStore 新增切片（示意）
queueItems: QueueItemView[]; queueLoading: boolean;
loadQueue(sid: string): Promise<void>;        // GET /queue → items
promoteQueue(sid: string, id: number): Promise<void>;  // 成功后重载
removeQueue(sid: string, id: number): Promise<void>;   // 撤回，成功后重载
```
- [ ] **Step 4: 实现自动 promote 边沿**：`applyEvent` 的 `turn_ended` 分支挂边沿触发——1.5s 延迟定时器（让后端 drain 先走）后 promote 首条；重复 turn_ended 幂等；promote 404/409（已被后端消费）静默重载不打断。
- [ ] **Step 5: 实现气泡渲染**：EventTimeline 在末轮报告卡之后渲染 `<QueueCard>`（逐条：文本摘要两行截断 + 「提前执行」「撤回」两钮 + 进入位次）；App.tsx `submitInput` 成功后调 `loadQueue`；QueueCard 空队列不渲染。
- [ ] **Step 6: QueueCard 组件测试**：`QueueCard.test.tsx` 断言 promote 调用后回刷、撤回带 Popconfirm、错误经 `isErrorCode` 分派（对齐批740 `ApiError.isErrorCode` 通道，失败 toast 不阻塞列表）。
- [ ] **Step 7: 跑绿 + Commit**：`pnpm vitest run src/store/sessionStore.test.ts src/components/timeline/QueueCard.test.tsx && pnpm build`，commit `feat(timeline): 批E1——排队消息交互面（气泡/promote/撤回/turn_ended 自动续跑）`。

### Task E2: 中断回填（取消/失败后末次输入回填 Composer）
**Files:** Modify `bianque-frontend/src/store/sessionStore.ts`（中断回填动作）, `src/App.tsx`（onStop 链）, `src/store/sessionStore.test.ts`; Modify `src/store/composerDraftStore.ts`（prefill 来源标注）
**Interfaces:** Produces sessionStore `backfillOnInterrupt(sid): boolean`（从事件窗取当前轮末条 user 消息 → `composerDraftStore` 预填通道，返回是否回填）；Consumes 既有 composerDraftStore `seq/draft/consume` 外部预填通道（Composer 已消费，零改动即生效）与既有草稿持久化（批次254，输入实时落盘已保崩溃面）。
```ts
// 回填链路示意（零新增 API，全走既有面）
// Esc/停止 → onStop → cancelSession → SSE 终态事件（cancelled|failed）
//   → applyEvent 终态分支 → backfillOnInterrupt(sid)
//   → composerDraftStore.prefill(末条 user 文本)   // seq+1 驱动 Composer 预填
//   → Composer 既有 seq effect 并入输入框（确认权在用户）
```

- [ ] **Step 1: 写失败测试**：`sessionStore.test.ts` 断言：会话事件收到 `cancelled`/`failed` 终态时 `backfillOnInterrupt` 取该轮末条 user 消息文本入 composerDraftStore（seq+1 驱动 Composer 预填）；输入框已有非空草稿时不覆盖（宁窄勿吞——只补 message 提示「已保留你的输入」）；`succeeded`/正常终态不回填；同一终态事件幂等（重放不重复回填）。
- [ ] **Step 2: 跑红**：`pnpm vitest run src/store/sessionStore.test.ts`
- [ ] **Step 3: 实现**：`applyEvent` 终态分支（cancelled/failed）调 `backfillOnInterrupt`——user 消息源=事件窗投影的末条 `user` 角色文本（EventTimeline 已有同源投影，读取不动投影层）；接管并重启（takeover）路径**不回填**（onTakeover 已把文本带走）；对齐 MCode「Esc 中断时消息回填输入框」范式：Esc/停止按钮 → onStop → cancelSession → 终态事件 → 回填，链路各环节零新增 API。
- [ ] **Step 4: 跑绿 + 批 E 验收 + Commit**：`pnpm test && pnpm build`，commit `feat(session): 批E2——取消/失败终态末次输入回填 Composer`。

**批 E 验收判据**：vitest 全绿 + build 通过；CDP 走查：运行中补发消息 → 时间线「排队中」气泡出现 → 提前执行/撤回各一发 → 本轮收尾后 1.5s 内首条排队消息自动开新轮；运行中点停止 → cancelled 终态 → 末次输入回到输入框；输入框有草稿时中断 → 草稿保留不覆盖。

---

## 批 F：计划模式闭环 + /compact 指示（A-C 实弹绿后，建议 D/E 之后）

### Task F1: 后端 plan 档方案先出后批闭环 + type=plan 透出 + 批724 契约钉
**Files:** Modify `idl/approval.thrift`（DecideReq 增 `execute`）, `internal/service/approval/approval_svc.go`, `internal/engine/scheduler/plan/plan.go`, `biz/handler/bianque/bianque_api.go`; Create `biz/handler/bianque/plan_approval_contract_test.go`
**Interfaces:** Produces `DecideReq.execute`（optional bool：仅 `request_type=plan` 且 pending 单受理，非 plan 单传 execute=true → `400 + REQ_INVALID`）；plan 档提审单「批准并执行」走既有 `ExecuteAndVerify`（现状 FinalizePlanOnly）；拒绝回一轮方案修订（复用既有 reviseNote 循环，上限 1 次防打转）；Consumes 既有 `policy.ModePlan` 闸（plan.go:125/:170/:250/:326）与 `normalizePlanRequestType`（plan.go:81）。

- [ ] **Step 1: 写失败契约测试**：`plan_approval_contract_test.go` 断言：① plan 档会话提审单 `request_type=="plan"` 非空（**批724 案底回归钉**：空值 400 打死整轮，sess-1120-vc2ezmxx / 1126-vdr34ukn 两案）；② `execute=true` 于 plan 单受理、于非 plan 单（如 tune/chain_gate）返回 `400 + REQ_INVALID`（error_code 信封对齐批740）；③ 拒绝 plan 单后引擎进入修订重提一轮、二次拒绝即收口不再循环。
- [ ] **Step 2: 跑红**：`cd /private/tmp/bq739-master && CGO_ENABLED=0 go test ./biz/handler/bianque -run TestPlanApprovalContract`
- [ ] **Step 3: 改 IDL 并成对生成**：`DecideReq` 增字段（批C3 delegate_to 之后顺位）：
```thrift
9: optional bool execute (api.json="execute")  // 批F1：仅 request_type=plan 的 pending 单受理——
                                               // true=批准并执行（引擎走 ExecuteAndVerify）；
                                               // false/缺省=仅认可方案（现状 FinalizePlanOnly）
```
  跑 `make idl-gen && make ts-gen` 后**立即验 activity 手写路由存活**（`CGO_ENABLED=0 go test ./biz/handler/bianque -run TestHandWrittenRoutesRegistered`，批B5 三保险配方）。
- [ ] **Step 4: 实现审批面校验**：`approval_svc.go` Decide 分派对 `execute` 校验——非 `request_type=plan` 单传 `execute=true` → `400 + REQ_INVALID`；`bianque_api.go` Decide handler 透传字段。
- [ ] **Step 5: 实现引擎分支**：`plan.go` plan 分支 AwaitDecision 获批读 `execute`——true 走 `ExecuteAndVerify`（`RequiresExecution` 方案），false 保持 FinalizePlanOnly（「仅认可」语义）。
- [ ] **Step 6: 实现拒绝回修订**：rejected → 复用既有 reviseNote 循环发一轮修订重提（上限 1 次，防打转），二次拒绝按现状收口（会话内不循环重提的既有兜底不变）。
- [ ] **Step 7: 跑绿 + Commit**：`CGO_ENABLED=0 go test ./internal/service/approval/... ./internal/engine/... ./biz/handler/bianque/... -count=1 && make architecture-check`，commit `feat(approval): 批F1——plan 档方案先出后批闭环与 type=plan 契约钉`。

### Task F2: 前端计划卡（todo 清单渲染 + 批准/拒绝/仅认可）
**Files:** Create `bianque-frontend/src/components/timeline/PlanApprovalCard.tsx`, `src/components/timeline/PlanApprovalCard.test.tsx`; Modify `src/components/timeline/ApprovalCard.tsx`（request_type=plan 分派计划卡）, `src/api/approvals.ts`（decide 增 execute 参数）, `src/components/session/TodoProgressPanel.tsx`（latestTodos 提取器导出复用）
**Interfaces:** Produces `PlanApprovalCard`（清单=事件窗最新 todo_updated 的 todos 投影 + 三钮：批准并执行/仅认可方案/拒绝修订）；`approvalsApi.decide(..., execute?: boolean)`；Consumes F1 `DecideReq.execute`、`ApprovalView.request_type`（wire 已有，零 ts-gen 新字段之外改动）、TodoProgressPanel `latestTodos` 提取器。
- [ ] **Step 1: 写失败测试**：`PlanApprovalCard.test.tsx` 断言：pending 计划卡渲染 todo 清单（in_progress 高亮/done 划线，与 TodoProgressPanel 同词表）；「批准并执行」以 `decision='approved', execute=true` 提交、「仅认可」`execute=false`、「拒绝」`decision='rejected'`；提交后卡片回读 getApproval 刷新已决态；非 plan 类型 ApprovalCard 渲染不变（回归面）。
- [ ] **Step 2: 跑红**：`pnpm vitest run src/components/timeline/PlanApprovalCard.test.tsx src/components/timeline/ApprovalCard.test.tsx`
- [ ] **Step 3: 实现**：`latestTodos` 从 TodoProgressPanel 导出（单源不复制）；ApprovalCard 按 `a.request_type === 'plan'` 分派 PlanApprovalCard；错误分派走 `isErrorCode`（403 委派通道等既有行为零回归）。
- [ ] **Step 4: 跑绿 + Commit**：`pnpm vitest run src/components/timeline/ && pnpm build`，commit `feat(timeline): 批F2——计划卡三钮决策接入 plan 档审批`。

### Task F3: /compact 阈值指示收口（双模式切换为存量核验）
**Files:** Modify `bianque-frontend/src/components/session/ContextWindowRing.tsx`, `src/components/session/contextComposition.tsx`（ContextUsagePanel 阈值提示）; Modify `src/components/session/Composer.test.tsx`
**Interfaces:** Produces 环/面板 ≥85% 阈值提示「接近窗口上限，建议 /compact」；ringTone 色值顺带 token 化（G1 预演）；Consumes 既有 useContextReading（llm_usage 投影，pressure.pct）与 D1 `/compact` 命令。存量核验（不动代码）：双模式切换入口=Composer ModePicker 5+4 档 + SessionTuners，已在位——本任务只补 compact 面，spec §3.6 其余为存量。
- [ ] **Step 1: 写失败测试**：`Composer.test.tsx`（或 contextComposition 现有测试文件）断言 pct≥0.85 时环 title 与面板出现提示文案、<0.85 无提示；ringTone 返回 `var(--fn-*)` 引用而非字面量。
- [ ] **Step 2: 跑红 → Step 3 实现**（阈值判据与 pressureTone 同源单处声明，防两处各判）→ **Step 4: 跑绿 + 批 F 验收 + Commit**：`pnpm test && pnpm build`，commit `feat(session): 批F3——上下文阈值 compact 提示与指示色 token 化`。

**批 F 验收判据**：后端 `go test` 全绿 + `make architecture-check` + activity 路由存活测试通过；前端 vitest + build 全绿；CDP 走查：会话切 `/计划` 档 → 提问 → 方案产出提审 → 时间线计划卡（todo 清单+三钮）→「批准并执行」后编排继续执行、「拒绝」后修订一轮再提；上下文环 ≥85% 显示建议 /compact 提示；extapi 回归跑批700 判据（body=report 帧口径齐全、零 text_delta 混入）。

---

## 批 G：视觉收口（token + 三态 + 稳定 key，独立可穿插）

### Task G1: 硬编码色 token 清理（点名清单 + 暗色装配图修复）
**Files:** Modify `bianque-frontend/src/octop-tokens.css`（补缺失 token）, `src/components/plugins/PluginDetailDrawer.tsx`, `src/components/layout/SessionList.tsx`, `src/components/shared/Tile.tsx`, `src/components/charts/chartShared.tsx`, `src/components/chains/ChainCanvas.tsx`, `src/components/session/TargetPendingCard.tsx`, `src/components/session/ContextWindowRing.tsx`; Modify `docs/DONE_CHECKLIST.md`（前端段新增色值 grep 自检行）
**Interfaces:** Produces 新 token：`--fn-chart-ok/--fn-chart-warn/--fn-chart-down`（chartShared STATUS_COLOR 与 ChainCanvas 状态表共用）、`--fn-edge-then/--fn-edge-else/--fn-edge-branch/--fn-edge-join`（ChainCanvas 边色）、`--fn-avatar-palette-*`（Tile TILE_COLORS 8 槽）；复用既有 `--fn-color-success/warning/error` 与 `--fn-color-warning-text`（SessionList `#d48806` → warning-text 族）。边界：只清色值不动布局类内联样式（spec §4.1 边界）。
- [ ] **Step 1: 定稿 token 表**：octop-tokens.css 新增上述 token（明暗双套取值——`:root` 与暗色作用域各一份，取值参照 octop 同族语义色）。
- [ ] **Step 2: 逐站点替换**（底账行号为 2026-12-02 现场值，替换前再对一次）：
  - PluginDetailDrawer 装配图 9 处 + 分类色表 3 处：`#fff` 白底改 `var(--fn-bg-elevated)` 族（**暗色装配图白底即此修复**）、连线/描边/文字色改语义 token；
  - SessionList :465/:474/:482 三处 `#d48806` → `var(--fn-color-warning-text)`；
  - Tile :2 TILE_COLORS 混合数组 → `--fn-avatar-palette-*` 8 槽全 token（含首槽既有 var 统一命名）+ :15 `#fff` → `var(--fn-color-on-brand)`；
  - charts/chartShared.tsx :11 STATUS_COLOR → `--fn-chart-ok/warn/down`（拓扑/时间线共用单源语义不变）；
  - ChainCanvas :66-84 EDGE_COLORS + STEP_STATUS 两表 → `--fn-edge-*` 与 chart 三色 token（与 chartShared 同族不双定义）；
  - TargetPendingCard :35 紫边 → `var(--fn-color-purple)`（octop 紫族已有则复用，缺则补）；
  - ContextWindowRing :13-15 ringTone → `var(--fn-color-error)/var(--fn-color-warning)/var(--fn-color-brand)`（F3 已预演则直接对齐）。
- [ ] **Step 3: grep 自检闸**：DONE_CHECKLIST 前端段新增一行——`grep -rn "#[0-9a-fA-F]\{6\}" src/components src/styles.css | grep -v octop-tokens` 增量评审纪律（存量白名单不搞大迁移，新增站点逐一收编）。
- [ ] **Step 4: 跑绿 + Commit**：`pnpm test && pnpm build`，commit `style(tokens): 批G1——硬编码色收编 octop-tokens 单源并修暗色装配图`。

### Task G2: 错误态三态组件（六站点替换）
**Files:** Create `bianque-frontend/src/components/shared/StateViews.tsx`, `src/components/shared/StateViews.test.tsx`; Modify `src/components/admin/WebhooksView.tsx`(:56-62), `src/components/admin/AuditLogsView.tsx`(:66-70), `src/components/memory/MemoryView.tsx`(:157-163), `src/components/admin/TeamsView.tsx`(:29-31), `src/components/admin/ExtApiView.tsx`(:66-78)
**Interfaces:** Produces `EmptyState`（复用 BianqueEmpty compact + 引导文案）、`ErrorState {error, onRetry}`（ErrorPanel 系视觉 + 重试钮）、`LoadingState`（骨架/探测占位）；各 View 增 `loadError` 状态位与重试回调。162 处存量 toast 不迁移（spec 边界），本任务只把「失败渲染成空态」改为「失败渲染成错误态」。
- [ ] **Step 1: 写失败测试**：`StateViews.test.tsx` 断言三组件渲染契约（EmptyState 文案、ErrorState 重试钮触发 onRetry、LoadingState 占位）；WebhooksView/AuditLogsView/MemoryView/TeamsView/ExtApiView 各一用例：mock 列表端点 reject → 页面出现 ErrorState 与重试钮、resolve → 数据表正常（ExtApiView 专项：probeExtApi reject 后 loading 结束且出现 ErrorState——修复无 .catch 永挂）。
- [ ] **Step 2: 跑红**：`pnpm vitest run src/components/shared/StateViews.test.tsx`
- [ ] **Step 3: 实现三组件**：`StateViews.tsx`——EmptyState 包 BianqueEmpty（compact 档）+ 引导文案；ErrorState 包 ErrorPanel 系视觉 + 重试钮；LoadingState 骨架占位（ExtApiView「探测中」收敛于此）。
- [ ] **Step 4: 五站点接入**：catch 分支改写 `loadError` + 重试回调；TeamsView 逐团队 `.catch(() => null)` 改收集失败名单聚合展示（部分失败不再无痕消失）；ExtApiView 补 `.catch` 并落 ErrorState（修 loading 永挂）；MemoryView :95-99 聚合元信息面 catch 保留豁免（增益面语义）。
- [ ] **Step 5: 跑绿 + Commit**：`pnpm vitest run src/components/shared/StateViews.test.tsx src/components/admin/ src/components/memory/ && pnpm build`，commit `feat(ui): 批G2——错误态三态组件替换六处静默吞错`。

### Task G3: 事件行稳定 key（key={i} → 事件 ID）
**Files:** Modify `bianque-frontend/src/components/timeline/EventTimeline.tsx`(:708), `src/components/timeline/timelineItems.tsx`（TimelineItem 透传事件 id）, `src/components/timeline/timelineItems` 相关测试与 `sessionStore.earlier.test.ts`
**Interfaces:** Produces 时间线行 key=底层 `WireEvent.id`（domain.ts:84，后端自增主键已透传）；投影合成的合成项（轮摘要等）以 `synthetic-{锚点事件id}` 兜底。
- [ ] **Step 1: 写失败测试**：扩展 `sessionStore.earlier.test.ts`（「加载更早」补页场景）：断言补页前后已渲染行 DOM 节点身份稳定（同一事件 id 前后 key 相等）、fade-up 动画类不重挂。
- [ ] **Step 2: 跑红**：`pnpm vitest run src/store/sessionStore.earlier.test.ts`
- [ ] **Step 3: 实现**：timelineItems 各构造器携带源事件 id；EventTimeline :708 `key={item.eventId}`；spec §4.3 验收判据即测试断言本体（details 展开态保留、动画不重播）。
- [ ] **Step 4: 跑绿 + 批 G 验收 + Commit**：`pnpm test && pnpm build`，commit `fix(timeline): 批G3——事件行 key 改用事件 ID 稳定补页态`。

**批 G 验收判据**：vitest + build 全绿；CDP 走查：暗色模式装配图截图对比（批675 charts-shot.mjs 配方，白底消失且明暗两套可读）；「加载更早」补页两连：已展开 details 保留、无动画重播；失败场景走查五站点错误态与重试闭环。

---

## 批 H：分包与巨石拆分（独立；建议在 D 后，命令面板/@ 面板模块已成形）

### Task H1: 24 页 React.lazy 路由级分包
**Files:** Modify `bianque-frontend/src/App.tsx`(:28-56 import 面 + :73 VIEW_PANES); Create `bianque-frontend/src/components/shared/PaneSuspense.tsx`
**Interfaces:** Produces 24 视图组件 `lazy(() => import(...))` 化 + `PaneSuspense`（Suspense fallback 骨架态，octop 骨架风格）；VIEW_PANES 保持 `Record<Exclude<AssetView,'sessions'>, ReactNode>` 穷尽性结构（编译器闸不松）。
- [ ] **Step 1: 基线度量**：`pnpm build` 记录 dist 首屏 JS 体积——`ls -la dist/assets/*.js | sort -k5 -n | tail`（index chunk 与总产物），数字进 commit message 作为对比基线。
- [ ] **Step 2: lazy 化**：24 个视图静态 import 改 `lazy(() => import(...))`；`VIEW_PANES` 每项包 `<PaneSuspense><XView/></PaneSuspense>`（Record 穷尽性闸不松——漏配仍编译失败）。
- [ ] **Step 3: 首屏件留静态**：会话主面（EventTimeline/Composer/Welcome/SessionHeader）与 LoginDialog/OverviewView 保持静态 import（首屏路径不拆）。
- [ ] **Step 4: 构建验证**：`pnpm build` 产物 chunk 分裂生效（每视图独立 chunk）、`pnpm test` 全绿（懒加载不破挂载测试——vitest 环境下 React.lazy 同步 fallback 可测）。
- [ ] **Step 5: Commit**：前后体积对比写入 commit message，commit `perf(app): 批H1——24 页 React.lazy 分包与骨架态`。

### Task H2: 巨石拆分（零语义变化）
**Files:** Split `src/components/timeline/EventTimeline.tsx`（766 行）→ 增 `src/components/timeline/timelineFeed.tsx`（投影组装喂入）与 `src/components/timeline/timelineViews.tsx`（三视图装配+会话内查找）——`timelineItems.tsx`（渲染分派，批次404 已拆）保持；Split `src/components/session/Composer.tsx`（750 行）→ D1 `slashCommands.ts` + D2 `atResources.ts` 已抽出，再拆 `src/components/session/composerSend.ts`（发送管线：send/takeover/history/draft 协同）与 `src/components/session/composerPanels.tsx`（@/斜杠候选面板 UI）；Split `src/store/sessionStore.ts`（638 行）→ `src/store/session/` 目录分域文件（events.ts / queue.ts / detail.ts，入口 re-export 保持 `useSessionStore` 单一消费面）
**Interfaces:** **`applyEvent` 事件翻译器单源不动**（可挪文件不改逻辑）；对外 import 路径不变（store 经入口 re-export；组件经原路径 re-export），全仓消费面零改动。
- [ ] **Step 1: 拆 sessionStore 分域**：状态切片按域挪文件（排队域=E1 已成形、事件域、详情域）；每挪一域跑 `pnpm vitest run src/store/` 全绿再挪下一域（小步快跑）。
- [ ] **Step 2: 拆 Composer 三模块**：候选面板 UI（composerPanels）→ 发送管线（composerSend）两步走，每步 `pnpm vitest run src/components/session/` 全绿。
- [ ] **Step 3: 拆 EventTimeline 剩余职责**：timelineFeed / timelineViews 两模块；渲染分派不动（避免簇内边变簇外边——批次三百五十一教训）。
- [ ] **Step 4: 终验 + Commit**：`pnpm test && pnpm build` 全绿 + 手工 smoke（会话页三视图切换/发送/排队/计划卡各一发），commit `refactor(ui): 批H2——EventTimeline/Composer/sessionStore 按域拆分（零语义变化）`。

**批 H 验收判据**：构建产物分包证据（dist 每视图独立 chunk + 首屏体积对比留存 commit message）；拆分前后 `pnpm test` 全绿且用例集零改动（零语义变化的硬判据）；CDP 走查回归批727 配方全链路一遍（登录闭环/欢迎台/目标反问卡/续跑闭环）。

---

## 终验三面（全批收口）

- **范式批（D/E/F）**：CDP 走查（批727 配方 + D/E/F 新面）+ 后端契约测试（F1 plan 提审面钉死）。
- **视觉批（G/H）**：分包证据（dist 体积对比）+ 暗色装配图截图对比。
- **43 实弹**：deploy-43.sh 版本失配闸 + 健康闸三层 + 保持性电池三发（批726 案底判据）；extapi 回归批700 判据。43 部署需用户令。
