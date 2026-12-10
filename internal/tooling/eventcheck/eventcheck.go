// Package eventcheck 是「裸事件载荷字面量」门禁（批次五百一十）。
//
// 判什么：在 internal/engine/events 之外，任何以 map[string]any / map[string]interface{}
// 复合字面量充当事件载荷的地方——
//   - p.Pub(...) / p.Publish(...) / p.PublishEvent(...) 的实参
//   - eventbus.Event{ Payload: map[string]any{...} }
//
// 为什么必须 AST 而不是 grep：载荷字面量跨多行、键值里含引号与花括号
// （实弹在案：正则判据对多行字面量会变成永不命中的假门禁）。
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

	ekiterrors "github.com/oekit/pkg/errors"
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
			return nil, ekiterrors.Newf("第 %d 行格式错误（应为 路径<TAB>计数<TAB>理由）: %q", i+1, line)
		}
		n, err := strconv.Atoi(strings.TrimSpace(parts[1]))
		if err != nil || n < 1 {
			return nil, ekiterrors.Newf("第 %d 行计数非法: %q", i+1, parts[1])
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
	root := fs.String("root", ".", "扫描根目录（仓根；测试用临时树）")
	list := fs.Bool("list", false, "打印当前各处裸载荷计数（生成登记用）")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	files, err := collect(*root)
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
		// 登记清单缺失不能当成「没有豁免」而放行：那会让门禁在换机器/漏提交时静默失效。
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
