package cliutil

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/z-fenix/mulix-coding/internal/quality"
	"github.com/z-fenix/mulix-coding/internal/queue"
	"github.com/z-fenix/mulix-coding/internal/sessionctx"
)

func newQueueWaiveCmd() *cobra.Command {
	var missing, reason string
	cmd := &cobra.Command{
		Use: "waive", Short: "Record that a human lets a gap in the merge queue's run pass",
		Long: `Record a human's word about the merge queue's run of every test.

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
			if missing == "" {
				return fmt.Errorf("name what may pass: --missing SUITE[:ITEM]")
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
			return waiveMissing(cmd.Context(), store, root, t, missing, reason)
		},
	}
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
