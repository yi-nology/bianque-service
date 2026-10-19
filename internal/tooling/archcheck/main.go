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
package archcheck

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

type negFollow struct {
	Anchor       string `yaml:"anchor"`        // 命中文本锚（须为匹配串后缀，如 engine/）
	ForbidFollow string `yaml:"forbid_follow"` // 锚后不得出现的前缀，如 statemachine/
}

type rule struct {
	ID             string      `yaml:"id"`
	Desc           string      `yaml:"desc"`
	Scope          []string    `yaml:"scope"`
	Include        []string    `yaml:"include"`
	IgnoreTest     bool        `yaml:"ignore_test"`
	ForbidImportRe string      `yaml:"forbid_import_regex"`
	ForbidCallRe   string      `yaml:"forbid_call_regex"`
	AllowPaths     []string    `yaml:"allow_paths"`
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

func iterFiles(root string, includes []string, ignoreTest bool) []string {
	var out []string
	info, err := os.Stat(root)
	if err != nil {
		return out
	}
	if !info.IsDir() {
		return append(out, root)
	}
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		name := d.Name()
		matched := false
		for _, pat := range includes {
			if ok, _ := filepath.Match(pat, name); ok {
				matched = true
				break
			}
		}
		if !matched {
			return nil
		}
		if ignoreTest && strings.HasSuffix(name, "_test.go") {
			return nil
		}
		out = append(out, p)
		return nil
	})
	return out
}

// neutralized 负向前置判定：命中串以 anchor 结尾且其后紧跟 forbid_follow 前缀
// → 该命中被豁免（等价 (?!forbid_follow) 作用于 anchor 之后）。
func neutralized(line string, s, e int, nfs []negFollow) bool {
	hit := line[s:e]
	for _, nf := range nfs {
		if strings.HasSuffix(hit, nf.Anchor) && strings.HasPrefix(line[e:], nf.ForbidFollow) {
			return true
		}
	}
	return false
}

func checkRule(root string, r rule) ([]violation, error) {
	var violations []violation
	var re *regexp.Regexp
	pattern := r.ForbidImportRe
	if r.ForbidCallRe != "" {
		pattern = r.ForbidCallRe
	}
	if pattern != "" {
		var err error
		if re, err = regexp.Compile(pattern); err != nil {
			return nil, fmt.Errorf("规则 %s 正则编译失败: %w", r.ID, err)
		}
	}
	includes := r.Include
	if len(includes) == 0 {
		includes = []string{"*.go"}
	}
	for _, scope := range r.Scope {
		base := filepath.Join(root, scope)
		for _, path := range iterFiles(base, includes, r.IgnoreTest) {
			rel, err := filepath.Rel(root, path)
			if err != nil {
				continue
			}
			if re != nil && r.ForbidCallRe != "" {
				skip := false
				for _, a := range r.AllowPaths {
					a = strings.TrimPrefix(filepath.ToSlash(filepath.Clean(a)), "./")
					if strings.HasPrefix(filepath.ToSlash(rel), a) ||
						strings.Contains(filepath.ToSlash(path), "/"+a+"/") {
						skip = true
						break
					}
				}
				if skip {
					continue
				}
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				return nil, err
			}
			for i, line := range strings.Split(string(raw), "\n") {
				if re == nil {
					continue
				}
				for _, loc := range re.FindAllStringIndex(line, -1) {
					if neutralized(line, loc[0], loc[1], r.NegativeFollow) {
						continue
					}
					violations = append(violations, violation{rel, i + 1, strings.TrimSpace(line)})
					break
				}
			}
		}
	}
	return violations, nil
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
		if len(violations) > 0 {
			failed = true
			fmt.Printf("❌ %s：%s\n", r.ID, r.Desc)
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
	depViolations, err := dependencyViolations(root, p.Modules)
	if err != nil {
		// 声明自身不合法 = policy 解析失败，非零退出，不静默降级。
		// 静默降级会让「这张拓扑表没人看」这件事重新变成静默的。
		fmt.Fprintln(os.Stderr, "archcheck: 依赖方向门禁:", err)
		return 2
	}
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
