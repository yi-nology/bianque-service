package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"

	ekiterrors "github.com/oekit/pkg/errors"
)

// Manifest records the managed path set inside the public repo (spec: the
// syncer only touches managed paths; public-side owned files are untouchable).
type Manifest struct {
	Version     int      `json:"version"`
	Managed     []string `json:"managed"`
	InternalSHA string   `json:"internal_sha"`
}

// manifestPath is the on-disk location of the manifest inside the public repo.
func manifestPath(publicRepo string, pol *Policy) string {
	return filepath.Join(publicRepo, pol.ManagedManifest)
}

// loadManifest reads the manifest; a missing file is an empty manifest
// (first sync against a fresh public repo).
func loadManifest(publicRepo string, pol *Policy) (*Manifest, error) {
	m := &Manifest{Version: 1}
	raw, err := os.ReadFile(manifestPath(publicRepo, pol))
	if os.IsNotExist(err) {
		return m, nil
	}
	if err != nil {
		return nil, ekiterrors.Wrap(err, "read manifest")
	}
	if err := json.Unmarshal(raw, m); err != nil {
		return nil, ekiterrors.Wrap(err, "manifest json")
	}
	if m.Version != 1 {
		return nil, ekiterrors.Newf("manifest version %d unsupported", m.Version)
	}
	return m, nil
}

// saveManifest writes the manifest atomically-ish (write + rename).
func saveManifest(publicRepo string, pol *Policy, m *Manifest) error {
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	path := manifestPath(publicRepo, pol)
	return os.WriteFile(path, append(b, '\n'), 0o644)
}

// Apply materializes the export tree into the public repo: deletes gone
// managed paths, writes changed files, rewrites the manifest. Returns whether
// anything changed plus the changed path list (for git add).
func Apply(publicRepo string, tree map[string][]byte, sha string, pol *Policy) (bool, []string, error) {
	old, err := loadManifest(publicRepo, pol)
	if err != nil {
		return false, nil, err
	}
	oldRaw, _ := os.ReadFile(manifestPath(publicRepo, pol))
	oldSet := map[string]bool{}
	for _, p := range old.Managed {
		oldSet[p] = true
	}
	// new managed set = all exported paths (superset of old-managed∩new)
	managed := make([]string, 0, len(tree))
	var changed []string
	// 1) delete managed paths that vanished from the new export
	for _, p := range old.Managed {
		if _, inNew := tree[p]; inNew {
			continue
		}
		full := filepath.Join(publicRepo, p)
		if err := os.Remove(full); err != nil && !os.IsNotExist(err) {
			return false, nil, ekiterrors.Wrapf(err, "delete %s", p)
		}
		changed = append(changed, "-"+p)
	}
	// 2) write new/changed files
	names := make([]string, 0, len(tree))
	for n := range tree {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		full := filepath.Join(publicRepo, n)
		oldData, _ := os.ReadFile(full)
		if bytes.Equal(oldData, tree[n]) {
			managed = append(managed, n)
			continue
		}
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return false, nil, ekiterrors.Wrapf(err, "mkdir %s", n)
		}
		if err := os.WriteFile(full, tree[n], 0o644); err != nil {
			return false, nil, ekiterrors.Wrapf(err, "write %s", n)
		}
		managed = append(managed, n)
		changed = append(changed, "+"+n)
	}
	sort.Strings(managed)
	newM := &Manifest{Version: 1, Managed: managed, InternalSHA: sha}
	if err := saveManifest(publicRepo, pol, newM); err != nil {
		return false, nil, err
	}
	newRaw, _ := json.MarshalIndent(newM, "", "  ")
	if !bytes.Equal(oldRaw, append(newRaw, '\n')) {
		changed = append(changed, "+"+pol.ManagedManifest)
	}
	return len(changed) > 0, changed, nil
}

// guardSelfSync refuses to sync a repo onto itself: if the source repo's
// module path equals the policy's public repo, or source==public dir, the
// run would corrupt the public repo (acceptance A3, fail-closed).
func guardSelfSync(sourceRepo, publicRepo string, pol *Policy) error {
	if publicRepo != "" && filepath.Clean(sourceRepo) == filepath.Clean(publicRepo) {
		return ekiterrors.New("ossync: source repo equals public repo; refusing self-sync")
	}
	raw, err := os.ReadFile(filepath.Join(sourceRepo, "go.mod"))
	if err != nil {
		return ekiterrors.Wrap(err, "read source go.mod")
	}
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "module ") {
			mod := strings.TrimSpace(strings.TrimPrefix(line, "module "))
			if mod == pol.Public.Repo {
				return ekiterrors.Newf("ossync: source module %q equals public repo; refusing self-sync", mod)
			}
		}
	}
	return nil
}
