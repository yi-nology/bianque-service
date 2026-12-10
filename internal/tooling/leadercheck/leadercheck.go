// Package leadercheck 是**控制面 leader 门覆盖检查**门禁（台账 §4.6 P1-b）。
//
// # 为什么要有这道门
//
// 多副本下，「对同一份库做同一件事」的后台作业必须只让 leader 跑——
// 否则重复清扫、重复外发、**重复烧 LLM 钱**（批次三百六十落地 `internal/leader/`）。
// 门本身落地了（`background.go` 的 `cpGate.IsLeader(ctx)`），但**当时没有任何机制
// 保证后来新增的后台循环会记得套门**：
//
//   - 套门靠人工记得 ⇒ 新循环忘套 = 多副本重复跑全局作业，**静默复发**；
//   - 套错门（给每副本作业套门）同样有害 —— 非 leader 副本的 SSE 收不到他副本事件、
//     其编排的会话永不归档，**门本身制造空洞**（docs/CONTROL_PLANE_LEADER.md 原文）。
//
// 两种失败都���「看起来正常」，只有门禁能拦。
//
// # 判据（对 background.go 的 AST 判定）
//
// 每个 `app.GoBackground("<name>", …)` 注册必须满足：
//
//  1. **必须声明作用域**：注册处紧邻的注释块里含 `scope:leader` / `scope:replica` /
//     `scope:mixed` 之一。漏声明即红——**这是本门禁的主 teeth**：
//     它把「靠人记得」变成「漏了即红」，新增循环必须显式表态。
//  2. `scope:leader` / `scope:mixed` ⇒ 循环体内**必须**出现 `IsLeader(...)` 调用，
//     否则红（声明了全局却没套门 = 重复跑）。
//  3. `scope:replica` ⇒ 循环体内**不得**出现 `IsLeader(...)`，否则红
//     （给每副本作业套门 = 制造空洞，见上文）。
//  4. `scope:leader` / `scope:mixed` 的循环体必须**内联在注册处**（函数字面量），
//     否则红——函数体不在眼前就**无法校验守卫**，等于把判据降级成「没人看它红」。
//
// # 为什么判据源在代码里而不是另立一张表
//
// 声明写在注册处的注释里 ⇒ **不可能与代码漂移**（注释和调用在同一处、同一次改动）。
// 若另立一张「作用域对照表」，那张表与代码就是**两个真相源**，
// 而门禁只能保证「表与代码一致」——**表漏登记一个新循环时，
// 门禁会以为一切正常**（除非门禁额外要求「代码里每个循环都得在表里」，
// 那正是「漏登记即红」，等于把注释的强约束白送出去）。
//
// 分类的**理由**（为什么这个循环是全局的/是每副本的）写在 `docs/CONTROL_PLANE_LEADER.md`，
// 本包只管**声明与代码的一致性**，不管理由的正确性。
//
// # 为什么放在 internal/tooling（而不是 scripts/check-*.sh）
//
// `make check` 的 cover-gate 跑 `go test ./internal/...` ⇒ 放在本包即**自动进主门禁**，
// 不依赖「有人记得跑那条脚本」。仓根 package main 的测试**不进 make check**
// （只有 race 目标跑 `./...`，而本机 CGO_ENABLED=0 下 race 跑不了）——
// 门禁放在那儿等于**本机永不执行**。
package leadercheck

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	ekiterrors "github.com/oekit/pkg/errors"

	"git.enjoye.top/enjoydream/bianque/internal/tooling/repolayout"
)

// 作用域三值。
const (
	// ScopeLeader 全局作业：必须套 leader 门。
	ScopeLeader = "leader"
	// ScopeReplica 每副本作业：不得套 leader 门（套了会制造空洞）。
	ScopeReplica = "replica"
	// ScopeMixed 混合作业：同一循环内既有全局作业也有每副本作业，
	// 门控落在**操作级**（全局那半套门、每副本那半不套）。
	ScopeMixed = "mixed"
)

// scopeRe 声明标记。取**最后一个**匹配：声明行紧邻注册处，
// 而紧邻的注释块里可能还含**上一个**注册残留的声明（同块相邻注释会合并成一组）。
//
// 刻意匹配**任意**词而非只匹配合法三值：这样 `scope:global`（拼错/自造值）
// 会被判成「非法声明」而不是「未声明」——两种错误的修法不同，提示也必须不同。
var scopeRe = regexp.MustCompile(`scope:([A-Za-z_][A-Za-z0-9_]*)`)

// Registration 一个后台循环的注册事实（从 AST 读出的，不含任何猜测）。
type Registration struct {
	Name string // 注册名（GoBackground 的第一参）
	Line int    // 注册所在行（1 基）
	// Scope 声明的作用域；空 = 未声明。
	Scope string
	// HasLeaderGuard 循环体内是否出现 IsLeader(...) 调用。
	HasLeaderGuard bool
	// Inline 循环体是否内联在注册处（函数字面量）。非内联 ⇒ 无法校验守卫。
	Inline bool
	// DeclScope 声明行里读到的作用域原文（未声明时为空）。
	DeclScope string
}

// ParseFile 解析一个 Go 源文件，取出全部 `app.GoBackground(…)` 注册事实。
//
// 只判 `GoBackground` 这个方法名——本仓的后台循环注册面只有 bootstrap.App 的这一个入口，
// 判据因此**与包名解耦**（换 bootstrap 实现也不用改门禁）。
func ParseFile(path string) ([]Registration, error) {
	src, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, path, src, parser.ParseComments)
	if err != nil {
		return nil, ekiterrors.Wrapf(err, "解析 %s 失败", path)
	}
	// 注释组：按源码顺序（f.Comments 即有序），每组记结束位置与文本。
	type group struct {
		end  token.Pos
		text string
	}
	var groups []group
	for _, g := range f.Comments {
		groups = append(groups, group{end: g.End(), text: commentText(g)})
	}

	var out []Registration
	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		// 同函数内的局部闭包表（`sweep := func(...) {...}`）——守卫常落在**被调用的闭包**里
		// （门控在操作级：全局那半套门在闭包里，注册处的内联体只是转调它）。
		closures := collectClosures(fn.Body)
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || sel.Sel == nil || sel.Sel.Name != "GoBackground" {
				return true
			}
			reg := Registration{Line: fset.Position(call.Pos()).Line}
			if len(call.Args) > 0 {
				if lit, ok := call.Args[0].(*ast.BasicLit); ok && lit.Kind == token.STRING {
					reg.Name = strings.Trim(lit.Value, `"`)
				}
			}
			// 作用域声明：取**紧邻注册处之前**的最后一个注释块里的最后一个 scope 标记。
			for _, group := range slices.Backward(groups) {
				if group.end < call.Pos() {
					if m := scopeRe.FindAllStringSubmatch(group.text, -1); len(m) > 0 {
						reg.Scope = m[len(m)-1][1]
						reg.DeclScope = m[len(m)-1][0]
					}
					break
				}
			}
			// 循环体：第二参。函数字面量 ⇒ 可扫守卫；方法值 ⇒ 无法校验。
			if len(call.Args) > 1 {
				if lit, ok := call.Args[1].(*ast.FuncLit); ok {
					reg.Inline = true
					reg.HasLeaderGuard = guardFound(lit, closures, map[string]bool{})
				}
			}
			out = append(out, reg)
			return true
		})
	}
	return out, nil
}

// collectClosures 收集函数体内以变量持有的函数字面量（局部闭包表）。
//
// 为什么需要它：门控落在**操作级**时，守卫常在被调用的闭包里
// （如 `sweep := func(ctx){ if !cpGate.IsLeader(ctx) { return }; ... }`，
// 注册处只把 `sweep` 传给出资方）——只看注册处的内联体会**看不穿**，
// 于是真守卫被误判成「缺守卫」（假红），而门禁一旦假红，团队就会绕它。
func collectClosures(body *ast.BlockStmt) map[string]*ast.FuncLit {
	out := map[string]*ast.FuncLit{}
	ast.Inspect(body, func(n ast.Node) bool {
		switch st := n.(type) {
		case *ast.AssignStmt:
			if len(st.Rhs) != 1 || len(st.Lhs) != len(st.Rhs) {
				return true
			}
			lit, ok := st.Rhs[0].(*ast.FuncLit)
			if !ok {
				return true
			}
			if id, ok := st.Lhs[0].(*ast.Ident); ok {
				out[id.Name] = lit
			}
		case *ast.DeclStmt:
			gd, ok := st.Decl.(*ast.GenDecl)
			if !ok || gd.Tok != token.VAR {
				return true
			}
			for _, spec := range gd.Specs {
				vs, ok := spec.(*ast.ValueSpec)
				if !ok || len(vs.Names) != 1 || len(vs.Values) != 1 {
					continue
				}
				lit, ok := vs.Values[0].(*ast.FuncLit)
				if !ok {
					continue
				}
				out[vs.Names[0].Name] = lit
			}
		}
		return true
	})
	return out
}

// guardFound 守卫是否可达：扫函数体本身 + 它引用的同函数局部闭包（传递，带环保护）。
func guardFound(lit *ast.FuncLit, closures map[string]*ast.FuncLit, seen map[string]bool) bool {
	if hasLeaderCall(lit.Body) {
		return true
	}
	for _, id := range referencedIdents(lit.Body) {
		if seen[id] {
			continue
		}
		seen[id] = true
		if sub, ok := closures[id]; ok && guardFound(sub, closures, seen) {
			return true
		}
	}
	return false
}

// referencedIdents 函数体里引用的标识符（去重）。
func referencedIdents(body *ast.BlockStmt) []string {
	seen := map[string]bool{}
	var out []string
	ast.Inspect(body, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok {
			if !seen[id.Name] {
				seen[id.Name] = true
				out = append(out, id.Name)
			}
		}
		return true
	})
	return out
}

// hasLeaderCall 函数体内是否出现 `IsLeader(...)` 调用。
func hasLeaderCall(body *ast.BlockStmt) bool {
	found := false
	ast.Inspect(body, func(n ast.Node) bool {
		if found {
			return false
		}
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if ok && sel.Sel != nil && sel.Sel.Name == "IsLeader" {
			found = true
			return false
		}
		return true
	})
	return found
}

// CheckFile 判定一个源文件的后台循环作用域声明是否与代码一致。
//
// 返回违例文案（每条一个，精确到行与循环名）；无违例返回空切片。
func CheckFile(path string) ([]string, error) {
	regs, err := ParseFile(path)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, r := range regs {
		where := fmt.Sprintf("%s:%d", filepath.Base(path), r.Line)
		name := r.Name
		if name == "" {
			out = append(out, fmt.Sprintf("%s: 后台循环注册名不是字符串字面量，门禁无法判定", where))
			continue
		}
		switch r.Scope {
		case "":
			out = append(out, fmt.Sprintf(
				"%s: 后台循环 %q 未声明作用域——加一行注释 `// scope:%s`（leader=全局作业必须套门 / replica=每副本作业不得套门 / mixed=同循环内两者皆有）",
				where, name, ScopeLeader))
		case ScopeLeader, ScopeMixed:
			if !r.Inline {
				out = append(out, fmt.Sprintf(
					"%s: 后台循环 %q 声明 scope:%s，但函数体不在注册处（方法值），门禁无法校验守卫——请把函数体内联到注册处，否则声明形同虚设",
					where, name, r.Scope))
				continue
			}
			if !r.HasLeaderGuard {
				out = append(out, fmt.Sprintf(
					"%s: 后台循环 %q 声明 scope:%s（全局作业），但循环体内没有 IsLeader(...) 守卫——多副本各跑一份 = 重复清扫/重复外发/重复烧 LLM 钱",
					where, name, r.Scope))
			}
		case ScopeReplica:
			if r.Inline && r.HasLeaderGuard {
				out = append(out, fmt.Sprintf(
					"%s: 后台循环 %q 声明 scope:replica（每副本作业），但循环体内有 IsLeader(...) 守卫——给每副本作业套门会制造空洞（非 leader 副本的 SSE 收不到他副本事件、其会话永不归档）",
					where, name))
			}
		default:
			out = append(out, fmt.Sprintf(
				"%s: 后台循环 %q 的作用域声明 %q 非法（合法值：%s / %s / %s）",
				where, name, r.DeclScope, ScopeLeader, ScopeReplica, ScopeMixed))
		}
	}
	return out, nil
}

// CheckRepoRoot 判定后台循环文件的作用域声明（门禁的仓级入口）。
// 文件位置经 repolayout 单源定位（仓根 background.go 或 cmd/bianque/background.go）。
func CheckRepoRoot(root string) ([]string, error) {
	f, err := repolayout.BackgroundGo(root)
	if err != nil {
		return nil, err
	}
	return CheckFile(f)
}

// commentText 注释组文本（去掉注释标记）。
func commentText(g *ast.CommentGroup) string {
	var b strings.Builder
	for _, c := range g.List {
		t := c.Text
		switch {
		case strings.HasPrefix(t, "//"):
			b.WriteString(strings.TrimPrefix(t, "//"))
		case strings.HasPrefix(t, "/*"):
			t = strings.TrimSuffix(strings.TrimPrefix(t, "/*"), "*/")
			b.WriteString(t)
		default:
			b.WriteString(t)
		}
		b.WriteString("\n")
	}
	return b.String()
}
