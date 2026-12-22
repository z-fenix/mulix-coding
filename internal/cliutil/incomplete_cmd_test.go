package cliutil

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/quality"
	"github.com/z-fenix/mulix-coding/internal/state"
	"gopkg.in/yaml.v3"
)

// slowSuite adds to a verifiable change a suite that hangs until the returned
// function is called, and takes a final run, which that suite times out.
func slowSuite(t *testing.T, root string) (finish func()) {
	t.Helper()
	sync := t.TempDir()
	t.Setenv("MULIX_QUALITY_SYNC", sync)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := yaml.Marshal([]quality.Suite{{ID: "slow", Command: []string{exe, "-test.run=^TestQualityStageChild$"}, CWD: ".", Format: "json", TimeoutSeconds: 3}})
	if err != nil {
		t.Fatal(err)
	}
	qualityCLIFile(t, root, quality.PolicyDir+"/slow.yaml", "suites:\n"+string(data))
	recordFixtureReview(t)
	out, err := runPresetCLI(t, "verify")
	if err == nil || !strings.Contains(err.Error(), "slow timed out after 3s") || !strings.Contains(out, "Suite slow: did not finish: timed out after 3s") || !strings.Contains(out, "run mulix verify again") {
		t.Fatalf("verify = %v\n%s", err, out)
	}
	return func() { qualityCLIFile(t, sync, "release", "") }
}

// A final run that only did not finish leaves the review approved, and the next
// one runs what did not pass (AC-020).
func TestVerifyAgainAfterAnUnfinishedRun(t *testing.T) {
	root := chdirTemp(t)
	prepareQualityVerification(t, root)
	finish := slowSuite(t, root)
	before, err := state.Load(root, "quality")
	if err != nil {
		t.Fatal(err)
	}
	if before.VerifyResult != flow.VerifyIncomplete || before.ReviewApproval == nil {
		t.Fatalf("verify_result = %s, approval %v", before.VerifyResult, before.ReviewApproval)
	}
	if _, err := runPresetCLI(t, "state", "transition", "verify-pass"); err == nil {
		t.Fatal("a run that did not finish passed the guard")
	}
	if out := qualityCommand(t, "handoff"); !strings.Contains(out, "did not finish, and no test failed") {
		t.Fatalf("handoff does not say how to go on:\n%s", out)
	}
	finish()
	qualityCommand(t, "verify")
	after, err := state.Load(root, "quality")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range after.FinalRun.Suites {
		if reused := s.ReusedFrom == before.FinalRun.ID; reused != (s.ID == "unit") {
			t.Fatalf("suite %s reused from %q", s.ID, s.ReusedFrom)
		}
	}
	qualityCommand(t, "state", "transition", "verify-pass")
	if report := trackerRead(t, filepath.Join(root, qualityReportPath)); !strings.Contains(report, ": incomplete; 2 suite(s); did not finish: slow\n") {
		t.Fatalf("report:\n%s", report)
	}
}

// Only stated evidence that the change is to blame sends it back to build, and
// only for the run it was stated about (AC-020).
func TestVerifyFailAfterAnUnfinishedRunNeedsEvidence(t *testing.T) {
	root := chdirTemp(t)
	prepareQualityVerification(t, root)
	slowSuite(t, root)
	for _, args := range [][]string{nil, {"--reason", " "}} {
		if out, err := runPresetCLI(t, append([]string{"state", "transition", "verify-fail"}, args...)...); err == nil || !strings.Contains(out, "verify-fail --reason") {
			t.Fatalf("verify-fail %v without evidence: %v\n%s", args, err, out)
		}
	}
	s, err := state.Load(root, "quality")
	if err != nil {
		t.Fatal(err)
	}
	if s.Phase != flow.PhaseVerify || len(s.IncompleteFailures) != 0 {
		t.Fatalf("refused attempts left %s, %+v", s.Phase, s.IncompleteFailures)
	}
	qualityCommand(t, "state", "transition", "verify-fail", "--reason", "Value now sleeps an hour")
	show := qualityCommand(t, "state", "show")
	for _, want := range []string{"phase:         build", "(failures: 1)", "run " + s.FinalRun.ID + " did not finish because of the change: \"Value now sleeps an hour\""} {
		if !strings.Contains(show, want) {
			t.Fatalf("state show lacks %q:\n%s", want, show)
		}
	}
	if s, err = state.Load(root, "quality"); err != nil || len(s.GuardOverrides) != 0 {
		t.Fatalf("stated evidence counts as an override: %+v, %v", s.GuardOverrides, err)
	}
	qualityCommand(t, "state", "transition", "build-complete")
	if _, err := runPresetCLI(t, "verify"); err == nil {
		t.Fatal("the slow suite passed")
	}
	if _, err := runPresetCLI(t, "state", "transition", "verify-fail"); err == nil {
		t.Fatal("evidence about an earlier run covers a later one")
	}
}
