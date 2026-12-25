package cliutil

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/quality"
	"github.com/z-fenix/mulix-coding/internal/queue"
	"github.com/z-fenix/mulix-coding/internal/sessionctx"
	"github.com/z-fenix/mulix-coding/internal/state"
	"github.com/z-fenix/mulix-coding/internal/tracker"
)

func newQueueWaiveCmd() *cobra.Command {
	var missing, test, issue, reason string
	cmd := &cobra.Command{
		Use: "waive", Short: "Record that a human lets a gap in the merge queue's run pass",
		Long: `Record a human's word about the merge queue's run of every test. Give one of
--missing and --test.

--test SUITE:TEST lets a test fail in every batch that the queue has seen fail
on the target branch itself. It needs --issue, the open Issue that tracks the
failure, and holds until a batch has passed the test, its suite is defined anew
or the Issue closes. A test that a waiting change maps cannot be waived.

--missing SUITE:ITEM lets an item go that the suite's list named in the last
batch that passed and no longer names, although its file did not change since.
--missing SUITE does so for all that the suite's list lacks. It holds until a
batch without them has passed.`,
		Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
			sessions, err := sessionctx.Open(".")
			if err != nil {
				return err
			}
			root := sessions.Root()
			if err := requireCLIContract(root, cmd.ErrOrStderr()); err != nil {
				return err
			}
			if (missing == "") == (test == "") {
				return fmt.Errorf("name what may pass: --test SUITE:TEST or --missing SUITE[:ITEM]")
			}
			if reason = oneLine(reason); reason == "" {
				return fmt.Errorf("a waiver needs --reason, in the human's words")
			}
			t, err := findQueueTarget(cmd, root)
			if err != nil {
				return err
			}
			store, err := queue.Open(cmd.Context(), root)
			if err != nil {
				return err
			}
			if test != "" {
				return waiveBaseFailure(cmd.Context(), store, root, t, test, issue, reason)
			}
			return waiveMissing(cmd.Context(), store, root, t, missing, reason)
		},
	}
	cmd.Flags().StringVar(&test, "test", "", "the SUITE:TEST that fails on the target branch")
	cmd.Flags().StringVar(&issue, "issue", "", "the open Issue that tracks the failure of --test")
	cmd.Flags().StringVar(&missing, "missing", "", "the SUITE:ITEM, or the SUITE, whose list may lack what it named before")
	cmd.Flags().StringVar(&reason, "reason", "", "why, in the human's words")
	return cmd
}

func waiveMissing(ctx context.Context, store *queue.Store, root string, t queueTarget, missing, reason string) error {
	last, err := quality.LastBatch(ctx, root, t.tip)
	if err != nil {
		return err
	}
	if last == nil {
		return fmt.Errorf("no batch of this machine passed on %s yet, so no list can lack anything", t.policy.Base)
	}
	suite, item, one := strings.Cut(missing, ":")
	named := last.Listed(suite)
	if len(named) == 0 {
		return fmt.Errorf("the last batch that passed, on %s, has no list of a suite %q", last.Commit, suite)
	}
	if one && !slices.Contains(named, item) {
		return fmt.Errorf("the list of suite %s did not name %q in the last batch that passed, on %s", suite, item, last.Commit)
	}
	if err := store.Update(ctx, func(q *queue.Queue) error {
		q.Missing = append(slices.DeleteFunc(q.Missing, func(m queue.MissingWaiver) bool { return m.Item == missing }), queue.MissingWaiver{Item: missing, Reason: reason, At: time.Now().UTC()})
		return nil
	}); err != nil {
		return err
	}
	fmt.Printf("The list of suite %s may lack %s until a batch without it has passed. mulix queue run tests what waits.\n", suite, map[bool]string{true: "`" + item + "`", false: "what it named before"}[one])
	return nil
}

// waiveBaseFailure records that a test may fail in every batch: the queue saw
// it fail on the target branch itself.
func waiveBaseFailure(ctx context.Context, store *queue.Store, root string, t queueTarget, test, issue, reason string) error {
	number, err := queueIssue(ctx, root, issue)
	if err != nil {
		return err
	}
	var w quality.BaselineWaiver
	if err := store.Update(ctx, func(q *queue.Queue) error {
		var mapped []quality.AcceptanceEntry
		for _, e := range q.Entries {
			s, err := state.Load(e.Root, e.Change)
			if err != nil {
				return fmt.Errorf("the tests of change %s, which waits: %w", e.Change, err)
			}
			if s.FinalRun == nil {
				continue // it leaves with the next run
			}
			for _, a := range s.FinalRun.Acceptance {
				a.Criterion += " of " + e.Change
				mapped = append(mapped, a)
			}
		}
		if w, err = quality.NewQueueWaiver(t.policy, mapped, q.Base, test, number, reason); err != nil {
			return err
		}
		q.Waivers = quality.AddWaiver(q.Waivers, w)
		return nil
	}); err != nil {
		return err
	}
	fmt.Printf("Waived for every batch: %s\nIt holds until a batch has passed the test, its suite is defined anew or the Issue closes. mulix queue run tests what waits.\n", w)
	return nil
}

// projectTracker stands for a change that uses the project's tracker and has
// no Issue of its own.
func projectTracker(root string) (flow.State, error) {
	issues, configured, err := tracker.LoadConfig(root)
	if err != nil {
		return flow.State{}, fmt.Errorf("loading tracker configuration: %w", err)
	}
	if !configured {
		return flow.State{}, errNoTrackerConfig
	}
	binding, err := tracker.NewChangeBinding(issues)
	return flow.State{SingleTask: true, Tracker: binding}, err
}

// queueIssue checks the Issue of a waiver: it is open, and does not close with
// a change that is under way.
func queueIssue(ctx context.Context, root, issue string) (string, error) {
	s, err := projectTracker(root)
	if err != nil {
		return "", err
	}
	number, err := trackingIssue(root, s, issue)
	if err != nil {
		return "", err
	}
	if !localIssues(s) {
		for _, c := range openChanges(ctx, root) {
			if localIssues(c.state) || c.state.Tracker.Target.Project != s.Tracker.Target.Project {
				continue
			}
			if _, err := trackingIssue(root, c.state, number); err != nil {
				return "", fmt.Errorf("change %s: %w", c.state.Change, err)
			}
		}
	}
	closed, err := queueIssueClosed(ctx, root, number)
	if err == nil && closed {
		err = fmt.Errorf("Issue #%s is closed; name the open Issue that tracks the failure", number)
	}
	return number, err
}

// queueIssueClosed asks the project's tracker. A local one keeps no state: the
// file is enough.
func queueIssueClosed(ctx context.Context, root, issue string) (bool, error) {
	s, err := projectTracker(root)
	if err != nil {
		return false, err
	}
	if localIssues(s) {
		return false, checkLocalIssue(root, issue)
	}
	target, err := verifiedTarget(ctx, s)
	if err != nil {
		return false, err
	}
	found, err := (tracker.Client{}).Get(ctx, target, issue)
	if err != nil {
		return false, fmt.Errorf("Issue #%s could not be read: %w", issue, err)
	}
	return found.Closed, nil
}
