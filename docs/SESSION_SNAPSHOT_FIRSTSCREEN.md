# 会话页首屏实测留档（P2：快照 + 尾部订阅）

> 批次五百一十 · P2 验收记录（2026-11-08）。判据来源：
> `docs/superpowers/specs/2026-11-07-console-session-page-rebuild-design.md` §10-P2，
> 实施计划 `docs/superpowers/plans/2026-11-08-session-page-p2-snapshot-reducer.md` Task 10。
>
> 这份文件记的是**实测读数**，不是设计意图。设计稿写的目标（首屏 REST 事件 ≤500、
> 零事件回放时审批卡仍可见）在这里逐条给出对应读数与取证方式。

## 1. 结论（三行）

| 项 | 改造前（事件回放） | 改造后（快照 + 尾部订阅） |
|---|---|---|
| 首屏 REST 请求 | 最多 **10 次** `/events?format=json`（`EVENT_PAGE_CAP`=10） | **1 次** `/snapshot` + **1 次** SSE 起订（`after=last_event_id`） |
| 首屏事件条数（6000 条历史的会话） | 上限 **5000 条**（10×500），实测 12 页翻出 6000 条 / **724 KB** / 0.79s | **0 条**（实测回放 0 条；快照体 **1340 字节**） |
| 审批卡可见性 | 依赖 `approval_requested` 事件到达后再二次拉取 | 快照直出（实测 pending 审批 1 条，事件回放 0 条时仍可见） |

## 2. 实测环境与手法

- 二进制：`go build -tags embedded_console`（控制台产物 `web/dist` 同批构建），
  起在 `127.0.0.1:8977`；数据/专家/知识库全沙盘
  （`BQ_SQLITE_PATH` / `BQ_EXPERTS_DIR` / `BQ_KNOWLEDGE_DIR` / `BQ_RAG_BACKEND=local`），
  不碰本机 `data/`、`experts/`、`knowledge/`。
- 会话：`POST /api/v1/sessions` 建真实会话；再往 `bq_event` 播 6000 条
  `step_started`（外加应用自产的 7 条），`bq_approval` 播 1 条 `pending`。
- 读数来源：`curl` 计时 + 响应体字节数 + Python 解封套计数。**没有用 DevTools**——
  被测量的是 HTTP 面（请求次数/条数/字节），`curl` 能给出同样的确定性读数，
  且可重复、可留痕。

### 播种两个坑（复现时必踩，已修）

1. **`payload` 必须写 BLOB**：`model.Event.Payload` 是 `jsontext.Value`（`[]byte`），
   `sqlite3` 里写 TEXT 会让 gorm 扫描直接失败——
   `sql: Scan error on column index 7, name "payload": unsupported Scan, storing driver.Value type string into type *jsontext.Value`，
   接口报 500。用 `CAST('{}' AS BLOB)`。
2. **`datetime('now')` 是 UTC，应用按本地时间写库**：审批的 `expires_at` 若按 UTC 播种，
   清扫器拿本地时间字符串比较，会当场判 `expired`（实测踩到：`approval_status=expired`）。
   用 `datetime('now','localtime','+1 hour')`。

## 3. 旧首屏的代价（改造前，实测）

```
GET /api/v1/sessions/<sid>/events?after=<cursor>&format=json&limit=500   × N
old-path: requests=12 events=6000 bytes=724495  elapsed=0.791s
```

- 前端旧逻辑的硬上限是 `EVENT_PAGE_CAP=10` ⇒ 首屏最多 10 次请求、10×500=**5000 条**。
- 上表 12 次是**脚本故意不设上限**跑满整段历史（6000 条）的读数，用来给出「历史多长、
  代价多长」的线性关系；前端真实上限按 10 次记。
- 注：正因为「翻到 5000 条仍可能漏中段审批事件」（一百八十三实弹：40 次调用会话的审批
  事件在 ~#2900 之外），才有 P2——**不是性能问题，是正确性问题**：事件回放这条路径
  天然无法保证首屏事实齐备。

## 4. 新首屏的代价（改造后，实测）

```
GET /api/v1/sessions/<sid>/snapshot                       → 1340 字节 / 0.03s
GET /api/v1/sessions/<sid>/events?after=<last_event_id>&format=json → 0 条
new-path: calls=2 snapshot_bytes=1340 tail_events=0 last_event_id=12007
```

快照体字段（实测 `sorted(keys)`）：
`['approvals', 'last_event_id', 'session', 'steps']` —— 与 IDL `SessionSnapshotView` 一致。

**首屏事件条数 = 0**：`last_event_id` 就是该会话当前最大事件 id，`after=` 它起订
自然是空集；此后 SSE 只推增量。所以「首屏 REST 事件数 ≤500」这条目标不是靠调小分页
达成的，而是**回放这一步整个不存在**。

## 5. 零回放审批卡（P2 硬验收项）

实测（同一会话，事件回放 0 条的同时）：

```
snapshot approvals  = 1
approval id/status  = appr-measure-1 pending
SSE tail events     = 0   ← 零回放
```

即：审批卡的**数据来自关系型事实**（`bq_approval.session_id`，有索引），不来自
`approval_requested` 事件。断掉事件流，审批卡照样渲染。

单测侧另有两条钉着（不依赖起实例）：

- `biz/handler/bianque/session_snapshot_handler_test.go` 的
  `TestSessionSnapshotMatchesDetail`：**无任何审批事件**时快照直出审批卡，
  且 session/steps 与 `GET /sessions/:id` 逐字段相等。
- `web/src/hooks/useSessionEvents.test.ts`：首屏只发 snapshot + 1 次 SSE，
  快照失败时退化为一页回填。

## 6. 快照端点的成本判据（单测，与实测互为佐证）

`biz/handler/bianque/session_snapshot_cost_test.go` 的
`TestSnapshotReadsNoEventRows`：在 **10 条** 与 **6000 条** 两种历史规模下，
断言快照端点**读出的事件行数上界相同（≤1 行）**。

- 唯一命中事件表的 SQL 是游标聚合：`SELECT MAX(id) FROM bq_event WHERE session_id = ?`
  ——经 `Row()` 取不附着行数，故计 0。
- 上界取 1 而不是 0，是为了容下「游标改走 `Scan(&n)` 会计 1 行」这种**等价实现**
  （否则等于给合法重构开假红）；回放的量级是数百上千行，两者差三个数量级。
- 变异验证：让端点真的回放 500 条 ⇒ 红（10 条历史下读 11 行 / 6000 条历史下读 500 行）；
  把 `Row()` 改成 `Scan()` ⇒ 仍绿（无假红）。
- **这条判据的第一版写错过**：原写「命中 `bq_event` 的 SQL 条数应为 0」，一跑就红——
  游标聚合的 SQL 文本里也有 `bq_event`。「发了一条 SQL」与「读了一批事件行」不是同一件事，
  那个判据量错了维度。判据要量的是**返回行数**（gorm Trace 的 `RowsAffected`）。

## 7. 复现步骤

```bash
export PATH=/Users/zhangyi/go/bin:/Users/zhangyi/go/pkg/mod/golang.org/toolchain@v0.0.1-go1.27.3.darwin-arm64/bin:$PATH
export CGO_ENABLED=0

cd web && npx vite build && cd ..
go build -tags embedded_console -o /tmp/bq-p2-measure/bianque .

mkdir -p /tmp/bq-p2-measure/{data,experts,knowledge}
BQ_SERVER_PORT=8977 \
BQ_SQLITE_PATH=/tmp/bq-p2-measure/data/bianque.db \
BQ_EXPERTS_DIR=/tmp/bq-p2-measure/experts \
BQ_KNOWLEDGE_DIR=/tmp/bq-p2-measure/knowledge \
BQ_RAG_BACKEND=local \
  /tmp/bq-p2-measure/bianque -env local

# 登录 → 建会话 → 播种（payload 用 CAST('{}' AS BLOB)、时间用 localtime）→ curl 三个端点
```

端点口径（勿混）：快照是 `GET /api/v1/sessions/:session_id/snapshot`，
事件回放是 `GET /api/v1/sessions/:session_id/events?format=json&after=&limit=`。
