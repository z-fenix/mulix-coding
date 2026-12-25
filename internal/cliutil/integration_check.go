package cliutil

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/gitread"
	"github.com/z-fenix/mulix-coding/internal/integration"
	"github.com/z-fenix/mulix-coding/internal/quality"
	"github.com/z-fenix/mulix-coding/internal/tracker"
)

func checkArchiveFeedbackPending(ctx context.Context, root string, s flow.State) error {
	if err := checkPendingIntegration(ctx, root, s.Integration); err != nil {
		return err
	}
	for _, prior := range s.IntegrationHistory {
		if err := checkPendingIntegration(ctx, root, &prior); err != nil {
			return err
		}
	}
	return nil
}

func checkPendingIntegration(ctx context.Context, root string, in *integration.State) error {
	if in == nil || in.Candidate == nil {
		return nil
	}
	if err := in.Validate(false); err != nil {
		return err
	}
	integrated := false
	if in.Target.Kind == "local" {
		tip, err := in.Target.LocalTip(ctx, root)
		if err != nil {
			return err
		}
		integrated, err = gitread.IsAncestor(ctx, root, in.Candidate.OID, tip)
		if err != nil {
			return err
		}
	} else if in.Request != nil {
		r, err := (tracker.Client{}).ReadIntegrationRequest(ctx, *in.Target.Forge, in.Request.Number)
		if err != nil {
			return fmt.Errorf("cannot determine whether the linked request is still pending: %w", err)
		}
		if r.ID != in.Request.ID || "refs/heads/"+r.Base != in.Target.BaseRef {
			return fmt.Errorf("linked request no longer matches the pinned integration target")
		}
		integrated = r.State == "merged"
	}
	if integrated {
		return fmt.Errorf("change is already integrated; finish recording the original delivery and handle new feedback in a new change")
	}
	return nil
}

var errNotMergedYet = errors.New("the linked request has not verifiably merged into the pinned target")

func readArchiveEvidence(ctx context.Context, root string, s flow.State) (*integration.Evidence, error) {
	if s.Archived {
		return nil, fmt.Errorf("change is already archived")
	}
	if s.Integration == nil || s.Integration.Candidate == nil {
		return nil, fmt.Errorf("archive requires a candidate prepared for its target; run mulix integration prepare")
	}
	in := s.Integration
	candidate := in.Candidate
	var proof integration.Evidence
	verifyRevision := candidate.OID
	if in.Target.Kind == "local" {
		result, err := in.IntegratedLocalResult(ctx, root)
		if err != nil {
			return nil, err
		}
		proof.ResultOID, verifyRevision = result, result
	} else {
		if in.Request == nil {
			return nil, fmt.Errorf("archive requires a linked PR or MR for the pinned target")
		}
		r, err := in.ReadRequest(ctx, in.Request.Number)
		if err != nil {
			return nil, err
		}
		if r.ID != in.Request.ID || r.State != "merged" {
			return nil, errNotMergedYet
		}
		proof.ResultOID, proof.MergedAt = r.ResultOID, r.MergedAt
		if err := readQueueResult(ctx, root, s, &proof); err != nil {
			return nil, err
		}
	}
	r, err := verifiedCommit(ctx, root, s)
	if err != nil {
		return nil, err
	}
	policy, err := quality.LoadPolicy(root)
	if err != nil {
		return nil, err
	}
	if same, err := quality.OnlyTookIn(ctx, s.QualityProject(root), policy.Base, r.Snapshot.Revision, verifyRevision); err != nil || !same {
		return nil, fmt.Errorf("verification must match the local merge result or the exact forge candidate")
	}
	if r.Snapshot.Project != candidate.Checkout || r.Snapshot.Contract != candidate.Contract || r.Snapshot.Tests != candidate.Tests || r.Snapshot.Karate != candidate.Karate {
		return nil, fmt.Errorf("verification no longer matches the prepared change's acceptance inputs")
	}
	if in.Target.Kind == "local" {
		tip, err := in.Target.LocalTip(ctx, root)
		if err != nil {
			return nil, err
		}
		if has, err := gitread.IsAncestor(ctx, root, proof.ResultOID, tip); err != nil || !has {
			return nil, fmt.Errorf("the pinned target changed during the archive check; retry")
		}
	}
	proof.ReceiptID, proof.Observed = r.ID, time.Now().UTC()
	return &proof, nil
}
