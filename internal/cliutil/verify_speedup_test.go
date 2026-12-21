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

// The review comes before any run: handoff gives it the mapping, marks the
// tests no task registered and the tasks closed by CHECK, and runs nothing
// (ADR 0017). The approval then stays bound through the one final run.
func TestReviewPrecedesTheOneFinalRun(t *testing.T) {
	root, s := nativeVerifyFixture(t, issueTaskPolicy)
	qualityCLIFile(t, root, s.ReportPath, "## Acceptance mapping\n\n- AC-001: `unit` `fixture#TestValue`; `final` `fixture#TestFinal`\n\n")
	out := qualityCommand(t, "handoff")
	for _, want := range []string{
		"no test was run for this list:\n  - AC-001: `unit` `fixture#TestValue`\n  - AC-001: `final` `fixture#TestFinal` (not registered by a task)\n",
		"tasks closed by CHECK, without a RED; weigh each reason:\n  - Task 2: CHECK ",
		": " + issueCheckReason + "\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("handoff should print %q:\n%s", want, out)
		}
	}
	loaded, err := state.Load(root, s.Change)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := quality.Latest(loaded.QualityRuns, 0, "verify"); ok || loaded.VerifyResult == flow.VerifyPass {
		t.Fatal("handoff recorded a run")
	}

	report := trackerRead(t, filepath.Join(root, s.ReportPath))
	qualityCLIFile(t, root, s.ReportPath, report+"\n"+fixtureReview)
	recordFixtureReview(t)
	const marked = "- AC-001: pass (`unit` `fixture#TestValue`; `final` `fixture#TestFinal`, not registered by a task)\n"
	if out := qualityCommand(t, "verify"); !strings.Contains(out, marked) {
		t.Fatalf("the final run does not mark the unregistered test:\n%s", out)
	}
	qualityCommand(t, "state", "transition", "verify-pass")
}

func TestHandoffReportsAMappingItCannotUse(t *testing.T) {
	root, s := nativeVerifyFixture(t, issueTaskPolicy)
	for report, want := range map[string]string{
		"# Report\n": "Note: report: the verification report needs exactly one \"## Acceptance mapping\" section\n",
		"## Acceptance mapping\n\n- AC-001: `e2e` `fixture#TestValue`\n": "Note: report: acceptance mapping for AC-001 names unknown suite e2e\n",
	} {
		qualityCLIFile(t, root, s.ReportPath, report)
		if out := qualityCommand(t, "handoff"); !strings.Contains(out, want) {
			t.Errorf("handoff should print %q:\n%s", want, out)
		}
	}
}

// A wrong name in the mapping fails the final run with the closest real one.
// Correcting it keeps the approval and reruns no suite that passed (ADR 0017).
func TestCorrectedMappingKeepsApprovalAndPassedSuites(t *testing.T) {
	root, s := nativeVerifyFixture(t, issueTaskPolicy)
	mapTo := func(test string) {
		t.Helper()
		qualityCLIFile(t, root, s.ReportPath, "## Acceptance mapping\n\n- AC-001: `unit` `fixture#TestValue`; `final` `"+test+"`\n\n"+fixtureReview)
	}
	mapTo("fixture#TestFianl")
	recordFixtureReview(t)
	rejectDeliveryCommand(t, "did not run: AC-001 `final` `fixture#TestFianl` (absent), closest: `fixture#TestFinal`", "verify")

	mapTo("fixture#TestFinal")
	if out := qualityCommand(t, "verify"); !strings.Contains(out, "note: reused 2 suite(s) from run ") {
		t.Fatalf("correcting a name ran the suites again:\n%s", out)
	}
	qualityCommand(t, "state", "transition", "verify-pass")
}

// A change verified by an earlier mulix keeps its named receipt; nothing reads
// it, and it does not stand in for the final run (ADR 0017).
func TestEarlierNamedReceiptIsKeptAndIgnored(t *testing.T) {
	root, s := nativeVerifyFixture(t, issueTaskPolicy)
	rejectDeliveryCommand(t, "unknown flag: --named", "verify", "--named")
	_, err := state.Update(t.Context(), root, s.Change, func(s *flow.State) error {
		s.QualityRuns = append(s.QualityRuns, quality.RunRecord{Schema: quality.RunRecordSchema, ID: "named-by-0.7.0", Stage: "named", Started: time.Now().UTC(), Finished: time.Now().UTC(), Success: true, Tests: []quality.TestRef{{Suite: "unit", Test: "fixture#TestValue"}}})
		return nil
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	report := trackerRead(t, filepath.Join(root, s.ReportPath))
	qualityCLIFile(t, root, s.ReportPath, report+fixtureReview)
	recordFixtureReview(t)
	rejectDeliveryCommand(t, "verification-evidence-current", "state", "transition", "verify-pass")
	qualityCommand(t, "verify")
	qualityCommand(t, "state", "transition", "verify-pass")
	loaded, err := state.Load(root, s.Change)
	if err != nil {
		t.Fatal(err)
	}
	if r, ok := quality.Latest(loaded.QualityRuns, 0, "named"); !ok || r.ID != "named-by-0.7.0" || loaded.Phase != flow.PhaseArchive {
		t.Fatalf("the earlier receipt was lost or stopped the change: %+v, phase %s", r, loaded.Phase)
	}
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
