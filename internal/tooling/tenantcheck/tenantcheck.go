// Package tenantcheck 是「租户表 × RLS 策略注册表」门禁的判定实现
// （批次三百七十一建立；批次五百八十一瘦身）。
//
// # 判据为什么只剩 3 条（批次五百八十一）
//
// 本包原有 6 条判据。其中前 3 条——「服务层租户读面缺隔离证据」「授权上下文被丢弃」
// 「登记的共享判定面不存在」——已由上游 goagent-kernel/archcheck 的 tenant_gate
// 判据承接：那条判据本来就是**从本包下沉**的（上游 tenantgate.go 头注原文
// 「把 bianque 的 tenantcheck 判据下沉为通用执行体」），形状声明在本仓
// docs/architecture-policy.yaml 的 tenant_gate 段。
//
// 两份执行体判同一片 internal/service 的形态是技术债：口径漂移不会自己暴露
// （「一条被静默放宽的声明等于没有声明」）。故本包删掉那份自造实现，只保留
// 上游**表达不了**的「租户表 × RLS 策略注册表」双向核对——注册表是宿主 Go 符号
// （internal/tenantpolicy），执行体调不到，属宿主资产。
//
// 保留的三条判据：
//  1. tenant-policy-missing——含 TeamID 字段的模型未在 tenantpolicy 注册表登记
//     （该表不受行级安全保护，RLS 纵深防御缺一道网）。
//  2. tenant-policy-drift——注册表登记了表，但模型面已没有对应的 TeamID 模型
//     （登记漂移：会装一条指向空表的策略，且真表改名也拦不住）。
//  3. tenant-table-name-missing——含 TeamID 的模型没有 TableName() 方法
//     （无法确定它对应哪张表 ⇒ 登记核对会**静默漏掉**它：一条看不见的缺口 = 没有缺口）。
//
// 上游 issue yi-nology/goagent-kernel#177 提议由 tenant_gate 一并承接这三条
// （清单形态）；上游收编后本包可整体删除。
//
// # 真相源纪律
//
// 租户表清单**不另立**：由代码推导（任何含 TeamID 字段的 struct + 它的
// TableName() 字面量），新增带 TeamID 的模型自动入面。
package tenantcheck

import (
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"git.enjoye.top/enjoydream/bianque/internal/tenantpolicy"
)

// 三条判据的规则号（Violation.Rule）。
const (
	// RulePolicyMissing：含 TeamID 字段的模型未在租户策略注册表登记
	// （RLS 纵深防御的覆盖面缺口——该表不受行级安全保护）。
	RulePolicyMissing = "tenant-policy-missing"
	// RulePolicyDrift：策略注册表登记的表在模型面已不存在（登记漂移）。
	RulePolicyDrift = "tenant-policy-drift"
	// RuleTableNameMissing：含 TeamID 的模型没有 TableName() 方法
	//（无法确定它对应哪张表 ⇒ 登记核对会漏掉它）。
	RuleTableNameMissing = "tenant-table-name-missing"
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
	// TenantTableCount 是推导出的租户表数量（判据的覆盖面——为 0 说明推导失效）。
	TenantTableCount int
}

// Check 扫描仓内模型层，返回 RLS 登记面缺口。
//
// root 是仓根目录（须含 internal/model）。
func Check(root string) (Report, error) {
	modelFiles, err := parseTree(root, "internal/model")
	if err != nil {
		return Report{}, fmt.Errorf("解析 internal/model: %w", err)
	}

	var rep Report

	// 判据 1/3：租户表必须在行级安全策略注册表登记，且必须能解析出表名。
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
// 表名来源 = **同包里 TableName() 方法返回的字符串字面量**（权威源，不猜 gorm 的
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
		fmt.Printf("tenant-check: 通过（租户表 %d 张已登记行级安全策略；读面证据/Viewer 丢弃/登记面漂移三条由 architecture-check 的 tenant_gate 判据承接）\n",
			rep.TenantTableCount)
		return 0
	}
	fmt.Fprintf(os.Stderr, "tenant-check: %d 处租户表登记缺口\n", len(rep.Violations))
	for _, v := range rep.Violations {
		fmt.Fprintln(os.Stderr, "  "+v.String())
	}
	return 1
}
