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
	report := Run(t.Context(), root, s, flow.EventVerifyFail)
	if len(report.Results) != 2 || report.Results[0].Name != "verification-failed" || report.Results[1].Name != "blocked-review-decided" {
		t.Fatalf("verify-fail checks = %+v", report.Results)
	}
	return report.Results[0]
}

// ADR 0006: verify-fail accepts a failed final run or a recorded blocked
// two-axis review of the current content, and nothing else.
func TestVerifyFailAcceptsCurrentBlockedReview(t *testing.T) {
	root, s := buildFixture(t, "none")
	s.Phase, s.Workflow, s.VerifyResult = flow.PhaseVerify, flow.WorkflowV3, flow.VerifyPass
	if r := verifyFailResult(t, root, s); r.Pass || !strings.Contains(r.Next, "no blocked review of the current content") {
		t.Fatalf("green suite without a blocked review accepted: %+v", r)
	}

	writeFile(t, root, s.ReportPath, "```mulix-review\nreviewer: independent reviewer\nresult: blocked\naxes:\n  standards: approved\n  spec: blocked\nblocking:\n  - 'AC-001: value lost'\n```\n")
	p := s.QualityProject(root)
	c, err := quality.LoadContract(p)
	if err != nil {
		t.Fatal(err)
	}
	verdict, err := quality.CurrentReviewVerdict(p)
	if err != nil {
		t.Fatal(err)
	}
	subject, err := quality.CurrentReviewSubject(t.Context(), p, c)
	if err != nil {
		t.Fatal(err)
	}
	s.ReviewBlocked = &quality.ReviewBlock{Subject: subject, Verdict: verdict.Digest(), At: time.Unix(1_800_000_000, 0).UTC()}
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

// ADR 0019: once the third re-review blocks, a change leaves neither verify nor
// archive for build before a human decided, also with a red final run, and
// forcing recovery does not replace the decision.
func TestReturnToBuildAwaitsTheDecisionPastTheRoundLimit(t *testing.T) {
	root, s := buildFixture(t, "none")
	s.Workflow, s.VerifyResult = flow.WorkflowV3, flow.VerifyFail
	at := time.Unix(1_800_000_000, 0).UTC()
	decided := func(event flow.Event) Result {
		t.Helper()
		for _, r := range Run(t.Context(), root, s, event).Results {
			if r.Name == "blocked-review-decided" {
				return r
			}
		}
		t.Fatalf("%s does not check the decision", event)
		return Result{}
	}
	exits := []struct {
		phase flow.Phase
		event flow.Event
	}{{flow.PhaseVerify, flow.EventVerifyFail}, {flow.PhaseArchive, flow.EventVerifyFail}, {flow.PhaseArchive, flow.EventArchiveFeedback}}
	for _, exit := range exits {
		s.Phase = exit.phase
		s.ReviewBlocked = &quality.ReviewBlock{Round: 4, At: at}
		r := decided(exit.event)
		if r.Pass || !r.BlocksRecovery {
			t.Fatalf("%s from %s did not stop: %+v", exit.event, exit.phase, r)
		}
		for _, choice := range []string{"--decide fix", "--decide waive", "mulix amend"} {
			if !strings.Contains(r.Next, choice) {
				t.Fatalf("the stop does not offer %q: %s", choice, r.Next)
			}
		}
		for name, b := range map[string]*quality.ReviewBlock{
			"no block":    nil,
			"first round": {Round: 1, At: at},
			"third round": {Round: 3, At: at},
			"decided":     {Round: 4, Decision: &quality.ReviewDecision{Choice: quality.DecideFix, Reason: "known", At: at}, At: at},
			"amended":     {Amended: true, At: at},
		} {
			if s.ReviewBlocked = b; !decided(exit.event).Pass {
				t.Fatalf("%s from %s stopped with %s", exit.event, exit.phase, name)
			}
		}
	}
}
