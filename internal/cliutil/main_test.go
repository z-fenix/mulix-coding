package cliutil

import (
	"fmt"
	"os"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/lockfile"
	"github.com/z-fenix/mulix-coding/internal/quality"
)

// TestMain keeps the machine-wide verification lock (ADR 0013) and the full
// backstop's results (ADR 0015) inside the test run: tests neither wait for a
// real verification on this machine nor make one wait, and neither read nor
// leave results of the machine's real projects.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "mulix-cliutil-locks-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	os.Setenv(lockfile.MachineDirEnv, dir)
	os.Setenv(quality.RegressionDirEnv, dir)
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}
