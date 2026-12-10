// Package configref 配置参考文档生成器：从 internal/conf 的结构体声明导出
// docs/CONFIG_REFERENCE.md（键 / 类型 / 说明），并提供漂移检查。
//
// 为什么生成而不手写：配置面有 200+ 个键，手写的参考文档必然**漂移**——
// 而漂移的参考文档比没有更坏（照着它配，配出来的键可能已不存在）。
// 文档的价值全在「与代码同源」这件事上。
//
// 为什么走 AST 而不是反射：反射拿不到**字段注释**（说明文字），而说明是
// 参考文档的主要价值。AST 直接读声明处的注释，且能解析跨文件的命名类型
// （Config → LLMConfig / NotifyConfig / MCPServer … 分处三个文件）。
package configref

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"

	ekiterrors "github.com/oekit/pkg/errors"
)

// entry 参考文档里的一行（一个叶子配置键）。
type entry struct {
	path string // 点分全路径（map 元素用 <key> 占位）
	typ  string // 类型源码文本
	doc  string // 说明（声明处注释）
}

// fieldInfo 是从 AST 抽出的一个结构体字段。
type fieldInfo struct {
	yaml    string   // yaml 键（空 = 匿名内联结构体）
	typ     string   // 类型源码文本
	doc     string   // 声明处注释
	astType ast.Expr // 原始类型表达式（展开期递归用）
}

// structInfo 是一个命名结构体类型。
type structInfo struct {
	name   string
	fields []fieldInfo
}

// collectTypes 解析 conf 包的所有非测试文件，收集体带 yaml 标签的结构体类型。
func collectTypes(dir string) (map[string]*structInfo, error) {
	fset := token.NewFileSet()
	types := map[string]*structInfo{}
	// 逐文件解析（不用已弃用的 parser.ParseDir：它不按构建标签归包，
	// 且 Go 1.25 起被 staticcheck 判为 SA1019）。
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, filepath.Join(dir, e.Name()), nil, parser.ParseComments)
		if err != nil {
			return nil, err
		}
		{
			for _, decl := range f.Decls {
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
					si := &structInfo{name: ts.Name.Name}
					for _, fld := range st.Fields.List {
						if fld.Tag == nil {
							continue
						}
						yamlName, _ := structTag(fld.Tag.Value, "yaml")
						if yamlName == "-" {
							continue
						}
						si.fields = append(si.fields, fieldInfo{
							yaml:    yamlName,
							typ:     typeText(fld.Type),
							doc:     docText(fld.Doc, fld.Comment),
							astType: fld.Type,
						})
					}
					types[si.name] = si
				}
			}
		}
	}
	return types, nil
}

// expand 把一个结构体类型展开成叶子键清单。
func expand(si *structInfo, prefix string, types map[string]*structInfo, seen map[string]bool) []entry {
	if si == nil {
		return nil
	}
	key := si.name
	if key == "" {
		key = prefix + ".anon"
	}
	if seen[key] {
		return nil // 自引用类型：停止展开（配置面不该有，但别死循环）
	}
	seen[key] = true
	defer delete(seen, key)

	var out []entry
	for _, f := range si.fields {
		if f.yaml == "" {
			// 匿名内联结构体：路径不增长，字段直接内联。
			if st, ok := f.astType.(*ast.StructType); ok {
				out = append(out, expand(&structInfo{name: key + ".inline", fields: structFields(st)}, prefix, types, seen)...)
			}
			continue
		}
		full := f.yaml
		if prefix != "" {
			full = prefix + "." + f.yaml
		}
		switch t := f.astType.(type) {
		case *ast.StructType:
			out = append(out, expand(&structInfo{name: full, fields: structFields(t)}, full, types, seen)...)
		case *ast.Ident:
			if sub, ok := types[t.Name]; ok {
				out = append(out, expand(sub, full, types, seen)...)
				continue
			}
			out = append(out, entry{path: full, typ: f.typ, doc: f.doc})
		case *ast.StarExpr:
			if id, ok := t.X.(*ast.Ident); ok {
				if sub, ok := types[id.Name]; ok {
					out = append(out, expand(sub, full, types, seen)...)
					continue
				}
			}
			out = append(out, entry{path: full, typ: f.typ, doc: f.doc})
		case *ast.MapType:
			if id, ok := t.Value.(*ast.Ident); ok {
				if sub, ok := types[id.Name]; ok {
					out = append(out, expand(sub, full+".<key>", types, seen)...)
					continue
				}
			}
			out = append(out, entry{path: full, typ: f.typ, doc: f.doc})
		default:
			out = append(out, entry{path: full, typ: f.typ, doc: f.doc})
		}
	}
	return out
}

// structFields 抽取内联结构体的字段（yaml 标签与注释一并带上）。
func structFields(st *ast.StructType) []fieldInfo {
	var out []fieldInfo
	for _, fld := range st.Fields.List {
		if fld.Tag == nil {
			continue
		}
		yamlName, _ := structTag(fld.Tag.Value, "yaml")
		if yamlName == "-" {
			continue
		}
		out = append(out, fieldInfo{
			yaml:    yamlName,
			typ:     typeText(fld.Type),
			doc:     docText(fld.Doc, fld.Comment),
			astType: fld.Type,
		})
	}
	return out
}

// structTag 从结构体标签字面量里取某个键。
func structTag(tag, key string) (string, bool) {
	raw := strings.Trim(tag, "`")
	// 标签形如 `yaml:"a,b" json:"c"`
	for _, part := range splitTag(raw) {
		kv := strings.SplitN(part, ":", 2)
		if len(kv) != 2 {
			continue
		}
		if strings.TrimSpace(kv[0]) != key {
			continue
		}
		v := strings.TrimSpace(kv[1])
		v = strings.Trim(v, `"`)
		if i := strings.Index(v, ","); i >= 0 {
			v = v[:i]
		}
		return v, true
	}
	return "", false
}

// splitTag 按空格切标签（值里的空格已由引号保护，但这里只取 key:value 形态，
// 故用引号感知切分更稳）。
func splitTag(raw string) []string {
	var out []string
	inQuote := false
	start := 0
	for i := 0; i < len(raw); i++ {
		switch raw[i] {
		case '"':
			inQuote = !inQuote
		case ' ':
			if !inQuote {
				out = append(out, raw[start:i])
				start = i + 1
			}
		}
	}
	out = append(out, raw[start:])
	return out
}

// typeText 渲染类型表达式（取源码文本）。
func typeText(t ast.Expr) string {
	switch v := t.(type) {
	case *ast.Ident:
		return v.Name
	case *ast.StarExpr:
		return "*" + typeText(v.X)
	case *ast.SelectorExpr:
		return typeText(v.X) + "." + v.Sel.Name
	case *ast.ArrayType:
		return "[]" + typeText(v.Elt)
	case *ast.MapType:
		return "map[" + typeText(v.Key) + "]" + typeText(v.Value)
	case *ast.StructType:
		return "struct"
	case *ast.InterfaceType:
		return "any"
	default:
		return "?"
	}
}

// docText 取字段注释（多行合并，空行断开）。
func docText(doc *ast.CommentGroup, line *ast.CommentGroup) string {
	g := doc
	if g == nil {
		g = line
	}
	if g == nil {
		return ""
	}
	lines := strings.Split(g.Text(), "\n")
	var kept []string
	for _, l := range lines {
		l = strings.TrimSpace(l)
		if l == "" {
			if len(kept) > 0 {
				break
			}
			continue
		}
		kept = append(kept, l)
	}
	return strings.Join(kept, " ")
}

// Render 生成配置参考文档全文。
func Render(confDir string) (string, error) {
	types, err := collectTypes(confDir)
	if err != nil {
		return "", err
	}
	root, ok := types["Config"]
	if !ok {
		return "", ekiterrors.New("conf 包里找不到 Config 结构体")
	}
	entries := expand(root, "", types, map[string]bool{})
	sort.Slice(entries, func(i, j int) bool { return entries[i].path < entries[j].path })

	var b strings.Builder
	b.WriteString("# 配置参考（自动生成，勿手改）\n\n")
	b.WriteString("> **本文件由 `make config-ref` 从 `internal/conf` 的结构体声明生成。**\n")
	b.WriteString("> 改配置面 = 改结构体 → 重跑生成器；手改本文件会被 `make config-ref-check` 判为漂移。\n")
	b.WriteString(">\n")
	b.WriteString("> 生成器：`internal/tooling/configref`（AST 读取声明处注释，故说明与代码同源）。\n")
	b.WriteString("> 未在此列出的键**会被拒载**（顶层配置严格模式：未知键启动即失败）。\n\n")
	fmt.Fprintf(&b, "共 %d 个配置键。\n\n", len(entries))

	// 按一级分段分组。
	groups := map[string][]entry{}
	var order []string
	for _, e := range entries {
		sec := e.path
		if i := strings.Index(e.path, "."); i > 0 {
			sec = e.path[:i]
		}
		if _, ok := groups[sec]; !ok {
			order = append(order, sec)
		}
		groups[sec] = append(groups[sec], e)
	}
	sort.Strings(order)
	for _, sec := range order {
		b.WriteString("## " + sec + "\n\n")
		b.WriteString("| 键 | 类型 | 说明 |\n|---|---|---|\n")
		for _, e := range groups[sec] {
			fmt.Fprintf(&b, "| `%s` | `%s` | %s |\n", e.path, e.typ, escapeCell(e.doc))
		}
		b.WriteString("\n")
	}
	return b.String(), nil
}

// escapeCell 转义表格单元格里的竖线与换行。
func escapeCell(s string) string {
	s = strings.ReplaceAll(s, "|", "\\|")
	return strings.TrimSpace(s)
}

// WriteOrCheck 写出文档；check=true 时只比对不落盘，返回是否有漂移。
func WriteOrCheck(confDir, outPath string, check bool) (bool, error) {
	want, err := Render(confDir)
	if err != nil {
		return false, err
	}
	if check {
		got, err := os.ReadFile(outPath)
		if err != nil {
			return true, nil // 文档不存在 = 漂移
		}
		return string(got) != want, nil
	}
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return false, err
	}
	if err := os.WriteFile(outPath, []byte(want), 0o644); err != nil {
		return false, err
	}
	return false, nil
}
