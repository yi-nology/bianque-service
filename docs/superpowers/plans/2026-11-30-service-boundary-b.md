# 批720 高内聚低耦合 B 面：service 收口 engine 窄契约面 — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** service 层非测试代码对 engine 的依赖收口到唯一的窄契约面 `internal/engine/port`——不再 import runner/tools/scheduler 等实现内脏，并落 archcheck 门禁规则钉住。

**Architecture:** 新建叶包 `internal/engine/port`（零 engine 内脏依赖，单一源持有三类跨层契约：会话域 Scheduler 窄接口、会话/定时任务/记忆回声跨层类型），contract/tools 以**类型别名回引**（编译期同一类型，外部零改动），`*scheduler.Scheduler` 隐式满足窄接口（组合根 `run_services.go` 零改动），service 七文件改线后 archcheck 新规则 `service-engine-narrow-face` 判绿。

**Tech Stack:** Go 1.25 / Hertz / GORM；门禁 = `cmd/tool archcheck`（docs/architecture-policy.yaml 规则逐条执行）。

**Spec:** 批719 设计会话（2026-11-29，三方案 A/B/C，用户批「A B 依次做」；A 面=批719 c830c345 已推）。设计要点与实测数据已内嵌于本文件 Global Constraints。

## Global Constraints

- **门面纪律**（仓内 AGENTS.md/architecture-policy 同源）：类型用**别名**不用包装结构体——包装会把「同一类型」变成「两个类型」，跨包类型断言静默失效；门面只做再导出不做逻辑。
- **政策先行**：新依赖方向先改 docs/architecture-policy.yaml 再写代码；例外必须带注释说明原因与拆除条件；新模块登记 {id, roots, requires, owner}。
- **require_rule_examples: true**：每条有执行体的规则必须带 examples，正例（want: hit）每条正则分支各一 + 反例（want: miss）至少一条。
- **判据面**：`forbid_import_regex` 判据对象是 import 路径（AST，不含引号），收边界用 `(/|$)`，不写引号。
- **行为零变化**：别名回引=同类型，任何消费方（含 biz/、tools 面）零改动；唯一语义注释点=记忆回声函数**搬移**（非改写），调用语义逐字不变。
- **测试豁免口径**：规则 `ignore_test: true`——session 八个测试文件经 `scheduler.New/Deps` 构造真引擎属装配面夹具，允许保留；servicetest 不 import engine（已实测）。
- **验证基线**：全量 `make test` 已知红面=批711 基线三红（种类不变即绿）；新增红=本批引入，必须修。
- **提交纪律**：A 面单提交（c830c345）；本批 4 任务各一提交，每提交独立 build+测试绿；政策与台账随最后一提交。

## 实测底账（2026-11-30，计划依据）

| 面 | 数据 |
|---|---|
| session 传递闭包 | 49 个仓内包，其中 engine 面 23（scheduler 根+17 子包、runner、dispatch、events、executors、runtimeface）|
| session 直呼 scheduler 符号 | `New/Deps`（仅测试夹具）、`Scheduler`、`InputAttachment`、`ErrSteered`（测试）、`Logger`、`TrackGeneral/TrackDeterministic` |
| session_svc 非测试调用面 | 5 方法：`Deps()`（读 Chains/Reg/Plug 三字段）、`PublishUserInput`、`Cancel`、`PublishSessionCancelled`、`PublishSessionCancelRequested` |
| Deps 三字段类型 | 全是 agents 类型：`Chains map[string]*agents.ChainDef`、`Reg *agents.Registry`、`Plug *agents.Plugboard`；**agents 包不 import engine**（conf+skills+oagentkit）|
| service 直连 engine 的非测试文件 | 恰 7 个：`session/session_svc.go`→scheduler、`chain/chain_svc.go`→scheduler.Logger、`common/dispatcher.go`→scheduler(Scheduler+Logger)、`automation/automation_svc.go`→scheduler.Logger、`overview/overview_insight.go`→scheduler.Track*、`content/memory_svc.go:475`→`runner.MemoryRecallEcho`、`automation/cron_port.go`→`tools.CronPort/CronCreateSpec/CronCreated` |
| 组合根调用点 | `cmd/bianque/run_services.go:345`（NewSessionSvc）、`:384`（NewDispatcher）——传 `*scheduler.Scheduler`，接口化后零改动 |
| 门禁 | `make architecture-check`；规则语法 id/desc/scope/include/ignore_test/forbid_import_regex/examples；模块 requires 有执行体（批353） |

**预期收益（判据=实测）：** session 闭包 49 → ~27（engine 面 23 → 1）；service 七文件全部只认 `engine/port`。

---

### Task 1: `internal/engine/port` 叶包——跨层契约单一源搬移

**Files:**
- Create: `internal/engine/port/port.go`
- Modify: `internal/engine/scheduler/contract/deps.go`（Logger:24-27、InputAttachment:199-205 改别名）
- Modify: `internal/engine/scheduler/contract/decision.go`（TrackDeterministic/TrackGeneral:62-63 改常量别名）
- Modify: `internal/engine/tools/`（CronPort/CronCreateSpec/CronCreated 定义处改别名）
- Modify: `internal/engine/runner/assemble.go:51-53`（MemoryRecallEcho 搬移）
- Test: 既有包测试全量复用（别名=同类型，测试零改动）

**Interfaces:**
- Produces: `port.Logger`、`port.InputAttachment`、`port.TrackDeterministic/TrackGeneral`、`port.CronPort/CronCreateSpec/CronCreated`、`port.MemoryRecallEcho(text string) bool`、`port.MemoryRecallHeader`（后续任务与既有消费方经 contract/tools 别名零改动复用）
- Consumes: 无（叶包，仅 import agents 与 stdlib）

- [ ] **Step 1: 读取待搬移定义原文**

```bash
cd /Users/zhangyi/my_project/bianque/bianque-service
sed -n '20,30p;195,210p' internal/engine/scheduler/contract/deps.go
sed -n '55,70p' internal/engine/scheduler/contract/decision.go
grep -rn -B 4 "type CronPort\|type CronCreateSpec\|type CronCreated" internal/engine/tools/
grep -rn -B 2 -A 4 "memoryRecallHeader" internal/engine/runner/assemble.go internal/engine/runner/*.go | head -30
grep -rn "func (s \*Scheduler) Cancel(" internal/engine/scheduler/
```

最后一条顺带确认 `Cancel` 返回类型（Task 2 窄接口需要；预期 `bool`）。

- [ ] **Step 2: 创建 port.go（定义**原文照抄**，只改注释标注单一源）**

```go
// Package port 是 engine 对 service 层的**窄契约面**（批720 高内聚低耦合 B 面）。
//
// # 为什么存在
//
// service 层此前直连 runner/tools/scheduler 根包，一次 import 拖进 23 个 engine
// 内脏包（实测闭包 49）。本包收口为唯一窄面：单一源持有三类跨层契约——
//   1. 会话域 Scheduler 窄接口（session_svc 的全部调用面，7 方法）
//   2. 会话/定时任务/记忆回声三类跨层类型与纯函数
// contract/tools 以**类型别名回引**本包（编译期同一类型，既有消费方零改动）；
// *scheduler.Scheduler 隐式满足 Scheduler 窄接口（断言在 scheduler 包内）。
//
// # 纪律（与 scheduler/facade.go 同款）
//
//   - 本包**零 engine 内脏依赖**（requires=[agents]）：再 import 任何 engine
//     子包即窄面失效，archcheck 规则 service-engine-narrow-face 与本注释双向钉。
//   - 新跨层契约先进本包再由 contract/tools 别名回引，禁止反向（contract 单源
//     持有会让 service 闭包重新变胖）。
package port

import "git.enjoye.top/enjoydream/bianque/internal/agents"

// Logger 引擎侧告警出口（批720 自 contract 单一源迁入；contract.Logger=本类型别名）。
type Logger interface {
	Errorf(format string, args ...any)
	Warnf(format string, args ...any)
}

// InputAttachment 用户随输入附带的附件（批720 自 contract 单一源迁入）。
type InputAttachment struct {
	FileID   string `json:"file_id"`
	Filename string `json:"filename"`
	Size     int64  `json:"size"`
	MimeType string `json:"mime_type,omitempty"`
	Kind     string `json:"kind,omitempty"`
}

// 落点轨道（批720 自 contract 单一源迁入；contract 常量别名回引）。
const (
	TrackDeterministic = "deterministic"
	TrackGeneral       = "general"
)

// Scheduler 会话域对调度器的**窄接口**（消费者侧窄口）：session_svc 的全部调用面
// = 4 动作方法 + 3 机制访问器（替代直读 contract.Deps 的 Chains/Reg/Plug 三字段，
// 三字段全是 agents 类型故窄接口不拖 contract）。*scheduler.Scheduler 隐式满足。
type Scheduler interface {
	PublishUserInput(sessionID, caseID, text string, queued, takeover bool, atts []InputAttachment)
	Cancel(sessionID string) bool // 签名以 Step 1 实读为准，不符即照抄实读
	PublishSessionCancelled(sessionID, caseID, reason string)
	PublishSessionCancelRequested(sessionID, caseID, operator string)
	// Chains/Reg/Plug 机制访问器：nil 语义与 contract.Deps 字段逐字一致
	//（Chains nil=无链；Reg nil=未装配；Plug nil=全启用，Enabled 自带 nil 安全）。
	Chains() map[string]*agents.ChainDef
	Reg() *agents.Registry
	Plug() *agents.Plugboard
}

// MemoryRecallHeader 记忆召回段头（批720 自 runner 单一源迁入——runner 注入段头
// 与 content 回声判定共用同一份文本契约）。
const MemoryRecallHeader = "…原 memoryRecallHeader 字面量…" // ← Step 1 实读照抄

// MemoryRecallEcho 报告文本是否含召回段头（防回声判定，记忆蒸馏器消费）。
// 语义逐字继承 runner.MemoryRecallEcho。
func MemoryRecallEcho(text string) bool { return strings.Contains(text, MemoryRecallHeader) }
```

另：CronPort/CronCreateSpec/CronCreated 三个定义**原文照抄**进 port.go（Step 1 实读后追加到本文件尾部，含各自原注释）。

- [ ] **Step 3: contract/tools 别名回引（删除原定义，原位放别名）**

`contract/deps.go` Logger 与 InputAttachment 原位替换（注释保留语义句，标注单一源已迁 port）：

```go
// Logger 引擎侧告警出口（批720 单一源迁 engine/port；别名=编译期同一类型）。
type Logger = port.Logger

// InputAttachment 用户随输入附带的附件（批720 单一源迁 engine/port）。
type InputAttachment = port.InputAttachment
```

`contract/decision.go`：

```go
// 落点轨道（批720 单一源迁 engine/port；常量别名回引）。
const (
	TrackDeterministic = port.TrackDeterministic
	TrackGeneral       = port.TrackGeneral
)
```

`internal/engine/tools/`：三个定义删除、原位放别名 `type CronPort = port.CronPort` 等三条（同款注释）。

`runner/assemble.go:51-53`：删除 MemoryRecallEcho 函数与 memoryRecallHeader 常量；runner 内 `memoryRecallHeader` 的**全部写侧引用**（Step 1 已 grep 计数）改 `port.MemoryRecallHeader`，`MemoryRecallEcho` 的 runner 内调用（若有）改 `port.MemoryRecallEcho`；runner 增加 `port` import。

- [ ] **Step 4: build + 受影响包测试**

```bash
cd /Users/zhangyi/my_project/bianque/bianque-service
go build ./... && go vet ./...
go test ./internal/engine/scheduler/... ./internal/engine/tools/... ./internal/engine/runner/... ./internal/service/content/...
```

预期：全绿（别名=同类型，行为零变化）。

- [ ] **Step 5: Commit**

```bash
git add internal/engine/port internal/engine/scheduler/contract internal/engine/tools internal/engine/runner
git commit -m "refactor(boundary): 批720 B面①——跨层契约单一源迁 engine/port 叶包（contract/tools 别名回引，外部零改动）"
```

---

### Task 2: Scheduler 窄接口落地——访问器 + 编译期断言

**Files:**
- Modify: `internal/engine/scheduler/scheduler.go`（Deps() :151 之后加 3 访问器）
- Modify: `internal/engine/scheduler/facade.go`（文件尾加断言）

**Interfaces:**
- Consumes: `port.Scheduler`（Task 1）
- Produces: `Scheduler.Chains()/Reg()/Plug()` 三个机制访问器；`var _ port.Scheduler = (*Scheduler)(nil)` 编译期钉

- [ ] **Step 1: 加三个机制访问器**（scheduler.go Deps() 定义之后；查 scheduler 包是否已 import agents，无则补）

```go
// Chains/Reg/Plug 会话服务侧机制访问器（批720 B面 service 收口）：替代 service 层
// 直读 Deps() 的三个 agents 类型字段。语义与 Deps() 返回值逐字一致（同一 s.d() 源）。
func (s *Scheduler) Chains() map[string]*agents.ChainDef { return s.d().Chains }
func (s *Scheduler) Reg() *agents.Registry               { return s.d().Reg }
func (s *Scheduler) Plug() *agents.Plugboard             { return s.d().Plug }
```

- [ ] **Step 2: 编译期断言**（facade.go 尾部）

```go
// 窄接口满足断言（批720 B面）：*Scheduler 必须持续满足 service 侧窄口 port.Scheduler；
// engine 方法集演化破坏窄口时在此红，而不是 service 层编译红。
var _ port.Scheduler = (*Scheduler)(nil)
```

（facade.go 补 port import。）

- [ ] **Step 3: build + scheduler 测试**

```bash
go build ./... && go test ./internal/engine/scheduler/...
```

预期：绿（纯增量，无行为变化）。

- [ ] **Step 4: Commit**

```bash
git add internal/engine/scheduler
git commit -m "feat(boundary): 批720 B面②——Scheduler 三机制访问器 + port.Scheduler 编译期满足断言"
```

---

### Task 3: service 七文件改线——只认窄面

**Files:**
- Modify: `internal/service/session/session_svc.go`（:32 字段、:77 构造器签名、:157-165 toInputAtts、:276 段、:319 段、:459/:478 InputAttachment）
- Modify: `internal/service/chain/chain_svc.go`（:38 字段、:236 SetLog）
- Modify: `internal/service/common/dispatcher.go`（:30/:34/:38）
- Modify: `internal/service/automation/automation_svc.go`（:36 字段、:146 SetLog）
- Modify: `internal/service/automation/cron_port.go`（import 与 tools.* 符号 → port.*）
- Modify: `internal/service/overview/overview_insight.go`（:267-269 Track 常量）
- Modify: `internal/service/content/memory_svc.go`（:475 → port.MemoryRecallEcho）
- Test: 各子包既有测试零改动（类型同一）

**Interfaces:**
- Consumes: `port.Scheduler`、`port.Logger`、`port.InputAttachment`、`port.Track*`、`port.MemoryRecallEcho`、`port.CronPort`（Tasks 1-2）
- Produces: service 层 import 面收敛（archcheck 规则可判绿的前置）

- [ ] **Step 1: session_svc.go**——import `scheduler` → `port`；`sched *scheduler.Scheduler` → `sched port.Scheduler`（字段+NewSessionSvc 参数）；`scheduler.InputAttachment` → `port.InputAttachment`（三处）；两个 Deps 直读点改访问器：

:276 段（原文实测）：

```go
	dp := s.sched.Deps()
	if (dp.Chains != nil && dp.Chains[slug] != nil) || agents.ValidCustomChainSlug(slug) {
		…
		if dp.Chains == nil || dp.Chains[slug] == nil {
```

改为（`dp.Chains` → `s.sched.Chains()`，中间匿名分支逐字保留）：

```go
	chains := s.sched.Chains()
	if (chains != nil && chains[slug] != nil) || agents.ValidCustomChainSlug(slug) {
		…
		if chains == nil || chains[slug] == nil {
```

:319 段：

```go
	dp := s.sched.Deps()
	if dp.Chains == nil || dp.Chains[slug] == nil {
		return nil // 非链 slug 不设团队闸
	}
```

改为：

```go
	chains := s.sched.Chains()
	if chains == nil || chains[slug] == nil {
		return nil // 非链 slug 不设团队闸
	}
```

两段中 `dp.Reg`/`dp.Plug` 读写同式换 `s.sched.Reg()`/`s.sched.Plug()`（nil 守卫逐字保留）。

- [ ] **Step 2: 其余五文件**——`scheduler.Logger` → `port.Logger`（chain/common/automation 三处字段+SetLog+NewDispatcher 参数）；`scheduler.TrackGeneral/TrackDeterministic` → `port.Track…`（overview）；`tools.CronPort/CronCreateSpec/CronCreated` → `port.…`（cron_port.go，import 换 port）；memory_svc.go:475 `runner.MemoryRecallEcho(` → `port.MemoryRecallEcho(`（import 换 port）。

- [ ] **Step 3: 验证 + 闭包量尺**

```bash
cd /Users/zhangyi/my_project/bianque/bianque-service
go build ./... && go vet ./...
go test ./internal/service/session/... ./internal/service/chain/... ./internal/service/common/... ./internal/service/automation/... ./internal/service/overview/... ./internal/service/content/...
go list -deps ./internal/service/session | grep -c 'bianque/internal/engine'   # 预期 1（仅 port）
go list -deps ./internal/service/session | grep -c 'bianque/internal'         # 预期 ~27（49−23+1）
grep -rln 'bianque/internal/engine' internal/service --include='*.go' | grep -v _test   # 预期仅 7 文件且全 import port
```

- [ ] **Step 4: Commit**

```bash
git add internal/service
git commit -m "refactor(boundary): 批720 B面③——service 七文件改线，engine 依赖收口窄面 port"
```

---

### Task 4: archcheck 门禁 + 台账收口

**Files:**
- Modify: `docs/architecture-policy.yaml`（模块段新增 port；engine.requires 增 port；rules 段新增规则）
- Modify: `BATCHES.md`（批720 行）

- [ ] **Step 1: 模块段登记**（engine 条目附近插入；`engine.requires` 列表加 `port`）

```yaml
  - id: port
    roots: [internal/engine/port]
    requires: [agents]
    owner: platform
    managed: true
    notes: engine 对 service 层的窄契约面（批720 B面）：会话域 Scheduler 窄接口 + 会话/定时任务/记忆回声跨层契约单一源。零 engine 内脏依赖；新跨层契约先进本包再由 contract/tools 别名回引。archcheck 归属语义执行时用 --report 复核（roots 前缀与 engine 重叠，最长前缀归属为预期）。
```

- [ ] **Step 2: 新规则**（rules 段追加；正例钉满每条正则分支 + `$` 支）

```yaml
  - id: service-engine-narrow-face
    desc: service 层只准经 engine 窄契约面（engine/port）往来；engine 实现内脏八包禁入（批720 B面）。新 engine 子包须显式加入本正则（默认放行面=白名单显式化，勿松）。
    scope: [internal/service]
    include: ["*.go"]
    ignore_test: true
    forbid_import_regex: "git\\.enjoye\\.top/enjoydream/bianque/internal/engine/(dispatch|effectgate|events|executors|runner|runtimeface|scheduler|tools)(/|$)"
    examples:
      - text: "git.enjoye.top/enjoydream/bianque/internal/engine/runner"
        want: hit
      - text: "git.enjoye.top/enjoydream/bianque/internal/engine/scheduler"
        want: hit
      - text: "git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
        want: hit
      - text: "git.enjoye.top/enjoydream/bianque/internal/engine/tools"
        want: hit
      - text: "git.enjoye.top/enjoydream/bianque/internal/engine/dispatch"
        want: hit
      - text: "git.enjoye.top/enjoydream/bianque/internal/engine/effectgate"
        want: hit
      - text: "git.enjoye.top/enjoydream/bianque/internal/engine/events"
        want: hit
      - text: "git.enjoye.top/enjoydream/bianque/internal/engine/executors"
        want: hit
      - text: "git.enjoye.top/enjoydream/bianque/internal/engine/runtimeface"
        want: hit
      - text: "git.enjoye.top/enjoydream/bianque/internal/engine/tools/x" # `$` 支钉样
        want: hit
      - text: "git.enjoye.top/enjoydream/bianque/internal/engine/port" # 窄面放行
        want: miss
      - text: "git.enjoye.top/enjoydream/bianque/internal/engine/port/x"
        want: miss
      - text: "github.com/oekit/pkg/errors"
        want: miss
```

- [ ] **Step 3: 全量验收**

```bash
cd /Users/zhangyi/my_project/bianque/bianque-service
go run ./cmd/tool archcheck            # 新规则判绿 + 无存量违规
go build ./... && go vet ./... && make fmt-check
make test                              # 基线：批711 三红种类不变即绿；新增红必修
```

- [ ] **Step 4: 台账 + Commit + 推送**

BATCHES.md 追加批720 行（格式照抄上一批：实测数据 + 闭包量尺 49→N + 七文件清单 + 门禁规则名）。然后：

```bash
git add docs/architecture-policy.yaml BATCHES.md docs/superpowers/plans/2026-11-30-service-boundary-b.md
git commit -m "governance(boundary): 批720 B面④——archcheck 规则 service-engine-narrow-face + 模块登记 + 台账"
git push
```

- [ ] **Step 5: 记忆落盘**（收口后）

更新 `bianque-cohesion-refactor-design-20261129.md`（B 面状态→已落）+ 新写 `bianque-batch720-service-boundary-b-20261130.md`（实测闭包数/规则名/别名回引手法/ignore_test 豁免口径）+ MEMORY.md 索引行。

## Self-Review 结论

- **覆盖**：设计 B 面「engine 定窄接口面（SessionRunner/Scheduler）+ service 依赖砍到门面」→ port.Scheduler 窄接口 + 七文件收口 + archcheck 钉住，三件全落任务。
- **占位**：3 处「Step 1 实读照抄」（Cancel 签名/memoryRecallHeader 字面量/CronPort 三定义）均为**原文照抄**指令而非 TBD——执行者只读不创作。
- **类型一致**：port.* ↔ contract/tools 别名回引 ↔ facade 再导出三层同类型；访问器返回类型与 contract.Deps 字段逐字一致。
