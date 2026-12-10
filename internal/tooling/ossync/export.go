package main

import (
	"archive/tar"
	"bytes"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	ekiterrors "github.com/oekit/pkg/errors"

	"github.com/oagentkit/runtime/procx"
)

// Export produces the sanitized export tree from the source repo HEAD:
// git archive HEAD -> filter (exclude/include) -> rewrite -> line filters.
func Export(sourceRepo string, pol *Policy) (map[string][]byte, error) {
	cmd := exec.Command("git", "-C", sourceRepo, "archive", "HEAD")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	cmd.Env = procx.ChildEnv(nil)
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("git archive: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	tree := map[string][]byte{}
	tr := tar.NewReader(bytes.NewReader(stdout.Bytes()))
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, ekiterrors.Wrap(err, "archive read")
		}
		data, err := io.ReadAll(tr)
		if err != nil {
			return nil, ekiterrors.Wrap(err, "archive read")
		}
		name := filepath.ToSlash(hdr.Name)
		if hdr.Typeflag == tar.TypeDir {
			continue
		}
		if !keepPath(name, pol) {
			continue
		}
		tree[name] = rewriteContent(name, data, pol)
	}
	return tree, nil
}

// keepPath decides export membership: exclude globs drop paths, include
// globs pull them back (spec: exclude directory-level, include file-level).
func keepPath(name string, pol *Policy) bool {
	for _, g := range pol.Include {
		if pathHit(g, name) {
			return true
		}
	}
	for _, g := range pol.Exclude {
		if pathHit(g, name) {
			return false
		}
	}
	return true
}

// pathHit: trailing "/" means directory-prefix; other patterns are exact or
// filepath.Match globs against the full slash path.
func pathHit(pattern, name string) bool {
	if strings.HasSuffix(pattern, "/") {
		return strings.HasPrefix(name, pattern)
	}
	if ok, _ := filepath.Match(pattern, name); ok {
		return true
	}
	return filepath.Base(name) == pattern
}

// rewriteContent applies the prefix rewrite pair and per-file line filters.
// Only files whose extension is in the rewrite set get the prefix rewrite.
func rewriteContent(name string, data []byte, pol *Policy) []byte {
	out := data
	if extInSet(name, pol.RewriteExtensions) {
		for _, r := range pol.Rewrite {
			out = bytes.ReplaceAll(out, []byte(r.From), []byte(r.To))
		}
	}
	if rx := pol.LineFilters[filepath.Base(name)]; rx != "" {
		var kept []string
		for _, line := range strings.Split(string(out), "\n") {
			if lineRE(rx).MatchString(line) {
				continue
			}
			kept = append(kept, line)
		}
		out = []byte(strings.Join(kept, "\n"))
	}
	return out
}

// extInSet reports whether the file extension is in the rewrite set.
func extInSet(name string, exts []string) bool {
	for _, e := range exts {
		if strings.HasSuffix(name, e) {
			return true
		}
	}
	return false
}

// lineFilters cache: precompiled per policy load? Keep simple: per-call cache.
var filterCache = map[string]*regexp.Regexp{}

func lineRE(rx string) *regexp.Regexp {
	if re, ok := filterCache[rx]; ok {
		return re
	}
	re, err := regexp.Compile(rx)
	if err != nil {
		filterCache[rx] = nil
		return nil
	}
	filterCache[rx] = re
	return re
}
