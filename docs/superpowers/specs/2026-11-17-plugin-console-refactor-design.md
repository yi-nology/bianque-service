# 扁鹊插件管理面对标 ZCode 重构（批597）设计

> 状态：方向已批准（用户令「深度参考 ZCode 重构扁鹊插件逻辑，重前端兼顾后端」；范围分叉按侦察后的推荐方案 A 执行，市场浏览二期）
> 日期：2026-11-17
> 参考仓：`~/my_project/ZCode-ref`（zai-org/ZCode v3.18.2）
> 分支：`feat/plugin-console-refactor`（worktree `~/my_project/bq-plugin-refactor`，与批596 B 段在制品隔离）
> 批次：597（BATCHES.md 已领号）

## 0. 一句话

把插件管理面从「581 行单文件 + 弱契约」重构为 ZCode 形态的「store 分层 + 组件树 + 封闭词表诊断码 + 对账根因修复」，一期收口管理面体验与治理数据；市场浏览（商店 UI）显式延期二期。

## 1. 摸底证据

### 1.1 ZCode 侧（参考面）

- **契约**：plugin.json 多前缀兼容、PluginDiagnosticCode 30+ 精确错误码、userConfig 声明式 schema、engines 版本门禁。
- **加载**：discoverPlugins、原子激活+崩溃恢复事务、依赖闭包+环检测+同名 fail-closed、权威组件清单随加载产出（UI 免 join）。
- **市场**：7 种来源抽象、官方市场内置+CDN 双通道、featured 策展、版本门禁+安装前披露。
- **UI 分层**：PluginsSection.tsx 1438 行、PluginStorePage.tsx 880 行、zustand pluginManagementStore 512 行（plugins/diagnostics/activeOperations/describeCache/togglingPluginId）。
- **不适用面**：plugin-ui（MCP Apps webview）、pluginSandbox（Electron 沙箱）、plugin-sync（跨设备同步）——Electron/CLI 形态专属。

### 1.2 扁鹊侧（现状面）

- 包=目录 `experts/<pack>/`（pack.yaml + provenance.json）；「文件管定义、DB 管状态」。
- bq_plugin：Name/Source/Origin/Version/APIVersion/Fingerprint/Disabled/InstalledAt；审计六件已齐（install/upgrade/uninstall/enable/disable/rollback）。
- 前端 PluginsView.tsx 581 行单文件，无 store 分层；披露重试埋在组件里。
- **漂移根因**（批274 挂账）：SeedCore 只 fill 缺行不刷新 version/fingerprint，rsync 改文件不动登记行 ⇒ 插件页显旧版。

## 2. 目标与非目标

### 2.1 目标

1. 前端：PluginsView 拆 store + 组件树，对标 ZCode 管理面信息架构。
2. 后端：SeedCore→Reconcile（fill 保留 + refresh-on-mismatch）+ 封闭词表诊断码 + IDL 契约字段 + plugin.reconcile 审计。
3. 管理动作全经 store 操作队列走 api 客户端。

### 2.2 显式不做（二期挂账）

| 项 | 原因 |
|---|---|
| 市场浏览端点+商店 UI | 需 hub 目录 API 拍板（hub 是外部仓，内容单源纪律） |
| 依赖闭包+环检测 | 现有 depends_on 只做存在性检查，波及 pack-lint/seed-sync/hub validator 生态 |
| userConfig schema + data 目录 | 无实弹需求触发 |
| 版本门禁 engines | api_version 单点校验已够一期 |
| 原子激活崩溃恢复事务 | staging→rename 已有，崩溃恢复属罕见失效面，YAGNI |
| plugin-ui / pluginSandbox / plugin-sync | Electron 专属，不适用 web 控制台 |

## 3. 前端设计（重）

### 3.1 pluginManagementStore（新，zustand）

对标 ZCode pluginManagementStore。State：plugins（admin 视图数组）、componentsByName（装配面数组）、operations（操作队列：kind/label/status/startedAt/error）、togglingPluginName、searchQuery、activeTab、detailName。
Actions：fetchAll（并行拉 admin+components）、runOperation（入队→api→success 后 refetchAll / error 存分类结果）、classifyError（词面分类：破坏性工具授权→destructive_consent；强制安装提示→missing_deps_consent；其余 generic——词面判定沿用现状，服务端错误无类型，一期保留文本匹配，spec 记录此债）、setToggling、setSearchQuery、setActiveTab、setDetailName。
诊断摘要 selectors（从 plugins 派生，非独立 state）。

### 3.2 组件树

入口名 `PluginsView` 不变（routes.ts:18 / App.tsx:80 / SettingsView.tsx:43 三注册面；批556 教训：漏一注册面=空白页）。

```
PluginsView.tsx          瘦入口壳：标题+Tabs+渲染 list/skills/mcp
PluginListView.tsx       搜索+计数+卡片网格+页级诊断横幅
PluginCard.tsx           卡片（标签/工具面/凭证缺/诊断 chips/菜单）
PluginDetailDrawer.tsx   装配图+分区+诊断分节
PluginDiagnosticsPanel.tsx  卡片 chips / 抽屉分节 / 页级横幅共用
PluginInstallModal.tsx   安装/升级（路径/zip/强制安装勾选/披露重试）
usePluginOperations.ts   组件侧把 store 操作接 antd message/modal
```

### 3.3 交互不变式（重构不改行为）

- core 包保护语义不变：Switch disabled、卸载/回滚菜单仅 market 包。
- 披露 Modal 文案一字不改（服务端先拒→弹披露→带 allow_destructive_tools 重试）。
- 装配图 SVG（零依赖）原样迁移进 PluginDetailDrawer。
- 重载按钮语义不变。

### 3.4 前端测试

- store 用例：fetchAll/操作队列生命周期/披露分类器/toggling 态。
- 组件用例：PluginCard 诊断 chips、DiagnosticsPanel 三形态、PluginListView 搜索过滤。
- `make web-test` 全量绿。

## 4. 后端设计（兼顾）

### 4.1 Reconcile（SeedCore 演进）

`internal/service/plugin/reconcile.go`（新文件）：

- **fill**（现有 SeedCore 语义逐字保留）：快照有、登记无行 → 按快照声明来源登记。
- **refresh-on-mismatch**（新增）：登记行 Fingerprint 非空且 ≠ 目录 pack.yaml sha256 → 刷新 Version/Fingerprint/APIVersion；Source 翻转仅当 provenance.json 在位（2026-10-01 语义延续）。行指纹为空=TOFU 旧行 → 补齐 fingerprint 不判漂移。
- **diagnose-only**：登记在目录不在 → `dir_missing`（不自动删行，reload 清行语义不变）；pack.yaml 缺失 → `pack_manifest_missing`（不 refresh 不删）。
- 返回 `ReconcileResult{Filled, Refreshed, Diagnostics []PluginDiagnostic}`。
- SeedCore 变薄壳调 Reconcile，装配点 run.go:1648 不动；Filled/Refreshed 非空才发 `plugin.reconcile` 审计（无漂移=零噪声）。

### 4.2 诊断码封闭词表（一期 5 码）

| code | 条件 | 处置 | severity |
|---|---|---|---|
| register_missing | 目录有包、登记无行 | fill 消解 | informational |
| fingerprint_drift | 行指纹≠目录指纹 | refresh 消解 | informational |
| source_mismatch | 行 Source≠目录 provenance | refresh 按 provenance 翻转 | informational「已修正」 |
| dir_missing | 登记在目录不在 | 不自动修（reload 清行语义不变） | warning |
| pack_manifest_missing | 目录在但 pack.yaml 缺失 | 不 refresh 不删 | warning |

诊断语义：register_missing/fingerprint_drift/source_mismatch 是**观测+已处置**（informational，让管理员看到「发生过漂移且已自愈」）；dir_missing/pack_manifest_missing 是**观测+需人工**（warning）。

### 4.3 IDL 契约

`idl/plugin.thrift`：
- 新 struct `PluginDiagnosticView { 1: code, 2: severity, 3: detail }`。
- `PluginAdminView` 加字段 `diagnostics`（list<PluginDiagnosticView>）。
- codes 词表单源：Go 常量（reconcile.go）+ IDL 注释互指 + 词表锁测试（service/plugin 包内测试钉住两份词表一致）。
- `make idl-gen && make ts-gen` 成对跑；biz/handler TS 契约测试兜底漂移。

### 4.4 审计

- 新增 `AuditPluginReconcile = "plugin.reconcile"`（audit_svc.go 常量），boot 对账 filled/refreshed 非空时发摘要事件（per-pack 详情进 detail）。

## 5. 数据流（对账）

```
boot（run.go seedExperts/SeedCore 装配点）
  → Reconcile: fill 缺行 + refresh 指纹/版本漂移 + diagnose-only 收集
  → bq_plugin 行与 experts/ 实盘一致
  → GET /plugins/admin 返回 per-plugin diagnostics
  → 前端 PluginCard/DiagnosticsPanel 呈现「已自愈/需人工」
```

Reconcile 时机：boot 一次；管理动作（install/upgrade/uninstall）已同步登记，动作后无需再对账。显式「重新对账」按钮一期不做（YAGNI，boot 对账已消解 rsync 漂移）。

## 6. 测试矩阵

### 6.1 后端

- 对账漂移场景矩阵：①行指纹≠目录指纹（rsync 型漂移→refresh+诊断 informational）②登记缺行（fill+register_missing）③登记在目录不在（dir_missing warning，不删行）④行 Source=core 但 provenance=market（source_mismatch→翻转）⑤行指纹空（补齐不判漂移）⑥目录 pack.yaml 缺失（pack_manifest_missing）⑦无漂移零事件（审计零噪声）⑧refresh 不覆盖 Disabled/InstalledAt（升级不重置用户组合）⑨core 目录指纹变化也 refresh 且 Source 保持 core（provenance 不在位不翻转——seed 升级与 rsync 换内容共用此径）⑩refresh 后 List() 立即反映新版本。
- 诊断码词表锁测试：Go 常量词表 vs IDL 注释词表逐字一致。
- SeedCore 薄壳等价性：SeedCore 调 Reconcile 后语义不变。
- 审计零噪声断言：无漂移时零 reconcile 事件。

## 6.2 前端

- store 用例（pluginManagementStore.test.ts）：fetchAll、操作队列（running→success→refetchAll、error→classified）、classifyError 三类词面、toggling 态。
- 组件用例：PluginCard 诊断 chips、PluginDiagnosticsPanel 三形态（chips/分节/横幅 variant）、PluginListView 横幅触发（有 warning 诊断时）。
- `make web-test` 全量绿。

## 7. 门禁与验证

- `make idl-gen && make ts-gen` 成对（改 IDL 忘跑 ts-gen 会在 go test 直接红）。
- 改 web/ 后 `make console-build` 与 go build **成对**（控制台 embed 进二进制）。
- `make architecture-check` 绿；新文件不破依赖方向（service/plugin 不上探 engine）。
- `make web-test`（store+组件测试）。

## 8. 风险与缓解

| 风险 | 缓解 |
|---|---|
| 前端拆分引入行为回归 | 交互不变式清单（§3.3）逐项核对 + 组件测试 |
| refresh 误修「行新目录旧」罕见场景（手工 DB 改动） | 「文件管定义、DB 管状态」原则下目录是定义源，refresh 方向恒 row←dir；手工 DB 改动本就该被目录纠正 |
| refresh 误覆盖 market 升级写入的新行 | refresh 仅在行指纹≠目录指纹时触发——升级后行与目录一致不触发，安全 |
| 诊断码词表漂移 | 词表锁测试 + IDL 注释互指 |
| 并行会话冲突面 | worktree 隔离 + 精确 git add；IDL PluginAdminView 字段追加正交 |

## 8.1 并行会话冲突面（重要）

批596 B 段在制品在 publish/model/repo（finalize_outbox）+ finalize/publisher/recovery/tables_test/open.go——本批**不碰**这些路径。IDL PluginAdminView 字段追加与 kylin-ai-plugin 批的 knowledge_docs/render_rules/write_tools 字段追加正交（追加字段无冲突）。

## 9. ZCode 借鉴映射表

| ZCode | 扁鹊一期落地 | 期数 |
|---|---|---|
| PluginDiagnosticCode 词表 | 诊断码封闭词表+锁测试 | 一期 |
| pluginManagementStore 分层 | pluginManagementStore（zustand） | 一期 |
| PluginsSection/PluginStorePage 分层形态 | entry+list+card+drawer+modal+diagnostics panel | 一期 |
| 安装前披露 | 披露重试保留（反应式，文案不变） | 一期 |
| 权威组件清单随加载产出 | componentsByName（已有端点，前端免 join） | 一期 GET /plugins 已含 |
| 依赖闭包+环检测 | — | 二期 |
| 市场多来源+目录 API | — | 二期（需 hub API 拍板） |
| userConfig schema+data 目录 | — | 二期 |
| 原子激活崩溃恢复 | — | 二期（YAGNI） |
| plugin-ui/pluginSandbox/plugin-sync | — | 不适用 |

## 10. 文件清单

### 后端

- 新 `internal/service/plugin/reconcile.go` + `reconcile_test.go`
- `internal/service/plugin/plugin_svc.go`（SeedCore 变薄壳）
- `internal/service/audit/audit_svc.go`（+1 常量）
- `idl/plugin.thrift`（+PluginDiagnosticView + PluginAdminView.diagnostics）
- 生成件：thrift 生成 Go 与 `web/src/types/api/plugins.ts`（make idl-gen/ts-gen 生成，禁手编）
- handler 组装面：biz/handler/bianque/bianque_api.go 的 ListPluginAdmin handler 透传 diagnostics（hz regen 外科式改法）
- run.go 装配点不动（SeedCore 名字不变；批596 B 段在制品在 scheduler/publish 与 repo/model，run.go 不在其列）
- **不碰清单**（批596 B 段在制品）：finalize/publish/recovery/model/finalize_outbox/repo/finalize_outbox、open.go、tables_test.go

### 增量小件

- 前端测试与组件新增件清单见 §3.2/§3.4。

### 二期挂账

- 市场浏览端点+商店 UI（hub 目录 API 面核实后立项）
- 依赖闭包+环检测
- userConfig schema+data 目录
- Phase2 前提：核实 hub GET /api/v1/plugins/admin 登记面能否当目录源；不能则 hub 侧加目录端点（跨仓工作，另立批次）

## 11. 验收标准

1. 后端对账矩阵 10 场景用例全绿；词表锁测试绿；审计零噪声断言绿。
2. IDL 改动 ts-gen 生成件同步（TS 契约测试绿）。
3. 前端 store+组件测试绿；make web-test 全量绿。
4. make architecture-check 绿；console-build+go build 成对绿。
5. 插件页：卡片带诊断 chips、抽屉有诊断分节、有 warning 诊断时页级横幅出现；安装/升级/启停/回滚/卸载全链交互语义与重构前一致（披露 Modal 文案一字不改）。验证面=组件测试 + make web-test 全量绿 + e2e 冒烟（8900 冒烟配方在案）。
6. 215 实弹印证（后续窗口）：215 的 experts 挂 ro 挂载（批274 已知 EROFS 面），rsync 漂移正是本批 boot 对账要治的病——215 下次重启时 boot 对账应自动消解登记行漂移。
