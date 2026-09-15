# 工具身份一致性守卫 + OTel 被动观测面 实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 按 spec `docs/superpowers/specs/2026-09-15-tool-identity-otel-guard-design.md` 落地 P0–P4：CallID 透传修配对换位、use_skill 结果自证、IdentityGuard 热路径守卫（说 A 得 B 即中断）、OTel span 被动面、违规告警（事件+时间线+IM webhook）。

**Architecture:** agentkit（agentrun/skill）先改并测 → bianque 消费（toolPairer 升级/守卫装饰器/调度器接线）→ OTel 观测与 watchdog/notify 旁路面 → 前端卡片 → 全量回归。拍板默认值：checksum 不一致→abort_step、name 不一致→fail_call、OTel 默认关、M3 不做。

**Tech Stack:** Go 1.2x、eino v0.9.x、OpenTelemetry（otlptracegrpc，go.mod 已有 indirect v1.46）、sqlite/GORM、React+vitest。

**Spec:** docs/superpowers/specs/2026-09-15-tool-identity-otel-guard-design.md

## Global Constraints

- agentkit 消费方式：go.mod 版本代理（无 replace）——本批给 agentkit 打 v0.9.8，bianque 同步升 require；开发期临时 replace `../lacus/agentkit`，收尾按推送结果决定撤留。
- 事件线缆只增不改：tool_call/tool_result 既有 payload 字段一个不动；新事件 `tool_identity_violation`(error)、`tool_pairing_leak`(warn)。
- 装饰链顺序铁律：IdentityGate 最内层（先于 timeout/audit/budget/redact）。
- checksum 口径：Library.Resolve 为 sha256[:16] hex（spec 写 8 是笔误，以实现为准）。
- e2e 用 `BQ_E2E_PORT=8933` 隔离跑，绝不波及 8900 用户实例；e2e 脚本会清自己的 data-e2e-*，不裸跑生产库。
- 工作树有大量用户未提交改动：只按路径 add 自己的文件，不 commit（用户自行提交），agentkit 仓除外（独立仓，正常提交打标）。

---

### Task 1: agentkit — agentrun.Event 透传原生 CallID

**Files:**
- Modify: `lacus/agentkit/agentrun/agentrun.go`（Event 结构体 + 两处发射点）
- Test: `lacus/agentkit/agentrun/agentrun_test.go`

**Interfaces:**
- Produces: `Event.CallID string`（tool_call 事件=assistant 声明的 `tc.ID`；tool_result 事件=tool 消息的 `mv.Message.ToolCallID`）

- [x] Step 1 写失败测试：现有 fake model 桩构造带 `ToolCalls: []schema.ToolCall{{ID: "call_1", Function: schema.FunctionCall{Name: "t", Arguments: "{}"}}}` 的回复 + 对应 tool 角色消息（`ToolCallID: "call_1"`），断言收到的事件对 `CallID=="call_1"`
- [x] Step 2 跑测试确认失败（`go test ./agentrun/ -run CallID`，字段不存在编译失败）
- [x] Step 3 实现：Event 加 `CallID string` 字段；`EventToolCall` 发射点（agentrun.go:213）补 `CallID: tc.ID`；`EventToolResult` 发射点（agentrun.go:192）补 `CallID: mv.Message.ToolCallID`
- [x] Step 4 `go test ./agentrun/` 全绿
- [x] Step 5 agentkit 仓 commit

### Task 2: agentkit — use_skill 结果自证（echo name/requested/version/checksum）

**Files:**
- Modify: `lacus/agentkit/skill/decision.go`（useSkillOut 四字段 + 闭包回显 + s.Name 一致性断言）
- Modify: `lacus/agentkit/skill/library.go`（Resolve 补 `Version: e.Meta.Version`——Library 此前不回版本）
- Test: `lacus/agentkit/skill/decision_test.go`、`library_test.go`

**Interfaces:**
- Produces: `useSkillOut{Name, Requested, Version, Checksum, Content, Description, Error}`；`Skill.Checksum` 口径 sha256[:16]

- [x] Step 1 失败测试：AsSkillTool 加载一个技能，断言出参 `Name==规范名`、`Requested==原始入参（用 Title 调用时可不同）`、`Checksum` 16 位 hex、`Version` 来自 frontmatter；错误路径（不在 allowed）`Error` 非空且 Name 为空
- [x] Step 2 跑失败 → Step 3 实现 → Step 4 全绿（`go test ./skill/`）
- [x] Step 5 commit（与 Task 1 同批或独立均可）

### Task 3: bianque — toolPairer CallID 直配 + 并发安全

**Files:**
- Modify: `internal/engine/scheduler/helpers.go`（toolPairer 重写）
- Test: `internal/engine/scheduler/helpers_test.go`（已有则追加）

**Interfaces:**
- Produces（scheduler/steps.go 与守卫接线依赖）:
```go
type toolPairer struct{ /* seq, open map[shortID]toolCallStart, byNative map[string]string, fifo map[string][]shortID, viol map[digest]verdictRec, mu */ }
func (p *toolPairer) call(native, name, argsDigest string) string // 返回环节内短 ID t1..
func (p *toolPairer) result(native, name string) (shortID string, start time.Time, ok bool)
func (p *toolPairer) annotateViolation(argsDigest, kind string) (shortID string, ok bool)
func (p *toolPairer) openCount() int
```
- 语义：native 非空→直配；为空→按名 FIFO 兜底（计数 fallback 次数可观测）；result 未命中→ok=false（不再静默）；annotateViolation 按 digest 查 open 调用（digest=argsDigest(v.Args)，sha256[:16]，helpers.go 新增 `argsDigest(s string) string`）。全程 `sync.Mutex`（OnEvent 在 drain 循环顺序回调，但 OnViolation 来自并行工具 goroutine）。

- [x] Step 1 失败测试：乱序结果 CallID 直配正确 / native 空 FIFO 兜底 / 重复 result ok=false / annotateViolation 命中与未命中
- [x] Step 2-4 红灯→实现→绿灯（`go test ./internal/engine/scheduler/ -run Pairer`）
- [x] Step 5（不 commit，bianque 侧统一由用户提交）

### Task 4: bianque — runner.IdentityViolation + WithIdentityGate 装饰器

**Files:**
- Create: `internal/engine/runner/identity.go` + `identity_test.go`
- Modify: `internal/engine/runner/runner.go`（RunRequest.OnViolation 字段；toolsFor 循环最内层包裹；use_skill 追加处包裹；Enable 开关）

**Interfaces:**
```go
type IdentityViolation struct{ Tool, Requested, Resolved, Checksum, Kind, Args string } // Kind: name_mismatch|checksum_mismatch
RunRequest.OnViolation func(IdentityViolation)
func WithIdentityGate(t tool.InvokableTool, lib *skills.Library, onViolation func(IdentityViolation)) tool.InvokableTool
```
- 校验逻辑（仅 `Info().Name=="use_skill"`，lib/onViolation nil 或守卫关→透传）：解析 args.name→`lib.CanonicalName` 得 canonical；解析结果 JSON：有 `error`→透传（业务失败非身份问题）；`result.name != canonical`→name_mismatch；`result.checksum` 与 `lib.Body(result.name)` 重算 sha256[:16] 不符→checksum_mismatch；结果无 name 字段（旧契约）→透传（版本兼容窗口）。违规：调 onViolation（先于返回）+ 返回错误 `fmt.Errorf("身份校验失败：请求加载技能 %q，实际返回 %q（checksum %s）——请从可用清单中选择正确技能重试", ...)` 中断本次调用。
- 事件 payload 用 Kind 常量与 scheduler 对齐。

- [x] Step 1 失败测试：临时目录建两技能（Title 别名）+ LoadFromFS；fake InvokableTool 返回 B 内容/错 checksum/正常 三态，断言 mismatch 检出、onViolation 收到正确 Kind、正常路径透传原文、lib=nil 透传
- [x] Step 2-4 红绿灯（`go test ./internal/engine/runner/ -run Identity`）
- [x] Step 5 runner.go 接线：`toolsFor` 里 `wrapped = WithIdentityGate(it, r.skills, req.OnViolation)` 置于 WithTimeoutFor **之前**；Run 里 use_skill 追加处同样包裹；`r.guardEnabled`（WithGuardEnabled 链式 setter，conf 注入）为 false 或 req.OnViolation==nil 时跳过

### Task 5: bianque — conf + eventbus 词表

**Files:**
- Modify: `internal/conf/config.go`（Engine 或顶层加 OTel/IdentityGuard 段 + defaults；三份 etc/config-*.yaml 同步注释示例）
- Modify: `internal/engine/eventbus/eventbus.go`（两新事件常量）

**Interfaces:**
```go
OTel struct { Enable bool `yaml:"enable"`; Endpoint string `yaml:"endpoint"`; SampleRatio float64 `yaml:"sample_ratio"`; Insecure bool `yaml:"insecure"` } // 默认关；ratio 默认 1.0
IdentityGuard struct { Enable bool `yaml:"enable"`; OnNameMismatch string `yaml:"on_name_mismatch"`; OnChecksumMismatch string `yaml:"on_checksum_mismatch"` } // 默认 true/fail_call/abort_step
EventToolIdentityViolation = "tool_identity_violation"
EventToolPairingLeak       = "tool_pairing_leak"
```

- [x] Step 1 conf_test 补默认值断言 → Step 2 红灯 → Step 3 实现 → Step 4 绿灯

### Task 6: bianque — 调度器接线（violation 事件/abort_step/span）

**Files:**
- Modify: `internal/engine/scheduler/steps.go`（runCtx 恒可取消：`context.WithCancelCause`；StepTimeout>0 再叠 WithTimeoutCause 语义或保持 WithTimeout 于其上；OnEvent 用 CallID；OnViolation 闭包）
- Create: `internal/engine/scheduler/observe.go`（stepSpan/toolSpan 跟踪，noop tracer 零开销）
- Modify: `internal/engine/scheduler/scheduler.go`（Deps 加 `Guard conf.IdentityGuard`——字段名 `IdentityGuard`）
- Test: `internal/engine/scheduler/scheduler_identity_test.go`

**Interfaces:**
- OnViolation（mu 保护）：
```go
onViol := func(v runner.IdentityViolation) {
    mu.Lock(); defer mu.Unlock()
    shortID, _ := pairer.annotateViolation(argsDigest(v.Args), v.Kind)
    s.pub(sid, cid, &stepID, eventbus.EventToolIdentityViolation, "error", map[string]any{
        "agent": slug, "tool": v.Tool, "call_id": shortID, "violation": v.Kind,
        "requested": v.Requested, "resolved": v.Resolved, "checksum": v.Checksum})
    if s.d().IdentityGuard.OnChecksumMismatch == "abort_step" && v.Kind == "checksum_mismatch" {
        abortCause() // context.Cause 置 errIdentityViolation
    }
}
```
- 中断收敛：`var errIdentityViolation = errors.New("工具身份校验违规中断")`；runCtx 以 WithCancelCause 创建，abort→cancel( errIdentityViolation)；环节失败话术分支：`context.Cause(runCtx)==errIdentityViolation` → 「身份校验违规，环节强制收敛待人工复核」（复用超时收敛路径的降级占位语义）。
- span：step span 于 runAgentStep 入口（`observe.go: newStepSpan(ctx, slug, sid, cid, stepID, depth)`，`otel.Tracer("bianque")`，attrs bq.agent/bq.session_id/bq.case_id/bq.step_id/bq.depth）；tool span 于声明点（attrs bq.call_id/bq.call.native_id/bq.tool.declared/bq.args.digest/bq.iteration），结果点补 latency_ms/bq.tool.actual/bq.identity.verdict 后 End；违规 annotate 时补 bq.identity.verdict。

- [x] Step 1 失败测试（scripted fake model 发 use_skill 声明+错名结果）：断言 violation 事件落库、abort_step 下环节 needs_review/failed 收敛、fail_call 下环节继续；OTel 关闭时全流程无感
- [x] Step 2-4 红绿灯
- [x] Step 5 存量 scheduler 全测回归

### Task 7: bianque — OTel 初始化（internal/obs）

**Files:**
- Create: `internal/obs/otel.go` + `otel_test.go`
- Modify: `main.go`（conf 加载后 Init，defer shutdown）

**Interfaces:**
```go
func InitOTel(ctx context.Context, c conf.OTel) (func(context.Context) error, error)
// !Enable || Endpoint=="" → noop shutdown（不装 SDK）
// resource{service.name=bianque}；ParentBased(TraceIDRatioBased(ratio))；otlptracegrpc(Endpoint, Insecure)；otel.SetTracerProvider
```
- [x] Step 1 失败测试：关→nil exporter 且 SetTracerProvider 后仍可 Start/End span（noop）；开（Insecure+假 endpoint，不连）→ TracerProvider 非 noop
- [x] Step 2-4 红绿灯 → Step 5 main 接线

### Task 8: bianque — watchdog 配对不变量监视

**Files:**
- Create: `internal/engine/watchdog/watchdog.go` + `watchdog_test.go`
- Modify: `main.go`（装配；Publish 回调与调度器 s.pub 同一落库广播路径）

**Interfaces:**
```go
func New(pub func(sessionID, caseID string, typ, level string, payload map[string]any)) *Watcher
func (w *Watcher) Run(ctx context.Context, bus *eventbus.Bus) // Subscribe 循环
// 状态：map[session+step]map[call_id]struct{}；tool_result 未命中 open→duplicate_result 告警；step_finished 有残留→declared_not_executed 告警（事件 tool_pairing_leak，warn，reason 字段区分）
```
- [x] Step 1 失败测试（合成事件注入内存 bus）：泄漏检出 / 重复结果检出 / 正常配对零告警 / step_finished 后状态清理
- [x] Step 2-4 红绿灯 → Step 5 main 装配（Pub 回调复用 main 里既有 InsertEvent+Broadcast 助手——实现时定位 s.pub 的实际落点复用）

### Task 9: bianque — 违规 IM webhook（internal/notify）

**Files:**
- Create: `internal/notify/notify.go` + `notify_test.go`
- Modify: `main.go`（Notify.URL 非空时挂 bus 订阅）

**Interfaces:**
```go
type Sender struct{ URL, Channel, BaseURL string; HTTP *http.Client }
func (s *Sender) Send(ctx, title, text string) error // wecom|dingtalk→markdown msgtype；feishu→text；raw→{title,text}；URL 空→nil
func RunNotifySubscriber(ctx, bus, sender) // tool_identity_violation → Send（标题含 violation/agent；正文 requested/resolved/checksum + 会话回链 BaseURL/console#session=）
```
- [x] Step 1 失败测试（httptest 收包断言各 channel 格式；URL 空不发）→ Step 2-4 红绿灯 → Step 5 main 装配

### Task 10: 前端 — 违规/泄漏卡片

**Files:**
- Modify: `web/src/utils/timeline.ts`（obsFromEvent 或 notice 分支加两类型）+ `timeline.test.ts`
- Modify: 渲染组件（NoticeNode 或同等——实现时按现有 notice 渲染路径挂）

**Interfaces:** `tool_identity_violation` → 红色卡：「工具身份违规」+ tool/requested→resolved/checksum/violation/action；`tool_pairing_leak` → 橙色警示卡 + reason。

- [x] Step 1 失败测试（timeline.test.ts 加两 case 断言 VM 字段）→ Step 2-4 红绿灯（`cd web && pnpm vitest run src/utils/timeline.test.ts`）→ Step 5 渲染组件接入 + `pnpm build` 过

### Task 11: agentkit 发版 + bianque 消费切换

**Files:**
- Modify: `lacus/agentkit/CHANGELOG.md`（v0.9.8：CallID/use_skill 自证/Library.Resolve Version）
- Modify: `go.mod`/`go.sum`（require agentkit v0.9.8；撤临时 replace）

- [x] Step 1 agentkit 全测 + commit + `git tag v0.9.8 && git push origin v0.9.8`（推送失败则保留临时 replace 并在交付说明中注明）
- [x] Step 2 bianque `go get agentkit@v0.9.8` + `go mod tidy` + 全仓 build

### Task 12: 回归 + 文档同步

- [x] Step 1 `go vet ./... && go test ./...`（bianque 全量）
- [x] Step 2 e2e：`BQ_E2E_PORT=8933 scripts/e2e-acceptance.sh` 全绿；追加 A60 断言段：新事件类型经 `/api/v1/audit?type=tool_` 前缀过滤可见（注入夹具：sqlite 直插一条 tool_identity_violation 事件验证过滤面——e2e 无法自然触发守卫，mock LLM 无 tool_calls，链路正确性由 Task 4/6 的 Go 集成测试覆盖，此为已知边界）
- [x] Step 3 spec 补「实施偏差」节：Library 别名无缓存（InvalidateAliases 砍除）、watchdog INV3 砍除（事件面 result 截断不可重算，守卫源头已覆盖）、iteration 为 span 属性非子 span、session span 简化为全 span 属性、checksum 16 hex
- [x] Step 4 `docs/SYSTEM_INTRO.md` 可观测性节补两事件与守卫语义；agentkit CHANGELOG 完成
- [x] Step 5 交付汇总（不 commit bianque 工作树，用户自行提交）

## Self-Review

- 覆盖核对：spec P0→T1/T3，P1→T2，P2→T4/T6，P3→T7/T8，P4→T6/T9/T10，静态防线（跨 server 工具重名）→**并入 T6 toolsFor 旁**（实现时在 runner toolsFor 加重名检测告警，低成本）✓；e2e E-1..E-7→Go 集成测试覆盖语义（mock 无 tool_calls 的边界已在 T12 声明）✓；待拍板四项→按推荐默认固化 ✓
- 占位扫描：无 TBD/TODO；「实现时定位 s.pub 落点/notice 渲染路径」为执行期定位动作非内容缺失 ✓
- 类型一致性：IdentityViolation.Kind 字符串字面量 name_mismatch/checksum_mismatch 在 T4/T6 一致；pairer 签名 T3 定义 T6 消费一致 ✓
