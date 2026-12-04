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
	blockedReportPath  = "docs/changes/quality/report.md"
	bothAxesApproved   = "axes:\n  standards: approved\n  spec: approved\n"
	specAxisBlocked    = "axes:\n  standards: approved\n  spec: blocked\n"
	oneBlockingFinding = "blocking:\n  - 'AC-001: Value ignores the requested input (spec FR-001)'\n"
)

func twoAxisVerdict(result, axes, findings string) string {
	return "```mulix-review\nreviewer: independent test reviewer\nresult: " + result + "\n" + axes + findings + "```\n"
}

func appendQualityCLIFile(t *testing.T, root, rel, text string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	qualityCLIFile(t, root, rel, string(data)+text)
}

// prepareV2Verification leaves a v2 change in verify with current task
// receipts and no review record yet.
func prepareV2Verification(t *testing.T, root string) {
	t.Helper()
	initMulixRoot(t, root)
	setupQualityCLI(t, root, "quality")
	realTaskEvidence(t, root)
	s, err := state.Load(root, "quality")
	if err != nil {
		t.Fatal(err)
	}
	s.Workflow = flow.WorkflowV2
	saveStateForTest(t, root, s)
	qualityCommand(t, "state", "transition", "build-complete")
	initDeliveryGit(t, root)
}

// ADR 0006: v2 runs the full suite before the two-axis review, and recording
// the review afterwards leaves the final receipt current.
func TestV2VerifyRunsBeforeReviewAndReviewKeepsReceipt(t *testing.T) {
	root := chdirTemp(t)
	prepareV2Verification(t, root)

	qualityCommand(t, "verify")
	appendQualityCLIFile(t, root, blockedReportPath, "\n"+twoAxisVerdict("approved", bothAxesApproved,
		"blocking: []\ndeferred:\n  - axis: standards\n    finding: 'possible Feature Envy in value.go'\n  - axis: spec\n    finding: 'TC-001 asserts only one literal'\n    waiver: 'the human accepted one literal for this change'\n"))
	recordFixtureReview(t)
	qualityCommand(t, "guard", "verify-pass")

	appendQualityCLIFile(t, root, blockedReportPath, "\nProse edited after verification.\n")
	rejectDeliveryCommand(t, "verification report changed after execution", "guard", "verify-pass")
}

// A blocked two-axis review of the current content is a failed verification:
// it is recorded like an approval and lets verify-fail return to build.
func TestV2BlockedReviewReturnsToBuild(t *testing.T) {
	root := chdirTemp(t)
	prepareV2Verification(t, root)
	qualityCommand(t, "verify")
	rejectDeliveryCommand(t, "verification-failed", "state", "transition", "verify-fail")

	appendQualityCLIFile(t, root, blockedReportPath, "\n"+twoAxisVerdict("blocked", specAxisBlocked, oneBlockingFinding))
	// Writing the verdict is not recording it.
	rejectDeliveryCommand(t, "verification-failed", "state", "transition", "verify-fail")
	out := qualityCommand(t, "review", "--expect", reviewFixtureToken(t))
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
	if s.ReviewBlocked == nil || len(s.ReviewBlocked.Blocking) != 1 || s.ReviewBlocked.Reviewer != "independent test reviewer" {
		t.Fatalf("blocked review was not kept for the fix: %+v", s.ReviewBlocked)
	}
	if out := qualityCommand(t, "state", "show"); !strings.Contains(out, `review_blocked: 1 blocking findings by "independent test reviewer"`) {
		t.Fatalf("state show does not report the blocked review:\n%s", out)
	}
}

// An approved review, or a green suite alone, never justifies verify-fail; a
// later approval replaces an earlier blocked verdict.
func TestV2ApprovedReviewReplacesBlockedVerdict(t *testing.T) {
	root := chdirTemp(t)
	prepareV2Verification(t, root)
	qualityCommand(t, "verify")
	appendQualityCLIFile(t, root, blockedReportPath, "\n"+twoAxisVerdict("blocked", specAxisBlocked, oneBlockingFinding))
	recordFixtureReview(t)

	report, err := os.ReadFile(filepath.Join(root, blockedReportPath))
	if err != nil {
		t.Fatal(err)
	}
	approved := strings.Replace(string(report), twoAxisVerdict("blocked", specAxisBlocked, oneBlockingFinding), twoAxisVerdict("approved", bothAxesApproved, "blocking: []\n"), 1)
	qualityCLIFile(t, root, blockedReportPath, approved)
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
		{"approved with a blocked axis", twoAxisVerdict("approved", specAxisBlocked, "blocking: []\n"), "standards and spec axes"},
		{"unknown result", twoAxisVerdict("pending", bothAxesApproved, "blocking: []\n"), "approved or blocked"},
		{"deferred without axis", twoAxisVerdict("approved", bothAxesApproved, "blocking: []\ndeferred:\n  - finding: 'possible Middle Man'\n"), "deferred finding"},
		{"deferred placeholder", twoAxisVerdict("approved", bothAxesApproved, "blocking: []\ndeferred:\n  - axis: spec\n    finding: TBD\n"), "deferred finding"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			qualityCLIFile(t, root, blockedReportPath, tc.verdict)
			rejectDeliveryCommand(t, tc.reason, "review", "--expect", reviewFixtureToken(t))
		})
	}
}

// v1 keeps its review-first rule and record format.
func TestV1ReviewRecordIsUnchanged(t *testing.T) {
	root := chdirTemp(t)
	initMulixRoot(t, root)
	setupQualityCLI(t, root, "quality")
	realTaskEvidence(t, root)
	qualityCommand(t, "state", "transition", "build-complete")
	initDeliveryGit(t, root)
	qualityCLIFile(t, root, blockedReportPath, "# Notes without a review record\n")
	rejectDeliveryCommand(t, "mulix-review", "verify")

	for _, verdict := range []string{
		twoAxisVerdict("blocked", specAxisBlocked, oneBlockingFinding),
		"```mulix-review\nreviewer: independent test reviewer\nresult: approved\nblocking: []\ndeferred:\n  - axis: spec\n    finding: 'possible Middle Man'\n```\n",
	} {
		qualityCLIFile(t, root, blockedReportPath, verdict)
		if _, err := runPresetCLI(t, "review", "--expect", reviewFixtureToken(t)); err == nil {
			t.Fatalf("v1 accepted a v2-only review record:\n%s", verdict)
		}
	}
}
