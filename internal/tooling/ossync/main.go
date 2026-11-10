package main

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/oagentkit/runtime/procx"
)

func main() {
	os.Exit(run())
}

func run() int {
	var (
		source     = flag.String("source", ".", "source repo root (default cwd)")
		publicRepo = flag.String("public-repo", "", "public repo worktree path")
		policyPath = flag.String("policy", "oss-sync-policy.yaml", "policy file")
		verifyOnly = flag.Bool("verify-only", false, "verify export + scan only, no write")
		dryRun     = flag.Bool("dry-run", false, "apply but do not build-gate or commit")
	)
	flag.Parse()
	pol, err := LoadPolicy(*policyPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "ossync:", err)
		return 1
	}
	src := *source
	tree, err := Export(src, pol)
	if err != nil {
		fmt.Fprintln(os.Stderr, "ossync: export:", err)
		return 1
	}
	fail := reportFindings(tree, pol)
	if fail {
		fmt.Fprintln(os.Stderr, "ossync: forbidden tokens found; sync refused (fail-closed)")
		return 1
	}
	if *verifyOnly {
		fmt.Println("ossync: verify-only OK (export+scan clean)")
		return 0
	}
	if *publicRepo == "" {
		fmt.Fprintln(os.Stderr, "ossync: --public-repo required for sync mode")
		return 1
	}
	if err := guardSelfSync(src, *publicRepo, pol); err != nil {
		fmt.Fprintln(os.Stderr, "ossync:", err)
		return 1
	}
	sha := gitOut(src, "rev-parse", "--short", "HEAD")
	changed, paths, err := Apply(*publicRepo, tree, sha, pol)
	if err != nil {
		fmt.Fprintln(os.Stderr, "ossync: apply:", err)
		return 1
	}
	if !changed {
		fmt.Println("ossync: no-op (public tree already current)")
		return 0
	}
	if *dryRun {
		fmt.Printf("ossync: dry-run: %d paths would be synced%s", len(paths), NL)
		return 0
	}
	if err := BuildGate(*publicRepo); err != nil {
		fmt.Fprintln(os.Stderr, "ossync:", err)
		return 1
	}
	if err := commit(*publicRepo, sha, paths, pol); err != nil {
		fmt.Fprintln(os.Stderr, "ossync: commit:", err)
		return 1
	}
	fmt.Printf("ossync: synced %d paths (commit on public repo; push is yours)%s", len(paths), NL)
	return 0
}

func orDefault(v, d string) string {
	if v == "" {
		return d
	}
	return v
}

// reportFindings prints allowed hits (release-but-report) and real hits
// (file:line + rule); returns true if any non-allowlisted hit exists.
func reportFindings(tree map[string][]byte, pol *Policy) bool {
	findings := Scan(tree, pol.Forbidden)
	fail := false
	for _, f := range findings {
		if f.Allowed {
			fmt.Printf("ossync: [allowlisted] %s:%d %s: %s\n", f.File, f.Line, f.Rule, f.Snippet)
			continue
		}
		fmt.Fprintf(os.Stderr, "ossync: FORBIDDEN %s:%d %s: %s\n", f.File, f.Line, f.Rule, f.Snippet)
		fail = true
	}
	return fail
}

// gitOut runs a git command in dir and returns trimmed stdout.
func gitOut(dir string, args ...string) string {
	c := exec.Command("git", args...)
	c.Dir = dir
	c.Env = procx.ChildEnv(nil)
	out, err := c.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// NL is a newline constant (keeps Printf strings single-line).
const NL = "\n"
