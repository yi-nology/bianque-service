// Package guardcheck 是三条「低成本防回归门禁」的判定实现（批次三百七十二，
// 台账 §4.6 的 P2 / P2-b / P2-c 打包一批）。三条共享同一套 AST/文本扫描基础设施。
//
// # ① 锁纪律（P2）
//
// 事故本体（PLUGIN_CONTAINER_SPEC.md §2.5，e2e P8/P9 实弹：skills/mode、MCP 启停
// 全部 -m5 超时）：**跨服务共享互斥** + 「inventory 持本锁调注入回调（reload/Resync）」
// ⇒ **同锁自锁死锁**。批次五十三裁定撤销共享、恢复各服务独立锁。
//
// 三条规则分别对应事故的三个成因面：
//
//	shared-mutex-injection    —— 把互斥锁当形参注入（共享互斥的**唯一实现形态**）。
//	                          判定面 = 任何函数的 `*sync.Mutex` / `*sync.RWMutex` 形参。
//	mutex-reentry             —— 持 `recv.mu` 锁期间调用**同类型**方法，而后者取同一把锁。
//	                          Go 的 sync.Mutex 不可重入 ⇒ 这类形状**必是死锁**（确定性结论，
//	                          不是启发式）。判定面 = 同一包内的方法调用图。
//	lock-callback-undeclared  —— 服务层「持锁调注入回调」必须逐点声明该回调不重入本锁
//	                          （`// lock-callback: safe <理由>`）。这条是**盘点纪律**的机器化：
//	                          AGENTS.md 记的教训是「新增写路径先盘点锁内回调」，而人工盘点
//	                          必然随人员流动失效。
//
// 为什么「持锁调注入回调」本身不当判据面：实测该形态全仓 14 处，其中大半是
// 时钟/拨号/事件发射这类叶子缝（now / dialFn / events），机器无法区分「会重入的回调」
// 与「叶子回调」⇒ 判据面必须落在**可判定的结构面**上（共享注入 / 同锁重入），
// 剩下的跨服务面用**声明**兜（机器只验「有没有写、理由非空」，语义由人评审）。
//
// # ② 迁移兼容（P2-b）
//
// 每笔新迁移必须兼容 N-1 二进制，否则滚动升级期间旧副本写入即炸。
// 判据面 = 仓内自有 DDL（`.Exec`/`.Raw` 的字符串字面量），禁：
// `DROP COLUMN` / `ALTER COLUMN … TYPE` / `ADD COLUMN … NOT NULL` 无默认。
// 例外须显式声明 `// ddl: breaking-ok <理由>`（裁定「老版本不再支持」时用）。
//
// # ⑥ 链声明版本面（批次四百一十五，spec 2026-10-22 §5.9）
//
// 工作流编排已换代到 **v3 图模型**（nodes+edges）。v2 树模型包链在**装载期会被
// 自动迁移**成图（internal/agents/packs_load.go）——所以新写一个 v2 chain.yaml
// **不会报错**，它会被兜底迁移。
//
// 兜底是安全网，不是目标：包作者按 v2 写，能力面（变量池 / 节点级错误策略 /
// node_id 事件留痕）拿不到自己预期的语义（v2 无变量池、路径寻址随插删漂）。
// ⇒ 仓内**可提交**的 chain.yaml 必须是 v3（version ≥ 3）。
//
// 判据面 = 仓内可提交的 chain.yaml。运行时目录（experts/，内容单源在上游仓
// bianque-hub，同步进来的是扩展包）**不在判据面内**——它们的 v2 由装载期自动
// 迁移兜住；本仓只对自己的 seed 声明立纪律。
//
// # ③ 文档命令可执行（P2-c）
//
// runbook 教用户敲不存在的命令 = 事故现场的第一个动作就失败。判据面 = **用户照着敲
// 的文档**（runbook 类 + README + DEPLOY），抽 `bianque <subcmd>` 与
// `bianque tool <subcmd>`，核对**已注册**的子命令集。
//
// 注册集**从代码解析**（不另立清单，否则两个真相源）：
//   - 一级：`main.go` 的 `os.Args[1] == "<name>"`；
//   - 二级：`internal/tooling/tooling.go` 的 tools 表。
//
// 判据面为何只取「用户照着敲的文档」：设计稿/研究稿里出现的 `bianque lease`、
// `bianque acp`、`bianque runner` 是**组件名与设想**，不是用户会敲的命令（实测三个
// 都在设计/研究类文档里，且都不在注册集上）⇒ 全 docs 扫 = 假红机器（§8.16 的教训：
// 「文档端点门禁无牙」）。
package guardcheck

import (
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	ekiterrors "github.com/oekit/pkg/errors"

	"gopkg.in/yaml.v3"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/tooling/repolayout"
	"git.enjoye.top/enjoydream/bianque/tools/catalog"
	"git.enjoye.top/enjoydream/bianque/tools/manifest"
)

// 六条规则的规则号。
const (
	// RuleSharedMutex：互斥锁作为形参注入（共享互斥的唯一实现形态）。
	RuleSharedMutex = "shared-mutex-injection"
	// RuleMutexReentry：同类型同锁重入（Go 互斥不可重入 ⇒ 必是死锁）。
	RuleMutexReentry = "mutex-reentry"
	// RuleLockCallback：服务层持锁调注入回调未声明安全性。
	RuleLockCallback = "lock-callback-undeclared"
	// RuleBreakingDDL：破坏性 DDL 未声明。
	RuleBreakingDDL = "breaking-ddl"
	// RuleUnknownCommand：runbook 里的命令未注册。
	RuleUnknownCommand = "unknown-runbook-command"
	// RuleChainSpecV3：仓内链声明（chain.yaml）不是 v3 图模型。
	RuleChainSpecV3 = "chain-spec-v3"
	// RuleToolNameBare：工具名判据拿**暴露名**（server.裸名）与**裸名**直接比较。
	RuleToolNameBare = "tool-name-bare-compare"
)

// 三个声明标签（豁免必须写理由，空标签不算声明——否则「为什么安全」无人可查）。
const (
	TagSharedLock   = "shared-lock: ok"
	TagLockCallback = "lock-callback: safe"
	TagBreakingDDL  = "ddl: breaking-ok"
)

// Violation 是一条门禁违反。
type Violation struct {
	// File 是相对仓根的文件路径。
	File string
	// Line 是行号（1 起）。
	Line int
	// Rule 是规则号。
	Rule string
	// Msg 是人读说明（必须可操作：说清缺什么、怎么补）。
	Msg string
}

func (v Violation) String() string {
	return fmt.Sprintf("%s:%d [%s] %s", v.File, v.Line, v.Rule, v.Msg)
}

// Report 是一次扫描的结论。
type Report struct {
	// Violations 是全部违反（空 = 通过）。
	Violations []Violation
	// Scanned 是各规则实际检查到的面大小（用于「判据面退化成永不报警」的自查）。
	Scanned map[string]int
	// Files 是本次扫描的 Go 文件数（让 Scanned 的 0 读作「无候选」而不是「没在跑」）。
	Files int
}

// Check 扫描仓内，返回违反六条规则的位置。root 须是仓根（含 go.mod）。
func Check(root string) (Report, error) {
	rep := Report{Scanned: map[string]int{}}

	files, err := parseTree(root, ".")
	if err != nil {
		return rep, ekiterrors.Wrap(err, "解析仓内 Go 源")
	}

	rep.Files = len(files)

	// ① 共享互斥注入
	checkSharedMutex(files, &rep)
	// ② 同锁重入
	checkMutexReentry(files, &rep)
	// ③ 服务层持锁调注入回调（声明纪律）
	checkLockCallback(files, &rep)
	// ④ 破坏性 DDL
	checkBreakingDDL(files, &rep)
	// ⑤ runbook 命令可执行性
	if err := checkRunbookCommands(root, &rep); err != nil {
		return rep, err
	}
	// ⑥ 链声明版本面（仓内 chain.yaml 必须是 v3 图模型）
	if err := checkChainSpecVersion(root, &rep); err != nil {
		return rep, err
	}
	// ⑦ 工具名判据面（暴露名 vs 裸名）
	checkToolNameBare(files, &rep)

	sort.Slice(rep.Violations, func(i, j int) bool {
		if rep.Violations[i].File != rep.Violations[j].File {
			return rep.Violations[i].File < rep.Violations[j].File
		}
		if rep.Violations[i].Line != rep.Violations[j].Line {
			return rep.Violations[i].Line < rep.Violations[j].Line
		}
		return rep.Violations[i].Rule < rep.Violations[j].Rule
	})
	return rep, nil
}

// parsedFile 是已解析的源文件（保留相对路径、包名与 FileSet）。
type parsedFile struct {
	rel  string
	file *ast.File
	pkg  string
	fset *token.FileSet
}

// parseTree 递归解析 root 下 relDir 目录的全部非测试 .go 文件。
//
// 排除面：前端目录与离线依赖缓存（.gomodcache-mavis / .gocache-mavis）——它们既不是
// 本仓源码，也含**故意语法错误**的第三方测试数据（gofmt 门禁曾因此恒红，AGENTS.md 记）。
func parseTree(root, relDir string) ([]parsedFile, error) {
	dir := filepath.Join(root, relDir)
	var out []parsedFile
	err := filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			base := filepath.Base(p)
			switch base {
			case ".git", "web", "node_modules", ".gomodcache-mavis", ".gocache-mavis", "experts", "knowledge":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		fset := token.NewFileSet()
		f, perr := parser.ParseFile(fset, p, nil, parser.ParseComments)
		if perr != nil {
			// 语法错误的文件跳过（本仓若有，将由 go build/vet 门禁负责报错）。
			return nil
		}
		rel, rerr := filepath.Rel(root, p)
		if rerr != nil {
			return rerr
		}
		out = append(out, parsedFile{rel: filepath.ToSlash(rel), file: f, pkg: f.Name.Name, fset: fset})
		return nil
	})
	return out, err
}

// ── 规则 ①：共享互斥注入 ────────────────────────────────────────────────

// checkSharedMutex：任何把互斥锁当形参接收的函数 = 共享互斥的实现形态。
//
// 为什么这条能挡住事故：共享互斥的**唯一实现形态**就是把同一把锁传进两个服务
// （构造器形参 / 注入函数形参）。今天全仓 0 处（批次五十三撤销共享后各服务独立锁），
// 这条门禁把该裁定锁死。
func checkSharedMutex(files []parsedFile, rep *Report) {
	for _, pf := range files {
		for _, decl := range pf.file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Type.Params == nil {
				continue
			}
			var lockParams []string
			for _, p := range fn.Type.Params.List {
				if isMutexType(p.Type) {
					for _, n := range p.Names {
						lockParams = append(lockParams, n.Name)
					}
				}
			}
			if len(lockParams) == 0 {
				continue
			}
			rep.Scanned[RuleSharedMutex]++
			if _, ok := declTag(fn, pf.file, TagSharedLock); ok {
				continue
			}
			rep.Violations = append(rep.Violations, Violation{
				File: pf.rel,
				Line: pf.fset.Position(fn.Pos()).Line,
				Rule: RuleSharedMutex,
				Msg: fmt.Sprintf("函数 %s 把互斥锁当形参接收（%s）——共享互斥 + 「持本锁调注入回调」"+
					"= 同锁自锁死锁（PLUGIN_CONTAINER_SPEC §2.5 实弹：e2e P8/P9 全部 -m5 超时；"+
					"批次五十三已裁定撤销共享、恢复各服务独立锁）。请改为服务自持锁；"+
					"若确需共享，须在函数注释里写 `// %s <理由>`", fn.Name.Name,
					strings.Join(lockParams, "/"), TagSharedLock),
			})
		}
	}
}

// isMutexType 类型表达式是否为 *sync.Mutex / *sync.RWMutex（含值形态）。
func isMutexType(expr ast.Expr) bool {
	switch t := expr.(type) {
	case *ast.StarExpr:
		return isMutexType(t.X)
	case *ast.SelectorExpr:
		x, ok := t.X.(*ast.Ident)
		if !ok || x.Name != "sync" {
			return false
		}
		return t.Sel.Name == "Mutex" || t.Sel.Name == "RWMutex"
	}
	return false
}

// ── 规则 ②：同锁重入 ────────────────────────────────────────────────────

// methodInfo 是同一类型上一个方法的锁/调用画像。
type methodInfo struct {
	// locks 是该方法会取的锁字段（字段名 → true）。
	locks map[string]bool
	// inLockCalls 是**持锁期间**调用的同类型方法名（方法名 → true）。
	inLockCalls map[string]bool
	// lockField 是持锁字段名（用于报错）。
	lockField string
}

// checkMutexReentry：持 `recv.mu` 期间调用同类型方法，而后者取同一把锁 ⇒ 死锁。
//
// Go 的 sync.Mutex 不可重入 ⇒ 这不是启发式，是**确定性结论**（一旦走到就是死锁）。
// 判定需要锁区间追踪（Lock/Unlock 位置 + defer 的解锁在函数返回处发生）——
// 早期探针漏掉 defer 语义时得出过「全仓 0 命中」的错结论。
func checkMutexReentry(files []parsedFile, rep *Report) {
	// 类型 → 互斥字段（按「包目录 + 类型名」索引，避免跨包同名类型串味）
	typeKey := func(dir, name string) string { return dir + "|" + name }
	mutexFields := map[string]map[string]bool{}
	for _, pf := range files {
		for _, decl := range pf.file.Decls {
			gd, ok := decl.(*ast.GenDecl)
			if !ok || gd.Tok != token.TYPE {
				continue
			}
			for _, spec := range gd.Specs {
				ts, ok := spec.(*ast.TypeSpec)
				if !ok {
					continue
				}
				st, ok := ts.Type.(*ast.StructType)
				if !ok {
					continue
				}
				m := map[string]bool{}
				for _, fld := range st.Fields.List {
					if len(fld.Names) == 0 {
						continue
					}
					if isMutexType(fld.Type) {
						m[fld.Names[0].Name] = true
					}
				}
				if len(m) > 0 {
					mutexFields[typeKey(path.Dir(pf.rel), ts.Name.Name)] = m
				}
			}
		}
	}

	// 类型 → 方法画像
	mIdx := map[string]map[string]*methodInfo{}
	mFile := map[string]map[string]string{} // 类型 → 方法 → 文件
	mLine := map[string]map[string]int{}
	for _, pf := range files {
		for _, decl := range pf.file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil || fn.Recv == nil || len(fn.Recv.List) == 0 {
				continue
			}
			recvType, recvName := receiverOf(fn)
			if recvType == "" {
				continue
			}
			key := typeKey(path.Dir(pf.rel), recvType)
			if _, ok := mutexFields[key]; !ok {
				continue
			}
			mi := analyzeLocks(fn, recvName, mutexFields[key])
			if mIdx[key] == nil {
				mIdx[key] = map[string]*methodInfo{}
				mFile[key] = map[string]string{}
				mLine[key] = map[string]int{}
			}
			mIdx[key][fn.Name.Name] = mi
			mFile[key][fn.Name.Name] = pf.rel
			mLine[key][fn.Name.Name] = pf.fset.Position(fn.Pos()).Line
		}
	}

	for key, ms := range mIdx {
		for mname, mi := range ms {
			for callee := range mi.inLockCalls {
				ci, ok := ms[callee]
				if !ok {
					continue
				}
				if !ci.locks[mi.lockField] {
					continue
				}
				rep.Scanned[RuleMutexReentry]++
				rep.Violations = append(rep.Violations, Violation{
					File: mFile[key][mname],
					Line: mLine[key][mname],
					Rule: RuleMutexReentry,
					Msg: fmt.Sprintf("方法 %s 持 %s 锁期间调用 %s，而 %s 会取同一把锁——"+
						"sync.Mutex 不可重入，走到即死锁。请让 %s 不取该锁，或把 %s 移出锁区",
						mname, mi.lockField, callee, callee, callee, callee),
				})
			}
		}
	}
}

// receiverOf 取方法的接收者类型名与接收者变量名。
func receiverOf(fn *ast.FuncDecl) (string, string) {
	if fn.Recv == nil || len(fn.Recv.List) == 0 {
		return "", ""
	}
	var recvType string
	switch rt := fn.Recv.List[0].Type.(type) {
	case *ast.StarExpr:
		if id, ok := rt.X.(*ast.Ident); ok {
			recvType = id.Name
		}
	case *ast.Ident:
		recvType = rt.Name
	}
	recvName := ""
	if len(fn.Recv.List[0].Names) > 0 {
		recvName = fn.Recv.List[0].Names[0].Name
	}
	return recvType, recvName
}

// analyzeLocks 分析一个方法：取哪些锁、持锁期间调了哪些同类型方法。
//
// 锁区间追踪的关键：**defer recv.mu.Unlock() 的解锁发生在函数返回处**，不是语句处
// （早期探针把 defer 当普通 Unlock 处理，锁深度在 defer 处就归零 ⇒ 漏判一片）。
func analyzeLocks(fn *ast.FuncDecl, recvName string, mutexFields map[string]bool) *methodInfo {
	mi := &methodInfo{locks: map[string]bool{}, inLockCalls: map[string]bool{}}

	// 异步区间：`go mm.m()` 与 `go func(){ ... }()` 里的调用在**别的 goroutine** 上跑，
	// 不构成同锁重入（浏览器面 gcLoop 即此形态：`go mm.gcLoop()` 在新 goroutine 上
	// 阻塞等锁，主 goroutine 照常释放 ⇒ 无死锁）。
	type posRange struct{ from, to token.Pos }
	var asyncRanges []posRange
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		gs, ok := n.(*ast.GoStmt)
		if !ok {
			return true
		}
		asyncRanges = append(asyncRanges, posRange{gs.Call.Pos(), gs.Call.End()})
		return true
	})

	// defer recv.mu.Unlock() 的调用位置集合（其解锁在函数返回处）
	deferUnlocks := map[token.Pos]bool{}
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		d, ok := n.(*ast.DeferStmt)
		if !ok {
			return true
		}
		call, ok := d.Call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		if call.Sel.Name != "Unlock" && call.Sel.Name != "RUnlock" {
			return true
		}
		inner, ok := call.X.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		if id, ok := inner.X.(*ast.Ident); ok && id.Name == recvName && mutexFields[inner.Sel.Name] {
			deferUnlocks[d.Call.Pos()] = true
		}
		return true
	})

	type ev struct {
		pos  token.Pos
		kind string // lock / unlock / call
		name string
	}
	var evs []ev
	inAsyncRange := func(p token.Pos) bool {
		for _, r := range asyncRanges {
			if p >= r.from && p <= r.to {
				return true
			}
		}
		return false
	}
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		// recv.mu.Lock() / recv.mu.Unlock()
		if inner, ok := sel.X.(*ast.SelectorExpr); ok {
			if id, ok := inner.X.(*ast.Ident); ok && id.Name == recvName && mutexFields[inner.Sel.Name] {
				switch sel.Sel.Name {
				case "Lock", "RLock":
					mi.locks[inner.Sel.Name] = true
					if mi.lockField == "" {
						mi.lockField = inner.Sel.Name
					}
					evs = append(evs, ev{call.Pos(), "lock", inner.Sel.Name})
				case "Unlock", "RUnlock":
					if deferUnlocks[call.Pos()] {
						return true // defer 的解锁在函数返回处（下面补一条尾事件）
					}
					evs = append(evs, ev{call.Pos(), "unlock", inner.Sel.Name})
				}
			}
			return true
		}
		// recv.other()（异步区间内的调用跳过：go 语句另起 goroutine）
		if x, ok := sel.X.(*ast.Ident); ok && x.Name == recvName {
			if inAsyncRange(call.Pos()) {
				return true
			}
			evs = append(evs, ev{call.Pos(), "call", sel.Sel.Name})
		}
		return true
	})
	// defer 解锁 ⇒ 锁区间延到函数尾
	for pos := range deferUnlocks {
		_ = pos
	}
	if len(deferUnlocks) > 0 {
		evs = append(evs, ev{fn.Body.End(), "unlock", mi.lockField})
	}

	sort.Slice(evs, func(i, j int) bool { return evs[i].pos < evs[j].pos })
	depth := 0
	for _, e := range evs {
		switch e.kind {
		case "lock":
			depth++
		case "unlock":
			if depth > 0 {
				depth--
			}
		case "call":
			if depth > 0 {
				mi.inLockCalls[e.name] = true
			}
		}
	}
	return mi
}

// ── 规则 ③：服务层持锁调注入回调须声明 ──────────────────────────────────

// checkLockCallback：服务层「持锁调注入回调」必须逐点声明该回调不重入本锁。
//
// 范围只取**服务层**（internal/service/）：跨服务回调在组合根装配，是重入风险面；
// 其他层同类缝是时钟/拨号/事件发射等叶子回调（机器判不出差别，只会制造噪声）。
func checkLockCallback(files []parsedFile, rep *Report) {
	// **按包索引**结构体（类型可能定义在同包的另一个文件——inventory/settings 都是
	// 「结构体在 svc 文件、方法在分域文件」形态；只查本文件会整包漏检）。
	pkgMutex := map[string]map[string]map[string]bool{}     // 包 → 类型 → 互斥字段
	pkgCallbacks := map[string]map[string]map[string]bool{} // 包 → 类型 → 函数字段（回调缝）
	for _, pf := range files {
		if !strings.HasPrefix(pf.rel, "internal/service/") {
			continue
		}
		pkg := path.Dir(pf.rel)
		for _, decl := range pf.file.Decls {
			gd, ok := decl.(*ast.GenDecl)
			if !ok || gd.Tok != token.TYPE {
				continue
			}
			for _, spec := range gd.Specs {
				ts, ok := spec.(*ast.TypeSpec)
				if !ok {
					continue
				}
				st, ok := ts.Type.(*ast.StructType)
				if !ok {
					continue
				}
				mx := map[string]bool{}
				seams := map[string]bool{}
				for _, fld := range st.Fields.List {
					if len(fld.Names) == 0 {
						continue
					}
					if isMutexType(fld.Type) {
						mx[fld.Names[0].Name] = true
					}
					if _, ok := fld.Type.(*ast.FuncType); ok {
						seams[fld.Names[0].Name] = true
					}
				}
				if pkgMutex[pkg] == nil {
					pkgMutex[pkg] = map[string]map[string]bool{}
					pkgCallbacks[pkg] = map[string]map[string]bool{}
				}
				if len(mx) > 0 {
					pkgMutex[pkg][ts.Name.Name] = mx
				}
				if len(seams) > 0 {
					pkgCallbacks[pkg][ts.Name.Name] = seams
				}
			}
		}
	}

	for _, pf := range files {
		if !strings.HasPrefix(pf.rel, "internal/service/") {
			continue
		}
		pkg := path.Dir(pf.rel)
		for _, decl := range pf.file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil || fn.Recv == nil {
				continue
			}
			recvType, recvName := receiverOf(fn)
			if recvType == "" {
				continue
			}
			seams := pkgCallbacks[pkg][recvType]
			if len(seams) == 0 {
				continue
			}
			mutexes := pkgMutex[pkg][recvType]
			if len(mutexes) == 0 {
				continue
			}
			mi := analyzeLocks(fn, recvName, mutexes)
			if len(mi.inLockCalls) == 0 {
				continue
			}
			// 持锁期间调的同类型方法里，若调的是**注入回调字段**，则须声明
			var heldSeams []string
			for name := range mi.inLockCalls {
				if seams[name] {
					heldSeams = append(heldSeams, name)
				}
			}
			if len(heldSeams) == 0 {
				continue
			}
			sort.Strings(heldSeams)
			rep.Scanned[RuleLockCallback]++
			if _, ok := declTag(fn, pf.file, TagLockCallback); ok {
				continue
			}
			rep.Violations = append(rep.Violations, Violation{
				File: pf.rel,
				Line: pf.fset.Position(fn.Pos()).Line,
				Rule: RuleLockCallback,
				Msg: fmt.Sprintf("方法 %s 持 %s 锁期间调用注入回调（%s）却未声明安全性——"+
					"「持本锁调注入回调」是自锁死锁的经典形态（PLUGIN_CONTAINER_SPEC §2.5）。"+
					"请在调用点注释里写 `// %s <理由>`（写明该回调为何不重入本锁）",
					fn.Name.Name, mi.lockField, strings.Join(heldSeams, "/"), TagLockCallback),
			})
		}
	}
}

// ── 规则 ④：破坏性 DDL ──────────────────────────────────────────────────

// ddlBreaking 是破坏性 DDL 的判据（大小写不敏感）。
//
//	ADD COLUMN … NOT NULL 无 DEFAULT —— 旧二进制 INSERT 即炸（无默认值可省）
//	ALTER COLUMN … TYPE                —— 旧二进制的旧值类型不再兼容
//	DROP COLUMN                         —— 旧二进制仍写该列即炸
var ddlBreaking = []struct {
	pattern *regexp.Regexp
	desc    string
}{
	{regexp.MustCompile(`(?i)\bDROP\s+COLUMN\b`), "DROP COLUMN"},
	{regexp.MustCompile(`(?i)\bALTER\s+(COLUMN\s+\S+\s+TYPE|\S+\s+TYPE)\b`), "ALTER … TYPE"},
	{regexp.MustCompile(`(?i)\bADD\s+(COLUMN\s+)?[^,;]*?\bNOT\s+NULL\b`), "ADD COLUMN … NOT NULL"},
}

// checkBreakingDDL：仓内自有 DDL（`.Exec`/`.Raw` 的字符串字面量）里的破坏性迁移。
func checkBreakingDDL(files []parsedFile, rep *Report) {
	for _, pf := range files {
		for _, decl := range pf.file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				if sel.Sel.Name != "Exec" && sel.Sel.Name != "Raw" {
					return true
				}
				for _, a := range call.Args {
					lit, ok := a.(*ast.BasicLit)
					if !ok || lit.Kind != token.STRING {
						continue
					}
					sql := lit.Value
					for _, rule := range ddlBreaking {
						if !rule.pattern.MatchString(sql) {
							continue
						}
						// ADD COLUMN … NOT NULL 带 DEFAULT 则兼容旧二进制，不算破坏
						if rule.desc == "ADD COLUMN … NOT NULL" && regexp.MustCompile(`(?i)\bDEFAULT\b`).MatchString(sql) {
							continue
						}
						rep.Scanned[RuleBreakingDDL]++
						if _, ok := declTag(fn, pf.file, TagBreakingDDL); ok {
							continue
						}
						rep.Violations = append(rep.Violations, Violation{
							File: pf.rel,
							Line: pf.fset.Position(call.Pos()).Line,
							Rule: RuleBreakingDDL,
							Msg: fmt.Sprintf("迁移含破坏性 DDL（%s）——每笔迁移必须兼容 N-1 二进制，"+
								"否则滚动升级期间旧副本写入即炸。若确为「老版本不再支持」的裁定项，"+
								"请在函数注释里写 `// %s <理由>`", rule.desc, TagBreakingDDL),
						})
					}
				}
				return true
			})
		}
	}
}

// ── 规则 ⑤：runbook 命令可执行性 ────────────────────────────────────────

// runbookDocs 是**用户照着敲的文档**集合（判据面）：runbook 类 + 入门 README/DEPLOY。
//
// 为何不扫全部 docs：设计稿/研究稿里的 `bianque lease`、`bianque acp`、`bianque runner`
// 是组件名与设想（实测三者都在设计/研究类文档且都不在注册集上）⇒ 全扫即假红机器。
var runbookDocs = []string{
	"README.md",
	"DEPLOY.md",
	"docs/README.md",
}

// runbookGlob 是 runbook 类文档的文件名模式。
const runbookGlob = "*RUNBOOK*.md"

// cmdPattern 抽文档里的 `bianque <subcmd>`（一级）。
var cmdPattern = regexp.MustCompile(`\bbianque ([a-z][a-z-]*)`)

// toolCmdPattern 抽文档里的 `bianque tool <subcmd>`（二级）。
var toolCmdPattern = regexp.MustCompile(`\bbianque tool ([a-z][a-z-]*)`)

// checkRunbookCommands：runbook 里的命令必须在 main.go / tooling.go 已注册。
func checkRunbookCommands(root string, rep *Report) error {
	registered, err := registeredCommands(root)
	if err != nil {
		return err
	}
	toolSubs, err := registeredToolCommands(root)
	if err != nil {
		return err
	}

	docs, err := runbookFiles(root)
	if err != nil {
		return err
	}
	for _, rel := range docs {
		data, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			return err
		}
		for i, line := range strings.Split(string(data), "\n") {
			for _, m := range cmdPattern.FindAllStringSubmatch(line, -1) {
				sub := m[1]
				if sub == "tool" {
					continue // 二级另判
				}
				rep.Scanned[RuleUnknownCommand]++
				if registered[sub] {
					continue
				}
				rep.Violations = append(rep.Violations, Violation{
					File: rel,
					Line: i + 1,
					Rule: RuleUnknownCommand,
					Msg: fmt.Sprintf("文档里的 `bianque %s` 未在 CLI 入口注册（已注册：%s）——"+
						"runbook 教用户敲不存在的命令，事故现场第一个动作就失败",
						sub, strings.Join(sortedKeys(registered), " / ")),
				})
			}
			for _, m := range toolCmdPattern.FindAllStringSubmatch(line, -1) {
				sub := m[1]
				rep.Scanned[RuleUnknownCommand]++
				if toolSubs[sub] {
					continue
				}
				rep.Violations = append(rep.Violations, Violation{
					File: rel,
					Line: i + 1,
					Rule: RuleUnknownCommand,
					Msg: fmt.Sprintf("文档里的 `bianque tool %s` 未在 tooling.go 的 tools 表注册"+
						"（已注册：%s）", sub, strings.Join(sortedKeys(toolSubs), " / ")),
				})
			}
		}
	}
	return nil
}

// registeredCommands 从 CLI 入口解析 argv[1] 子命令注册集（**单源**：不另立清单）。
// 入口位置经 repolayout 单源定位（仓根 main.go 或 cmd/bianque/main.go，批 680 布局迁移）。
func registeredCommands(root string) (map[string]bool, error) {
	entry, err := repolayout.MainGo(root)
	if err != nil {
		return nil, err
	}
	f, err := parser.ParseFile(token.NewFileSet(), entry, nil, 0)
	if err != nil {
		return nil, ekiterrors.Wrapf(err, "解析 CLI 入口 %s", entry)
	}
	out := map[string]bool{}
	ast.Inspect(f, func(n ast.Node) bool {
		be, ok := n.(*ast.BinaryExpr)
		if !ok || be.Op != token.EQL {
			return true
		}
		// 形如 os.Args[1] == "name"
		left, ok := be.X.(*ast.IndexExpr)
		if !ok {
			return true
		}
		idx, ok := left.Index.(*ast.BasicLit)
		if !ok || idx.Kind != token.INT || idx.Value != "1" {
			return true
		}
		sel, ok := left.X.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "Args" {
			return true
		}
		lit, ok := be.Y.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return true
		}
		out[strings.Trim(lit.Value, `"`)] = true
		return true
	})
	return out, nil
}

// registeredToolCommands 从 internal/tooling/tooling.go 解析 tools 表的子命令名。
func registeredToolCommands(root string) (map[string]bool, error) {
	p := filepath.Join(root, "internal/tooling/tooling.go")
	f, err := parser.ParseFile(token.NewFileSet(), p, nil, 0)
	if err != nil {
		return nil, ekiterrors.Wrap(err, "解析 tooling.go")
	}
	out := map[string]bool{}
	ast.Inspect(f, func(n ast.Node) bool {
		cl, ok := n.(*ast.CompositeLit)
		if !ok {
			return true
		}
		if len(cl.Elts) == 0 {
			return true
		}
		lit, ok := cl.Elts[0].(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return true
		}
		name := strings.Trim(lit.Value, `"`)
		// tools 表的元素是 {name, desc, run} —— 首元素是子命令名。
		if name == "" || !strings.Contains(name, "-") && !isAlphaWord(name) {
			return true
		}
		out[name] = true
		return true
	})
	return out, nil
}

// isAlphaWord 是否是纯字母/数字/连字符的标识符形态（排除描述文案）。
func isAlphaWord(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		lower := r >= 'a' && r <= 'z'
		digit := r >= '0' && r <= '9'
		if !lower && !digit && r != '-' {
			return false
		}
	}
	return true
}

// runbookFiles 列出判据面文档（runbook 类 + 固定几份）。
func runbookFiles(root string) ([]string, error) {
	var out []string
	for _, rel := range runbookDocs {
		if _, err := os.Stat(filepath.Join(root, rel)); err == nil {
			out = append(out, rel)
		}
	}
	docsDir := filepath.Join(root, "docs")
	entries, err := os.ReadDir(docsDir)
	if err != nil {
		if os.IsNotExist(err) {
			return out, nil
		}
		return nil, err
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if !strings.HasSuffix(name, ".md") {
			continue
		}
		if ok, _ := filepath.Match(runbookGlob, name); ok {
			out = append(out, "docs/"+name)
		}
	}
	sort.Strings(out)
	return out, nil
}

// ── 链声明版本面（规则 ⑥）────────────────────────────────────────────────

// chainSpecSkipDirs 链声明扫描时跳过的目录（见包注释规则 ⑥ 的判据面说明）。
var chainSpecSkipDirs = map[string]bool{
	".git": true, "node_modules": true, "experts": true, "_trash": true,
	"data": true, "dist": true, "vendor": true,
}

// chainSpecFiles 仓内可提交的 chain.yaml（相对路径，排序）。
func chainSpecFiles(root string) ([]string, error) {
	var out []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			base := d.Name()
			if base == "." {
				return nil
			}
			if chainSpecSkipDirs[base] || strings.HasPrefix(base, "data-e2e-") || strings.HasPrefix(base, ".gomodcache") {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Name() == "chain.yaml" {
			if rel, rerr := filepath.Rel(root, p); rerr == nil {
				out = append(out, rel)
			}
		}
		return nil
	})
	sort.Strings(out)
	return out, err
}

// checkChainSpecVersion 仓内 chain.yaml 必须是 v3 图模型（version ≥ 3）。
//
// 解析失败不在本规则判据面内（YAML 坏了归包校验/装载期 fail-fast 报）——
// 本规则只判**版本面**。
func checkChainSpecVersion(root string, rep *Report) error {
	files, err := chainSpecFiles(root)
	if err != nil {
		return err
	}
	for _, rel := range files {
		raw, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			continue
		}
		var doc struct {
			Version int `yaml:"version"`
		}
		if err := yaml.Unmarshal(raw, &doc); err != nil {
			continue
		}
		if doc.Version < agents.GraphVersion {
			rep.Violations = append(rep.Violations, Violation{
				File: rel, Line: 1, Rule: "chain-spec-v3",
				Msg: fmt.Sprintf("链声明必须是 v3 图模型（version ≥ %d），当前 version=%d——v2 树模型虽在装载期被自动迁移兜住，但拿不到变量池/节点级错误策略/node_id 留痕", agents.GraphVersion, doc.Version),
			})
		}
	}
	rep.Scanned[RuleChainSpecV3] = len(files)
	return nil
}

// ── 声明标签解析 ─────────────────────────────────────────────────────────

// declTag 查函数上的声明标签（文档注释或函数体内注释），返回理由。
//
// 空理由不算声明——否则「为什么安全」无人可查，标签退化成免死金牌。
func declTag(fn *ast.FuncDecl, file *ast.File, tag string) (string, bool) {
	scan := func(g *ast.CommentGroup) (string, bool) {
		if g == nil {
			return "", false
		}
		for _, c := range g.List {
			text := strings.TrimSpace(strings.TrimPrefix(c.Text, "//"))
			if !strings.HasPrefix(text, tag) {
				continue
			}
			reason := strings.TrimSpace(strings.TrimPrefix(text, tag))
			if reason == "" {
				return "", false
			}
			return reason, true
		}
		return "", false
	}
	if reason, ok := scan(fn.Doc); ok {
		return reason, true
	}
	for _, g := range file.Comments {
		if g.Pos() >= fn.Pos() && g.End() <= fn.End() {
			if reason, ok := scan(g); ok {
				return reason, true
			}
		}
	}
	return "", false
}

// sortedKeys 排序后的键列表（报错信息用，顺序稳定 ⇒ 输出可比对）。
func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// findRepoRoot 从 start 向上找含 go.mod 的目录。
func findRepoRoot(start string) (string, error) {
	dir, err := filepath.Abs(start)
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", ekiterrors.Newf("从 %s 向上找不到 go.mod（请用 --root 指定仓根）", start)
		}
		dir = parent
	}
}

// Main 是命令行入口（`go run ./cmd/tool guard-check`）：0=通过，1=有缺口。
func Main(args []string) int {
	fs := flag.NewFlagSet("guard-check", flag.ContinueOnError)
	root := fs.String("root", "", "仓根目录（默认从当前目录向上找 go.mod）")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	repoRoot := *root
	if repoRoot == "" {
		var err error
		repoRoot, err = findRepoRoot(".")
		if err != nil {
			fmt.Fprintln(os.Stderr, "guard-check:", err)
			return 2
		}
	}
	rep, err := Check(repoRoot)
	if err != nil {
		fmt.Fprintln(os.Stderr, "guard-check:", err)
		return 2
	}
	if len(rep.Violations) == 0 {
		fmt.Printf("guard-check: 通过（%s）\n", scannedSummary(rep))
		return 0
	}
	fmt.Fprintf(os.Stderr, "guard-check: %d 处纪律缺口\n", len(rep.Violations))
	for _, v := range rep.Violations {
		fmt.Fprintln(os.Stderr, "  "+v.String())
	}
	return 1
}

// scannedSummary 汇总各规则检查面大小（自查：判据面退化成 0 就是永不报警）。
func scannedSummary(rep Report) string {
	parts := make([]string, 0, len(rep.Scanned)+1)
	parts = append(parts, fmt.Sprintf("files=%d", rep.Files))
	for _, r := range []string{RuleSharedMutex, RuleMutexReentry, RuleLockCallback, RuleBreakingDDL, RuleUnknownCommand, RuleChainSpecV3, RuleToolNameBare} {
		parts = append(parts, fmt.Sprintf("%s=%d", r, rep.Scanned[r]))
	}
	return strings.Join(parts, " ")
}

// ── 规则 ⑦：工具名判据不得拿暴露名当裸名用 ─────────────────────────────

// checkToolNameBare：MCP 工具的**暴露名**（server + "." + 裸名）与**裸名**
// 直接比较。
//
// ⭐ 为什么这条能挡住事故（批次四百五十六实弹）：mcpkit v0.9.0 起
// `tool.Info().Name` 是**暴露名**，而裸名只存在于配置面/授予面 ⇒ 两者直接比
// **永不成立** ⇒ 判据静默失效（不报错、闸门照过）。实测三处破口：
//
//	· 编排面直调的工具定位 ⇒ 恒「工具不可用」；
//	· 链模板工具存在性校验 ⇒ 恒报「工具不存在」；
//	· 变更类工具被动词启发式判成只读（动词段被 server 前缀粘住）
//	  ⇒ **重试守卫放行** ⇒ 已执行过的破坏性命令被再跑一遍（安全面）。
//
// ⭐ 判据面：二元比较（== / !=）一侧是**工具名表达式**
// （`toolName(...)` 调用，或 `x.Info(...).Name` 选择器），另一侧是
// ① 裸标识符，或 ② **MCP 工具的裸名字面量**（取自 tools/manifest 真实注册面）。
//
// ⭐ 平台自建工具（`use_skill` 等，**不在** manifest 里）用字面量比较**合法**
// ——它们没有 server 命名空间，暴露名就是裸名。
func checkToolNameBare(files []parsedFile, rep *Report) {
	rawNames := manifestRawToolNames()
	for _, pf := range files {
		ast.Inspect(pf.file, func(n ast.Node) bool {
			bin, ok := n.(*ast.BinaryExpr)
			if !ok || (bin.Op != token.EQL && bin.Op != token.NEQ) {
				return true
			}
			leftTool, rightTool := isToolNameExpr(bin.X), isToolNameExpr(bin.Y)
			if leftTool == rightTool {
				return true // 两侧都是（或都不是）工具名表达式：同名比较，合法
			}
			other := bin.X
			if leftTool {
				other = bin.Y
			}
			rep.Scanned[RuleToolNameBare]++
			switch o := other.(type) {
			case *ast.Ident:
				if o.Name == "_" {
					return true
				}
				rep.Violations = append(rep.Violations, Violation{
					File: pf.rel,
					Line: pf.fset.Position(bin.Pos()).Line,
					Rule: RuleToolNameBare,
					Msg: fmt.Sprintf("工具名判据把暴露名与裸名变量 %q 直接比较——暴露名带 server 命名空间"+
						"（server.裸名）⇒ 永不成立 ⇒ 判据静默失效（编排面直调恒「工具不可用」、"+
						"变更类工具被判成只读 ⇒ 重试守卫放行）。请经判据面："+
						"mcpclient.ToolNameMatches(暴露名, 裸名) / mcpclient.RawToolName(暴露名) / "+
						"按 server 精确比较", o.Name),
				})
			case *ast.BasicLit:
				if o.Kind != token.STRING {
					return true
				}
				val := strings.Trim(o.Value, "`\"")
				if val == "" || !rawNames[val] {
					return true // 空串比较合法；非 MCP 工具名（平台自建工具）合法
				}
				rep.Violations = append(rep.Violations, Violation{
					File: pf.rel,
					Line: pf.fset.Position(bin.Pos()).Line,
					Rule: RuleToolNameBare,
					Msg: fmt.Sprintf("工具名判据把暴露名与 MCP 工具裸名 %q 直接比较——暴露名是 %q"+
						"（server.裸名）⇒ 永不成立 ⇒ 判据静默失效。请经判据面："+
						"mcpclient.ToolNameMatches / mcpclient.RawToolName / 按 server 精确比较",
						val, val),
				})
			case *ast.CallExpr:
				if isApprovedToolNameJudge(o) {
					return true
				}
				rep.Violations = append(rep.Violations, Violation{
					File: pf.rel,
					Line: pf.fset.Position(bin.Pos()).Line,
					Rule: RuleToolNameBare,
					Msg: "工具名判据把暴露名与一个非判据面的调用结果直接比较——暴露名与裸名不可直接比。" +
						"请经判据面：mcpclient.ToolNameMatches / mcpclient.RawToolName / 按 server 精确比较",
				})
			}
			return true
		})
	}
}

// isToolNameExpr 表达式是否为「工具名表达式」。
//
// 两种形态：① `toolName(x)` 调用（runner 包的取名助手）；② `x.Info(...).Name`
// 选择器（任何直接取 Info().Name 的写法）。
func isToolNameExpr(e ast.Expr) bool {
	switch v := e.(type) {
	case *ast.CallExpr:
		if id, ok := v.Fun.(*ast.Ident); ok && id.Name == "toolName" {
			return true
		}
	case *ast.SelectorExpr:
		if v.Sel.Name != "Name" {
			return false
		}
		// x.Info(...).Name：选择器挂在调用结果上
		if call, ok := v.X.(*ast.CallExpr); ok {
			if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Info" {
				return true
			}
		}
	}
	return false
}

// isApprovedToolNameJudge 调用是否为「工具名判据面」（经它比较即合法）。
func isApprovedToolNameJudge(call *ast.CallExpr) bool {
	switch fn := call.Fun.(type) {
	case *ast.Ident:
		return fn.Name == "toolIsRaw" || fn.Name == "ToolNameMatches" || fn.Name == "RawToolName"
	case *ast.SelectorExpr:
		return fn.Sel.Name == "ToolNameMatches" || fn.Sel.Name == "RawToolName"
	}
	return false
}

// manifestRawToolNames 平台内 MCP server 的**真实注册工具名**集合（裸名面）。
//
// 来源 = tools/catalog（server 清单）+ tools/manifest（进程内注册表，零子进程），
// 与 packlint 的「实际工具面」同一手 ⇒ 不另立真相源。
//
// ⚠️ 平台自建工具（use_skill / script_validate / search_knowledge…）**不在**其中
// ——它们没有 server 命名空间，暴露名即裸名 ⇒ 用字面量比较合法。
func manifestRawToolNames() map[string]bool {
	out := map[string]bool{}
	for _, spec := range catalog.All() {
		for _, t := range manifest.Tools(spec.Name) {
			out[t.Name] = true
		}
	}
	return out
}
