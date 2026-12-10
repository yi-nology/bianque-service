package main

import (
	"fmt"
	"os/exec"
	"strings"
	"time"

	ekiterrors "github.com/oekit/pkg/errors"

	"github.com/oagentkit/runtime/procx"
)

// commit stages ONLY the changed managed paths (never git add -A) and
// creates the sync commit on the public repo. Messages come from the policy
// template with two placeholders: InternalSHA and Date (mechanical, zero
// narrative = zero leak).
func commit(publicRepo, sha string, paths []string, pol *Policy) error {
	if len(paths) == 0 {
		return ekiterrors.New("commit: no paths")
	}
	msg := pol.Public.CommitTemplate
	if msg == "" {
		msg = "sync: import through {{.InternalSHA}} ({{.Date}})"
	}
	r := strings.NewReplacer(
		"{{.InternalSHA}}", sha,
		"{{.Date}}", time.Now().Format("2006-01-02"),
	)
	msg = r.Replace(msg)
	for _, p := range paths {
		rel := strings.TrimPrefix(strings.TrimPrefix(p, "+"), "-")
		c := exec.Command("git", "add", "--", rel)
		c.Dir = publicRepo
		c.Env = procx.ChildEnv(nil)
		if out, err := c.CombinedOutput(); err != nil {
			return fmt.Errorf("git add %s: %w: %s", rel, err, out)
		}
	}
	c := exec.Command("git", "commit", "-m", msg)
	c.Dir = publicRepo
	c.Env = procx.ChildEnv(nil)
	if out, err := c.CombinedOutput(); err != nil {
		return fmt.Errorf("git commit: %w: %s", err, out)
	}
	return nil
}
