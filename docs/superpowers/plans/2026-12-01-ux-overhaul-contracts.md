# bianque 契约现代化（批 A/B/C）— Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 完成设计稿 §2 第一梯队契约现代化（批 A 错误码枚举单源与前端分派、批 B keyset 分页与裸 Query/手写路由收编、批 C SSE 帧白名单单源与审批 delegate/批736 挂账清偿），为 D–H 批范式移植与视觉收口打底。

**Architecture:** 后端新增叶包 `internal/errcode` 与 `internal/engine/events/filter.go` 单源收敛错误码与报告帧白名单；`biz/handler/bianque/common.go` 扩展错误信封写出 `error_code`（与 `oekit/middleware.ResponseMiddleware` 零冲突）；`GET /api/v1/sessions` 升级 `(updated_at, id)` keyset 分页并下沉 `team` SQL 过滤；审批 `Decide` 扩展 `delegate`（默认零 DDL 事件投影留痕）并在 `APPROVAL_FORBIDDEN` 附 `can_delegate` 与候选审批人。前端 `bianque-frontend` 同步适配 `ApiError.errorCode`、App 级双出口 `ErrorBoundary`、新会话列表信封与审批委派/部分放行回显。

**Tech Stack:** 后端 Go 1.25 / CloudWeGo Hertz / Thrift IDL / GORM（SQLite+PG 双兼容，全命令带 `CGO_ENABLED=0`）；前端 React 19 / TypeScript / Ant Design v6 / Zustand / Vitest（`pnpm test` / `pnpm build`）。

**Spec:** `/Users/zhangyi/my_project/bianque-service/docs/superpowers/specs/2026-12-01-ux-overhaul-design.md`（§2 批 A/B/C；§5 依赖；§6 验收；§7 风险）。

## Global Constraints

- **红线 1 — extapi 只加不删 & 无非审 schema 变更**：`extapi` 对外 `body=report` 参数名与语义永久保留；`auth.enabled=false` 缺省放行不变；禁改名/删列（AutoMigrate 仅加可空列须先停下提请评审；本计划 C3 默认零 DDL 事件投影）。
- **红线 2 — 破坏性变更同窗部署**：`GET /api/v1/sessions` 响应由 `{sessions}` 变为 `{items, next_cursor}`。提交序为后端（B1/B2）→ 前端（B3），**部署必须前后端同窗切换**（hostPath 原地覆盖 + 版本失配闸）。
- **红线 3 — 扫描策略红线（批718 案底）**：grep 盘点 `ErrorResp` 排除声明文件（`common.go`/`views.go`）时必须带上装饰接线面（`cmd/bianque/run_http.go`、`anonlimit.go`、`overview_extra.go`）；仅高频（≥3 处）+ 设计点名站点本批重发，罕见（<3 处）挂账后续批。
- **架构与生成纪律**：新包/新依赖先改 `docs/architecture-policy.yaml` 并跑 `make architecture-check`；改 IDL 成对跑 `make idl-gen && make ts-gen` 后立即验 `TestHandWrittenRoutesRegistered`。

## 挂账（本计划不含）

- SSE fanout 层（同会话多 writer 共享一上游订阅，spec §2.2 可选增效）：契约线实弹绿后按 43 产线连接配额实测数据决定是否立项。
- 罕见错误站点（<3 处，Task A1 Step 2 分档挂账部分）：归后续批随改随迁。

## 现场核实底账（2026-12-01 实测）

| 核实面 | 实测结论（取代 spec 快照行号） |
|---|---|
| `mw.Response` & 站点 | `oekit/middleware@v0.26.0` `ResponseMiddleware` 在非 2xx 或 body 含 `"code"` 时跳过包壳；`ErrorResp` 分布：`bianque_api.go` 94、`common.go` 1（`bindReq`）、`overview_extra.go` 1、`anonlimit.go` 1、`views.go` 1、`cmd/bianque/run_http.go` 2、`extapi/` 0 |
| `ListSessions` & 消费 | `idl/session.thrift:147` 现为 `ListSessionsView{sessions}`；`repo.SessionSummary`（`repo_session.go:382`）缺 `ID`；前端消费在 `src/api/sessions.ts:57`、`sessionStore.ts:224`、`SessionList.tsx`、`TeamDetailDrawer.tsx:37`（与 A4 改的 `client.ts` 不同文件） |
| `ErrorBoundary` & 404 | `src/components/shared/ErrorBoundary.tsx` 已有时间线单出口（仅刷新），`src/main.tsx` 未包 App 级；`useSessionEvents.ts:215` 404 仅 `console.warn` |
| `approved_steps`（736） | `idl/approval.thrift:19,28`、`views.go:124`、`bianque_api.go:505`、`approval_svc.go:330` 及前端待批勾选提交已在位；**缺口** = `ApprovalCard.tsx` 已决态无回显、全选仍传完整数组语义歧义、缺单源解析与单测 |
| `activity` & 审批模型 | `biz/router/bianque/bianque.go:119-123` 与 `contract_test.go:107` 已有基础保护但 `docs/DONE_CHECKLIST.md` 与 `Makefile` 缺项；`model.Approval` 无 `delegated_to` 列 |

---

## 批 A：错误码枚举单源 + ApiError 分派 + ErrorBoundary

### Task A1: `ErrorResp` 站点全量盘点与分档定稿
**Files:** Inspect `biz/handler/bianque/*.go`, `cmd/bianque/run_http.go`, `internal/extapi/*.go`
**Interfaces:** Produces 首版 `errcode` 枚举定稿清单；Consumes 无。

- [ ] **Step 1: 全量扫描（含装饰接线面，防批718 漏扫）**
  运行 `cd /Users/zhangyi/my_project/bianque/bianque-service && grep -rn "ErrorResp(" biz/handler/ cmd/bianque/ internal/extapi/ --include="*.go" | grep -v _test | grep -v "//"`，确认各状态码计数与点名站点。
- [ ] **Step 2: 定稿枚举分档**：必选枚举 = `SESSION_NOT_FOUND`、`APPROVAL_ALREADY_DECIDED`、`APPROVAL_FORBIDDEN`、`STREAM_QUOTA_EXCEEDED`、`RATE_LIMITED`、`CANCEL_ACCEPTED`、`REQ_INVALID`、`PAGINATION_INVALID_COMBINATION`、`DEPENDENCY_UNAVAILABLE`、`FORBIDDEN`、`CONFLICT`、`INTERNAL_ERROR`；罕见单点（<3 处，如市场 502）归通用码并注释挂账后续批。

### Task A2: `internal/errcode` 叶包 + 带 `error_code` 错误信封 + `BizError` 桥
**Files:** Modify `docs/architecture-policy.yaml`, `biz/handler/bianque/common.go`; Create `internal/errcode/errcode.go`, `internal/errcode/errcode_test.go`
**Interfaces:** Produces `errcode.Code`, `errcode.CodedError`, `errcode.New`, `errcode.FromBizError`, handler `codedErrorResp`/`failCoded`; Consumes `oekit/pkg/errors`, `oekit/middleware/hmw`。

- [ ] **Step 1: 政策登记 + 写失败单测**：在 `docs/architecture-policy.yaml` 登记 `id: errcode, roots: [internal/errcode], requires: [ext:github.com/oekit]` 并加入 `service.requires`；在 `errcode_test.go` 断言 `FromBizError`（400/403/404/409/503 映射）与 `Unwrap()` 保留原错误。
- [ ] **Step 2: 跑红**：`CGO_ENABLED=0 go test ./internal/errcode/...`
- [ ] **Step 3: 实现 `internal/errcode/errcode.go` 与 `common.go` 信封桥**
```go
package errcode

import (
	"errors"
	ekiterrors "github.com/oekit/pkg/errors"
)

type Code string

const (
	SessionNotFound              Code = "SESSION_NOT_FOUND"
	ApprovalAlreadyDecided       Code = "APPROVAL_ALREADY_DECIDED"
	ApprovalForbidden            Code = "APPROVAL_FORBIDDEN"
	StreamQuotaExceeded          Code = "STREAM_QUOTA_EXCEEDED"
	RateLimited                  Code = "RATE_LIMITED"
	CancelAccepted               Code = "CANCEL_ACCEPTED"
	ReqInvalid                   Code = "REQ_INVALID"
	PaginationInvalidCombination Code = "PAGINATION_INVALID_COMBINATION"
	DependencyUnavailable        Code = "DEPENDENCY_UNAVAILABLE"
	Forbidden                    Code = "FORBIDDEN"
	Conflict                     Code = "CONFLICT"
	InternalError                Code = "INTERNAL_ERROR"
)

type CodedError struct {
	Code     Code
	HTTPCode int
	Message  string
	Data     any
	Cause    error
}

func (e *CodedError) Error() string              { return e.Message }
func (e *CodedError) Unwrap() error              { return e.Cause }
func (e *CodedError) WithData(d any) *CodedError { e.Data = d; return e }
func New(c Code, httpStatus int, msg string) *CodedError {
	return &CodedError{Code: c, HTTPCode: httpStatus, Message: msg}
}
func As(err error) (*CodedError, bool) {
	var ce *CodedError
	return ce, errors.As(err, &ce)
}
func FromBizError(err error) *CodedError {
	if ce, ok := As(err); ok {
		return ce
	}
	if be, ok := ekiterrors.AsBizError(err); ok {
		st := be.HTTPCode
		if st == 0 {
			st = be.BizCode
		}
		return &CodedError{Code: codeByHTTP(st), HTTPCode: st, Message: be.Message, Cause: err}
	}
	return nil
}
```
在 `biz/handler/bianque/common.go` 新增 `codedErrorResp(c *app.RequestContext, httpStatus int, code errcode.Code, msg string, data any)` 写出 `{code: httpStatus, error_code: code, data: data, message: msg, trace_id: hmw.FromRequestContext(c)}` 并 `c.Abort()`；新增 `failCoded(ctx, c, err)` 依次匹配 `errcode.As` → `errcode.FromBizError` → 500 `INTERNAL_ERROR`（落日志）。
- [ ] **Step 4: 跑绿 + Commit**：`CGO_ENABLED=0 go test ./internal/errcode/... ./biz/handler/bianque/... -count=1 && make architecture-check`，commit `feat(errcode): 批A2——新增 errcode 枚举单源与 error_code 信封桥`。

### Task A3: 高频与点名错误站点按码重发
**Files:** Modify `biz/handler/bianque/common.go` (`bindReq`), `bianque_api.go`, `overview_extra.go`, `anonlimit.go`, `cmd/bianque/run_http.go`
**Interfaces:** Produces 全高频 400/403/404/409/429/503 带 `error_code`；`CancelSession` 跨副本受理带 `error_code: "CANCEL_ACCEPTED"`；Consumes `errcode.*`, `codedErrorResp`, `failCoded`。

- [ ] **Step 1: 写失败测试**：在 `biz/handler/bianque/error_code_contract_test.go` 覆盖 `bindReq` 400→`REQ_INVALID`、`GetSessionEvents` 429→`STREAM_QUOTA_EXCEEDED`、`Decide` 409→`APPROVAL_ALREADY_DECIDED`、审批 403→`APPROVAL_FORBIDDEN`、会话 404→`SESSION_NOT_FOUND`。
- [ ] **Step 2: 跑红**：`CGO_ENABLED=0 go test ./biz/handler/bianque -run TestErrorCodeSites`
- [ ] **Step 3: 逐站点重发**：`common.go:231` `bindReq` → `REQ_INVALID`；`bianque_api.go:323` & `overview_extra.go:177` → `STREAM_QUOTA_EXCEEDED`；`anonlimit.go:56` → `RATE_LIMITED`；`bianque_api.go:373` 等 503 → `DEPENDENCY_UNAVAILABLE`；`:472,489,493,500` → `APPROVAL_FORBIDDEN`；`:515` → `APPROVAL_ALREADY_DECIDED`；`:584-591` `CancelSession` `accepted=true` 写 `{code:0, error_code:"CANCEL_ACCEPTED", data:CancelSessionView{...,Accepted:true}, message:"accepted", trace_id:...}`；`run_http.go:104` → `FORBIDDEN`；`bianque_api.go` 其余 `mw.Fail` 切 `failCoded`（会话 404 映射 `SESSION_NOT_FOUND`）。
- [ ] **Step 4: 跑绿 + Commit**：`CGO_ENABLED=0 go test ./biz/handler/bianque/... -count=1`，commit `feat(api): 批A3——高频与点名站点按 errcode 重发`。

### Task A4: 前端 `ApiError.errorCode` 分派
**Files:** Modify `bianque-frontend/src/types/api/envelope.ts`, `src/api/client.ts`, `src/App.tsx` (`stopSession`), `src/api/client.test.ts`
**Interfaces:** Produces `Envelope<T>.error_code?`, `ApiError.errorCode?`, `ApiError.data?`, `isErrorCode(e, code)`；Consumes 后端错误信封。（边界：仅动 `client.ts` 与 `envelope.ts`，不碰 `sessions.ts`。）

- [ ] **Step 1: 写失败测试**：在 `client.test.ts` 断言 `ApiError` 解析 `error_code` 与 `data`、`errMsgUser` 按码映射、`isErrorCode(e, 'CANCEL_ACCEPTED')` 判定为真。
- [ ] **Step 2: 跑红**：`cd /Users/zhangyi/my_project/bianque/bianque-frontend && pnpm test -- src/api/client.test.ts`
- [ ] **Step 3: 实现**：
```ts
// src/types/api/envelope.ts
export interface Envelope<T> { code: number; error_code?: string; message: string; data: T; trace_id?: string; }
// src/api/client.ts
export class ApiError extends Error {
  status: number;
  errorCode?: string;
  data?: unknown;
  constructor(status: number, message: string, errorCode?: string, data?: unknown) {
    super(message);
    this.status = status;
    this.errorCode = errorCode;
    this.data = data;
  }
}
export function isErrorCode(e: unknown, code: string): e is ApiError {
  return e instanceof ApiError && e.errorCode === code;
}
```
在 `request()` 与 `postForm()` 透传 `body.error_code, body.data`；`App.tsx:192-202` `stopSession` 遇到 `r.accepted` 或 `isErrorCode(e, 'CANCEL_ACCEPTED')` 走 `message.info` 而非错误 toast。
- [ ] **Step 4: 跑绿 + Commit**：`pnpm test -- src/api/client.test.ts && pnpm build`，commit `feat(api): 批A4——ApiError 增加 errorCode/data 并按码分派`。

### Task A5: App 级双出口 `ErrorBoundary` + SSE 404 可见终结态
**Files:** Modify `bianque-frontend/src/components/shared/ErrorBoundary.tsx`, `src/main.tsx`, `src/hooks/useSessionEvents.ts:215`; Create `src/components/shared/ErrorBoundary.test.tsx`
**Interfaces:** Produces `ErrorBoundary`（`scope?: 'app'|'timeline'` + 重试/回总览双出口）；SSE 404 写入 `sessionStore.detailError`；Consumes `useSessionStore`。

- [ ] **Step 1: 写失败测试**：`ErrorBoundary.test.tsx` 断言抛错后出现「重试」「回总览」双按钮，点「重试」清错重渲，点「回总览」清错并将 `window.location.hash` 置 `#/overview`。
- [ ] **Step 2: 跑红**：`pnpm test -- src/components/shared/ErrorBoundary.test.tsx`
- [ ] **Step 3: 实现**：扩展 `ErrorBoundary.tsx` 增 `handleRetry`（`this.setState({ error: null })`）与 `handleOverview`（清错 + `window.location.hash = '#/overview'`）；`src/main.tsx` 用 `<ErrorBoundary scope="app">` 包裹 `<App />`；`useSessionEvents.ts:215` 收到 HTTP 404 时调用 `useSessionStore.setState({ detailError: '会话不存在或已被删除（SESSION_NOT_FOUND）' })`。
- [ ] **Step 4: 跑绿 + Commit**：`pnpm test -- src/components/shared/ErrorBoundary.test.tsx && pnpm build`，commit `feat(ui): 批A5——App 级双出口 ErrorBoundary 与 SSE 404 可见终结态`。

### Task A6: 批 A 契约测试钉死 `error_code` 响应面
**Files:** Modify `biz/handler/bianque/error_code_contract_test.go`
**Interfaces:** Produces `TestErrorCodeEnvelopeContract`（表驱动覆盖全必选码 + 防二次包壳断言）；Consumes `biz/handler/bianque` + `internal/errcode`。

- [ ] **Step 1: 补齐表驱动断言**：覆盖 `SESSION_NOT_FOUND`/`APPROVAL_ALREADY_DECIDED`/`APPROVAL_FORBIDDEN`/`STREAM_QUOTA_EXCEEDED`/`REQ_INVALID`/`CANCEL_ACCEPTED`，校验 `error_code` 非空且响应无嵌套 `data.code`。
- [ ] **Step 2: 全量回归 + Commit**：`CGO_ENABLED=0 go test ./internal/errcode/... ./biz/handler/bianque/... -count=1 && make architecture-check`，commit `test(contract): 批A6——钉死 error_code 响应契约面`。

---

## 批 B：分页契约 + 裸 Query 收编 + activity 路由三保险

### Task B1: `GET /api/v1/sessions` keyset 分页（`(updated_at, id)` → `{items, next_cursor}`）
**Files:** Modify `idl/session.thrift`, `idl/bianque.thrift:131`, `internal/repo/repo_session.go`, `internal/service/session/session_svc.go:579`, `biz/handler/bianque/bianque_api.go:88-118`; Create `internal/repo/repo_session_keyset_test.go`
**Interfaces:** Produces `repo.SessionCursor`, `EncodeSessionCursor`/`DecodeSessionCursor`, `repo.ListSessionSummariesPage`, `ListSessionsView{items, next_cursor}`；Consumes `errcode.ReqInvalid`。

- [ ] **Step 1: 写失败测试**：`repo_session_keyset_test.go` 造 5 条会话（含两条同 `updated_at` 验 `id` 决胜），`limit=2` 连续翻 3 页断言无重无漏、末页 `next_cursor==""`、非法游标返回错误。
- [ ] **Step 2: 跑红**：`CGO_ENABLED=0 go test ./internal/repo -run TestListSessionSummariesPage`
- [ ] **Step 3: 改 IDL + 成对生成 + 实现**
```thrift
// idl/session.thrift
struct ListSessionsReq {
    1: optional string cursor (api.query="cursor") // keyset 游标 base64url(rfc3339nano|id)；空=首页
    2: optional i32 limit     (api.query="limit")  // 缺省 50，上限 200
    3: optional string team   (api.query="team")   // 团队切片（下沉 SQL，见 B2）
}
struct ListSessionsView {
    1: list<SessionSummaryView> items (api.json="items")
    2: string next_cursor             (api.json="next_cursor") // 空串=已尽
}
```
`repo_session.go`：`SessionSummary` 补 `ID uint64`（`json:"-"`，`Select("id", ...)`），查询 `ORDER BY updated_at DESC, id DESC` + `Limit(limit+1)`；双方言游标条件 `Where("(updated_at < ?) OR (updated_at = ? AND id < ?)", cur.UpdatedAt, cur.UpdatedAt, cur.ID)`；超限截断并编码末条 `(UpdatedAt, ID)` 为 `next_cursor`。跑 `make idl-gen && make ts-gen` 后**立即核验补回 `biz/router/bianque/bianque.go` 的 `/overview/activity` 路由行**。
- [ ] **Step 4: 跑绿 + Commit**：`CGO_ENABLED=0 go test ./internal/repo/... ./internal/service/session/... ./biz/handler/bianque/... -count=1`，commit `feat(sessions): 批B1——GET /sessions 升级 (updated_at,id) keyset 分页`。

### Task B2: `team` 过滤下沉 SQL `WHERE`
**Files:** Modify `internal/repo/repo_session.go`, `internal/service/session/session_svc.go`, `biz/handler/bianque/bianque_api.go:99-105`, `internal/service/session/session_isolation_test.go`
**Interfaces:** Produces `SessionListOpts.TeamFilter` SQL 层叠加；删除 handler 内存后滤；Consumes Task B1 `ListSessionSummariesPage`。

- [ ] **Step 1: 写失败测试**：`session_isolation_test.go` 造 A 队 3 条 + B 队 3 条，传 `limit=2, team="team-a"` 断言首页满 2 条且 `next_cursor != ""`、次页 1 条且 `next_cursor == ""`；非本队 `team` 返回空集。
- [ ] **Step 2: 跑红**：`CGO_ENABLED=0 go test ./internal/service/session -run TestListSummariesTeamSQL`
- [ ] **Step 3: 实现**：在 `ListSessionSummariesPage` 先挂 `owner`/`teamSlugs` 隔离条件，当 `opts.TeamFilter != ""` 再加 `q = q.Where("team_id = ?", opts.TeamFilter)`；删除 `bianque_api.go:103-105` 内存过滤分支。
- [ ] **Step 4: 跑绿 + Commit**：`CGO_ENABLED=0 go test ./internal/repo/... ./internal/service/session/... ./biz/handler/bianque/... -count=1`，commit `feat(sessions): 批B2——team 过滤下沉 SQL 与分页同层生效`。

### Task B3: 前端会话列表消费适配（与 B1 同窗部署）
**Files:** Modify `bianque-frontend/src/api/sessions.ts:57`, `src/store/sessionStore.ts:224`, `src/components/layout/SessionList.tsx`, `src/components/admin/TeamDetailDrawer.tsx:37`, `SessionList.test.tsx`, `SessionHeader.test.tsx`, `sessionStore.test.ts`
**Interfaces:** Produces `listSessions(opts?: { team?: string; cursor?: string; limit?: number })`、`sessionStore.sessionsNextCursor`/`loadMoreSessions`；Consumes B1 生成的新 `ListSessionsView`（不触碰 A4 的 `client.ts`）。

- [ ] **Step 1: 更新夹具并写失败测试**：`SessionList.test.tsx`/`sessionStore.test.ts` mock `{ items: [...], next_cursor: 'cur-1' }`，断言「加载更多」按 `cursor` 续拉去重追加，`next_cursor === ''` 时隐藏。
- [ ] **Step 2: 跑红**：`cd /Users/zhangyi/my_project/bianque/bianque-frontend && pnpm test -- src/components/layout/SessionList.test.tsx src/store/sessionStore.test.ts`
- [ ] **Step 3: 实现**：`sessions.ts` 拼装 `cursor/limit/team` 查询串；`sessionStore.ts` 消费 `r.items`/`r.next_cursor` 并加 `loadMoreSessions`；`SessionList.tsx` 挂加载更多按钮；`TeamDetailDrawer.tsx` 改读 `r.items`。
- [ ] **Step 4: 跑绿 + Build + Commit**：`pnpm test && pnpm build`，commit `feat(sessions): 批B3——前端适配 keyset 分页信封 {items, next_cursor}`。

### Task B4: `events` `before`/`after` 互斥校验 + `view`/`days`/`team` 收编
**Files:** Modify `idl/session.thrift:189`, `idl/overview.thrift`, `biz/handler/bianque/bianque_api.go:165,281-321,562,1494`; Create `biz/handler/bianque/query_contract_test.go`
**Interfaces:** Produces `parseSessionEventsQuery`（`before`+`after` 同传 → `400 + PAGINATION_INVALID_COMBINATION`）、`parseReportView`（`""|full|summary`）、`parseOverviewDays`（`7|14|30`）；Consumes `errcode.PaginationInvalidCombination`/`ReqInvalid`。

- [ ] **Step 1: 写失败契约测试**：`query_contract_test.go` 断言 `events?format=json&before=10&after=5` → `400 + PAGINATION_INVALID_COMBINATION`；单传 `before`/`after` 正常 200；`view=bad` 或 `days=99` → `400 + REQ_INVALID`。
- [ ] **Step 2: 跑红**：`CGO_ENABLED=0 go test ./biz/handler/bianque -run TestQueryParamContract`
- [ ] **Step 3: 实现定参器并补 IDL 注释**
```go
type eventsQuery struct { Format string; Limit int; Before, After uint64 }

func parseSessionEventsQuery(c *app.RequestContext, req *session.GetSessionEventsReq) (eventsQuery, *errcode.CodedError) {
	q := eventsQuery{Format: strings.TrimSpace(c.Query("format")), Limit: 500}
	rawBefore, rawAfter := strings.TrimSpace(c.Query("before")), strings.TrimSpace(c.Query("after"))
	hasAfter := rawAfter != "" || (req.After != nil && *req.After > 0)
	if rawBefore != "" && hasAfter {
		return q, errcode.New(errcode.PaginationInvalidCombination, 400, "before 与 after 参数互斥，不可同时传入")
	}
	if rawLimit := strings.TrimSpace(c.Query("limit")); rawLimit != "" {
		v, err := strconv.Atoi(rawLimit)
		if err != nil || v <= 0 || v > 2000 {
			return q, errcode.New(errcode.ReqInvalid, 400, "limit 须为 1~2000 之间的整数")
		}
		q.Limit = v
	}
	if rawBefore != "" {
		v, err := strconv.ParseUint(rawBefore, 10, 64)
		if err != nil || v == 0 {
			return q, errcode.New(errcode.ReqInvalid, 400, "before 须为正整数事件游标")
		}
		q.Before = v
	}
	if req.After != nil && *req.After > 0 {
		q.After = uint64(*req.After)
	}
	return q, nil
}
```
接入 `GetSessionEvents`、`GetSession`/`GetCaseReport`（`parseReportView`）与 `GetOverview`（`parseOverviewDays`）；更新 IDL 注释后成对跑 `make idl-gen && make ts-gen` 并验 activity 路由。
- [ ] **Step 4: 跑绿 + Commit**：`CGO_ENABLED=0 go test ./biz/handler/bianque/... -count=1`，commit `feat(api): 批B4——events before/after 互斥校验与裸 Query 收编`。

### Task B5: `overview/activity` 手写 SSE 路由三保险
**Files:** Modify `biz/router/bianque/bianque.go:119-123`, `biz/handler/bianque/contract_test.go:97-127`, `docs/DONE_CHECKLIST.md`, `Makefile:135`
**Interfaces:** Produces 保护注释标记 + 契约测试双校验（路由存活+注释在场） + `DONE_CHECKLIST` & `Makefile` 闸；Consumes `contract_test.go`。

- [ ] **Step 1: 写失败断言**：`TestHandWrittenRoutesRegistered` 追加检查 `biz/router/bianque/bianque.go` 含 `HANDWRITTEN_ROUTE get /api/v1/overview/activity` 保护标记。
- [ ] **Step 2: 跑红**：`CGO_ENABLED=0 go test ./biz/handler/bianque -run TestHandWrittenRoutesRegistered`
- [ ] **Step 3: 落齐三保险**：① `bianque.go:119` 加标准化注释 `// DO NOT DELETE: HANDWRITTEN_ROUTE get /api/v1/overview/activity`；② `Makefile` `idl-gen` 末尾追加 `CGO_ENABLED=0 go test ./biz/handler/bianque -run TestHandWrittenRoutesRegistered`；③ `docs/DONE_CHECKLIST.md` §2 新增 `2.9 | idl-gen 后核验 activity 路由存活 | CGO_ENABLED=0 go test ./biz/handler/bianque -run TestHandWrittenRoutesRegistered -v | 退出码 0，保护注释与路由均在场`。
- [ ] **Step 4: 跑绿 + Commit**：`CGO_ENABLED=0 go test ./biz/handler/bianque -run "TestContractRoutesRegistered|TestHandWrittenRoutesRegistered" -v`，commit `chore(router): 批B5——activity 手写 SSE 路由三保险收编`。

---

## 批 C：SSE 帧白名单单源 + 审批 delegate + 批736 挂账清偿

### Task C1: `internal/engine/events` 帧白名单单源 + 主 API `frames=report`
**Files:** Create `internal/engine/events/filter.go`, `internal/engine/events/filter_test.go`, `biz/handler/bianque/event_frames_test.go`; Modify `idl/session.thrift`, `biz/handler/bianque/bianque_api.go:281-395`
**Interfaces:** Produces `events.AllowReportFrame(eventType string) bool`, `events.AllowExtAPIFrame(eventType string, reportOnly bool) bool`；主 API `frames=report` 参数（缺省全量不变）；Consumes `eventbus`。

- [ ] **Step 1: 写失败单测**：`filter_test.go` 与 `event_frames_test.go` 断言 `AllowReportFrame` 仅放行 `turn_started`/`report_delta`/`step_finished`/`turn_ended`；主 API `frames=report`（JSON+SSE）过滤掉 `text_delta`/`tool_call`/`tool_result`；缺省全量；非法 `frames=foo` → `400 + REQ_INVALID`。
- [ ] **Step 2: 跑红**：`CGO_ENABLED=0 go test ./internal/engine/events/... ./biz/handler/bianque -run TestEventsFrames`
- [ ] **Step 3: 实现 `internal/engine/events/filter.go` 并接入 `GetSessionEvents`**
```go
package events

import "github.com/yi-nology/goagent-kernel/eventbus"

func AllowReportFrame(eventType string) bool {
	switch eventType {
	case eventbus.EventTurnStarted, eventbus.EventReportDelta, eventbus.EventStepFinished, eventbus.EventTurnEnded:
		return true
	}
	return false
}

func AllowExtAPIFrame(eventType string, reportOnly bool) bool {
	if AllowReportFrame(eventType) {
		return true
	}
	return !reportOnly && eventType == eventbus.EventTextDelta
}
```
在 `GetSessionEvents` JSON 回填与 SSE `emit` 中，当 `frames == "report"` 时按 `events.AllowReportFrame(ev.Type)` 过滤。
- [ ] **Step 4: 跑绿 + Commit**：`CGO_ENABLED=0 go test ./internal/engine/events/... ./biz/handler/bianque/... -count=1`，commit `feat(events): 批C1——报告帧白名单单源与主 API frames=report`。

### Task C2: `extapi/runs.go` 改调同一单源函数（`body=report` 零破坏）
**Files:** Modify `docs/architecture-policy.yaml` (`extapi.requires` 增 `engine`), `internal/extapi/runs.go:304-321`, `internal/extapi/extapi_test.go`
**Interfaces:** Produces `extapi` 与主 API 同源白名单，对外 `?body=report` 零变化；Consumes `events.AllowExtAPIFrame`。

- [ ] **Step 1: 政策先行 + 补充回归用例**：`extapi_test.go` 强化 `TestEventsStreamBodyReport`（批700 判据：报告四帧齐全、零 `text_delta`/`tool_call` 混入，缺省仍放行 `text_delta`）。
- [ ] **Step 2: 改写 `toFrame`**：入口先判 `if !events.AllowExtAPIFrame(ev.Type, bodyMode) { return nil }`，保留 `EventFrame` 字段提取不变。
- [ ] **Step 3: 跑绿 + 架构检查 + Commit**：`CGO_ENABLED=0 go test ./internal/extapi/... -count=1 && make architecture-check`，commit `refactor(extapi): 批C2——body=report 复用 events 单源白名单`。

### Task C3: 审批 `decision=delegate` + `delegate_to`（含校验与审计）
**Files:** Modify `idl/approval.thrift`, `internal/engine/events/kinds.go`, `internal/service/approval/approval_svc.go`, `biz/handler/bianque/bianque_api.go:451-543`, `biz/handler/bianque/views.go:108-127`; Create `internal/service/approval/approval_delegate_test.go`
**Interfaces:** Produces `DecideReq.delegate_to`, `ApprovalView.delegated_to`, `DecideView.delegated_to`, `ApprovalSvc.Delegate(ctx, approvalID, from, to, note)`, `KindApprovalDelegated = "approval_delegated"`；Consumes `auth.PermApprovalDecide`, `AuditSvc.Record`。

- [ ] **Step 1: 写失败测试（零 DDL 方案；若需加列停下评审）**：`approval_delegate_test.go` 覆盖：① 合法委派（L1-L3 pending 单委派给持有 `PermApprovalDecide` 的活跃用户）→ 状态保持 `pending`、事件与审计落账、被委派人后续 `approved` 成功；② 自委派（`to == from`）→ `400 + REQ_INVALID`；③ 目标无 `PermApprovalDecide`/停用/不存在 → `400 + REQ_INVALID`；④ L4 高危单（`RiskLevel >= 4`，对齐 `bianque_api.go:525-539` L4 红线）→ `400 + REQ_INVALID`；⑤ 非 pending 单 → `409 + APPROVAL_ALREADY_DECIDED`。
- [ ] **Step 2: 跑红**：`CGO_ENABLED=0 go test ./internal/service/approval -run TestApprovalDelegate`
- [ ] **Step 3: 改 IDL（成对跑 `idl-gen`/`ts-gen`/`event-gen` + 验 activity 路由）并实现**
```go
func (s *ApprovalSvc) Delegate(ctx context.Context, approvalID, from, to, note string) (*model.Approval, error) {
	to = strings.TrimSpace(to)
	if to == "" {
		return nil, errcode.New(errcode.ReqInvalid, 400, "delegate_to 不能为空")
	}
	if to == from {
		return nil, errcode.New(errcode.ReqInvalid, 400, "不可将审批权委派给自己")
	}
	a, err := repo.GetApproval(ctx, s.db, approvalID)
	if err != nil {
		return nil, err
	}
	if a.Status != model.ApprovalPending {
		return nil, errcode.New(errcode.ApprovalAlreadyDecided, 409, "审批单已非待决策状态，无法委派")
	}
	if a.RiskLevel >= gapproval.RiskL4 {
		return nil, errcode.New(errcode.ReqInvalid, 400, "L4 高危审批单禁止委派，须由合规审批人双确认")
	}
	var target model.User
	if err := s.db.WithContext(ctx).Where("username = ? AND disabled_at IS NULL", to).First(&target).Error; err != nil || !auth.Can(target.Role, auth.PermApprovalDecide) {
		return nil, errcode.New(errcode.ReqInvalid, 400, "委派目标不存在、已停用或无审批决策权限")
	}
	s.emit(a, a.StepID, events.KindApprovalDelegated, "info", map[string]any{"approval_id": a.ApprovalID, "from": from, "delegate_to": to, "note": note})
	s.audit.Record(audit.AuditEntry{Actor: from, Action: "approval.delegate", ResourceType: "approval", ResourceID: a.ApprovalID, Detail: map[string]any{"delegate_to": to, "session_id": a.SessionID, "note": note}})
	return a, nil
}
```
`DelegatedTo(ctx, approvalID)` 从 `bq_event` 取最新一条 `approval_delegated` 的 `delegate_to`（零 DDL）；`bianque_api.go:451` `Decide` 对 `decision=="delegate"` 走本方法，常规 `approved`/`rejected` 权限放行 `delegatedTo == viewer.Identity`（且不等于 `a.CreatedBy`）。
- [ ] **Step 4: 跑绿 + Commit**：`CGO_ENABLED=0 go test ./internal/service/approval/... ./internal/engine/events/... ./biz/handler/bianque/... -count=1`，commit `feat(approval): 批C3——审批 decide 支持 delegate 委派与审计`。

### Task C4: `APPROVAL_FORBIDDEN` 附 `can_delegate` + 候选人名单
**Files:** Modify `internal/service/approval/approval_svc.go`, `biz/handler/bianque/bianque_api.go:492-502`, `biz/handler/bianque/error_code_contract_test.go`
**Interfaces:** Produces `ApprovalSvc.DelegateCandidates(ctx, excludeUsers ...string) ([]string, error)`；`APPROVAL_FORBIDDEN` `data` 附 `{can_delegate: bool, candidates: string[]}`；Consumes `errcode.ApprovalForbidden`, `model.User`。

- [ ] **Step 1: 写失败测试**：分离模式下普通用户批本人 L2 单 → `403 + APPROVAL_FORBIDDEN`、`data.can_delegate==true`、`data.candidates` 仅含持 `PermApprovalDecide` 的其他活跃用户（不含本人与 `viewer`）；同场景 L4 单 → `can_delegate==false, candidates:[]`。
- [ ] **Step 2: 跑红**：`CGO_ENABLED=0 go test ./biz/handler/bianque -run TestApprovalForbiddenDelegatePayload`
- [ ] **Step 3: 实现**：`DelegateCandidates` 查 `model.User` 中 `disabled_at IS NULL` 行，按 `auth.Can(u.Role, auth.PermApprovalDecide)` 过滤并排除 `viewer.Identity` 与 `a.CreatedBy`；`bianque_api.go:495-502` 用 `codedErrorResp(c, 403, errcode.ApprovalForbidden, msg, map[string]any{"can_delegate": canDelegate, "candidates": cands})` 替代原「无人可批」死锁文案。
- [ ] **Step 4: 跑绿 + Commit**：`CGO_ENABLED=0 go test ./internal/service/approval/... ./biz/handler/bianque/... -count=1`，commit `feat(approval): 批C4——APPROVAL_FORBIDDEN 返回 can_delegate 与候选名单`。

### Task C5: 批736 `approved_steps` 挂账清偿（已决回显与语义对齐）
**Files:** Create `bianque-frontend/src/utils/approvedSteps.ts`, `src/utils/approvedSteps.test.ts`; Modify `src/components/timeline/ApprovalCard.tsx`, `src/components/approvals/ApprovalsView.tsx`
**Interfaces:** Produces `parseApprovedSteps(raw?: string): number[]`, `normalizeSubmittedSteps(selected: number[], total: number): number[] | undefined`；Consumes 已有 `ApprovalView.approved_steps`（后端 DTO 与待批提交已核实在位）。

- [ ] **Step 1: 写失败测试**：`approvedSteps.test.ts` 覆盖 `parseApprovedSteps("[1,3]")`→`[1,3]`、空串/坏串→`[]`；`normalizeSubmittedSteps([1,2], 2)`→`undefined`（全选等价全量）、`normalizeSubmittedSteps([1], 3)`→`[1]`。
- [ ] **Step 2: 跑红**：`cd /Users/zhangyi/my_project/bianque/bianque-frontend && pnpm test -- src/utils/approvedSteps.test.ts`
- [ ] **Step 3: 实现**：`ApprovalCard.tsx` 提交与提示改用 `normalizeSubmittedSteps`；`!pending` 态解析 `a.approved_steps` 非空时渲染 `<Tag color="cyan">部分放行：第 {steps.join('、')} 步</Tag>`；`ApprovalsView.tsx` 列表行同步渲染该标签。
- [ ] **Step 4: 跑绿 + Commit**：`pnpm test -- src/utils/approvedSteps.test.ts src/components/approvals/ApprovalsView.test.tsx`，commit `feat(approval): 批C5——清偿批736 approved_steps 已决回显与全选语义对齐`。

### Task C6: 前端 `delegate` 入口与 `ApprovalCard` 联调
**Files:** Modify `bianque-frontend/src/api/approvals.ts`, `src/components/timeline/ApprovalCard.tsx`; Create `src/components/timeline/ApprovalCard.test.tsx`
**Interfaces:** Produces `approvalsApi.decide(..., decision: 'approved'|'rejected'|'delegate', ..., delegateTo?: string)`、委派选择器 UI；Consumes Task A4 `isErrorCode`/`ApiError.data`、Task C3/C4 接口与 `ts-gen` 产物。

- [ ] **Step 1: 写失败测试**：`ApprovalCard.test.tsx` mock `decide` 抛 `ApiError(403, '...', 'APPROVAL_FORBIDDEN', { can_delegate: true, candidates: ['alice', 'bob'] })`：断言展开候选人下拉与「转交审批」按钮，选 `alice` 后以 `decision='delegate', delegate_to='alice'` 调用 API 并回刷卡片；L4 卡无委派入口；已决卡回显 `approved_steps`。
- [ ] **Step 2: 跑红**：`cd /Users/zhangyi/my_project/bianque/bianque-frontend && pnpm test -- src/components/timeline/ApprovalCard.test.tsx`
- [ ] **Step 3: 实现**：`approvals.ts` 扩展 `decision` 联合类型与 `delegate_to` 字段；`ApprovalCard.tsx` 在 `catch` 命中 `isErrorCode(e, 'APPROVAL_FORBIDDEN')` 且 `data.can_delegate` 时渲染内联委派区，提交后回读 `getApproval` 更新卡片并展示 `delegated_to` 徽标。
- [ ] **Step 4: 双仓终验 + Commit**：
  `cd /Users/zhangyi/my_project/bianque/bianque-frontend && pnpm test && pnpm build && pnpm lint`
  `cd /Users/zhangyi/my_project/bianque/bianque-service && CGO_ENABLED=0 go test ./internal/errcode/... ./internal/engine/events/... ./internal/extapi/... ./internal/repo/... ./internal/service/session/... ./internal/service/approval/... ./biz/handler/bianque/... -count=1 && make architecture-check`
  前端提交 `feat(approval): 批C6——ApprovalCard 接入审批委派与部分放行联调`。
