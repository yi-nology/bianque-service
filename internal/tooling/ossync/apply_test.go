package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func pubRepo(t *testing.T) string {
	t.Helper()
	d := t.TempDir()
	c := exec.Command("git", "init", "-q")
	c.Dir = d
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("git init: %s", out)
	}
	wf(t, d, "LICENSE", "apache-2.0")
	wf(t, d, "README.md", "public readme")
	return d
}

func wf(t *testing.T, dir, name, content string) {
	t.Helper()
	full := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestApplyOverlaysAndIdempotent(t *testing.T) {
	pub := pubRepo(t)
	pol := testPolicy()
	pol.ManagedManifest = ".oss-managed.json"
	tree := map[string][]byte{
		"main.go":           []byte("package osspub\n"),
		"docs/PUBLIC.md":    []byte("pub doc\n"),
		".oss-managed.json": nil, // placeholder, real manifest written by Apply
	}
	delete(tree, ".oss-managed.json")
	// A4: public-owned files untouched
	changed, _, err := Apply(pub, tree, "abc1234", pol)
	if err != nil {
		t.Fatalf("first Apply: %v", err)
	}
	if !changed {
		t.Fatalf("first Apply must report changes")
	}
	lic, _ := os.ReadFile(filepath.Join(pub, "LICENSE"))
	if string(lic) != "apache-2.0" {
		t.Fatalf("public-owned LICENSE clobbered")
	}
	if _, err := os.Stat(filepath.Join(pub, ".oss-managed.json")); err != nil {
		t.Fatalf("manifest missing after Apply")
	}
	// A8: second Apply with same tree = no-op
	changed2, _, err := Apply(pub, tree, "abc1234", pol)
	if err != nil {
		t.Fatalf("second Apply: %v", err)
	}
	if changed2 {
		t.Fatalf("second Apply must be a no-op (idempotent)")
	}
	// managed set must not contain public-owned files
	raw, _ := os.ReadFile(filepath.Join(pub, ".oss-managed.json"))
	if len(raw) == 0 {
		t.Fatalf("manifest empty")
	}
	if strings.Contains(string(raw), "LICENSE") {
		t.Fatalf("manifest must not manage public-owned LICENSE")
	}
}

func TestGuardSelfSync(t *testing.T) {
	src := miniRepo(t)
	pol := testPolicy()
	if err := guardSelfSync(src, src, pol); err == nil {
		t.Fatalf("source==public must refuse")
	}
	// module path equals public repo -> refuse (A3)
	wf(t, src, "go.mod", "module github.com/tuxbuddy/bianque\n\ngo 1.27\n")
	if err := guardSelfSync(src, t.TempDir(), pol); err == nil {
		t.Fatalf("source module == public repo must refuse")
	}
}

func TestApplyDeletesGoneManagedPath(t *testing.T) {
	pub := pubRepo(t)
	pol := testPolicy()
	pol.ManagedManifest = ".oss-managed.json"
	tree := map[string][]byte{"a.txt": []byte("v1")}
	if _, _, err := Apply(pub, tree, "s1", pol); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(pub, "a.txt")); err != nil {
		t.Fatalf("a.txt missing after first apply")
	}
	tree2 := map[string][]byte{"b.txt": []byte("v2")}
	if _, _, err := Apply(pub, tree2, "s2", pol); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(pub, "a.txt")); !os.IsNotExist(err) {
		t.Fatalf("gone managed path must be deleted")
	}
	if _, err := os.Stat(filepath.Join(pub, "LICENSE")); err != nil {
		t.Fatalf("public-owned LICENSE must survive deletion phase")
	}
}
