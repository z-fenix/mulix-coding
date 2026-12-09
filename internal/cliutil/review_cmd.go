package cliutil

import (
	"fmt"
	"time"

	"github.com/spf13/cobra"
	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/gitread"
	"github.com/z-fenix/mulix-coding/internal/guard"
	"github.com/z-fenix/mulix-coding/internal/quality"
	"github.com/z-fenix/mulix-coding/internal/sessionctx"
	"github.com/z-fenix/mulix-coding/internal/state"
)

// newReviewCmd records the report's actual review verdict, bound to the
// delivery content it reviewed. One command does it (ADR 0010): the binding
// is the content at recording time, and the remote tracker is checked at the
// next transition, not here.
func newReviewCmd() *cobra.Command {
	var change string
	cmd := &cobra.Command{Use: "review", Short: "Record the report's actual review verdict on the current delivery content", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		store, r, err := resolveCommandContext(cmd, change, sessionctx.Mutate)
		if err != nil {
			return err
		}
		if err := requireChange(r); err != nil {
			return err
		}
		root := store.Root()
		var verdict quality.ReviewVerdict
		_, err = state.Update(cmd.Context(), root, r.Change, func(s *flow.State) error {
			subject, err := reviewSubject(root, *s)
			if err != nil {
				return err
			}
			if verdict, err = quality.CurrentReviewVerdict(s.QualityProject(root)); err != nil {
				return err
			}
			s.RetireReviewApproval()
			now := time.Now().UTC()
			if verdict.Result == quality.ReviewBlocked {
				// The commit is where the incremental re-review starts; a
				// project outside Git records none.
				revision, _ := gitread.Commit(cmd.Context(), root, "HEAD")
				s.ReviewBlocked = &quality.ReviewBlock{Subject: subject, Verdict: verdict.Digest(), Revision: revision, At: now}
				return nil
			}
			s.ReviewBlocked = nil
			s.ReviewApproval = &quality.ReviewApproval{Subject: subject, Verdict: verdict.Digest(), At: now}
			return nil
		}, nil)
		if err != nil {
			return err
		}
		if verdict.Result == quality.ReviewBlocked {
			fmt.Printf("recorded blocked review for %s by %q with %d blocking findings; no tests were run. Return to build with mulix state transition verify-fail.\n", r.Change, verdict.Reviewer, len(verdict.Blocking))
			return nil
		}
		fmt.Printf("recorded content-bound review for %s by %q; no tests were run\n", r.Change, verdict.Reviewer)
		return nil
	}}
	cmd.Flags().StringVar(&change, "change", "", "change id (defaults to effective context)")
	return cmd
}

func reviewSubject(root string, s flow.State) (quality.ReviewSubject, error) {
	var subject quality.ReviewSubject
	if s.Archived || (s.Phase != flow.PhaseVerify && s.Phase != flow.PhaseArchive) {
		return subject, fmt.Errorf("review recording requires an unarchived change in verify or archive")
	}
	if err := guard.CheckAmendment(root, s); err != nil {
		return subject, err
	}
	p := s.QualityProject(root)
	contract, err := quality.LoadContract(p)
	if err != nil {
		return subject, err
	}
	return quality.CurrentReviewSubject(p, contract)
}
