// deps.go —— 包间依赖方向门禁（modules[].requires 的执行体，AST 判定）。
//
// # 为什么要有这条门禁
//
// policy 文件的 modules 段逐模块登记 {id, roots, requires}，其中 requires 是
// 「这个模块**允许**依赖哪些模块」的依赖拓扑声明。声明与执行是两件事：本文件
// 是执行体。
//
// 此前本仓只执行 rules 段（正则式 import 禁令），modules 段的 requires 连内存
// 都没进——于是那份拓扑表是一份**死条文**。死条文的失效形态是静默的：
// 它可以任意漂移而不报警。实测漂移面包括——
//
//   - roots 指向 **6 个已迁走的包**（internal/netguard / internal/spill /
//     internal/pii / internal/eventbus / internal/protocol / internal/dispatch，
//     能力已下沉到 agent-harness）；
//   - requires 引用着早已归零的 **agentkit** 门面仓；
//   - engine 的 requires **漏了 6 个它实际依赖的模块**（repo / mcpclient /
//     metrics / search / skills / executors）。
//
// 这些都没人发现，因为没人在执行它。而依赖缠绕恰恰是最难靠 review 发现的债
// 类型：零报错、零告警、构建全绿，每个单点 import 看起来都合理，只有把全图摊开
// 才看得出 A→B→C→A。
//
// # 判定面：只查生产代码（跳过 _test.go）
//
// 依赖方向决定交付物里出现什么，而测试依赖是临时的、可随用例删掉的；把测试一并
// 纳入会逼出一批「只为共享夹具而做的注册」噪声，反而削弱这条规则的可信度。
//
// # 外部依赖用 ext: 前缀显式声明
//
// requires 里除模块 id 外，还可写 `ext:<import-path-prefix>`，表示「我确实要引
// 这个外部包的这条路径前缀下的东西」。
//
// 为什么不直接写裸包名：requires 的判据是「被依赖方**属于哪个模块**」，裸包名
// 无法判定归属——`netguard` 既是本仓旧模块名、也是 agent-harness 的包名。显式
// 前缀让「我确实要引它」成为一条**可审的声明**，而不是一处含糊。
//
// # 声明自身必须自洽（不静默降级）
//
// requires 里写错一个模块 id（多打一个字）不会让任何人看到错误，但会让「这条
// 依赖是否被允许」变成**永远为假的判定**——门禁看似在跑、实则对该边完全放行。
// 故：声明出错一律当成 policy 解析失败（非零退出），不静默降级。

package archcheck

import (
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// extPrefix 外部依赖声明前缀。requires 里写 `ext:github.com/foo/bar` 表示
// 允许 import 路径以 `github.com/foo/bar` 开头的外部包。
const extPrefix = "ext:"

// moduleDecl modules 段的一条登记：roots 定位包目录，requires 声明允许的依赖。
type moduleDecl struct {
	ID       string   `yaml:"id"`
	Roots    []string `yaml:"roots"`
	Requires []string `yaml:"requires"`
	Owner    string   `yaml:"owner"`
	Managed  bool     `yaml:"managed"`
	Notes    string   `yaml:"notes"`
}

// moduleIndex 模块索引：roots → 模块 id、模块 id → 允许的依赖集合。
type moduleIndex struct {
	byRoot     map[string]string          // root 目录 → 模块 id
	byPrefix   map[string]string          // import 路径前缀 → 模块 id
	prefixes   []string                   // byPrefix 的键（按长度降序，用于最长前缀匹配）
	requires   map[string]map[string]bool // 模块 id → 允许依赖的模块 id 集合
	extAllowed map[string][]string        // 模块 id → 允许的外部路径前缀
	modulePath string
}

// buildModuleIndex 建索引，并**校验声明自身**是否自洽。
func buildModuleIndex(mods []moduleDecl) (moduleIndex, error) {
	mi := moduleIndex{
		byRoot:     map[string]string{},
		byPrefix:   map[string]string{},
		requires:   map[string]map[string]bool{},
		extAllowed: map[string][]string{},
	}
	for _, m := range mods {
		if m.ID == "" {
			return mi, fmt.Errorf("modules 段有条目缺 id")
		}
		if _, dup := mi.requires[m.ID]; dup {
			return mi, fmt.Errorf("modules 段模块 id 重复: %s", m.ID)
		}
		if len(m.Roots) == 0 {
			return mi, fmt.Errorf("modules 段模块 %s 未声明 roots", m.ID)
		}
		allow := map[string]bool{}
		var exts []string
		for _, r := range m.Requires {
			if strings.HasPrefix(r, extPrefix) {
				ext := strings.TrimPrefix(r, extPrefix)
				if ext == "" {
					return mi, fmt.Errorf("模块 %s 的 requires 里有空的 %s 声明", m.ID, extPrefix)
				}
				exts = append(exts, ext)
				continue
			}
			allow[r] = true
		}
		mi.requires[m.ID] = allow
		mi.extAllowed[m.ID] = exts
		for _, r := range m.Roots {
			if prev, dup := mi.byRoot[r]; dup {
				return mi, fmt.Errorf("modules 段 roots 重复: %s 同时属于 %s 与 %s", r, prev, m.ID)
			}
			mi.byRoot[r] = m.ID
		}
	}
	// requires 里引用的模块必须都已登记，否则该条声明是空转。
	for _, m := range mods {
		for r := range mi.requires[m.ID] {
			if _, ok := mi.requires[r]; !ok {
				return mi, fmt.Errorf("模块 %s 的 requires 引用了未登记的模块 %s", m.ID, r)
			}
		}
	}
	return mi, nil
}

// moduleImportPath 读 go.mod 拿 module 路径（import 路径前缀的基准）。
func moduleImportPath(root string) (string, error) {
	data, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		return "", fmt.Errorf("读取 go.mod 失败: %w", err)
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "module ") {
			p := strings.TrimSpace(strings.TrimPrefix(line, "module "))
			p = strings.Trim(p, "\"")
			if p == "" {
				return "", fmt.Errorf("go.mod 的 module 指令为空")
			}
			return p, nil
		}
	}
	return "", fmt.Errorf("go.mod 里找不到 module 指令")
}

// longestPrefix 最长前缀匹配：import 路径落在哪个模块下。
func (mi moduleIndex) longestPrefix(imp string) (string, bool) {
	for _, p := range mi.prefixes {
		if imp == p || strings.HasPrefix(imp, p+"/") {
			return p, true
		}
	}
	return "", false
}

// ownerOf 某个 import 路径属于哪个模块 id。
func (mi moduleIndex) ownerOf(imp string) (string, bool) {
	root, ok := mi.longestPrefix(imp)
	if !ok {
		return "", false
	}
	return mi.byPrefix[root], true
}

// dependencyViolations 判定包间依赖方向。
func dependencyViolations(root string, mods []moduleDecl) ([]violation, error) {
	if len(mods) == 0 {
		return nil, nil
	}
	modPath, err := moduleImportPath(root)
	if err != nil {
		return nil, err
	}
	mi, err := buildModuleIndex(mods)
	if err != nil {
		return nil, err
	}
	mi.modulePath = modPath
	for r, id := range mi.byRoot {
		mi.byPrefix[modPath+"/"+r] = id
		mi.prefixes = append(mi.prefixes, modPath+"/"+r)
	}
	// 前缀按长度降序：最长前缀优先，否则 internal/engine 会被 internal/engine/x
	// 抢先匹配（登记顺序决定归属 = 不确定）。
	sort.Slice(mi.prefixes, func(i, j int) bool { return len(mi.prefixes[i]) > len(mi.prefixes[j]) })

	var out []violation
	for _, m := range mods {
		for _, r := range m.Roots {
			dir := filepath.Join(root, r)
			if _, err := os.Stat(dir); err != nil {
				return nil, fmt.Errorf("模块 %s 的 root 不存在: %s", m.ID, r)
			}
			vs, err := scanModuleImports(dir, mi, m)
			if err != nil {
				return nil, err
			}
			out = append(out, vs...)
		}
	}
	return out, nil
}

// scanModuleImports 扫一个模块目录里的生产代码 import，判定越界依赖。
func scanModuleImports(dir string, mi moduleIndex, m moduleDecl) ([]violation, error) {
	fset := token.NewFileSet()
	var out []violation
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		name := d.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			return nil
		}
		f, perr := parser.ParseFile(fset, p, nil, parser.ImportsOnly)
		if perr != nil {
			return nil // 语法错误由编译器负责报，门禁不重复
		}
		rel, _ := filepath.Rel(dir, p)
		for _, imp := range f.Imports {
			path, uerr := strconv.Unquote(imp.Path.Value)
			if uerr != nil {
				continue
			}
			owner, ok := mi.ownerOf(path)
			if !ok {
				// 外部依赖：按 ext: 声明判定。
				if !extAllowed(mi, m.ID, path) {
					out = append(out, violation{
						path: filepath.ToSlash(filepath.Join(m.Roots[0], rel)),
						line: fset.Position(imp.Pos()).Line,
						text: fmt.Sprintf("模块 %s 未声明外部依赖 %s（需在 requires 里加 %s%s）", m.ID, path, extPrefix, path),
					})
				}
				continue
			}
			if owner == m.ID {
				continue // 自依赖（本模块内部互引）
			}
			if !mi.requires[m.ID][owner] {
				out = append(out, violation{
					path: filepath.ToSlash(filepath.Join(m.Roots[0], rel)),
					line: fset.Position(imp.Pos()).Line,
					text: fmt.Sprintf("模块 %s 不得依赖模块 %s（import %s）", m.ID, owner, path),
				})
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// matrixOrgs 必须**逐条声明**的外部依赖域——本仓的模块边界正是围绕它们划的。
//
//  1. **外仓矩阵包**（oekit / oagentkit / yi-nology）必须逐条声明：这几个才是
//     「机制面从哪来」的问题所在——本仓的模块边界正是围绕它们划的
//     （engine 不得依赖 service、memstore 是 agent-memory 的唯一入口、
//     llm 不得依赖 engine……），漏一条声明就等于那条边界没人管。
//
//  2. **其余第三方库**默认放行（eino / hertz / mcp-go / gorm / yaml …）：
//     它们是横切全仓的基础设施，模块与模块之间的方向才是要治理的对象，
//     第三方库之间的方向不是。
var matrixOrgs = []string{
	"github.com/oekit",
	"github.com/oagentkit",
	"github.com/yi-nology",
}

// isMatrixOrg 该 import 路径是否属于矩阵域。
//
// 判据是「org 段完全等于某个矩阵 org」——**不是**前缀相等。
// 用前缀相等会出两个洞：
//   - `github.com/oekit-evil/x` 被 `github.com/oekit` 误判成矩阵域（该拦的
//     没拦，反而当成「未声明的矩阵域」）；
//   - 反过来 `github.com/oekit/x` 若不在列表里精确匹配上，就落到「非矩阵第三方
//     库默认放行」——该拦的反而放行了。
//
// 两种形态的共同点：**一条被静默放宽的声明等于没有声明**。
func isMatrixOrg(imp string) bool {
	parts := strings.Split(imp, "/")
	if len(parts) < 2 || parts[0] != "github.com" {
		return false
	}
	org := "github.com/" + parts[1]
	for _, m := range matrixOrgs {
		if org == m {
			return true
		}
	}
	return false
}

// extAllowed 外部 import 路径是否被该模块声明的 ext: 前缀覆盖。
func extAllowed(mi moduleIndex, moduleID, imp string) bool {
	seg := firstSegment(imp)
	if !strings.Contains(seg, ".") {
		return true // 标准库
	}
	for _, p := range mi.extAllowed[moduleID] {
		if matchesPrefix(imp, p) {
			return true
		}
	}
	// 矩阵域：必须显式声明（上面的循环已判过精确前缀，这里判 org 粒度）。
	if isMatrixOrg(imp) {
		return false
	}
	return true // 非矩阵第三方库：默认放行
}

// matchesPrefix 路径前缀匹配：p 命中 imp 当且仅当 imp == p 或 imp 以 p+"/" 开头。
//
// 不能用 strings.HasPrefix(imp, p) 裸前缀：那会让 `github.com/oekit` 声明
// 顺带放行 `github.com/oekit-evil/x`（前缀相同但不是同一个 org）——
// 一条被静默放宽的声明等于没有声明。
func matchesPrefix(imp, p string) bool {
	return imp == p || strings.HasPrefix(imp, p+"/")
}

// firstSegment 取 import 路径的第一段（到第一个斜杠为止）。
func firstSegment(imp string) string {
	if i := strings.Index(imp, "/"); i >= 0 {
		return imp[:i]
	}
	return imp
}
