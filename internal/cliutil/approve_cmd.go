package cliutil

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/guard"
	"github.com/z-fenix/mulix-coding/internal/quality"
	"github.com/z-fenix/mulix-coding/internal/sessionctx"
	"github.com/z-fenix/mulix-coding/internal/state"
)

func newApproveCmd() *cobra.Command {
	var change string
	cmd := &cobra.Command{
		Use: "approve", Short: "Record the human's one delivery confirmation of the spec and its tasks",
		Long: "Run it only after the human's clear yes to the exact spec and, for several tasks, the task cards. " +
			"In specify it confirms the spec of a single-task change; in tasks, the spec with every card. " +
			"It covers this change's Issue writes, commits, worktrees, pushes of its branch and its PR. " +
			"Merging, waivers and owed suites still need the human. Editing a confirmed text ends the confirmation.",
		Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
			store, r, err := resolveCommandContext(cmd, change, sessionctx.Mutate)
			if err != nil {
				return err
			}
			if err := requireChange(r); err != nil {
				return err
			}
			root := store.Root()
			updated, err := state.Update(cmd.Context(), root, r.Change, func(s *flow.State) error {
				if err := writableState(r, *s); err != nil {
					return err
				}
				return approveDelivery(cmd.Context(), root, s)
			}, nil)
			if err != nil {
				return err
			}
			printContextSummary(r)
			return printApproval(cmd.OutOrStdout(), root, updated.State)
		},
	}
	cmd.Flags().StringVar(&change, "change", "", "change id (must match a session's effective context)")
	return cmd
}

// approveDelivery records the confirmation of a plan that could start build
// now: everything else the exit to build checks holds already.
func approveDelivery(ctx context.Context, root string, s *flow.State) error {
	var exit flow.Event
	switch s.Phase {
	case flow.PhaseSpecify:
		exit = flow.EventSingleTask
	case flow.PhaseTasks:
		exit = flow.EventTasksComplete
	default:
		return fmt.Errorf("the human confirms a delivery before build, not in %s; a confirmed text changes through mulix amend", s.Phase)
	}
	report := guard.Run(ctx, root, *s, exit)
	report.Results = slices.DeleteFunc(report.Results, func(r guard.Result) bool { return r.Name == guard.DeliveryApproved })
	if !report.Passed() {
		printGuardReport(report)
		if exit == flow.EventSingleTask {
			return fmt.Errorf("this spec cannot be confirmed as the change's one task yet; with several tasks, leave by spec-complete and confirm them together in tasks")
		}
		return fmt.Errorf("this plan cannot be confirmed yet: it would not start build")
	}
	inputs, err := quality.ReadAmendmentInputs(s.QualityProject(root))
	if err != nil {
		return err
	}
	s.Approval = &flow.Approval{At: time.Now().UTC(), Inputs: inputs}
	return nil
}

func printApproval(out io.Writer, root string, s flow.State) error {
	p := s.QualityProject(root)
	p.SingleTask = s.Phase == flow.PhaseSpecify
	docs, err := quality.ReadTaskDocuments(p)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "confirmed the delivery of %q, as its files are now:\n", s.Change)
	next := "mulix state transition single-task"
	if p.SingleTask {
		fmt.Fprintf(out, "  %s (%s), the change's one task\n", docs[0].Title, s.SpecPath)
	} else {
		fmt.Fprintf(out, "  spec: %s\n", s.SpecPath)
		for _, doc := range docs {
			fmt.Fprintf(out, "  Task %d: %s", doc.Number, doc.Title)
			if len(doc.Blockers) > 0 {
				blockers := make([]string, len(doc.Blockers))
				for i, id := range doc.Blockers {
					blockers[i] = "Task " + strconv.Itoa(id)
				}
				fmt.Fprintf(out, ", blocked by %s", strings.Join(blockers, ", "))
			}
			fmt.Fprintln(out)
		}
		next = "mulix state transition tasks-complete"
		if s.Tracker != nil && s.Tracker.Target.Kind != "markdown" {
			next = "mulix tracker publish, then " + next
		}
	}
	fmt.Fprintln(out, "It covers this change's Issue writes, commits, worktrees, pushes of its branch and its PR. Merging, waivers and owed suites still need the human.")
	fmt.Fprintf(out, "next: %s\n", next)
	return nil
}

// describeApproval says whether the human's confirmation covers the change's
// current texts.
func describeApproval(root string, s flow.State) string {
	if s.Approval == nil {
		return "none"
	}
	at := s.Approval.At.Format(time.RFC3339)
	if s.Archived {
		return at
	}
	changed, err := guard.ChangedSinceApproval(root, s)
	switch {
	case err != nil:
		return fmt.Sprintf("%s (the current files cannot be read: %v)", at, err)
	case len(changed) > 0:
		return fmt.Sprintf("%s (no longer holds; changed since: %s)", at, strings.Join(changed, ", "))
	}
	return at + " (current)"
}
