package guard

import (
	"context"
	"fmt"
	"strings"

	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/quality"
)

func qualityResult(name string, err error) Result {
	if err != nil {
		return Result{Name: name, Next: err.Error()}
	}
	return Result{Name: name, Pass: true}
}

// checkAcceptanceCriteria reads and parses the spec, so a missing or empty
// spec fails here too.
func checkAcceptanceCriteria(_ context.Context, root string, s flow.State) Result {
	const name = "acceptance-criteria-present"
	if s.SpecPath == "" {
		return Result{Name: name, Next: "No spec path recorded in state yet."}
	}
	data, err := quality.ReadProjectFile(root, s.SpecPath)
	if err != nil || strings.TrimSpace(string(data)) == "" {
		return Result{Name: name, Next: fmt.Sprintf("Write the spec at %s first.", s.SpecPath)}
	}
	_, err = quality.ValidateSpec(s.QualityProject(root))
	return qualityResult(name, err)
}

func checkAcceptanceMatrix(_ context.Context, root string, s flow.State) Result {
	_, err := quality.LoadContract(s.QualityProject(root))
	return qualityResult("acceptance-matrix-complete", err)
}

func checkReviewApproval(ctx context.Context, root string, s flow.State) Result {
	p := s.QualityProject(root)
	c, err := quality.LoadContract(p)
	if err == nil {
		err = quality.ValidateContentReview(ctx, p, c, s.ReviewApproval)
	}
	return qualityResult("review-approval-current", err)
}

func checkVerificationEvidence(ctx context.Context, root string, s flow.State) Result {
	p := s.QualityProject(root)
	c, err := quality.LoadContract(p)
	if err == nil {
		err = quality.ValidateVerification(ctx, p, c, s.FinalRun)
	}
	return qualityResult("verification-evidence-current", err)
}
