package main

import (
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Finding is one forbidden-token hit on the final export tree.
type Finding struct {
	File    string
	Line    int
	Rule    string
	Snippet string
	Allowed bool
}

// scanFile applies every rule to one file, returning hits not allowlisted.
func scanFile(name string, content []byte, rules []ForbiddenRule) []Finding {
	var out []Finding
	lines := strings.Split(string(content), "\n")
	for _, rule := range rules {
		re := ruleRe(rule)
		if re == nil {
			continue
		}
		for i, line := range lines {
			if re.MatchString(line) {
				out = append(out, Finding{File: name, Line: i + 1, Rule: rule.Name,
					Snippet: strings.TrimSpace(line), Allowed: ruleAllows(rule, name)})
			}
		}
	}
	return out
}

// Scan walks the export tree file by file. Hits under an allowlisted path
// glob are released but reported (Allowed=true) -- never silent.
func Scan(tree map[string][]byte, rules []ForbiddenRule) []Finding {
	var out []Finding
	names := make([]string, 0, len(tree))
	for f := range tree {
		names = append(names, f)
	}
	sort.Strings(names)
	for _, f := range names {
		out = append(out, scanFile(f, tree[f], rules)...)
	}
	return out
}

// ruleCache caches compiled patterns per rule name.
var ruleCache = map[string]*regexp.Regexp{}

func ruleRe(rule ForbiddenRule) *regexp.Regexp {
	if re, ok := ruleCache[rule.Name]; ok {
		return re
	}
	re, err := regexp.Compile(rule.Pattern)
	if err != nil {
		ruleCache[rule.Name] = nil
		return nil
	}
	ruleCache[rule.Name] = re
	return re
}

// ruleAllows reports whether one file is exempted by one rule's allowlist.
func ruleAllows(rule ForbiddenRule, file string) bool {
	for _, g := range rule.Allowlist {
		if ok, _ := filepath.Match(g, file); ok {
			return true
		}
	}
	return false
}
