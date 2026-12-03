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
