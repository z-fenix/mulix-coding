package cliutil

import (
	"context"
	"fmt"
	"time"

	"github.com/spf13/cobra"
	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/guard"
	"github.com/z-fenix/mulix-coding/internal/quality"
	"github.com/z-fenix/mulix-coding/internal/sessionctx"
	"github.com/z-fenix/mulix-coding/internal/state"
)

// newReviewCmd records the report's actual review verdict, bound to the
// delivery content it reviewed. One command does it: the binding
// is the content at recording time, and the remote tracker is checked at the
// next transition, not here.
func newReviewCmd() *cobra.Command {
	var change, decide, reason string
	cmd := &cobra.Command{Use: "review", Short: "Record the report's actual review verdict on the current delivery content", Long: `Record the report's actual review verdict on the current delivery content.

A blocked review returns to build, and so do the first two re-reviews that
still block. When the third blocks too, mulix neither returns to build nor
records an approval until a human decided how the change goes on. They may also
decide earlier, from the first re-review on, in build too. Record that decision,
never your own, with --decide:

  fix    one more fix round; past the third re-review, a review that blocks
         after it stops again
  waive  the findings are accepted: move each one to the report's deferred
         list with a waiver that gives the reason, then record the approval

The third choice is an amendment, which mulix amend records.`, Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		if decide == "" && (cmd.Flags().Changed("decide") || cmd.Flags().Changed("reason")) {
			return fmt.Errorf("--decide takes fix or waive, and --reason goes with it")
		}
		store, r, err := resolveCommandContext(cmd, change, sessionctx.Mutate)
		if err != nil {
			return err
		}
		if err := requireChange(r); err != nil {
			return err
		}
		if decide != "" {
			return decideReview(cmd, store, r, decide, reason)
		}
		root := store.Root()
		var verdict quality.ReviewVerdict
		var block *quality.ReviewBlock
		_, err = state.Update(cmd.Context(), root, r.Change, func(s *flow.State) error {
			subject, err := reviewSubject(cmd.Context(), root, *s)
			if err != nil {
				return err
			}
			if verdict, err = quality.CurrentReviewVerdict(s.QualityProject(root)); err != nil {
				return err
			}
			if verdict.Result == quality.ReviewApproved {
				if err := s.ReviewBlocked.CheckApproval(subject, verdict); err != nil {
					return err
				}
			}
			if err := s.ReviewBlocked.CheckReview(subject, verdict, s.Reviewed()); err != nil {
				return err
			}
			p, now := s.QualityProject(root), time.Now().UTC()
			contract, err := quality.LoadContract(p)
			if err != nil {
				return err
			}
			// The commit is where the incremental re-review starts; a project
			// outside Git records none.
			revision, committed := quality.CommittedRevision(cmd.Context(), p, contract)
			s.RetireReviewApproval()
			if verdict.Result == quality.ReviewBlocked {
				block = quality.NextReviewBlock(s.ReviewBlocked, subject, verdict, revision, committed, now)
				s.ReviewBlocked = block
				return nil
			}
			s.ReviewBlocked = nil
			s.ReviewApproval = &quality.ReviewApproval{Subject: subject, Verdict: verdict.Digest(), Revision: revision, Committed: committed, At: now}
			return nil
		}, nil)
		if err != nil {
			return err
		}
		if verdict.Result == quality.ReviewBlocked {
			fmt.Printf("recorded blocked review for %s by %q with %d blocking findings, round %d; no tests were run.", r.Change, verdict.Reviewer, len(verdict.Blocking), block.Rounds())
			if err := block.CheckDecided(); err != nil {
				fmt.Printf("\nStop: %v.\n", err)
				return nil
			}
			fmt.Println(" " + nextOnDecision(block, flow.PhaseVerify))
			return nil
		}
		fmt.Printf("recorded content-bound review for %s by %q; no tests were run\n", r.Change, verdict.Reviewer)
		return nil
	}}
	cmd.Flags().StringVar(&change, "change", "", "change id (defaults to effective context)")
	cmd.Flags().StringVar(&decide, "decide", "", "record the human's choice about a review that blocked again: fix or waive")
	cmd.Flags().StringVar(&reason, "reason", "", "with --decide: why the human chose it")
	return cmd
}

// decideReview records the human's choice about a review that blocked again
// (ADR 0015).
func decideReview(cmd *cobra.Command, store *sessionctx.Store, r sessionctx.Resolved, choice, reason string) error {
	var block *quality.ReviewBlock
	var phase flow.Phase
	_, err := state.Update(cmd.Context(), store.Root(), r.Change, func(s *flow.State) error {
		// While the fix of a round that went back on its own is under way, a
		// human may still decide (ADR 0019).
		if s.Phase != flow.PhaseBuild {
			if err := requireReviewPhase(*s); err != nil {
				return err
			}
		}
		phase = s.Phase
		var err error
		if block, err = s.ReviewBlocked.Decide(s.QualityProject(store.Root()), choice, reason, time.Now().UTC()); err != nil {
			return err
		}
		s.ReviewBlocked = block
		return nil
	}, nil)
	if err != nil {
		return err
	}
	fmt.Printf("recorded the human's decision on round %d of the review of %s: %s\n%s\n", block.Rounds(), r.Change, describeDecision(*block.Decision), nextOnDecision(block, phase))
	for _, f := range block.Decision.Waived {
		fmt.Printf("- %s\n", f)
	}
	return nil
}

func describeDecision(d quality.ReviewDecision) string {
	return fmt.Sprintf("%s, because %q", d.Choice, d.Reason)
}

// describeRounds says how often in a row the review blocked, and whether that
// waits for a human.
func describeRounds(b *quality.ReviewBlock) string {
	switch {
	case b.Amended:
		return "0 (an amendment since then started the count over)"
	case b.AwaitsDecision():
		return fmt.Sprintf("%d (awaits the human's decision)", b.Rounds())
	}
	return fmt.Sprint(b.Rounds())
}

// nextOnDecision says how the change goes on from a blocked review that
// awaits no decision.
func nextOnDecision(b *quality.ReviewBlock, phase flow.Phase) string {
	const waived = "ove each waived finding, word for word, from blocking to deferred with a waiver that gives the human's reason, approve each axis and run mulix review."
	switch {
	case b.Waived() && phase == flow.PhaseBuild:
		return "Leave build with mulix state transition build-complete, then m" + waived
	case b.Waived():
		return "M" + waived
	case phase == flow.PhaseBuild:
		return "Go on with the fix in build."
	}
	return "Return to build with mulix state transition verify-fail."
}

func requireReviewPhase(s flow.State) error {
	if s.Archived || (s.Phase != flow.PhaseVerify && s.Phase != flow.PhaseArchive) {
		return fmt.Errorf("review recording requires an unarchived change in verify or archive")
	}
	return nil
}

func reviewSubject(ctx context.Context, root string, s flow.State) (quality.ReviewSubject, error) {
	var subject quality.ReviewSubject
	if err := requireReviewPhase(s); err != nil {
		return subject, err
	}
	if err := guard.CheckAmendment(root, s); err != nil {
		return subject, err
	}
	p := s.QualityProject(root)
	contract, err := quality.LoadContract(p)
	if err != nil {
		return subject, err
	}
	return quality.CurrentReviewSubject(ctx, p, contract)
}
