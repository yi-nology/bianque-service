# 按用户启停插件（专家 / MCP / 技能 / 包）设计

- 日期：2026-11-20
- 批次：六百二十六
- 状态：已批准（用户令「你来弄吧」；brainstorming 六问已过）

## 0. 问题与目标

现有启停全是**全局**的（管理员一人决定所有人）：

| 维度 | 现状落点 | 判定面 |
|---|---|---|
| 包（领域包/插件） | `bq_plugin.disabled` | 加载期整包跳过（专家/链/声明 server 消失） |
| 专家 | `bq_expert_toggle.disabled` → `agents.Plugboard` | 调度器 15 处 `Plug.Enabled` |
| MCP server | `bq_mcp_toggle.disabled` → `Snapshot.MCPDisabled` | runner 工具面裁剪 |
| 技能 | `bq_expert_toggle.skills_override`（挂摘） | runner 技能装配 |

目标是让**不同用户有自己的可用面**，方便定向测试某个领域的专家/技能/MCP：

- 管理员设**天花板**（按用户黑名单，缺省全允许）；
- 用户在剩余集内**再收窄**（自助）；
- 只做减法：全局关掉的东西用户开了也无效；用户永远不能越权打开。

## 1. 语义（已拍板）

1. **两层治理**：有效可用 = 全局启用 ∧ 未被管理员禁用 ∧ 未被本人禁用。
2. **四个粒度**：包 / 专家 / MCP server / 技能，全部支持两层。
3. **生效范围**：仅真人交互会话（`Creator` 非空且非 `model.IsMachineCreator`）。机器身份
   （automation/alerts/im/webhook/ticket/openai/extapi）不做用户收窄，全局语义照旧。
   用户**手动发起**的链/工作流按该用户可用面执行：链引用了被用户关掉的专家 =
   与全局停用同语义（派发被拒，reason 区分 `disabled_by_user_scope`），如实失败。
4. **技能粒度**：按技能全局（不是专家×技能矩阵）。数据模型预留 `kind` 维度，后续要
   矩阵时加 `expert` 列即可，不破存量。
5. **包级是派生**：关包 = 该包专家 ∪ 该包技能 ∪ 该包声明的 MCP 一起不可用（装载期归属
   推导，不另维护清单）。
6. **平台骨架不可关**：`pluggable:false` 的专家（平台执行链必需成员，装载期闭锁）、
   `_shared` 平台级专家、以及包含锁定专家的包——两层写入都拒绝（明确报错，不静默）。
7. **每轮读 DB**：`HandleTask` 按 `Session.Creator` 解析一次，随轮次 ctx 下传。
   不做进程内缓存 ⇒ 多副本天然一致，改完下一轮生效（不复制现有全局开关的
   「本副本热更、他副本滞后」缺口）。
8. **失败开放**：作用域解析失败（DB 抖动）⇒ 按空作用域执行 + WARN 日志。用户偏好是
   测试隔离面，不是安全边界（安全边界仍由全局开关 + RBAC 守）。
9. **非目标（v1 明确不做）**：知识库/RAG 检索面按用户裁剪；包级禁用隐藏工作流模板
   （链引用了被关专家时如实失败即可）；匿名会话（无用户名，无作用域）。

## 2. 数据模型

单表，两层同表（`layer` 区分），只存**禁用**行（黑名单，缺省全允许）：

```go
// bq_user_asset_toggle
type UserAssetToggle struct {
    Username  string `gorm:"primaryKey;size:64"`   // bq_user.username
    Layer     string `gorm:"primaryKey;size:8"`    // admin|self
    Kind      string `gorm:"primaryKey;size:8"`    // pack|expert|mcp|skill
    AssetKey  string `gorm:"primaryKey;size:128"`  // 包名/slug/server 名/技能名
    Disabled  bool
    UpdatedBy string
    UpdatedAt time.Time
}
```

写面语义 = **整层全量替换**（一个事务内 delete where username+layer + insert 新禁用集），
与 `SetExpertSkills` 同款幂等语义；两层互不覆盖。

## 3. 服务面（`internal/service/assetscope`）

- `Resolve(ctx, username) *agents.AssetScope`：读两层 → 校验/展开 → 引擎用有效集。
- `Surface(ctx, username) Surface`：四类资产 × 状态（`global_enabled` / `admin_denied` /
  `self_disabled` / `locked` / `effective_enabled`），控制台一页渲染 + 悬停解释。
- `SetSelf(ctx, username, sets)` / `SetForUser(ctx, operator, username, sets)`：
  校验键存在、锁定项拒绝；管理员层写审计 `asset_scope.admin_set`（只记键名集）。
- 依赖注入（service 不 import 装配面）：`SnapshotStore`、包目录 provider（PluginSvc.List
  适配）、MCP 有效视图 provider、`*audit.AuditSvc`。
- 展开：
  - 关包 → `PackMeta.Experts`（新增 `Skills` 字段，装载期扫 `<pack>/skills/*`）；
  - 关包 → `MCPDecl.Pack == pack` 的 server；
  - 直接关专家/技能/server 原样并入。

## 4. 引擎接线

### 4.1 类型与上下文（`internal/agents/scope.go`）

```go
type AssetScope struct {
    Packs   map[string]bool // 原始（视图/事件用）
    Experts map[string]bool // 有效禁用集（含包展开）
    Skills  map[string]bool
    MCPs    map[string]bool // 含包展开；集群变体按基名判定
}
func (s *AssetScope) ExpertDisabled(slug string) bool
func (s *AssetScope) SkillDisabled(name string) bool
func (s *AssetScope) MCPDisabled(server string) bool // 基名/变体都命中
func (s *AssetScope) Signature() string              // 意图候选面缓存键
func WithAssetScope(ctx, s) context.Context
func AssetScopeFrom(ctx) *AssetScope
```

### 4.2 调度器

- `contract.Deps.AssetScopeFor func(ctx, creator) *agents.AssetScope`（nil=未装配）。
- `HandleTask` 认领成功后解析一次并 `WithAssetScope`；空作用域零开销。
- `contract.ExpertEnabled(ctx, deps, slug)` 成为唯一判定入口（全局 ∧ 用户）；
  15 处 `Plug.Enabled` 全部改走它；无 ctx 的 5 个内部函数补 ctx/scope 参数
  （`FilterDisabled` / `FailoverCandidates` / `parseSupervisorDecision` /
  `restoreTermDecisionPoint` / `autoResolveClarify`）。
- 派发拒绝 reason：用户作用域命中 = `disabled_by_user_scope`（与
  `disabled_by_operator` 区分，事件与决策树可解释）。
- 意图路由：`ClassifyAll` 的 `en` 谓词叠加作用域；LLM 候选面按 `scope.Signature()`
  缓存（无作用域走全局面零成本；`SwapPlug`/换模型/改门槛时清缓存）。
  缓存上限 32，超限整体清空（用户数有限，避免 LRU 复杂度）。

### 4.3 Runner

- `Run` 从 ctx 取作用域：
  - 技能：`effectiveSkills` 减去禁用集；**链钉扎技能被禁 = 本步失败**并返回明确错误
    （不静默降级——钉扎是确定程序）；
  - 工具面：`mcpDisabled ∪ scope.MCPs` 合并；集群变体（`k8sgpt@cluster`）在基名被禁时
    同样不可用；
  - `InvokeTool`（链 tool 节点直调）同一判定；
  - `use_skill` 的 on-demand 名单来自已过滤的 effectiveSkills，天然受限。

## 5. API（IDL）

```
GET  /api/v1/me/asset-surface                -> AssetSurfaceView
POST /api/v1/me/asset-scope                  -> SetMyAssetScopeReq   (self)
GET  /api/v1/users/:username/asset-surface   -> AssetSurfaceView    (admin)
POST /api/v1/users/:username/asset-scope     -> SetUserAssetScopeReq (admin)
```

- 读面返回四组 `AssetSurfaceItem{key,label,pack,global_enabled,admin_denied,
  self_disabled,locked,effective_enabled}`。
- 写面 = 整层全量替换的禁用集（四组字符串数组）。
- 权限：self 写面 = 新权限 `asset_scope.self`（admin/user 持有，viewer/anonymous 不持）；
  管理员层 = `asset_scope.manage`（仅 admin）。
- 审计：管理员层 `asset_scope.admin_set`；本人层 `asset_scope.self_set`（键名集，不含值）。

## 6. 控制台

1. **资产页内嵌**（ExpertsView / PluginsView 的插件/技能/MCP 三 Tab）：每项加
   「对我启用」开关；管理员额外看到既有全局开关；状态徽标：
   管理员已禁用 / 我的关闭 / 基座锁定（不可点）。
2. **我的插件专页**（设置 · 能力组新 Tab）：四组聚合，一处配完；与内嵌开关同一
   store（单一数据源，改完双面同步）。
3. **用户详情（admin）**：天花板编辑器——同一 Surface 数据，勾选 = 管理员禁用。

## 7. 测试与验证

- 单测：
  - 作用域解析：两层叠加、包展开（专家/技能/MCP）、锁定项拒绝、整层替换幂等；
  - 调度器谓词：全局关 ∧ 用户开 = 不可用；全局开 ∧ 用户关 = 不可用；
  - runner：技能剔除、链钉扎被禁失败、MCP 过滤含集群变体、InvokeTool 拒绝；
  - intent：作用域候选面不含被禁专家、无作用域走全局面、SwapPlug 清缓存。
- 契约：`make idl-gen && make ts-gen`、TS 契约测试、`make architecture-check`。
- 前端：资产页开关、专页分组、用户详情天花板；`make web-test`。
- 构建：`CGO_ENABLED=0 go build ./...` + `make console-build` 成对。
- e2e（可选）：admin 配天花板 + 用户自选 → 会话路由不再落到被禁专家。

## 8. 批次拆分（单批次内顺序）

1. 模型/仓库/归属推导 → 2. 服务 → 3. 引擎（调度器/意图/runner）→ 4. IDL/handler/装配
→ 5. 前端 → 6. 门禁与文档（BATCHES/AGENTS 增补）。