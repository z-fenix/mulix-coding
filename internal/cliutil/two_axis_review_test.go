package cliutil

import (
	"testing"

	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/state"
)

// A v2 change is reviewed once, in verify, on two axes. Build completes
// without a whole-change review; verify-pass needs both axes approved and
// the approval stays bound to the reviewed content.
func TestV2VerifyRequiresBothReviewAxes(t *testing.T) {
	root := chdirTemp(t)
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

	review := func(axes string) {
		t.Helper()
		qualityCLIFile(t, root, "docs/changes/quality/report.md",
			"```mulix-review\nreviewer: independent test reviewer\nresult: approved\n"+axes+"blocking: []\n```\n")
	}
	const approved = "axes:\n  standards: approved\n  spec: approved\n"
	const specRejected = "axes:\n  standards: approved\n  spec: changes-requested\n"
	// The preview comes before the verdict; recording it checks both axes.
	for _, axes := range []string{"", specRejected, "axes:\n  standards: approved\n"} {
		review(axes)
		rejectDeliveryCommand(t, "standards and spec axes", "review", "--expect", reviewFixtureToken(t))
	}

	review(approved)
	recordFixtureReview(t)
	qualityCommand(t, "verify")
	qualityCommand(t, "guard", "verify-pass")

	review(specRejected)
	rejectDeliveryCommand(t, "standards and spec axes", "guard", "verify-pass")
	review(approved)
	qualityCommand(t, "verify")
	qualityCommand(t, "guard", "verify-pass")

	qualityCLIFile(t, root, "new delivery.txt", "unreviewed addition\n")
	qualityCommand(t, "verify")
	rejectDeliveryCommand(t, "review-approval-current", "guard", "verify-pass")
	recordFixtureReview(t)
	qualityCommand(t, "state", "transition", "verify-pass")
}
