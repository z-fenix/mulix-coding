package quality

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"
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
	return policy.preflightAt(ctx, p.Root, nil, out)
}

func (p Policy) preflightAt(ctx context.Context, root string, at *elsewhere, out io.Writer) error {
	if p.Preflight == nil {
		return nil
	}
	err := p.Preflight.runAt(ctx, root, at, out, out)
	if err != nil && ctx.Err() == nil {
		return &PreflightError{Err: err}
	}
	return err
}

// validate fills in the defaults. owner names who declares the preflight.
func (pf *Preflight) validate(root, owner string) error {
	return pf.validateCommand(root, owner+" preflight", 1800, DefaultPreflightTimeout)
}

// validateCommand checks a command of the policy that is no suite, called
// what, and fills in its defaults.
func (pf *Preflight) validateCommand(root, what string, longest, usual int) error {
	if len(pf.Command) == 0 || strings.TrimSpace(pf.Command[0]) == "" {
		return fmt.Errorf("%s needs a command argv", what)
	}
	if pf.CWD == "" {
		pf.CWD = "."
	}
	if _, err := SafeDir(root, pf.CWD); err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	if pf.TimeoutSeconds < 0 || pf.TimeoutSeconds > longest {
		return fmt.Errorf("%s timeout must be 1..%d seconds (0 uses %d)", what, longest, usual)
	}
	if pf.TimeoutSeconds == 0 {
		pf.TimeoutSeconds = usual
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

// run executes the command in root with its output streamed to out.
func (pf Preflight) run(ctx context.Context, root string, out io.Writer) error {
	return pf.runAt(ctx, root, nil, out, out)
}

// runAt is run behind the command that enters a place.
func (pf Preflight) runAt(ctx context.Context, root string, at *elsewhere, stdout, stderr io.Writer) error {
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
	argv := at.argv(pf.Command)
	cmd := exec.CommandContext(runCtx, argv[0], argv[1:]...)
	cmd.Dir = cwd
	// The preflight checks the environment the suites get, which never
	// carries an inherited test list.
	run, err := newRunID()
	if err != nil {
		return err
	}
	cmd.Env = at.env(numbered(cmd.Environ(), run))
	cmd.Stdout, cmd.Stderr = stdout, stderr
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

// prepare runs the policy's command that readies a checkout at commit: it
// installs what the suites need. At a place it proves its commit like them.
func (p Policy) prepare(ctx context.Context, root string, at *elsewhere, log io.Writer) error {
	if p.Prepare == nil {
		return nil
	}
	// The proof is read from stdout alone, and both streams go to the log.
	var said firstBytes
	both := &oneAtATime{to: log}
	err := p.Prepare.runAt(ctx, root, at, io.MultiWriter(both, &said), both)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	how := "exited 0"
	if err != nil {
		how = err.Error()
	}
	if lost := at.prove(ctx, "the prepare command", said.data, how); lost != nil {
		return lost
	}
	if err != nil {
		return fmt.Errorf("the prepare command failed: %w", err)
	}
	return nil
}

// oneAtATime lets two streams share a writer.
type oneAtATime struct {
	mu sync.Mutex
	to io.Writer
}

func (w *oneAtATime) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.to.Write(p)
}

// firstBytes keeps the start of a stream and lets the rest go by.
type firstBytes struct{ data []byte }

func (f *firstBytes) Write(p []byte) (int, error) {
	f.data = append(f.data, p[:min(len(p), outputLimit-len(f.data))]...)
	return len(p), nil
}
