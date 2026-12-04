package cliutil

import (
	"context"
	"encoding/json"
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

func newReviewCmd() *cobra.Command {
	var change, expect string
	var dryRun bool
	cmd := &cobra.Command{Use: "review", Short: "Preview or record an actual review verdict on the current delivery content", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		if dryRun == (expect != "") {
			return fmt.Errorf("use --dry-run before review, then --expect TOKEN after the actual verdict")
		}
		mode := sessionctx.Mutate
		if dryRun {
			mode = sessionctx.InspectReadOnly
		}
		store, r, err := resolveCommandContext(cmd, change, mode)
		if err != nil {
			return err
		}
		if err := requireChange(r); err != nil {
			return err
		}
		root := store.Root()
		if dryRun {
			subject, token, err := reviewPreview(cmd.Context(), root, *r.State)
			if err != nil {
				return err
			}
			fmt.Printf("change: %s\ncontract: %s\nsource: %s\ntests: %s\ndesign: %s\ntoken: %s\n", subject.Change, subject.Contract, subject.Source, subject.Tests, subject.Design, token)
			return nil
		}
		result, err := state.Update(cmd.Context(), root, r.Change, func(s *flow.State) error {
			subject, token, err := reviewPreview(cmd.Context(), root, *s)
			if err != nil {
				return err
			}
			if token != expect {
				return fmt.Errorf("review token is stale; review the exact current content and acceptance again")
			}
			verdict, err := quality.CurrentReviewVerdict(s.QualityProject(root))
			if err != nil {
				return err
			}
			s.RetireReviewApproval()
			now := time.Now().UTC()
			if verdict.Result == quality.ReviewBlocked {
				// The commit is where the incremental re-review starts; a
				// project outside Git records none.
				revision, _ := gitread.Commit(cmd.Context(), root, "HEAD")
				s.ReviewBlocked = &quality.ReviewBlock{Subject: subject, Reviewer: verdict.Reviewer, Revision: revision, Axes: verdict.BlockedAxes, Blocking: verdict.Blocking, At: now}
				return nil
			}
			s.ReviewBlocked = nil
			s.ReviewApproval = &quality.ReviewApproval{Subject: subject, Reviewer: verdict.Reviewer, At: now}
			return nil
		}, nil)
		if err != nil {
			return err
		}
		if b := result.State.ReviewBlocked; b != nil && result.State.ReviewApproval == nil {
			fmt.Printf("recorded blocked review for %s by %q with %d blocking findings; no tests were run. Return to build with mulix state transition verify-fail.\n", r.Change, b.Reviewer, len(b.Blocking))
			return nil
		}
		fmt.Printf("recorded content-bound review for %s by %q; no tests were run\n", r.Change, result.State.ReviewApproval.Reviewer)
		return nil
	}}
	cmd.Flags().StringVar(&change, "change", "", "change id (defaults to effective context)")
	cmd.Flags().StringVar(&expect, "expect", "", "exact subject token shown before review")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "preview without recording a verdict")
	return cmd
}

func reviewPreview(ctx context.Context, root string, s flow.State) (quality.ReviewSubject, string, error) {
	var subject quality.ReviewSubject
	if s.Archived || (s.Phase != flow.PhaseVerify && s.Phase != flow.PhaseArchive) {
		return subject, "", fmt.Errorf("review recording requires an unarchived change in verify or archive")
	}
	verified, err := checkTrackerSync(ctx, root, s, flow.EventVerifyPass)
	if err != nil {
		return subject, "", fmt.Errorf("tracker sync for review: %w", err)
	}
	if err := guard.CheckAmendment(root, s); err != nil {
		return subject, "", err
	}
	p := s.QualityProject(root)
	contract, err := quality.LoadContract(p)
	if err != nil {
		return subject, "", err
	}
	subject, err = quality.CurrentReviewSubject(p, contract)
	if err != nil {
		return subject, "", err
	}
	if err = recheckTrackerInputs(root, s, verified); err != nil {
		return subject, "", fmt.Errorf("tracker sync for review: %w", err)
	}
	payload, err := json.Marshal([]any{"mulix.review.v1", subject, s.Phase, s.UpdatedAt})
	if err != nil {
		return subject, "", err
	}
	return subject, quality.Digest(payload), nil
}
