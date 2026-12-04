package guard

import (
	"strings"
	"testing"
	"time"

	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/quality"
)

func verifyFailResult(t *testing.T, root string, s flow.State) Result {
	t.Helper()
	report := Run(root, s, flow.EventVerifyFail)
	if len(report.Results) != 1 || report.Results[0].Name != "verification-failed" {
		t.Fatalf("verify-fail checks = %+v", report.Results)
	}
	return report.Results[0]
}

// ADR 0006: verify-fail accepts a failed final run or a recorded blocked
// two-axis review of the current content, and nothing else.
func TestVerifyFailAcceptsCurrentBlockedReview(t *testing.T) {
	root, s := nativeGuardFixture(t, "none")
	s.Phase, s.Workflow, s.VerifyResult = flow.PhaseVerify, flow.WorkflowV2, flow.VerifyPass
	if r := verifyFailResult(t, root, s); r.Pass || !strings.Contains(r.Next, "no blocked review of the current content") {
		t.Fatalf("green suite without a blocked review accepted: %+v", r)
	}

	writeFile(t, root, s.ReportPath, "```mulix-review\nreviewer: independent reviewer\nresult: blocked\naxes:\n  standards: approved\n  spec: blocked\nblocking:\n  - 'AC-001: value lost'\n```\n")
	p := s.QualityProject(root)
	c, err := quality.LoadContract(p)
	if err != nil {
		t.Fatal(err)
	}
	subject, err := quality.CurrentReviewSubject(p, c)
	if err != nil {
		t.Fatal(err)
	}
	s.ReviewBlocked = &quality.ReviewBlock{Subject: subject, Reviewer: "independent reviewer", Blocking: []string{"AC-001: value lost"}, At: time.Unix(1_800_000_000, 0).UTC()}
	if r := verifyFailResult(t, root, s); !r.Pass {
		t.Fatalf("current blocked review refused: %+v", r)
	}

	missingSpec := s
	missingSpec.SpecPath += ".missing"
	if r := verifyFailResult(t, root, missingSpec); r.Pass || r.Next == "" {
		t.Fatalf("blocked review accepted without a readable contract: %+v", r)
	}

	writeFile(t, root, "value.go", "package fixture\nfunc Value() int { return 2 } // edited after review\n")
	if r := verifyFailResult(t, root, s); r.Pass || !strings.Contains(r.Next, "no longer applies") {
		t.Fatalf("blocked review of older content accepted: %+v", r)
	}

	s.VerifyResult = flow.VerifyFail
	if r := verifyFailResult(t, root, s); !r.Pass {
		t.Fatalf("failed final run refused: %+v", r)
	}
}
