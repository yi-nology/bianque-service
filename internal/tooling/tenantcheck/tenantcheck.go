// Package tenantcheck 是「租户过滤漏拼」门禁的判定实现（批次三百七十一）。
//
// 为什么要有这个门禁：多租户隔离此前**依赖人记得在查询里拼 team_id**——忘拼一次
// 就是跨租户越权，且没有任何机器能拦住。台账 §3.1 把「多租户数据面隔离」列为
// Top 3 真缺口之一；本门禁是 RLS（纵深防御）的**前置网**：先让「漏拼」在提交前红。
//
// 判据面为什么落在服务层（三条都实测过，见台账 §8.27）：
//   - repo 层不是隔离边界——按 id 的单条操作天然无 WHERE team_id（实测 64 处无
//     过滤），拿 WHERE 谓词当判据会假红一片；
//   - handler 层有大量「授权下沉到服务层」的合法形态（实测 22 处），同样会假红；
//   - **服务层是面向用户的租户读面的汇聚点**：它既拿到 Viewer（授权上下文）、
//     又返回租户数据。这里漏拼才会真的泄漏。
//
// 三条判据：
//  1. tenant-surface-missing-evidence——服务层「带 Viewer 形参 + 返回租户类型」的
//     函数，必须有隔离判定证据：调用已登记的共享判定面 / 查询条件含 team_id /
//     显式声明 `// tenant:iso <理由>`。三者皆无 = 漏拼即红。
//  2. viewer-dropped——带 Viewer 形参却完全不用它（授权上下文被丢弃）= 红。
//  3. shared-surface-missing——登记在册的共享判定面在代码里不存在 = 清单漂移 = 红
//     （一条被静默放宽的登记等于没有登记）。
//
// 真相源纪律：租户类型清单**不另立**——由代码推导（任何含 TeamID 字段的 struct），
// 新增带 TeamID 的模型自动入面；共享判定面清单在本包内单点登记，且每条都要核对
// 代码里真的存在（判据 3），清单不会腐化成永不报警的活规则。
package tenantcheck

import (
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"git.enjoye.top/enjoydream/bianque/internal/tenantpolicy"
)

// 三条判据的规则号（Violation.Rule）。
const (
	// RuleSurfaceMissing：租户读面缺隔离判定证据。
	RuleSurfaceMissing = "tenant-surface-missing-evidence"
	// RuleViewerDropped：收了 Viewer 形参却丢弃不用。
	RuleViewerDropped = "viewer-dropped"
	// RuleSurfaceDrift：登记的共享判定面在代码里不存在。
	RuleSurfaceDrift = "shared-surface-missing"
	// RulePolicyMissing：含 TeamID 字段的模型未在租户策略注册表登记
	// （RLS 纵深防御的覆盖面缺口——该表不受行级安全保护）。
	RulePolicyMissing = "tenant-policy-missing"
	// RulePolicyDrift：策略注册表登记的表在模型面已不存在（登记漂移）。
	RulePolicyDrift = "tenant-policy-drift"
	// RuleTableNameMissing：含 TeamID 的模型没有 TableName() 方法
	//（无法确定它对应哪张表 ⇒ 登记核对会漏掉它）。
	RuleTableNameMissing = "tenant-table-name-missing"
)

// IsoTag 是「隔离在别处完成」的显式声明标签。格式：`// tenant:iso <理由>`——
// 理由必须非空（裸标签等于没声明：谁都不知道隔离在哪一层）。
const IsoTag = "tenant:iso"

// SharedSurface 是一条已登记的**共享隔离判定面**：服务层做跨租户/跨会话判定时
// 必须走这些面，不得各自复制判据（判据面单源，与 AGENTS.md「同一事实只留一处
// 真相源」同纪律）。
//
// 匹配方式 = 调用点的选择器名（Sel.Name）。故 Name 同时是「匹配键」与「存在性
// 核对键」——存在性核对按 Dir 目录内是否真有同名 FuncDecl 判定（判据 3）。
type SharedSurface struct {
	// Dir 是期望所在目录（相对仓根），用于存在性核对。
	Dir string
	// Name 是方法/函数名（按调用点选择器名匹配）。
	Name string
	// Note 说明它为什么是判定面（写给人看的）。
	Note string
}

// sharedSurfaces 是共享隔离判定面的**单点登记处**。
//
// 登记纪律：新增判定面必须登记在此（否则使用它的读面会被判为「无证据」= 红），
// 移除判定面必须同时删登记（否则判据 3 会报漂移 = 红）。两个方向都被门禁盯住。
var sharedSurfaces = []SharedSurface{
	{Dir: "internal/service/identity", Name: "TeamRowsVisible", Note: "列表读面行级团队过滤（全局行恒可见 + 本队行可见）"},
	{Dir: "internal/service/identity", Name: "MineTeamsOf", Note: "取操作者本队 slug 集（可见行的判据来源）"},
	{Dir: "internal/service/identity", Name: "EntryTeamWriteAllowed", Note: "写面团队准入（行归属 vs 操作者本队）"},
	{Dir: "internal/service/identity", Name: "EntryTeamClaimable", Note: "入口面（建改）团队归属校验（含团队存在性）"},
	{Dir: "internal/service/identity", Name: "SlugsOf", Note: "用户本队 slug 集"},
	{Dir: "internal/service/credential", Name: "CredentialVisibleTo", Note: "凭证可见性（admin 全见 / 本队 / 本人 / 匿名仅 global）"},
	{Dir: "internal/service/session", Name: "canView", Note: "会话归属可见判定（属主 / 同队成员 / 活跃分享豁免）"},
	{Dir: "internal/service/session", Name: "CanView", Note: "会话归属可见守卫（handler 各会话读端点调用）"},
	{Dir: "internal/service/session", Name: "CanManage", Note: "会话写操作守卫（属主或 admin；分享只豁免读）"},
	{Dir: "internal/service/session", Name: "CanViewCase", Note: "案例报告可见守卫（按 case_id 定位会话后走 canView）"},
}

// Violation 是一条门禁违反。
type Violation struct {
	// File 是相对仓根的文件路径。
	File string
	// Line 是行号（1 起）。
	Line int
	// Rule 是规则号（三条判据之一）。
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
	// SurfaceCount 是纳入判据的租户读面数量（有 Viewer 形参 + 返回租户类型）。
	SurfaceCount int
	// ViewerFuncCount 是带 Viewer 形参的函数总数（判据 2 的覆盖面）。
	ViewerFuncCount int
	// TenantTableCount 是推导出的租户表数量（判据 4 的覆盖面）。
	TenantTableCount int
}

// Check 扫描仓内服务层租户读面，返回违反三条判据的位置。
//
// root 是仓根目录（须含 internal/model 与 internal/service）。
func Check(root string) (Report, error) {
	modelFiles, err := parseTree(root, "internal/model")
	if err != nil {
		return Report{}, fmt.Errorf("解析 internal/model: %w", err)
	}
	serviceFiles, err := parseTree(root, "internal/service")
	if err != nil {
		return Report{}, fmt.Errorf("解析 internal/service: %w", err)
	}

	// 租户类型由代码推导：任何含 TeamID 字段的 struct 都承载租户维度。
	tenants := tenantTypes(append(append([]parsedFile{}, modelFiles...), serviceFiles...))

	var rep Report

	// 判据 3：登记的共享判定面必须真实存在（清单漂移 = 登记项失效）。
	dirFuncs := map[string]map[string]bool{}
	for _, pf := range serviceFiles {
		dir := path.Dir(pf.rel)
		if dirFuncs[dir] == nil {
			dirFuncs[dir] = map[string]bool{}
		}
		for _, decl := range pf.file.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok {
				dirFuncs[dir][fn.Name.Name] = true
			}
		}
	}
	for _, s := range sharedSurfaces {
		if !dirFuncs[s.Dir][s.Name] {
			rep.Violations = append(rep.Violations, Violation{
				File: s.Dir,
				Rule: RuleSurfaceDrift,
				Msg: fmt.Sprintf("登记的共享判定面 %s（%s）在 %s 下不存在——清单与代码漂移；登记项失效等于没有登记，"+
					"该面被改名/迁走时须同步改 sharedSurfaces 或撤下本行", s.Name, s.Note, s.Dir),
			})
		}
	}

	surfaceNames := map[string]bool{}
	for _, s := range sharedSurfaces {
		surfaceNames[s.Name] = true
	}
	surfaceList := make([]string, 0, len(sharedSurfaces))
	for _, s := range sharedSurfaces {
		surfaceList = append(surfaceList, s.Name)
	}

	for _, pf := range serviceFiles {
		for _, decl := range pf.file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			name, hasViewer := viewerParam(fn)
			if !hasViewer {
				continue
			}
			rep.ViewerFuncCount++

			// 判据 2：授权上下文被丢弃。
			if !usesIdent(fn.Body, name) {
				rep.Violations = append(rep.Violations, Violation{
					File: pf.rel,
					Line: pf.fset.Position(fn.Pos()).Line,
					Rule: RuleViewerDropped,
					Msg: fmt.Sprintf("函数 %s 收了 Viewer 形参 %q 却完全没用——授权上下文被丢弃，"+
						"要么用起来（共享判定面 / team_id 过滤），要么这个形参不该存在", fn.Name.Name, name),
				})
				// **不 continue**：两条判据并列成立时都要报。丢弃授权上下文的函数
				// 同时缺隔离证据时，只报前者会遮蔽后者（红点指向错的地方 = 假红
				// 的经典形态：读者以为「补上 viewer 使用」就够了）。
			}

			// 判据 1：租户读面须有隔离判定证据。
			tenantType, isTenant := tenantReturn(fn, pf.pkg, tenants)
			if !isTenant {
				continue
			}
			rep.SurfaceCount++
			if _, ok := isoEvidence(fn, surfaceNames); ok {
				continue
			}
			if _, ok := isoDecl(fn, pf.file); ok {
				continue
			}
			rep.Violations = append(rep.Violations, Violation{
				File: pf.rel,
				Line: pf.fset.Position(fn.Pos()).Line,
				Rule: RuleSurfaceMissing,
				Msg: fmt.Sprintf("函数 %s 返回租户数据（%s）却无隔离判定证据：未调用共享判定面（%s）、"+
					"查询条件未含 team_id、也未声明 `// %s <理由>`——若隔离确在别处（如 handler 会话守卫），"+
					"请在函数注释里写明隔离点", fn.Name.Name, tenantType, strings.Join(surfaceList, " / "), IsoTag),
			})
		}
	}

	// 判据 4：租户表必须在行级安全策略注册表登记（RLS 纵深防御的覆盖面）。
	//
	// **只报「模型有、登记无」这一个方向**；反方向（登记有、模型无 = 登记漂移）
	// 放在 CheckPolicyDrift —— 那个方向要求「模型集合是全集」（真仓才成立，
	// 合成夹具只是子集 ⇒ 放在一起会假红一片）。
	tables, tviols := tenantTables(modelFiles)
	rep.Violations = append(rep.Violations, tviols...)
	rep.TenantTableCount = len(tables)
	registered := map[string]bool{}
	for _, t := range tenantpolicy.Tables() {
		registered[t] = true
	}
	for _, tt := range tables {
		if !registered[tt.Table] {
			rep.Violations = append(rep.Violations, Violation{
				File: tt.File,
				Line: tt.Line,
				Rule: RulePolicyMissing,
				Msg: fmt.Sprintf("模型 %s（表 %s）含 TeamID 字段但未在 internal/tenantpolicy 策略注册表登记——"+
					"该表不受租户行级安全保护（RLS 是纵深防御：应用层过滤漏拼时本表没有第二道网）；"+
					"请在 tenantpolicy 注册表补一行并选定可见性形状（空串语义逐表不同，别照抄别表的）",
					tt.Type, tt.Table),
			})
		}
	}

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

// CheckPolicyDrift 策略注册表**漂移**方向的反向核对：注册表登记了表，但模型面
// 已没有对应的 TeamID 模型。
//
// ⚠️ **单独成函数**（不并进 Check）：这个方向要求「模型集合是全集」——真仓成立，
// 而合成夹具（测试用的最小仓）只是子集 ⇒ 并进去会对夹具假红一片。
// 真仓门禁（tenantcheck.Main）与真仓测试同时跑两个方向。
func CheckPolicyDrift(root string) ([]Violation, error) {
	modelFiles, err := parseTree(root, "internal/model")
	if err != nil {
		return nil, fmt.Errorf("解析 internal/model: %w", err)
	}
	tables, _ := tenantTables(modelFiles)
	derived := map[string]bool{}
	for _, tt := range tables {
		derived[tt.Table] = true
	}
	var out []Violation
	for _, t := range tenantpolicy.Tables() {
		if !derived[t] {
			out = append(out, Violation{
				File: "internal/tenantpolicy",
				Line: 1,
				Rule: RulePolicyDrift,
				Msg: fmt.Sprintf("策略注册表登记了表 %s，但模型面已没有对应的 TeamID 模型——"+
					"登记漂移（会装一条指向空表的策略，且真表换了名字也不会被拦住）", t),
			})
		}
	}
	return out, nil
}

// parsedFile 是一个已解析的源文件（保留相对路径与包名）。
type parsedFile struct {
	rel  string
	file *ast.File
	pkg  string
	fset *token.FileSet
}

// parseTree 递归解析 root 下 relDir 目录的全部非测试 .go 文件。
func parseTree(root, relDir string) ([]parsedFile, error) {
	dir := filepath.Join(root, relDir)
	if _, err := os.Stat(dir); err != nil {
		return nil, err
	}
	var out []parsedFile
	err := filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		fset := token.NewFileSet()
		f, perr := parser.ParseFile(fset, p, nil, parser.ParseComments)
		if perr != nil {
			return perr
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

// tenantTypes 推导租户类型：按「包名 → 类型名集」索引，判据是结构体含 TeamID 字段。
func tenantTypes(files []parsedFile) map[string]map[string]bool {
	out := map[string]map[string]bool{}
	for _, pf := range files {
		ast.Inspect(pf.file, func(n ast.Node) bool {
			ts, ok := n.(*ast.TypeSpec)
			if !ok {
				return true
			}
			st, ok := ts.Type.(*ast.StructType)
			if !ok {
				return true
			}
			for _, fld := range st.Fields.List {
				if len(fld.Names) > 0 && fld.Names[0].Name == "TeamID" {
					if out[pf.pkg] == nil {
						out[pf.pkg] = map[string]bool{}
					}
					out[pf.pkg][ts.Name.Name] = true
					break
				}
			}
			return true
		})
	}
	return out
}

// tenantTable 一张租户表的推导结果（表名 + 模型位置）。
type tenantTable struct {
	// Table 表名（来自模型的 TableName() 方法）。
	Table string
	// File 模型所在文件（相对仓根）。
	File string
	// Line 模型定义行号。
	Line int
	// Type 模型类型名。
	Type string
}

// tenantTables 推导「含 TeamID 字段的模型 ⇒ 它对应的表」。
//
// 表名来源 = **同文件里 TableName() 方法返回的字符串字面量**（权威源，不猜 gorm 的
// 复数化规则）。没有 TableName() 的租户模型单独报红——否则它会**静默漏出**登记核对
// （一条看不见的缺口 = 没有缺口）。
func tenantTables(files []parsedFile) ([]tenantTable, []Violation) {
	var out []tenantTable
	var viols []Violation
	// TableName() 按**包**汇总（不按文件）——方法与结构体可以分处不同文件
	// （实测：model.Session 的 TableName() 在 event.go，结构体在 session.go）。
	tables := map[string]string{}
	for _, pf := range files {
		for _, decl := range pf.file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Name.Name != "TableName" || fn.Recv == nil || len(fn.Recv.List) == 0 {
				continue
			}
			recv := recvTypeName(fn.Recv.List[0].Type)
			if recv == "" {
				continue
			}
			if lit, ok := returnStringLiteral(fn); ok {
				tables[pf.pkg+"."+recv] = lit
			}
		}
	}
	for _, pf := range files {
		ast.Inspect(pf.file, func(n ast.Node) bool {
			ts, ok := n.(*ast.TypeSpec)
			if !ok {
				return true
			}
			st, ok := ts.Type.(*ast.StructType)
			if !ok {
				return true
			}
			for _, fld := range st.Fields.List {
				if len(fld.Names) == 0 || fld.Names[0].Name != "TeamID" {
					continue
				}
				line := pf.fset.Position(ts.Pos()).Line
				tbl, has := tables[pf.pkg+"."+ts.Name.Name]
				if !has {
					viols = append(viols, Violation{
						File: pf.rel,
						Line: line,
						Rule: RuleTableNameMissing,
						Msg: fmt.Sprintf("模型 %s 含 TeamID 字段却没有 TableName() 方法——"+
							"无法确定它对应哪张表，租户策略登记核对会漏掉它；"+
							"请补 func (%s) TableName() string", ts.Name.Name, ts.Name.Name),
					})
					return true
				}
				out = append(out, tenantTable{
					Table: tbl, File: pf.rel, Line: line, Type: ts.Name.Name,
				})
				return true
			}
			return true
		})
	}
	return out, viols
}

// recvTypeName 取方法接收者的类型名（只认裸名与 *裸名）。
func recvTypeName(expr ast.Expr) string {
	switch t := expr.(type) {
	case *ast.Ident:
		return t.Name
	case *ast.StarExpr:
		if id, ok := t.X.(*ast.Ident); ok {
			return id.Name
		}
	}
	return ""
}

// returnStringLiteral 取函数体里 `return "字面量"` 的字面量值。
func returnStringLiteral(fn *ast.FuncDecl) (string, bool) {
	if fn.Body == nil {
		return "", false
	}
	found := ""
	ok := false
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		ret, isRet := n.(*ast.ReturnStmt)
		if !isRet || len(ret.Results) != 1 {
			return true
		}
		lit, isLit := ret.Results[0].(*ast.BasicLit)
		if !isLit || lit.Kind != token.STRING {
			return true
		}
		if s, err := strconv.Unquote(lit.Value); err == nil {
			found = s
			ok = true
		}
		return true
	})
	return found, ok
}

// mentionsTenant 判定类型表达式是否指向租户类型，返回可读的类型名。
func mentionsTenant(expr ast.Expr, ownPkg string, tenants map[string]map[string]bool) (string, bool) {
	switch t := expr.(type) {
	case *ast.Ident:
		if tenants[ownPkg][t.Name] {
			return ownPkg + "." + t.Name, true
		}
	case *ast.SelectorExpr:
		pkg, ok := t.X.(*ast.Ident)
		if ok && tenants[pkg.Name][t.Sel.Name] {
			return pkg.Name + "." + t.Sel.Name, true
		}
	case *ast.ArrayType:
		return mentionsTenant(t.Elt, ownPkg, tenants)
	case *ast.MapType:
		if s, ok := mentionsTenant(t.Key, ownPkg, tenants); ok {
			return s, true
		}
		return mentionsTenant(t.Value, ownPkg, tenants)
	case *ast.StarExpr:
		return mentionsTenant(t.X, ownPkg, tenants)
	case *ast.Ellipsis:
		return mentionsTenant(t.Elt, ownPkg, tenants)
	}
	return "", false
}

// tenantReturn 返回函数结果类型里的第一个租户类型。
func tenantReturn(fn *ast.FuncDecl, pkg string, tenants map[string]map[string]bool) (string, bool) {
	if fn.Type.Results == nil {
		return "", false
	}
	for _, r := range fn.Type.Results.List {
		if s, ok := mentionsTenant(r.Type, pkg, tenants); ok {
			return s, true
		}
	}
	return "", false
}

// viewerParam 返回函数形参里 Viewer 类型参数的形参名（匿名形参无法判定，返回 false）。
func viewerParam(fn *ast.FuncDecl) (string, bool) {
	if fn.Type.Params == nil {
		return "", false
	}
	for _, p := range fn.Type.Params.List {
		if len(p.Names) == 0 {
			if isViewerType(p.Type) {
				return "", false
			}
			continue
		}
		for _, nm := range p.Names {
			if nm.Name == "_" {
				continue
			}
			if isViewerType(p.Type) {
				return nm.Name, true
			}
		}
	}
	return "", false
}

// isViewerType 判定类型表达式是否为授权上下文（identity.Viewer / service.Viewer）。
func isViewerType(expr ast.Expr) bool {
	switch t := expr.(type) {
	case *ast.SelectorExpr:
		return t.Sel.Name == "Viewer"
	case *ast.Ident:
		return t.Name == "Viewer"
	case *ast.StarExpr:
		return isViewerType(t.X)
	}
	return false
}

// usesIdent 判定函数体内是否引用了该名字（按标识符出现计；遮蔽只会漏判不会误判）。
func usesIdent(body *ast.BlockStmt, name string) bool {
	if name == "" {
		return true
	}
	found := false
	ast.Inspect(body, func(n ast.Node) bool {
		if found {
			return false
		}
		if id, ok := n.(*ast.Ident); ok && id.Name == name {
			found = true
			return false
		}
		return true
	})
	return found
}

// isoEvidence 在函数体里找隔离判定证据：调用共享判定面，或查询条件含 team_id。
func isoEvidence(fn *ast.FuncDecl, surfaceNames map[string]bool) (string, bool) {
	evidence := ""
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		if surfaceNames[sel.Sel.Name] && evidence == "" {
			evidence = "共享判定面 " + sel.Sel.Name
		}
		if sel.Sel.Name == "Where" || sel.Sel.Name == "Raw" {
			for _, a := range call.Args {
				lit, ok := a.(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					continue
				}
				if strings.Contains(lit.Value, "team_id") && evidence == "" {
					evidence = "查询条件含 team_id"
				}
			}
		}
		return true
	})
	return evidence, evidence != ""
}

// isoDecl 查「`// tenant:iso <理由>`」显式声明，返回理由（非空才算数）。
func isoDecl(fn *ast.FuncDecl, file *ast.File) (string, bool) {
	scan := func(g *ast.CommentGroup) (string, bool) {
		if g == nil {
			return "", false
		}
		for _, c := range g.List {
			text := strings.TrimSpace(strings.TrimPrefix(c.Text, "//"))
			if !strings.HasPrefix(text, IsoTag) {
				continue
			}
			reason := strings.TrimSpace(strings.TrimPrefix(text, IsoTag))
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
			return "", fmt.Errorf("从 %s 向上找不到 go.mod（请用 --root 指定仓根）", start)
		}
		dir = parent
	}
}

// Main 是命令行入口（`go run ./cmd/tool tenant-check`）：退出码 0=通过，1=有缺口。
func Main(args []string) int {
	fs := flag.NewFlagSet("tenant-check", flag.ContinueOnError)
	root := fs.String("root", "", "仓根目录（默认从当前目录向上找 go.mod）")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	repoRoot := *root
	if repoRoot == "" {
		var err error
		repoRoot, err = findRepoRoot(".")
		if err != nil {
			fmt.Fprintln(os.Stderr, "tenant-check:", err)
			return 2
		}
	}
	rep, err := Check(repoRoot)
	if err != nil {
		fmt.Fprintln(os.Stderr, "tenant-check:", err)
		return 2
	}
	// 登记漂移方向（要求模型集合是全集 ⇒ 只在真仓跑，见 CheckPolicyDrift 注释）。
	drift, err := CheckPolicyDrift(repoRoot)
	if err != nil {
		fmt.Fprintln(os.Stderr, "tenant-check:", err)
		return 2
	}
	rep.Violations = append(rep.Violations, drift...)
	sort.Slice(rep.Violations, func(i, j int) bool {
		if rep.Violations[i].File != rep.Violations[j].File {
			return rep.Violations[i].File < rep.Violations[j].File
		}
		return rep.Violations[i].Line < rep.Violations[j].Line
	})
	if len(rep.Violations) == 0 {
		fmt.Printf("tenant-check: 通过（租户读面 %d 处隔离判定齐备；带 Viewer 形参函数 %d 处；租户表 %d 张已登记行级安全策略）\n",
			rep.SurfaceCount, rep.ViewerFuncCount, rep.TenantTableCount)
		return 0
	}
	fmt.Fprintf(os.Stderr, "tenant-check: %d 处租户隔离缺口\n", len(rep.Violations))
	for _, v := range rep.Violations {
		fmt.Fprintln(os.Stderr, "  "+v.String())
	}
	return 1
}
