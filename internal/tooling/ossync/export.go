package main

import (
	"archive/tar"
	"bytes"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"

	ekiterrors "github.com/oekit/pkg/errors"

	"github.com/oagentkit/runtime/procx"
)

// Export produces the sanitized export tree from the source repo HEAD:
// git archive HEAD -> filter (exclude/include) -> rewrite -> line filters.
func Export(sourceRepo string, pol *Policy) (map[string][]byte, error) {
	if err := validateLineFilters(pol); err != nil {
		return nil, err
	}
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
		out, err := rewriteContent(name, data, pol)
		if err != nil {
			return nil, err
		}
		tree[name] = out
	}
	return tree, nil
}

// validateLineFilters fails fast on any invalid configured line filter regex
// before export work starts, so a policy typo is a readable config error
// instead of a runtime panic.
func validateLineFilters(pol *Policy) error {
	names := make([]string, 0, len(pol.LineFilters))
	for name := range pol.LineFilters {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if _, err := lineRE(pol.LineFilters[name]); err != nil {
			return ekiterrors.Wrapf(err, "line_filters[%s]", name)
		}
	}
	return nil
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
func rewriteContent(name string, data []byte, pol *Policy) ([]byte, error) {
	out := data
	if extInSet(name, pol.RewriteExtensions) {
		for _, r := range pol.Rewrite {
			out = bytes.ReplaceAll(out, []byte(r.From), []byte(r.To))
		}
	}
	if rx := pol.LineFilters[filepath.Base(name)]; rx != "" {
		re, err := lineRE(rx)
		if err != nil {
			return nil, ekiterrors.Wrapf(err, "line_filters[%s]", filepath.Base(name))
		}
		var kept []string
		for _, line := range strings.Split(string(out), "\n") {
			if re.MatchString(line) {
				continue
			}
			kept = append(kept, line)
		}
		out = []byte(strings.Join(kept, "\n"))
	}
	return out, nil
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

// filterCache caches successfully compiled line-filter regexes (guarded for
// concurrent callers). Failed compiles are never cached: they return an error
// naming the bad pattern.
var filterCache = struct {
	sync.Mutex
	m map[string]*regexp.Regexp
}{m: map[string]*regexp.Regexp{}}

func lineRE(rx string) (*regexp.Regexp, error) {
	filterCache.Lock()
	defer filterCache.Unlock()
	if re, ok := filterCache.m[rx]; ok {
		return re, nil
	}
	re, err := regexp.Compile(rx)
	if err != nil {
		return nil, ekiterrors.Wrapf(err, "line filter %q: bad regex", rx)
	}
	filterCache.m[rx] = re
	return re, nil
}
