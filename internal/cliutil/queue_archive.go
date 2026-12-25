package cliutil

import (
	"context"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"

	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/gitread"
	"github.com/z-fenix/mulix-coding/internal/guard"
	"github.com/z-fenix/mulix-coding/internal/integration"
	"github.com/z-fenix/mulix-coding/internal/lockfile"
	"github.com/z-fenix/mulix-coding/internal/quality"
	"github.com/z-fenix/mulix-coding/internal/sessionctx"
	"github.com/z-fenix/mulix-coding/internal/state"
)

// mergedUnderQueue reports whether the project had a merge queue where the
// change merged: that commit's own policy says so, not the one in the change's
// checkout, which may be older (ADR 0020). policy is the checkout's.
func mergedUnderQueue(ctx context.Context, root string, policy quality.Policy, merged string) (bool, error) {
	at, err := quality.PolicyAt(ctx, root, merged)
	if err != nil && policy.Queue {
		return false, fmt.Errorf("the quality policy at merge result %s cannot be read, so mulix cannot tell whether a merge queue has to test it: %w; fetch the target branch", merged, err)
	}
	return err == nil && at.Queue, nil
}

// readQueueResult replaces what the forge reported as the change's merge result
// by what Git shows, in a project that has a merge queue there: one push merges
// several requests. Any other project keeps the forge's answer.
func readQueueResult(ctx context.Context, root string, s flow.State, proof *integration.Evidence) error {
	policy, err := quality.LoadPolicy(root)
	if err != nil {
		return err
	}
	p, reported := s.QualityProject(root), proof.ResultOID
	try := func() (bool, error) {
		tip := ""
		branch := strings.TrimPrefix(s.Integration.Target.BaseRef, "refs/heads/")
		refs, err := gitread.Refs(ctx, root, "refs/remotes/*/"+branch)
		if err != nil {
			return false, err
		}
		for _, ref := range refs {
			if has, err := gitread.IsAncestor(ctx, root, reported, ref.OID); err == nil && has {
				tip = ref.OID
			}
		}
		if tip == "" {
			return false, fmt.Errorf("no remote's %s in this clone contains %s, which the forge names as the merge result; fetch it", branch, reported)
		}
		found := *proof
		if err := s.Integration.SetForgeResult(ctx, root, tip, reported, &found); err != nil {
			return false, err
		}
		queued, err := mergedUnderQueue(ctx, root, policy, found.ResultOID)
		if queued && err == nil {
			*proof = found
		}
		return queued, err
	}
	if _, err := try(); err == nil {
		return nil
	}
	// A failed fetch shows in what follows.
	_ = quality.FetchTarget(ctx, p, policy)
	if _, err := try(); err != nil && policy.Queue {
		return err
	}
	return nil
}

// batchOf finds the newest batch on this machine that proves the change: on a
// commit of the target branch that holds merged, its merge result, with every
// test of its acceptance mapping passed there. notes says, by commit, what the
// others lack.
func batchOf(ctx context.Context, root string, s flow.State, merged string) (batch *quality.BatchResult, notes map[string]string, err error) {
	batches, err := quality.Batches(ctx, root)
	if err != nil {
		return nil, nil, err
	}
	refs, err := gitread.Refs(ctx, root, "refs/remotes/*/"+strings.TrimPrefix(s.Integration.Target.BaseRef, "refs/heads/"))
	if err != nil {
		return nil, nil, err
	}
	notes = map[string]string{}
	for _, b := range batches {
		if holds, err := gitread.IsAncestor(ctx, root, merged, b.Commit); err != nil || !holds {
			continue
		}
		pushed := slices.ContainsFunc(refs, func(ref gitread.Ref) bool {
			on, err := gitread.IsAncestor(ctx, root, b.Commit, ref.OID)
			return err == nil && on
		})
		if !pushed {
			continue
		}
		i := slices.IndexFunc(b.Changes, func(c quality.BatchChange) bool {
			return c.Change == s.Change && c.Candidate == s.Integration.Candidate.OID
		})
		if i < 0 {
			continue // nobody looked at its tests there
		}
		if s.FinalRun != nil && b.Changes[i].Proves(s.FinalRun.Acceptance) {
			return &b, nil, nil
		}
		var lines []string
		for _, t := range b.Changes[i].Unproved() {
			lines = append(lines, t.String())
		}
		if len(lines) == 0 {
			lines = []string{"its acceptance mapping is another one by now"}
		}
		notes[b.Commit] = fmt.Sprintf("in the batch on %s %s", b.Commit, strings.Join(lines, "; "))
	}
	return nil, notes, nil
}

// checkBatch is the full backstop of a project with a merge queue: only a batch
// that holds the merge and passed the change's tests counts.
func checkBatch(ctx context.Context, root string, s flow.State, merged string) (*quality.RegressionEvidence, error) {
	batch, notes, err := batchOf(ctx, root, s, merged)
	if err != nil {
		return nil, err
	}
	if batch == nil {
		seen := "this machine has no batch that passed with it"
		if len(notes) > 0 {
			seen = strings.Join(slices.Sorted(maps.Values(notes)), "; ")
		}
		return nil, fmt.Errorf("archive needs a batch of the merge queue that holds merge result %s and passed every test of the change: %s. Run mulix queue run: it tests what merged past the queue, and archives it", merged, seen)
	}
	evidence := batch.Evidence()
	return &evidence, nil
}

// archiveMerged archives a change that merged through the merge queue, in the
// checkout that has its state, as mulix state transition archived does.
func archiveMerged(ctx context.Context, root, change string) error {
	store, err := sessionctx.Open(root)
	if err != nil {
		return err
	}
	_, err = state.Update(ctx, store.Root(), change, func(s *flow.State) error {
		if s.Archived {
			return fmt.Errorf("it is archived already")
		}
		verified, err := checkTrackerSync(ctx, store.Root(), *s, flow.EventArchived)
		if err != nil {
			return fmt.Errorf("tracker sync: %w", err)
		}
		if report := guard.Run(ctx, store.Root(), *s, flow.EventArchived); !report.Passed() {
			var lines []string
			for _, f := range report.Failures() {
				lines = append(lines, f.Name+": "+f.Next)
			}
			return fmt.Errorf("its readiness checks failed: %s", strings.Join(lines, "; "))
		}
		if err := takeArchiveEvidence(ctx, store.Root(), s, verified); err != nil {
			return err
		}
		next, err := flow.Apply(*s, flow.EventArchived)
		if err == nil {
			*s = next
		}
		return err
	}, func(next flow.State) error {
		_, err := store.ClearActiveIf(ctx, next.Change)
		return err
	})
	return err
}

// takeArchiveEvidence reads what archive needs of the merge into s, while the
// tracker's texts stay as verified.
func takeArchiveEvidence(ctx context.Context, root string, s *flow.State, verified []verifiedTrackerSnapshot) error {
	recheck := func() error {
		if err := recheckTrackerInputs(root, *s, verified); err != nil {
			return fmt.Errorf("tracker sync for %s: %w", flow.EventArchived, err)
		}
		return nil
	}
	if err := recheck(); err != nil {
		return err
	}
	proof, err := readArchiveEvidence(ctx, root, *s)
	if err != nil {
		return err
	}
	if err := recheck(); err != nil {
		return err
	}
	backstop, payments, err := checkAfterMerge(ctx, root, *s, proof)
	if err != nil {
		return err
	}
	if err := recheck(); err != nil {
		return err
	}
	updated := *s.Integration
	updated.Evidence = proof
	s.Integration = &updated
	s.Regression, s.OwedPayments = backstop, payments
	return nil
}

// writeTimeline closes an archived change's Issues, as mulix tracker close
// does; a change with a local tracker has none to close.
func writeTimeline(ctx context.Context, out io.Writer, root, change string) error {
	return lockfile.With(ctx, root, lockfile.ChangeKey(change), func() error {
		s, err := state.Load(root, change)
		if err != nil {
			return err
		}
		if s.Tracker == nil || s.Tracker.Target.Kind == "markdown" {
			return nil
		}
		return closeIssues(ctx, out, root, s, false)
	})
}
