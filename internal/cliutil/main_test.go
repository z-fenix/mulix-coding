package cliutil

import (
	"fmt"
	"os"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/lockfile"
)

// TestMain keeps the machine-wide verification lock (ADR 0013) inside the
// test run: tests neither wait for a real verification on this machine nor
// make one wait.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "mulix-cliutil-locks-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	os.Setenv(lockfile.MachineDirEnv, dir)
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}
