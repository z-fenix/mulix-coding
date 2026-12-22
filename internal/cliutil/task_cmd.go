package cliutil

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/gitread"
	"github.com/z-fenix/mulix-coding/internal/guard"
	"github.com/z-fenix/mulix-coding/internal/layout"
	"github.com/z-fenix/mulix-coding/internal/quality"
	"github.com/z-fenix/mulix-coding/internal/sessionctx"
	"github.com/z-fenix/mulix-coding/internal/state"
)

func newTaskCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "task", Short: "Record the plan's finished tasks"}
	cmd.AddCommand(newTaskDoneCmd())
	return cmd
}

func newTaskDoneCmd() *cobra.Command {
	var change, revision string
	cmd := &cobra.Command{
		Use: "done <task-number>", Short: "Record the commit that finished a task",
		Long: `Record that a task of the plan is finished, with the commit that finished it:
HEAD, or --commit. The checked-out branch must contain the commit. mulix handoff
lists it, and build-complete needs one for every task. A second record replaces
the first.`,
		Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
			n, err := strconv.Atoi(args[0])
			if err != nil || n < 1 {
				return fmt.Errorf("name the task by its number, not %q", args[0])
			}
			store, r, err := resolveCommandContext(cmd, change, sessionctx.Mutate)
			if err != nil {
				return err
			}
			if err := requireChange(r); err != nil {
				return err
			}
			ctx, root := cmd.Context(), store.Root()
			oid, err := gitread.Commit(ctx, root, revision)
			if err != nil {
				return fmt.Errorf("a finished task needs its commit: %w", err)
			}
			_, err = state.Update(ctx, root, r.Change, func(s *flow.State) error {
				if s.Phase != flow.PhaseBuild || s.Archived {
					return fmt.Errorf("tasks are finished in an active build phase; this change is in %s", s.Phase)
				}
				if s.Light() {
					return fmt.Errorf("a light change has no tasks to record; run mulix state transition build-complete once its work is committed")
				}
				if err := guard.CheckAmendment(root, *s); err != nil {
					return err
				}
				c, err := quality.LoadContract(s.QualityProject(root))
				if err != nil {
					return err
				}
				if !slices.Contains(c.Tasks, n) {
					return fmt.Errorf("Task %d is not an active task of this change; its tasks are %s", n, formatTaskOrder(c.Tasks))
				}
				if err := guard.InHistory(ctx, root, n, oid); err != nil {
					return err
				}
				s.RecordTaskCommit(n, oid)
				return nil
			}, nil)
			if err != nil {
				return err
			}
			subject, err := gitread.Output(ctx, root, "log", "-1", "--format=%s", oid, "--")
			if err != nil {
				return err
			}
			fmt.Printf("Task %d of %s is finished by %s %s\n", n, r.Change, oid, strings.TrimSpace(string(subject)))
			// Other tasks may be under way, so this is no error. The change's own
			// record is committed before its integration.
			files, err := gitread.Uncommitted(ctx, root)
			if err != nil {
				return nil
			}
			files = slices.DeleteFunc(files, func(f string) bool { return strings.HasPrefix(f, layout.RuntimeDir+"/") })
			if len(files) > 0 {
				fmt.Printf("note: %d file(s) here are not committed, so they belong to no finished task: %s\n", len(files), strings.Join(files, ", "))
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&change, "change", "", "change id (must match effective session context)")
	cmd.Flags().StringVar(&revision, "commit", "HEAD", "the commit that finished the task")
	return cmd
}
