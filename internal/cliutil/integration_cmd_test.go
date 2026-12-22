package cliutil

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/state"
)

// deliveryGit runs Git in a fixture repository. Automatic maintenance is off
// here and in the other fixture helpers: a commit would leave it repacking in
// the background while the test uses, then removes, the repository.
func deliveryGit(t *testing.T, root string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", root, "-c", "user.name=Mulix Fixture", "-c", "user.email=fixture@example.invalid", "-c", "maintenance.auto=false", "-c", "core.hooksPath=" + os.DevNull}, args...)...)
	cmd.Env = append(cmd.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1", "GIT_ALLOW_PROTOCOL=")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// asSubmodule lays root's repository out as a submodule's: under the
// superproject's .git/modules, which names the checkout.
func asSubmodule(t *testing.T, root string) {
	t.Helper()
	repository := filepath.Join(t.TempDir(), "modules", "app")
	if err := os.MkdirAll(filepath.Dir(repository), 0o755); err != nil {
		t.Fatal(err)
	}
	deliveryGit(t, root, "init", "-q", "--separate-git-dir", repository)
	deliveryGit(t, root, "config", "core.worktree", filepath.ToSlash(root))
}

func initDeliveryGit(t *testing.T, root string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("Git is required for delivery evidence fixtures")
	}
	deliveryGit(t, root, "init", "-q", "-b", "main")
	deliveryGit(t, root, "config", "core.autocrlf", "false")
	deliveryGit(t, root, "add", "--", ".mulix/quality.yaml", "go.mod", "value.go", "value_test.go")
	deliveryGit(t, root, "commit", "-q", "--allow-empty", "-m", "baseline")
	deliveryGit(t, root, "switch", "-qc", "feature")
}

func recordDeliveryTarget(t *testing.T, kind, base string, options ...string) {
	t.Helper()
	qualityCommand(t, append([]string{"integration", "target", kind, base}, options...)...)
}

func rejectDeliveryCommand(t *testing.T, reason string, args ...string) {
	t.Helper()
	out, err := runPresetCLI(t, args...)
	if err == nil || !strings.Contains(err.Error()+"\n"+out, reason) {
		t.Fatalf("%v did not reject %q: %v\n%s", args, reason, err, out)
	}
}

func deliveryInArchive(t *testing.T) string {
	t.Helper()
	root := chdirTemp(t)
	initMulixRoot(t, root)
	s := setupQualityCLI(t, root, "quality")
	initDeliveryGit(t, root)
	buildValue(t, root)
	qualityCommand(t, "state", "transition", "build-complete")
	qualityCLIFile(t, root, s.ReportPath, approvedReport)
	qualityCommand(t, "verify")
	recordFixtureReview(t)
	qualityCommand(t, "state", "transition", "verify-pass")
	return root
}

func commitAndPrepareDelivery(t *testing.T, root string) {
	t.Helper()
	commitFixture(t, root, "finishing")
	qualityCommand(t, "verify")
	commitRecord(t, root)
	qualityCommand(t, "integration", "prepare")
}

// commitRecord commits the change's record, which verify last wrote to.
func commitRecord(t *testing.T, root string) {
	t.Helper()
	record := ".mulix/.runtime/quality/"
	deliveryGit(t, root, "add", "--force", "--", record+"spec.md", record+"issues", record+"report.md")
	deliveryGit(t, root, "commit", "-qm", "the change's record")
}

func TestIntegrationRejectsIgnoredGoInputsNeededByVerifiedCandidate(t *testing.T) {
	root := deliveryInArchive(t)
	recordDeliveryTarget(t, "local", "main")
	qualityCLIFile(t, root, ".gitignore", "/generated.go\n")
	qualityCLIFile(t, root, "generated.go", "package fixture\nconst generatedValue = 2\n")
	qualityCLIFile(t, root, "value.go", "package fixture\nfunc Value() int { return generatedValue }\n")
	deliveryGit(t, root, "add", "--", ".gitignore", "value.go")
	deliveryGit(t, root, "commit", "-qm", "candidate without its generated input")
	qualityCommand(t, "verify")
	recordFixtureReview(t)
	commitRecord(t, root)
	rejectDeliveryCommand(t, "generated.go", "integration", "prepare")
	if err := os.Remove("generated.go"); err != nil {
		t.Fatal(err)
	}
	rejectDeliveryCommand(t, "verification is stale", "integration", "prepare")
	qualityCLIFile(t, root, "generated.go", "package fixture\nconst generatedValue = 2\n")
	deliveryGit(t, root, "add", "-f", "--", "generated.go")
	deliveryGit(t, root, "commit", "-qm", "record the generated input used by the suite")
	qualityCommand(t, "verify")
	commitRecord(t, root)
	qualityCommand(t, "integration", "prepare")
}

func TestIntegrationRequiresAnExactTargetBranch(t *testing.T) {
	root := deliveryInArchive(t)
	deliveryGit(t, root, "tag", "refs/heads/absent", "HEAD")
	rejectDeliveryCommand(t, "target branch", "integration", "target", "local", "absent")

	recordDeliveryTarget(t, "local", "main")
	commitAndPrepareDelivery(t, root)
	candidate := deliveryGit(t, root, "rev-parse", "HEAD")
	deliveryGit(t, root, "update-ref", "-d", "refs/heads/main")
	deliveryGit(t, root, "tag", "refs/heads/main", candidate)
	qualityCommand(t, "state", "set", "archive_confirmation", "confirmed")
	rejectDeliveryCommand(t, "pinned target ref", "state", "transition", "archived")
	deliveryGit(t, root, "symbolic-ref", "refs/heads/main", "refs/heads/feature")
	rejectDeliveryCommand(t, "pinned target ref", "state", "transition", "archived")
}

func TestIntegrationPreparationAndFastForwardArchive(t *testing.T) {
	root := deliveryInArchive(t)
	recordDeliveryTarget(t, "local", "main")
	qualityCLIFile(t, root, "value.go", "package fixture\nfunc Value() int {return 2} // finishing\n")
	qualityCommand(t, "verify")
	recordFixtureReview(t)
	rejectDeliveryCommand(t, "committed", "integration", "prepare")
	commitFixture(t, root, "finishing")
	rejectDeliveryCommand(t, "verification", "integration", "prepare")
	qualityCommand(t, "verify")
	commitRecord(t, root)
	qualityCommand(t, "integration", "prepare")
	qualityCommand(t, "state", "set", "archive_confirmation", "confirmed")
	deliveryGit(t, root, "branch", "wrong-target")
	baseline := deliveryGit(t, root, "rev-parse", "main")
	candidate := deliveryGit(t, root, "rev-parse", "HEAD")
	before := trackerRead(t, state.PathFor(root, "quality"))
	rejectDeliveryCommand(t, "target", "guard", "archived")
	rejectDeliveryCommand(t, "target", "state", "transition", "archived")
	rejectDeliveryCommand(t, "--force", "state", "transition", "archived", "--force", "--reason", "fixture")
	if after := trackerRead(t, state.PathFor(root, "quality")); after != before {
		t.Fatal("pending archive wrote state")
	}
	deliveryGit(t, root, "merge-base", "--is-ancestor", baseline, candidate)
	deliveryGit(t, root, "update-ref", "refs/heads/main", candidate, baseline)
	qualityCommand(t, "guard", "archived")
	deliveryGit(t, root, "update-ref", "refs/heads/main", baseline, candidate)
	rejectDeliveryCommand(t, "target", "state", "transition", "archived")
	deliveryGit(t, root, "update-ref", "refs/heads/main", candidate, baseline)
	qualityCommand(t, "state", "transition", "archived")
	s, err := state.Load(root, "quality")
	if err != nil || !s.Archived || !strings.Contains(trackerRead(t, state.PathFor(root, "quality")), candidate) {
		t.Fatalf("expected saved proof for the fast-forward: archived=%v err=%v", s.Archived, err)
	}
}

func TestIntegrationNonFastForwardRequiresVerifyingMergeResult(t *testing.T) {
	root := deliveryInArchive(t)
	recordDeliveryTarget(t, "local", "main")
	commitAndPrepareDelivery(t, root)
	qualityCommand(t, "state", "set", "archive_confirmation", "confirmed")
	deliveryGit(t, root, "switch", "-q", "main")
	qualityCLIFile(t, root, "main-only.txt", "an independent target change\n")
	deliveryGit(t, root, "add", "--", "main-only.txt")
	deliveryGit(t, root, "commit", "-qm", "target advanced")
	deliveryGit(t, root, "merge", "--no-ff", "-m", "merge tested change", "feature")
	rejectDeliveryCommand(t, "verification", "state", "transition", "archived")
	deliveryGit(t, root, "switch", "-q", "feature")
	qualityCommand(t, "verify")
	recordFixtureReview(t)
	rejectDeliveryCommand(t, "merge result", "state", "transition", "archived")
	deliveryGit(t, root, "switch", "-q", "main")
	qualityCommand(t, "verify")
	rejectDeliveryCommand(t, "review-approval-current", "guard", "archived")
	recordFixtureReview(t)
	qualityCommand(t, "state", "transition", "archived")
}

func prepareLocalArchiveFixture(t *testing.T, root string, options ...string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("Git is required for integration fixtures")
	}
	deliveryGit(t, root, "init", "-q", "-b", "main")
	deliveryGit(t, root, "config", "core.autocrlf", "false")
	baseline := deliveryGit(t, root, "rev-parse", "--is-inside-work-tree")
	if baseline != "true" {
		t.Fatal("fixture is not a Git worktree")
	}
	deliveryGit(t, root, "commit", "-q", "--allow-empty", "-m", "fixture base")
	before := deliveryGit(t, root, "rev-parse", "HEAD")
	deliveryGit(t, root, "switch", "-qc", "feature")
	deliveryGit(t, root, "add", "-A")
	deliveryGit(t, root, "commit", "-qm", "fixture delivery")
	qualityCommand(t, append([]string{"verify"}, options...)...)
	// Archive commits the change's record after the final verification.
	deliveryGit(t, root, "add", "-A", "--", ".mulix/.runtime")
	deliveryGit(t, root, "commit", "-q", "--allow-empty", "-m", "fixture record")
	candidate := deliveryGit(t, root, "rev-parse", "HEAD")
	recordDeliveryTarget(t, "local", "main", options...)
	qualityCommand(t, append([]string{"integration", "prepare"}, options...)...)
	deliveryGit(t, root, "merge-base", "--is-ancestor", before, candidate)
	deliveryGit(t, root, "update-ref", "refs/heads/main", candidate, before)
	qualityCommand(t, append([]string{"state", "set", "archive_confirmation", "confirmed"}, options...)...)
}

func readyArchiveFixture(t *testing.T, root, change string, options ...string) {
	t.Helper()
	s := setupQualityCLI(t, root, change)
	buildValue(t, root, options...)
	qualityCommand(t, append([]string{"state", "transition", "build-complete"}, options...)...)
	qualityCLIFile(t, root, s.ReportPath, approvedReport)
	qualityCommand(t, append([]string{"verify"}, options...)...)
	recordFixtureReview(t, options...)
	qualityCommand(t, append([]string{"state", "transition", "verify-pass"}, options...)...)
	prepareLocalArchiveFixture(t, root, options...)
}

// The delivery confirmation covers where the change goes, so a target is
// recorded directly, and another one replaces it with its preparation.
func TestIntegrationTargetIsRecordedWithoutAnotherQuestion(t *testing.T) {
	root := deliveryInArchive(t)
	deliveryGit(t, root, "branch", "third", "main")
	recordDeliveryTarget(t, "local", "main")
	before := trackerRead(t, state.PathFor(root, "quality"))
	if out := qualityCommand(t, "integration", "target", "local", "main"); !strings.Contains(out, "unchanged") {
		t.Fatalf("the same target should change nothing:\n%s", out)
	}
	if b := trackerRead(t, state.PathFor(root, "quality")); b != before {
		t.Fatal("recording the same target rewrote state")
	}
	commitAndPrepareDelivery(t, root)
	recordDeliveryTarget(t, "local", "third")
	s, err := state.Load(root, "quality")
	if err != nil || s.Phase != flow.PhaseArchive || s.Integration.Candidate != nil || !strings.Contains(qualityCommand(t, "state", "show"), "refs/heads/third") {
		t.Fatalf("another target should replace the first and its preparation: phase=%s err=%v", s.Phase, err)
	}
}
