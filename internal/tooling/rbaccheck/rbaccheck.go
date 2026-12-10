// Package rbaccheck 是「权限矩阵不得退化为装饰品」门禁的判定实现（批次四百三十八）。
//
// 为什么要有这个门禁：internal/auth/rbac.go 自称「全局角色权限矩阵**单源**」，
// 并在文件头承诺「安全评审对照本表即可穷举角色能力」——但**这此前是假的**：矩阵里
// 的 8 条能力词在生产代码里**零消费**（只有 rbac_test.go 引用它）。真实执行面是
// 另外三套并行机制（requireAdmin 的角色字面量比较 / requireLogin 的角色字面量
// 比较 / viewerWriteBlocked 的硬编码档位闸）。
//
// ⇒ **矩阵与执行面之间没有任何连线**：新增一条能力词 ⇒ 零效果；把端点从 admin 面
// 挪走 ⇒ 表不变 ⇒ 安全评审看不出来。这正是本仓反复记录的「声明面 ≠ 执行面」族的
// 权限面实例，也是**死条文**的典型形态：可以任意漂移而不报警。
//
// 本批把矩阵接上执行体（requireAdmin/requireLogin/Viewer.Admin/Viewer.LoggedIn/
// viewerWriteBlocked/各域 requirePerm 全部走矩阵），并用本门禁把「接上了」这件事
// **变成可执行断言**——否则下一个批次加回一条裸角色判定、或新增一条无人消费的能力
// 词，门禁都看不见。
//
// 五条判据：
//
//  1. rbac-permission-unconsumed——每条能力词常量必须在**生产代码**（排除
//     rbac.go 自身与全部 _test.go）有 ≥1 引用点。声明处不算消费（否则矩阵自证
//     合格）；测试不算消费（否则「加一条只写进测试的能力词」即可骗过门禁）。
//  2. rbac-matrix-non-monotonic——单调性 admin ⊇ user ⊇ viewer。
//  3. rbac-role-vocab-drift——矩阵的角色 key 集合恰为 {admin,user,viewer,anonymous}；
//     且 ValidGlobalRole 允许的集合 == 矩阵 key 集合减去 anonymous（anonymous 是
//     不可指派的收敛值，不是可授予档位）。
//  4. rbac-permission-orphaned——每条能力词至少被一个角色持有（无人持有 = 该能力
//     永远不生效 = 装饰词，与判据 1 互为另一侧）。
//  5. rbac-bare-role-compare——handler 层不得出现对全局角色常量的**比较**表达式
//     （`role == auth.RoleAdmin` 形态）：能力判定必须走矩阵，否则矩阵与执行面
//     又会分家。赋值（如受信网络模式下把角色升格为 admin）不在此列。
//
// 真相源纪律：矩阵语义（单调性/词表/持档）**直接消费 internal/auth 包**，
// 本门禁不自造一份矩阵副本；AST 只用于「声明面与引用面」的机械核对。
package rbaccheck

import (
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"

	ekiterrors "github.com/oekit/pkg/errors"

	gxrbac "github.com/oagentkit/guardx/rbac"

	"git.enjoye.top/enjoydream/bianque/internal/auth"
)

// 五条判据的规则号（Violation.Rule）。
const (
	// RuleUnconsumed：能力词无生产代码消费点（装饰权限）。
	RuleUnconsumed = "rbac-permission-unconsumed"
	// RuleNonMonotonic：矩阵单调性破坏。
	RuleNonMonotonic = "rbac-matrix-non-monotonic"
	// RuleVocabDrift：角色词表漂移。
	RuleVocabDrift = "rbac-role-vocab-drift"
	// RuleOrphaned：能力词无角色持有（装饰词）。
	RuleOrphaned = "rbac-permission-orphaned"
	// RuleBareCompare：handler 层裸角色比较。
	RuleBareCompare = "rbac-bare-role-compare"
	// RuleUmbrellaUnregistered：管理面端点用了伞（requireAdmin）却未登记理由。
	RuleUmbrellaUnregistered = "rbac-umbrella-unregistered"
	// RuleUmbrellaStale：伞例外清单登记的项在代码里已不存在（清单漂移）。
	RuleUmbrellaStale = "rbac-umbrella-stale"
	// RuleTeamJudgmentUnregistered：队内角色判定点未在登记表登记。
	RuleTeamJudgmentUnregistered = "rbac-team-judgment-unregistered"
	// RuleTeamJudgmentStale：队内判定登记表登记的项在代码里已不存在。
	RuleTeamJudgmentStale = "rbac-team-judgment-stale"
)

// TeamJudgmentRegistry **队内角色判定面的登记处**（键 = handler 函数名；值 = 理由）。
//
// ⭐ 为什么需要它（批次四百四十二）：全局能力矩阵（internal/auth/rbac.go）只管**全局
// 档**（admin|user|viewer|anonymous）；**队内角色**（owner|admin|member）的判定单源在
// `service.TeamSvc`（IsOwner/IsTeamAdmin/IsMember）——两层**正交**（矩阵文件头已声明
// 这个边界）。但正交不等于**可审计**：队内判定点散落在 handler 各处，**没有任何门禁**
// ⇒ 新增队作用域端点时漏挂归属判定（漏挂 = 越权读写他人队资源）无人拦。
//
// ⇒ 本表把**第二套权限面**也变成显式可枚举的：每个队内判定点都在册，理由必填。
// 方向一：出现**未登记**的队内判定 ⇒ 红（不得无声地新增判定点）；
// 方向二：登记项在代码里**已不存在** ⇒ 红（表不腐化成永不报警的活规则）。
//
// ⚠️ 纪律：表要**短且每条有理由**——它是「判定点清单」，不是「不想被检查的地方」。
var TeamJudgmentRegistry = map[string]string{
	"requireTeamManager": "团队管理标准守卫（owner 档）——队内治理判定的单源入口",
	"requireTeamAdmin":   "成员管理标准守卫（队内 admin 档）——队内治理判定的单源入口",
	"CreateChain":        "建链落到队作用域：须本队成员",
	"GetChain":           "读队作用域链模板：队内成员或 admin",
	"chainManageGuard":   "链模板管理：队内成员可管本队链模板（队作用域资源归属）",
	"CreateMemoryAtom":   "写队作用域记忆：须本队成员",
	"CreateCredential":   "队作用域凭证：本队成员即可建（批次二百四十一下放口径）",
	"evalTeamGuard":      "评测运行落到队作用域：须本队成员",
	"GetTeam":            "读队详情：队内成员或队主",
	"GetUsageReport":     "队级用量报表：仅队主（owner）可见",
	"GetKnowledgeDoc":    "读队作用域知识文档：队内成员或队主",
	"kbTeamWriteAllowed": "写队作用域知识文档：仅队主",
}

// UmbrellaExceptions **管理面伞的例外清单**（键 = handler 函数名；值 = 理由，必填）。
//
// 背景（批次四百四十）：矩阵接上执行体后，handler 层的管理面端点被**逐个接到精确
// 域能力词**（skill.manage / mcp.manage / memory.manage / settings.read …）⇒
// 「谁能改技能库」「谁能读诊断包」变成可逐域回答的问题，而不是一句「admin 能」。
// 剩下**天然跨域**的端点（一键诊断包 = 会话/事件/工具/主机跨域聚合）才用伞
// （`requireAdmin` ⇒ `PermAdminManage`）。
//
// ⭐ **本清单是双向的**（与「例外清单必须真在注册表里」同纪律）：
//   - 方向一：用伞而**未登记** ⇒ 红（新增端点不得无声地用伞）；
//   - 方向二：登记了但**代码里已不存在** ⇒ 红（清单不腐化成永不报警的活规则）。
//
// ⚠️ 纪律：清单要**短且每条有理由**——它是「跨域豁免」，不是「不想被检查的地方」。
var UmbrellaExceptions = map[string]string{
	"ReloadExperts": "全量重载领域包 = 专家/技能/MCP 声明**三域同时**生效，无单一域词可表 ⇒ 用伞（一键诊断包已有专属词 diagnostics.read）",
}

// matrixFile 能力矩阵的声明面（相对仓根）。
const matrixFile = "internal/auth/rbac.go"

// scanRoots 生产代码扫描根（相对仓根）。**显式列举**而非全树遍历——仓内存在
// .gomodcache-mavis/.gocache-mavis 等离线缓存目录（gitignore 管不住 go/ast），
// 全树遍历会把缓存里的第三方源码算进「消费点」，判据失真。
var scanRoots = []string{"internal", "biz", "cmd", "tools"}

// handlerRoot 裸角色比较的扫描根（handler 层是「端点能力判定」的汇聚点）。
const handlerRoot = "biz/handler"

// globalRoleConsts 全局角色常量名（判据 5 的比对目标）。
// 团队角色（model.TeamRoleAdmin 等）不在此列——那是**队内角色**维度，与全局矩阵
// 正交（internal/auth/rbac.go 文件头边界声明）。
var globalRoleConsts = map[string]bool{
	"RoleAdmin": true, "RoleUser": true, "RoleViewer": true,
}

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
	// PermissionCount 是能力词条数（判据覆盖面）。
	PermissionCount int
	// ScannedFiles 是扫描过的生产代码文件数。
	ScannedFiles int
}

// permDecl 一条能力词声明（常量名 + 字面值）。
type permDecl struct {
	Name  string
	Value string
	Line  int
}

// Check 扫描仓内权限矩阵与执行面，返回违反五条判据的位置。
//
// root 是仓根目录（须含 internal/auth/rbac.go 与 go.mod）。
func Check(root string) (Report, error) {
	var rep Report

	decls, err := parsePermissionDecls(filepath.Join(root, matrixFile))
	if err != nil {
		return rep, err
	}
	rep.PermissionCount = len(decls)

	// 判据 1：生产代码消费点。
	used, scanned, err := scanProductionIdents(root)
	if err != nil {
		return rep, err
	}
	rep.ScannedFiles = scanned

	// 判据 1/2/3（矩阵侧）：**判定内核=上游 rbac.Matrix.Lint**（批次五百九十一）。
	// 本包只负责两件事：把「消费点」事实（AST 扫描结果）作为回调注入；
	// 把 Finding 渲染成带 file:line 的违反（上游 Finding 不带位置）。
	declByValue := make(map[string]permDecl, len(decls))
	for _, d := range decls {
		declByValue[d.Value] = d
	}
	// 判据 1（消费点）**留在宿主**：报告要能点到声明行（file:line），而上游
	// Finding 只带 perm/role——同一事实不重复报，lintMatrix 会丢弃上游的
	// unconsumed 疑点（见其注释）。
	for _, d := range decls {
		if !used[d.Name] {
			rep.Violations = append(rep.Violations, Violation{
				File: matrixFile, Line: d.Line, Rule: RuleUnconsumed,
				Msg: fmt.Sprintf("能力词 %s（%q）在生产代码无任何消费点——矩阵条形同虚设（装饰权限）："+
					"要么把它接到一个守卫上（requirePerm/Can），要么从词表删除", d.Name, d.Value),
			})
		}
	}
	rep.Violations = append(rep.Violations, lintMatrix(used, declByValue)...)

	// 判据 3（宿主侧：矩阵缺角色 / anonymous 不可指派）与判据 4（能力词有人持有）：
	// 上游表达不了——它们比对的是**声明面词表**而不是矩阵本身，留在宿主。
	rep.Violations = append(rep.Violations, checkMatrixSemantics()...)

	// 判据 5：handler 层裸角色比较。
	bare, err := scanBareRoleCompares(root)
	if err != nil {
		return rep, err
	}
	rep.Violations = append(rep.Violations, bare...)

	// 判据 6：管理面伞的例外清单（双向）。
	umbrella, err := scanUmbrellaCalls(root)
	if err != nil {
		return rep, err
	}
	rep.Violations = append(rep.Violations, umbrella...)

	// 判据 7：队内角色判定面的登记（双向）。
	team, err := scanTeamJudgments(root)
	if err != nil {
		return rep, err
	}
	rep.Violations = append(rep.Violations, team...)

	sort.Slice(rep.Violations, func(i, j int) bool {
		if rep.Violations[i].File != rep.Violations[j].File {
			return rep.Violations[i].File < rep.Violations[j].File
		}
		return rep.Violations[i].Line < rep.Violations[j].Line
	})
	return rep, nil
}

// lintMatrix 矩阵侧三条判据的单源执行（**判定内核=上游 rbac.Matrix.Lint**）。
//
// 注入面（宿主资产，上游无从知晓）：
//   - ConsumedBy：AST 扫描出的「能力词常量在生产代码被引用」事实；
//   - Roles：角色词表全集（矩阵 role ∉ 词表 = 拼写错造出的新角色）；
//   - Order：层级 admin ⊇ user ⊇ viewer（anonymous 与 viewer 不可比，不入链）。
//
// 渲染面（本包职责）：上游 Finding 只带 perm/role/detail，不带位置；
// 契约文件:行由 declByValue 回填（报告要能点到声明行）。
func lintMatrix(used map[string]bool, declByValue map[string]permDecl) []Violation {
	findings := auth.LintMatrix(gxrbac.LintOptions{
		ConsumedBy: func(perm string) bool {
			d, ok := declByValue[perm]
			return ok && used[d.Name]
		},
		Roles: []string{auth.RoleAdmin, auth.RoleUser, auth.RoleViewer, auth.RoleAnonymous},
		Order: []string{auth.RoleAdmin, auth.RoleUser, auth.RoleViewer},
	})
	out := make([]Violation, 0, len(findings))
	for _, f := range findings {
		if f.Kind == gxrbac.FindingUnconsumedPerm {
			// 同一事实宿主已用「带声明行位置」的面报过（判据 1）——不重复报。
			// 上游仍照常计算（回调是真事实），这里只做渲染去重。
			continue
		}
		v := Violation{File: matrixFile, Msg: f.Detail}
		switch f.Kind {
		case gxrbac.FindingUnknownRole:
			v.Rule = RuleVocabDrift
		case gxrbac.FindingNonMonotonic:
			v.Rule = RuleNonMonotonic
		default:
			// 上游新增疑点类型时不得静默丢（fail-loud）：按词表类报出来。
			v.Rule = RuleVocabDrift
		}
		out = append(out, v)
	}
	return out
}

// checkMatrixSemantics 判据 3/4 的**宿主侧**部分：矩阵缺角色、anonymous 不可指派、
// 能力词有人持有。（矩阵含词表外角色与单调性已由 lintMatrix 交上游判定。）
func checkMatrixSemantics() []Violation {
	var out []Violation

	// 判据 3：角色词表闭合——「矩阵缺角色」这一侧。
	// （「矩阵含词表外角色」由上游 FindingUnknownRole 判，见 lintMatrix。）
	roles := []string{auth.RoleAdmin, auth.RoleUser, auth.RoleViewer, auth.RoleAnonymous}
	snap := auth.MatrixSnapshot()
	for _, r := range roles {
		if _, ok := snap[r]; !ok {
			out = append(out, Violation{File: matrixFile, Rule: RuleVocabDrift,
				Msg: fmt.Sprintf("矩阵缺角色 %q 的条目（词表漂移：矩阵与角色常量各说各话）", r)})
		}
	}
	// anonymous 是「无身份」的收敛值，不可被授予 ⇒ ValidGlobalRole 必须拒它。
	if auth.ValidGlobalRole(auth.RoleAnonymous) {
		out = append(out, Violation{File: matrixFile, Rule: RuleVocabDrift,
			Msg: "ValidGlobalRole 允许 anonymous（anonymous 是收敛值，不可指派）"})
	}
	for _, r := range []string{auth.RoleAdmin, auth.RoleUser, auth.RoleViewer} {
		if !auth.ValidGlobalRole(r) {
			out = append(out, Violation{File: matrixFile, Rule: RuleVocabDrift,
				Msg: fmt.Sprintf("ValidGlobalRole 拒了可授予档位 %q（词表漂移）", r)})
		}
	}

	// 判据 4：每条能力词至少被一个角色持有。
	//
	// ⚠️ **今天这条判据按构造恒绿**（批次五百九十一实测）：admin 行 =
	// matrixOf(allPermissions...)，而 AllPermissions() 返回的正是 allPermissions
	// ⇒ 声明面每一条能力词天然被 admin 持有，判据只能在没有持有者时才有话说。
	// 它仍有价值：一旦 admin 不再是「全集」（按域下放、或新增只读档位重组），
	// 这条立刻变成活的。**别把它当成在护「装饰词」**——装饰词由判据 1（消费点）
	// 护着，两者不是同一件事。
	for _, p := range auth.AllPermissions() {
		held := false
		for _, r := range roles {
			if auth.Can(r, p) {
				held = true
				break
			}
		}
		if !held {
			out = append(out, Violation{File: matrixFile, Rule: RuleOrphaned,
				Msg: fmt.Sprintf("能力词 %q 无任何角色持有（永远不生效 = 装饰词）", p)})
		}
	}
	return out
}

// parsePermissionDecls 解析矩阵声明面，抽出能力词常量（名 + 字面值）。
func parsePermissionDecls(path string) ([]permDecl, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
	if err != nil {
		return nil, ekiterrors.Wrapf(err, "解析 %s", path)
	}
	var out []permDecl
	for _, decl := range f.Decls {
		gd, ok := decl.(*ast.GenDecl)
		if !ok || gd.Tok != token.CONST {
			continue
		}
		for _, spec := range gd.Specs {
			vs, ok := spec.(*ast.ValueSpec)
			if !ok {
				continue
			}
			for i, name := range vs.Names {
				if !strings.HasPrefix(name.Name, "Perm") {
					continue
				}
				val := ""
				if i < len(vs.Values) {
					if lit, ok := vs.Values[i].(*ast.BasicLit); ok {
						val = strings.Trim(lit.Value, `"`)
					}
				}
				out = append(out, permDecl{Name: name.Name, Value: val,
					Line: fset.Position(name.Pos()).Line})
			}
		}
	}
	return out, nil
}

// scanProductionIdents 扫生产代码，收集被引用的标识符名（排除矩阵声明面自身与
// 全部 _test.go——声明处不算消费、测试不算消费）。
func scanProductionIdents(root string) (map[string]bool, int, error) {
	used := map[string]bool{}
	scanned := 0
	for _, rel := range scanRoots {
		dir := filepath.Join(root, rel)
		if _, err := os.Stat(dir); err != nil {
			continue
		}
		err := filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
			if err != nil {
				return err
			}
			if info.IsDir() {
				if info.Name() == "testdata" || strings.HasPrefix(info.Name(), ".") {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
				return nil
			}
			abs, aerr := filepath.Abs(p)
			if aerr != nil {
				return aerr
			}
			mabs, _ := filepath.Abs(filepath.Join(root, matrixFile))
			if abs == mabs {
				return nil // 矩阵声明面自身不算消费点
			}
			fset := token.NewFileSet()
			f, perr := parser.ParseFile(fset, p, nil, parser.SkipObjectResolution)
			if perr != nil {
				return ekiterrors.Wrapf(perr, "解析 %s", p)
			}
			scanned++
			ast.Inspect(f, func(n ast.Node) bool {
				if id, ok := n.(*ast.Ident); ok {
					used[id.Name] = true
				}
				return true
			})
			return nil
		})
		if err != nil {
			return nil, scanned, err
		}
	}
	return used, scanned, nil
}

// scanBareRoleCompares 判据 5：handler 层不得比较全局角色常量。
func scanBareRoleCompares(root string) ([]Violation, error) {
	var out []Violation
	dir := filepath.Join(root, handlerRoot)
	if _, err := os.Stat(dir); err != nil {
		return nil, nil
	}
	err := filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			if info.Name() == "testdata" || strings.HasPrefix(info.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		fset := token.NewFileSet()
		f, perr := parser.ParseFile(fset, p, nil, parser.SkipObjectResolution)
		if perr != nil {
			return ekiterrors.Wrapf(perr, "解析 %s", p)
		}
		rel, _ := filepath.Rel(root, p)
		ast.Inspect(f, func(n ast.Node) bool {
			be, ok := n.(*ast.BinaryExpr)
			if !ok {
				return true
			}
			if be.Op != token.EQL && be.Op != token.NEQ {
				return true
			}
			for _, side := range []ast.Expr{be.X, be.Y} {
				sel, ok := side.(*ast.SelectorExpr)
				if !ok {
					continue
				}
				if !globalRoleConsts[sel.Sel.Name] {
					continue
				}
				// 仅限「全局角色常量」：选择器宿主必须是 auth / bianqueauth 包别名
				//（团队角色常量在 model 包，名字也不同，此处自然不命中）。
				if x, ok := sel.X.(*ast.Ident); !ok || (x.Name != "auth" && x.Name != "bianqueauth") {
					continue
				}
				out = append(out, Violation{
					File: rel, Line: fset.Position(be.Pos()).Line, Rule: RuleBareCompare,
					Msg: fmt.Sprintf("handler 层出现裸全局角色比较（%s）——能力判定必须走矩阵"+
						"（auth.Can(role, auth.PermXxx)），否则矩阵与执行面分家", sel.Sel.Name),
				})
			}
			return true
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// scanUmbrellaCalls 判据 6：handler 层的管理面伞使用点与例外清单双向核对。
//
// 方向一：用了 requireAdmin（伞）但**未在例外清单登记** ⇒ 红。
// 方向二：清单登记的函数名在代码里**已不存在** ⇒ 红（清单漂移）。
func scanUmbrellaCalls(root string) ([]Violation, error) {
	var out []Violation
	dir := filepath.Join(root, handlerRoot)
	if _, err := os.Stat(dir); err != nil {
		return nil, nil
	}
	used := map[string]bool{}
	err := filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			if info.Name() == "testdata" || strings.HasPrefix(info.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		fset := token.NewFileSet()
		f, perr := parser.ParseFile(fset, p, nil, parser.SkipObjectResolution)
		if perr != nil {
			return ekiterrors.Wrapf(perr, "解析 %s", p)
		}
		rel, _ := filepath.Rel(root, p)
		for _, decl := range f.Decls {
			fd, ok := decl.(*ast.FuncDecl)
			if !ok || fd.Body == nil {
				continue
			}
			hit := false
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				id, ok := call.Fun.(*ast.Ident)
				if !ok || id.Name != "requireAdmin" {
					return true
				}
				hit = true
				return true
			})
			if hit {
				used[fd.Name.Name] = true
				if reason, ok := UmbrellaExceptions[fd.Name.Name]; !ok {
					out = append(out, Violation{
						File: rel, Line: fset.Position(fd.Pos()).Line, Rule: RuleUmbrellaUnregistered,
						Msg: fmt.Sprintf("管理面端点 %s 用了伞判定（requireAdmin）却未登记例外理由——"+
							"单域端点必须声明自己的域能力词（skill.manage/mcp.manage/…）", fd.Name.Name),
					})
				} else if strings.TrimSpace(reason) == "" {
					out = append(out, Violation{
						File: rel, Line: fset.Position(fd.Pos()).Line, Rule: RuleUmbrellaUnregistered,
						Msg: fmt.Sprintf("管理面端点 %s 的伞例外理由为空（空理由等于没声明）", fd.Name.Name),
					})
				}
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	// 方向二：登记项在代码里已不存在 ⇒ 清单漂移（永不报警的活规则）。
	for name := range UmbrellaExceptions {
		if !used[name] {
			out = append(out, Violation{
				File: "internal/tooling/rbaccheck/rbaccheck.go", Rule: RuleUmbrellaStale,
				Msg: fmt.Sprintf("伞例外清单登记的 %s 在 handler 层已不存在（清单漂移）——"+
					"要么该端点改用域能力词，要么删掉这条登记", name),
			})
		}
	}
	return out, nil
}

// teamJudgmentFuncs 队内角色判定函数（service.TeamSvc 的判定面）。
var teamJudgmentFuncs = map[string]bool{
	"IsMember": true, "IsOwner": true, "IsTeamAdmin": true,
}

// scanTeamJudgments 判据 7：队内角色判定点与登记表双向核对。
//
// 方向一：handler 层出现队内判定调用（deps.Teams.IsMember/IsOwner/IsTeamAdmin）但
// **未在登记表登记** ⇒ 红（第二套权限面不得无声 sprawl）。
// 方向二：登记项在代码里**已不存在** ⇒ 红（表不腐化成永不报警的活规则）。
func scanTeamJudgments(root string) ([]Violation, error) {
	var out []Violation
	dir := filepath.Join(root, handlerRoot)
	if _, err := os.Stat(dir); err != nil {
		return nil, nil
	}
	used := map[string]bool{}
	err := filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			if info.Name() == "testdata" || strings.HasPrefix(info.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		fset := token.NewFileSet()
		f, perr := parser.ParseFile(fset, p, nil, parser.SkipObjectResolution)
		if perr != nil {
			return ekiterrors.Wrapf(perr, "解析 %s", p)
		}
		rel, _ := filepath.Rel(root, p)
		for _, decl := range f.Decls {
			fd, ok := decl.(*ast.FuncDecl)
			if !ok || fd.Body == nil {
				continue
			}
			hit := false
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok || !teamJudgmentFuncs[sel.Sel.Name] {
					return true
				}
				// 必须是 deps.Teams.<判定面> 形态（避免误伤同名方法）。
				if x, ok := sel.X.(*ast.SelectorExpr); !ok {
					return true
				} else if id, ok := x.X.(*ast.Ident); !ok || id.Name != "deps" || x.Sel.Name != "Teams" {
					return true
				}
				hit = true
				return true
			})
			if !hit {
				continue
			}
			used[fd.Name.Name] = true
			reason, ok := TeamJudgmentRegistry[fd.Name.Name]
			if !ok {
				out = append(out, Violation{
					File: rel, Line: fset.Position(fd.Pos()).Line, Rule: RuleTeamJudgmentUnregistered,
					Msg: fmt.Sprintf("队内角色判定点 %s 未在登记表登记——第二套权限面（队内角色）"+
						"必须显式可枚举：要么走标准守卫（requireTeamManager/requireTeamAdmin），"+
						"要么在 TeamJudgmentRegistry 登记理由", fd.Name.Name),
				})
			} else if strings.TrimSpace(reason) == "" {
				out = append(out, Violation{
					File: rel, Line: fset.Position(fd.Pos()).Line, Rule: RuleTeamJudgmentUnregistered,
					Msg: fmt.Sprintf("队内角色判定点 %s 的登记理由为空（空理由等于没声明）", fd.Name.Name),
				})
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	for name := range TeamJudgmentRegistry {
		if !used[name] {
			out = append(out, Violation{
				File: "internal/tooling/rbaccheck/rbaccheck.go", Rule: RuleTeamJudgmentStale,
				Msg: fmt.Sprintf("队内判定登记表登记的 %s 在 handler 层已不存在（清单漂移）——"+
					"要么该判定点改了写法（登记同步），要么删掉这条登记", name),
			})
		}
	}
	return out, nil
}

// findRepoRoot 从 start 向上找 go.mod。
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

// Main 是命令行入口（`go run ./cmd/tool rbac-check`）：退出码 0=通过，1=有缺口。
func Main(args []string) int {
	fs := flag.NewFlagSet("rbac-check", flag.ContinueOnError)
	root := fs.String("root", "", "仓根目录（默认从当前目录向上找 go.mod）")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	repoRoot := *root
	if repoRoot == "" {
		var err error
		repoRoot, err = findRepoRoot(".")
		if err != nil {
			fmt.Fprintln(os.Stderr, "rbac-check:", err)
			return 2
		}
	}
	rep, err := Check(repoRoot)
	if err != nil {
		fmt.Fprintln(os.Stderr, "rbac-check:", err)
		return 2
	}
	if len(rep.Violations) == 0 {
		fmt.Printf("rbac-check: 通过（能力词 %d 条全部有生产消费点；矩阵单调、词表闭合、无装饰词；"+
			"handler 层无裸角色比较；扫描生产文件 %d 个）\n", rep.PermissionCount, rep.ScannedFiles)
		return 0
	}
	fmt.Fprintf(os.Stderr, "rbac-check: %d 处权限矩阵缺口\n", len(rep.Violations))
	for _, v := range rep.Violations {
		fmt.Fprintln(os.Stderr, "  "+v.String())
	}
	return 1
}
