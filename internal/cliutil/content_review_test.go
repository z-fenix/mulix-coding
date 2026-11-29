package cliutil

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/state"
)

func reviewFixtureToken(t *testing.T, options ...string) string {
	t.Helper()
	out := qualityCommand(t, append([]string{"review", "--dry-run"}, options...)...)
	for line := range strings.SplitSeq(out, "\n") {
		if token, ok := strings.CutPrefix(line, "token: "); ok && token != "" {
			return token
		}
	}
	t.Fatalf("review did not show a token: %s", out)
	return ""
}

func recordFixtureReview(t *testing.T, options ...string) {
	t.Helper()
	token := reviewFixtureToken(t, options...)
	qualityCommand(t, append([]string{"review", "--expect", token}, options...)...)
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
	path := state.PathFor(root, "quality")
	before := trackerRead(t, path)
	token := reviewFixtureToken(t)
	if trackerRead(t, path) != before {
		t.Fatal("review preview wrote state")
	}
	qualityCommand(t, "review", "--expect", token)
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
	oldToken := reviewFixtureToken(t)
	qualityCommand(t, "review", "--expect", oldToken)
	qualityCommand(t, "verify")
	qualityCommand(t, "guard", "verify-pass")
	qualityCLIFile(t, root, "value.go", "package fixture\nfunc Value() int {return 2}\n// genuine review-subject change\n")
	qualityCommand(t, "verify")
	rejectDeliveryCommand(t, "review-approval-current", "state", "transition", "verify-pass")
	rejectDeliveryCommand(t, "token", "review", "--expect", oldToken)
	recordFixtureReview(t)
	qualityCommand(t, "state", "transition", "verify-pass")
}
