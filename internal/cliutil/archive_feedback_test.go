package cliutil

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/quality"
	"github.com/z-fenix/mulix-coding/internal/state"
	"gopkg.in/yaml.v3"
)

func TestArchiveFeedbackInvalidatesAnInFlightFinalRun(t *testing.T) {
	root, sync := chdirTemp(t), t.TempDir()
	initMulixRoot(t, root)
	setupQualityCLI(t, root, "quality")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	p, err := quality.LoadPolicy(root)
	if err != nil {
		t.Fatal(err)
	}
	p.Suites = append(p.Suites, quality.Suite{ID: "pause", Command: []string{exe, "-test.run=^TestQualityStageChild$"}, CWD: ".", Format: "json", TimeoutSeconds: 10})
	data, err := yaml.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	qualityCLIFile(t, root, quality.PolicyPath, string(data))
	initDeliveryGit(t, root)
	t.Setenv("MULIX_QUALITY_SYNC", sync)
	qualityCLIFile(t, sync, "release", "")
	realTaskEvidence(t, root)
	qualityCommand(t, "state", "transition", "build-complete")
	qualityCLIFile(t, root, "docs/changes/quality/report.md", "```mulix-review\nreviewer: fixture reviewer\nresult: approved\naxes:\n  standards: approved\n  spec: approved\nblocking: []\n```\n")
	qualityCommand(t, "verify")
	recordFixtureReview(t)
	qualityCommand(t, "state", "transition", "verify-pass")
	recordDeliveryTarget(t, "local", "main")
	for _, name := range []string{"ready", "release"} {
		if err := os.Remove(filepath.Join(sync, name)); err != nil {
			t.Fatal(err)
		}
	}
	defer qualityCLIFile(t, sync, "release", "")
	done := make(chan error, 1)
	go func() { _, err := sessionCLIProcess(root, "verify").CombinedOutput(); done <- err }()
	waitQualityReady(t, sync)
	qualityCommand(t, "state", "transition", "archive-feedback", "--reason", "implementation feedback arrived during revalidation")
	qualityCommand(t, "state", "transition", "build-complete")
	qualityCommand(t, "state", "transition", "verify-pass", "--force", "--reason", "simulate a recovery to the same phase")
	qualityCLIFile(t, sync, "release", "")
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("pre-feedback final run became a successful post-feedback receipt")
		}
	case <-time.After(12 * time.Second):
		t.Fatal("final run did not exit after releasing the fixture")
	}
	s, err := state.Load(root, "quality")
	if err != nil {
		t.Fatal(err)
	}
	if r, _ := quality.Latest(s.QualityRuns, 0, "verify"); r.Success || s.VerifyResult != flow.VerifyPending {
		t.Fatal("returning to the original phase revived the invalidated run")
	}
}

func TestArchiveFeedbackRejectsAlreadyIntegratedCandidate(t *testing.T) {
	root := deliveryInArchive(t)
	recordDeliveryTarget(t, "local", "main")
	commitAndPrepareDelivery(t, root)
	candidate := deliveryGit(t, root, "rev-parse", "HEAD")
	baseline := deliveryGit(t, root, "rev-parse", "main")
	deliveryGit(t, root, "merge-base", "--is-ancestor", baseline, candidate)
	deliveryGit(t, root, "update-ref", "refs/heads/main", candidate, baseline)
	original := trackerRead(t, state.PathFor(root, "quality"))
	rejectDeliveryCommand(t, "already integrated", "guard", "archive-feedback")
	rejectDeliveryCommand(t, "already integrated", "state", "transition", "archive-feedback", "--reason", "new implementation feedback")
	if trackerRead(t, state.PathFor(root, "quality")) != original {
		t.Fatal("feedback on integrated work rewrote the active delivery")
	}
}

func TestArchiveFeedbackReopensImplementationWithoutTestFailure(t *testing.T) {
	root := deliveryInArchive(t)
	rejectDeliveryCommand(t, "target", "state", "transition", "archive-feedback", "--reason", "review requested a smaller implementation")
	recordDeliveryTarget(t, "local", "main")
	commitAndPrepareDelivery(t, root)
	qualityCommand(t, "state", "set", "archive_confirmation", "confirmed")
	before, err := state.Load(root, "quality")
	if err != nil {
		t.Fatal(err)
	}
	original := trackerRead(t, state.PathFor(root, "quality"))
	rejectDeliveryCommand(t, "reason", "state", "transition", "archive-feedback")
	rejectDeliveryCommand(t, "--force", "state", "transition", "archive-feedback", "--force", "--reason", "fixture")
	if trackerRead(t, state.PathFor(root, "quality")) != original {
		t.Fatal("invalid feedback rewrote state")
	}
	qualityCommand(t, "guard", "archive-feedback")
	qualityCommand(t, "state", "transition", "archive-feedback", "--reason", "review requested a smaller implementation")
	after, err := state.Load(root, "quality")
	if err != nil {
		t.Fatal(err)
	}
	if after.Change != before.Change || after.Phase != flow.PhaseBuild || after.Archived || after.VerifyResult != flow.VerifyPending || after.VerifyFailures != before.VerifyFailures || after.ArchiveConfirmation != flow.ArchivePending {
		t.Fatalf("feedback changed identity or reported a false test failure: phase=%s result=%s failures=%d", after.Phase, after.VerifyResult, after.VerifyFailures)
	}
	if after.Integration == nil || !after.Integration.Target.Equal(before.Integration.Target) || after.Integration.Candidate != nil || after.Integration.Request != nil {
		t.Fatal("feedback lost its target or retained stale integration preparation")
	}
	oldVerify, _ := quality.Latest(before.QualityRuns, 0, "verify")
	newVerify, _ := quality.Latest(after.QualityRuns, 0, "verify")
	oldGreen, _ := quality.Latest(before.QualityRuns, 1, "green")
	newGreen, _ := quality.Latest(after.QualityRuns, 1, "green")
	if oldVerify.ID != newVerify.ID || newVerify.Success || newGreen.ID != oldGreen.ID || !newGreen.Success {
		t.Fatal("feedback did not retire verification while retaining task provenance")
	}
	if !strings.Contains(trackerRead(t, state.PathFor(root, "quality")), "review requested a smaller implementation") {
		t.Fatal("feedback did not retain the reason")
	}
	rejectDeliveryCommand(t, "not legal", "state", "transition", "archive-feedback", "--reason", "again")
}
