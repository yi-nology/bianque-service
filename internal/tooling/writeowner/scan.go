package writeowner

// 写点扫描：把 Go 源码里的 GORM 写调用翻译成 (表, 列, 包) 三元组。
//
// 扫描面只取 internal/ 子树（仓根无 internal/ 时退化为整个 root）：本仓生产代码全
// 在那里，仓根的 data-*/bin/web 等目录是运行时与前端产物，扫进来只会制造噪声与
// 假红（同 fmt-check 的教训：gofmt -l . 曾扫进离线模块缓存里故意语法错误的测试数据
// 而使门禁恒红）。

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	ekiterrors "github.com/oekit/pkg/errors"
)

// ScanWrites 扫描 root 下的 internal/ 子树（root 内无 internal/ 时退化为整个 root）。
func ScanWrites(root, modelDir string) (*Scan, error) {
	tables, err := LoadTableMap(modelDir)
	if err != nil {
		return nil, err
	}
	scan := &Scan{}
	dirs := []string{root}
	if st, serr := os.Stat(filepath.Join(root, "internal")); serr == nil && st.IsDir() {
		dirs = []string{filepath.Join(root, "internal")}
	}
	for _, dir := range dirs {
		walkErr := filepath.WalkDir(dir, func(path string, d fs.DirEntry, werr error) error {
			if werr != nil {
				return werr
			}
			if d.IsDir() {
				if skipDir(root, path, d.Name()) {
					return fs.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(d.Name(), ".go") || strings.HasSuffix(d.Name(), "_test.go") {
				return nil
			}
			rel, rerr := filepath.Rel(root, path)
			if rerr != nil {
				return rerr
			}
			rel = filepath.ToSlash(rel)
			return scanFile(path, pkgOf(rel), rel, tables, scan)
		})
		if walkErr != nil {
			return nil, walkErr
		}
	}
	sort.Slice(scan.Writes, func(i, j int) bool {
		a, b := scan.Writes[i], scan.Writes[j]
		if a.File != b.File {
			return a.File < b.File
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		return a.Column < b.Column
	})
	if scan.Files == 0 {
		return nil, ekiterrors.Newf("扫描面为空（%s 下 0 个非测试 .go 文件）——门禁最安静的失效形态就是「什么都没扫到然后说没问题」", dirs[0])
	}
	return scan, nil
}

// skipDir 跳过非本仓源码（缓存/运行时/前端/生成物/测试数据）。
func skipDir(root, path, name string) bool {
	if path == root {
		return false
	}
	switch name {
	case "node_modules", "web", "bin", "docs", "data", "experts", "knowledge", "tmp", "testdata":
		return true
	}
	if strings.HasPrefix(name, ".") || strings.HasPrefix(name, "data-") {
		return true
	}
	return false
}

// pkgOf 目录即包面（写者粒度是包，不是文件）。
func pkgOf(rel string) string { return filepath.ToSlash(filepath.Dir(rel)) }

// scanFile 解析一个文件，抽出可识别的写点。
func scanFile(path, pkg, rel string, tables map[string]string, scan *Scan) error {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, nil, 0)
	if err != nil {
		return err
	}
	scan.Files++
	line := func(n ast.Node) int { return fset.Position(n.Pos()).Line }
	mapFuncs := collectMapFuncs(file)
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		// 第一遍之一：局部值面（map 变量的列集 / model 变量的类型）。
		//
		// 放在表绑定之前：绑定本身也可能经变量（Model(&row)，row 的声明类型在
		// collectLocals 里推得），两遍共用同一份类型面。
		colVars, colPartial, typeVars := collectLocals(fn, mapFuncs)
		// 第一遍之二：函数内的 model 绑定。
		//
		// 这一步不是锦上添花：「q := db.Model(&model.Session{}).Where(...)」然后
		// 「q.Update("status", to)」是本仓 repo 层状态迁移的**主要写法**（见
		// repo_session.go 的 TransitionSessionStatus）。只认同一条链的扫描器会恰好
		// 漏掉最关键的那几处，而门禁照样全绿——「有牙但不咬」比没牙更糟。
		vars := map[string]string{}
		ambiguous := map[string]bool{}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			as, ok := n.(*ast.AssignStmt)
			if !ok || len(as.Lhs) != 1 || len(as.Rhs) != 1 {
				return true
			}
			id, ok := as.Lhs[0].(*ast.Ident)
			if !ok || id.Name == "_" {
				return true
			}
			t, bound := tableOfExpr(as.Rhs[0], vars, tables, typeVars)
			if !bound {
				return true
			}
			if prev, dup := vars[id.Name]; dup && prev != t {
				// 同名变量先后绑了两张表：不猜，按盲区显形（猜错方向会把违规
				// 归到无辜的包上，那是假红，会把门禁逼成「改判据」而不是「改代码」）。
				ambiguous[id.Name] = true
				delete(vars, id.Name)
				return true
			}
			vars[id.Name] = t
			return true
		})
		// 第二遍：写调用。
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			form := ""
			switch sel.Sel.Name {
			case "Update":
				form = "update"
			case "UpdateColumn":
				form = "update_column"
			case "Updates":
				form = "updates_map"
			default:
				return true
			}
			// 元数过滤（批次五百一十七）：GORM 这三个方法的签名是**固定**的
			// （Update/UpdateColumn 恰两参、Updates 一到两参）。四参的「Update」不可能是
			// GORM——那是别的类型上的同名方法（credentials.Store.Update(ctx, instance,
			// fields, nil) 就是活例）。把它算成「认不出表的盲区」是**噪声**，而盲区清单
			// 一旦有噪声就没人看了——那等于把盲区重新变成不可见。
			if !gormWriteArity(form, len(call.Args)) {
				return true
			}
			scan.WriteCalls++
			if id, ok := sel.X.(*ast.Ident); ok && ambiguous[id.Name] {
				scan.Unresolved = append(scan.Unresolved,
					fmt.Sprintf("%s:%d %s（变量 %s 在同一函数里绑定了两张表，不猜）", rel, line(call), form, id.Name))
				return true
			}
			table, bound := tableOfExpr(sel.X, vars, tables, typeVars)
			if !bound {
				scan.Unresolved = append(scan.Unresolved,
					fmt.Sprintf("%s:%d %s（认不出表：调用链上没有 Model/Table 绑定）", rel, line(call), form))
				return true
			}
			cols, partial, colOK := columnsOf(call, form, colVars, colPartial, mapFuncs)
			if !colOK {
				scan.Unresolved = append(scan.Unresolved,
					fmt.Sprintf("%s:%d %s.%s（认不出列：Updates 传了结构体/非字面量，列静态不可知）", rel, line(call), table, form))
				return true
			}
			if partial {
				scan.Unresolved = append(scan.Unresolved,
					fmt.Sprintf("%s:%d %s.%s（部分：列集合的初始值来自函数调用，实际列可能更多）", rel, line(call), table, form))
			}
			for _, col := range cols {
				scan.Writes = append(scan.Writes, Write{
					Table: table, Column: col, Pkg: pkg, File: rel, Line: line(call), Form: form,
				})
			}
			return true
		})
	}
	return nil
}

// columnsOf 从写调用里取列名。
//
//   - ok=false    认不出（盲区显形）；
//   - partial=true 认出了一**部分**列（变量初始值来自函数调用）：已认出的列照样登记
//     ——否则关键写点又退回盲区——同时显形「可能不全」。
//
// 三种实参形态都认：map 字面量（原样）、局部 map 变量（列集=字面量键 ∪ 后续
// x["k"]=... 的键，见 collectLocals）、以及本文件内「单 return map 字面量」的 helper。
func columnsOf(call *ast.CallExpr, form string, colVars map[string][]string, colPartial map[string]bool,
	mapFuncs map[string][]string) (cols []string, partial, ok bool) {
	if len(call.Args) == 0 {
		return nil, false, false
	}
	if form != "updates_map" {
		if lit, isLit := call.Args[0].(*ast.BasicLit); isLit && lit.Kind == token.STRING {
			return []string{strings.Trim(lit.Value, quoteChars)}, false, true
		}
		return nil, false, false
	}
	arg := call.Args[0]
	if keys, isMap := mapLiteralKeys(arg); isMap {
		return keys, false, true
	}
	switch t := arg.(type) {
	case *ast.Ident:
		if known := colVars[t.Name]; len(known) > 0 {
			return known, colPartial[t.Name], true
		}
	case *ast.CallExpr:
		if fun, isIdent := t.Fun.(*ast.Ident); isIdent {
			if known := mapFuncs[fun.Name]; len(known) > 0 {
				return known, false, true
			}
		}
	}
	return nil, false, false
}

// mapLiteralKeys map 字面量的字符串键（源码顺序、去重保序）。
func mapLiteralKeys(e ast.Expr) ([]string, bool) {
	comp, isComp := e.(*ast.CompositeLit)
	if !isComp {
		return nil, false
	}
	if _, isMap := comp.Type.(*ast.MapType); !isMap {
		return nil, false
	}
	var keys []string
	seen := map[string]bool{}
	for _, el := range comp.Elts {
		kv, isKV := el.(*ast.KeyValueExpr)
		if !isKV {
			continue
		}
		lit, isLit := kv.Key.(*ast.BasicLit)
		if !isLit || lit.Kind != token.STRING {
			continue
		}
		k := strings.Trim(lit.Value, quoteChars)
		if seen[k] {
			continue
		}
		seen[k] = true
		keys = append(keys, k)
	}
	return keys, len(keys) > 0
}

// collectLocals 收集函数内的**局部值面**（批次五百一十七）。
//
// 返回：变量 → 可能写到的列（并集）／变量 → 列集可能不全／变量 → model 类型名。
//
// # 为什么必须做这一层
//
// 本仓 repo 层的状态迁移有相当一部分写成「先建 map 变量、再按条件补键」：
//
//	ups := map[string]any{"status": to}
//	if to == running { ups["started_at"] = now }
//	q.Updates(ups)
//
// 只认字面量实参的扫描器会把这类写点整段判成盲区——而 bq_session.status /
// bq_approval.status / bq_case_step.status 三个**已登记列**的关键写点恰在这类形态里
// （FinalizeSession / DecideApproval / TransitionStep）。盲区不是「没扫到」，而是
// 「扫到了也不敢认」——对判据来说两者没有区别：列没有约束就是没有约束。
//
// # 取并集而不是「每次必写的列」
//
// 判据问的是「谁**可能**写这一列」，任何一条分支写了就得登记成写者。并集在这一点上
// 是正确口径，不是近似值。
func collectLocals(fn *ast.FuncDecl, mapFuncs map[string][]string) (map[string][]string, map[string]bool, map[string]string) {
	colVars := map[string][]string{}
	colPartial := map[string]bool{}
	typeVars := map[string]string{}
	addCols := func(name string, cols []string) {
		seen := map[string]bool{}
		for _, c := range colVars[name] {
			seen[c] = true
		}
		for _, c := range cols {
			if !seen[c] {
				seen[c] = true
				colVars[name] = append(colVars[name], c)
			}
		}
	}
	// 形参也入类型面：`func AppendAuditLog(..., row *model.AuditLog)` 之后的
	// `tx.Model(row).Update("hash", ...)` 靠它才认得出表（bq_audit_log）。
	recordFields := func(fl *ast.FieldList) {
		if fl == nil {
			return
		}
		for _, f := range fl.List {
			typ, isModel := starModelType(f.Type)
			if !isModel {
				continue
			}
			for _, name := range f.Names {
				typeVars[name.Name] = typ
			}
		}
	}
	recordFields(fn.Type.Params)
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		switch t := n.(type) {
		case *ast.AssignStmt:
			if len(t.Lhs) != 1 {
				return true
			}
			// x["k"] = v —— 往既有 map 变量补一列。
			if idx, isIdx := t.Lhs[0].(*ast.IndexExpr); isIdx {
				id, isID := idx.X.(*ast.Ident)
				lit, isLit := idx.Index.(*ast.BasicLit)
				if isID && isLit && lit.Kind == token.STRING {
					addCols(id.Name, []string{strings.Trim(lit.Value, quoteChars)})
				}
				return true
			}
			id, isID := t.Lhs[0].(*ast.Ident)
			if !isID || id.Name == "_" || len(t.Rhs) != 1 {
				return true
			}
			if keys, isMap := mapLiteralKeys(t.Rhs[0]); isMap {
				addCols(id.Name, keys)
				return true
			}
			if typ, isModel := compositeModelType(t.Rhs[0]); isModel {
				typeVars[id.Name] = typ
				return true
			}
			if callExpr, isCall := t.Rhs[0].(*ast.CallExpr); isCall {
				// 列集合由 helper 构造（finalColumns 这类「列定义单源」写法）：helper 是
				// 「单 return map 字面量」就把它认下来；否则标记 partial——已认出的列
				// （含后续 x["k"]=... 补进来的）照样登记，同时显形「可能不全」。
				if fun, isIdent := callExpr.Fun.(*ast.Ident); isIdent {
					if keys := mapFuncs[fun.Name]; len(keys) > 0 {
						addCols(id.Name, keys)
						return true
					}
				}
				colPartial[id.Name] = true
			}
		case *ast.DeclStmt:
			gen, isGen := t.Decl.(*ast.GenDecl)
			if !isGen || gen.Tok != token.VAR {
				return true
			}
			for _, spec := range gen.Specs {
				vs, isVS := spec.(*ast.ValueSpec)
				if !isVS {
					continue
				}
				if typ, isModel := typeOfModelExpr(vs.Type); isModel {
					for _, name := range vs.Names {
						typeVars[name.Name] = typ
					}
					continue
				}
				if _, isMap := vs.Type.(*ast.MapType); isMap {
					for _, name := range vs.Names {
						if len(vs.Values) == 1 {
							if keys, isLit := mapLiteralKeys(vs.Values[0]); isLit {
								addCols(name.Name, keys)
								continue
							}
						}
						colPartial[name.Name] = true
					}
				}
			}
		}
		return true
	})
	return colVars, colPartial, typeVars
}

// collectMapFuncs 本文件内「唯一 return 一个 map 字面量」的包级函数 → 列集。
//
// 收口 finalColumns 这类「列定义单源」写法：列的**定义**在 helper 里，写点在调用者
// 里。不认这层，bq_session.status 最关键的写点（终态收敛）恒在盲区。
// 只认「唯一 return + map 字面量」这一种形态——精确、可解释、不会误判。
func collectMapFuncs(file *ast.File) map[string][]string {
	out := map[string][]string{}
	for _, decl := range file.Decls {
		fn, isFn := decl.(*ast.FuncDecl)
		if !isFn || fn.Body == nil {
			continue
		}
		var keys []string
		rets := 0
		literal := true
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			rs, isRet := n.(*ast.ReturnStmt)
			if !isRet {
				return true
			}
			rets++
			if len(rs.Results) != 1 {
				literal = false
				return true
			}
			ks, isLit := mapLiteralKeys(rs.Results[0])
			if !isLit {
				literal = false
				return true
			}
			keys = ks
			return true
		})
		if rets == 1 && literal && len(keys) > 0 {
			out[fn.Name.Name] = keys
		}
	}
	return out
}

// gormWriteArity GORM 写方法的元数契约（理由见调用点：元数不符的多半是同名方法，
// 把它算成盲区是噪声）。
func gormWriteArity(form string, n int) bool {
	switch form {
	case "update", "update_column":
		return n == 2
	case "updates_map":
		return n == 1 || n == 2
	}
	return false
}

// starModelType *model.X / model.X 的 X。
func starModelType(t ast.Expr) (string, bool) {
	if st, isStar := t.(*ast.StarExpr); isStar {
		t = st.X
	}
	return typeOfModelExpr(t)
}

// compositeModelType model.X{...} / &model.X{...} 的 X。
func compositeModelType(e ast.Expr) (string, bool) {
	if un, isUnary := e.(*ast.UnaryExpr); isUnary {
		e = un.X
	}
	comp, isComp := e.(*ast.CompositeLit)
	if !isComp {
		return "", false
	}
	return typeOfModelExpr(comp.Type)
}

// typeOfModelExpr model.X 形态的声明类型 → X（只认 model 包，别的包同名不入账）。
func typeOfModelExpr(t ast.Expr) (string, bool) {
	sel, isSel := t.(*ast.SelectorExpr)
	if !isSel {
		return "", false
	}
	if pkg, isIdent := sel.X.(*ast.Ident); isIdent && pkg.Name == "model" {
		return sel.Sel.Name, true
	}
	return "", false
}

// tableOfExpr 沿调用链回溯 Model(&model.X{}) / Table("bq_x") / 已绑定的变量。
func tableOfExpr(e ast.Expr, vars map[string]string, tables map[string]string, typeVars map[string]string) (string, bool) {
	switch t := e.(type) {
	case *ast.Ident:
		name, ok := vars[t.Name]
		return name, ok
	case *ast.ParenExpr:
		return tableOfExpr(t.X, vars, tables, typeVars)
	case *ast.SelectorExpr:
		return tableOfExpr(t.X, vars, tables, typeVars)
	case *ast.CallExpr:
		switch fun := t.Fun.(type) {
		case *ast.SelectorExpr:
			if len(t.Args) == 1 {
				switch fun.Sel.Name {
				case "Model":
					if typ, ok := modelTypeName(t.Args[0], typeVars); ok {
						table, hit := tables[typ]
						return table, hit
					}
				case "Table":
					if lit, ok := t.Args[0].(*ast.BasicLit); ok && lit.Kind == token.STRING {
						return strings.Trim(lit.Value, quoteChars), true
					}
				}
			}
			return tableOfExpr(fun.X, vars, tables, typeVars)
		case *ast.Ident:
			name, ok := vars[fun.Name]
			return name, ok
		}
	}
	return "", false
}

// modelTypeName 取 &model.X{} / model.X{} 的 X；也认**变量**形态（&row，row 的类型由
// var/:= 声明推得，见 collectLocals）。
//
// 后者不是锦上添花：repo 层的行级写调用常写成
//
//	var row model.SessionInput
//	db.Where(...).First(&row)
//	db.Model(&row).Updates(map[string]any{...})
//
// 只认字面量的话，这一整类写点连**表**都认不出（bq_session_input.status 等列因此恒在
// 盲区）——而这里恰恰是「先读后按主键写」的密集区。
func modelTypeName(e ast.Expr, typeVars map[string]string) (string, bool) {
	if un, isUnary := e.(*ast.UnaryExpr); isUnary {
		e = un.X
	}
	if id, isIdent := e.(*ast.Ident); isIdent {
		typ, hit := typeVars[id.Name]
		return typ, hit
	}
	comp, isComp := e.(*ast.CompositeLit)
	if !isComp {
		return "", false
	}
	return typeOfModelExpr(comp.Type)
}
