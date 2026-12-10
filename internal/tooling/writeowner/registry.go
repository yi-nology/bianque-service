package writeowner

// 声明文件的加载与校验。校验一律 fail-closed：写错一条声明若被静默忽略，会让
// 「这条依赖是否被允许写」变成永远为真的判定（同 archcheck 的 requires 教训）。

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"

	ekiterrors "github.com/oekit/pkg/errors"

	"gopkg.in/yaml.v3"
)

// quoteChars 剥 Go 字符串字面量的引号（双引号与反引号都算）。
//
// 反引号用 rune 96 构造而不是字面量：本包的说明与用例里会出现大量引号讨论，源码
// 中出现裸反引号会让维护者与外部脚本反复踩引号嵌套。
var quoteChars = string([]rune{'"', 96})

// LoadRegistry 读并校验声明。
func LoadRegistry(path string) (*Registry, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, ekiterrors.Wrapf(err, "读写者声明失败（路径 %s）", path)
	}
	var reg Registry
	if err := yaml.Unmarshal(raw, &reg); err != nil {
		return nil, ekiterrors.Wrapf(err, "解析写者声明失败（%s）", path)
	}
	if reg.Version != 1 {
		return nil, ekiterrors.Newf("写者声明 version=%d，本实现只认 1", reg.Version)
	}
	if len(reg.Owners) == 0 {
		return nil, ekiterrors.New("写者声明 owners 为空：没有任何登记等于没有门禁")
	}
	seen := map[string]bool{}
	for i, o := range reg.Owners {
		table, col, ok := strings.Cut(o.Column, ".")
		if !ok || table == "" || col == "" {
			return nil, ekiterrors.Newf("owners[%d] 的 column=%q 形态非法：必须写成 <表>.<列>", i, o.Column)
		}
		if !strings.HasPrefix(table, "bq_") {
			return nil, ekiterrors.Newf("owners[%d] 的表名 %q 不以 bq_ 开头（与 model.TableName 口径不一致）", i, table)
		}
		if len(o.Writers) == 0 {
			return nil, ekiterrors.Newf("owners[%d]（%s）没写 writers：那等于声明「任何包都不得写」，请明确意图", i, o.Column)
		}
		if strings.TrimSpace(o.Why) == "" {
			return nil, ekiterrors.Newf("owners[%d]（%s）没写 why：无理由的登记会变成永久豁免", i, o.Column)
		}
		if seen[o.Column] {
			return nil, ekiterrors.Newf("owners[%d] 的 %s 重复登记（后一条会静默改变前一条的语义）", i, o.Column)
		}
		seen[o.Column] = true
	}
	return &reg, nil
}

// LoadTableMap 从 model 包源码取 类型名 → 表名。
//
// 用 AST 而不是反射：反射只看得见**已登记**的类型，看不见「源码里改了表名而扫描
// 还在用旧名」这个漂移方向；那条漂移的后果是扫描永远认不出这张表（门禁静默失效）。
func LoadTableMap(modelDir string) (map[string]string, error) {
	entries, err := os.ReadDir(modelDir)
	if err != nil {
		return nil, ekiterrors.Wrapf(err, "列 model 源码目录失败（%s）", modelDir)
	}
	fset := token.NewFileSet()
	out := map[string]string{}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, filepath.Join(modelDir, name), nil, 0)
		if err != nil {
			return nil, ekiterrors.Wrapf(err, "解析 %s 失败", name)
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Name.Name != "TableName" || fn.Recv == nil || len(fn.Recv.List) != 1 || fn.Body == nil {
				continue
			}
			recv := receiverName(fn.Recv.List[0].Type)
			if recv == "" {
				continue
			}
			var lit string
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				if b, ok := n.(*ast.BasicLit); ok && b.Kind == token.STRING {
					lit = strings.Trim(b.Value, quoteChars)
					return false
				}
				return true
			})
			if lit != "" {
				out[recv] = lit
			}
		}
	}
	if len(out) == 0 {
		return nil, ekiterrors.Newf("%s 里没找到任何 TableName 方法（判据会退化成「什么都不认识」）", modelDir)
	}
	return out, nil
}

// receiverName 取 func (X) / func (*X) 的 X。
func receiverName(expr ast.Expr) string {
	if star, ok := expr.(*ast.StarExpr); ok {
		expr = star.X
	}
	if id, ok := expr.(*ast.Ident); ok {
		return id.Name
	}
	return ""
}
