// 架构治理检查器：消费 docs/architecture-policy.yaml 的 rules 段逐条执行
// （原 scripts/arch-check.py 的 Go 化——提交门禁不再依赖 python3）。
//
//   - forbid_import_regex：Go 导入扫描（scope 目录递归，ignore_test 跳过 _test.go）；
//   - forbid_call_regex：源码调用扫描（web 侧 fetch 纪律），allow_paths 白名单；
//   - negative_follow：结构化负向前置（anchor 命中后不得紧跟 forbid_follow 前缀）
//     ——RE2 不支持 (?!...)，前瞻语义以此字段表达；
//   - thresholds.scan_roots：超长文件清单 + god object 清单（方法数/类型）。
//     max_file_lines 与 max_methods_per_type 为两条独立判据——
//     「1026 行的装配函数」与「单类型 175 个方法」是形态完全不同的两类结构债，
//     合并成一条阈值会互相掩盖。enforce=true 时超阈值即阻断。
//
// 正则契约：policy 内 pattern 一律 RE2 语法（Go regexp 原生）。
// 违反任一阻断性规则 → 非零退出并列出全部违规；--report 看全量清单。
//
// 入口形态（批次三百五十六 cmd 入口收拢）：实现下沉为可导入包，Main(args) 返回
// 退出码；命令行面由 internal/tooling 族门面分发（bianque tool archcheck …）。
//
// ── 待办：判据改用 agent-harness 的可导入包（harness v0.5.0 起可导入）──
//
// harness 的 archcheck/ 包与本包**判据同构**（modules[].requires 的 AST 判定、
// ext: 前缀按 org 段 + `p+"/"` 边界匹配、未登记包目录兜底），上游 0ca7062 的
// 提交说明写明「宿主仓 bianque 正是各写一遍的那个」。本轮已完成全部前置：
//
//  1. policy 已适配 harness 的 schema——补 dependency_direction 段
//     （ext_prefixes 收编原先硬编码在 deps.go 里的矩阵三域）、ignore_dirs
//     （biz/cmd/tools 显式豁免）、scan_roots 收敛（去掉生成码 biz/ 与 0 个 .go
//     文件的 web/src；god_object_scan_roots 字段随之删除，两版回退逻辑一致）；
//  2. 判据差异已实测：harness 版对同一份 policy 报 77 处 → 豁免+登记后 0 处，
//     god object 的 6 处生成码噪音消失，超长文件从 32 项收敛到 3 项真实手写文件。
//
// 切换的**唯一阻塞**：harness v0.5.0 的 Rule 结构只有 forbid_import_regex /
// forbid_regex / negative_follow，**没有 forbid_call_regex 与 allow_paths**——
// 本仓规则 agent-memory-single-entry 与 web-fetch-client-only 正是用这两个字段
// 承载的（前者要「只经 memstore 进入」的路径白名单，后者要 web/src 下的裸 fetch
// 禁令 + 三个豁免路径）。harness 版自校验已把它们判为「无执行体，一条都判不了」。
//
// 故切换需两步：① harness 侧补这两个字段并发版 v0.6.0；② 本仓 require v0.6.0
// 后把本包实现替换为调 harness 的 Load/Run/WriteReport（policy 无需再改）。
// 在此之前本包是唯一执行体——**不要在本包与 harness 版之间做「双跑对比」**，
// 那正是「各判一套、漂移到没人发现」的老路。
// 架构治理检查器：消费 docs/architecture-policy.yaml 的 rules 段逐条执行
// （原 scripts/arch-check.py 的 Go 化——提交门禁不再依赖 python3）。
//
//   - forbid_import_regex：import 路径判定（AST，不是逐行正则）；
//   - forbid_regex：源码文本判定（逐行；注释行不判）；
//   - scope_exclude：判定面内的例外路径（精确文件或目录前缀）；
//   - negative_follow：结构化负向前置（anchor 命中后不得紧跟 forbid_follow 前缀）
//     ——RE2 不支持 (?!...)，前瞻语义以此字段表达；
//   - thresholds.scan_roots：超长文件清单 + god object 清单（方法数/类型）。
//     max_file_lines 与 max_methods_per_type 为两条独立判据——
//     「1026 行的装配函数」与「单类型 175 个方法」是形态完全不同的两类结构债，
//     合并成一条阈值会互相掩盖。enforce=true 时超阈值即阻断。
//
// 正则契约：policy 内 pattern 一律 RE2 语法（Go regexp 原生）。
// 违反任一阻断性规则 → 非零退出并列出全部违规；--report 看全量清单。
//
// 入口形态（批次三百五十六 cmd 入口收拢）：实现下沉为可导入包，Main(args) 返回
// 退出码；命令行面由 internal/tooling 族门面分发（bianque tool archcheck …）。
//
// ── 判据面与 agent-harness/archcheck 同构：policy 是两个执行体共用的单一事实源 ──
//
// 上游 0ca7062 的提交说明写明「宿主仓 bianque 正是各写一遍的那个」。本轮先对齐
// **判据面**（不是执行体）：字段集、判据对象、豁免语义、文件选取口径全部与
// harness 一致，于是 docs/architecture-policy.yaml 成为两个执行体共用的单一
// 事实源——换执行体不必改 policy，policy 也不必「各写一遍」。
//
// 对齐前实测到三处会让「同一份 policy 两边判出不同结果」的差异，本轮全部收口：
//
//  1. 判据对象：forbid_import_regex 的匹配对象是 **import 路径**（无引号），
//     不是源码行。行文本判据会漏掉 `import e "x"` / 块内裸路径 / 空白导入等
//     写法（门禁变绿），也会把注释里提到路径的行误判成依赖（门禁变红）。
//     两边现均按 AST import 路径判。
//  2. 字段集：harness 无 forbid_call_regex / allow_paths，本包原两条规则正是
//     用这两个字段承载的（agent-memory-single-entry / web-fetch-client-only）。
//     现改用既有字段表达：前者 = forbid_import_regex + scope_exclude，
//     后者 = forbid_regex + scope_exclude。
//  3. negative_follow 的生效面：只在**文本判据**分支生效——AST 分支的判据对象
//     是 import 路径，源码行上的锚不在其中。旧实现两分支都应用，与 harness 分叉；
//     现两边统一为「只文本分支应用」，且 policy 侧的 anchor 约定为「命中串的
//     完整前缀」（见 neutralized 的注释）。
//
// 双执行体一致性由 internal/tooling/archcheck/parity_test.go 钉住：同一份
// policy、同一组夹具，两边判定必须逐条一致（含「必然违反」必触发、「合规」
// 必不触发）。判据面漂移由此从「没人发现的静默差异」变成**红灯**。
package archcheck

import (
	"fmt"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

type negFollow struct {
	Anchor       string `yaml:"anchor"`        // 命中文本锚（须为命中串的完整前缀，如 internal/engine/）
	ForbidFollow string `yaml:"forbid_follow"` // 锚后不得出现的前缀，如 statemachine/
}

// rule 一条门禁规则。
//
// 字段集与 agent-harness/archcheck 的 Rule **刻意同构**：policy 是两个执行体
// 共用的单一事实源，字段名一旦在本包另立一套，就等于回到「各写一遍」的老路。
// 本包消费的字段：severity（error 阻断 / warn 仅报告）、scope、scope_exclude、
// include、ignore_test、only_test、forbid_import_regex、forbid_regex、
// negative_follow。
type rule struct {
	ID             string      `yaml:"id"`
	Desc           string      `yaml:"desc"`
	Severity       string      `yaml:"severity"`
	Scope          []string    `yaml:"scope"`
	ScopeExclude   []string    `yaml:"scope_exclude"`
	Include        []string    `yaml:"include"`
	IgnoreTest     bool        `yaml:"ignore_test"`
	OnlyTest       bool        `yaml:"only_test"`
	ForbidImportRe string      `yaml:"forbid_import_regex"`
	ForbidRegex    string      `yaml:"forbid_regex"`
	NegativeFollow []negFollow `yaml:"negative_follow"`
}

type thresholds struct {
	MaxFileLines      int      `yaml:"max_file_lines"`
	MaxMethodsPerType int      `yaml:"max_methods_per_type"`
	ScanRoots         []string `yaml:"scan_roots"`
	// GodObjectScanRoots 单独列出：god object 判据**必须排除生成码**。
	// biz/ 由 hz 生成，一个 API client 接口就挂 190 个方法——把它计入阈值，
	// 真信号（Scheduler 175）会被生成噪音淹没，门禁随即失去意义。
	GodObjectScanRoots []string `yaml:"god_object_scan_roots"`
	Enforce            bool     `yaml:"enforce"`
}

type policyFile struct {
	Modules    []moduleDecl `yaml:"modules"`
	Rules      []rule       `yaml:"rules"`
	Thresholds thresholds   `yaml:"thresholds"`
	// DependencyDirection 段此前在宿主侧是**死条文**（struct 里没这个字段，
	// 于是 policy 里的 ext_prefixes / ignore_dirs 对宿主执行体毫无影响）。
	// 现接上：受管外部包面与豁免目录都从 policy 读，执行体不再硬编码。
	DependencyDirection dependencyDirection `yaml:"dependency_direction"`
}

// dependencyDirection policy 的依赖方向段：受管外部包面 + 豁免目录。
type dependencyDirection struct {
	Enabled     bool     `yaml:"enabled"`
	Severity    string   `yaml:"severity"`
	Desc        string   `yaml:"desc"`
	IgnoreDirs  []string `yaml:"ignore_dirs"`
	ExtPrefixes []string `yaml:"ext_prefixes"`
}

type violation struct {
	path string
	line int
	text string
}

// repoRoot 从当前目录向上找 go.mod 定位仓库根（等价原脚本相对脚本路径定位）。
func repoRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("未找到 go.mod（请在仓库内运行）")
		}
		dir = parent
	}
}

// iterFiles 列出判定面内的文件：目录递归 + include 文件名模式。
//
// 与 harness 同口径的四点（分叉即漂移）：
//   - include 匹配的是**文件名**（filepath.Match(name)），不是相对路径——
//     写成 "*/*.go" 会一条都匹配不上，规则静默变成永不报警的活规则；
//   - include 为空 = 该 scope 下**全部文件**（不是只 *.go）；
//   - 隐藏文件/目录与 node_modules/dist 一律跳过（编辑器残留不该让门禁误报）；
//   - ignore_test 只在 ignore_test=true 时生效（only_test 由 inTestScope 兜底）。
func iterFiles(root string, includes []string, ignoreTest bool) []string {
	var out []string
	info, err := os.Stat(root)
	if err != nil {
		return out
	}
	if !info.IsDir() {
		return append(out, root)
	}
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			name := d.Name()
			if p != root && (strings.HasPrefix(name, ".") || name == "node_modules" || name == "dist") {
				return fs.SkipDir
			}
			return nil
		}
		name := d.Name()
		if strings.HasPrefix(name, ".") {
			return nil
		}
		if ignoreTest && strings.HasSuffix(name, "_test.go") {
			return nil
		}
		if len(includes) == 0 {
			out = append(out, p)
			return nil
		}
		for _, pat := range includes {
			if ok, _ := filepath.Match(pat, name); ok {
				out = append(out, p)
				break
			}
		}
		return nil
	})
	return out
}

// inTestScope 判定文件是否在规则的测试面内（三态，与 harness 同口径）。
//
//	only_test=true                       → 只扫测试文件
//	only_test=false 且 ignore_test=true  → 只扫生产文件
//	两者皆 false                         → 生产与测试**都**扫
//
// 第三态是旧实现的坑：把 only_test 当成「必须等于 isTest」，于是「两者皆 false」
// 时所有测试文件被整体跳过——声明了「也要覆盖测试文件」的规则集体失效，
// 真实违规就躺在仓里。失败形态是门禁**变绿**。
func inTestScope(r rule, path string) bool {
	isTest := strings.HasSuffix(path, "_test.go")
	switch {
	case r.OnlyTest:
		return isTest
	case r.IgnoreTest:
		return !isTest
	default:
		return true
	}
}

// ruleFiles 选出规则判定面内的文件：scope ∩ include ∩ scope_exclude ∩ 测试面。
func ruleFiles(root string, r rule) ([]string, error) {
	var out []string
	for _, scope := range r.Scope {
		base := filepath.Join(root, scope)
		for _, path := range iterFiles(base, r.Include, r.IgnoreTest && !r.OnlyTest) {
			rel, err := filepath.Rel(root, path)
			if err != nil {
				continue
			}
			if excluded(r.ScopeExclude, rel) {
				continue
			}
			if !inTestScope(r, path) {
				continue
			}
			out = append(out, path)
		}
	}
	return out, nil
}

// excluded 判路径是否落在 scope_exclude 里（精确文件或目录前缀）。
//
// 判据与 harness 同口径：rel == ex（精确文件）或 rel 以 ex+"/" 开头（目录）。
// 目录前缀必须带分隔符，否则 "web/src/api" 会顺带放行 "web/src/apifoo.ts"——
// 一条被静默放宽的声明等于没有声明。
func excluded(excludes []string, rel string) bool {
	rel = filepath.ToSlash(rel)
	for _, ex := range excludes {
		ex = strings.TrimSuffix(filepath.ToSlash(ex), "/")
		if ex == "" {
			continue
		}
		if rel == ex || strings.HasPrefix(rel, ex+"/") {
			return true
		}
	}
	return false
}

// neutralized 判断命中位置是否落在 negative_follow 豁免内。
//
// 形态是「anchor 紧跟 forbid_follow」，命中位置（被禁词）落在 forbid_follow 里。
// 故要问的是：命中位置**之前**是否存在一处 anchor，其后紧跟 forbid_follow。
//
// 为什么 anchor 必须是命中串的**完整前缀**（而不是旧实现那样「命中串以 anchor
// 收尾」）：anchor 写在命中串内部时，两个执行体的豁免判定会分叉——AST 分支的
// 判据对象是 import 路径，源码行上的锚不在其中；文本分支则看得到行。于是同一
// 份 policy 两边会判出不同结果。故 policy 侧统一约定：anchor 写「命中串的完整
// 前缀」，本包与 harness 用同一套判定。
func neutralized(text string, start int, nfs []negFollow) bool {
	for _, nf := range nfs {
		off := 0
		for {
			i := strings.Index(text[off:], nf.Anchor)
			if i < 0 {
				break
			}
			a := off + i
			if a > start {
				break // 后续 anchor 更靠右，不可能覆盖本次命中
			}
			rest := text[a+len(nf.Anchor):]
			if strings.HasPrefix(rest, nf.ForbidFollow) {
				return true
			}
			off = a + 1
		}
	}
	return false
}

// checkImportRule 按 **import 路径** 判定 forbid_import_regex 规则。
//
// 判据对象是 AST 里的 import 路径字符串（不含引号），不是源码行：
//   - 行文本判据会漏掉 `import e "x"` / 块内裸路径 / 空白导入等写法——漏掉的
//     形态不是「少见写法」，而是本仓自己在用的主流写法，于是这条规则对相当
//     一部分文件从来没生效过（失败形态是门禁**变绿**）；
//   - 行文本判据还会把注释里提到路径的行误判成依赖（门禁变红）。
//
// negative_follow 在本分支**不生效**：判据对象是路径，源码行上的锚不在其中。
// 豁免要生效请走 forbid_regex 文本分支。
func checkImportRule(root string, r rule) ([]violation, error) {
	re, err := regexp.Compile(r.ForbidImportRe)
	if err != nil {
		return nil, fmt.Errorf("规则 %s forbid_import_regex 非法: %w", r.ID, err)
	}
	files, err := ruleFiles(root, r)
	if err != nil {
		return nil, err
	}
	var out []violation
	fset := token.NewFileSet()
	for _, path := range files {
		src, rerr := os.ReadFile(path)
		if rerr != nil {
			return nil, rerr
		}
		f, perr := parser.ParseFile(fset, path, src, parser.SkipObjectResolution)
		if perr != nil {
			// 解析失败必须响亮失败：静默跳过 = 该文件对本规则隐形，
			// 而「门禁给不出结论却显示通过」是最坏的失败形态。
			return nil, fmt.Errorf("规则 %s 解析 %s 失败（门禁给不出结论，不得静默跳过）: %w", r.ID, path, perr)
		}
		rel, _ := filepath.Rel(root, path)
		for _, im := range f.Imports {
			p, uerr := strconv.Unquote(im.Path.Value)
			if uerr != nil {
				continue
			}
			if !re.MatchString(p) {
				continue
			}
			out = append(out, violation{
				path: rel,
				line: fset.Position(im.Path.Pos()).Line,
				text: fmt.Sprintf("import %q（禁止的依赖路径）", p),
			})
		}
	}
	return out, nil
}

// checkTextRule 按源码文本判定 forbid_regex 规则（逐行；注释行不判）。
//
// 文本分支是「调用面」规则的落点（如 web 侧裸 fetch 禁令）：它判的是源码里
// 出现的调用形态，不是 import 路径。negative_follow 在本分支生效。
func checkTextRule(root string, r rule) ([]violation, error) {
	re, err := regexp.Compile(r.ForbidRegex)
	if err != nil {
		return nil, fmt.Errorf("规则 %s forbid_regex 非法: %w", r.ID, err)
	}
	files, err := ruleFiles(root, r)
	if err != nil {
		return nil, err
	}
	var out []violation
	for _, path := range files {
		raw, rerr := os.ReadFile(path)
		if rerr != nil {
			return nil, rerr
		}
		rel, _ := filepath.Rel(root, path)
		for i, line := range strings.Split(string(raw), "\n") {
			trimmed := strings.TrimSpace(line)
			if strings.HasPrefix(trimmed, "//") {
				continue // 注释行不判：policy 的说明性中文里出现领域词属正常
			}
			loc := re.FindStringIndex(line)
			if loc == nil {
				continue
			}
			if neutralized(line, loc[0], r.NegativeFollow) {
				continue
			}
			out = append(out, violation{path: rel, line: i + 1, text: trimmed})
		}
	}
	return out, nil
}

// checkRule 执行一条规则。
//
// 两条判据分支的分工与 harness 一致：forbid_import_regex → AST import 路径；
// forbid_regex → 源码文本逐行。两者都没有 = 规则**没有执行体**（policy 写错了
// 字段名）——这是硬错误而非「声明面字段」：静默跳过会让一条规则变成永不报警的
// 活规则，而门禁看上去一切正常（harness 侧把同一情形报为 selfcheck 违规）。
func checkRule(root string, r rule) ([]violation, error) {
	switch {
	case r.ForbidImportRe != "":
		return checkImportRule(root, r)
	case r.ForbidRegex != "":
		return checkTextRule(root, r)
	default:
		return nil, fmt.Errorf("规则 %s 没有执行体（forbid_import_regex / forbid_regex 至少要有一个）：字段名写错会让这条规则永不报警", r.ID)
	}
}

func longFilesReport(root string, scanRoots []string, limit int) []struct {
	path string
	n    int
} {
	var hits []struct {
		path string
		n    int
	}
	for _, sr := range scanRoots {
		base := filepath.Join(root, sr)
		info, err := os.Stat(base)
		if err != nil {
			continue
		}
		if !info.IsDir() {
			if n := countLines(base); n > limit {
				hits = append(hits, struct {
					path string
					n    int
				}{sr, n})
			}
			continue
		}
		_ = filepath.WalkDir(base, func(p string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				if d != nil && d.IsDir() {
					name := d.Name()
					if name == "node_modules" || name == "dist" {
						return filepath.SkipDir
					}
				}
				return nil
			}
			if !strings.HasSuffix(d.Name(), ".go") && !strings.HasSuffix(d.Name(), ".ts") && !strings.HasSuffix(d.Name(), ".tsx") {
				return nil
			}
			if n := countLines(p); n > limit {
				if rel, err := filepath.Rel(root, p); err == nil {
					hits = append(hits, struct {
						path string
						n    int
					}{rel, n})
				}
			}
			return nil
		})
	}
	sort.Slice(hits, func(i, j int) bool { return hits[i].n > hits[j].n })
	return hits
}

func countLines(path string) int {
	raw, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	return strings.Count(string(raw), "\n") + 1
}

// methodRe 匹配方法定义（排除普通函数与接口声明）：`func (recv T) Name(...)`
var methodRe = regexp.MustCompile(`^func\s+\(([^)]*)\)\s+[A-Za-z_]\w*`)

// godObjects 统计「同一类型挂了多少个方法」——god object 的机械判据。
//
// 为什么与 max_file_lines 并列：大文件不等于大对象。宿主仓实测同时存在
// `runApp`（1026 行单函数）与 `Scheduler`（单类型 175 个方法）两类债，形态完全不同。
// 方法数超阈值意味着该类型同时承担过多关注点——任何一次改动的影响面评估都要在它的
// 方法全集上进行，而这个数**可自动发现**，不必等人 review 才发现。
//
// 判据：形如 `func (recv T)` 的方法定义按接收者基类型名聚合；跳过 _test.go 与隐藏残留。
func godObjects(root string, scanRoots []string, limit int) []struct {
	name  string
	count int
} {
	type bucket struct {
		count int
	}
	counts := map[string]*bucket{}
	for _, sr := range scanRoots {
		base := filepath.Join(root, sr)
		info, err := os.Stat(base)
		if err != nil {
			continue
		}
		visit := func(p string) {
			if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
				return
			}
			// 与 Go 工具链同口径：忽略 `.` / `_` 前缀文件（不参与编译的文件，
			// 不应被门禁统计，否则工具残留会虚增 god object 方法数）。
			if bn := filepath.Base(p); strings.HasPrefix(bn, ".") || strings.HasPrefix(bn, "_") {
				return
			}
			raw, err := os.ReadFile(p)
			if err != nil {
				return
			}
			for _, line := range strings.Split(string(raw), "\n") {
				m := methodRe.FindStringSubmatch(line)
				if m == nil {
					continue
				}
				// 捕获组是完整接收者列表，形态有二：
				//   (s *Scheduler) / (svc  SessionSvc)  → 「变量名 类型」，取第 2 段
				//   (Manager[T])                          → 仅类型名，取第 1 段
				// 直接截断会得到变量名（如 s）而非类型名——god object 会全部误聚到
				// 同一个名字上（实测曾把 8964 个方法聚成 "p"），故必须按空白分段取类型。
				fields := strings.Fields(m[1])
				var recv string
				switch {
				case len(fields) >= 2:
					recv = fields[1]
				case len(fields) == 1:
					recv = fields[0]
				default:
					continue
				}
				recv = strings.TrimPrefix(recv, "*")
				recv = strings.TrimPrefix(recv, "[]")
				if i := strings.IndexByte(recv, '['); i > 0 { // 泛型 Manager[T] → Manager
					recv = recv[:i]
				}
				if recv == "" {
					continue
				}
				b := counts[recv]
				if b == nil {
					b = &bucket{}
					counts[recv] = b
				}
				b.count++
			}
		}
		if !info.IsDir() {
			visit(base)
			continue
		}
		_ = filepath.WalkDir(base, func(p string, d os.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() {
				name := d.Name()
				if name == "node_modules" || name == "dist" || strings.HasPrefix(name, ".") {
					return filepath.SkipDir
				}
				return nil
			}
			visit(p)
			return nil
		})
	}
	var hits []struct {
		name  string
		count int
	}
	for name, b := range counts {
		if b.count > limit {
			hits = append(hits, struct {
				name  string
				count int
			}{name, b.count})
		}
	}
	sort.Slice(hits, func(i, j int) bool {
		if hits[i].count != hits[j].count {
			return hits[i].count > hits[j].count
		}
		return hits[i].name < hits[j].name
	})
	return hits
}

// Main 是命令行入口：跑全套架构门禁并给退出码。
//
// 参数面只有 --report（看全量违规清单），故手写解析——不是 flag 包的形态。
func Main(args []string) int {
	reportOnly := len(args) > 0 && args[0] == "--report"
	root, err := repoRoot()
	if err != nil {
		fmt.Fprintln(os.Stderr, "archcheck:", err)
		return 2
	}
	raw, err := os.ReadFile(filepath.Join(root, "docs", "architecture-policy.yaml"))
	if err != nil {
		fmt.Fprintln(os.Stderr, "archcheck: 读 policy:", err)
		return 2
	}
	var p policyFile
	if err := yaml.Unmarshal(raw, &p); err != nil {
		fmt.Fprintln(os.Stderr, "archcheck: policy 解析:", err)
		return 2
	}

	failed := false
	for _, r := range p.Rules {
		violations, err := checkRule(root, r)
		if err != nil {
			fmt.Fprintln(os.Stderr, "archcheck:", err)
			return 2
		}
		warnOnly := strings.EqualFold(r.Severity, "warn")
		if r.Severity != "" && !strings.EqualFold(r.Severity, "error") && !warnOnly {
			fmt.Fprintf(os.Stderr, "archcheck: 规则 %s 的 severity %q 非法（只允许 error / warn / 缺省）\n", r.ID, r.Severity)
			return 2
		}
		if len(violations) > 0 {
			if !warnOnly {
				failed = true
			}
			mark := "❌"
			if warnOnly {
				mark = "⚠"
			}
			fmt.Printf("%s %s：%s\n", mark, r.ID, r.Desc)
			total := len(violations)
			if total > 10 {
				violations = violations[:10]
			}
			for _, v := range violations {
				text := v.text
				if r := []rune(text); len(r) > 120 {
					text = string(r[:120])
				}
				fmt.Printf("   %s:%d: %s\n", v.path, v.line, text)
			}
			if total > 10 {
				fmt.Printf("   …另有 %d 处\n", total-10)
			}
		} else {
			fmt.Printf("✅ %s\n", r.ID)
		}
	}
	// ── 包间依赖方向门禁（modules[].requires 的执行体，AST 判定）──
	//
	// 放在 rules 之后：rules 是逐条 import 禁令，modules 是模块间的拓扑声明，
	// 后者粒度更粗。两者都绿才算通过。
	if len(p.DependencyDirection.ExtPrefixes) == 0 {
		// 受管外部包面为空 = 矩阵域无人管：所有外仓依赖都会落进「第三方库默认
		// 放行」——那正是模块边界消失的样子。静默放行等于没有这条门禁。
		fmt.Fprintln(os.Stderr, "archcheck: policy 的 dependency_direction.ext_prefixes 为空（受管外部包面无人管）")
		return 2
	}
	depViolations, err := dependencyViolations(root, p.Modules, p.DependencyDirection.ExtPrefixes)
	if err != nil {
		// 声明自身不合法 = policy 解析失败，非零退出，不静默降级。
		// 静默降级会让「这张拓扑表没人看」这件事重新变成静默的。
		fmt.Fprintln(os.Stderr, "archcheck: 依赖方向门禁:", err)
		return 2
	}
	// 未登记包兜底：未登记的包对本门禁隐形（任何模块都能 import 它而不被判违规）。
	depViolations = append(depViolations,
		unregisteredPackageViolations(root, p.Modules, p.DependencyDirection.IgnoreDirs)...)
	if len(depViolations) > 0 {
		failed = true
		fmt.Printf("❌ module-dependency-direction：模块间依赖越界（modules[].requires）\n")
		total := len(depViolations)
		shown := depViolations
		if total > 20 {
			shown = shown[:20]
		}
		for _, v := range shown {
			text := v.text
			if r := []rune(text); len(r) > 140 {
				text = string(r[:140])
			}
			fmt.Printf("   %s:%d: %s\n", v.path, v.line, text)
		}
		if total > len(shown) {
			fmt.Printf("   …另有 %d 处\n", total-len(shown))
		}
	} else {
		fmt.Printf("✅ module-dependency-direction\n")
	}

	// ── 结构阈值门禁（超长文件 + god object）──
	th := p.Thresholds
	limit := th.MaxFileLines
	if limit == 0 {
		limit = 1200
	}
	var thHits int
	if len(th.ScanRoots) > 0 {
		if longs := longFilesReport(root, th.ScanRoots, limit); len(longs) > 0 {
			thHits += len(longs)
			fmt.Printf("\n── 超长文件清单（>%d 行）──\n", limit)
			shown := longs
			if !reportOnly && len(shown) > 10 {
				shown = shown[:10]
			}
			for _, h := range shown {
				fmt.Printf("  %5d  %s\n", h.n, h.path)
			}
			if len(longs) > len(shown) {
				fmt.Printf("  …另有 %d 处（--report 看全量）\n", len(longs)-len(shown))
			}
		}
		if th.MaxMethodsPerType > 0 {
			godRoots := th.GodObjectScanRoots
			if len(godRoots) == 0 {
				godRoots = th.ScanRoots // 未单独配置时回退（会含生成码，仅作兜底）
			}
			if gods := godObjects(root, godRoots, th.MaxMethodsPerType); len(gods) > 0 {
				thHits += len(gods)
				fmt.Printf("\n── god object 清单（>%d 方法/类型，已排除生成码）──\n", th.MaxMethodsPerType)
				for _, g := range gods {
					fmt.Printf("  %5d  %s\n", g.count, g.name)
				}
			}
		}
		if thHits > 0 {
			if th.Enforce {
				failed = true
				fmt.Printf("\n⚠ 结构阈值超限 %d 项：先清偿或显式上调阈值再提交。\n", thHits)
			} else {
				fmt.Printf("\n结构阈值报告口径，不阻断（enforce=false，超限 %d 项）。\n", thHits)
			}
		}
	}
	if failed {
		return 1
	}
	fmt.Println("\n架构治理检查通过。")
	return 0
}
