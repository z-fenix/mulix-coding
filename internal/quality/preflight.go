package quality

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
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
	if policy.Preflight == nil {
		return nil
	}
	err := policy.Preflight.run(ctx, p.Root, out)
	if err != nil && ctx.Err() == nil {
		return &PreflightError{Err: err}
	}
	return err
}

// validate fills in the defaults. owner names who declares the preflight.
func (pf *Preflight) validate(root, owner string) error {
	if len(pf.Command) == 0 || strings.TrimSpace(pf.Command[0]) == "" {
		return fmt.Errorf("%s preflight needs a command argv", owner)
	}
	if pf.CWD == "" {
		pf.CWD = "."
	}
	if _, err := SafeDir(root, pf.CWD); err != nil {
		return fmt.Errorf("%s preflight: %w", owner, err)
	}
	if pf.TimeoutSeconds < 0 || pf.TimeoutSeconds > 1800 {
		return fmt.Errorf("%s preflight timeout must be 1..1800 seconds (0 uses %d)", owner, DefaultPreflightTimeout)
	}
	if pf.TimeoutSeconds == 0 {
		pf.TimeoutSeconds = DefaultPreflightTimeout
	}
	return nil
}

func preflightDigest(pf *Preflight) string {
	data, err := json.Marshal(pf)
	if err != nil {
		panic(err) // a Preflight holds only strings and a number
	}
	return Digest(data)
}

// run executes the preflight in root with its output streamed to out.
func (pf Preflight) run(ctx context.Context, root string, out io.Writer) error {
	cwd, err := SafeDir(root, pf.CWD)
	if err != nil {
		return err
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
	// carries an inherited test list.
	run, err := newRunID()
	if err != nil {
		return err
	}
	cmd.Env = numbered(cmd.Environ(), run)
	cmd.Stdout, cmd.Stderr = out, out
	cmd.WaitDelay = 2 * time.Second
	err = cmd.Run()
	if runCtx.Err() != nil && ctx.Err() == nil {
		return fmt.Errorf("timed out after %ds", seconds)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return fmt.Errorf("%q exited %d", pf.Command, exit.ExitCode())
	}
	return err
}
