package cliutil

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/hook"
	"github.com/z-fenix/mulix-coding/internal/scaffold"
	"github.com/z-fenix/mulix-coding/internal/sessionctx"
	"github.com/z-fenix/mulix-coding/internal/state"
)

func newSessionStartCmd() *cobra.Command {
	return &cobra.Command{Use: "session-start", Hidden: true, RunE: func(cmd *cobra.Command, args []string) error {
		payload, err := io.ReadAll(os.Stdin)
		if err != nil {
			return err
		}
		cwd, _ := os.Getwd()
		return runSessionStart(cmd.Context(), cwd, os.Getenv("CLAUDE_ENV_FILE"), payload, os.Stdout, os.Stderr)
	}}
}

// runSessionStart never changes selection. A failed binding is guidance for the
// user, not a reason to stop the host starting or secretly select another change.
func runSessionStart(ctx context.Context, processCWD, envFile string, payload []byte, out, diagnostics io.Writer) error {
	req, parseErr := hook.ParseRequest(bytes.NewReader(payload))
	text := "mulix: session context unavailable; run mulix context show to diagnose."
	if parseErr != nil {
		fmt.Fprintf(diagnostics, "mulix session-start: %v\n", parseErr)
	} else {
		id := sessionctx.Identity{}
		if req.SessionID != nil {
			id = sessionctx.Identity{Value: *req.SessionID, Present: true}
		}
		if err := sessionctx.ValidateIdentity(id); err != nil {
			fmt.Fprintf(diagnostics, "mulix session-start: %v\n", err)
		} else {
			text = "mulix: no host session ID supplied; commands use global context."
			if id.Present {
				argument, _ := hook.SessionArgument(id)
				text = "mulix session identity: " + argument + ". Use --session-id " + argument + " on mulix commands when environment injection is unavailable; never infer identity from another session."
				if envFile != "" {
					line, _ := hook.SessionEnvLine(id)
					if err := appendSessionEnv(envFile, line); err != nil {
						fmt.Fprintf(diagnostics, "mulix session environment: %v; use explicit --session-id\n", err)
					}
				}
			}
			start := req.CWD
			if start == "" {
				start = processCWD
			}
			info, dirErr := os.Stat(start)
			if dirErr == nil && !info.IsDir() {
				dirErr = fmt.Errorf("cwd is not a directory")
			}
			if dirErr == nil {
				store, err := sessionctx.Open(start)
				var contract *scaffold.ContractError
				if err == nil {
					var contractErr error
					contract, contractErr = projectContract(store.Root())
					if contractErr != nil {
						fmt.Fprintf(diagnostics, "mulix session context: CLI contract not checked: %v\n", contractErr)
					}
				}
				if err == nil && contract != nil {
					text += " " + contractFailure(contract).Error() + " Until then stay read-only: phase checks are unreliable."
				} else if err == nil {
					r, err := store.Resolve(ctx, sessionctx.ResolveRequest{Identity: id})
					if err != nil {
						text += " Context invalid: " + err.Error() + ". Repair with state select or context unbind for this session; do not fall back."
					} else {
						text += fmt.Sprintf(" Current mode=%s change=%s phase=%s source=%s. Invoke mulix-using and recheck selection with mulix context show; this startup snapshot is not a cached change.", r.Mode, r.Change, r.Phase, r.Source)
					}
					text += owedReminder(store.Root()) + waitingReminder(ctx, store.Root())
				} else {
					fmt.Fprintf(diagnostics, "mulix session context: %v\n", err)
				}
			} else {
				fmt.Fprintf(diagnostics, "mulix session cwd: %v\n", dirErr)
			}
		}
	}
	data, err := hook.RenderSessionStart(text)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, string(data))
	return err
}

// waitingReminder names the changes of every worktree that wait for their
// merge or for what follows it, or is empty. It asks no forge: a session start
// must not wait for the network.
func waitingReminder(ctx context.Context, root string) string {
	var lines []string
	for _, c := range waitingChanges(ctx, root) {
		line, _ := c.describe(ctx, false)
		lines = append(lines, line)
	}
	if len(lines) == 0 {
		return ""
	}
	return " Changes waiting to merge or to be closed: " + strings.Join(lines, " | ") + ". Tell the user. Run mulix status, which asks the forge, and close each one that merged with mulix-archive in its worktree, without asking again."
}

// owedReminder names the changes that still owe a suite before their merge, or
// is empty (ADR 0017); waitingReminder has the others. mulix status reports a
// state it cannot read.
func owedReminder(root string) string {
	changes, _ := state.List(root)
	var owing []string
	for _, id := range changes {
		// Most states owe nothing; look before parsing one in full.
		data, err := os.ReadFile(state.PathFor(root, id))
		if err != nil || !bytes.Contains(data, []byte("\nowed_suites:")) {
			continue
		}
		s, err := state.Load(root, id)
		if err != nil || s.Phase == flow.PhaseArchive {
			continue
		}
		var suites []string
		for _, o := range unpaidSuites(s) {
			suites = append(suites, o.Suite)
		}
		if len(suites) > 0 {
			owing = append(owing, fmt.Sprintf("%s (phase %s) owes %s", id, s.Phase, strings.Join(suites, ", ")))
		}
	}
	if len(owing) == 0 {
		return ""
	}
	return " Suites that have not run yet: " + strings.Join(owing, "; ") + ". Tell the user: each change archives only once they passed after its merge; mulix status says how."
}

func appendSessionEnv(path, line string) (err error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	if _, err = io.WriteString(f, "\n"+line); err != nil {
		return err
	}
	return f.Sync()
}
