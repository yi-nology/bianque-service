# 会话页重构 P2：快照 + 投影 reducer（批次五百一十延续）

> 上游设计：`docs/superpowers/specs/2026-11-07-console-session-page-rebuild-design.md` §5/§6/§10-P2。
> P1 已交付：事件词表 90 条、7 类载荷构造器、`web/src/types/events.ts`、`web/src/runtime/normalize.ts`、
> `event-gen`/`event-check` 双门禁。P2 在此之上把「首屏靠事件回放」改成「快照 + 尾部增量」。

## 目标与验收（可测量）

| 判据 | 现状 | P2 目标 |
|---|---|---|
| 首屏 REST 事件条数 | 最多 `EVENT_PAGE_CAP=10` × 500 = **5000** | **≤ 500**（1 页，仅尾部窗口） |
| 审批卡依赖 | `approval_requested` 事件到达后二次拉取 | **快照直出**；零事件回放时审批卡仍可见 |
| 重新登录 | `cursor.current = 0` ⇒ 全量回放 | 重新取快照（含 `last_event_id`）⇒ 不重放 |
| 首屏请求数 | `getSession` + 审批列表 + 报告 = 3~4 | **1**（`/snapshot`） |
| 未知类型 | `Record<string, unknown>` 盲区 | `unknown` 桶（上限 200，可观测计数） |

## 与设计稿的两处勘误（以实仓为准，执行时不要再改）

1. **`report_md` 不新增字段**：`SessionView.final_report`（`idl/session.thrift:14`）已经是终报，
   前端现在也从它取（`web/src/api/sessions.ts` 无独立报告端点）。快照再放一个 `report_md`
   等于同一事实两个字段 ⇒ 必然漂移。快照**复用** `session.final_report`。
2. **不需要「先订阅再查快照」**：设计稿 §5.2 担心快照与订阅之间的空档会丢事件。实仓的
   SSE 是**回放式**（`repo.ListEvents(after=)` 把 `after` 之后的全量按序补发，见
   `internal/repo/repo_event.go`），所以「先取快照拿 `last_event_id` → 再订阅 `after=last_event_id`」
   在协议上就**不会丢**：快照之后产生的事件 id 必然 > `last_event_id`。先订阅反而要写
   去重合并，多一条易错的路径。P2 采用「先快照、后订阅」，并把这条理由写进 hook 注释。

## 实施勘误（对本计划自身，执行后回填）

1. **`MaxEventID` 名字已被占用**：`internal/repo/repo_event.go` 已有 `MaxEventID(ctx, db)`（全表最大，SSE 全局尾随游标用），Go 无重载 ⇒ 本计划的会话版落地为 **`MaxSessionEventID(ctx, db, sessionID)`**。语义上也**不能**复用它：契约是「该会话最后一条」，全表最大会把别的会话进度算成游标（前端 `after=` 订阅虽不丢事件，但字段含义错了）。
2. **`conv_mode` 的赋值是冗余的**：`toSessionView` 已经拷贝 `ConvMode`，`GetSession` 里那行重复赋值被删掉（两处赋值＝两处漂移面）。其余四个（`goal_*` / `pending_*` / `memory_*`）`toSessionView` 不带，仍由 `buildSessionView` 补——**这几个字段各测一条绝对断言**，因为「两个端点都走同一个 builder」的 DeepEqual 只能证明一致、**证不出 builder 少填**（少填时两边一起少填，照样相等；已用变异验证）。
3. **`ListStepsBySession` 的 Select 列表不含 `session_id`**：契约就是不回该列，所以快照的环节隔离只能按「条数 + 内容」判，不能断言 `steps[i].SessionID`。

4. **游标不存 store**：游标仍单源在 `useSessionEvents` 的 `cursor` ref（它每帧写入，进 store 会变成每帧一次全量重渲染）。`hydrateSnapshot` 只负责事实面（session/steps/approvals/metrics/清事件窗），hook 自己把 `snap.last_event_id` 写进 ref。因此本计划 Task 6 判据①的「cursor === last_event_id」改由 Task 7 的 hook 用例钉（断言 SSE URL 是 `after=last_event_id`，且零 `format=json` 回填）。
5. **未知桶的判据是词表成员（`isKnownKind`），不是 `isTypedKind`**：词表 90 条里 P1 只迁了 7 条载荷，拿 `isTypedKind` 当未知判据会把 83 条已登记类型全算成未知 ⇒ 未知桶恒满、真未知被淹没。为此在 `types/events.ts` 新增 `EVENT_KIND_SET`/`isKnownKind`（仍以 `eventkinds.ts` 生成件为单源）。
6. **metrics 的延迟坏值口径**：计划写「负值钳零」，落地改为「**不改写上一值**」——钳零会把坏数据说成「0ms」，等于在观测面造假；保留上一值是「本帧没有可信观测」的诚实表达。同理延迟**取 last** 而不是累加。
7. **metrics 不另写累加器**：用量账本已有六维口径（cached/reasoning/unpriced/byAgent/byModel），`applyMetrics` 委托 `utils/usage.accumulateUsage`，只补它没有的 `latencyMs`；store 的 `usage` 字段随之收敛为 `metrics.usage`（单源，不并存两个账本字段）。

## 任务分解（10 个，逐个提交）

### Task 1：IDL — `SessionSnapshotView` + `GetSessionSnapshot`

**Files:** `idl/session.thrift`、`idl/bianque.thrift`（+ 生成物）

```thrift
struct SessionSnapshotView {
    1: SessionView session                 (api.json="session")
    2: list<StepView> steps                (api.json="steps")
    3: list<ApprovalView> approvals        (api.json="approvals")
    // 增量游标：查询时刻该会话的最大事件 id；0 = 该会话尚无事件。
    // 前端以它作 SSE 起点（after=last_event_id），因此**不要求**事件回放即可渲染。
    4: i64 last_event_id                   (api.json="last_event_id")
}
```

```thrift
    session.SessionSnapshotView GetSessionSnapshot(1: session.GetSessionEventsReq req) (api.get="/api/v1/sessions/:session_id/snapshot")
```

**判据**：`make idl-gen && make ts-gen` 后 `biz/model/session/session.go` 与
`web/src/types/api/sessions.ts` 都出现新结构；`go test ./biz/...` 的 TS 契约测试绿。
**注意**：`hz update` 会删 `biz/router/bianque/bianque.go` 的手写路由
`/overview/activity` —— 每次都要 `git checkout -- biz/router/bianque/bianque.go` 复原，
`TestHandWrittenRoutesRegistered` 会拦。

### Task 2：repo — 按会话取审批 + 会话最大事件 id

**Files:** `internal/repo/repo_approval.go`、`internal/repo/repo_event.go`、对应 `_test.go`

```go
// ListApprovalsBySession 会话内全部审批（不分状态、按 created_at 升序）。
// 快照用它替代「事件回放里抓 approval_requested 再逐条 getApproval」——
// 审批是**关系型事实**，不该从事件流重建（事件可能已被窗口裁掉/从未落库）。
func ListApprovalsBySession(ctx context.Context, db *gorm.DB, sessionID string) ([]model.Approval, error)

// MaxEventID 会话当前最大事件 id（无事件返回 0）。快照游标来源。
// 单列聚合，不读事件行——长会话（万级事件）下与 ListEvents 的代价差两个数量级。
func MaxEventID(ctx context.Context, db *gorm.DB, sessionID string) (uint64, error)
```

**判据**：`MaxEventID` 在有/无事件两种库上分别返回 最大 id / 0；`ListApprovalsBySession`
不返回他会话的审批（**跨会话隔离**，用两个会话各插一条钉住）。
**反向验证**：把 `MaxEventID` 的 `WHERE session_id` 去掉 ⇒ 跨会话隔离用例必须红。

### Task 3：service — `Sessions.Snapshot`

**Files:** `internal/service/session/session_svc.go`（+ 接口定义处）

```go
// Snapshot 一次装配首屏所需全部事实（session/steps/approvals/游标）。
// 与 Get 的区别：Get 只给 session+steps（前端还要再拉审批），Snapshot 把审批与游标
// 一并给出——首屏请求数 3~4 → 1。
func (s *Svc) Snapshot(ctx context.Context, sessionID string) (*SnapshotBundle, error)

type SnapshotBundle struct {
    Session     model.Session
    Steps       []model.CaseStep
    Approvals   []model.Approval
    LastEventID uint64
}
```

`Snapshot` 内部复用现有 `Get`（**不复制** session 装配逻辑），只额外补 approvals 与游标。
会话不存在时返回与 `Get` 同款错误（前端 404 分支不变）。

### Task 4：handler — `GetSessionSnapshot`

**Files:** `biz/handler/bianque/bianque_api.go`（hz 生成骨架 + 手填实现）

实现逐字段对齐 `GetSession` 的既有装配（`applyReportView`/`GetGoal`/`ConvMode`/
`PendingQuestion`/`SessionMemory`）——**抽成 `buildSessionView(ctx, sess, viewQuery)` 供两个
handler 共用**，禁止复制粘贴（复制出来的两处必然漂移；P1 已吃过「两处文案不一致＝至少一处漏判」的亏）。

```go
func GetSessionSnapshot(ctx context.Context, c *app.RequestContext) {
    var req session.GetSessionEventsReq
    if !bindReq(c, &req, "请求参数非法") { return }
    if !sessGuard(ctx, c, req.SessionID) { return }
    snap, err := deps.Sessions.Snapshot(ctx, req.SessionID)
    if err != nil { mw.Fail(ctx, c, err); return }
    view := buildSessionView(ctx, c, snap.Session)
    mw.SuccessResp(c, &session.SessionSnapshotView{
        Session: view, Steps: toStepViews(snap.Steps),
        Approvals: toApprovalViews(snap.Approvals), LastEventId: int64(snap.LastEventID),
    })
}
```

**判据**：契约测试断言 `/snapshot` 的 `session` 字段集与 `GET /sessions/:id` **逐字段相等**
（同一个 `buildSessionView` 出口，用同一条 seed 会话比对），`steps` 同理。
**反向验证**：让 `buildSessionView` 少填 `conv_mode` ⇒ 该用例红。

### Task 5：前端 api 客户端

**Files:** `web/src/api/sessions.ts`

```ts
export function fetchSessionSnapshot(sessionID: string): Promise<SessionSnapshotView> {
  return http.get(`/api/v1/sessions/${sessionID}/snapshot`);
}
```

必须走 `web/src/api` 客户端（archcheck `web-fetch-client-only` 只豁免 2 个 SSE 文件，
`useSessionEvents.ts` 是其中之一，但快照是普通 REST，**不得**裸 fetch）。

### Task 6：store — `hydrate` + `unknown` 桶

**Files:** `web/src/store/sessionStore.ts`、`sessionStore.test.ts`

- 新增 `hydrateSnapshot(snapshot: SessionSnapshotView): void`：一次性写入
  `session/steps/approvals/cursor`，**清空** `events` 与 `deltas`（换会话/重登时旧窗口无意义）。
- `applyEvent` 顶部：`if (!isTypedKind(kind)) pushUnknown()` —— 未知类型进
  `unknown: { kind, count }[]`（**按 kind 聚合计数**，不存原文：上限 200 条原文会把窗口挤爆，
  这与 `MAX_EVENTS` 裁剪是同一类错）。
- `approvals` 的二次拉取保留（**新增**审批仍需详情），但 `hydrateSnapshot` 之后
  `applyEvent` 见到 `approval_requested` 且 id 已在快照里 ⇒ 跳过拉取。

**判据（表驱动）**：① `hydrate` 后 `approvals` 非空且 `cursor === last_event_id`；
② 同 id 审批事件不触发二次拉取（用 spy 断言 0 次）；③ 未知 kind ×3 + 已知 kind ×1 ⇒
`unknown` 只有 1 项且 count=3。
**反向验证**：把 `pushUnknown` 的聚合改成 push 原文 ⇒ 用例③红（长度 4）。

### Task 7：SSE 起点改造

**Files:** `web/src/hooks/useSessionEvents.ts`、`useSessionEvents.test.ts`

```ts
// 先快照、后订阅（P2 勘误 2：SSE 是回放式的，after=last_event_id 不会丢快照之后的事件）
const snap = await fetchSessionSnapshot(sessionID);
hydrateSnapshot(snap);
cursor.current = snap.last_event_id;
// 兼容历史空会话：last_event_id=0 时仍走一次单页回填（≤500），不再翻 10 页
if (cursor.current === 0) cursor.current = await backfillEvents(sessionID, applyEvent, 0, 1);
connect();
```

`backfillEvents` 增加 `maxPages` 参数（缺省仍 10，供「加载更早」复用；hook 内传 1）。

**判据**：单测用 stub fetch 断言 ① 首屏只有 snapshot + 1 次 `/events?after=<last>`；
② 快照失败时退化成旧行为（不白屏）；③ 重新登录（TOKEN_CHANGED_EVENT）会重取快照而非
`after=0` 全量回放。
**反向验证**：把 `cursor.current = snap.last_event_id` 改回 `0` ⇒ 用例③红。

### Task 8：投影骨架 + metrics 投影

**Files:** `web/src/runtime/projections/metrics.ts`（新）、`metrics.test.ts`、
`web/src/runtime/projections/index.ts`

```ts
// 每个投影都是纯函数 (prev, event) => next，保留结构共享；视图只读。
export interface MetricsState { promptTokens: number; completionTokens: number; llmCalls: number; costUsd: number; latencyMs: number }
export function applyMetrics(prev: MetricsState, ev: KnownEvent): MetricsState
```

P2 **只迁 metrics**（纯累加、无渲染耦合）。`conversation`/`steps` 投影留到 P3——它们与组件
拆分强耦合，提前迁会同时改「数据形状」与「渲染树」，出问题时分不清是哪边的锅。

**判据**：表驱动 6 例（`llm_usage` 累加 / 非用量事件不动 / `latency_ms` 取 last / 结构共享
（未命中返回同一引用）/ 负值钳零 / 未知 kind 不动）。
**反向验证**：把累加改成赋值 ⇒ 用例①②红。

### Task 9：未知桶可观测

**Files:** `web/src/components/.../ConnectionChip.tsx`（或等价状态位）

`unknown` 计数 > 0 时在连接状态位显示「未知事件 N 类」，点击展开 kind 列表。
不做自动上报（P4 再说），但**必须可见**——否则未知帧又回到静默黑洞。

### Task 10：验收与留档

1. `make web-test` / `web-lint` / `tsc --noEmit` / `go build ./...` / `make ci-verify`。
2. **首屏事件数实测**：起本机实例，打开一个 >5000 事件的历史会话，DevTools/日志记录
   `/events?format=json` 请求次数与条数（期望 0~1 次、≤500 条），写入 `docs/` 留档。
3. **零回放审批卡**：直接 `GET /snapshot` 断掉事件流（或在测试里 mock SSE 失败），
   断言审批卡仍渲染。这是设计稿 P2 的硬验收项。
4. 台账：`BATCHES.md` 五百一十行追加 P2 实绩。

## 风险

| 风险 | 处置 |
|---|---|
| `hz update` 删手写路由 `/overview/activity` | 每次生成后 `git checkout -- biz/router/bianque/bianque.go`，`TestHandWrittenRoutesRegistered` 兜底 |
| 快照与实时事件重复渲染 | `hydrate` 清空 events；重复 id 由 `applyEvent` 的 id 去重挡（已有） |
| `toApprovalViews` 与审批列表页视图漂移 | 复用既有 `ApprovalView` 转换函数，不新写 |
| 前端 store 497 行已接近 300 行告警线 | P2 不拆 store，只加 `hydrate`/`unknown`；拆分随 P3 组件一起做（拆分目标 ≤300 行） |
