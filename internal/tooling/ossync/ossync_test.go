package main

import (
	"strings"
	"testing"
)

const minPolicy = `
public:
  repo: github.com/tuxbuddy/bianque
  commit_template: "sync: import through {{.InternalSHA}} ({{.Date}})"
rewrite:
  - from: git.enjoye.top/enjoydream/bianque
    to: github.com/tuxbuddy/bianque
rewrite_extensions: [.go, .md]
forbidden:
  - name: hosts
    pattern: 'kylin\.me'
  - name: legacy-port
    pattern: '\b215\b'
    allowlist: ["web/src/utils/lineageLayout.ts"]
`

func TestParsePolicyMinValid(t *testing.T) {
	p, err := ParsePolicy([]byte(minPolicy))
	if err != nil {
		t.Fatalf("valid policy rejected: %v", err)
	}
	if p.Public.Repo != "github.com/tuxbuddy/bianque" {
		t.Fatalf("repo = %q", p.Public.Repo)
	}
	if len(p.Forbidden) != 2 || len(p.Rewrite) != 1 {
		t.Fatalf("rules parsed wrong: %d forbidden %d rewrite", len(p.Forbidden), len(p.Rewrite))
	}
	if p.ManagedManifest == "" {
		t.Fatalf("manifest default missing")
	}
}

func TestParsePolicyRejects(t *testing.T) {
	if _, err := ParsePolicy([]byte("public:\n  repo: x\n  oops: 1\n" + noRewrite())); err == nil {
		t.Fatalf("unknown key must fail")
	}
	if _, err := ParsePolicy([]byte(minPolicyBadRegex())); err == nil {
		t.Fatalf("bad regex must fail at parse time")
	}
	if _, err := ParsePolicy([]byte("rewrite: []\n")); err == nil {
		t.Fatalf("missing public.repo must fail")
	}
}

func noRewrite() string { return "" }

func minPolicyBadRegex() string {
	return strings.Replace(minPolicy, "kylin\\.me", "kylin(.me", 1)
}

func TestScanHitsAndAllowlist(t *testing.T) {
	rules := []ForbiddenRule{
		{Name: "hosts", Pattern: "kylin\\.me"},
		{Name: "legacy-port", Pattern: "\\b215\\b", Allowlist: []string{"web/src/utils/lineageLayout.ts"}},
	}
	tree := map[string][]byte{
		"a.md":                           []byte("see kylin.me here"),
		"web/src/utils/lineageLayout.ts": []byte("const COL_X = [20, 215, 410]"),
		"b.go":                           []byte("clean file\nno hits"),
	}
	got := Scan(tree, rules)
	if len(got) != 2 {
		t.Fatalf("want 2 findings (1 real + 1 allowed-reported), got %d: %+v", len(got), got)
	}
	var real, allowed int
	for _, f := range got {
		if f.Rule == "hosts" && f.File == "a.md" && f.Line == 1 {
			real++
		}
		if f.Allowed && f.Rule == "legacy-port" && f.File == "web/src/utils/lineageLayout.ts" {
			allowed++
		}
	}
	if real != 1 || allowed != 1 {
		t.Fatalf("real=%d allowed=%d", real, allowed)
	}
}
