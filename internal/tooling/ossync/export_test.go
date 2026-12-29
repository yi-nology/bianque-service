package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// miniRepo builds a tiny git repo with committed files for archive tests.
func miniRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	git := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	git("init", "-q")
	files := map[string]string{
		"main.go":        "package main\nimport _ \"git.enjoye.top/enjoydream/bianque/internal/x\"\n",
		"docs/SECRET.md": "internal\n",
		"docs/PUBLIC.md": "public doc\n",
		"Makefile":       "all:\n\t@echo deploy-215 line\n\t@echo keep\n",
		"README.md":      "internal readme\n",
	}
	for f, c := range files {
		full := filepath.Join(dir, f)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git("add", "-A")
	git("-c", "user.email=t@t", "-c", "user.name=t", "commit", "-qm", "init")
	return dir
}

func testPolicy() *Policy {
	return &Policy{
		Public:            PublicCfg{Repo: "github.com/tuxbuddy/bianque", CommitTemplate: "sync {{.InternalSHA}}"},
		Rewrite:           []RewriteRule{{From: "git.enjoye.top/enjoydream/bianque", To: "github.com/tuxbuddy/bianque"}},
		RewriteExtensions: []string{".go", ".md", "Makefile"},
		Exclude:           []string{"docs/", "README.md"},
		Include:           []string{"docs/PUBLIC.md"},
		LineFilters:       map[string]string{"Makefile": `deploy-215`},
	}
}

func TestExport(t *testing.T) {
	src := miniRepo(t)
	pol := testPolicy()
	tree, err := Export(src, pol)
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	if _, ok := tree["docs/SECRET.md"]; ok {
		t.Fatalf("docs/ excluded file must not export")
	}
	if _, ok := tree["docs/PUBLIC.md"]; !ok {
		t.Fatalf("include pull-back failed")
	}
	if _, ok := tree["README.md"]; ok {
		t.Fatalf("README not excluded in this policy but present -- check policy")
	}
	if _, ok := tree["Makefile"]; !ok {
		t.Fatalf("Makefile missing")
	}
	mf := string(tree["Makefile"])
	if strings.Contains(mf, "deploy-215") {
		t.Fatalf("line filter failed: %q", mf)
	}
	if !strings.Contains(mf, "keep") {
		t.Fatalf("line filter dropped non-matching lines")
	}
	g := string(tree["main.go"])
	if strings.Contains(g, "git.enjoye.top") {
		t.Fatalf("module path rewrite failed: %q", g)
	}
	if !strings.Contains(g, "github.com/tuxbuddy/bianque/internal/x") {
		t.Fatalf("rewritten import missing")
	}
}

// TestExportInvalidLineFilterReturnsError：配置里的行过滤正则非法时，导出必须
// 返回可读的配置错误（指明文件名与 pattern），而不是在 rewriteContent 里对
// nil *regexp.Regexp 调用 MatchString 崩溃。
func TestExportInvalidLineFilterReturnsError(t *testing.T) {
	cases := []struct {
		name    string
		pattern string
	}{
		{name: "unclosed group", pattern: "([unclosed"},
		{name: "bad repetition", pattern: "*invalid"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pol := testPolicy()
			pol.LineFilters = map[string]string{"Makefile": tc.pattern}
			var (
				err      error
				panicked bool
			)
			func() {
				defer func() {
					if r := recover(); r != nil {
						panicked = true
					}
				}()
				_, err = Export(miniRepo(t), pol)
			}()
			if panicked {
				t.Fatalf("Export 对非法行过滤 %q panic（配置错误必须返回 error）", tc.pattern)
			}
			if err == nil {
				t.Fatalf("Export 接受了非法行过滤 %q", tc.pattern)
			}
			if !strings.Contains(err.Error(), tc.pattern) || !strings.Contains(err.Error(), "line_filters[Makefile]") {
				t.Fatalf("错误应指明 line_filters[Makefile] 与 pattern %q: %v", tc.pattern, err)
			}
		})
	}
}

// TestLineREInvalidNotCached：编译失败不得缓存、不得返回 nil 被解引用；
// 重复调用同一非法 pattern 都返回 error，合法 pattern 正常缓存可用。
func TestLineREInvalidNotCached(t *testing.T) {
	for i := 0; i < 2; i++ {
		re, err := lineRE("([unclosed")
		if err == nil {
			t.Fatalf("第 %d 次：非法 pattern 应返回 error", i+1)
		}
		if re != nil {
			t.Fatalf("第 %d 次：非法 pattern 不应返回 regexp", i+1)
		}
	}
	re, err := lineRE("deploy-215")
	if err != nil || re == nil || !re.MatchString("deploy-215 line") {
		t.Fatalf("合法 pattern 应编译可用: re=%v err=%v", re, err)
	}
}
