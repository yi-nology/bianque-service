# 输入标准化层 实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 按 spec `docs/superpowers/specs/2026-09-14-input-standardization-design.md` 落地口语→标准症状术语归一（词表治本+LLM 同调用槽位补齐）、flowInput 标准化段注入、模糊症状的标准化反问（复用 clarify 全套）。

**Architecture:** term_map 外置词表（照 hard_rules 先例）进 RoutingTable；归一结果作为 `standard_symptom` 槽位（词表优先、LLM 不可推翻，同 plan 槽语义）；Classify/ClassifyPinned 包装 attachStandard 统一落槽；HandleTask 三处接线（pending 前缀分支/反问触发/flowInput 注入）。原始输入永不改写。

**Tech Stack:** Go + gopkg.in/yaml.v3 + agentkit/router.KeywordHit + React/TS 前端 + bash e2e（sqlite3 断言）。

## Global Constraints

- **全程不做 git commit**：工作树有批次十七+政策门两股未提交改动，与本特性在 scheduler.go/packs.go/eventbus.go 同文件交叠；收尾汇报改动文件清单，由用户统一提交。（docs/ 新文件仍可按路径单独提交。）
- go:embed seed（`internal/agents/seed/`）与 `experts/` 双份必须逐字节同步；`experts/` 不入库，seed 入库。新建文件必须显式 git add 路径（漏新建文件坑），本批次不提交则收尾清单必须列出。
- 中文写入后 `grep -c $'\uFFFD'` 自检。
- e2e 必须 `BQ_E2E_PORT=8933`（默认 8900 会杀用户实例）；场景编号 **A45-A47**（A40-A44 已被政策门计划预占）。
- 归一不得改变路由目标与现有任何回归语义；mock 模式（intentModel=nil）下归一纯词表面。
- 反问克制：仅 `TargetFault` 或 `WantPlan` 且词条 `vague: true` 且未细分时触发，必带逃生选项。

---

### Task 1: agents 数据面（TermEntry 类型 + 加载 + 校验矩阵）

**Files:**
- Modify: `internal/agents/routing.go`（HardRule 类型区旁加 TermEntry/TermClarify；RoutingTable 加 TermMap 字段 + TermDimensions()；ValidateAndBuild 加校验段）
- Modify: `internal/agents/packs.go`（loadTermMap 照 loadHardRules :302-317 同构；LoadExperts :287 tbl 装配；loadSharedDefs :469 豁免清单加 term_map.yaml）
- Test: `internal/agents/termmap_test.go`（新建）

**Interfaces (Produces):**
```go
package agents
type TermClarify struct {
	Question string   `yaml:"question"`
	Options  []string `yaml:"options"`  // 子维度词（可枚举回答，确定性衔接用）
	Fallback string   `yaml:"fallback"` // 逃生选项：「不清楚，全面查」
}
type TermEntry struct {
	Word      string       `yaml:"word"`      // 口语词，子串匹配（KeywordHit 含否定守门）
	Dimension string       `yaml:"dimension"` // 标准维度键 ^[a-z][a-z0-9_]*$
	Terms     []string     `yaml:"terms"`     // 标准术语（注入段展示用）
	Vague     bool         `yaml:"vague"`     // true=模糊维度，决策点命中时反问
	Clarify   *TermClarify `yaml:"clarify"`   // vague=true 时必填
	Domain    string       `yaml:"domain"`    // 空=全域；否则须为已注册 slug
}
// RoutingTable 新增字段：TermMap []TermEntry `yaml:"-"`（_shared/term_map.yaml 单独装载）
// 新增方法：func (t *RoutingTable) TermDimensions() []string（去重字典序，LLM 槽位合法菜单）
```

- [ ] **Step 1: 写失败测试** `internal/agents/termmap_test.go`：用 `fstest.MapFS` 构造最小专家树（照 packs_test.go 现有夹具模式，含 `_shared/agents.yaml`、一个 layer=primary def、一个可路由专家）：
  - 合法 term_map.yaml → LoadExperts 后 `TermMap` 长度/字段正确、`TermDimensions()` 去重字典序；
  - word 重复 → 报错；dimension 非法（`System-Load`、空）→ 报错；vague=true 缺 clarify/options/fallback → 报错；vague=false 带 clarify → 报错；domain 悬空 slug → 报错；
  - 缺 term_map.yaml → TermMap 为 nil、LoadExperts 成功（可选文件语义）；
  - vague 词条 word 与某专家 route_keywords 相同 → 收集 warning（非致命）。
- [ ] **Step 2: 跑测试确认失败**：`go test ./internal/agents/ -run TestTermMap -v` → 编译失败（类型不存在）。
- [ ] **Step 3: 实现** routing.go 类型/字段/TermDimensions/校验段（追加在硬规则校验块 :346 之后，用 `regexp.MustCompile("^[a-z][a-z0-9_]*$")`，校验失败信息前缀统一「路由表校验失败: term_map …」）；packs.go loadTermMap（`_shared/term_map.yaml`，`fs.ErrNotExist`→nil，解析失败 fail-fast）、:287 `tbl := &RoutingTable{… TermMap: termMap}`、:469 豁免清单追加 `|| info.Name() == "term_map.yaml"`（保留既有注释风格）。
- [ ] **Step 4: 跑测试通过** + `go test ./internal/agents/`（防既有夹具回归：缺文件路径必须仍绿）。

### Task 2: seed 词表 + 专家 prompt 辅料句

**Files:**
- Create: `internal/agents/seed/_shared/term_map.yaml`（入库事实源）
- Create: `experts/_shared/term_map.yaml`（运行时副本，逐字节相同）
- Modify: `internal/agents/seed/_shared/prompts/ask-ops.md`、`rootcause-analysis.md` + `experts/_shared/prompts/` 同名两份（辅料句）

- [ ] **Step 1: 写 seed 词表**（内容如下，**specific 条目声明在泛词条目之前**——归一取声明序首命中）：

```yaml
# 口语→标准症状术语映射（输入标准化层，spec 2026-09-14-input-standardization §3）。
# word 为子串匹配词（小写）；dimension 为标准维度键；specific 词条须声明在泛词之前（首命中胜出）。
term_map:
  - word: 磁盘空间不足
    dimension: disk_space
    terms: ["磁盘使用率", "inode 使用率", "大文件定位"]
  - word: 磁盘满
    dimension: disk_space
    terms: ["磁盘使用率", "inode 使用率", "大文件定位"]
  - word: 内存泄漏
    dimension: memory
    terms: ["内存水位", "进程 RSS 排查", "oom_score"]
  - word: 内存不足
    dimension: memory
    terms: ["可用内存", "swap 使用", "top 内存进程"]
  - word: 负载
    dimension: system_load
    terms: ["系统负载 load average", "CPU 利用率", "运行队列长度"]
    vague: true
    clarify:
      question: 负载高具体指哪类资源紧张？
      options: ["CPU", "内存", "磁盘 IO"]
      fallback: 不清楚，全面查
  - word: 卡顿
    dimension: performance
    terms: ["CPU 使用率", "内存水位", "磁盘 IO 等待"]
    vague: true
    clarify:
      question: 卡顿更接近哪类表现？
      options: ["CPU", "内存", "磁盘 IO", "网络"]
      fallback: 不清楚，全面查
  - word: 飙高
    dimension: system_load
    terms: ["CPU 利用率", "高 CPU 进程排查"]
  - word: 丢包
    dimension: network
    terms: ["网卡丢包计数", "重传率", "网络连通性"]
  - word: 网络不通
    dimension: network
    terms: ["连通性探测", "路由与防火墙", "端口监听状态"]
  - word: 服务挂了
    dimension: service
    terms: ["进程存活状态", "服务端口监听", "systemd 状态"]
```

- [ ] **Step 2: 双份同步** `cp internal/agents/seed/_shared/term_map.yaml experts/_shared/term_map.yaml`，`diff` 校验逐字节一致。
- [ ] **Step 3: prompt 辅料句**（ask-ops.md 与 rootcause-analysis.md 尾部各追加一行）：`- 委派指令附有【症状标准化】段时：它是系统词表对用户口语的专业转译，作为分析语境线索使用；与用户原始表述冲突时以原话为准。`（两份目录同步）
- [ ] **Step 4: 验证** `go test ./internal/agents/ -run TestSeed`（seed_test 会经 LoadExperts 校验新文件过校验矩阵）；U+FFFD 自检。

### Task 3: scheduler 归一内核（normalize.go 新文件）

**Files:**
- Create: `internal/engine/scheduler/normalize.go`
- Modify: `internal/engine/scheduler/slots.go`（SlotStandard 常量 + withSlot 助手）
- Test: `internal/engine/scheduler/normalize_test.go`（新建）

**Interfaces (Produces):**
```go
const SlotStandard = "standard_symptom" // 槽位值 "dimension[:refined]"，Evidence=命中词条 word
const (
	termAskPrefix  = "@term:"  // pending_clarify 前缀：标准化反问挂起（值=词条 word）
	termDonePrefix = "@done:"  // pending_clarify 前缀：已反问已消解，本轮抑制同词再问
)
func withSlot(s Slots, name string, v Slot) Slots
func normalizeTerms(tbl *agents.RoutingTable, lower string) (Slot, bool)           // 词表面：声明序首命中
func llmStandardSlot(raw string, dims map[string]bool) (Slot, bool)                // LLM 面：校验+归一
func (r *IntentRouter) stdDims() map[string]bool                                   // 维度全集（表派生）
func termEntryByWord(tbl *agents.RoutingTable, word string) (*agents.TermEntry, bool)
func standardNote(tbl *agents.RoutingTable, slots Slots) string                    // 注入段渲染；无槽位=""
func resolveTermAnswer(e *agents.TermEntry, answer string) (refined string, fallback bool, ok bool)
```

- [ ] **Step 1: 写失败测试** normalize_test.go：
  - normalizeTerms：命中（`服务器负载很高`→system_load/Evidence=负载）；specific 优先（`内存泄漏` 不被 `内存`……注：seed 无裸「内存」条目，用 `磁盘满了` vs `磁盘空间不足` 声明序断言）；否定守门（`负载不高` 无命中）；空表/nil 表无命中；KeywordHit 输入须已 lower（传 lower 值）。
  - llmStandardSlot：`system_load`✓、`system_load:memory`✓、`bogus`✗、空✗、cap 内合法。
  - resolveTermAnswer：序数（`第一个`/`2`/`选项三`）→ 对应 option；选项词包含匹配（`内存`、`磁盘io` 对 option「磁盘 IO」——**双侧去空格后包含**）；fallback 短语 → `fallback=true, ok=true`；换话题（`看看日志`）→ `ok=false`。
  - standardNote：有槽位逐字节断言四行格式（含来源三种文案、refined 行）；无槽位 `""`。
  - termEntryByWord：命中/未命中。
- [ ] **Step 2: 跑测试确认失败**（文件不存在编译失败）。
- [ ] **Step 3: 实现** normalize.go + slots.go 助手。要点：normalizeTerms 遍历 `tbl.TermMap` 声明序、`agents.KeywordHit(lower, strings.ToLower(e.Word))` 首中即返 `Slot{Value: e.Dimension, Source: "rule", Evidence: e.Word}`；resolveTermAnswer 先 `ordinalIndex`（intent.go 已有，1-based 对 options 序），再对 options 做去空格包含匹配，再 `strings.Contains(strip(ans), strip(e.Clarify.Fallback))` 判 fallback；standardNote 渲染：
  ```
  【症状标准化】（系统补充，仅供分析参考，以用户原始表述为准）
  维度: system_load（来源: 词表命中「负载」）
  标准术语: 系统负载 load average、CPU 利用率、运行队列长度
  细分: CPU
  ```
  来源文案三分支：`rule`→`词表命中「word」`、`llm`→`语义推断`、`clarify`→`用户澄清`；terms 取词条回查（llm/clarify 来源 Evidence=word 时同样回查得到）。
- [ ] **Step 4: 跑测试通过**：`go test ./internal/engine/scheduler/ -run TestNormalize -v` 及全包。

### Task 4: intent.go 接线（槽位动态菜单 + attachStandard + LLM 槽校验）

**Files:**
- Modify: `internal/engine/scheduler/intent.go`（routerSlots 函数；Classify/ClassifyPinned 拆 classifyAll+attachStandard；classifyTail LLM 槽合并；NewIntentRouter/SwapPlug 用 routerSlots）
- Modify: `internal/metrics/metrics.go`（bianque_intent_normalized_total + ObserveTermNormalized；ObserveIntentClarify Help 补 term_asked/term_resolved 标签说明）
- Test: `internal/engine/scheduler/normalize_test.go`（追加）+ `internal/engine/scheduler/scheduler_test.go`（现有全部回归必须绿）

**Interfaces (Produces):**
```go
func routerSlots(tbl *agents.RoutingTable) []agentkitrouter.SlotSpec // plan 槽 + （维度集非空时）standard_symptom 槽
func (r *IntentRouter) attachStandard(dec Decision, lower string) Decision  // 词表优先落槽；LLM 槽仅在词表静默时保留
```

- [ ] **Step 1: 写失败测试**（normalize_test.go 追加，经 IntentRouter 全链）：
  - 构造带 term_map 的 RoutingTable + NewIntentRouter(nil, tbl)（确定性模式）：`Classify(ctx, "服务器负载很高")` 返回 Decision.Slots 含 SlotStandard{Value:"system_load", Source:"rule", Evidence:"负载"}；
  - LLM 槽不可推翻：手工塞 llm 槽的场景经 attachStandard 后被 rule 覆盖（直接构造 dec 调 attachStandard 单测）；
  - 词表静默时 LLM 槽保留（attachStandard 直测：dec.Slots 预置 llm 槽 → 原样保留）。
- [ ] **Step 2: 跑测试确认失败**。
- [ ] **Step 3: 实现**：
  - intent.go 顶部 `routerSlotSpecs` 后加 `routerSlots(tbl)`（维度集空时不加 standard 槽——零词表=零行为变化）；`NewIntentRouter` :168 与 `SwapPlug` :128 两处 `Slots: routerSlotSpecs` 改 `Slots: routerSlots(tbl)`（SwapPlug 处用 `r.table`）。
  - Classify/ClassifyPinned 体抽成 `classifyAll(ctx, input, lower, pinned string, history ...string) Decision`（合并两函数体：hard → pinned!=nil 时 P0→pinnedLayer，否则 disambig→P0 → tail；保持各自层序逐分支等价）；两个公开方法各变为一行委托 + `return r.attachStandard(dec, lower)`。
  - classifyTail LLM 胜出分支（:463 plan 槽合并块后）追加：`if raw, has := dec.Slots[SlotStandard]; has { if s, ok2 := llmStandardSlot(raw, r.stdDims()); ok2 { if _, filled := llmSlots[SlotStandard]; !filled { llmSlots = withSlot(llmSlots, SlotStandard, s) } } }`（仲裁翻案分支 kwSlots 不带 LLM 槽——与 plan 槽同语义）。
  - attachStandard：rule 命中→`withSlot` 覆盖 + `metrics.ObserveTermNormalized("rule")`；否则 dec.Slots 已有 llm 槽→`ObserveTermNormalized("llm")`。
  - metrics.go：`termNormalized` CounterVec（`bianque_intent_normalized_total`，labels `source`，Help 注明 rule=词表/llm=语义面）；`ObserveTermNormalized(source string)`；`intentClarify` Help 文案补 `term_asked|term_resolved`。
- [ ] **Step 4: 回归**：`go test ./internal/engine/scheduler/ ./internal/metrics/`（现有 scheduler_test 全绿——重点看无 term_map 夹具的测试不产出 SlotStandard）。

### Task 5: HandleTask 会话接线（反问挂起/消解 + 触发 + flowInput 注入 + 指标补线）

**Files:**
- Modify: `internal/engine/scheduler/scheduler.go`（:256-283 clarify 挂起分支重构为前缀 switch；:287 前插 maybeTermClarify；:326 后插 flowInput 注入；clarify 分支补 ObserveIntentClarify 接线）
- Test: `internal/engine/scheduler/scheduler_test.go`（追加场景）

**改动规格（全部单点、可逐字节 review）：**
1. :256 起重构：
```go
var dec Decision
pending := strings.TrimSpace(sess.PendingClarify)
suppress := ""
switch {
case strings.HasPrefix(pending, termAskPrefix):
	word := strings.TrimPrefix(pending, termAskPrefix)
	dec = s.classifyFor(ctx, sess, input, history)
	if e, ok := termEntryByWord(s.d().Reg.Routing(), word); ok {
		if refined, _, matched := resolveTermAnswer(e, input); matched {
			annotateRefinedSlot(&dec, e, refined) // normalize.go：回答未自带槽位时补 clarify 槽
			pending = termDonePrefix + word
			metrics.ObserveIntentClarify("term_resolved")
		} else {
			pending = "" // 换话题：清挂起走正常分类（dec 已算）
		}
	} else {
		pending = "" // 词表已变更：放弃衔接
	}
case strings.HasPrefix(pending, termDonePrefix):
	suppress = strings.TrimPrefix(pending, termDonePrefix)
	dec = s.classifyFor(ctx, sess, input, history)
	pending = ""
default:
	// ——原 :257-283 逻辑原样搬入（pending!="" 走 ResolveClarify + 命中时 ObserveIntentClarify("resolved")，否则 classifyFor；pending=="" 直接 classifyFor）——
}
if err := repo.SetSessionPendingClarify(ctx, db, sess.SessionID, pending); err != nil { …原告警文案… }
```
   注意：原实现只在 pending!="" 分支里清挂起；重构后统一写 `pending` 终值（"" 或 @done:/@term: 前缀值），语义对既有路径等价（disambig 分支 pending 终值=""）。
2. updatePinned（:287）之前插入：
```go
s.maybeTermClarify(ctx, db, sess, &dec, suppress)
```
   maybeTermClarify（normalize.go，方法收 *Decision）：条件 = suppress=="" && 槽位存在且 Source=="rule" && 无 refined && 词条 Vague && Clarify!=nil && (dec.Target==TargetFault || dec.WantPlan)；命中则改写 dec（Action=clarify、Question=模板、Clarify=termAskPrefix+word、Options=选项+fallback、Target=TargetSelf、Priority=P5、Reason 带原目标），`ObserveIntentClarify("term_asked")`。
3. intent_routed 发布（:326）之后、`var final`（:328）之前插入：
```go
if dec.Action != "clarify" {
	if rt := s.d().Reg; rt != nil {
		if note := standardNote(rt.Routing(), dec.Slots); note != "" {
			flowInput += "\n\n" + note
		}
	}
}
```
4. 既有 disambig clarify case（:330）内 `repo.SetSessionPendingClarify(dec.Clarify)` 逻辑不动（会覆写第 1 点写入的 ""——正确）；该 case 成功路径补 `metrics.ObserveIntentClarify("asked")`，ResolveClarify 命中路径补 `("resolved")`（指标孤儿接线）。

- [ ] **Step 1: 写失败测试**（scheduler_test.go 追加，照现有 TestMultiTurn* 夹具构 Scheduler{DB,Reg(term_map 种子),Intent(nil model),Plug} 直跑 HandleTask）：
  - 反问触发：「服务器负载很高，帮我执行修复」→ 返回后 session pending_clarify=`@term:负载`，intent_routed payload 含 question/options（含 fallback 项）、slots.standard_symptom.value=system_load；
  - 序数消解：上一步会话清 pending_input 后以 input=`第一个` 再跑 HandleTask → pending_clarify=`@done:负载`，intent_routed slots.standard_symptom.value=`system_load:CPU`（annotateRefined 补槽——「第一个」自身无归一槽位）；
  - 抑制：再下一轮 pending=@done 前缀被消费清空、同词不再反问；
  - 逃生选项：新会话同输入 → 回答「不清楚，全面查」→ 槽位 value=system_load（无冒号）、pending=`@done:负载`；
  - 不触发负例：`磁盘满了帮我执行修复`（非 vague）直接进链；`服务器负载很高`（无 plan/fault）不反问；
  - flowInput 注入：诊断步骤的事件/报告不可见则退而断言 stub 专家收到的指令（现有夹具 StubReport 机制可从 step 指令断言——若夹具不支持则断言 standardNote 单元级即可，Test 里注明）。
- [ ] **Step 2: 跑测试确认失败 → 实现 → 通过**。
- [ ] **Step 3: 全包回归** `go test ./internal/engine/... ./internal/agents/ ./internal/metrics/`。

### Task 6: 前端意图卡标签

**Files:**
- Modify: `web/src/components/timeline/IntentRouteCard.tsx`（:33 槽位中文名映射表加 `"standard_symptom": "症状标准化"`）
- Modify: `web/src/utils/timeline.ts` 仅在类型层需要时（确认 options/clarify 渲染对 term 反问零改动成立——选项 Label 直出，无需改）

- [ ] **Step 1**: 读文件确认映射表结构后加一行；`pnpm --dir web test`（vitest）+ `pnpm --dir web build` 过。
- [ ] **Step 2**: U+FFFD 自检。

### Task 7: e2e A45-A47 + 全量收尾

**Files:**
- Modify: `scripts/e2e-acceptance.sh`（A39 轮询段之前插入三场景，照既有场景函数/断言风格）

- [ ] **Step 1: 写三场景**（全部 mock 模式可跑，不依赖 LLM）：
  - **A45 标准化留痕**：建会话 input=`服务器磁盘满了，看看什么情况` → wait succeeded → sqlite 断言 intent_routed payload 含 `"standard_symptom"` 与 `"disk_space"`；
  - **A46 标准化反问+序数消解**：建会话 input=`服务器负载很高，帮我执行修复` → 会话 succeeded 且 bq_session.pending_clarify=`@term:负载` → 断言 intent_routed 有 options；InjectInput `第一个` → succeeded → 断言新 intent_routed slots 含 `system_load:CPU`、pending_clarify=`@done:负载`；
  - **A47 逃生选项**：新会话同 A46 输入 → 回答「不清楚，全面查」→ succeeded → 断言 slots 值 `system_load`（无细分）且 pending_clarify=`@done:负载`。
- [ ] **Step 2: 跑 e2e**：确认 8900 属主后 `BQ_E2E_PORT=8933 bash scripts/e2e-acceptance.sh`，全绿（含既有 A1-A44 回归）。
- [ ] **Step 3: 收尾**：`go build ./... && go vet ./...`；U+FFFD 全量自检改动文件；输出改动文件清单（含新建未入库文件），不执行 git commit。

## Self-Review 记录

- 规格覆盖：spec §3 数据面→T1/T2；§4 归一→T3/T4；§5 注入+反问→T5；§6 前端→T6；§7 测试→各任务+T7；§8 核实项 1（pending_clarify 序列化）在 T5 重构中实测确认（纯文本列，前缀标记兼容）；核实项 2（flowInput 咽喉）已由 flows.go 亲读确认（faultChain/patrolFlow 的 input 形参即 flowInput）。
- 占位符：无 TBD；T5 Step1 最后一条给了夹具不支持的降级断言路径。
- 类型一致性：SlotStandard/termAskPrefix/termDonePrefix/withSlot/normalizeTerms/llmStandardSlot/termEntryByWord/standardNote/resolveTermAnswer/annotateRefinedSlot/maybeTermClarify 在 T3 定义、T4/T5 消费，签名已互相对齐。
- 有意偏离 spec 的一处（已注明）：归一「首命中」按声明序而非文本位置序（KeywordHit 不暴露位置，声明序确定性等价且可测）——seed 用 specific-在前的声明约定保证语义。
