package cliutil

import (
	"bytes"
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/lockfile"
	"github.com/z-fenix/mulix-coding/internal/quality"
	"github.com/z-fenix/mulix-coding/internal/state"
)

const fixtureReview = "```mulix-review\nreviewer: review fixture reference\nresult: approved\naxes:\n  standards: approved\n  spec: approved\nblocking: []\n```\n"

// nativeVerifyFixture takes the native fixture change through build with
// policy as its quality policy, leaving it in verify with the acceptance
// mapping written and no review yet.
func nativeVerifyFixture(t *testing.T, policy string, prepare ...func(root string)) (string, flow.State) {
	t.Helper()
	root := chdirTemp(t)
	initMulixRoot(t, root)
	s := setupIssueQualityCLI(t, root, "issue", flow.PhaseBuild)
	qualityCLIFile(t, root, quality.PolicyPath, policy)
	for _, f := range prepare {
		f(root)
	}
	issueTaskEvidence(t, root)
	qualityCommand(t, issueRunArgs(2, "check", "TestExisting")...)
	check := mustTaskReceipt(t, 2)
	closures := fmt.Sprintf("\n- Task 1: complete\n- Task 2: complete (receipt %s)\n", check)
	qualityCLIFile(t, root, ".mulix/.runtime/issue/sdd/issues/progress.md", "# SDD progress — plan: "+s.TasksDir+closures)
	qualityCommand(t, "state", "transition", "build-complete")
	qualityCLIFile(t, root, s.ReportPath, issueAcceptanceMap)
	return root, s
}

// The named run goes before the review: it runs only the change's tests,
// leaves the verify result alone, and the review it informs stays bound
// through the final run that follows (ADR 0013).
func TestNamedRunPrecedesReviewAndFinalRun(t *testing.T) {
	root, s := nativeVerifyFixture(t, issueTaskPolicy)
	out := qualityCommand(t, "verify", "--named")
	if !strings.Contains(out, "- Named tests: 2 in 1 suite(s), run through MULIX_TESTS\n") || !strings.Contains(out, "not final verification: review now, then run mulix verify") {
		t.Fatalf("the named run did not report its scope:\n%s", out)
	}
	loaded, err := state.Load(root, s.Change)
	if err != nil {
		t.Fatal(err)
	}
	named, ok := quality.Latest(loaded.QualityRuns, 0, quality.NamedStage)
	if !ok || !named.Success || len(named.Suites) != 1 || named.Suites[0].ID != "unit" || loaded.VerifyResult == flow.VerifyPass {
		t.Fatalf("the named run should pass on the unit suite alone and leave verification pending: %+v / %s", named, loaded.VerifyResult)
	}
	if _, ok := quality.Latest(loaded.QualityRuns, 0, "verify"); ok {
		t.Fatal("the named run recorded a final run")
	}
	rejectDeliveryCommand(t, "verification-evidence-current", "state", "transition", "verify-pass")

	// Review, then the one final run; the review stays current through it.
	report := trackerRead(t, filepath.Join(root, s.ReportPath))
	qualityCLIFile(t, root, s.ReportPath, strings.Replace(report, quality.QualityRunsHeading, fixtureReview+"\n"+quality.QualityRunsHeading, 1))
	recordFixtureReview(t)
	qualityCommand(t, "verify")
	report = trackerRead(t, filepath.Join(root, s.ReportPath))
	if strings.Count(report, "### Quality run ") != 1 || !strings.Contains(report, " named: pass; 1 suite(s)\n") || strings.Count(report, "mulix-review") != 1 {
		t.Fatalf("the report should hold the final run in full and the named run on one line:\n%s", report)
	}
	qualityCommand(t, "state", "transition", "verify-pass")
}

// The mapping may name any test a suite runs. The named run executes it and
// marks it as unregistered; a name that did not run fails the named run with
// its criterion and suite (ADR 0015).
func TestNamedRunAcceptsMappedTestsNoTaskRegistered(t *testing.T) {
	root, s := nativeVerifyFixture(t, issueTaskPolicy)
	mapTo := func(test string) {
		t.Helper()
		qualityCLIFile(t, root, s.ReportPath, "## Acceptance mapping\n\n- AC-001: `final` `"+test+"`\n\n")
	}
	mapTo("fixture#TestFianl")
	rejectDeliveryCommand(t, "did not run: AC-001 `final` `fixture#TestFianl` (absent)", "verify", "--named")

	mapTo("fixture#TestFinal")
	if out := qualityCommand(t, "verify", "--named"); !strings.Contains(out, "- Named tests: 3 in 2 suite(s), run through MULIX_TESTS\n") {
		t.Fatalf("the named run did not add the mapped test:\n%s", out)
	}
	const marked = "- AC-001: pass (`final` `fixture#TestFinal`, not registered by a task)\n"
	report := trackerRead(t, filepath.Join(root, s.ReportPath))
	if !strings.Contains(report, marked) {
		t.Fatalf("the report does not mark the unregistered test:\n%s", report)
	}

	// The final run judges and marks it the same way, and its receipt passes.
	qualityCLIFile(t, root, s.ReportPath, report+"\n"+fixtureReview)
	recordFixtureReview(t)
	if out := qualityCommand(t, "verify"); !strings.Contains(out, marked) {
		t.Fatalf("the final run does not mark the unregistered test:\n%s", out)
	}
	qualityCommand(t, "state", "transition", "verify-pass")
}

func TestNamedRunNeedsVerifyPhaseAndANativeChange(t *testing.T) {
	root := chdirTemp(t)
	initMulixRoot(t, root)
	setupIssueQualityCLI(t, root, "issue", flow.PhaseBuild)
	rejectDeliveryCommand(t, "runs only in active verify phase", "verify", "--named")
	rejectDeliveryCommand(t, "--fresh applies to the final run", "verify", "--named", "--fresh")

	legacy := chdirTemp(t)
	initMulixRoot(t, legacy)
	setupQualityCLI(t, legacy, "quality")
	realTaskEvidence(t, legacy)
	qualityCommand(t, "state", "transition", "build-complete")
	rejectDeliveryCommand(t, "register their tests", "verify", "--named")
}

// A failing preflight is an environment failure: no suite runs and the
// change's state, including the earlier result, is untouched (ADR 0013).
func TestFailingPreflightLeavesStateUntouched(t *testing.T) {
	root, s := nativeVerifyFixture(t, issueTaskPolicy)
	qualityCommand(t, "verify")
	snapshot := func() string {
		t.Helper()
		loaded, err := state.Load(root, s.Change)
		if err != nil {
			t.Fatal(err)
		}
		final, _ := quality.Latest(loaded.QualityRuns, 0, "verify")
		return fmt.Sprintf("%s %d %s %v", loaded.VerifyResult, len(loaded.QualityRuns), final.ID, final.Success)
	}
	before := snapshot()
	failing := strings.Replace(issueTaskPolicy, "suites:\n", "preflight:\n  command: [go, help, no-such-topic-for-mulix]\n  timeout_seconds: 60\nsuites:\n", 1)
	qualityCLIFile(t, root, quality.PolicyPath, failing)
	rejectDeliveryCommand(t, "preflight failed", "verify")
	if after := snapshot(); after != before || !strings.HasPrefix(before, "pass ") {
		t.Fatalf("a failing preflight changed the change's state: %s -> %s", before, after)
	}
	rejectDeliveryCommand(t, "preflight failed", "verify", "--named")
	passing := strings.Replace(failing, "[go, help, no-such-topic-for-mulix]", "[go, env, GOOS]", 1)
	qualityCLIFile(t, root, quality.PolicyPath, passing)
	qualityCommand(t, "verify")
}

// A retry on unchanged inputs reruns only what failed; --fresh reruns all.
func TestFinalRetryReusesPassedSuites(t *testing.T) {
	t.Setenv("MULIX_FIXTURE_FINAL", "fail")
	// unit leaves TestFinal to the final suite.
	policy := strings.Replace(issueTaskPolicy, "command: [go, test, -json, -count=1, .]", "command: [go, test, -json, -count=1, -run, '^Test(Value|Existing)$', .]", 1)
	root, s := nativeVerifyFixture(t, policy, func(root string) {
		// TestFinal fails while the environment says so, on unchanged inputs.
		qualityCLIFile(t, root, "final_test.go", "package fixture\nimport (\"os\";\"testing\")\nfunc TestFinal(t *testing.T) { if os.Getenv(\"MULIX_FIXTURE_FINAL\") == \"fail\" { t.Fatal(\"environment not ready\") } }\n")
		qualityCLIFile(t, root, "value_test.go", strings.Replace(trackerRead(t, filepath.Join(root, "value_test.go")), "func TestFinal(t *testing.T) { if Value()+1!=3 { t.Fatal(\"Composed result must be three\") } }\n", "", 1))
	})
	rejectDeliveryCommand(t, "suite final failed", "verify")
	// The agent records why it failed; mulix keeps the line and checks nothing.
	const cause = "## Final run failures\n\n- `run-1`: environment: the final suite's service was down\n"
	qualityCLIFile(t, root, s.ReportPath, trackerRead(t, filepath.Join(root, s.ReportPath))+"\n"+cause)

	t.Setenv("MULIX_FIXTURE_FINAL", "pass")
	out := qualityCommand(t, "verify")
	if !strings.Contains(out, "note: reused 1 suite(s) from run ") || !strings.Contains(out, " on the same inputs (unit); mulix verify --fresh runs them again") || !strings.Contains(out, "  - Unstable: failed in run ") {
		t.Fatalf("the retry did not reuse unit and name final unstable:\n%s", out)
	}
	report := trackerRead(t, filepath.Join(root, s.ReportPath))
	if strings.Count(report, cause) != 1 {
		t.Fatalf("the retry lost the recorded cause of the failed run:\n%s", report)
	}
	if !strings.Contains(report, " verify: fail; 2 suite(s); failed: final\n") || !strings.Contains(report, "(reused from run ") {
		t.Fatalf("the report hides the retry:\n%s", report)
	}
	qualityCLIFile(t, root, s.ReportPath, report+"\n"+fixtureReview)
	recordFixtureReview(t)
	qualityCommand(t, "state", "transition", "verify-pass")

	if out := qualityCommand(t, "verify", "--fresh"); strings.Contains(out, "reused") {
		t.Fatalf("--fresh reused a suite:\n%s", out)
	}
}

// A second final run on the machine waits for the first and names it; it
// reads and records nothing while it waits (ADR 0013).
func TestFinalRunWaitsForTheMachineLock(t *testing.T) {
	root, s := nativeVerifyFixture(t, issueTaskPolicy)
	held, err := lockfile.AcquireMachine(context.Background(), lockfile.VerifyKey, "mulix verify of change \"other\" in /work/other (pid 1)", nil)
	if err != nil {
		t.Skipf("no machine lock here: %v", err)
	}
	defer held.Release()
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	var errOut bytes.Buffer
	cmd := NewRootCmd()
	cmd.SetArgs([]string{"verify"})
	cmd.SetErr(&errOut)
	err = cmd.ExecuteContext(ctx)
	if err == nil || !strings.Contains(err.Error(), "verification lock") || !strings.Contains(errOut.String(), `held by mulix verify of change "other" in /work/other (pid 1)`) {
		t.Fatalf("the second run did not wait for the holder: %v\n%s", err, errOut.String())
	}
	loaded, err := state.Load(root, s.Change)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := quality.Latest(loaded.QualityRuns, 0, "verify"); ok {
		t.Fatal("a run waiting for the lock recorded a final run")
	}
}
