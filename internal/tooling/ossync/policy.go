package main

import (
	"os"
	"regexp"

	ekiterrors "github.com/oekit/pkg/errors"

	"gopkg.in/yaml.v3"
)

// Policy is the in-memory form of the repo-root oss-sync-policy.yaml (spec section 4).
// All literals live in the policy file; ossync embeds none, so ossync itself
// stays exportable.
type Policy struct {
	Public            PublicCfg
	Rewrite           []RewriteRule
	RewriteExtensions []string
	Exclude           []string
	Include           []string
	LineFilters       map[string]string
	Forbidden         []ForbiddenRule
	ManagedManifest   string
}

// PublicCfg holds the public repo identity and the sync commit template.
type PublicCfg struct {
	Repo           string
	CommitTemplate string
}

// RewriteRule is a byte-prefix rewrite pair for text files.
type RewriteRule struct {
	From string
	To   string
}

// ForbiddenRule is one RE2 pattern plus an optional path-glob allowlist.
type ForbiddenRule struct {
	Name      string
	Pattern   string
	Allowlist []string
}

// LoadPolicy reads and parses the policy file. Strict: unknown keys or bad
// regexes fail hard (acceptance A5), never silently degrade.
func LoadPolicy(path string) (*Policy, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, ekiterrors.Wrap(err, "read policy")
	}
	return ParsePolicy(raw)
}

// ParsePolicy decodes policy bytes via an explicit yaml.Node walk: unknown
// keys are rejected (closed vocabulary) and values are assigned field by
// field, so a schema drift can never be silently dropped.
func ParsePolicy(raw []byte) (*Policy, error) {
	var root yaml.Node
	if err := yaml.Unmarshal(raw, &root); err != nil {
		return nil, ekiterrors.Wrap(err, "policy yaml")
	}
	if len(root.Content) == 0 {
		return nil, ekiterrors.New("policy yaml: empty document")
	}
	m := root.Content[0]
	if m.Kind != yaml.MappingNode {
		return nil, ekiterrors.New("policy yaml: top level must be a mapping")
	}
	p := &Policy{}
	for i := 0; i+1 < len(m.Content); i += 2 {
		key, val := m.Content[i].Value, m.Content[i+1]
		var err error
		switch key {
		case "public":
			err = decodePublic(val, p)
		case "rewrite":
			err = decodeRewrite(val, p)
		case "rewrite_extensions":
			err = decodeStrList(val, &p.RewriteExtensions)
		case "exclude":
			err = decodeStrList(val, &p.Exclude)
		case "include":
			err = decodeStrList(val, &p.Include)
		case "line_filters":
			err = decodeLineFilters(val, p)
		case "forbidden":
			err = decodeForbidden(val, p)
		case "managed_manifest":
			p.ManagedManifest = val.Value
		default:
			return nil, ekiterrors.Newf("policy: unknown key %q", key)
		}
		if err != nil {
			return nil, ekiterrors.Wrapf(err, "policy key %q", key)
		}
	}
	if p.Public.Repo == "" {
		return nil, ekiterrors.New("policy: public.repo is required")
	}
	if p.ManagedManifest == "" {
		p.ManagedManifest = ".oss-managed.json"
	}
	if len(p.Rewrite) == 0 {
		return nil, ekiterrors.New("policy: at least one rewrite rule required")
	}
	return p, nil
}

// decodePublic decodes the public section.
func decodePublic(val *yaml.Node, p *Policy) error {
	for i := 0; i+1 < len(val.Content); i += 2 {
		k, v := val.Content[i].Value, val.Content[i+1]
		switch k {
		case "repo":
			p.Public.Repo = v.Value
		case "commit_template":
			p.Public.CommitTemplate = v.Value
		default:
			return ekiterrors.Newf("unknown key %q", k)
		}
	}
	return nil
}

// decodeRewrite decodes the rewrite rule list.
func decodeRewrite(val *yaml.Node, p *Policy) error {
	for _, item := range val.Content {
		var r RewriteRule
		for i := 0; i+1 < len(item.Content); i += 2 {
			k, v := item.Content[i].Value, item.Content[i+1]
			switch k {
			case "from":
				r.From = v.Value
			case "to":
				r.To = v.Value
			default:
				return ekiterrors.Newf("unknown key %q", k)
			}
		}
		if r.From == "" || r.To == "" {
			return ekiterrors.New("rewrite rule needs from and to")
		}
		p.Rewrite = append(p.Rewrite, r)
	}
	return nil
}

// decodeStrList decodes a plain string list.
func decodeStrList(val *yaml.Node, dst *[]string) error {
	for _, item := range val.Content {
		*dst = append(*dst, item.Value)
	}
	return nil
}

// decodeLineFilters decodes the per-file line filter map (free-form keys).
func decodeLineFilters(val *yaml.Node, p *Policy) error {
	p.LineFilters = map[string]string{}
	for i := 0; i+1 < len(val.Content); i += 2 {
		p.LineFilters[val.Content[i].Value] = val.Content[i+1].Value
	}
	return nil
}

// decodeForbidden decodes the forbidden rule list, compiling each pattern
// immediately so a bad regex fails at parse time (A5).
func decodeForbidden(val *yaml.Node, p *Policy) error {
	for _, item := range val.Content {
		r := ForbiddenRule{}
		for i := 0; i+1 < len(item.Content); i += 2 {
			k, v := item.Content[i].Value, item.Content[i+1]
			switch k {
			case "name":
				r.Name = v.Value
			case "pattern":
				r.Pattern = v.Value
			case "allowlist":
				if err := decodeStrList(v, &r.Allowlist); err != nil {
					return err
				}
			default:
				return ekiterrors.Newf("unknown key %q", k)
			}
		}
		if r.Name == "" {
			return ekiterrors.New("forbidden rule needs a name")
		}
		if _, err := regexp.Compile(r.Pattern); err != nil {
			return ekiterrors.Wrapf(err, "forbidden %q: bad regex", r.Name)
		}
		p.Forbidden = append(p.Forbidden, r)
	}
	return nil
}
