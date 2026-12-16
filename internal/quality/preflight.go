package quality

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"time"
)

// PreflightError is a preflight that did not pass: the environment is not
// ready, so no suite ran and nothing was recorded (ADR 0013).
type PreflightError struct {
	Err error
}

func (e *PreflightError) Error() string {
	return fmt.Sprintf("preflight failed: %v; the environment is not ready, so no suite ran and the change's state is unchanged (this is not a test result: fix the environment and run again)", e.Err)
}

func (e *PreflightError) Unwrap() error { return e.Err }

// RunPreflight runs the policy's preflight, if it declares one, with its
// output streamed to out. A policy without one passes.
func RunPreflight(ctx context.Context, p Project, policy Policy, out io.Writer) error {
	pf := policy.Preflight
	if pf == nil {
		return nil
	}
	cwd, err := SafeDir(p.Root, pf.CWD)
	if err != nil {
		return &PreflightError{Err: err}
	}
	seconds := pf.TimeoutSeconds
	if seconds == 0 {
		seconds = DefaultPreflightTimeout
	}
	runCtx, cancel := context.WithTimeout(ctx, time.Duration(seconds)*time.Second)
	defer cancel()
	cmd := exec.CommandContext(runCtx, pf.Command[0], pf.Command[1:]...)
	cmd.Dir = cwd
	// The preflight checks the environment the suites get, which never
	// carries an inherited TestsEnv.
	cmd.Env = slices.DeleteFunc(cmd.Environ(), func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		return name == TestsEnv || runtime.GOOS == "windows" && strings.EqualFold(name, TestsEnv)
	})
	cmd.Stdout, cmd.Stderr = out, out
	cmd.WaitDelay = 2 * time.Second
	err = cmd.Run()
	if runCtx.Err() != nil && ctx.Err() == nil {
		return &PreflightError{Err: fmt.Errorf("timed out after %ds", seconds)}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return &PreflightError{Err: fmt.Errorf("%q exited %d", pf.Command, exit.ExitCode())}
	}
	if err != nil {
		return &PreflightError{Err: err}
	}
	return nil
}
