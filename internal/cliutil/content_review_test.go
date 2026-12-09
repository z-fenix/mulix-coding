package cliutil

import (
	"os"
	"path/filepath"
	"testing"
)

// recordFixtureReview binds the report's verdict to the current content; one
// command does it (ADR 0010).
func recordFixtureReview(t *testing.T, options ...string) {
	t.Helper()
	qualityCommand(t, append([]string{"review"}, options...)...)
}

func TestReviewApprovalSeparatesContentFromGitRevision(t *testing.T) {
	root := chdirTemp(t)
	prepareQualityVerification(t, root)
	initDeliveryGit(t, root)
	qualityCLIFile(t, root, "removed.txt", "this file will be removed\n")
	deliveryGit(t, root, "add", "--", "removed.txt")
	deliveryGit(t, root, "commit", "-qm", "tracked file to remove")
	if err := os.Remove(filepath.Join(root, "removed.txt")); err != nil {
		t.Fatal(err)
	}
	qualityCLIFile(t, root, "new.txt", "new deliverable not staged\n")
	qualityCommand(t, "verify")
	rejectDeliveryCommand(t, "review-approval-current", "guard", "verify-pass")
	recordFixtureReview(t)
	qualityCommand(t, "guard", "verify-pass")
	deliveryGit(t, root, "add", "-A", "--", "removed.txt", "new.txt")
	deliveryGit(t, root, "commit", "-qm", "same reviewed working tree")
	rejectDeliveryCommand(t, "verification is stale", "guard", "verify-pass")
	qualityCommand(t, "verify")
	qualityCommand(t, "state", "transition", "verify-pass")
}

func TestReviewApprovalBindsUntrackedDeliveryContents(t *testing.T) {
	root := chdirTemp(t)
	prepareQualityVerification(t, root)
	initDeliveryGit(t, root)
	qualityCLIFile(t, root, "new delivery.txt", "reviewed addition, not staged\n")
	recordFixtureReview(t)
	qualityCommand(t, "verify")
	qualityCommand(t, "guard", "verify-pass")

	qualityCLIFile(t, root, "new delivery.txt", "unreviewed revision of the same untracked file\n")
	qualityCommand(t, "verify")
	rejectDeliveryCommand(t, "review-approval-current", "state", "transition", "verify-pass")
	recordFixtureReview(t)
	qualityCommand(t, "state", "transition", "verify-pass")
}

func TestReviewApprovalCannotBeReplacedByRerunningTests(t *testing.T) {
	root := chdirTemp(t)
	prepareQualityVerification(t, root)
	recordFixtureReview(t)
	qualityCommand(t, "verify")
	qualityCommand(t, "guard", "verify-pass")
	qualityCLIFile(t, root, "value.go", "package fixture\nfunc Value() int {return 2}\n// genuine review-subject change\n")
	qualityCommand(t, "verify")
	rejectDeliveryCommand(t, "review-approval-current", "state", "transition", "verify-pass")
	for _, retired := range []string{"--dry-run", "--expect"} {
		rejectDeliveryCommand(t, "unknown flag", "review", retired, "TOKEN")
	}
	recordFixtureReview(t)
	qualityCommand(t, "state", "transition", "verify-pass")
}
