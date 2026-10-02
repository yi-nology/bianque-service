// 架构治理检查器：消费 docs/architecture-policy.yaml 的 rules 段逐条执行
// （原 scripts/arch-check.py 的 Go 化——提交门禁不再依赖 python3）。
//
//   - forbid_import_regex：Go 导入扫描（scope 目录递归，ignore_test 跳过 _test.go）；
//   - forbid_call_regex：源码调用扫描（web 侧 fetch 纪律），allow_paths 白名单；
//   - negative_follow：结构化负向前置（anchor 命中后不得紧跟 forbid_follow 前缀）
//     ——RE2 不支持 (?!...)，前瞻语义以此字段表达；
//   - thresholds.scan_roots：超长文件清单（报告口径，不阻断）。
//
// 正则契约：policy 内 pattern 一律 RE2 语法（Go regexp 原生）。
// 违反任一阻断性规则 → 非零退出并列出全部违规；--report 只看超长清单。
package main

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
	MaxFileLines int      `yaml:"max_file_lines"`
	ScanRoots    []string `yaml:"scan_roots"`
}

type policyFile struct {
	Rules      []rule     `yaml:"rules"`
	Thresholds thresholds `yaml:"thresholds"`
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

func main() {
	reportOnly := len(os.Args) > 1 && os.Args[1] == "--report"
	root, err := repoRoot()
	if err != nil {
		fmt.Fprintln(os.Stderr, "archcheck:", err)
		os.Exit(2)
	}
	raw, err := os.ReadFile(filepath.Join(root, "docs", "architecture-policy.yaml"))
	if err != nil {
		fmt.Fprintln(os.Stderr, "archcheck: 读 policy:", err)
		os.Exit(2)
	}
	var p policyFile
	if err := yaml.Unmarshal(raw, &p); err != nil {
		fmt.Fprintln(os.Stderr, "archcheck: policy 解析:", err)
		os.Exit(2)
	}

	failed := false
	for _, r := range p.Rules {
		violations, err := checkRule(root, r)
		if err != nil {
			fmt.Fprintln(os.Stderr, "archcheck:", err)
			os.Exit(2)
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
	if reportOnly && len(p.Thresholds.ScanRoots) > 0 {
		limit := p.Thresholds.MaxFileLines
		if limit == 0 {
			limit = 1200
		}
		fmt.Printf("\n── 超长文件清单（>%d 行，报告口径）──\n", limit)
		for _, h := range longFilesReport(root, p.Thresholds.ScanRoots, limit) {
			fmt.Printf("  %5d  %s\n", h.n, h.path)
		}
	}
	if failed {
		os.Exit(1)
	}
	fmt.Println("\n架构治理检查通过。")
}
