package main

import (
	"fmt"
	"os"
	"os/exec"
)

// BuildGate compiles the public tree before commit (fail-closed, A7): the
// sync never lands a public commit whose Go build is red.
func BuildGate(publicRepo string) error {
	cmd := exec.Command("go", "build", "./...")
	cmd.Dir = publicRepo
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("public tree build gate FAILED (sync refused): %w: %s", err, out)
	}
	return nil
}
