package events_test

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/engine/events"
)

var fset = token.NewFileSet()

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
	out, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "github.com/oagentkit/goagent-kernel").Output()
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
		f, perr := parser.ParseFile(fset, filepath.Join(dir, e.Name()), nil, 0)
		if perr != nil {
			t.Fatalf("解析 %s: %v", e.Name(), perr)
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
				v, uerr := strconv.Unquote(lit.Value)
				if uerr != nil {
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

// 本仓自有事件类型（上游 eventbus 无常量）——发布点必须用这些常量，不许裸字符串。
func TestOwnedKindsShape(t *testing.T) {
	if len(events.Owned()) == 0 {
		t.Fatal("自有事件类型为空（判据面为空 = 假门禁）")
	}
	registered := map[string]bool{}
	for _, k := range events.All() {
		registered[k] = true
	}
	for _, k := range events.Owned() {
		if !registered[k] {
			t.Fatalf("自有事件类型 %q 未进 All()（前端 EventKind 会缺这条）", k)
		}
		if k != strings.ToLower(k) || strings.ContainsAny(k, " -") {
			t.Fatalf("自有事件类型不是 lower_snake_case：%q", k)
		}
	}
}

// TestVocabCoversBrainRegionTypes：service/content 的 brainRegionOf 是「事件类型 →
// 解剖位」的声明面——它是**消费侧**的事件类型清单。清单里有而词表没有 ⇒ 前端
// EventKind 缺这条 ⇒ 该事件在会话页落 unknown 桶、解剖位映射也跟着假。
//
// 为什么必须读这张表：真缺陷就是这么漏的——execution_error/execution_result 由
// executors.RealRun 以**裸字符串**发布，既不引用 eventbus.Event<Name>，也不在任何
// 常量处出现，TestVocabCoversEveryReference 完全看不见它们（批次五百一十实测）。
func TestVocabCoversBrainRegionTypes(t *testing.T) {
	root := repoRoot(t)
	path := filepath.Join(root, "internal", "service", "content", "brain_svc.go")
	f, err := parser.ParseFile(fset, path, nil, 0)
	if err != nil {
		t.Fatalf("解析 %s: %v", path, err)
	}
	keys := stringMapKeys(t, f, "brainRegionOf")
	if len(keys) == 0 {
		t.Fatal("brainRegionOf 未解析到任何键（判据面为空 = 假门禁）")
	}
	registered := map[string]bool{}
	for _, k := range events.All() {
		registered[k] = true
	}
	var missing []string
	for _, k := range keys {
		if !registered[k] {
			missing = append(missing, k)
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		t.Fatalf("brainRegionOf 声明了但词表未登记的事件类型（前端会落 unknown 桶）：\n  %s", strings.Join(missing, "\n  "))
	}
}

// stringMapKeys 取文件顶层 var <name> = map[string]string{...} 的全部字符串键。
func stringMapKeys(t *testing.T, f *ast.File, name string) []string {
	t.Helper()
	var keys []string
	ast.Inspect(f, func(n ast.Node) bool {
		vs, ok := n.(*ast.ValueSpec)
		if !ok {
			return true
		}
		for i, id := range vs.Names {
			if id.Name != name || i >= len(vs.Values) {
				continue
			}
			cl, ok := vs.Values[i].(*ast.CompositeLit)
			if !ok {
				continue
			}
			for _, el := range cl.Elts {
				kv, ok := el.(*ast.KeyValueExpr)
				if !ok {
					continue
				}
				lit, ok := kv.Key.(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					continue
				}
				if v, uerr := strconv.Unquote(lit.Value); uerr == nil {
					keys = append(keys, v)
				}
			}
		}
		return true
	})
	sort.Strings(keys)
	return keys
}
