package cliutil

import (
	"fmt"
	"os"
	"os/exec"
)

// The test binary is mulix itself for a script that asks for it.
func init() {
	if os.Getenv("MULIX_RUN_ARGS") == "" {
		return
	}
	// Whatever that starts is not.
	_ = os.Unsetenv("MULIX_RUN_ARGS")
	if err := NewRootCmd().Execute(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

func shell(dir, script string) (string, error) {
	cmd := exec.Command("sh", "-c", script)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	return string(out), err
}
