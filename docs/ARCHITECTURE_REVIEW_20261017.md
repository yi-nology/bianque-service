# 扁鹊架构深度评估（2026-10-17）

> 方法：全部结论基于实测（文件计数、import 图、方法计数、门禁实跑），不凭印象。
> **本轮的核心产出不是结论，而是让结论可被机械复查的门禁**——`cmd/archcheck` 新增
> `max_methods_per_type` 判据并已实跑（见 §五）。

---

## 一、结论摘要

| # | 问题 | 规模 | 性质 | 本轮处置 |
|---|---|---|---|---|
| **P0-1** | `Scheduler` 单类型 **175 个方法** | 手写码唯一 god object | 关注点过载 | **门禁化**（机械可检出） |
| **P0-2** | `runApp` 单函数 **1026 行** | 组合根 | 装配与策略决策混杂 | 设计档（§三）|
| **P1-1** | `internal/model/models.go` 1036 行 / 94 声明 / ~25 域 | 纯数据层 god file | 组织 | 待拆（零内部依赖，风险最低）|
| **P1-2** | `conf.Config` **209 个直接字段** | 配置面 | 变更放大器 | 设计档（§四）|
| **P1-3** | **107 处硬编码 duration**；conf 与 const 双真源 | 阈值治理 | 配置漂移 | 设计档（§四）|
| **P2-1** | **207 处 `_ =` 弃错**；23 处「记日志不返回」语义四分 | 错误面 | 不可判读 | 设计档（§五）|
| **P2-2** | `scheduler ↔ service` 测试期环 | 1 处 import | 架构红线擦边 | 可低成本断开 |

> 门禁实跑结论：**排除生成码后，手写代码里唯一的 god object 是 `Scheduler`（175 方法）**。
> 这个数字现在由 `make architecture-check` 持续监控，不再依赖人工 review 才发现。

---

## 二、P0-1：`Scheduler` 175 个方法

### 事实

`internal/engine/scheduler/scheduler.go:31` 定义 `Scheduler`，包内 `func (s *Scheduler)`
共 **175 个**（非测试）。结构体字段仅 7 行（`scheduler.go:31-40`），即**全部行为挂在
一个指针接收者上，无子类型分解**。

职责混杂最重的 5 个文件（按「同一文件里同时出现 `gorm.DB` / `s.pub` / `model.Session` /
多种 flow 分支」计数）：

| 文件 | 行数 | 方法 | 混杂证据 |
|---|---|---|---|
| `scheduler.go` | 659 | 25 | 依赖热替换(`:62`)、取消句柄(`:118`)、事件发布(`:147`)、治理闸(`:187`)、路由判定(`:565`)、编排+持久化(`:230`) |
| `target.go` | 667 | 14 | 纯词表(`:31,34,45,53`) → DB 读(`:185,199`) → 追问生成(`:210,232`) → 编排(`:362`) → DB 写(`:507,527`) |
| `plan.go` | 546 | 7 | 计划生成(`:28`) + 审批闸(`:323`) + 执行验证(`:382`) + 会话扣减(`:529`) |
| `flows.go` | 496 | 11 | 单 agent 流(`:19`) + 故障链(`:42`) + 巡检 fanout(`:116,153,198,313`) + 健康检查(`:323`) + 包链(`:396`) + 词表裁剪(`:469,485`) |
| `finalize.go` | 333 | 8 | `model.Session` ×34、`s.pub` ×12、`gorm.DB` ×7；五条终态路径并列 |

**反向证据**：`intent_layers.go`(736)、`intent.go`(590) 经计数 `gorm.DB=0 / s.pub=0 /
model.Session=0`，是**纯路由层大文件，不属职责混杂**——不可与上表同等对待。

### 为什么这是最深的问题

方法数不只是「文件大」。175 个方法意味着：

1. **影响面不可估**：改一个方法，无法从签名判断它是否与另外 174 个有隐式耦合
   （共享局部闭包 `mergeReg`/`mergeTable`、共享 `capMu`、共享 `cancels` 注册表）。
2. **测试不可隔离**：63 个测试文件中 43 个是同包测试（68%），直接调非导出符号
   （`autonomy_internal_test.go:70` `s.autoResolveClarify`、`compact_findings_internal_test.go:80`
   `s.roundToolFindings`）。拆分时这些测试无法跟着走。
3. **L2 拆分的直接障碍**：编排机制要下沉 harness，就必须先把 `Scheduler` 拆成
   「机制子结构 + 宿主持有者」两层，否则整个 god object 会一起被拖进内核仓。

### 建议的分解（不改行为的最小切法）

先按**数据依赖**切，不按功能命名切——功能切法会立刻制造跨类型调用网。

```
Scheduler（175 方法，宿主持有者）
├── routing      路由判定面：intent*/route/semantic/classify*     ~35
├── lifecycle    生命周期面：recovery/drain/delta_pacer/pressure  ~20
├── dialogue     对话面：dialogue/observe/compact/usage           ~15
├── governance   治理面：policyGate/PublishOperationAudited       ~5
└── flow         编排面：HandleTask/dispatchFlow/finalize*/plan   ~60
```

每个子结构持 `*Scheduler` 的窄接口（`type routingDeps interface{...}`），而不是反向
引用——这样依赖方向不倒置，policy 的 `engine-no-service` 红线不受影响。

**先决条件**：43 个同包测试需要按子结构重新归属。这一步不改生产代码，只改测试的
`package` 声明与接收者，**可在不改行为的前提下先做**，是整个分解的安全垫。

---

### 分解的第 1 簇（已实施）与一个**反直觉的实测结论**

已抽出 `publisher` 子结构（事件发布面）：实现从 `Scheduler` 下沉到独立类型，
通过窄接口 `pubCore`（`d()` / `logf()` / `dropped()`）取装配，
**子结构不持 `*Scheduler`**——依赖方向单向，不成环。

**实测结论：门禁数字从 175 升到了 176。**

原因很直白：为了保持调用面不变，宿主侧留了 7 个一行薄壳
（`pub` / `pubStepFinished` / `policyGate` / `Publish` / `PublishOperationAudited` /
`dropped` / `EventsDropped`），而 `publisher` 自己的 6 个方法没超过阈值。
**保留门面的分解不降指标。**

要降指标必须把调用点也改到子结构上，实测代价：

| 方法 | 包内调用点 | 降指标 |
|---|---|---|
| `s.pub(...)` | **93**（跨 23 文件）| -1 |
| `s.pubStepFinished(...)` | 25 | -1 |
| `s.policyGate(...)` | 3 | -1 |
| 合计 | **121** | **-3** |

**121 处机械改动换 3 个方法，且代码从 `s.pub(...)` 变成 `s.pb.pub(...)` 更难读
——不划算。** 结论：

> **门禁指标是代理，不是目的。** 小簇分解（<10 方法）的价值在于
> 「关注点可隔离、可迁移、依赖面被文档化」，不在于数字。
> 真正让指标显著下降的只有**大簇**——按实测，`flow` 簇
> （flows 11 + flows_helpers 10 + steps 5 + chain_nodes 9 + chain_nodes_basic 4
> ≈ 39 方法）才是值得动刀规模的单元。小簇逐步拆是浪费。

据此调整后续排序：**先拆 flow 大簇（-39），再拆 lifecycle/recovery（-15）**，
中间的零散小簇（target / pressure / queue 等）暂不动——它们的内聚性不如
大簇清晰，拆了也换不来可迁移性。

### 分解的第 2 簇（已实施）：flow 大簇，**指标真的降了**

`flowEngine` 子结构：**42 个实现方法 / 65 条簇内边**下沉，宿主留 30 个一行薄壳。

| 项 | 实测 |
|---|---|
| Scheduler 方法数 | **176 → 165**（-11）|
| `flowCore` 接口 | **17 个方法**（簇外依赖的实测全集，签名取自抽取前真实定义）|
| 方法体内字段访问 | **零**——只用方法、不碰状态，故可纯接口化 |
| 依赖方向 | `flowEngine → flowCore` 单向，不成环 |

**与 publisher 的关键差异**：小簇（publisher 5 方法）保留门面即不降指标，实测 175→176；
大簇（flow 42 方法）即使保留 30 个薄壳，仍净降 11。**门的收益随簇规模增长——
这是本轮最值得记住的量化结论。**

#### 零值可用：sync.Once 惰性初始化（本仓既有约定）

首轮抽取后 `TestRunFanoutChildRecoversPanic` 空指针挂了。原因不是抽错，而是：

> 本仓约定 `Scheduler` **零值可用**——25 处测试直构 `&Scheduler{}` 绕过 `New()`
> （`policyGate` 的既有注释「tests 直构 &Scheduler{} 时 Deps 未装配」就是这条约定）。

修法：子结构一律 **sync.Once 惰性建**，`New()` 与零值构造两条路径行为一致。
新增子结构时必须走访问器（`s.flow()` / `s.publisher()`），不要在 `New` 里直接赋值。

#### 同一结构里天然分两层（下一批 L2 的现成切口）

`flowEngine` 内部已可见两层：

- **通用环节执行机制**（`runAgentStep` / `openFlowStep` / `fanoutReports` /
  `execChainSteps` / `startChainStep` / `collectSnapshot` / `toolsForServer` …）
  → 继续下沉 harness 的目标；
- **宿主编排图**（`faultChain` / `patrolFlow` / `healthcheckFlow` / `runPackChain`）
  → 留在宿主。

这两层现在**在同一个类型里**，但依赖面已由 `flowCore` 的 17 个方法界定清楚——
继续下沉时只需把机制层那部分方法划出去，编排图那部分不动。

---

## 三、P0-2：`runApp` 1026 行组合根

### 事实

`run.go:484-1509` 单函数 1026 行，含 **53 个内嵌闭包**、**90 条顶层赋值**、
无阶段分隔注释。文件内另有 22 个函数（`setupMCPPool:391`、`setupCredentialPlane:261`、
`setupDomainPacks:289` 等）——**说明作者已经在做函数抽取，只是没抽完**。

### 设计

装配链本身体现了一条真实的依赖顺序（这正是 `docs/ARCHITECTURE.md` 说「顺序本身就是
架构文档」的含义），问题是它写成了 1026 行**过程式代码**而非数据流。

建议引入 `deps` 聚合结构 + 阶段函数，每阶段签名收窄：

```go
type appDeps struct {
    cfg *conf.Config; db *gorm.DB; log logx.Logger
    bus *eventbus.Bus; snap *agents.Snapshot; reg *agents.Registry
    grd *dispatch.Guard; sched *scheduler.Scheduler; ...
}

func phaseStorage(d appDeps) (appDeps, error)
func phaseCredentials(d appDeps) (appDeps, error)
func phaseDomainPacks(d appDeps) (appDeps, error)
func phaseEngine(d appDeps) (appDeps, error)
func phaseServices(d appDeps) (appDeps, error)
func phaseHTTP(d appDeps) error

func runApp(cfg, app, log) error {
    d := appDeps{...}
    for _, phase := range []func(appDeps) (appDeps, error){
        phaseStorage, phaseCredentials, phaseDomainPacks, phaseEngine, phaseServices,
    } {
        if d, err = phase(d); err != nil { return err }
    }
    return phaseHTTP(d)
}
```

**收益**：`runApp` 降到 ~10 行；每个阶段的依赖面变成签名而非 1026 行的隐式闭包；
新增能力有明确插入点；单阶段可独立测试。

**风险与前置**：阶段边界处有 fail-open 语义（如 `mergeReg` 的链顶合并）必须原样保留，
不能「顺手修正」。建议**一批只搬不改**，每搬一个阶段跑一次全量 e2e。

---

## 四、P1：配置面

### 事实

- `internal/conf/config.go:97` `type Config struct` **209 个直接字段**
- 带 yaml/json tag 的字段合计 214（`config.go` 180 + `config_mcp.go` 18 + `config_sections.go` 16）
- `config_env.go:191` 含 **43 处** `os.Getenv/LookupEnv`
- `internal/` 非测试共 **107 处硬编码 duration 字面量**

### 双真源（最该修的一处）

同一类 step 超时存在**两套来源**：

```
run.go:1553   schedulerStepTimeoutOverrides(map[string]conf.Duration)   ← conf 可配
steps.go:36   按 slug 的 const 超时表                                   ← 代码写死
```

`run.go` 已经在做覆盖，注释还写着「覆盖」——说明作者清楚这是过渡态。风险是：
**新增一个 step 时只改 const 表不写 conf，该 step 的超时永远不可调**，而没有任何机制
会发现这一点（编译不报错、测试不失败、门禁不拦）。

### 建议

1. **收敛到单真源**：const 表下沉为 `conf` 的默认值，`run.go` 的 override 逻辑删除。
   配置读取路径唯一 = `conf`。
2. **补配置完备性门禁**：`conf` 已有字段清单，可机械校验「代码中出现的超时/阈值常量
   是否都在 `conf` 里有对应项」——把 107 处字面量逐个登记为 `conf` 字段或显式豁免。
3. **`Config` 按域拆文件**（与 `internal/conf/config_sections.go` 已有做法一致），
   209 字段单结构体让任何配置变更都要读全文件。

---

## 五、P2：可观测性债务与错误面

### 事实

| 模式 | 次数 | 说明 |
|---|---|---|
| `panic(` | 8 | `internal/engine/ptc/ptc.go:153`（库内 panic，与 CLI 的 `os.Exit` 混用）|
| `os.Exit(` | 48 | 绝大多数在 `cmd/`，但 `main.go` 6 处 |
| `_ =` 弃错 | **207** | `internal/service/plugin_svc.go` 22、`tools/sshx/dial.go` 12、`scheduler/finalize.go` 10 |
| 记日志不返回 | 23 | **语义分裂为四类，代码形态无法区分** |

23 处「记日志不返回」实际是四种不同决策：

| 类别 | 例子 | 意图 |
|---|---|---|
| 纯吞错（疑似缺陷）| `internal/service/dispatcher.go:70`（注释自陈「认领失败此前静默 continue：派发停摆完全不可见」）| 应当报错 |
| 设计性 fail-open | `judge.go:499` 合议失败、`intent_layers.go:254` LLM 分类失败落词表 | 应当降级 |
| 设计性 bypass | `semantic.go:76` 向量化失败 | 应当跳过 |
| CLI 退出语义 | `main.go:80,90` `log.Errorf` + `os.Exit(1)` | 应当退出 |

**这四类在代码里长得一模一样**，review 时无法判读，久了必然出现「以为是 fail-open
其实是吞错」的事故。

### 建议

引入显式语义标记，零行为变更：

```go
// 显式化「记日志但不中断」的四种意图——形态区分得开，review 才判得读
s.degrade("向量化不可用，本轮旁路", err)   // fail-open / bypass
s.skipStep("分析器解析失败，回落全量", err) // 局部跳过
s.abort("认领失败，派发停摆", err)          // 必须上报为缺陷
```

`abort` 走 notifier + 指标，`degrade`/`skipStep` 走 warn 事件。可先用 lint 规则
（`err != nil` 块内既无 return 又无上述调用）逐步收敛存量。

---

## 六、门禁：本轮真正的产出

### 新增判据

`docs/architecture-policy.yaml` 的 `thresholds` 增加两条**独立**结构阈值：

```yaml
max_methods_per_type: 60
god_object_scan_roots: [internal, tools]   # 排除 hz 生成码
enforce: false
```

**为什么必须与 `max_file_lines` 分开**：1026 行的装配函数与 1026 行的纯声明文件性质
完全不同，合并成一条阈值会互相掩盖——文件行数高不等于关注点过载，方法数高才是。

**为什么必须排除生成码**：hz 生成的 API client 单个接口就挂 190 个方法；不排除则真
信号（`Scheduler` 175）被噪音淹没，门禁随即失去意义（实测：含生成码时榜首是
`BianqueAPIClient` 190、`SessionView` 99）。

### 实跑验证（两仓均已验证）

| 验证项 | 结果 |
|---|---|
| harness 注入 30 方法探针类型 | ✅ 检出 `probeGod (30 个方法 > 25)` |
| harness `enforce: true` | ✅ 退出码 1（阻断生效）|
| 扇鹊树实跑 | ✅ `Scheduler 175` 为手写码唯一超限类型 |
| 扇鹊 8 条原有规则 | ✅ 全绿（重构未破坏依赖方向红线）|

### 开发中修掉的两个 bug（值得记录）

1. **接收者解析**：`(s *Scheduler)` 曾被截成 `s`，导致 8964 个方法全部聚到假类型名
   「p」上。根因是假设「接收者只有一个 token」。**首轮反向验证用的是单 token 接收者
   探针 `(probeGod)`，恰好绕过了这个形态**——验证用例必须覆盖真实代码里出现的形态。
2. **工具链一致性**：Go 忽略 `_` 前缀文件，archcheck 原先只跳 `.` 前缀，导致两份探针
   叠加成 60 个方法的假阳性。现已与 Go 工具链同口径（`.` 与 `_` 都跳）。

---

## 六之二、能力设计层面的问题（2026-10-18 深挖）

前面几节讲的是「结构债」（文件大、方法多）。这一节是**能力设计本身不合理**。

### 1. `Deps` 把「依赖」与「配置」混装在 52 字段里（未修）

`internal/engine/scheduler/scheduler_types.go` 的 `Deps` 有 **52 个字段**，混着三类：

| 类别 | 举例 | 语义 |
|---|---|---|
| 依赖 | `DB` / `Reg` / `Guard` / `Runner` / `Bus` / `Hub` / `Pool` / `Search` | 进程生命周期内**应稳定** |
| 配置 | `StepTimeout` / `RecoverStall` / `JudgeEnabled` / `MaxAutoContinues` …约 30 个 | 治理页可热更 |
| 三态指针 | `FailoverSameDomain *int` / `FailoverCrossDomain *bool` | 「未设置」与「设为 0/false」须可区分 |

问题不在字段多，而在**它们被同一个 `Swap(nd Deps)` 原子换掉**——依赖也跟着「热换」了。
`run.go:1171` 的实际写法是「读快照 → 改几个依赖字段 → 整体写回」，语义上把
「reload 换专家包」和「用户改超时」当成同一件事。

**建议**：拆 `Deps{deps, cfg}` 两组；依赖面装配期一次写死不换，
配置面走 CAS 热更（见下条已实施部分）。`Swap` 只换依赖面并改名 `SwapDeps` 以免误用。

### 2. 配置热更的**静默丢更新**（已修，正确性由构造保证而非测试背书）

旧写法 `nd := *s.d(); nd.X = v; s.deps.Store(&nd)` 是读-改-写。与 reload 并发时：

1. settings 页 `SetGovernance` 读到快照 S0
2. reload 换 Reg/Runner/Pool → 换入 S1
3. settings 页继续写回 **S0 的副本 + 新开关** → **reload 的依赖被静默回滚**

而 reload 日志照样打「热替换成功」，专家注册表与 Runner 不一致且无任何报错。

**修法**：`setConfig` 统一走 `atomic.Pointer.CompareAndSwap` 重试，4 个 `Set*` 全部改道。

> **必须如实标注的局限**：新增的回归测试**在旧实现下同样全绿**——读-改-写窗口是纳秒级，
> 50×50 并发 × 50 轮也压不出来。所以 CAS 的正确性**由构造保证**（CAS 失败即重试），
> 不由测试背书；删掉 CAS 实现，那几条测试**不会变红**。测试的真实价值退化为
> 守住 `setConfig` 的语义契约（并发写不互相覆盖字段、零值 Scheduler 可用）。
> 这条局限已写进 `config_cas_test.go` 文件头注释，防止后人误读。

---

## 七、`scheduler ↔ service` 测试期环

`internal/engine/scheduler/scheduler_test.go:30` import `internal/service`，构成
engine→service 的反向边（policy `engine-no-service` 靠 `ignore_test: true` 豁免）。

**该测试实际用的是 `service.SessionSvc` / `service.ApprovalSvc` 真实服务**
（`scheduler_test.go:523,541,601,779,915` 等 11 处），测的是
「建会话 → 注入输入 → 审批 → 编排」的**服务级集成行为**。

所以问题不是「多了一个 import」，而是**集成测试放错了包**——它放在 scheduler 包里，
迫使 engine 反向依赖 service。

**建议**：整份 `scheduler_test.go`(1077 行) 迁到 `internal/service` 或独立的
`test/integration` 包。改动面是 `package` 声明与构造顺序，**不改断言**。
迁完之后 policy 可把 `engine-no-service` 的 `ignore_test` 收紧为 false，红线真正生效。

---

## 八、清偿顺序建议

| 批次 | 内容 | 风险 | 前置 |
|---|---|---|---|
| **一** | 门禁上线（本轮已完成）：god object 判据 + 生成码排除 + 反向验证 | 无 | — |
| **二** | `scheduler_test.go` 迁出，断开测试期环，收紧 policy 豁免 | 低 | 能编译验证 |
| **三** | `internal/model/models.go` 按域拆（零内部依赖，最安全）| 低 | 能编译验证 |
| **四** | `Scheduler` 子结构分解（先搬测试，再搬方法）| **高** | 二、三完成 |
| **五** | `runApp` 阶段化（只搬不改）| 中 | 四完成 |
| **六** | step 超时收敛到 conf 单真源 + 完备性门禁 | 中 | — |
| **七** | 错误语义显式化（degrade/skip/abort）+ lint 收敛 | 中 | — |

> 二~七均需 `go build ./...` 可编译的环境。本轮受本机沙箱阻断（模块缓存 + 文件系统
> 策略，见 `agent-harness/docs/SPLIT_PLAN.md` §六），故只做门禁与设计，未动生产代码
> 结构——**盲改 1026 行组合根而不编译验证，是把风险留给下一个人，不是解决问题**。
