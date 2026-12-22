package cliutil

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/state"
)

const (
	qualityReportPath  = ".mulix/.runtime/quality/report.md"
	bothAxesApproved   = "axes:\n  standards: approved\n  spec: approved\n"
	specAxisApproved   = "axes:\n  spec: approved\n"
	specAxisBlocked    = "axes:\n  standards: approved\n  spec: blocked\n"
	oneBlockingFinding = "blocking:\n  - 'AC-001: Value ignores the requested input (spec FR-001)'\n"
)

func twoAxisVerdict(result, axes, findings string) string {
	return "```mulix-review\nreviewer: independent test reviewer\nresult: " + result + "\n" + axes + findings + "```\n"
}

// resolved states that earlier blocking findings are fixed.
func resolved(findings ...string) string {
	out := "resolved:\n"
	for _, f := range findings {
		out += "  - finding: '" + f + "'\n    result: 'fixed in value.go'\n"
	}
	return out
}

func appendQualityCLIFile(t *testing.T, root, rel, text string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	qualityCLIFile(t, root, rel, string(data)+text)
}

// prepareV2Verification leaves a v2 change in verify with its task finished
// and no review record yet.
func prepareV2Verification(t *testing.T, root string) {
	t.Helper()
	initMulixRoot(t, root)
	setupQualityCLI(t, root, "quality")
	buildValue(t, root)
	s, err := state.Load(root, "quality")
	if err != nil {
		t.Fatal(err)
	}
	s.Workflow = flow.WorkflowV3
	saveStateForTest(t, root, s)
	qualityCommand(t, "state", "transition", "build-complete")
	initDeliveryGit(t, root)
}

// ADR 0006: v2 runs the full suite before the two-axis review, and recording
// the review afterwards leaves the final run current.
func TestV2VerifyRunsBeforeReviewAndReviewKeepsTheRun(t *testing.T) {
	root := chdirTemp(t)
	prepareV2Verification(t, root)

	qualityCommand(t, "verify")
	appendQualityCLIFile(t, root, qualityReportPath, "\n"+twoAxisVerdict("approved", bothAxesApproved,
		"blocking: []\ndeferred:\n  - axis: standards\n    finding: 'possible Feature Envy in value.go'\n  - axis: spec\n    finding: 'TC-001 asserts only one literal'\n    waiver: 'the human accepted one literal for this change'\n"))
	recordFixtureReview(t)
	qualityCommand(t, "guard", "verify-pass")

	appendQualityCLIFile(t, root, qualityReportPath, "\nProse edited after verification.\n")
	rejectDeliveryCommand(t, "verification report changed after execution", "guard", "verify-pass")
}

// A blocked two-axis review of the current content is a failed verification:
// it is recorded like an approval and lets verify-fail return to build.
func TestV2BlockedReviewReturnsToBuild(t *testing.T) {
	root := chdirTemp(t)
	prepareV2Verification(t, root)
	qualityCommand(t, "verify")
	rejectDeliveryCommand(t, "verification-failed", "state", "transition", "verify-fail")

	appendQualityCLIFile(t, root, qualityReportPath, "\n"+twoAxisVerdict("blocked", specAxisBlocked, oneBlockingFinding))
	// Writing the verdict is not recording it.
	rejectDeliveryCommand(t, "verification-failed", "state", "transition", "verify-fail")
	out := qualityCommand(t, "review")
	if !strings.Contains(out, "blocked") {
		t.Fatalf("blocked review was not reported as blocked: %s", out)
	}
	rejectDeliveryCommand(t, "approved result and no blocking findings", "guard", "verify-pass")

	qualityCLIFile(t, root, "unreviewed.txt", "content the blocked review did not see\n")
	rejectDeliveryCommand(t, "blocked review no longer applies", "state", "transition", "verify-fail")
	if err := os.Remove(filepath.Join(root, "unreviewed.txt")); err != nil {
		t.Fatal(err)
	}

	qualityCommand(t, "state", "transition", "verify-fail")
	s, err := state.Load(root, "quality")
	if err != nil {
		t.Fatal(err)
	}
	if s.Phase != flow.PhaseBuild || s.VerifyFailures != 1 || s.ReviewApproval != nil {
		t.Fatalf("verify-fail did not return to build as a failure: phase %s, failures %d, approval %+v", s.Phase, s.VerifyFailures, s.ReviewApproval)
	}
	// The re-review answers these findings, whatever the report says by then.
	if b := s.ReviewBlocked; b == nil || b.Verdict == "" || len(b.Findings) != 1 || !strings.Contains(b.Findings[0], "AC-001") {
		t.Fatalf("blocked review was not kept for the fix: %+v", s.ReviewBlocked)
	}
	if out := qualityCommand(t, "state", "show"); !strings.Contains(out, "review_blocked: recorded (mulix handoff lists the findings") {
		t.Fatalf("state show does not report the blocked review:\n%s", out)
	}
	if out := qualityCommand(t, "handoff"); !strings.Contains(out, "independent test reviewer") {
		t.Fatalf("handoff does not read the blocked findings from the report:\n%s", out)
	}
}

// An approved review, or a green suite alone, never justifies verify-fail; a
// later approval replaces an earlier blocked verdict.
func TestV2ApprovedReviewReplacesBlockedVerdict(t *testing.T) {
	root := chdirTemp(t)
	prepareV2Verification(t, root)
	qualityCommand(t, "verify")
	appendQualityCLIFile(t, root, qualityReportPath, "\n"+twoAxisVerdict("blocked", specAxisBlocked, oneBlockingFinding))
	recordFixtureReview(t)

	report, err := os.ReadFile(filepath.Join(root, qualityReportPath))
	if err != nil {
		t.Fatal(err)
	}
	approved := strings.Replace(string(report), twoAxisVerdict("blocked", specAxisBlocked, oneBlockingFinding), twoAxisVerdict("approved", specAxisApproved, "blocking: []\n"+resolved("AC-001: Value ignores the requested input (spec FR-001)")), 1)
	qualityCLIFile(t, root, qualityReportPath, approved)
	recordFixtureReview(t)
	rejectDeliveryCommand(t, "verification-failed", "state", "transition", "verify-fail")
	s, err := state.Load(root, "quality")
	if err != nil {
		t.Fatal(err)
	}
	if s.ReviewBlocked != nil || s.ReviewApproval == nil {
		t.Fatalf("approval did not replace the blocked verdict: blocked %+v, approval %+v", s.ReviewBlocked, s.ReviewApproval)
	}
	qualityCommand(t, "state", "transition", "verify-pass")
}

func TestV2ReviewRejectsMalformedVerdicts(t *testing.T) {
	root := chdirTemp(t)
	prepareV2Verification(t, root)
	for _, tc := range []struct{ name, verdict, reason string }{
		{"blocked without findings", twoAxisVerdict("blocked", specAxisBlocked, "blocking: []\n"), "blocked review needs"},
		{"blocked with both axes approved", twoAxisVerdict("blocked", bothAxesApproved, oneBlockingFinding), "blocked review needs"},
		{"first review without the standards axis", twoAxisVerdict("approved", specAxisApproved, "blocking: []\n"), "standards and spec axes"},
		{"first review without the spec axis", twoAxisVerdict("approved", "axes:\n  standards: approved\n", "blocking: []\n"), "standards and spec axes"},
		{"first blocked review without the standards axis", twoAxisVerdict("blocked", "axes:\n  spec: blocked\n", oneBlockingFinding), "standards and spec axes"},
		{"resolved without a result", twoAxisVerdict("approved", bothAxesApproved, "blocking: []\nresolved:\n  - finding: 'AC-001 is lost'\n"), "resolved entry"},
		{"approved with a blocked axis", twoAxisVerdict("approved", specAxisBlocked, "blocking: []\n"), "standards and spec axes"},
		{"unknown result", twoAxisVerdict("pending", bothAxesApproved, "blocking: []\n"), "approved or blocked"},
		{"deferred without axis", twoAxisVerdict("approved", bothAxesApproved, "blocking: []\ndeferred:\n  - finding: 'possible Middle Man'\n"), "deferred finding"},
		{"deferred placeholder", twoAxisVerdict("approved", bothAxesApproved, "blocking: []\ndeferred:\n  - axis: spec\n    finding: TBD\n"), "deferred finding"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			qualityCLIFile(t, root, qualityReportPath, tc.verdict)
			rejectDeliveryCommand(t, tc.reason, "review")
		})
	}
}
