package cliutil

import (
	"errors"
	"fmt"
	"os"

	"github.com/spf13/cobra"
	"github.com/z-fenix/mulix-coding/internal/flow"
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
			nc, err := scaffold.CreateRuntimeIssueChangeDir(store.Root(), args[0])
			if err != nil {
				return err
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
	cmd.Flags().StringVar(&branch, "branch", "", "git branch name to record (mulix does not create the branch)")
	cmd.Flags().BoolVar(&global, "global", false, "update global active without changing session bindings")
	return cmd
}
