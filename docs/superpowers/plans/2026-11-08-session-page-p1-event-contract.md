# 控制台会话页重构 · P1（事件契约类型化）实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 把「事件类型字符串 + 无类型 `map[string]any` 载荷」升级为「Go 侧唯一构造器 + IDL 声明 + 生成的前端判别联合」，并加一道拦截裸载荷字面量的门禁——P1 只做契约层，消费方视图改造留给 P2/P3。

**Architecture:** 新增 `internal/engine/events` 作为事件面的**唯一出口**（词汇表单源 `kinds.go` + 每类载荷构造器 `payload.go`，内部仍产出上游要求的 `map[string]any`）；载荷键面用 thrift struct 声明在 `idl/session.thrift`（`make idl-gen` 只吃 `bianque.thrift`，故不能新开域文件），前端类型由 `ts-gen` 与新的 `event-gen` **分文件**生成；`make event-check` 用 `go/parser` 拦住「在 `internal/engine/events` 之外手搓载荷字面量」，豁免按「文件 + 计数 + 理由」三件套登记，过期即红。

**Tech Stack:** Go（`go/parser`/`go/ast`、`flag`）、Apache Thrift（hz 生成 `biz/model/session`）、TypeScript（vitest）、上游 `github.com/yi-nology/agent-harness/eventbus`（`Event.Payload` 是 `map[string]any`，**不可改**）。

## Global Constraints

- 批次号：本计划属**批次五百一十**（`BATCHES.md` 已领用，行内状态从「已提交（设计稿，待评审）」改为最终状态）。**不新领批次号**。
- 提交纪律：一律 `git add <明确路径>`，**禁 `git add -A`**（多会话共用工作树，实弹撞车在案）。每个 Task 一次提交。
- 本机 Go 命令**一律带 `CGO_ENABLED=0`**（macOS SDK 27 + CLT linker 不兼容）。
- 前端类型是生成件：`web/src/types/api/`（除 `envelope.ts`）由 `make ts-gen` 生成，**禁手编**；改 IDL 必须 `make idl-gen && make ts-gen` 成对跑。
- 改 `web/` 后 `make console-build` 与 `CGO_ENABLED=0 go build ./...` 必须**成对**（控制台 embed 进二进制）。
- 新增 Go 包会被**逐包覆盖率门禁**看住：新包 < 70% 即红（`docs/pkgcov.baseline.tsv` 是数据不是策略，跑 `make pkgcov-baseline` 登记，不许手改阈值）。
- `web/src/types/api/` 是 `tscodegen.Check` 的白名单目录：**在此放任何非 ts-gen 产物都会让 `go test` 变红**（报「是 IDL 之外的手写件」）。故词汇表生成物**不落该目录**。
- 上游 `eventbus.Event.Payload` 类型不可改（外部仓），构造器返回 `map[string]any` 是既定妥协，不是遗漏。
- ⚠️ **执行前先看 `go.mod` 的 agent-harness 版本**：本计划写于 v0.18.0 时代，而并行会话正在同一工作树里升到 v0.25.2。
  Task 1 的 `grep` 词表、Task 7 的 5 个发布点代码都是**版本相对**的——执行时**重新读文件当前内容**，
  不要把计划里的代码块当作可直接粘贴的权威副本（迁移判据是「载荷键值等价」，不是「与计划代码逐字一致」）。
- 并行会话共享工作树：提交前 `git status --short` 核对，只 `git add` 本任务列出的路径。

---

## 文件结构（P1 全景）

| 文件 | 责任 |
|---|---|
| `internal/engine/events/kinds.go` | 事件类型词汇表（值引用上游常量）+ `All()` |
| `internal/engine/events/kinds_test.go` | 无重复 / 返回副本 / **引用未登记即红** |
| `internal/engine/events/payload.go` | 7 类事件的唯一构造器 + `Event` 值类型 |
| `internal/engine/events/payload_test.go` | 逐类 golden 键值 + IDL 键面往返一致 |
| `internal/tooling/eventgen/eventgen.go` | `All()` → `web/src/types/eventkinds.ts`（`--check` 漂移） |
| `internal/tooling/eventgen/eventgen_test.go` | 生成物与 Go 词汇表一致（漂移门禁，随 `go test` 跑） |
| `internal/tooling/tooling.go` | 注册 `event-gen` / `event-check` 两个子命令 |
| `internal/tooling/eventcheck/eventcheck.go` | 裸载荷字面量门禁（AST + 计数型豁免） |
| `internal/tooling/eventcheck/eventcheck_test.go` | 判据表驱动用例（≥70% 覆盖） |
| `idl/session.thrift` | 7 个 `Ev*` 载荷 struct |
| `web/src/types/eventkinds.ts` | **生成件**：`EVENT_KINDS` + `EventKind` |
| `web/src/types/events.ts` | **手写**：`EventPayloads` + `TypedKind` + `TYPED_KINDS` |
| `web/src/runtime/normalize.ts` | wire 帧 → `DomainEvent`（known/unknown 判别联合） |
| `internal/engine/scheduler/publish/publisher.go` | 新增 `PubEvent` 缝；`StepFinished` 改走构造器 |
| `internal/engine/scheduler/flow/steps_llm.go` | 5 处发布点改走构造器 |
| `docs/EVENT_PAYLOAD_ALLOWLIST.txt` | 未收敛载荷的豁免登记（路径 + 计数 + 理由） |

---

## Task 1: 事件词汇表 `internal/engine/events`

**Files:**
- Create: `internal/engine/events/kinds.go`
- Test: `internal/engine/events/kinds_test.go`

**Interfaces:**
- Consumes: 上游 `github.com/yi-nology/agent-harness/eventbus` 的 `Event<Name>` 字符串常量
- Produces: `events.All() []string`（副本，按登记顺序）

- [ ] **Step 1: 生成初始词表**

用仓内实际引用面机械生成（排除 `eventbus.Event` 这个**类型**而非常量）：

```bash
cd /Users/zhangyi/my_project/bianque
grep -rho 'eventbus\.Event[A-Za-z]*' --include=*.go internal biz sdk cmd \
  | sed 's/.*eventbus\.//' | grep -v '^Event$' | sort -u \
  | sed 's/^/\teventbus./; s/$/,/'
```

预期：约 85 行（`Event` 本身已被滤除）。把输出整段粘进 Step 3 的 `all` 变量。

- [ ] **Step 2: 写失败测试**

`internal/engine/events/kinds_test.go`：

```go
package events_test

import (
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/engine/events"
)

// 词表重复 = 前端 EventKind 联合里出现重复成员（TS 允许但语义脏），
// 且 All() 的长度不再等于类型数——生成物会静默多一行。
func TestAllNoDuplicates(t *testing.T) {
	seen := map[string]bool{}
	for _, k := range events.All() {
		if seen[k] {
			t.Fatalf("事件类型重复登记：%q", k)
		}
		seen[k] = true
	}
}

// 词表条目必须是 lower_snake_case 的事件类型（不是 info/warn/error 这类档位常量）。
func TestAllShapeIsSnakeCase(t *testing.T) {
	for _, k := range events.All() {
		if k == "" || k != strings.ToLower(k) || strings.ContainsAny(k, " -") {
			t.Fatalf("事件类型不是 lower_snake_case：%q", k)
		}
		switch k {
		case "info", "warn", "error":
			t.Fatalf("档位常量误入事件词表：%q", k)
		}
	}
}

// 返回副本：调用方改返回值不得污染词表（生成器与测试都调 All()）。
func TestAllReturnsCopy(t *testing.T) {
	got := events.All()
	if len(got) == 0 {
		t.Fatal("词表为空")
	}
	got[0] = "tampered"
	if events.All()[0] == "tampered" {
		t.Fatal("All() 返回了内部切片，调用方可改到词表")
	}
}
```

- [ ] **Step 3: 跑测试确认失败**

Run: `CGO_ENABLED=0 go test ./internal/engine/events/ -run 'TestAll' -v`
Expected: 编译失败 `no required module provides package .../internal/engine/events`

- [ ] **Step 4: 写实现**

`internal/engine/events/kinds.go`（头部注释逐字照抄，它是本包存在的理由）：

```go
// Package events 是事件面的**唯一出口**（批次五百一十）。
//
// 上游 eventbus.Event.Payload 是 map[string]any（外部仓，类型改不了），于是本仓
// 每个发布点都在手搓键名——同一事件类型的键面在多处漂移、前端只能 Record<string, unknown>
// 盲猜。本包做两件事收口：
//
//  1. kinds.go 登记「本仓会发布/消费的全部事件类型」。TS 侧的 EventKind 联合由
//     `make event-gen` 从 All() 生成 —— 这张表就是前端类型面的上游。
//  2. payload.go 提供每类事件的**唯一构造器**：载荷键面因此有 Go 侧可读声明，
//     且 `make event-check` 能拦住绕过构造器的裸 map[string]any 字面量。
//
// 值一律引用上游常量（不复制字面量）：上游改值本表自动跟随，不会出现
// 「Go 用新值、TS 联合用旧值」的静默分叉。
package events

import "github.com/yi-nology/agent-harness/eventbus"

// all 事件类型全量表。新增事件类型：上游 eventbus 加常量 → 在此登记一行 →
// make event-gen（生成前端 EventKind 联合）。
var all = []string{
	eventbus.EventAgentText,
	// …（Step 1 的完整输出，按字母序粘贴）
}

// All 返回全量事件类型的副本（调用方改不到本表）。
func All() []string {
	out := make([]string, len(all))
	copy(out, all)
	return out
}
```

- [ ] **Step 5: 跑测试确认通过**

Run: `CGO_ENABLED=0 go test ./internal/engine/events/ -run 'TestAll' -v`
Expected: 3 passed。若出现编译错（例如某名字其实是**非字符串常量或类型**），说明 Step 1 的 grep 收进了非事件常量——从 `all` 删掉那一行并在提交信息里写明。

- [ ] **Step 6: 提交**

```bash
git add internal/engine/events/kinds.go internal/engine/events/kinds_test.go
git commit -m 'feat(events): 事件词汇表单源——internal/engine/events.All()（批次五百一十）'
```

---

## Task 2: 词汇表覆盖门禁（引用未登记即红）

**Files:**
- Modify: `internal/engine/events/kinds_test.go`

**Interfaces:**
- Consumes: `events.All()`；上游 eventbus 包目录（`go list -m -f '{{.Dir}}'`）
- Produces: 无导出符号（纯测试门禁）

这道门禁防的**不是**「词表里有重复」，而是「代码里发了一个没登记的类型」——那会让前端 `EventKind` 联合缺一条，未知帧进 `unknown` 桶，功能静默退化。名到值的映射从上游源码 AST 取（常量不可反射）。

- [ ] **Step 1: 写失败测试**

追加到 `internal/engine/events/kinds_test.go`：

```go
// TestVocabCoversEveryReference：仓内任何 eventbus.Event<Name> 引用，其实参值
// 必须已登记在 All() 里。缺失 ⇒ 前端 EventKind 联合缺这条 ⇒ 运行时落 unknown 桶。
func TestVocabCoversEveryReference(t *testing.T) {
	upstream := upstreamEventConsts(t) // name -> value
	registered := map[string]bool{}
	for _, k := range events.All() {
		registered[k] = true
	}

	root := repoRoot(t)
	var missing []string
	for _, name := range referencedEventConsts(t, root) {
		val, ok := upstream[name]
		if !ok {
			t.Fatalf("上游 eventbus 找不到常量 %s（拼错或上游已删）", name)
		}
		if !registered[val] {
			missing = append(missing, fmt.Sprintf("%s（值 %q）", name, val))
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		t.Fatalf("以下事件常量已被引用但未在 kinds.go 登记：\n  %s", strings.Join(missing, "\n  "))
	}
}
```

同文件追加三个辅助函数：

```go
// repoRoot 从当前包目录向上找 go.mod。
func repoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("取工作目录: %v", err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatalf("向上未找到 go.mod（起点 %s）", dir)
		}
		dir = parent
	}
}

// upstreamEventConsts 解析上游 eventbus 包源码的 const 块，返回 常量名 -> 字符串值。
// 常量不可反射，只能读源码；目录由 go list 给出（离线 module cache 同样可用）。
func upstreamEventConsts(t *testing.T) map[string]string {
	t.Helper()
	out, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "github.com/yi-nology/agent-harness").Output()
	if err != nil {
		t.Fatalf("定位上游模块目录失败（sandbox 离线？）: %v", err)
	}
	dir := filepath.Join(strings.TrimSpace(string(out)), "eventbus")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("读上游 eventbus 目录: %v", err)
	}
	vals := map[string]string{}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, filepath.Join(dir, e.Name()), nil, 0)
		if err != nil {
			t.Fatalf("解析 %s: %v", e.Name(), err)
		}
		for _, d := range f.Decls {
			gd, ok := d.(*ast.GenDecl)
			if !ok || gd.Tok != token.CONST {
				continue
			}
			for _, sp := range gd.Specs {
				vs, ok := sp.(*ast.ValueSpec)
				if !ok || len(vs.Values) == 0 {
					continue
				}
				lit, ok := vs.Values[0].(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					continue
				}
				v, err := strconv.Unquote(lit.Value)
				if err != nil {
					continue
				}
				for _, n := range vs.Names {
					vals[n.Name] = v
				}
			}
		}
	}
	if len(vals) == 0 {
		t.Fatal("上游 eventbus 未解析到任何字符串常量（判据面为空 = 假门禁）")
	}
	return vals
}

// referencedEventConsts 扫仓内 .go（跳过测试与本包自身），收集 eventbus.Event<Name> 里的 Name。
func referencedEventConsts(t *testing.T, root string) []string {
	t.Helper()
	self := filepath.Join(root, "internal", "engine", "events")
	seen := map[string]bool{}
	for _, sub := range []string{"internal", "biz", "sdk", "cmd"} {
		base := filepath.Join(root, sub)
		_ = filepath.WalkDir(base, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			if strings.HasPrefix(path, self) {
				return nil // 本包的登记表就是判据面本身
			}
			f, perr := parser.ParseFile(fset, path, nil, 0)
			if perr != nil {
				return nil // 语法错的包由 build 门禁负责，这里不重复判
			}
			ast.Inspect(f, func(n ast.Node) bool {
				se, ok := n.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				if id, ok := se.X.(*ast.Ident); ok && id.Name == "eventbus" && strings.HasPrefix(se.Sel.Name, "Event") && se.Sel.Name != "Event" {
					seen[se.Sel.Name] = true
				}
				return true
			})
			return nil
		})
	}
	names := make([]string, 0, len(seen))
	for n := range seen {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}
```

包级导入需补齐（`go/ast`、`go/parser`、`go/token`、`io/fs`、`os`、`os/exec`、`path/filepath`、`sort`、`strconv`、`strings`、`testing`、`fmt`），并声明 `var fset = token.NewFileSet()`。

- [ ] **Step 2: 跑测试确认通过（当前应全绿）**

Run: `CGO_ENABLED=0 go test ./internal/engine/events/ -run 'TestVocabCovers' -v`
Expected: PASS。

- [ ] **Step 3: 反向验证（关键：门禁必须能红）**

从 `kinds.go` 的 `all` 里删掉 `eventbus.EventToolCall,` 这一行，重跑：

```bash
grep -n 'eventbus.EventToolCall' internal/engine/events/kinds.go
CGO_ENABLED=0 go test ./internal/engine/events/ -run 'TestVocabCovers' -v
```

Expected: FAIL，报 `以下事件常量已被引用但未在 kinds.go 登记：... EventToolCall（值 "tool_call"）`

然后**回写**该行，复绿。

- [ ] **Step 4: 提交**

```bash
git add internal/engine/events/kinds_test.go internal/engine/events/kinds.go
git commit -m 'test(events): 词汇表覆盖门禁——引用了未登记事件即红（批次五百一十）'
```

---

## Task 3: `event-gen` 生成前端事件词汇表

**Files:**
- Create: `internal/tooling/eventgen/eventgen.go`
- Test: `internal/tooling/eventgen/eventgen_test.go`
- Modify: `internal/tooling/tooling.go`（tools 表加一行 + import）
- Modify: `Makefile`（加 `event-gen` 目标）
- Create: `web/src/types/eventkinds.ts`（生成物，入库）

**Interfaces:**
- Consumes: `events.All() []string`
- Produces: `eventgen.Main(args []string) int`；`eventgen.Render(kinds []string) string`；前端 `EVENT_KINDS` / `EventKind`

- [ ] **Step 1: 写失败测试**

`internal/tooling/eventgen/eventgen_test.go`：

```go
package eventgen

import (
	"os"
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/engine/events"
)

// 生成物必须与 Go 词汇表逐字一致：改了 kinds.go 忘跑 make event-gen ⇒ 这里红。
// （与 ts-gen 同款形态：漂移检查挂在 go test 上，不另设 Makefile 检查目标。）
func TestGeneratedFileUpToDate(t *testing.T) {
	want := Render(events.All())
	got, err := os.ReadFile("../../../web/src/types/eventkinds.ts")
	if err != nil {
		t.Fatalf("读生成物失败（先跑 make event-gen）: %v", err)
	}
	if string(got) != want {
		t.Fatalf("web/src/types/eventkinds.ts 与 Go 词汇表不一致：跑 make event-gen")
	}
}

func TestRenderShape(t *testing.T) {
	out := Render([]string{"b_kind", "a_kind"})
	for _, want := range []string{
		"export const EVENT_KINDS = [",
		"  'b_kind',",
		"  'a_kind',",
		"] as const;",
		"export type EventKind = (typeof EVENT_KINDS)[number];",
		"DO NOT EDIT",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("渲染结果缺少 %q：\n%s", want, out)
		}
	}
	// 顺序按传入顺序（= kinds.go 登记顺序），不得排序：排序会让 diff 与登记行错位。
	if strings.Index(out, "'b_kind'") > strings.Index(out, "'a_kind'") {
		t.Fatal("渲染对输入排序了——应按登记顺序原样输出")
	}
}

func TestRenderRejectsEmpty(t *testing.T) {
	if got := Render(nil); got != "" {
		t.Fatalf("空词表应返回空串（调用方据此报错），实际渲染了 %d 字节", len(got))
	}
}
```

- [ ] **Step 2: 跑测试确认失败**

Run: `CGO_ENABLED=0 go test ./internal/tooling/eventgen/ -v`
Expected: 编译失败 `undefined: Render`

- [ ] **Step 3: 写实现**

`internal/tooling/eventgen/eventgen.go`：

```go
// Package eventgen 把 Go 侧事件词汇表生成为前端 EventKind 联合（批次五百一十）。
//
// 为什么单开一个生成器而不并进 ts-gen：ts-gen 吃 IDL（idl/*.thrift → types/api/），
// 而本生成器的源是 **Go 常量**（internal/engine/events.All()）。两个生成器写同一
// 目录会互相覆盖——且 tscodegen.Check 会把 types/api/ 下非 IDL 产物判成
// 「IDL 之外的手写件」而变红。故产物落 web/src/types/（非 types/api/），
// 漂移检查挂在 eventgen_test.go 上（与 ts-gen 的检查形态一致）。
//
// 为什么不从上游 eventbus 源码 AST 直接生成：那要解析 module cache 路径，
// 且无法表达「本仓实际使用面」。词汇表的登记面必须是本仓可读可审的一处
// （kinds.go），生成器只做形态转换。
package eventgen

import (
	"flag"
	"fmt"
	"os"
	"strings"

	"git.enjoye.top/enjoydream/bianque/internal/engine/events"
)

const header = `// Code generated by cmd/tool event-gen (internal/tooling/eventgen) from
// internal/engine/events/kinds.go. DO NOT EDIT——改词表改 kinds.go 再 make event-gen。
//
// 事件类型词汇表单源 = Go（值引用上游 eventbus 常量）；本文件只承载前端类型面。

`

// Render 输出 TS 文本；kinds 为空时返回空串（调用方报错，不落空文件）。
func Render(kinds []string) string {
	if len(kinds) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(header)
	b.WriteString("export const EVENT_KINDS = [\n")
	for _, k := range kinds {
		// 单引号 + 转义（不是 %q）：Step 1 的断言要求 'b_kind' 形态，
		// 而 %q 输出的是 Go 风格双引号——两者不可能同时成立（实施勘误）。
		fmt.Fprintf(&b, "  '%s',\n", tsSingleQuoted(k))
	}
	b.WriteString("] as const;\n\n")
	b.WriteString("export type EventKind = (typeof EVENT_KINDS)[number];\n")
	return b.String()
}

// Main 是命令行入口：生成或检查漂移，返回进程退出码。
func Main(args []string) int {
	fs := flag.NewFlagSet("event-gen", flag.ExitOnError)
	out := fs.String("out", "web/src/types/eventkinds.ts", "TS 输出文件")
	check := fs.Bool("check", false, "只检查漂移不落盘（漂移 exit 1）")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	want := Render(events.All())
	if want == "" {
		fmt.Fprintln(os.Stderr, "event-gen: 事件词表为空（internal/engine/events/kinds.go）")
		return 1
	}
	if *check {
		disk, err := os.ReadFile(*out)
		if err != nil {
			fmt.Fprintf(os.Stderr, "event-gen: 读 %s 失败: %v（先跑 make event-gen）\n", *out, err)
			return 1
		}
		if string(disk) != want {
			fmt.Fprintf(os.Stderr, "event-gen: %s 与 Go 词汇表不一致（跑 make event-gen）\n", *out)
			return 1
		}
		fmt.Println("事件词表与 Go 侧一致")
		return 0
	}
	if err := os.WriteFile(*out, []byte(want), 0o644); err != nil {
		fmt.Fprintf(os.Stderr, "event-gen: 写 %s 失败: %v\n", *out, err)
		return 1
	}
	fmt.Println("已生成", *out)
	return 0
}
```

- [ ] **Step 4: 注册子命令**

`internal/tooling/tooling.go`：import 块加

```go
	"git.enjoye.top/enjoydream/bianque/internal/tooling/eventgen"
```

`tools` 表在 `ts-gen` 那行之后加：

```go
	{"event-gen", "事件词汇表生成（internal/engine/events → web/src/types/eventkinds.ts；--check 只查漂移）", eventgen.Main},
```

- [ ] **Step 5: 加 Makefile 目标**

在 `ts-gen` 目标之后插入：

```make
event-gen: ## 事件词汇表生成（Go kinds.go → web/src/types/eventkinds.ts；与 ts-gen 分文件产出，勿合并）
	$(EXPORT) go run ./cmd/tool event-gen --out web/src/types/eventkinds.ts
```

- [ ] **Step 6: 生成产物并跑测试**

```bash
cd /Users/zhangyi/my_project/bianque
make event-gen
head -8 web/src/types/eventkinds.ts
CGO_ENABLED=0 go test ./internal/tooling/eventgen/ ./internal/tooling/ -v
```

Expected: 文件生成；3 个测试 PASS。

- [ ] **Step 7: 漂移反向验证**

```bash
cp web/src/types/eventkinds.ts /tmp/ek.bak
printf '\n// tampered\n' >> web/src/types/eventkinds.ts
CGO_ENABLED=0 go test ./internal/tooling/eventgen/ -run TestGeneratedFileUpToDate 2>&1 | tail -3
cp /tmp/ek.bak web/src/types/eventkinds.ts
CGO_ENABLED=0 go test ./internal/tooling/eventgen/ -run TestGeneratedFileUpToDate
```

Expected: 第一次 FAIL（`与 Go 词汇表不一致`），回写后 PASS。

- [ ] **Step 8: 提交**

```bash
git add internal/tooling/eventgen/ internal/tooling/tooling.go Makefile web/src/types/eventkinds.ts
git commit -m 'feat(eventgen): Go 事件词表 → 前端 EventKind 联合（批次五百一十）'
```

---

## Task 4: IDL 载荷 struct（7 类）

**Files:**
- Modify: `idl/session.thrift`（文件末尾追加一段）
- Generated: `biz/model/session/*`（hz）、`web/src/types/api/sessions.ts`（ts-gen）

**Interfaces:**
- Produces（TS，供 Task 9 消费）：`EvReasoning`、`EvText`、`EvTextDelta`、`EvToolCall`、`EvToolResult`、`EvStepFinished`
- Produces（Go，供 Task 5 的键面测试消费）：`session.Ev*` 结构体

P1 的 7 类事件（第 7 类是 `reasoning_delta`：它和 `text_delta` 共用一套形态，且由**同一个**发布点按 kind 分派——只迁一半会让该处留两套写法）。

对照**现有生产点的真实载荷**（`internal/engine/scheduler/flow/steps_llm.go`）逐键抄，不得增删：

| 事件 | 载荷键 |
|---|---|
| `reasoning` | agent, iteration, text |
| `text` | agent, iteration, text |
| `reasoning_delta` / `text_delta` | agent, iteration, seq, text |
| `tool_call` | agent, iteration, tool, call_id, args |
| `tool_result` | agent, tool, result + 可选 spill_truncated, spill, call_id, latency_ms, identity_verdict |
| `step_finished` | agent, status |

- [ ] **Step 1: 追加 IDL**

在 `idl/session.thrift` **末尾**追加（`api.json` 标签与全文件一致；可选键用 `optional`，语义 = 「这次真的没有这个键」）：

```thrift
// ── 事件载荷（批次五百一十 P1）──
// 为什么落在 session.thrift 而不是新开 idl/event.thrift：make idl-gen 只跑
// hz update --idl idl/bianque.thrift，新域文件不会产生 Go 结构体；而 bianque.thrift
// 已 include session.thrift。规模超限后再拆并验证 hz 的传递 include 行为。
// 判别键是事件 type 字符串（不用 thrift enum：enum 是 int 语义，tscodegen 生成
// number，与 wire 的字符串不符）。
// 字段序 = 生产点 map 的书写序（仅供人读，JSON 是 map 序无关）。

struct EvReasoning {
    1: string agent     (api.json="agent")
    2: i32 iteration    (api.json="iteration")
    3: string text      (api.json="text")
}

struct EvText {
    1: string agent     (api.json="agent")
    2: i32 iteration    (api.json="iteration")
    3: string text      (api.json="text")
}

// reasoning_delta 与 text_delta 共用本形态（同一个发布点按 kind 分派）。
struct EvTextDelta {
    1: string agent     (api.json="agent")
    2: i32 iteration    (api.json="iteration")
    3: i32 seq          (api.json="seq")   // 分片序号：(kind,round) 内单调
    4: string text      (api.json="text")  // 分片而非快照
}

struct EvToolCall {
    1: string agent     (api.json="agent")
    2: i32 iteration    (api.json="iteration")
    3: string tool      (api.json="tool")
    4: string call_id   (api.json="call_id") // 配对键（无上游 call_id 时由 digest 派生）
    5: string args      (api.json="args")    // 已按 contract.CapToolArgs 截断
}

struct EvToolResult {
    1: string agent                   (api.json="agent")
    2: string tool                    (api.json="tool")
    3: string result                  (api.json="result")   // 已脱 MCP 信封 + 截断
    4: optional bool spill_truncated  (api.json="spill_truncated")
    5: optional string spill          (api.json="spill")
    6: optional string call_id        (api.json="call_id")
    7: optional i64 latency_ms        (api.json="latency_ms")
    8: optional string identity_verdict (api.json="identity_verdict")
}

struct EvStepFinished {
    1: string agent     (api.json="agent")
    2: string status    (api.json="status")
}
```

- [ ] **Step 2: 成对生成**

```bash
cd /Users/zhangyi/my_project/bianque
make idl-gen && make ts-gen
git status --short
```

Expected: `biz/model/session/` 出现 `EvReasoning` 等类型；`web/src/types/api/sessions.ts` 出现同名接口。

- [ ] **Step 3: 核对生成形态（决定 Task 5 的写法，必须看实际产物）**

```bash
cd /Users/zhangyi/my_project/bianque
grep -n 'type EvToolResult struct' -A 12 biz/model/session/*.go
grep -n 'interface EvToolResult' -A 12 web/src/types/api/sessions.ts
```

判定两件事并**把结论写进 Task 5 的测试注释**：① 可选字段的 Go tag 是否带 `omitempty`；② `i32`/`i64` 的 Go 类型（`int32`/`int64`），TS 侧是否 `number`。

Expected: 可选字段有 `omitempty`；TS 为 `field?: type`。

- [ ] **Step 4: 门禁**

```bash
cd /Users/zhangyi/my_project/bianque
CGO_ENABLED=0 go build ./...
CGO_ENABLED=0 go test ./biz/handler/bianque/ -run 'TS' -v
```

Expected: 双向全绿（`tscodegen.Check` 通过）。

- [ ] **Step 5: 提交**

```bash
git add idl/session.thrift biz/model/session web/src/types/api/sessions.ts
git commit -m 'feat(idl): 7 类事件载荷 struct 登记进 session.thrift（批次五百一十）'
```

---

## Task 5: 载荷构造器 `internal/engine/events/payload.go`

**Files:**
- Create: `internal/engine/events/payload.go`
- Test: `internal/engine/events/payload_test.go`

**Interfaces:**
- Produces（Task 6/7/8 消费）：
  - `type Event struct { Type, Level string; Payload map[string]any }`
  - `func Reasoning(agent string, iteration int, text string) Event`
  - `func Text(agent string, iteration int, text string) Event`
  - `func ReasoningDelta(agent string, iteration, seq int, text string) Event`
  - `func TextDelta(agent string, iteration, seq int, text string) Event`
  - `func ToolCall(agent string, iteration int, tool, callID, args string) Event`
  - `func ToolResult(agent, tool, result string, opt ToolResultOpts) Event`
  - `type ToolResultOpts struct { SpillTruncated bool; Spill string; CallID string; LatencyMS *int64; IdentityVerdict string }`
  - `func StepFinished(agent, status string) Event`
  - 档位常量 `LevelInfo/LevelWarn/LevelError`

- [ ] **Step 1: 写失败测试**

`internal/engine/events/payload_test.go`：

```go
package events_test

import (
	"encoding/json"
	"reflect"
	"testing"

	"git.enjoye.top/enjoydream/bianque/biz/model/session"
	"git.enjoye.top/enjoydream/bianque/internal/engine/events"
	"github.com/yi-nology/agent-harness/eventbus"
)

// canon 把任意值过一遍 JSON 再摊平：map 的键序与 int/int32/float64 的差异都归一。
func canon(t *testing.T, v any) map[string]any {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	return m
}

func TestReasoningGolden(t *testing.T) {
	ev := events.Reasoning("devops", 3, "先看 pod 状态")
	if ev.Type != eventbus.EventReasoning || ev.Level != events.LevelInfo {
		t.Fatalf("类型/档位不符：%q/%q", ev.Type, ev.Level)
	}
	want := map[string]any{"agent": "devops", "iteration": 3, "text": "先看 pod 状态"}
	if !reflect.DeepEqual(canon(t, ev.Payload), canon(t, want)) {
		t.Fatalf("载荷不符：%v", ev.Payload)
	}
}

func TestTextGolden(t *testing.T) {
	ev := events.Text("devops", 2, "答复正文")
	if ev.Type != eventbus.EventAgentText {
		t.Fatalf("类型不符：%q", ev.Type)
	}
	want := map[string]any{"agent": "devops", "iteration": 2, "text": "答复正文"}
	if !reflect.DeepEqual(canon(t, ev.Payload), canon(t, want)) {
		t.Fatalf("载荷不符：%v", ev.Payload)
	}
}

func TestDeltaGolden(t *testing.T) {
	r := events.ReasoningDelta("x", 1, 4, "片")
	if r.Type != eventbus.EventReasoningDelta {
		t.Fatalf("reasoning_delta 类型不符：%q", r.Type)
	}
	x := events.TextDelta("x", 1, 4, "片")
	if x.Type != eventbus.EventTextDelta {
		t.Fatalf("text_delta 类型不符：%q", x.Type)
	}
	want := map[string]any{"agent": "x", "iteration": 1, "seq": 4, "text": "片"}
	if !reflect.DeepEqual(canon(t, r.Payload), canon(t, want)) || !reflect.DeepEqual(canon(t, x.Payload), canon(t, want)) {
		t.Fatalf("两个 delta 载荷应同形：%v / %v", r.Payload, x.Payload)
	}
}

func TestToolCallGolden(t *testing.T) {
	ev := events.ToolCall("x", 2, "k8s_get", "c-7", "{\"pod\":\"web\"}")
	if ev.Type != eventbus.EventToolCall {
		t.Fatalf("类型不符：%q", ev.Type)
	}
	want := map[string]any{"agent": "x", "iteration": 2, "tool": "k8s_get", "call_id": "c-7", "args": "{\"pod\":\"web\"}"}
	if !reflect.DeepEqual(canon(t, ev.Payload), canon(t, want)) {
		t.Fatalf("载荷不符：%v", ev.Payload)
	}
}

// tool_result 的可选面必须「给了才有键」——零值不产出空键（与迁移前逐键等价）。
func TestToolResultOptionalKeys(t *testing.T) {
	lat := int64(37)
	full := events.ToolResult("x", "k8s_get", "ok", events.ToolResultOpts{
		SpillTruncated: true, Spill: "spill-1", CallID: "c-7",
		LatencyMS: &lat, IdentityVerdict: "pass",
	})
	wantFull := map[string]any{
		"agent": "x", "tool": "k8s_get", "result": "ok",
		"spill_truncated": true, "spill": "spill-1", "call_id": "c-7",
		"latency_ms": 37, "identity_verdict": "pass",
	}
	if !reflect.DeepEqual(canon(t, full.Payload), canon(t, wantFull)) {
		t.Fatalf("全量可选键不符：%v", full.Payload)
	}

	bare := events.ToolResult("x", "k8s_get", "ok", events.ToolResultOpts{})
	wantBare := map[string]any{"agent": "x", "tool": "k8s_get", "result": "ok"}
	if !reflect.DeepEqual(canon(t, bare.Payload), canon(t, wantBare)) {
		t.Fatalf("可选键零值不应产出键：%v", bare.Payload)
	}
	if _, ok := bare.Payload["latency_ms"]; ok {
		t.Fatal("latency_ms 无值时必须缺键（0ms 是合法时延，不能靠零值判缺席）")
	}
}

func TestStepFinishedGolden(t *testing.T) {
	ev := events.StepFinished("x", "ok")
	if ev.Type != eventbus.EventStepFinished {
		t.Fatalf("类型不符：%q", ev.Type)
	}
	want := map[string]any{"agent": "x", "status": "ok"}
	if !reflect.DeepEqual(canon(t, ev.Payload), canon(t, want)) {
		t.Fatalf("载荷不符：%v", ev.Payload)
	}
}

// 键面与 IDL 一致：构造器产出的键必须能被 IDL 生成的 struct 完整吸收，
// 且该 struct 的必填字段不得缺席（IDL 是前端类型的上游，脱钩即前端读到 undefined）。
// 形态实测结论（Task 4 Step 3 填）：可选字段带 omitempty；i32→int32、i64→int64。
func TestPayloadCoversIDLFields(t *testing.T) {
	cases := []struct {
		name string
		ev   events.Event
		into any
	}{
		{"reasoning", events.Reasoning("a", 1, "t"), &session.EvReasoning{}},
		{"text", events.Text("a", 1, "t"), &session.EvText{}},
		{"reasoning_delta", events.ReasoningDelta("a", 1, 2, "t"), &session.EvTextDelta{}},
		{"text_delta", events.TextDelta("a", 1, 2, "t"), &session.EvTextDelta{}},
		{"tool_call", events.ToolCall("a", 1, "t", "c", "{}"), &session.EvToolCall{}},
		{"tool_result", events.ToolResult("a", "t", "r", events.ToolResultOpts{}), &session.EvToolResult{}},
		{"step_finished", events.StepFinished("a", "ok"), &session.EvStepFinished{}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			raw, err := json.Marshal(c.ev.Payload)
			if err != nil {
				t.Fatalf("marshal 载荷: %v", err)
			}
			if err := json.Unmarshal(raw, c.into); err != nil {
				t.Fatalf("载荷无法灌入 IDL struct（有 IDL 未声明的键）: %v", err)
			}
			// 回程：struct → map，键集必须与构造器一致（少了=构造器漏了 IDL 必填键）
			if !reflect.DeepEqual(canon(t, c.into), canon(t, c.ev.Payload)) {
				t.Fatalf("构造器键面与 IDL struct 不一致：\n构造器 %v\nIDL    %v", c.ev.Payload, canon(t, c.into))
			}
		})
	}
}
```

- [ ] **Step 2: 跑测试确认失败**

Run: `CGO_ENABLED=0 go test ./internal/engine/events/ -run 'Test(Reasoning|Tool|Step|PayloadCovers)' -v`
Expected: 编译失败 `undefined: events.Reasoning`

- [ ] **Step 3: 写实现**

`internal/engine/events/payload.go`：

```go
package events

import "github.com/yi-nology/agent-harness/eventbus"

// 事件档位（与 wire 的 level 字段同值域）。
const (
	LevelInfo  = "info"
	LevelWarn  = "warn"
	LevelError = "error"
)

// Event 是构造器的返回形态：调用方把三段原样交给 Publisher.PubEvent。
// Payload 仍是 map[string]any —— 上游 eventbus.Event.Payload 的类型在外部仓，
// 改不了；类型化只在本仓库内面（构造器 + IDL + 前端联合）成立。
type Event struct {
	Type    string
	Level   string
	Payload map[string]any
}

func reasoning(agent string, iteration int, text string, typ, level string) Event {
	return Event{Type: typ, Level: level, Payload: map[string]any{
		"agent": agent, "iteration": iteration, "text": text,
	}}
}

// Reasoning 过程思考的**权威快照**（分片走 ReasoningDelta，到达即吸收分片）。
func Reasoning(agent string, iteration int, text string) Event {
	return reasoning(agent, iteration, text, eventbus.EventReasoning, LevelInfo)
}

// Text agent 的中间答复正文（权威快照）。
func Text(agent string, iteration int, text string) Event {
	return reasoning(agent, iteration, text, eventbus.EventAgentText, LevelInfo)
}

func delta(agent string, iteration, seq int, text, typ string) Event {
	return Event{Type: typ, Level: LevelInfo, Payload: map[string]any{
		"agent": agent, "iteration": iteration, "seq": seq, "text": text,
	}}
}

// ReasoningDelta 思考的流式分片（seq 在 (kind,round) 内单调；text 是分片非快照）。
func ReasoningDelta(agent string, iteration, seq int, text string) Event {
	return delta(agent, iteration, seq, text, eventbus.EventReasoningDelta)
}

// TextDelta 答复的流式分片。
func TextDelta(agent string, iteration, seq int, text string) Event {
	return delta(agent, iteration, seq, text, eventbus.EventTextDelta)
}

// ToolCall 工具调用（call_id 是配对键，args 已按 contract.CapToolArgs 截断）。
func ToolCall(agent string, iteration int, tool, callID, args string) Event {
	return Event{Type: eventbus.EventToolCall, Level: LevelInfo, Payload: map[string]any{
		"agent": agent, "iteration": iteration, "tool": tool,
		"call_id": callID, "args": args,
	}}
}

// ToolResultOpts 是 tool_result 的**可选面**：零值 = 键不出现。
// 不用零值当缺席——latency_ms 为 0 是合法时延（亚毫秒工具），所以用指针表达「有值」。
type ToolResultOpts struct {
	SpillTruncated  bool
	Spill           string
	CallID          string
	LatencyMS       *int64
	IdentityVerdict string
}

// ToolResult 工具返回（result 已脱 MCP 信封并按 contract.CapToolResult 截断）。
func ToolResult(agent, tool, result string, opt ToolResultOpts) Event {
	payload := map[string]any{"agent": agent, "tool": tool, "result": result}
	if opt.SpillTruncated {
		payload["spill_truncated"] = true
	}
	if opt.Spill != "" {
		payload["spill"] = opt.Spill
	}
	if opt.CallID != "" {
		payload["call_id"] = opt.CallID
	}
	if opt.LatencyMS != nil {
		payload["latency_ms"] = *opt.LatencyMS
	}
	if opt.IdentityVerdict != "" {
		payload["identity_verdict"] = opt.IdentityVerdict
	}
	return Event{Type: eventbus.EventToolResult, Level: LevelInfo, Payload: payload}
}

// StepFinished 环节收口（status 取值由调度器定义，非档位）。
func StepFinished(agent, status string) Event {
	return Event{Type: eventbus.EventStepFinished, Level: LevelInfo, Payload: map[string]any{
		"agent": agent, "status": status,
	}}
}
```

- [ ] **Step 4: 跑测试确认通过**

Run: `CGO_ENABLED=0 go test ./internal/engine/events/ -v`
Expected: 全 PASS。若 `TestPayloadCoversIDLFields` 报「IDL 未声明的键」或键集不等，说明 IDL 与生产点键名不一致——**改 IDL**（对齐生产点），不要改构造器去迁就。

- [ ] **Step 5: 覆盖率核对（新包有 70% 下限）**

```bash
cd /Users/zhangyi/my_project/bianque
CGO_ENABLED=0 go test ./internal/engine/events/ -cover
```

Expected: `coverage: ≥70.0%`。

- [ ] **Step 6: 提交**

```bash
git add internal/engine/events/payload.go internal/engine/events/payload_test.go
git commit -m 'feat(events): 7 类事件载荷构造器 + IDL 键面往返测试（批次五百一十）'
```

---

## Task 6: `Publisher.PubEvent` 缝

**Files:**
- Modify: `internal/engine/scheduler/publish/publisher.go`（`StepFinished` 附近）
- Test: `internal/engine/scheduler/publish/pubevent_test.go`（新建）

**Interfaces:**
- Consumes: `events.Event`
- Produces: `func (p *Publisher) PubEvent(sessionID, caseID string, stepID *uint64, ev events.Event)`（Task 7/8 消费）

- [ ] **Step 1: 先看现有结构体有没有测试钩子**

```bash
cd /Users/zhangyi/my_project/bianque
grep -n 'type Publisher struct' -A 20 internal/engine/scheduler/publish/publisher.go
```

若无 `testHookPub` 之类字段，按 Step 3 加一个（**不要**改 `Pub` 的签名）。

- [ ] **Step 2: 写失败测试**

`internal/engine/scheduler/publish/pubevent_test.go`：

```go
package publish

import (
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/engine/events"
)

// PubEvent 必须是 Pub 的薄封装：类型/档位/载荷三段原样透传，
// 不许在中间改写（改写会让「构造器是唯一载荷生产者」的承诺失效）。
func TestPubEventForwardsVerbatim(t *testing.T) {
	var got []struct {
		typ, level string
		payload    map[string]any
	}
	p := &Publisher{testHookPub: func(typ, level string, payload map[string]any) {
		got = append(got, struct {
			typ, level string
			payload    map[string]any
		}{typ, level, payload})
	}}
	step := uint64(7)
	ev := events.StepFinished("devops", "ok")
	p.PubEvent("s", "c", &step, ev)
	if len(got) != 1 {
		t.Fatalf("应发布 1 次，实际 %d", len(got))
	}
	if got[0].typ != ev.Type || got[0].level != ev.Level {
		t.Fatalf("类型/档位被改写：%q/%q", got[0].typ, got[0].level)
	}
	if len(got[0].payload) != len(ev.Payload) {
		t.Fatalf("载荷被改写：%v", got[0].payload)
	}
}
```

- [ ] **Step 3: 跑测试确认失败**

Run: `CGO_ENABLED=0 go test ./internal/engine/scheduler/publish/ -run TestPubEvent -v`
Expected: 编译失败 `undefined: (*Publisher).PubEvent`

- [ ] **Step 4: 写实现**

`publisher.go` 在 `StepFinished` 之前插入：

```go
// PubEvent 是构造器路径的统一入口（批次五百一十）：载荷由 internal/engine/events
// 产出，本方法只做三段解构转交 Pub。之所以不让调用方直接传 events.Event 给 Pub：
// Pub 的 (typ, level, payload) 是上游广播/落库/SSE 的既有面，保持不动使旁路面
// （Publish/PublishEvent）零改动。
func (p *Publisher) PubEvent(sessionID, caseID string, stepID *uint64, ev events.Event) {
	p.Pub(sessionID, caseID, stepID, ev.Type, ev.Level, ev.Payload)
}
```

在 `Pub` 函数体首部（脱敏之前**不要**加——钩子只观察，不参与；放在入口第一行即可）插入：

```go
	if p.testHookPub != nil {
		p.testHookPub(typ, level, payload)
	}
```

结构体加字段：

```go
	// testHookPub 仅测试用：记录一次发布的三段（nil = 不启用，生产零行为）。
	testHookPub func(typ, level string, payload map[string]any)
```

- [ ] **Step 5: 跑测试确认通过**

Run: `CGO_ENABLED=0 go test ./internal/engine/scheduler/publish/ -v`
Expected: 全 PASS（既有用例不受影响——钩子为 nil 时零行为）。

- [ ] **Step 6: 提交**

```bash
git add internal/engine/scheduler/publish/publisher.go internal/engine/scheduler/publish/pubevent_test.go
git commit -m 'feat(publish): PubEvent 构造器路径入口（批次五百一十）'
```

---

## Task 7: 迁移 `steps_llm.go` 的 5 个发布点

**Files:**
- Modify: `internal/engine/scheduler/flow/steps_llm.go`（`150-250` 区间）
- Test: `internal/engine/scheduler/flow/steps_llm_payload_test.go`（新建）

**Interfaces:**
- Consumes: `events.{Reasoning,Text,ReasoningDelta,TextDelta,ToolCall,ToolResult}`、`Publisher.PubEvent`

> **实施勘误（2026-11-08，三处，均以实仓为准）**
>
> 1. **是 6 处不是 5 处**：`defer` 里 `pac.FlushAll()` 的增量残尾（本文件开头、
>    原第 45-52 行）也发布 `reasoning_delta`/`text_delta` 裸载荷——正是刚类型化的
>    两个事件，且是最难被复现测试覆盖的路径（只在一轮收尾触发）。已一并迁移。
> 2. **`contract.Publisher` 要先加 `PubEvent`**：flow 拿到的是**契约接口**
>    （`internal/engine/scheduler/contract/faces.go`），不是具体 `publish.Publisher`。
>    接口不加方法，迁移代码直接编译不过（`undefined: PubEvent`）。连带
>    `flow/fake_core_test.go` 的假实现需补桩（其余三处 fake 嵌入接口，不受影响）。
> 3. **Step 1 的 golden 测试被替换**：它只测构造器、**完全不读 flow 代码**，
>    名字却叫「LegacyLiterals」——与 Task 5 的 `payload_test.go` 完全重复，属假门禁。
>    换成 `steps_llm_events_test.go` 的两半判据：① 这 7 类的 `eventbus.Event*`
>    常量不得再出现在本文件；② 六个构造器必须都在用（防「整段删掉发布」这种退化）。

- [ ] **Step 1: 写测试（golden：迁移前后载荷逐字节等价）**

`internal/engine/scheduler/flow/steps_llm_payload_test.go`：

```go
package flow

import (
	"encoding/json"
	"reflect"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/engine/events"
)

// 迁移的判据是**载荷等价**，不是「新代码能编译」。这里钉住迁移前 map 字面量的
// 键值与构造器输出逐键相等——构造器日后被“优化”掉一个键，这里立刻红。
func TestPayloadEquivalenceWithLegacyLiterals(t *testing.T) {
	canon := func(v any) map[string]any {
		b, _ := json.Marshal(v)
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		return m
	}
	cases := []struct {
		name   string
		got    events.Event
		legacy map[string]any
	}{
		{
			name:   "reasoning",
			got:    events.Reasoning("devops", 2, "看下 pod"),
			legacy: map[string]any{"agent": "devops", "iteration": 2, "text": "看下 pod"},
		},
		{
			name:   "text",
			got:    events.Text("devops", 2, "结论"),
			legacy: map[string]any{"agent": "devops", "iteration": 2, "text": "结论"},
		},
		{
			name:   "text_delta",
			got:    events.TextDelta("devops", 2, 5, "片"),
			legacy: map[string]any{"agent": "devops", "iteration": 2, "seq": 5, "text": "片"},
		},
		{
			name:   "reasoning_delta",
			got:    events.ReasoningDelta("devops", 2, 5, "片"),
			legacy: map[string]any{"agent": "devops", "iteration": 2, "seq": 5, "text": "片"},
		},
		{
			name:   "tool_call",
			got:    events.ToolCall("devops", 2, "k8s_get", "c1", "{}"),
			legacy: map[string]any{"agent": "devops", "iteration": 2, "tool": "k8s_get", "call_id": "c1", "args": "{}"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if !reflect.DeepEqual(canon(c.got.Payload), canon(c.legacy)) {
				t.Fatalf("载荷漂移：\n构造器 %v\n迁移前 %v", c.got.Payload, c.legacy)
			}
		})
	}
}
```

- [ ] **Step 2: 跑测试（应先绿——它钉的是构造器，不依赖迁移）**

Run: `CGO_ENABLED=0 go test ./internal/engine/scheduler/flow/ -run TestPayloadEquivalence -v`
Expected: PASS（若红，说明 Task 5 的构造器已偏离生产点，先修构造器）。

- [ ] **Step 3: 逐点替换（5 处）**

**(1) 分片双形态**（`case agentrun.EventReasoningDelta, agentrun.EventTextDelta:`）——

原：
```go
				kind, typ := "reasoning", eventbus.EventReasoningDelta
				if ev.Type == agentrun.EventTextDelta {
					kind, typ = "text", eventbus.EventTextDelta
				}
				if d, ok := pac.Offer(kind, round, ev.Text); ok {
					e.c.Publisher().Pub(sid, cid, &stepID, typ, "info", map[string]any{
						"agent": slug, "iteration": round, "seq": d.Seq, "text": d.Text})
				}
```
新：
```go
				kind := "reasoning"
				if ev.Type == agentrun.EventTextDelta {
					kind = "text"
				}
				if d, ok := pac.Offer(kind, round, ev.Text); ok {
					evt := events.ReasoningDelta(slug, round, d.Seq, d.Text)
					if kind == "text" {
						evt = events.TextDelta(slug, round, d.Seq, d.Text)
					}
					e.c.Publisher().PubEvent(sid, cid, &stepID, evt)
				}
```

**(2) `case agentrun.EventReasoning:`**
```go
				e.c.Publisher().PubEvent(sid, cid, &stepID,
					events.Reasoning(slug, round, textutil.TruncEllipsis(ev.Text, contract.CapReasoning)))
```

**(3) `case agentrun.EventText:`**
```go
				e.c.Publisher().PubEvent(sid, cid, &stepID,
					events.Text(slug, round, textutil.TruncEllipsis(ev.Text, contract.CapReasoning)))
```

**(4) `case agentrun.EventToolCall:` 的两处** —— flush 分片：
```go
					e.c.Publisher().PubEvent(sid, cid, &stepID, events.TextDelta(slug, round, d.Seq, d.Text))
```
tool_call：
```go
				e.c.Publisher().PubEvent(sid, cid, &stepID,
					events.ToolCall(slug, round, ev.Tool, callID, textutil.TruncEllipsis(ev.Args, contract.CapToolArgs)))
```

**(5) `case agentrun.EventToolResult:`** —— 整段 payload 构造换成 opts：
```go
				opt := events.ToolResultOpts{}
				// spill 结构化字段（批三百零一）：从**全文**解析提示落结构化字段
				// （result 头截 2000 字符，提示文本进不了事件面）。
				if name, truncated := spill.ParseHint(ev.Text); truncated {
					opt.SpillTruncated = true
					opt.Spill = name
				}
				if pc, ok := pairer.result(ev.CallID, ev.Tool); ok {
					opt.CallID = pc.ID
					latency := time.Since(pc.Start).Milliseconds()
					opt.LatencyMS = &latency
					opt.IdentityVerdict = pc.Verdict // 空串由构造器判空
					obs.toolEnd(pc.ID, ev.Tool, pc.Verdict, latency)
				}
				e.c.Publisher().PubEvent(sid, cid, &stepID,
					events.ToolResult(slug, ev.Tool,
						textutil.TruncEllipsis(protocol.UnwrapMCPText(ev.Text), contract.CapToolResult), opt))
```

- [ ] **Step 4: 编译与测试**

```bash
cd /Users/zhangyi/my_project/bianque
CGO_ENABLED=0 go build ./...
CGO_ENABLED=0 go test ./internal/engine/scheduler/... 2>&1 | tail -20
```

Expected: 编译 0；`scheduler/...` 全绿。若 `eventbus` 在该文件已无用处，手工删掉该 import 后重跑 build。

- [ ] **Step 5: 确认该文件已无裸载荷**

```bash
cd /Users/zhangyi/my_project/bianque
grep -n 'map\[string\]any{' internal/engine/scheduler/flow/steps_llm.go
```

Expected: 仅剩**非事件载荷**的用法（如 `OnWarn` 的 `report_validated`、`attempt_retried`、`tool_identity_violation` 等未类型化事件仍在）。把行号记下，Task 11 的 `--list` 应对得上；数量应比迁移前少 5 处。

- [ ] **Step 6: 提交**

```bash
git add internal/engine/scheduler/flow/steps_llm.go internal/engine/scheduler/flow/steps_llm_payload_test.go
git commit -m 'refactor(flow): 5 个发布点改走 events 构造器（批次五百一十）'
```

---

## Task 8: 迁移 `Publisher.StepFinished`

**Files:**
- Modify: `internal/engine/scheduler/publish/publisher.go`（`StepFinished`）

**Interfaces:**
- Consumes: `events.StepFinished`

- [ ] **Step 1: 替换**

```go
func (p *Publisher) StepFinished(sid, cid string, stepID uint64, agent, status string) {
	p.PubEvent(sid, cid, &stepID, events.StepFinished(agent, status))
}
```

- [ ] **Step 2: 门禁**

```bash
cd /Users/zhangyi/my_project/bianque
CGO_ENABLED=0 go build ./...
CGO_ENABLED=0 go test ./internal/engine/scheduler/... 2>&1 | tail -10
```

Expected: 全绿。

- [ ] **Step 3: 提交**

```bash
git add internal/engine/scheduler/publish/publisher.go
git commit -m 'refactor(publish): StepFinished 改走 events 构造器（批次五百一十）'
```

---

## Task 9: 前端 typed 载荷表 `web/src/types/events.ts`

**Files:**
- Create: `web/src/types/events.ts`
- Test: `web/src/types/events.test.ts`

**Interfaces:**
- Consumes: `./eventkinds` 的 `EventKind`；`./api/sessions` 的 `Ev*`
- Produces: `EventPayloads`、`TypedKind`、`TYPED_KINDS`、`TYPED_KIND_SET`、`isTypedKind()`、`PayloadOf<K>`

- [ ] **Step 1: 写失败测试**

`web/src/types/events.test.ts`：

```ts
import { describe, expect, it } from 'vitest';
import { EVENT_KINDS } from './eventkinds';
import { TYPED_KINDS } from './events';

describe('事件类型词汇表一致性', () => {
  it('每个 typed kind 都在生成词表里（写错 kind 名会静默落 unknown 桶）', () => {
    const kinds = new Set<string>(EVENT_KINDS);
    const orphans = TYPED_KINDS.filter((k) => !kinds.has(k));
    expect(orphans).toEqual([]);
  });

  it('typed kind 不得重复', () => {
    expect(new Set(TYPED_KINDS).size).toBe(TYPED_KINDS.length);
  });

  it('P1 的 typed 面锁定为 7 类（新增必须先在此改数：防止悄悄漏迁）', () => {
    expect(TYPED_KINDS.length).toBe(7);
  });
});
```

- [ ] **Step 2: 跑测试确认失败**

Run: `cd web && npx vitest run src/types/events.test.ts`
Expected: FAIL —— `Failed to resolve import "./events"`

- [ ] **Step 3: 写实现**

`web/src/types/events.ts`：

```ts
// 事件载荷的 typed 面（批次五百一十 P1）。
//
// 两段单源、各管一头：
//   - 类型联合 EVENT_KINDS：Go 生成（web/src/types/eventkinds.ts，禁手编）；
//   - 载荷形状 Ev*：IDL 生成（web/src/types/api/sessions.ts，禁手编）。
// 本文件是**唯一手写件**：把「哪类事件已类型化」这件事显式登记出来。
//
// 为什么不做全量 mapped type（{ [K in EventKind]: Payload }）：那是 P3 的目标。
// P1 一次只迁 7 类，全量映射会逼人立刻写 78 个 interface——产物是 78 份
// 「看起来 typed 其实全靠 as」的壳，比现在的 Record<string, unknown> 更骗人。
// 因此本表按批增长，TYPED_KINDS.length 由测试钉住（涨一批改一次数字）。
import type {
  EvReasoning,
  EvStepFinished,
  EvText,
  EvTextDelta,
  EvToolCall,
  EvToolResult,
} from './api/sessions';
import type { EventKind } from './eventkinds';

export interface EventPayloads {
  reasoning: EvReasoning;
  text: EvText;
  reasoning_delta: EvTextDelta;
  text_delta: EvTextDelta;
  tool_call: EvToolCall;
  tool_result: EvToolResult;
  step_finished: EvStepFinished;
}

export type TypedKind = keyof EventPayloads;
export type PayloadOf<K extends TypedKind> = EventPayloads[K];

// 元素类型是 TypedKind（写一个 EventPayloads 里没有的键 ⇒ 编译失败）；
// 「少写一个」由 events.test.ts 的集合比对兜住。
export const TYPED_KINDS: readonly TypedKind[] = [
  'reasoning',
  'text',
  'reasoning_delta',
  'text_delta',
  'tool_call',
  'tool_result',
  'step_finished',
];

// Pair 一次，事件流逐帧调用（不要每次 new Set）。
const TYPED_KIND_SET: ReadonlySet<string> = new Set<string>(TYPED_KINDS);

/** 事件类型是否已类型化；未类型化 ≠ 未知（EventKind 里有，只是 P1 没迁）。 */
export function isTypedKind(kind: string): kind is TypedKind {
  return TYPED_KIND_SET.has(kind);
}

// 编译期约束：本文件的 kind 面必须落在生成词表内（类型层，无运行时产物）。
export type _KindsAreEventKinds = TypedKind extends EventKind ? true : false;
export type _KindsAreSubset = _KindsAreEventKinds extends true ? true : never;
```

- [ ] **Step 4: 跑测试确认通过**

Run: `cd web && npx vitest run src/types/events.test.ts`
Expected: 3 passed。

- [ ] **Step 5: 类型检查（`_KindsAreSubset` 用错会在这里炸）**

```bash
cd web && npx tsc --noEmit -p tsconfig.json 2>&1 | head -20
```

Expected: 0 错。若报 `Type 'never' does not satisfy`，说明某个 typed kind 不在 `EVENT_KINDS` 里（跑 `make event-gen` 或改 kinds.go）。

- [ ] **Step 6: 提交**

```bash
git add web/src/types/events.ts web/src/types/events.test.ts
git commit -m 'feat(web): 事件载荷 typed 表（P1 七类）（批次五百一十）'
```

---

## Task 10: `web/src/runtime/normalize.ts`（判别联合 + unknown 桶）

**Files:**
- Create: `web/src/runtime/normalize.ts`
- Test: `web/src/runtime/normalize.test.ts`

**Interfaces:**
- Consumes: `WireEvent`（`../types/domain`）、`isTypedKind`/`EventPayloads`/`TypedKind`（`../types/events`）
- Produces: `DomainEvent`、`KnownEvent`、`UnknownEvent`、`normalizeEvent(w)`、`payloadOf(e, kind)`

- [ ] **Step 1: 写失败测试**

`web/src/runtime/normalize.test.ts`：

```ts
import { describe, expect, it } from 'vitest';
import type { WireEvent } from '../types/domain';
import { normalizeEvent, payloadOf } from './normalize';

const wire = (over: Partial<WireEvent> = {}): WireEvent => ({
  id: 42,
  type: 'tool_call',
  level: 'info',
  session_id: 's1',
  payload: { agent: 'devops', iteration: 2, tool: 'k8s_get', call_id: 'c1', args: '{}' },
  occurred_at: '2026-11-08T10:00:00Z',
  ...over,
});

describe('normalizeEvent', () => {
  it('typed kind 进 known 桶，载荷原样保留', () => {
    const e = normalizeEvent(wire());
    expect(e.tag).toBe('known');
    if (e.tag !== 'known') return;
    expect(e.kind).toBe('tool_call');
    expect(e.seq).toBe(42);
    expect(e.payload.tool).toBe('k8s_get');
  });

  it('已知但未类型化的 kind 进 unknown 桶（不猜、不丢）', () => {
    const e = normalizeEvent(wire({ type: 'approval_requested' }));
    expect(e.tag).toBe('unknown');
    if (e.tag !== 'unknown') return;
    expect(e.type).toBe('approval_requested');
    expect(e.raw.id).toBe(42);
  });

  it('完全未知的 type 也进 unknown 桶', () => {
    expect(normalizeEvent(wire({ type: 'brain_delta_from_future' })).tag).toBe('unknown');
  });

  it('缺 occurred_at 时回落 created_at（REST 回填形态）', () => {
    const e = normalizeEvent(wire({ occurred_at: '', created_at: '2026-11-08T09:00:00Z' }));
    expect(e.at).toBe('2026-11-08T09:00:00Z');
  });

  it('payload 缺失归一为空对象（下游不必判 undefined）', () => {
    const e = normalizeEvent(wire({ payload: undefined }));
    expect(e.tag).toBe('known');
    if (e.tag !== 'known') return;
    expect(e.payload).toEqual({});
  });
});

describe('payloadOf', () => {
  it('kind 匹配时返回载荷', () => {
    expect(payloadOf(normalizeEvent(wire()), 'tool_call')?.tool).toBe('k8s_get');
  });

  it('kind 不匹配时返回 undefined（不抛）', () => {
    expect(payloadOf(normalizeEvent(wire()), 'tool_result')).toBeUndefined();
  });

  it('unknown 桶一律 undefined', () => {
    expect(payloadOf(normalizeEvent(wire({ type: 'approval_requested' })), 'tool_call')).toBeUndefined();
  });
});
```

- [ ] **Step 2: 跑测试确认失败**

Run: `cd web && npx vitest run src/runtime/normalize.test.ts`
Expected: FAIL —— 模块不存在。

- [ ] **Step 3: 写实现**

`web/src/runtime/normalize.ts`：

```ts
// wire 帧 → 领域事件（批次五百一十 P1）。
//
// 唯一的类型断言点：wire 的 payload 是 Record<string, unknown>（上游
// eventbus.Event.Payload 就是 map[string]any），而 Ev* 形状由 IDL 声明。
// 断言成立的理由**不在前端**：Go 侧 events 构造器逐个键产出，
// internal/engine/events/payload_test.go 的 TestPayloadCoversIDLFields 钉住
// 「构造器键面 ≡ IDL struct 键面」。前端因此可以信任形状，只有**可选键**
// 需要运行期判存在。
// 未类型化/未知类型一律进 unknown 桶——不猜、不丢（与 eventsDropped 的诚实性同源）。
import type { EventKind } from '../types/eventkinds';
import type { EventPayloads, TypedKind } from '../types/events';
import { isTypedKind } from '../types/events';
import type { WireEvent } from '../types/domain';

interface EventBase {
  seq: number;
  at: string;
  raw: WireEvent;
}

/** 已类型化事件：kind 决定 payload 形状（mapped type ⇒ 判别联合）。 */
export type KnownEvent = {
  [K in TypedKind]: EventBase & {
    tag: 'known';
    kind: K;
    type: EventKind;
    payload: EventPayloads[K];
  };
}[TypedKind];

/** 未类型化事件：保留原始帧，运行面板可查看。 */
export type UnknownEvent = EventBase & {
  tag: 'unknown';
  type: string;
};

export type DomainEvent = KnownEvent | UnknownEvent;

export function normalizeEvent(w: WireEvent): DomainEvent {
  const seq = typeof w.id === 'number' ? w.id : 0;
  const at = w.occurred_at || w.created_at || '';
  const type = typeof w.type === 'string' ? w.type : '';
  const payload = w.payload ?? {};
  if (isTypedKind(type)) {
    return known(type, payload, seq, at, w);
  }
  return { tag: 'unknown', type, seq, at, raw: w };
}

function known<K extends TypedKind>(
  kind: K,
  payload: Record<string, unknown>,
  seq: number,
  at: string,
  raw: WireEvent,
): KnownEvent {
  // 断言成立的理由见文件头；这里是全仓唯一需要它的地方。
  return { tag: 'known', kind, type: kind, payload: payload as EventPayloads[K], seq, at, raw } as KnownEvent;
}

/** 取指定 kind 的载荷；kind 不符或事件未类型化时 undefined（不抛）。 */
export function payloadOf<K extends TypedKind>(e: DomainEvent, kind: K): EventPayloads[K] | undefined {
  if (e.tag !== 'known' || e.kind !== kind) return undefined;
  return e.payload as EventPayloads[K];
}
```

- [ ] **Step 4: 跑测试确认通过**

Run: `cd web && npx vitest run src/runtime/normalize.test.ts`
Expected: 8 passed。

- [ ] **Step 5: 提交**

```bash
git add web/src/runtime/normalize.ts web/src/runtime/normalize.test.ts
git commit -m 'feat(web): wire 帧归一为 DomainEvent 判别联合（批次五百一十）'
```

---

## Task 11: `event-check` 门禁（裸载荷字面量 + 计数型豁免）

**Files:**
- Create: `internal/tooling/eventcheck/eventcheck.go`
- Test: `internal/tooling/eventcheck/eventcheck_test.go`
- Create: `docs/EVENT_PAYLOAD_ALLOWLIST.txt`
- Modify: `internal/tooling/tooling.go`（注册 `event-check`）
- Modify: `Makefile`（`event-check` 目标 + `ci-verify` 依赖行）

**Interfaces:**
- Produces: `eventcheck.Main(args []string) int`、`eventcheck.Check(files map[string][]byte, allow []Entry) []string`、`eventcheck.List(files map[string][]byte) []Entry`、`eventcheck.ParseAllowlist(text string) ([]Entry, error)`

- [ ] **Step 1: 写失败测试**

`internal/tooling/eventcheck/eventcheck_test.go`：

```go
package eventcheck

import (
	"strings"
	"testing"
)

const bad = `package sample

func f(p *Pub) {
	p.Pub("s", "c", nil, "tool_call", "info", map[string]any{"tool": "x"})
}
`

const good = `package sample

func f(p *Pub) {
	p.PubEvent("s", "c", nil, events.ToolCall("a", 1, "x", "c1", "{}"))
}
`

func TestCheckFlagsRawPayloadLiteral(t *testing.T) {
	got := Check(map[string][]byte{"internal/x/a.go": []byte(bad)}, nil)
	if len(got) != 1 || !strings.Contains(got[0], "internal/x/a.go") {
		t.Fatalf("应判 1 处裸载荷字面量，实际 %v", got)
	}
}

func TestCheckAllowsConstructorPath(t *testing.T) {
	if got := Check(map[string][]byte{"internal/x/a.go": []byte(good)}, nil); len(got) != 0 {
		t.Fatalf("构造器路径不应被判违规：%v", got)
	}
}

func TestCheckSkipsOwnerPackage(t *testing.T) {
	got := Check(map[string][]byte{"internal/engine/events/payload.go": []byte(bad)}, nil)
	if len(got) != 0 {
		t.Fatalf("载荷归属包不在判据面：%v", got)
	}
}

func TestCheckIgnoresTestFiles(t *testing.T) {
	got := Check(map[string][]byte{"internal/x/a_test.go": []byte(bad)}, nil)
	if len(got) != 0 {
		t.Fatalf("测试文件不在判据面：%v", got)
	}
}

func TestCheckHonoursExactCount(t *testing.T) {
	files := map[string][]byte{"internal/x/a.go": []byte(bad)}
	allow := []Entry{{Path: "internal/x/a.go", Count: 1, Reason: "旁路面未收敛"}}
	if got := Check(files, allow); len(got) != 0 {
		t.Fatalf("计数相符应放行：%v", got)
	}
}

// 计数变大 = 有人新增裸载荷（必须改用构造器，或改登记并写理由）。
func TestCheckRejectsCountGrowth(t *testing.T) {
	grown := strings.Replace(bad, "\n}", "\n\tp.Publish(\"s\", \"c\", nil, \"t\", \"info\", map[string]any{})\n}", 1)
	files := map[string][]byte{"internal/x/a.go": []byte(grown)}
	allow := []Entry{{Path: "internal/x/a.go", Count: 1, Reason: "旁路面未收敛"}}
	got := Check(files, allow)
	if len(got) != 1 || !strings.Contains(got[0], "超出登记计数") {
		t.Fatalf("计数增加应红：%v", got)
	}
}

// 计数变小 = 豁免过期（改了不动登记 ⇒ 免死金牌永久化）。
func TestCheckRejectsStaleEntry(t *testing.T) {
	files := map[string][]byte{"internal/x/a.go": []byte(good)}
	allow := []Entry{{Path: "internal/x/a.go", Count: 1, Reason: "旁路面未收敛"}}
	got := Check(files, allow)
	if len(got) != 1 || !strings.Contains(got[0], "豁免已过期") {
		t.Fatalf("过期豁免应红：%v", got)
	}
}

func TestCheckRejectsEntryWithoutReason(t *testing.T) {
	files := map[string][]byte{"internal/x/a.go": []byte(bad)}
	allow := []Entry{{Path: "internal/x/a.go", Count: 1}}
	got := Check(files, allow)
	if len(got) != 1 || !strings.Contains(got[0], "缺少理由") {
		t.Fatalf("无理由豁免应红：%v", got)
	}
}

func TestCheckRejectsMissingFile(t *testing.T) {
	allow := []Entry{{Path: "internal/gone.go", Count: 1, Reason: "x"}}
	got := Check(map[string][]byte{"internal/x/a.go": []byte(good)}, allow)
	if len(got) != 1 || !strings.Contains(got[0], "不存在") {
		t.Fatalf("登记文件不存在应红：%v", got)
	}
}

func TestParseAllowlist(t *testing.T) {
	text := "# 事件载荷豁免（路径<TAB>计数<TAB>理由）\ninternal/a.go\t2\t旁路面\n"
	got, err := ParseAllowlist(text)
	if err != nil {
		t.Fatalf("解析：%v", err)
	}
	if len(got) != 1 || got[0].Path != "internal/a.go" || got[0].Count != 2 || got[0].Reason != "旁路面" {
		t.Fatalf("解析结果不符：%+v", got)
	}
}

func TestParseAllowlistRejectsBadCount(t *testing.T) {
	if _, err := ParseAllowlist("internal/a.go\tzero\t理由\n"); err == nil {
		t.Fatal("非法计数应报错")
	}
}
```

- [ ] **Step 2: 跑测试确认失败**

Run: `CGO_ENABLED=0 go test ./internal/tooling/eventcheck/ -v`
Expected: 编译失败 `undefined: Check`

- [ ] **Step 3: 写实现**

`internal/tooling/eventcheck/eventcheck.go`：

```go
// Package eventcheck 是「裸事件载荷字面量」门禁（批次五百一十）。
//
// 判什么：在 internal/engine/events 之外，任何以 map[string]any / map[string]interface{}
// 复合字面量充当事件载荷的地方——
//   - p.Pub(...) / p.Publish(...) / p.PublishEvent(...) 的实参
//   - eventbus.Event{ Payload: map[string]any{...} }
//
// 为什么必须 AST 而不是 grep：载荷字面量跨多行、键值里含引号与花括号
// （实弹：正则判据对多行字面量会变成永不命中的假门禁）。
//
// 为什么按「文件 + 计数」而不是「文件」放行：只按文件放行 ⇒ 在同文件里
// 新加一处裸载荷静默通过（门禁腐化的头号形态）。计数是 ratchet：
// 变多 = 新增债务（改构造器或改登记并写理由）；变少 = 豁免过期（要求删行/改小）。
//
// 为什么不做成 go test：本判据要跨包扫全仓 + 要给人一份可复制的登记清单
// （--list），与 docs/VULN_ALLOWLIST.txt、docs/PKGCOV_NO_TEST.txt 同族，
// 走 make 门禁进 ci-verify 才是本仓的既有形态。
package eventcheck

import (
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// scanRoots 判据面：只有这些子树里的代码会发布事件。
var scanRoots = []string{"internal", "biz", "sdk", "cmd"}

// payloadOwners 唯一允许出现裸载荷字面量的包（构造器所在地）。
var payloadOwners = []string{"internal/engine/events"}

// payloadCalls 载荷作为实参出现的调用名（Sel.Name）。
var payloadCalls = map[string]bool{"Pub": true, "Publish": true, "PublishEvent": true}

// Entry 一行豁免：路径 + 计数 + 理由。
type Entry struct {
	Path   string
	Count  int
	Reason string
}

// ParseAllowlist 解析制表符分隔的登记文件（# 开头为注释）。
func ParseAllowlist(text string) ([]Entry, error) {
	var out []Entry
	for i, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		parts := strings.Split(line, "\t")
		if len(parts) < 2 {
			return nil, fmt.Errorf("第 %d 行格式错误（应为 路径<TAB>计数<TAB>理由）: %q", i+1, line)
		}
		n, err := strconv.Atoi(strings.TrimSpace(parts[1]))
		if err != nil || n < 1 {
			return nil, fmt.Errorf("第 %d 行计数非法: %q", i+1, parts[1])
		}
		e := Entry{Path: filepath.ToSlash(strings.TrimSpace(parts[0])), Count: n}
		if len(parts) > 2 {
			e.Reason = strings.TrimSpace(parts[2])
		}
		out = append(out, e)
	}
	return out, nil
}

// scan 返回 路径 → 违规行号列表（跳过测试文件与载荷归属包）。
func scan(files map[string][]byte) map[string][]int {
	hits := map[string][]int{}
	fset := token.NewFileSet()
	for path, src := range files {
		slash := filepath.ToSlash(path)
		if strings.HasSuffix(slash, "_test.go") || isOwner(slash) {
			continue
		}
		f, err := parser.ParseFile(fset, path, src, 0)
		if err != nil {
			continue // 语法错由 build 门禁负责
		}
		var lines []int
		ast.Inspect(f, func(n ast.Node) bool {
			switch node := n.(type) {
			case *ast.CallExpr:
				if !payloadCalls[calleeName(node)] {
					return true
				}
				for _, a := range node.Args {
					if isRawPayloadMap(a) {
						lines = append(lines, fset.Position(node.Pos()).Line)
						break
					}
				}
			case *ast.CompositeLit:
				if !isEventbusEventLit(node) {
					return true
				}
				for _, el := range node.Elts {
					kv, ok := el.(*ast.KeyValueExpr)
					if !ok {
						continue
					}
					if id, ok := kv.Key.(*ast.Ident); ok && id.Name == "Payload" && isRawPayloadMap(kv.Value) {
						lines = append(lines, fset.Position(node.Pos()).Line)
						break
					}
				}
			}
			return true
		})
		if len(lines) > 0 {
			sort.Ints(lines)
			hits[slash] = lines
		}
	}
	return hits
}

func isOwner(slash string) bool {
	for _, o := range payloadOwners {
		if slash == o || strings.HasPrefix(slash, o+"/") {
			return true
		}
	}
	return false
}

func calleeName(call *ast.CallExpr) string {
	if sel, ok := call.Fun.(*ast.SelectorExpr); ok {
		return sel.Sel.Name
	}
	return ""
}

func isRawPayloadMap(e ast.Expr) bool {
	cl, ok := e.(*ast.CompositeLit)
	if !ok {
		return false
	}
	mt, ok := cl.Type.(*ast.MapType)
	if !ok {
		return false
	}
	key, ok := mt.Key.(*ast.Ident)
	if !ok || key.Name != "string" {
		return false
	}
	switch v := mt.Value.(type) {
	case *ast.Ident:
		return v.Name == "any"
	case *ast.InterfaceType:
		return len(v.Methods.List) == 0
	}
	return false
}

func isEventbusEventLit(cl *ast.CompositeLit) bool {
	sel, ok := cl.Type.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	id, ok := sel.X.(*ast.Ident)
	return ok && id.Name == "eventbus" && sel.Sel.Name == "Event"
}

// Check 判定并返回问题清单（空 = 通过）。files 的 key 是 / 分隔的仓内相对路径。
func Check(files map[string][]byte, allow []Entry) []string {
	hits := scan(files)
	byPath := map[string]Entry{}
	var problems []string
	for _, e := range allow {
		if e.Reason == "" {
			problems = append(problems, fmt.Sprintf("%s：豁免缺少理由（写明为何未收敛 + 拆除条件）", e.Path))
		}
		byPath[e.Path] = e
	}
	for path, e := range byPath {
		if _, ok := files[path]; !ok {
			problems = append(problems, fmt.Sprintf("%s：豁免登记的文件不存在（删掉该行）", path))
			continue
		}
		lines := hits[path]
		if len(lines) > e.Count {
			problems = append(problems, fmt.Sprintf("%s：裸载荷超出登记计数（%d > %d）——新增的那处改走构造器", path, len(lines), e.Count))
		}
		if len(lines) < e.Count {
			problems = append(problems, fmt.Sprintf("%s：豁免已过期（登记 %d，实际 %d）——删行或改小计数", path, e.Count, len(lines)))
		}
	}
	for path, lines := range hits {
		if _, listed := byPath[path]; listed {
			continue
		}
		for _, ln := range lines {
			problems = append(problems, fmt.Sprintf("%s:%d：裸事件载荷字面量——改用 internal/engine/events 的构造器（或在本清单登记计数+理由）", path, ln))
		}
	}
	sort.Strings(problems)
	return problems
}

// List 输出当前各文件的裸载荷计数（用于生成登记清单）。
func List(files map[string][]byte) []Entry {
	hits := scan(files)
	out := make([]Entry, 0, len(hits))
	for path, lines := range hits {
		out = append(out, Entry{Path: path, Count: len(lines)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

// Main 是命令行入口。
func Main(args []string) int {
	fs := flag.NewFlagSet("event-check", flag.ExitOnError)
	allowPath := fs.String("allowlist", "docs/EVENT_PAYLOAD_ALLOWLIST.txt", "豁免登记文件")
	list := fs.Bool("list", false, "打印当前各处裸载荷计数（生成登记用）")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	files, err := collect(".")
	if err != nil {
		fmt.Fprintf(os.Stderr, "event-check: 收集源文件失败: %v\n", err)
		return 2
	}
	if *list {
		for _, e := range List(files) {
			fmt.Printf("%s\t%d\t\n", e.Path, e.Count)
		}
		return 0
	}
	raw, err := os.ReadFile(*allowPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "event-check: 读豁免清单 %s: %v\n", *allowPath, err)
		return 2
	}
	allow, err := ParseAllowlist(string(raw))
	if err != nil {
		fmt.Fprintf(os.Stderr, "event-check: %v\n", err)
		return 2
	}
	problems := Check(files, allow)
	if len(problems) == 0 {
		fmt.Printf("事件载荷字面量检查通过（豁免 %d 处）\n", len(allow))
		return 0
	}
	for _, p := range problems {
		fmt.Fprintln(os.Stderr, "event-check:", p)
	}
	return 1
}

// collect 读扫描面下的 .go 文件（仓内相对路径、/ 分隔）。
func collect(root string) (map[string][]byte, error) {
	out := map[string][]byte{}
	for _, sub := range scanRoots {
		base := filepath.Join(root, sub)
		if _, err := os.Stat(base); err != nil {
			continue
		}
		err := filepath.WalkDir(base, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") {
				return nil
			}
			src, rerr := os.ReadFile(path)
			if rerr != nil {
				return rerr
			}
			rel, rerr := filepath.Rel(root, path)
			if rerr != nil {
				return rerr
			}
			out[filepath.ToSlash(rel)] = src
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}
```

- [ ] **Step 4: 跑测试确认通过**

Run: `CGO_ENABLED=0 go test ./internal/tooling/eventcheck/ -cover -v`
Expected: 全 PASS，`coverage ≥70%`。

- [ ] **Step 5: 注册子命令 + Makefile + 生成初始清单**

`internal/tooling/tooling.go`：import `.../eventcheck`；表里加

```go
	{"event-check", "事件载荷字面量门禁（裸 map[string]any 只准出现在 internal/engine/events）", eventcheck.Main},
```

`Makefile` 在 `event-gen` 之后加：

```make
event-check: ## 事件载荷字面量门禁（裸 map[string]any 只准出现在 internal/engine/events；豁免见 docs/EVENT_PAYLOAD_ALLOWLIST.txt）
	$(EXPORT) go run ./cmd/tool event-check
```

`ci-verify` 依赖行插入 `event-check`（放在 `pack-lint` 之后、`ci-gate-parity-check` 之前）：

```make
	scheduler-pkg-check config-ref-check config-check pack-lint event-check ci-gate-parity-check \
```

用 `--list` 生成初始登记（**每条都要补理由**：为何未收敛 + 拆除条件）：

```bash
cd /Users/zhangyi/my_project/bianque
go run ./cmd/tool event-check --list
```

落 `docs/EVENT_PAYLOAD_ALLOWLIST.txt`，文件头固定为：

```
# 事件载荷字面量豁免（批次五百一十 P1）
# 格式：路径<TAB>计数<TAB>理由
# 计数是 ratchet：变大=新增债务（改走 internal/engine/events 构造器），
# 变小=豁免过期（要求删行）。无理由的豁免一律判红。
```

- [ ] **Step 6: 门禁自证（必须能红）**

```bash
cd /Users/zhangyi/my_project/bianque
go run ./cmd/tool event-check; echo "exit=$?"
```
Expected: `事件载荷字面量检查通过（豁免 N 处）`，exit=0。

四处变异，逐例手工回写（每例跑完立即复绿再下一例）：

| 变异 | 期望报错 |
|---|---|
| M1 在 `internal/engine/scheduler/publish/publisher.go` 某方法里加 `p.Pub(..., map[string]any{"x": 1})` | `超出登记计数` |
| M2 删掉清单里某一行 | `裸事件载荷字面量`（列出该文件行号） |
| M3 把某行计数改大 1 | `豁免已过期` |
| M4 把某行理由清空 | `豁免缺少理由` |

- [ ] **Step 7: 提交**

```bash
git add internal/tooling/eventcheck/ internal/tooling/tooling.go Makefile docs/EVENT_PAYLOAD_ALLOWLIST.txt
git commit -m 'feat(gate): 事件载荷字面量门禁 event-check（计数型豁免，过期即红）（批次五百一十）'
```

> **实施勘误（2026-11-08，两处，均以实仓为准）**
>
> 1. **`Main` 增加 `-root` 参数**（计划里写死 `collect(".")`）：判据要在临时树上
>    做变异测试，扫不了真仓。生产用法不变（缺省 `.`），`make event-check` 照旧。
> 2. **实施时抓到词表盲区，另起一个提交修掉**（`fix(events)`）：`execution_error`、
>    `execution_result`、`artifact_registered`、`chain_parallel` 四条**真实在用**的
>    事件类型不在 `All()` 里。前两者由 `executors.RealRun` 以**裸字符串**发布，
>    既不引用 `eventbus.Event<Name>` 也不出现在任何常量处 ⇒
>    `TestVocabCoversEveryReference`（判据面=常量引用）完全看不见它们 ⇒ 前端
>    `EventKind` 缺条 ⇒ 该帧与会话页落 unknown 桶。修法：本仓自有类型单源为
>    `events.Kind*` 常量 + `Owned()`（`All()` = 上游区 + 自有区），realrun 六处
>    发布点改用常量；并补 `TestVocabCoversBrainRegionTypes`——读
>    `service/content` 的 `brainRegionOf`（消费侧声明面），有而词表没有即红。
>    词表 85 → 90 条，`eventkinds.ts` 随之重生成。
>    **教训**：判据面选「常量引用」时，任何走裸字符串的生产者都天然隐身；
>    要补的第二判据必须落在**另一条面**（消费侧声明表），而不是把同一条判据放宽。

---

## Task 12: 收尾门禁与批次登记

**Files:**
- Modify: `BATCHES.md`（批次五百一十行状态）
- Modify: `docs/pkgcov.baseline.tsv`（新包登记）

- [ ] **Step 1: 全量门禁（成对跑）**

```bash
cd /Users/zhangyi/my_project/bianque
CGO_ENABLED=0 go build ./...
make architecture-check
make event-gen
make event-check
make web-test
make web-lint
make console-build
make pkgcov-check
make ci-gate-parity-check
make makefile-refs-check
```

Expected: 全 0 退出。`pkgcov-check` 若报「新包低于 70%」→ 补测试；若报「基线缺条目」→

```bash
make pkgcov-baseline   # 只登记新包，不许手改阈值
```

- [ ] **Step 2: 前端类型端到端确认**

```bash
cd /Users/zhangyi/my_project/bianque/web
npx tsc --noEmit -p tsconfig.json 2>&1 | head -20
```
Expected: 0 错。（若报 `Property 'tool' does not exist`，说明 Task 9 的映射写错。）

- [ ] **Step 3: 批次登记**

`BATCHES.md` 里批次五百一十行末列从「已提交（设计稿，待评审）」改为：

```
已提交（P1 契约层：7 类事件类型化 + event-gen/event-check 双门禁；P2 快照/reducer、P3 组件拆分待续）
```

并在该行追加：`P1 实绩：internal/engine/events（kinds+payload）、idl/session.thrift 7 struct、web types/eventkinds.ts（生成）+ types/events.ts + runtime/normalize.ts（手写）、event-check 进 ci-verify（门禁 24→25 道）`。

- [ ] **Step 4: 提交**

```bash
git add BATCHES.md docs/pkgcov.baseline.tsv
git commit -m 'chore(batch): 批次五百一十 P1 契约层收口（批次五百一十）'
```

---

## Self-Review 记录

**Spec 覆盖（P1 范围）**：§4.1 IDL 形态 → Task 4；§4.2 生成物与穷尽性 → Task 3/9（穷尽性按批增长而非全量 mapped type，理由写在 Task 9 注释）；§4.3 生产者归口 → Task 5/6/7/8/11；§4.4 未知类型 → Task 10（unknown 桶）。

**与 spec 的偏差（已在此定案，执行时不要再改）**：
1. `cmd/bq-eventgen` → `internal/tooling/eventgen` + `go run ./cmd/tool event-gen`。`cmd/` 已于批次三百五十六收拢成族门面（`cmd/tool` 分发），新平铺 `package main` 违背该收拢。
2. `web/src/types/api/eventkinds.ts` → `web/src/types/eventkinds.ts`。`tscodegen.Check` 会把 `types/api/` 下非 ts-gen 产物判成「IDL 之外的手写件」并让 `go test` 变红。
3. 事件词表规模 = **85**（上游常量并集），不是既有 `EVENT_TYPES` 的 40——那 40 条是一份独立手写词表，P1 不动它（P3 删）。
4. P1 迁 **7** 类（含 `reasoning_delta`）：它与 `text_delta` 由同一个发布点按 kind 分派，只迁一半会在该处留两套写法。
5. `EventEnvelope.v`（schema 版本）不在 P1：它随快照端点（P2）才有消费者，现在加等于给一个没人读的字段。

**类型一致性**：`events.Event` 由 Task 5 定义、Task 6/7/8 消费；`Publisher.PubEvent` 由 Task 6 定义、Task 7/8 消费；`EventPayloads`/`TypedKind` 由 Task 9 定义、Task 10 消费；`EVENT_KINDS`/`EventKind` 由 Task 3 生成、Task 9/10 消费。命名逐处核对一致。
