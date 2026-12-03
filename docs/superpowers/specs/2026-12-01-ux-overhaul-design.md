# bianque 前后端用户体验全面优化设计（契约打底 → 范式移植 → 视觉收口）

- 日期：2026-12-01
- 状态：已批准（用户令：方案 B，允许破坏性重构，extapi 同步适配）
- **接管声明（2026-12-02，四轮评审 G39）**：批 D–H 由 [LoopForge 全生命周期程序 spec](2026-12-02-loopforge-full-lifecycle-design.md) 接管（其 §1：D/E/F 被 M2 吸收、G/H 被取代），**不再按本文独立执行**；批 A/B/C 后端契约面按原文并入其 M1a，前端消费面移交 M2。另注（其四轮评审实锤）：批 F「后端增加 plan_mode」与既有 `policy_mode=plan` 重叠，增量仅「批准后放行执行」；批 E「排队消息」的队列抽屉与 takeover 打断均已存在（`SessionControls.tsx`、`injectInput(takeover)`），增量仅编辑/引导/自动 promote。
- 参照物：MiniMax Code（MCode）/ ZCode 会话交互范式
- 仓库：后端 `bianque-service/`、前端 `bianque-frontend/`

---

## 0. 背景

bianque 已完成诊断主链路（会话/事件流/审批/知识/自动化/凭证）与 extapi 挂件双出口，功能面基本齐备。对照 MCode/ZCode 的「会话即产品」范式，当前体验短板集中在三层：契约层粗糙（裸 Query 无 schema、无机器可读错误码、事件语义两出口漂移、审批面偏二值）；会话范式缺位（无斜杠命令、@ 引用、排队消息交互面、中断回填、计划模式、上下文用量指示）；视觉债累积（硬编码色、零代码分割、静默吞错、巨石组件、不稳定 key）。本设计按「契约打底 → 范式移植 → 视觉收口」三梯队组织，批准口径为方案 B：允许破坏性重构，extapi 同步适配。

以下短板清单来自 2026-12-01 前后端双仓探索快照。表中行号均为探索快照，仅供实施导航；实施以现场为准。

### 0.1 前端短板（bianque-frontend）

| 编号 | 短板 | 证据（文件:行号，均为 2026-12-01 探索快照，实施以现场为准） |
|---|---|---|
| F1 | 路由级零代码分割，24 页全静态 import，首屏无页面级分包 | src/App.tsx:28-56 |
| F2 | 硬编码色值破坏主题一致性（暗色模式尤甚） | PluginDetailDrawer.tsx:149,174,182-183；SessionList.tsx:461,470,478；Tile.tsx:2；charts/chartShared.tsx:2,11；ChainCanvas.tsx:66-82；TargetPendingCard.tsx:36 |
| F2b | 内联样式巨石：1618 处内联 style vs 仅 246 处 var(--) | 全仓统计；styles.css 4544 行 |
| F3 | 六处静默吞错渲染成空态，失败与无数据不可分辨 | WebhooksView.tsx:38、AuditLogsView.tsx:33、MemoryView.tsx:97,161、TeamsView.tsx:87、ExtApiView.tsx:85 |
| F3b | 错误提示以瞬时 toast 为主，无持久内联错误位 | 全仓 162 处 message.error |
| F4 | 实时性不均：审批徽标 10s 轮询、总览 30s 轮询，与 SSE 实时面脱节 | SideNav.tsx:23、ApprovalsView.tsx:27、OverviewView.tsx:43 及各轮询点 |
| F5 | 事件行 key={i}，补页/更新时 DOM 状态丢失、动画重播 | EventTimeline.tsx:708 |
| F6 | 巨石组件：单文件 600-800 行，职责混杂 | EventTimeline 767 行 / Composer 750 行 / CredentialsView 647 行 / KnowledgeView 661 行 / ChainsView 652 行 / sessionStore 593 行 |
| F7 | 批736 挂账：部分放行 approved_steps DTO 透出 + ApprovalCard 勾选 UI 与 DTO 对齐 | idl/approval.thrift + ApprovalCard.tsx（勾选雏形已有，对齐边界现场核实） |

### 0.2 后端短板（bianque-service）

| 编号 | 短板 | 证据（文件:行号，均为 2026-12-01 探索快照，实施以现场为准） |
|---|---|---|
| B1 | GET /api/v1/sessions 无分页写死 200 条；team 过滤在 handler 内存后滤，不补齐分页 | bianque_api.go:88-105 |
| B2 | events 翻页参数零 IDL 裸 Query：format/limit/before/after 无 schema，before/after 互斥不校验 | bianque_api.go:292-308 |
| B2b | view/days/team 端点同款裸 Query，无 schema 无校验 | bianque_api.go:165,1494,99 |
| B2c | overview/activity SSE 手写路由不在 IDL，idl-gen 重新生成即删，5+ 次复发 | biz/router/bianque/bianque.go:119-123 |
| B3 | 错误码面不统一：BizError 与裸 409/429 文案混用，无机器可读业务码 | bianque_api.go:515（审批 409）、:322-324（连接配额 429） |
| B4 | SSE 每流 1 goroutine + 1 QPS PG 兜底轮询；身份配额 8/进程，512 超限即 429 | bianque_api.go:227-255,322-324 |
| B5 | 事件语义两出口不一致：主 API 全量推 vs extapi body=report 白名单 | internal/extapi/runs.go:105-107 |
| B6 | 审批面偏二值 +「无人可批」死锁文案：分离模式下普通操作者面对高危审批单无权决策，文案自认只能找管理员 | idl/approval.thrift:24；bianque_api.go:495-501（快照，现场核实） |
| B7 | 取消语义跨副本不一致：本副本 200 vs 他副本 202，前端按 HTTP 状态猜分支 | bianque_api.go:584-600 |
| B8 | 前端 README 技术栈声明过期（首段 React 18/antd v5，实为 19/v6） | bianque-frontend/README.md 首段 |

## 1. 目标 / 非目标 / 兼容承诺 / 现场核实纪律

### 1.1 目标

1. **契约现代化**：错误码枚举单源 + 分页契约入 IDL + SSE 两出口同帧面语义 + 审批 delegate（审批权转移）。
2. **范式移植**（对齐 MCode）：斜杠命令、@ 资源引用、排队消息交互面、中断回填、计划模式、双模式切换 + /compact 上下文指示。
3. **视觉收口**：硬编码色进 CSS 变量 token 单源、24 页路由级分包、错误态三态组件、事件行稳定 key、巨石组件拆分。

### 1.2 非目标

- 不重写前端仓，不换 UI 组件库 / 路由 / 状态库（react-router、react-query 不引入）。
- 不动 kylin/106 对接面。
- 不动 SSE 断连重连、游标续传、滚动记忆等已实弹打磨件（只补齐，不重构）。

### 1.3 兼容承诺

- extapi 只加不删：`body=report` 参数名与语义永久保留。
- `auth.enabled=false` 缺省全放行行为不变。
- 43 部署需用户令，沿用 hostPath 原地覆盖 + 版本失配闸配方。

### 1.4 现场核实纪律

本文所有行号均为 2026-12-01 探索快照，仅供导航；每批实施前先现场核实目标文件 / 端点 / 事件形状，以现场为准，不得照抄快照行号。

---

## 2. 第一梯队：契约现代化（批 A/B/C）

### 2.1 错误码枚举单源（批 A）

- 新建 `internal/errcode` 包，Go 端业务码枚举单源。首版枚举表：`SESSION_NOT_FOUND`、`APPROVAL_ALREADY_DECIDED`、`APPROVAL_FORBIDDEN`、`STREAM_QUOTA_EXCEEDED`、`CANCEL_ACCEPTED`、`REQ_INVALID`、`PAGINATION_INVALID_COMBINATION`；实施时现场盘点 mw.ErrorResp 全量站点后补齐定稿。
- HTTP 错误信封增加机器可读 `error_code` 字段；信封形状现场核实后对齐项目既有 `{code, data, message}` 信封习惯。
- 大范围扫描 mw.ErrorResp 贫瘠面（仅文案无业务码的站点），按码重发（消解 B3 裸 409/429 混用面）。
- 前端 `ApiError` 增加 `errorCode` 字段，按码分派（如 `CANCEL_ACCEPTED` 不再按失败 toast）。
- App 级 ErrorBoundary：重试 / 回总览双出口，顺带覆盖 SSE 404 终结提示的落地呈现。

### 2.2 分页契约（批 B）

- `GET /api/v1/sessions` 改 keyset 分页：游标 = `(updated_at, id)`，请求 `?cursor=&limit=`，响应 `{items, next_cursor}`，`next_cursor` 空串 = 已尽。响应形状为破坏性变更，前端同步适配（部署窗要求见 §7）。
- team 过滤从 handler 内存后滤下沉 SQL where，与分页同层生效（消解 B1 滤后不补齐）。
- events 端点 `format/limit/before/after` 入 IDL 注释文档化 + 互斥校验：`before/after` 同传返回 400 + `PAGINATION_INVALID_COMBINATION`；view/days/team 端点同款收编（消解 B2/B2b）。
- Thrift IDL 对 Query 参数表达力有限 → 降级预案 = IDL 注释 + 互斥校验 + 契约测试钉死参数面。
- overview/activity SSE 手写路由收编三保险 = 生成器保护注释 + 契约测试 + DONE_CHECKLIST 增加「idl-gen 后核验 activity 路由存活」步骤（消解 B2c 复发）。
- SSE fanout 层为可选增效：同会话多 SSE writer 共享一上游订阅，削减每流 1 goroutine + 1 QPS 兜底轮询（B4）。

### 2.3 SSE 统一 + 审批增强（批 C）

- 主 API session events 新增 `frames=report` 过滤参数，与 extapi `body=report` 对齐到同一 kind 白名单过滤函数（单源）；旧全量语义保留为缺省（消解 B5 双出口漂移）。
- extapi 对外保留 `body=report` 参数名，内部改调同一过滤函数（兼容承诺：只加不删）。
- 审批 decide 增加 `decision=delegate` + `delegate_to` 参数：审批权转移给候选审批人，转移落审计；`APPROVAL_FORBIDDEN` 响应附 `can_delegate=true` + 候选名单，消除「无人可批」死锁文案（消解 B6）。
- 批736 挂账清偿：`approved_steps` 经 IDL DTO 透出 + 前端 ApprovalCard 勾选 UI 与 DTO 字段名/语义对齐（探索发现 ApprovalCard 已有部分放行勾选雏形，对齐边界现场核实；消解 F7）。

---

## 3. 第二梯队：范式移植（批 D/E/F）

### 3.1 斜杠命令（批 D）

- 前端本地解析器 + 命令注册表（纯前端，不动后端）。
- 首版命令表：`/compact`、`/model`、`/expert`、`/policy`、`/share`、`/fork`、`/rename`、`/export`、`/help`。其中 `/compact` 调已有 `POST /sessions/:id/compact`；`/model` `/expert` `/policy` 映射已有会话配置端点（`/sessions/:id` 配置面：mode/expert_slug/policy-mode）；`/share` `/fork` `/rename` `/export` 映射现有 REST 端点；`/help` 为纯前端帮助面板。

### 3.2 @ 引用（批 D）

- `@` 触发资源引用面板（主机/集群/专家/链/自动化/知识文档），选中注入结构化 chip；建会话时映射 entry/host/cluster 参数——后端近零改动，数据源用现有 REST 列表端点。
- 引用 token 形态：前端渲染 chip，会话输入中为纯文本标记 `[@type:name]`；后端 prompt 组装层识别标记并注入对应资源上下文（批F 后端增量之一，与计划模式同批评估）。

### 3.3 排队消息交互面（批 E）

- 运行中 Sender 不禁用：消息入 queue API（已有 `POST /sessions/:id/queue` + promote/delete 端点族，批736 实弹 12 步方案中的既有队列机制）。
- 时间线渲染「排队中」气泡，支持 promote（提前执行）与撤回。
- 轮次间衔接：前端监听当前轮 `turn_ended` 后定时器自动 promote 首条排队消息；双保险 = 后端 drain 队列本就是既有兜底机制，前端只做主动 promote 时机优化。

### 3.4 中断回填（批 E）

- 取消/失败/超时后，草稿与末次输入回填 Composer（纯前端：sessionStore 增加 draft 持久化）。
- 对齐 MCode「Esc 中断时消息回填输入框」范式。

### 3.5 计划模式（批 F）

- 后端会话配置增加 `plan_mode`：诊断方案先出后批，复用 approval 机制——方案产出 → 发 `approval_requested`（type=plan）→ 批准后放行执行，拒绝则回到方案修订。
- `idl/approval.thrift` 审批单类型增加 `type=plan`；批724 memory 案底「提审 400 request_type plan 老缺口」在本批清偿。
- 前端计划卡：`todo_updated` 事件已有 → 渲染计划项清单 + 批准/拒绝按钮。

### 3.6 双模式 + /compact 指示（批 F）

- 后端 mode 配置已存在 → 前端暴露 fast/deep 切换入口。
- `/compact` 命令 + 上下文用量指示条：`llm_usage` 事件已有 → 累计 tokens 指示条，接近阈值时提示 compact。

---

## 4. 第三梯队：视觉收口（批 G/H）

### 4.1 token 清理（批 G）

- 硬编码色值清理进 CSS 变量 token 单源，点名清单：PluginDetailDrawer 装配图 4 处、SessionList `#d48806` 族 3 处、Tile 1 处、chartShared 2 处、ChainCanvas 66-82 区段、TargetPendingCard 紫边 1 处（行号见 §0.1 F2 快照）。
- 新增代码纪律：lint/评审禁止新增硬编码色值。
- 顺手修复暗色模式下装配图白底问题。
- 边界：不搞大规模内联样式迁移，只清硬编码色值，不动布局类内联样式（F2b 存量不做大迁移）。

### 4.2 错误态三态组件（批 G）

- 新建 EmptyState / ErrorState / RetryState 统一组件，替换六处静默吞错站点：WebhooksView、AuditLogsView、MemoryView×2、TeamsView、ExtApiView（证据见 §0.1 F3）。
- 表单/抽屉错误位：antd Form 已有内联校验位，对齐即可。162 处 message.error 存量 toast 不做大规模迁移，只规范新增代码。

### 4.3 稳定 key（批 G）

- EventTimeline timelineItems 分派层事件行 `key={i}` 改用事件 ID 作 key：后端事件 ID 自增主键已有，前端投影层直接采用（消解 F5）。
- 验收判据：「加载更早」补页时，已展开的 details 状态保留、fade-up 动画不重播。

### 4.4 分包（批 H）

- 24 页全部 React.lazy + Suspense 骨架态；manualChunks vendor 拆分已有，本批补页面级分包（消解 F1）。
- 度量：构建后 dist 首屏 JS 体积与基线对比，批H 内自证留存。

### 4.5 巨石拆分（批 H）

- EventTimeline（767 行）→ 卡面分派 / 投影 / 视图切换三模块。
- Composer（750 行）→ 命令面板 / @ 面板 / 发送管线三模块。
- sessionStore（593 行）→ 文件分域拆分；applyEvent 事件翻译器是唯一事件→状态翻译器，单源不动。
- 纪律：拆分零语义变化，纯结构重构，行为前后一致（消解 F6）。

---

## 5. 实施批次

- **批次依赖**：A→B→C 契约线先行；D/E/F 在 A-C 实弹绿后开工（D/E 可并行，F 收尾）；G/H 独立于主线，可穿插执行。
- **每批流程**：现场核实 → 实现 → 测试 → commit → push → memory 记账 → 43 部署需用户令。
- 每批 43 部署均沿用 hostPath 原地覆盖 + 版本失配闸配方；破坏性变更批（B）的部署窗要求见 §7。

| 批次 | 内容 | 依赖 |
|---|---|---|
| A | 错误码枚举单源 + ApiError 分派 + ErrorBoundary | — |
| B | keyset 分页 + 裸 Query 收编 + SSE 路由三保险（+ 可选 fanout 增效） | A |
| C | frames=report 统一 + 审批 delegate + 批736 挂账清偿 | B |
| D | 斜杠命令 + @ 引用（前端部分） | A-C 实弹绿 |
| E | 排队消息交互面 + 中断回填 | A-C 实弹绿 |
| F | 计划模式 + 双模式 / compact 指示 + @ 标记后端注入 | A-C 实弹绿（建议 D/E 后） |
| G | token 清理 + 三态组件 + 稳定 key | 独立 |
| H | 分包 + 巨石拆分 | 独立（建议在 D 后，命令面板/@ 面板模块已成形） |

## 6. 验收标准

- **契约批（A/B/C）**：单测 + 契约门禁 + 43 实弹；错误码/分页/SSE 参数面以契约测试钉死产线指纹。
- **范式批（D/E/F）**：vitest + CDP 走查，沿用批727 配方（登录闭环/欢迎台/目标反问卡/续跑闭环 + 路由决策树）；图表走查沿用批675 charts-shot.mjs 配方；隔离面沿用批735 隔离矩阵四查（防枚举 + 契约钉）。
- **视觉批（G/H）**：构建产物分包证据（dist 大小对比）+ 暗色装配图截图对比。
- **extapi 挂件回归**：批700 案底判据——`body=report` 帧口径齐全、零 text_delta 混入。
- **43 实弹**：deploy-43.sh 版本失配闸 + 健康闸三层（双铁证/readyz/插件·专家持平）+ 保持性电池三发（批726 案底 12 发电池全绿判据）。
- **终验三面**：契约批（错误码/分页产线指纹）+ 范式批（CDP 走查）+ 视觉批（分包证据 + 暗色装配图截图对比）+ 43 实弹。

## 7. 风险与降级

| 风险 | 降级 / 预案 |
|---|---|
| Thrift IDL 对 SSE/Query 参数表达力有限 | 降级 = IDL 注释文档化 + 互斥校验 + 契约测试钉死参数面（见 §2.2） |
| sessions 列表响应形状破坏性变更（裸数组 → `{items, next_cursor}` 信封） | 部署窗 = 前后端同步翻：后端先上会破旧前端（读裸数组），前端先上会破新后端——必须同窗切换；hostPath 原地覆盖 + 版本失配闸配方已能分钟级同步翻 |
| schema 迁移双活窗口（批734 事故案底：AutoMigrate 只加列不改名 × 双活迁移窗，回滚不撤副作用） | 本设计无 schema 变更，无此风险；若实施中确需列变更，单独提请评审 |
| extapi 同步适配引入回归 | 每批跑批700 判据（body=report 帧口径齐全、零 text_delta 混入）；「只加不删」承诺由契约测试钉住 |
| idl-gen 吞手写 SSE 路由复发（B2c，案底已有多次被吞记录） | 批 B 三保险（生成器保护注释 + 契约测试 + DONE_CHECKLIST 步骤）先落地，idl-gen 操作后按清单核验 |
