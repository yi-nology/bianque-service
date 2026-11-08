# 资产条目内核 Implementation Plan（阶段 A 第一批）

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 把扁鹊装载期的「一串 `return fmt.Errorf`」改造成「按条目出结论 + 一张显式处置策略表」，让「一处坏资产该影响多大范围」从散落的代码位置变成一个可读、可测、可逐格修改的表——本批**零行为变更**。

**Architecture:** 在 `internal/agents` 内引入三个内核概念：`EntryKind`（扩展点类型）、`entryScope`（故障域 = 一处失败时的最小可隔离单元）、`failurePolicy`（处置策略）。装载期每个校验点用 `packLoader.stage()` 包裹，失败被收敛成类型化的 `*LoadError`（`Error()` 与包装前逐字一致）。本批策略表**全部为 `policyFatal`**，因此可观测行为逐字节不变；下一批（A-2）只需改表里两格并补上「跳过后的状态回收」，就拿到装载期的逐条容错。

**Tech Stack:** Go 1.x（`CGO_ENABLED=0` 构建）、`io/fs` + `testing/fstest`、`gopkg.in/yaml.v3`。

## Global Constraints

- 所有 go 命令必须带 `CGO_ENABLED=0`（macOS 27 SDK 与 CLT linker 不兼容；AGENTS.md 硬纪律）。
- 本批 **零行为变更**：`LoadExperts` 的成功/失败判定、`error.Error()` 文案、诊断顺序、退出码全部逐字不变。唯一允许的新增输出是 **失败时多打印一行条目标识**（pack-lint 人类可读面）。
- 不改 `docs/architecture-policy.yaml`：新增文件全部落在 `internal/agents`（已有 `roots: [internal/agents]`），**不新建子包**。
- 不新增第三方依赖。
- 不动 `internal/skills`（技能库容错属 A-2；本批只给 `skills.LoadFromFS` 的失败挂上 `EntryKindSkill` + `scopeSkill` 标识）。
- 不动 `internal/service` 的 reload 响应面（本批只在 pack-lint 渲染条目标识；reload 面留到 A-2 有「部分成功」要表达时再动，降低 e2e 断言爆炸半径）。
- 批次号：开工前在 `BATCHES.md` 追加 `五百一十九` 行（状态=进行中），提交前改「已提交」。台账当前末号 = **五百一十八**。
- 提交前必跑 `CGO_ENABLED=0 make verify`（= ci-verify + lint；`pack-lint` 已在 ci-verify 清单里，改装载器必过它）。

---

## 背景：本批在解决什么（证据都在案）

**一个已修好的不对称。** 运行期增量并入**已经**是逐条容错的：`internal/agents/registry.go` 的 `WithExtraDefsLenient`（批 469 ①，实弹：`chain-starter` 停用 → 链顶 allow 边悬空 → 整表 `NewRegistry` 失败 → fail-open 回落基座 → 三条无关链同时 `not_allowed`）已经把故障域从「全体自定义链」收回到「坏的那一条」。它的注释逐字写着这件事。

**但装载期（`LoadExperts` / reload / pack-lint）没有。** 同一个认知没有落到装载侧：那里仍是 `loadPack` → `loadPackChain` → `NewRegistry` → `closureLock` → `ValidateAndBuild` 一路 `return nil, fmt.Errorf(...)`。后果是：

1. **五种不同的失败粒度**散落在 833 行里，没有任何地方能读出「这个错会 kill 多大范围」——包级（整包跳过）、专家级、链级、技能级、全表级（keyword/消歧跨包重复）。批 469 ① 是这条缺陷在生产上的第一次显形。
2. **错误不带条目身份**：`悬空 dispatch_allow 引用: A → B（目标未注册）` 报了「边」，没报「这条边属于哪条链、来自哪个包的哪个文件」。管理员只能拿 slug 反查。
3. **没有任何「按条目就绪」能力**：一个包引入一条坏链，整个 reload 400（旧快照在，尚可）；但**首次启动**或 **pack-lint 在 CI** 就只有一句错误。

批 469 ① 的修复给了结论：**坏条目只该影响自己**。本批把这个结论需要的**类型与表格**先建起来，不改变任何判定。

---

## 范围

| 阶段 | 内容 | 本计划 |
|---|---|---|
| **A-1** | 条目内核 + 校验分派表（零行为变更） | **详细到步骤** |
| A-2 | 打开逐条容错（改两格策略 + `NewRegistry` 拆校验/构建 + 技能库 lenient） | 纲要（A-1 完成后细化） |
| A-3 | 条目依赖就绪（`depends_on`/`provides` 按条目解析） | 纲要 + 触发条件 |
| B | 站点覆盖层（整条目替换，包外，不受 skills-lock 保护） | 纲要 + 触发条件 |
| C | 执行面做厚（`mcp/<server>.yaml` 的 `definition` 段） | 纲要 |
| D | 资产生产与分发 | 纲要 |

---

## 文件结构

**新建**

| 文件 | 职责 |
|---|---|
| `internal/agents/entry.go` | `EntryKind` / `EntryOutcome` / `entryScope` / `LoadError`（纯数据 + 错误类型，无逻辑分支） |
| `internal/agents/entry_policy.go` | `failurePolicy` 常量、`allEntryScopes`、`entryFailurePolicy` 表、`policyFor` |
| `internal/agents/entry_test.go` | `LoadError` 文案传输 + `errors.As`/`errors.Is` 链 |
| `internal/agents/entry_policy_test.go` | 策略表覆盖全部故障域 + A-1 全 fatal 守护 |
| `internal/agents/packs_load_stage_test.go` | `stage` 三态测试 |
| `internal/agents/packs_load_messages_test.go` | **错误文案基线**（characterization test，改前先跑绿） |

**修改**

| 文件 | 改动 |
|---|---|
| `internal/agents/packs_load.go` | 新增 `stage` 方法；给 25 处校验点包上 `stage`（**只加壳，不改文案**） |
| `internal/agents/loadoutcome.go` | 新增 `DiagEntrySkipped` 常量（A-2 起产出） |
| `internal/agents/packs.go` | 若 `LoadExperts` 入口段校验点在此文件，按 Task 4 表加壳 |
| `internal/tooling/packlint/main.go` | 失败时用 `errors.As` 取 `*agents.LoadError` 并多打印一行条目标识 |
| `docs/PACK_GUIDE.md` | 新增一节「条目与故障域」：五种粒度的表格（作者需要知道哪个错会 kill 什么） |
| `BATCHES.md` | 领 519 号 |

**刻意不动**：`internal/service/common/lint.go`（`LintAssets` 签名不变）、`internal/agents/registry.go`（A-2 才拆）、`internal/skills/`（A-2）。

---

## Task 1: 条目结论模型与 LoadError

**Files:**
- Create: `internal/agents/entry.go`
- Test: `internal/agents/entry_test.go`

**Interfaces:**
- Produces: `EntryKind`（Pack/Expert/Chain/Skill/MCPManifest/MCPDecl/Analyzer/Change/Route 九个常量）、`EntryOutcome{Kind,Key,Pack,Path,Message}`、`entryScope`（scopeExpert/scopeChain/scopePack/scopeSkill/scopePlatform）、`LoadError{Scope,Entry,Err}`。

- [ ] **Step 1: 写失败测试**

```go
package agents

import (
	"errors"
	"fmt"
	"testing"
)

// LoadError 的对外文案必须与包装前逐字一致——这是「零行为变更」的判据锚点：
// 任何调用方（reload 400 / pack-lint / e2e 子串断言）看到的文本都不变。
func TestLoadErrorPreservesMessageByteForByte(t *testing.T) {
	inner := fmt.Errorf("包 %s: %w", "os-basics", errors.New("pack.yaml api_version=2 与平台契约 1 不兼容"))
	le := &LoadError{
		Scope: scopePack,
		Entry: EntryOutcome{Kind: EntryKindPack, Key: "os-basics", Pack: "os-basics", Path: "os-basics/pack.yaml"},
		Err:   inner,
	}
	if got, want := le.Error(), inner.Error(); got != want {
		t.Fatalf("文案被改动: got %q want %q", got, want)
	}
	var back *LoadError
	if !errors.As(error(le), &back) {
		t.Fatal("errors.As 取不回 *LoadError")
	}
	if back.Entry.Kind != EntryKindPack || back.Entry.Key != "os-basics" {
		t.Fatalf("条目身份丢失: %+v", back.Entry)
	}
}

// Unwrap 必须透传，判定面才能继续用 errors.Is 判哨兵（AGENTS.md「错误链优先」）。
func TestLoadErrorUnwrapsToInner(t *testing.T) {
	sentinel := errors.New("boom")
	le := &LoadError{Scope: scopeChain, Entry: EntryOutcome{Kind: EntryKindChain, Key: "workflow/x"}, Err: fmt.Errorf("链 x: %w", sentinel)}
	if !errors.Is(le, sentinel) {
		t.Fatal("errors.Is 未穿透 LoadError")
	}
}
```

- [ ] **Step 2: 跑测试确认失败**

```bash
cd /Users/zhangyi/my_project/bianque && CGO_ENABLED=0 go test ./internal/agents/ -run TestLoadError -v
```

预期：`undefined: LoadError`。

- [ ] **Step 3: 写实现**

```go
// 资产条目内核（阶段 A 第一批）：把「扩展点」从各自为政的文件提升为
// 「有身份（EntryKind/Key）、有故障域（entryScope）、有处置策略（failurePolicy）」
// 的第一类条目。
//
// 为什么要有这一层：装载期原本是 loadPack → loadPackChain → NewRegistry →
// closureLock → ValidateAndBuild 一路 return err，五种失败粒度散落在 833 行里，
// 没有任何地方能读出「这个错会 kill 多大范围」。批 469 ① 的实弹（chain-starter
// 停用 → 悬空 allow 边 → 整表构造失败 → 三条无关链同时 not_allowed）证明了
// 「坏条目只该影响自己」，而运行期已由 WithExtraDefsLenient 收口、装载期没有。
//
// 本文件只提供类型，不含判定；判定在 entry_policy.go 的处置表里。
package agents

// EntryKind 资产条目类型（诊断标识；也是 Phase B 站点覆盖层的寻址维度）。
type EntryKind string

const (
	EntryKindPack        EntryKind = "pack"         // 包清单（pack.yaml / 包结构 / 包级映射）
	EntryKindExpert      EntryKind = "expert"       // 专家（<包>/<专家>/agent.yaml）
	EntryKindChain       EntryKind = "chain"        // 诊断链（<包>/chain.yaml）
	EntryKindSkill       EntryKind = "skill"        // 技能（skills/<名>/SKILL.md，跨包全局名字空间）
	EntryKindMCPManifest EntryKind = "mcp_manifest" // 契约清单（_shared/mcp/ 与 <包>/mcp/）
	EntryKindMCPDecl     EntryKind = "mcp_decl"     // 包声明 MCP server（definition 段）
	EntryKindAnalyzer    EntryKind = "analyzer"     // 巡检映射（<包>/analyzers.yaml）
	EntryKindChange      EntryKind = "change"       // 编目变更块（<包>/changes/*.yaml）
	EntryKindRoute       EntryKind = "route"        // 路由/消歧条目（表级资产）
)

// entryScope 故障域：一处失败时「最小可隔离单元」有多大。
//
// 值本身不参与任何逻辑，只作为失败处置策略（entryFailurePolicy）的查表键——
// 把「这个错 kill 多大范围」从代码位置变成一个可读的表项。
type entryScope int

const (
	scopeExpert   entryScope = iota // 单专家（解析/技能引用/prompt 资产/路由词）
	scopeChain                      // 单链（chain.yaml 解析/节点校验/链钉技能）
	scopePack                       // 单包（包清单/包结构/巡检映射/凭证类型定义）
	scopeSkill                      // 单技能（技能库跨包，隔离单元是技能自己）
	scopePlatform                   // 全平台（跨包唯一性/注册表完整性/平台必需链/路由矩阵）
)

// EntryOutcome 一条资产条目的致命结论（warning 级仍走 Diagnostic，不在此重复）。
type EntryOutcome struct {
	Kind    EntryKind `json:"kind"`
	Key     string    `json:"key"`            // slug / 文件相对路径 / server 名
	Pack    string    `json:"pack,omitempty"` // 归属包（"_shared"=平台层）
	Path    string    `json:"path,omitempty"` // fsys 内相对路径（诊断定位用）
	Message string    `json:"message"`
}

// LoadError 致命装载错误 + 出错条目身份。
//
// Error() 与包装前**逐字一致**——这是 A-1「零行为变更」的判据：任何调用方
// （reload 400 / pack-lint / e2e 子串断言）看到的文本都不变。
// 条目身份走 errors.As 取，而**不是**反解文案（AGENTS.md「错误文本判定」纪律：
// 出现新的判定点时先问「生产者能不能给类型」，再问「判定式怎么写」）。
type LoadError struct {
	Scope entryScope   // 故障域（A-2 处置策略的查表键；A-1 恒 fatal 不消费）
	Entry EntryOutcome // 出错条目
	Err   error        // 原始错误（Unwrap 透传，errors.Is 继续可用）
}

// Error 与包装前逐字一致。
func (e *LoadError) Error() string { return e.Err.Error() }

// Unwrap 透传原始错误（错误链优先：判定面能继续 errors.Is/errors.As）。
func (e *LoadError) Unwrap() error { return e.Err }
```

- [ ] **Step 4: 跑测试确认通过**

```bash
cd /Users/zhangyi/my_project/bianque && CGO_ENABLED=0 go test ./internal/agents/ -run TestLoadError -v
```

预期：PASS 2 tests。

- [ ] **Step 5: 提交**

```bash
cd /Users/zhangyi/my_project/bianque && git add internal/agents/entry.go internal/agents/entry_test.go && git commit -m "feat(agents): 资产条目内核类型与 LoadError（阶段 A-1，零行为变更）"
```

---

## Task 2: 处置策略表（A-1 全 fatal）

**Files:**
- Create: `internal/agents/entry_policy.go`
- Modify: `internal/agents/loadoutcome.go`（新增 `DiagEntrySkipped`）
- Test: `internal/agents/entry_policy_test.go`

**Interfaces:**
- Consumes: `entryScope` 五常量（Task 1）。
- Produces: `failurePolicy`、`policyFatal`、`policySkipScope`、`allEntryScopes []entryScope`、`entryFailurePolicy map[entryScope]failurePolicy`、`policyFor(entryScope) failurePolicy`。

- [ ] **Step 1: 写失败测试**

```go
package agents

import "testing"

// 策略表必须覆盖**全部**故障域：漏登记会让「这个错 kill 多大范围」退化成隐式默认，
// 新增 scope 时无人报警（AGENTS.md：「一条被静默放宽的声明等于没有声明」）。
func TestEntryFailurePolicyCoversEveryScope(t *testing.T) {
	for _, s := range allEntryScopes {
		if _, ok := entryFailurePolicy[s]; !ok {
			t.Fatalf("故障域 %d 未登记处置策略（新增 scope 必须显式决定 fatal 还是跳过）", int(s))
		}
	}
	if len(entryFailurePolicy) != len(allEntryScopes) {
		t.Fatalf("策略表 %d 条 vs 故障域 %d 个——多出的必是已废弃 scope，反向也要清",
			len(entryFailurePolicy), len(allEntryScopes))
	}
}

// A-1 的等价判据：所有故障域都是 fatal ⇒ 装载期判定与改动前完全一致。
// A-2 会刻意让这条测试变红（改两格），届时同步改写本测试并说明理由——
// 这是「行为面变更」的显式闸门，不是回归。
func TestEntryFailurePolicyA1IsAllFatal(t *testing.T) {
	for _, s := range allEntryScopes {
		if got := policyFor(s); got != policyFatal {
			t.Fatalf("A-1 要求故障域 %d 为 policyFatal（零行为变更），实际 %d", int(s), int(got))
		}
	}
}
```

- [ ] **Step 2: 跑测试确认失败**

```bash
cd /Users/zhangyi/my_project/bianque && CGO_ENABLED=0 go test ./internal/agents/ -run TestEntryFailurePolicy -v
```

预期：`undefined: allEntryScopes`。

- [ ] **Step 3: 写实现**

```go
// 失败处置策略表（阶段 A 第一批）：把「某类条目出错时该失败还是该跳过」
// 从散落的代码位置收成一张表。
//
// A-1 全 policyFatal ⇒ 判定与改动前逐字一致（entry_policy_test.go 钉住）。
// A-2 只改这张表里两格（scopeExpert / scopeChain → policySkipScope），
// 并在 NewRegistry 侧补上「跳过后的边回收」——故障域从「全表」收回「坏的那一条」。
package agents

// failurePolicy 一类故障域的处置方式。
type failurePolicy int

const (
	policyFatal     failurePolicy = iota // 整体失败（fail-fast；reload 400 / 启动失败）
	policySkipScope                      // 跳过该故障域并降级为 warning（A-2 起启用）
)

// allEntryScopes 全部故障域（策略表覆盖度的判据源；新增 scope 必须加入本清单）。
var allEntryScopes = []entryScope{scopeExpert, scopeChain, scopePack, scopeSkill, scopePlatform}

// entryFailurePolicy 故障域 → 处置策略。
//
// 为什么是表而不是 if：批 469 ① 的教训是「故障域被放大」——而放大发生在
// 每一处 return err 的**位置**上，读代码看不出全局。表把这件事变成一屏可读。
var entryFailurePolicy = map[entryScope]failurePolicy{
	scopeExpert:   policyFatal,
	scopeChain:    policyFatal,
	scopePack:     policyFatal,
	scopeSkill:    policyFatal,
	scopePlatform: policyFatal,
}

// policyFor 查处置策略（未登记=视为 fatal：宁严不松，覆盖度由测试兜）。
func policyFor(s entryScope) failurePolicy {
	if p, ok := entryFailurePolicy[s]; ok {
		return p
	}
	return policyFatal
}
```

同时在 `internal/agents/loadoutcome.go` 的诊断码常量块追加：

```go
	DiagEntrySkipped            = "entry_skipped"              // 条目级失败被跳过（A-2 起产出）
```

- [ ] **Step 4: 跑测试确认通过**

```bash
cd /Users/zhangyi/my_project/bianque && CGO_ENABLED=0 go test ./internal/agents/ -run TestEntryFailurePolicy -v
```

预期：PASS 2 tests。

- [ ] **Step 5: 提交**

```bash
cd /Users/zhangyi/my_project/bianque && git add internal/agents/entry_policy.go internal/agents/entry_policy_test.go internal/agents/loadoutcome.go && git commit -m "feat(agents): 失败处置策略表（A-1 全 fatal，覆盖度测试兜底）"
```

---

## Task 3: stage 原语 + 错误文案基线（characterization test）

**Files:**
- Modify: `internal/agents/packs_load.go`
- Test: `internal/agents/packs_load_stage_test.go`、`internal/agents/packs_load_messages_test.go`

**Interfaces:**
- Consumes: `*LoadError`、`EntryKind`、`entryScope`、`policyFor`、`diagSink.warn`。
- Produces: `func (l *packLoader) stage(sc entryScope, kind EntryKind, key, packName, path string, fn func() error) error`。

- [ ] **Step 1: 先写「现状文案基线」测试并跑绿（**在改任何生产代码之前**）**

这是 characterization test：它记录**当前**行为，加壳后必须仍然绿。基线不是凭空写的——用 `packFS()`（`packs_test.go:27` 的既有最小夹具）注入单点变异，先跑一次把真实文案抄进 `want`。

```go
package agents

import (
	"strings"
	"testing"
)

// 装载期关键错误文案基线（A-1 零行为变更的判据）。
// 每条 = packFS() 的最小单点变异；want 的**子串**取自改动前的真实输出。
// 只断言子串而非全文：文案里带包/文件路径，全文断言会被无关改动打红，
// 而「判定面是否变化」由稳定片段承担即可。
func TestLoadExpertsErrorMessagesBaseline(t *testing.T) {
	cases := []struct {
		name string
		set  map[string]string
		want string
	}{
		{
			name: "pack api_version 不兼容",
			set:  map[string]string{"os-basics/pack.yaml": "api_version: 2\nname: os-basics\n"},
			want: "pack.yaml api_version=2 与平台契约 1 不兼容",
		},
		{
			name: "专家 agent.yaml 缺 kind",
			set:  map[string]string{"os-basics/disk/agent.yaml": "slug: specialists/disk\nname: 磁盘\nlayer: expert\n"},
			want: "kind 非法",
		},
		{
			name: "workflow/ 保留命名空间",
			set:  map[string]string{"os-basics/disk/agent.yaml": "slug: workflow/not-allowed\nname: X\nlayer: flow\nkind: engine\n"},
			want: "触碰 workflow/ 保留命名空间",
		},
		{
			name: "悬空 dispatch_allow",
			set:  map[string]string{"os-basics/tune/agent.yaml": "slug: specialists/tune\nname: 调优\nlayer: expert\nkind: engine\ndispatch_allow: [specialists/ghost]\nroute_priority: P2\nroute_group: system\nroute_keywords: [性能调优]\n"},
			want: "悬空 dispatch_allow 引用: specialists/tune → specialists/ghost",
		},
		{
			name: "技能引用不存在",
			set:  map[string]string{"os-basics/tune/agent.yaml": "slug: specialists/tune\nname: 调优\nlayer: expert\nkind: engine\nskills: [ghost-skill]\nroute_priority: P2\nroute_group: system\nroute_keywords: [性能调优]\n"},
			want: "引用的技能 \"ghost-skill\" 不存在",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fsys := packFS()
			for k, v := range c.set {
				fsys[k] = mf(v)
			}
			_, err := LoadExperts(fsys, 5)
			if err == nil {
				t.Fatalf("期望失败，实际成功")
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Fatalf("文案漂移：\n got: %s\nwant 子串: %s", err.Error(), c.want)
			}
		})
	}
}
```

跑：

```bash
cd /Users/zhangyi/my_project/bianque && CGO_ENABLED=0 go test ./internal/agents/ -run TestLoadExpertsErrorMessagesBaseline -v
```

**预期：全部 PASS（此时还没改生产代码）**。若某个 `want` 与真实输出不符，把真实文案抄进 `want` 并提交这一版基线——它记的是**现状**，不是猜测。

- [ ] **Step 2: 写 stage 的失败测试**

```go
package agents

import (
	"errors"
	"testing"
)

// stage 把任意失败收敛成带条目身份的 LoadError；A-1 语义 = 原样 fatal。
func TestStageWrapsFailureIntoLoadError(t *testing.T) {
	l := newPackLoader()
	inner := errors.New("boom")
	err := l.stage(scopePack, EntryKindPack, "os-basics", "os-basics", "os-basics/pack.yaml", func() error { return inner })
	var le *LoadError
	if !errors.As(err, &le) {
		t.Fatalf("未收敛成 *LoadError: %v", err)
	}
	if le.Error() != "boom" {
		t.Fatalf("文案被改动: %q", le.Error())
	}
	if le.Entry.Kind != EntryKindPack || le.Entry.Key != "os-basics" || le.Entry.Pack != "os-basics" {
		t.Fatalf("条目身份错误: %+v", le.Entry)
	}
	if le.Scope != scopePack {
		t.Fatalf("故障域错误: %d", int(le.Scope))
	}
	if len(l.dgs.items) != 0 {
		t.Fatalf("A-1 全 fatal，不该产出跳过诊断: %+v", l.dgs.items)
	}
}

// 成功路径不产任何诊断（否则警告面会被装载条目数淹没）。
func TestStagePassesNilThrough(t *testing.T) {
	l := newPackLoader()
	if err := l.stage(scopeExpert, EntryKindExpert, "specialists/disk", "os-basics", "os-basics/disk/agent.yaml", func() error { return nil }); err != nil {
		t.Fatalf("成功路径返回错误: %v", err)
	}
	if len(l.dgs.items) != 0 {
		t.Fatalf("成功路径产出诊断: %+v", l.dgs.items)
	}
}
```

跑：`CGO_ENABLED=0 go test ./internal/agents/ -run TestStage -v` → 预期 `l.stage undefined`。

- [ ] **Step 3: 实现 stage（追加到 packs_load.go）**

```go
// stage 在条目标识下执行一段装载/校验动作，把失败收敛成 *LoadError。
//
// A-1 语义：**恒 fatal**（策略表全部 policyFatal），因此 stage 只是给错误挂上
// 「哪一条」——判定、文案、顺序全部不变（TestLoadExpertsErrorMessagesBaseline 钉住）。
//
// A-2 起：policySkipScope 的故障域会降级成 warning 并返回 nil。⚠️ 走到那条分支时
// fn 必须**只写过自己的累积器**——像 loadPack 那样写一半再跳过，会留下半截专家。
// 这就是 A-2 必须先补「跳过后的状态回收」的原因（见 A-2 纲要 Task A2-2）。
func (l *packLoader) stage(sc entryScope, kind EntryKind, key, packName, path string, fn func() error) error {
	if fn == nil {
		return nil
	}
	err := fn()
	if err == nil {
		return nil
	}
	le := &LoadError{
		Scope: sc,
		Entry: EntryOutcome{Kind: kind, Key: key, Pack: packName, Path: path, Message: err.Error()},
		Err:   err,
	}
	if policyFor(sc) == policySkipScope {
		l.dgs.warn(DiagEntrySkipped, packName, "%s %s: %s", kind, key, err.Error())
		return nil
	}
	return le
}
```

- [ ] **Step 4: 跑测试确认通过**

```bash
cd /Users/zhangyi/my_project/bianque && CGO_ENABLED=0 go test ./internal/agents/ -run 'TestStage|TestLoadExpertsErrorMessagesBaseline' -v
```

预期：全 PASS。

- [ ] **Step 5: 提交**

```bash
cd /Users/zhangyi/my_project/bianque && git add internal/agents/packs_load.go internal/agents/packs_load_stage_test.go internal/agents/packs_load_messages_test.go && git commit -m "feat(agents): stage 原语 + 装载期错误文案基线（characterization）"
```

---

## Task 4: 给 25 处校验点加壳（**只加壳，不改文案**）

**Files:**
- Modify: `internal/agents/packs_load.go`
- Modify: `internal/agents/packs.go`（若 `LoadExperts` 的入口段校验点在该文件）
- Test: `internal/agents/packs_load_messages_test.go`（Task 3 已建，此处只补用例）

**Interfaces:**
- Consumes: `l.stage(...)`（Task 3）。
- Produces: 无新 API；每个校验点返回的错误现在可 `errors.As` 成 `*LoadError`。

**为什么逐个做而不是一把改**：每个校验点独立可审、独立可回滚；且每加一处立刻重跑基线测试，漂移立刻定位到那一处。

- [ ] **Step 1: 按表加壳（顺序：LoadExperts 前置段 → loadPack → 后置段）**

改法统一为：

```go
// 改前
if err := loadPackChain(fsys, pack, *chains, budget); err != nil {
	return nil, err
}
// 改后
chainPath := path.Join(pack, "chain.yaml")
if err := l.stage(scopeChain, EntryKindChain, chainPath, pack, chainPath,
	func() error { return loadPackChain(fsys, pack, *chains, budget) }); err != nil {
	return nil, err
}
```

⚠️ 三处细节必须逐点核对：

1. `loadPack` 是**包级函数**而非 `packLoader` 方法（签名见 `packs_load.go:431`），加壳要么把 `l.stage` 作为参数传进去，要么把 `loadPack` 提升为方法。**推荐提升为方法** `func (l *packLoader) loadPack(...)`，删掉现在冗长的 11 个参数（它们全是 `l` 的字段）——这是等价重构，不必单独成批，但要在提交体里写明。
2. `readYAML` 的错误文案由 `readYAML` 产出，包壳**不得**再加前缀（会双前缀、打红基线）。
3. `_shared` 段（`loadSharedDefs`）的 keyword 冲突文案与包内段不同（多了「与 _shared 同优先级」），两条路径各自加壳，不要合并。

**加壳对照表**（`sc` = 故障域；kind/key/path 为条目身份）：

| # | 位置（改前） | 现有文案锚点 | sc | kind | key |
|---|---|---|---|---|---|
| 1 | `LoadExperts`: `skills.LoadFromFS` | 技能库加载失败 | scopeSkill | Skill | "*" |
| 2 | `LoadExperts`: `pack.LoadToolManifests` | tool_manifest 加载失败 | scopePack | MCPManifest | "*" |
| 3 | `LoadExperts`: `LoadMCPDecls` | MCP 声明加载失败 | scopePack | MCPDecl | "*" |
| 4 | `LoadExperts`: `_shared/agents.yaml` 读/解析/版本门 | 读取 _shared/agents.yaml / api_version=%d 与平台 | scopePlatform | Pack | "_shared" |
| 5 | `loadPack`: `pack.yaml` 读/解析 | readYAML 原文 | scopePack | Pack | pack |
| 6 | `loadPack`: `api_version` 门 | pack.yaml api_version=%d 与平台契约 | scopePack | Pack | pack |
| 7 | `loadPack`: `loadPackChain` | chain … 各条 | scopeChain | Chain | <pack>/chain.yaml |
| 8 | `loadPack`: `loadPackAnalyzers` | analyzers.yaml … | scopePack | Analyzer | pack |
| 9 | `loadPack`: 专家 `agent.yaml` 读/解析 | %s/agent.yaml 解析 | scopeExpert | Expert | 子目录名 |
| 10 | `loadPack`: `workflow/` 保留命名空间 | 触碰 workflow/ 保留命名空间 | scopeExpert | Expert | 子目录名 |
| 11 | `loadPack`: prompt 资产 `resolveAsset` | %s: %w | scopeExpert | Expert | 子目录名 |
| 12 | `loadPack`: `registerRouteKeyword` | 同优先级 … 重复 | scopeExpert | Route | 子目录名 |
| 13 | `loadPack`: analyzers 引用非本包专家 | analyzers.yaml 引用非本包专家 | scopePack | Analyzer | pack |
| 14 | `loadPack`: `disambiguation.yaml` 跨包重复 | 消歧 keyword %q 跨包重复 | scopePlatform | Route | pack |
| 15 | `loadAllPacks`: 变更块 slug 跨包重复 | 变更块 slug %q 跨包重复 | scopePlatform | Change | 变更块 slug |
| 16 | `loadSharedDefs` | 各条 | scopePlatform | Expert | 文件名 |
| 17 | `synthesizeChainDefs` | 链 slug 与专家重复 / keyword 冲突 | scopeChain | Chain | 链 slug |
| 18 | `checkChainSkills` | 链钉技能各条 | scopeChain | Chain | 链 slug |
| 19 | `collectAnalyzerMaps` | 检查器组 %q 跨包重复声明 / k8sgpt 单域 | scopePack | Analyzer | 所属包 |
| 20 | `resolveSkillRefs` | 引用的技能 %q 不存在 | scopeExpert | Expert | def.Slug |
| 21 | `checkPromptAssets` | %s: %w | scopeExpert | Expert | slug |
| 22 | `NewRegistry` | 悬空 dispatch_allow 引用 / slug 重复 / 深度 | scopePlatform | Expert | 首个坏 slug |
| 23 | `closureLock` | 闭包锁各条 | scopePlatform | Expert | 首个坏 slug |
| 24 | `ValidateAndBuild` | 路由矩阵各条 | scopePlatform | Route | "*" |
| 25 | loadHardRules / loadTermMap / loadSoulOverride / loadEnvNotes | 各条 | scopePlatform | Pack | "_shared" |

> 号码 22–25 的 sc 全是 `scopePlatform`：它们是**跨条目**性质（唯一性、注册表完整性、矩阵覆盖）。跳过单条无法自洽——A-2 要动的是 22 的**内部实现**（拆成「收集全部问题 + 只装有效 def」），不是把 22 整格改成 skip。

- [ ] **Step 2: 每加完一段就重跑基线**

```bash
cd /Users/zhangyi/my_project/bianque && CGO_ENABLED=0 go test ./internal/agents/ -run 'TestLoadExpertsErrorMessagesBaseline|TestStage' -v
```

预期：每次全 PASS。**任何一次变红 = 文案漂移，立即停下定位那一处**，不要继续往下加。

- [ ] **Step 3: 全包测试 + pack-lint 双检**

```bash
cd /Users/zhangyi/my_project/bianque && CGO_ENABLED=0 go test ./internal/agents/ ./internal/tooling/packlint/ ./internal/service/common/ -count=1
CGO_ENABLED=0 go run ./cmd/tool pack-lint
```

预期：测试全绿；pack-lint 对内嵌 seed 仍然「领域包校验通过」且警告条数与改动前**逐条相同**（把两次输出 diff 一遍，这是 CI 会跑的那道门禁）。

- [ ] **Step 4: 提交**

```bash
cd /Users/zhangyi/my_project/bianque && git add internal/agents/packs_load.go internal/agents/packs.go internal/agents/packs_load_messages_test.go && git commit -m "refactor(agents): 装载期校验点逐处加 stage 壳（条目身份，零文案变更）"
```

---

## Task 5: pack-lint 渲染条目身份（唯一新增输出）

**Files:**
- Modify: `internal/tooling/packlint/main.go`
- Test: `internal/tooling/packlint/main_test.go`（不存在则新建）

**Interfaces:**
- Consumes: `*agents.LoadError`（Task 1）。
- Produces: 无导出 API；失败输出新增一行。

- [ ] **Step 1: 写失败测试**

```go
package packlint

import (
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
)

// 失败时必须能说清「哪一条坏」。断言语义而非排版：行里要同时出现 kind 与 key。
func TestEntryLineRendersIdentity(t *testing.T) {
	line := entryLine(&agents.LoadError{
		Entry: agents.EntryOutcome{Kind: agents.EntryKindChain, Key: "os-basics/chain.yaml", Pack: "os-basics", Path: "os-basics/chain.yaml"},
	})
	for _, want := range []string{"chain", "os-basics", "os-basics/chain.yaml"} {
		if !strings.Contains(line, want) {
			t.Fatalf("条目行缺 %q：%s", want, line)
		}
	}
}
```

- [ ] **Step 2: 跑测试确认失败**

```bash
cd /Users/zhangyi/my_project/bianque && CGO_ENABLED=0 go test ./internal/tooling/packlint/ -run TestEntryLineRendersIdentity -v
```

预期：`undefined: entryLine`。

- [ ] **Step 3: 实现**

在 `packlint/main.go` 新增：

```go
// entryLine 把 LoadError 的条目身份渲染成人读一行（pack-lint 失败面专用）。
// 用 errors.As 取类型而不是反解文案（AGENTS.md「错误文本判定」纪律）。
func entryLine(le *agents.LoadError) string {
	p := le.Entry.Pack
	if p == "" {
		p = "-"
	}
	return fmt.Sprintf("条目：%s %s（包 %s，%s）", le.Entry.Kind, le.Entry.Key, p, le.Entry.Path)
}
```

并把 Main 里的失败分支改成：

```go
	res, err := service.LintAssets(fsys, mcpConf, actualToolSurface())
	if err != nil {
		var le *agents.LoadError
		if errors.As(err, &le) {
			fmt.Fprintln(os.Stderr, entryLine(le))
		}
		return fatalf("✗ 校验失败 [%s]: %v\n", src, err)
	}
```

（import 补 `errors`；`agents` 已 import。）

- [ ] **Step 4: 手验一次失败面（真实变异，不靠单测）**

```bash
rm -rf /tmp/bq-packlint-probe && mkdir -p /tmp/bq-packlint-probe && cp -R internal/agents/seed/* /tmp/bq-packlint-probe/
printf 'api_version: 9\nname: os-basics\n' > /tmp/bq-packlint-probe/os-basics/pack.yaml
cd /Users/zhangyi/my_project/bianque && CGO_ENABLED=0 go run ./cmd/tool pack-lint -dir /tmp/bq-packlint-probe; echo "EXIT=$?"
```

预期：`EXIT=1`，输出里既有原错误句，也有 `条目：pack os-basics（包 os-basics，os-basics/pack.yaml）`。

- [ ] **Step 5: 提交**

```bash
cd /Users/zhangyi/my_project/bianque && git add internal/tooling/packlint/ && git commit -m "feat(pack-lint): 失败面渲染条目标识（errors.As，不反解文案）"
```

---

## Task 6: 文档 + 批次台账

**Files:**
- Modify: `docs/PACK_GUIDE.md`
- Modify: `BATCHES.md`

- [ ] **Step 1: 在 PACK_GUIDE §5（硬性校验）后新增一节**

```markdown
## 5.x 条目与故障域（阶段 A-1）

装载期每条资产都是一个**条目**（EntryKind + 唯一 key），失败带故障域
（entryScope = 一处失败时最小可隔离单元）。当前**所有故障域都是 fatal**
（一处坏即整体失败、旧快照不受影响），下表是「坏在哪 = 影响多大」的事实源：

| 故障域 | 涉及条目 | 当前处置 | 影响面 |
|---|---|---|---|
| 专家 | <包>/<专家>/agent.yaml、技能引用、prompt 资产、路由词 | fatal | 整个 reload/启动失败 |
| 链 | <包>/chain.yaml、链钉技能、链步骤节点 | fatal | 同上 |
| 包 | pack.yaml（含 api_version 门）、analyzers.yaml、包结构 | fatal | 同上 |
| 技能 | skills/<名>/SKILL.md（跨包全局名字空间） | fatal | 同上 |
| 平台 | 跨包唯一性（keyword/消歧/变更块/检查器组）、注册表完整性（悬空 allow/深度）、平台必需链、路由矩阵 | fatal | 同上 |

排查时看 pack-lint 输出里的「条目：<kind> <key>（包 …，<path>）」一行——
它直接指出坏的是哪一条。**阶段 A-2 起，专家与链的故障域将降级为「跳过并告警」**
（其余保持 fatal），届时本表同步更新。
```

- [ ] **Step 2: 提交**

```bash
cd /Users/zhangyi/my_project/bianque && git add docs/PACK_GUIDE.md BATCHES.md && git commit -m "docs(pack-guide): 条目与故障域对照（阶段 A-1）"
```

（`BATCHES.md` 的 519 行在 Task 1 前领号时就该追加「进行中」，此处改「已提交」并写实测结论。）

---

## Task 7: 门禁终验与变异验证

- [ ] **Step 1: 完整门禁**

```bash
cd /Users/zhangyi/my_project/bianque && CGO_ENABLED=0 make verify
```

预期：fmt-check / vet / architecture-check / pack-lint / … 全过。若 fmt-check 红，先确认是不是改了自己的文件（本仓该门禁曾因扫到 .gomodcache-mavis/ 的故意坏语法测试数据而恒红，已修为 git ls-files 口径）。

- [ ] **Step 2: 变异验证（判据是否真有牙）**

三处必须逐条做，做完立即还原：

1. **文案判据**：把某处 `fmt.Errorf` 的文案改一个字符 → `TestLoadExpertsErrorMessagesBaseline` 必须红。还原。
2. **策略表判据**：把 `entryFailurePolicy[scopeChain]` 改成 `policySkipScope` → `TestEntryFailurePolicyA1IsAllFatal` 必须红（**最有价值的变异**：它证明「A-1 全是 fatal」不是口头承诺）。还原。
3. **条目身份判据**：把 `stage` 里的 Key 改成空串 → `TestStageWrapsFailureIntoLoadError` 必须红。还原。

- [ ] **Step 3: 终态提交**

```bash
cd /Users/zhangyi/my_project/bianque && git status --short
```

确认工作树干净后，把 BATCHES.md 519 行状态改「已提交」。

---

# 阶段 A-2 纲要：打开逐条容错（A-1 完成后再细化到步骤）

**目标**：让「一条坏链/一个坏专家」在装载期也只影响自己——把批 469 ① 的结论从运行期铺到装载期。

| Task | 内容 | 关键判据 |
|---|---|---|
| A2-1 | 改两格策略：scopeExpert/scopeChain → policySkipScope；同步把 TestEntryFailurePolicyA1IsAllFatal 改写成逐格断言 | 策略表变更必须是显式 diff，不是行为漂移 |
| A2-2 | 补「跳过后的状态回收」：loadPack 逐专家循环失败即 continue（不得写半截 def）；loadPackChain 失败即 return nil；synthesizeChainDefs 跳过坏链 | 造「一包两专家，一个坏」→ 好专家仍注册、坏专家 entry_skipped 告警 |
| A2-3 | 拆 NewRegistry：Validate(defs) []EntryOutcome（收集**全部**问题）+ Build(有效 defs)。悬空 allow 边的处理**复用 WithExtraDefsLenient 已有语义**（丢 def + 显式告警），不新造 | 复现批 469 ① 形态：禁用一个被引用的包 → 只有引用它的那条链失效，其余链可派发 |
| A2-4 | internal/skills 增加 LoadFromFSLenient（返回 (lib, problems, fatalErr)），坏技能跳过并告警 | 一个坏 frontmatter 不再让整库失败 |
| A2-5 | reload 响应面表达「部分成功」：LoadOutcome.Diag 里的 entry_skipped 渲染进 reload 结果 | e2e 断言：停用一个包后 reload 200 且带 entry_skipped |

**A-2 的前置刹车**：A2-3 动 `NewRegistry`，而它是 Guard 的唯一事实源。动之前必须先写「当前矩阵等价」测试（把现有 `registry_test.go` 的全部用例跑在 Validate+Build 上），否则会把安全面放松当重构做。

---

# 后续阶段纲要（入口条件 / 内容 / 刹车点）

| 阶段 | 入口条件 | 内容 | 刹车点 |
|---|---|---|---|
| **A-3** 条目依赖就绪 | A-2 落地且 entry_skipped 在评测出现 ≥3 次（说明确有「半就绪」需求） | depends_on.provides 按条目解析：缺 provides 的条目降级为「未就绪」而非「失败」 | 若 entry_skipped 从未出现 ⇒ 需求不存在，跳过 A-3 |
| **B** 站点覆盖层 | A-1/A-2 稳定一个发布周期 | 包外 overrides/ 目录：(kind,key) → 整条目替换（**不做深合并**），只允许替换不允许新增；不受 skills-lock hash 保护 | 站点定制使用率 < 20% 即停（没人用的层会变成第二套语法债） |
| **C** MCP 执行面做厚 | 有第二个消费方需要「装包即开洞」的受控版本 | mcp/<server>.yaml 的 definition 段：装包≠开洞的缺省硬关保持不变，只做「激活建议 + 治理审计」 | 若诉求不来自真实部署 ⇒ 不做（这是安全面放松，没有需求不预支） |
| **D** 资产生产与分发 | A/B 定型后 | hub 侧生成器 + 签名 + 版本区间；compatibility.json 等价物（精确 包@版本 → 精确平台版本列表，升级不继承） | 能力声明维护成本高于收益 ⇒ 退回事后对账 |

**四个阶段共同的不可协商项**：内容单源（唯一编辑点=bianque-hub）、声明式无代码面（不引入代码插件模型）、`internal/agents` 依赖方向不破、每次改动都带变异验证。

---

# 自检

**规格覆盖**：本计划覆盖 A-1 全部（类型 / 策略表 / stage / 加壳 / pack-lint 渲染 / 文档 / 门禁 / 变异）。A-2 到 D 只给纲要——它们各自需要独立的 brainstorming → 计划循环（A-2 的 NewRegistry 拆分尤其如此，它动安全面）。**这是刻意的分界：本计划只承诺 A-1 可执行到绿。**

**占位符扫描**：无 TBD /「稍后补」/「类似 Task N」。Task 4 的 25 行对照表是逐行可执行的清单，不是概述。

**类型一致性**：EntryKind 常量名、entryScope、`LoadError{Scope,Entry,Err}`、`EntryOutcome{Kind,Key,Pack,Path,Message}`、`stage(scope, kind, key, packName, path, fn)`、`policyFor(entryScope)` 在 Task 1–5 中一致。`entryLine` 只出现在 Task 5。

**已知残留风险（写给执行者）**：
1. Task 4 是全计划唯一的高风险区（25 处机械改动）。缓解手段是「每次只加一段 + 立刻重跑基线」，**不是**一次改完再跑。
2. loadPack 提升成方法的建议若执行者判断风险大于收益，**允许放弃**——改为把 l.stage 作为参数传进去。判据是基线测试全绿，不是哪种写法更漂亮。
3. 基线测试用**子串**断言（文案含路径），刻意不全文断言；若某条文案的歧义段在中间，该条必须改成全文断言。
