package cliutil

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/gitread"
	"github.com/z-fenix/mulix-coding/internal/layout"
	"github.com/z-fenix/mulix-coding/internal/lockfile"
	"github.com/z-fenix/mulix-coding/internal/scaffold"
	"github.com/z-fenix/mulix-coding/internal/sessionctx"
	"github.com/z-fenix/mulix-coding/internal/state"
	"github.com/z-fenix/mulix-coding/internal/tracker"
)

// errNoTrackerConfig refuses to register a change in a project set up before
// tracker configuration existed: no phase skill can write that change's spec
// or plan in the legacy single-file layout (ADR 0008).
var errNoTrackerConfig = errors.New("no tracker configuration (.mulix/tracker.json): run the setup-mulix skill to choose a tracker (markdown stays local and needs no network), then run mulix new again; existing changes stay readable (ADR 0008)")

func newNewCmd() *cobra.Command {
	var branch string
	var global bool
	cmd := &cobra.Command{
		Use:   "new <title>",
		Short: "Create a dated change and select it for the session or global context",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			store, err := sessionctx.Open(".")
			if err != nil {
				return err
			}
			id, err := sessionIdentity(cmd, os.LookupEnv)
			if err != nil {
				return err
			}
			target, err := store.PrepareSelection(cmd.Context(), id, global)
			if err != nil {
				return err
			}
			projectConfig, configured, err := tracker.LoadProjectConfig(store.Root())
			if err != nil {
				return fmt.Errorf("loading tracker configuration: %w", err)
			}
			if !configured {
				return errNoTrackerConfig
			}
			binding, err := tracker.NewChangeBinding(projectConfig.Target)
			if err != nil {
				return err
			}
			worktree := insideGitWorktree(cmd.Context(), store.Root())
			if branch != "" && worktree {
				if err := checkNewBranch(cmd.Context(), store.Root(), branch); err != nil {
					return err
				}
			}
			nc, err := scaffold.CreateRuntimeIssueChangeDir(store.Root(), args[0])
			if err != nil {
				return err
			}
			if branch == "" && worktree {
				branch = "feat/" + nc.Change
			}
			if worktree {
				// The change was only reserved; give the ID back when its branch
				// cannot be created, so a retry reuses it.
				if err := switchToNewBranch(cmd.Context(), store.Root(), branch); err != nil {
					// Remove only the reservation's empty directories, never recursively.
					runtime := filepath.Join(store.Root(), filepath.FromSlash(nc.RuntimeDir))
					_ = os.Remove(filepath.Join(runtime, layout.TestsDir))
					_ = os.Remove(filepath.Join(runtime, layout.RuntimeIssuesDir))
					_ = os.Remove(runtime)
					return err
				}
			}
			s := flow.New(nc.Change, branch)
			s.ArtifactLayout = flow.RuntimeIssuesLayout
			s.Tracker = binding
			s.SpecPath = layout.ChangeRuntimePath(nc.Change, layout.RuntimeSpecFile)
			s.TasksDir = layout.ChangeRuntimePath(nc.Change, layout.RuntimeIssuesDir)
			s.ReportPath = layout.ChangeRuntimePath(nc.Change, layout.RuntimeReportFile)
			if projectConfig.IsAutonomous() {
				s.Autonomous, s.CommitAuthorized = true, true
			}
			if err := lockfile.With(cmd.Context(), store.Root(), lockfile.ChangeKey(nc.Change), func() error { return state.Save(store.Root(), s) }); err != nil {
				return fmt.Errorf("allocated change %q; saving initial state failed: %w", nc.Change, err)
			}
			fmt.Printf("created change %q: spec at %s, tasks at %s (phase: %s)\n", nc.Change, s.SpecPath, s.TasksDir, s.Phase)
			if worktree {
				fmt.Printf("switched to the new branch %s; uncommitted changes came along\n", branch)
			} else {
				fmt.Println("not a Git worktree: no branch created")
			}
			selected, err := store.Select(cmd.Context(), target, nc.Change)
			if err != nil {
				return fmt.Errorf("created change %q but context selection failed: %w", nc.Change, err)
			}
			if s.Autonomous {
				fmt.Println("autonomous: the agent publishes, synchronizes and closes this change's Issues and commits locally without asking; pushing, opening a request and merging still need you")
			}
			printSelection(selected)
			printNextEvents(s.Phase)
			return nil
		},
	}
	cmd.Flags().StringVar(&branch, "branch", "", "name of the new Git branch to create and switch to (default feat/<change-id>)")
	cmd.Flags().BoolVar(&global, "global", false, "update global active without changing session bindings")
	return cmd
}

func insideGitWorktree(ctx context.Context, root string) bool {
	out, err := gitread.Output(ctx, root, "rev-parse", "--is-inside-work-tree")
	return err == nil && strings.TrimSpace(string(out)) == "true"
}

// checkNewBranch refuses a name Git would not take as a branch, and a branch
// that already exists: the change's branch starts from the current HEAD.
func checkNewBranch(ctx context.Context, root, name string) error {
	if _, err := gitread.Output(ctx, root, "check-ref-format", "--branch", name); err != nil || strings.HasPrefix(name, "-") {
		return fmt.Errorf("%q is not a valid Git branch name", name)
	}
	if _, err := gitread.Output(ctx, root, "show-ref", "--verify", "--quiet", "refs/heads/"+name); err == nil {
		return fmt.Errorf("branch %s already exists; pass --branch with a new name, or switch to it and select a change with mulix state select", name)
	}
	return nil
}

// switchToNewBranch creates the change's branch at HEAD and switches to it.
// git switch -c carries uncommitted changes and refuses an existing branch.
func switchToNewBranch(ctx context.Context, root, name string) error {
	if err := checkNewBranch(ctx, root, name); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "-C", root, "switch", "--quiet", "--create", name)
	cmd.Env = append(cmd.Environ(), "GIT_TERMINAL_PROMPT=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("creating branch %s: %v: %s", name, err, strings.TrimSpace(string(out)))
	}
	return nil
}
