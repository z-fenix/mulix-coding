package cliutil

import (
	"fmt"
	"slices"

	"github.com/spf13/cobra"
	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/guard"
	"github.com/z-fenix/mulix-coding/internal/quality"
	"github.com/z-fenix/mulix-coding/internal/tracker"
)

// runCloseTask closes the Issue of a finished task before the change merges
// (ADR 0019): a marked comment names the commit that finished it, then the
// Issue closes, unless it already is. It writes no local state. The spec's Issue
// stays open until the archive.
func runCloseTask(cmd *cobra.Command, change string, n int, dryRun bool) error {
	if n < 1 {
		return fmt.Errorf("name the task by its number, not %d", n)
	}
	return withTrackerChange(cmd, change, dryRun, func(root string, s flow.State) error {
		ctx, out, c := cmd.Context(), cmd.OutOrStdout(), tracker.Client{}
		if s.SingleTask {
			return fmt.Errorf("a single-task change has no task Issue")
		}
		switch s.Phase {
		case flow.PhaseBuild, flow.PhaseVerify, flow.PhaseArchive:
		default:
			return fmt.Errorf("a task's Issue closes from build on, once the task is finished; this change is in %s", s.Phase)
		}
		docs, err := quality.ReadTaskSnapshotInputs(s.QualityProject(root))
		if err != nil {
			return err
		}
		i := slices.IndexFunc(docs, func(d quality.TaskDocument) bool { return d.Number == n })
		if i < 0 {
			return fmt.Errorf("Task %d is not an active task of this change", n)
		}
		commit, err := guard.TaskCommit(ctx, root, s, n)
		if err != nil {
			return err
		}
		b, name := s.Tracker, tracker.SlotName(n)
		if err := checkWorkflowTarget(ctx, c, b.Target); err != nil {
			return err
		}
		issue, err := b.VerifySnapshot(ctx, c, n, docs[i].Path, docs[i].Markdown)
		if err != nil {
			return err
		}
		// The marker names the commit: a task built again gets a new comment.
		marker := b.EventMarker(name + "-" + commit)
		comment := fmt.Sprintf("Finished by %s on the change's branch. It lands with the change's PR, once the whole change of #%s is accepted.", commit, b.Issues[0].Number)
		posted, err := c.HasComment(ctx, b.Target, issue, marker)
		if err != nil {
			return err
		}
		if issue.Closed && posted {
			fmt.Fprintf(out, "%s Issue #%s is already closed\n", name, issue.Number)
			return nil
		}
		if dryRun {
			printTrackerTarget(out, b.Target, s.Change)
			if !posted {
				fmt.Fprintf(out, "Comment %q on %s Issue #%s\n", comment, name, issue.Number)
			}
			if !issue.Closed {
				fmt.Fprintf(out, "Close %s Issue #%s (ID %s)\n", name, issue.Number, issue.ID)
			}
			return nil
		}
		if !posted {
			if err := c.Comment(ctx, b.Target, issue, marker+"\n"+comment); err != nil {
				return fmt.Errorf("commenting on %s Issue #%s; run it again to finish: %w", name, issue.Number, err)
			}
		}
		if issue.Closed {
			fmt.Fprintf(out, "Commented on closed %s Issue #%s\n", name, issue.Number)
			return nil
		}
		if err := c.Close(ctx, b.Target, issue); err != nil {
			return fmt.Errorf("closing %s Issue #%s; run it again to finish: %w", name, issue.Number, err)
		}
		fmt.Fprintf(out, "Closed %s Issue #%s\n", name, issue.Number)
		return nil
	})
}
