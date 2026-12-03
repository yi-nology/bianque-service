package runner

// 段面前后端契约测试（批次二百九十六立；批次四百七十三重写——两侧判据都从
// 「手抄 / 钉路径」换成「派生 / 按内容定位」）。
//
// # 契约是什么
//
// 后端在组装上下文时给每一段（灵魂 / 专家提示 / 技能正文 / 本轮指令 …）记字数，
// 前端把这些字数渲染成「上下文构成」读数（占比 + 窗口压力）。两边的**段名集合**
// 必须双向相等：
//
//   - 后端有段而前端没有 ⇒ 该段**永远不渲染** ⇒ 占比失真（用户看到的构成比例
//     是错的，且缺的段位越"重要"越看不出来——三段静默丢渲染是这个用例立起来
//     的原因，2026-10-11 差距审计实锤）；
//   - 前端有键而后端不产 ⇒ **死配置**（永远渲染不出来的段位表噪音）。
//
// # 本次重写解决的两个真缺口（都是「判据无牙」形态：不报 ≠ 没问题）
//
// ## ① 后端侧原为**手抄清单** ⇒ 两种漂移都静默
//
// 原实现把后端段名全集写成测试文件里的一份手抄清单（14 段）。手抄清单的致命处
// 是**它记的是"清单当时的答案"，不是"装配面现在真的写了什么"**：
//
//   - 装配面在**条件分支**里新增段（只有某专家 / 某 flag 才有）⇒ 运行期采样
//     只跑一个专家的一条请求 ⇒ 采不到 ⇒ 旧判据**不响** ⇒ 前端缺该段渲染
//     ⇒ 占比失真（**这正是本用例当初要防的失败形态**）；
//   - 装配面**删掉**某段而手抄清单没跟着改 ⇒ 前端留死配置键 ⇒ 旧判据**不响**。
//
// ⇒ 后端侧改为 **AST 派生**：扫本包非测试源码，取全部
//   `seg.add("X", …)` 的字面量 + `ctxSegs["X"] = …` 的字面量。
//   AST 扫描**与分支无关** ⇒ 条件分支里的段也收得到；派生的是**装配面现在
//   真的写了什么**，不是任何人的记忆。
//
// ## ② 前端侧原为**钉死文件路径** ⇒ 假红
//
// 原实现硬编码读 `web/src/components/session/ContextCompositionBar.tsx`。
// 批次四百七十一把「会话头构成条」整块移除、模块收窄为共享读数面后，该文件
// 被改名 `contextComposition.tsx` ⇒ 旧判据**红在 os.ReadFile**（红因是路径，
// 不是契约）——**契约本身依然成立**（SEGMENTS 表随模块一起搬走了），门禁却报红。
// 这是"假红"形态：门禁因为改名而红、掩盖了"契约还成立吗"这个真问题，
// 久了团队会开始绕它（**绕过的门禁等于没有门禁**）。
//
// ⇒ 前端侧改为**按内容定位**：在 `web/src/` 下找**定义** `SEGMENTS` 的文件。
//   改名不红；**找不到才红**——那时才是真的"前端没有段位表了"，前端缺渲染成立。
//
// # 三条判据
//
//  1. AST 全集 ⊆ 前端键集  ⇒ 后端产的段前端必须都渲染（缺渲染 = 占比失真）；
//  2. 前端键集 ⊆ AST 全集  ⇒ 前端的键后端必须真产（死配置）；
//  3. 运行期产出 ⊆ AST 全集 ⇒ 运行期出现的段名必须在全集里（动态拼名兜底）。
//
// 1+2 合起来就是「双向相等」；3 兜住"运行期拼出来的、不在源码字面量里的"段名。

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// ── 后端侧：段名全集由 AST 派生 ─────────────────────────────────────────────

// segCounterTypeName 段位累加器的类型名（段位写入点都经它的 add 方法）。
const segCounterTypeName = "segCounter"

// backendSegNames 派生后端段名全集。
//
// 派生面 = 本包非测试源码里的两处写入点：
//
//	① seg.add("X", …)        —— 装配面（assemble.go）的段位写入
//	② ctxSegs["X"] = …       —— Run 面（runner.go）追加的两段（todo/tools）
//
// 两条都是**字面量**取名（运行期拼名由判据 3 兜底）⇒ AST 静态收集即全集，
// 且**与分支无关**：条件分支里的段同样收得到（这正是手抄清单做不到的地方）。
func backendSegNames(t *testing.T) map[string]bool {
	t.Helper()
	fset := token.NewFileSet()
	// parser.ParseDir 已被 Go 1.25 弃用（staticcheck SA1019）——逐文件 ParseFile
	// 等价收集（同目录同过滤口径），行为不变。
	var pkgFiles []*ast.File
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("列 runner 包源码（派生段名全集）: %v", err)
	}
	for _, e := range entries {
		n := e.Name()
		if !strings.HasSuffix(n, ".go") || strings.HasSuffix(n, "_test.go") {
			continue
		}
		f, perr := parser.ParseFile(fset, n, nil, parser.SkipObjectResolution)
		if perr != nil {
			t.Fatalf("解析 runner 包源码 %s（派生段名全集）: %v", n, perr)
		}
		pkgFiles = append(pkgFiles, f)
	}

	// 收集「类型是 segCounter 的标识符」——seg.add 的接收者必须是它们之一，
	// 免得把包里将来出现的别的 .add( 方法误收成段位。
	segTyped := map[string]bool{}
	for _, f := range pkgFiles {
		ast.Inspect(f, func(n ast.Node) bool {
			switch node := n.(type) {
			case *ast.ValueSpec:
				if id, ok := node.Type.(*ast.Ident); ok && id.Name == segCounterTypeName {
					for _, name := range node.Names {
						segTyped[name.Name] = true
					}
				}
			case *ast.AssignStmt:
				// seg := segCounter{} / seg = segCounter{}
				for _, rhs := range node.Rhs {
					cl, ok := rhs.(*ast.CompositeLit)
					if !ok {
						continue
					}
					id, ok := cl.Type.(*ast.Ident)
					if !ok || id.Name != segCounterTypeName {
						continue
					}
					for _, lhs := range node.Lhs {
						if lid, ok := lhs.(*ast.Ident); ok {
							segTyped[lid.Name] = true
						}
					}
				}
			case *ast.FuncDecl:
				// 命名返回值 seg segCounter（assembleSegs 的段位累加器）
				if node.Type.Results == nil {
					return true
				}
				for _, field := range node.Type.Results.List {
					id, ok := field.Type.(*ast.Ident)
					if !ok || id.Name != segCounterTypeName {
						continue
					}
					for _, name := range field.Names {
						segTyped[name.Name] = true
					}
				}
			}
			return true
		})
	}

	names := map[string]bool{}
	for _, f := range pkgFiles {
		ast.Inspect(f, func(n ast.Node) bool {
			switch node := n.(type) {
			case *ast.CallExpr:
				// ① seg.add("X", …)
				sel, ok := node.Fun.(*ast.SelectorExpr)
				if !ok || sel.Sel.Name != "add" || len(node.Args) == 0 {
					return true
				}
				recv, ok := sel.X.(*ast.Ident)
				if !ok || !segTyped[recv.Name] {
					return true
				}
				lit, ok := node.Args[0].(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					return true
				}
				if key, err := strconv.Unquote(lit.Value); err == nil {
					names[key] = true
				}
			case *ast.AssignStmt:
				// ② ctxSegs["X"] = …
				for _, lhs := range node.Lhs {
					idx, ok := lhs.(*ast.IndexExpr)
					if !ok {
						continue
					}
					id, ok := idx.X.(*ast.Ident)
					if !ok || id.Name != "ctxSegs" {
						continue
					}
					lit, ok := idx.Index.(*ast.BasicLit)
					if !ok || lit.Kind != token.STRING {
						continue
					}
					if key, err := strconv.Unquote(lit.Value); err == nil {
						names[key] = true
					}
				}
			}
			return true
		})
	}
	if len(names) == 0 {
		t.Fatal("AST 未派生出任何段名（派生面与源码形态漂移？判据已无牙，须立刻修）")
	}
	return names
}

// ── 前端侧：段位表按内容定位 ────────────────────────────────────────────────

// frontendRoot 前端源码根（测试进程工作目录 = 包目录，三级上溯到仓根）。
const frontendRoot = "../../../../bianque-frontend/src"

// segDeclRe 前端段位表的声明形态（const/let/var SEGMENTS = [...]）。
// 用声明词兜住注释里的同名词（注释提到 SEGMENTS 不算定义）。
var segDeclRe = regexp.MustCompile(`\b(?:const|let|var)\s+SEGMENTS\b`)

// segKeyRe 段位表条目的键（{ key: 'x', … }）。
var segKeyRe = regexp.MustCompile(`\{\s*key\s*:\s*['"]([a-z_]+)['"]`)

// segKeyAnyRe 同上但不限定键的字符集——用来发现「键形态漂移」（如大写/带数字）。
var segKeyAnyRe = regexp.MustCompile(`key\s*:\s*['"]([^'"]*)['"]`)

// segKeyShapeRe 段位键的合法形态（小写 + 下划线）。
var segKeyShapeRe = regexp.MustCompile(`^[a-z_]+$`)

// frontendSegments 定位前端段位表并解析其键集。
//
// 返回（键集, 所在文件相对仓根的路径）。找不到定义 ⇒ 直接红（前端没有段位表了）。
func frontendSegments(t *testing.T) (map[string]bool, string) {
	t.Helper()
	var hits []string
	keys := map[string]bool{}
	err := filepath.Walk(frontendRoot, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			switch info.Name() {
			case "node_modules", "dist", "build", ".git":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".ts") && !strings.HasSuffix(path, ".tsx") {
			return nil
		}
		if strings.HasSuffix(path, ".test.ts") || strings.HasSuffix(path, ".test.tsx") {
			return nil // 测试文件里的同名夹具不是段位表（否则将来一份 fixture 就把判据打成"不唯一"）
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		src := string(raw)
		if !segDeclRe.MatchString(src) {
			return nil
		}
		block, ok := extractSegmentsBlock(src)
		if !ok {
			return nil
		}
		rel, _ := filepath.Rel(filepath.Join(frontendRoot, "..", ".."), path)
		hits = append(hits, rel)
		for _, m := range segKeyAnyRe.FindAllStringSubmatch(block, -1) {
			if !segKeyShapeRe.MatchString(m[1]) {
				t.Fatalf("前端段位键形态漂移：key=%q（只接受小写+下划线；判据与前端形态须同步）", m[1])
			}
		}
		for _, m := range segKeyRe.FindAllStringSubmatch(block, -1) {
			keys[m[1]] = true
		}
		return nil
	})
	if err != nil {
		t.Fatalf("遍历前端源码: %v", err)
	}
	switch len(hits) {
	case 0:
		t.Fatalf("前端找不到段位表定义（%s 下无 `const SEGMENTS = [...]`）——后端段位将无渲染，契约破", frontendRoot)
	case 1:
		// 唯一命中：正常。
	default:
		t.Fatalf("前端段位表定义不唯一（命中 %d 处：%v）——判据面对多真相，须人工收敛", len(hits), hits)
	}
	if len(keys) == 0 {
		t.Fatalf("前端段位表解析出 0 个键（段位表形态与判据漂移？）")
	}
	return keys, hits[0]
}

// extractSegmentsBlock 从源码里切出 SEGMENTS 的数组字面量文本。
// 定位方式：声明词之后第一个 `=` 之后的第一个 `[`，再按括号配平（含字符串字面量）切到闭合。
func extractSegmentsBlock(src string) (string, bool) {
	loc := segDeclRe.FindStringIndex(src)
	if loc == nil {
		return "", false
	}
	rest := src[loc[1]:]
	eq := strings.Index(rest, "=")
	if eq < 0 {
		return "", false
	}
	rest = rest[eq+1:]
	open := strings.Index(rest, "[")
	if open < 0 {
		return "", false
	}
	rest = rest[open:]
	depth := 0
	var quote byte
	for i := 0; i < len(rest); i++ {
		c := rest[i]
		if quote != 0 {
			if c == '\\' {
				i++
				continue
			}
			if c == quote {
				quote = 0
			}
			continue
		}
		switch c {
		case '\'', '"', '`':
			quote = c
		case '[':
			depth++
		case ']':
			depth--
			if depth == 0 {
				return rest[:i+1], true
			}
		}
	}
	return "", false
}

// ── 判据 ────────────────────────────────────────────────────────────────────

func TestCompositionSegContract(t *testing.T) {
	if _, err := os.Stat(frontendRoot); err != nil {
		t.Skip("前端兄弟仓不在位——段位表契约面由 bianque-frontend 仓承接")
	}
	back := backendSegNames(t)
	front, frontFile := frontendSegments(t)
	t.Logf("后端段名全集（AST 派生，%d 段）%v", len(back), sortedKeys(back))
	t.Logf("前端段位表：%s（%d 键）%v", frontFile, len(front), sortedKeys(front))

	var missing, dead []string
	for k := range back {
		if !front[k] {
			missing = append(missing, k)
		}
	}
	for k := range front {
		if !back[k] {
			dead = append(dead, k)
		}
	}
	sort.Strings(missing)
	sort.Strings(dead)
	if len(missing) > 0 {
		t.Errorf("后端段名前端缺渲染（构成条丢段 → 占比失真）: %v", missing)
	}
	if len(dead) > 0 {
		t.Errorf("前端臆造段（死配置，后端不产）: %v", dead)
	}

	// 运行期产出 ⊆ AST 全集（运行期拼出来的段名兜底）。
	r := testRunnerForTools(t)
	def, ok := r.reg.Get("specialists/io-analysis")
	if !ok {
		t.Fatal("io-analysis 未注册")
	}
	_, _, _, segs := r.assembleSegs(context.Background(), def, RunRequest{AgentSlug: def.Slug, Host: "h1",
		CustomInstruction: "设定", PinnedSkills: []string{"brainstorming"}})
	for k := range segs {
		if !back[k] {
			t.Errorf("assembleSegs 产出契约外段名 %q（源码里有动态拼名？请登记进派生面）", k)
		}
	}
	// 契约集合里的 query 在 assembleSegs 一定产出（query 段恒在）。
	if _, ok := segs["query"]; !ok {
		t.Error("query 段应恒产出")
	}
}

// sortedKeys 把集合排序输出（失败信息可读）。
func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
