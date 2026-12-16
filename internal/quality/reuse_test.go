package quality

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// reusePolicy writes a policy of two suites: steady passes and counts its
// executions; flaky fails once, then passes on the same inputs.
func reusePolicy(t *testing.T, p Project) (Policy, func() int) {
	t.Helper()
	t.Setenv("MULIX_QUALITY_PROCESS", "1")
	dir := t.TempDir()
	count := filepath.Join(dir, "count")
	t.Setenv("MULIX_QUALITY_COUNT_OUT", count)
	t.Setenv("MULIX_QUALITY_FLAKY", filepath.Join(dir, "flaky"))
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	suite := func(id, mode string) Suite {
		return Suite{ID: id, Command: []string{exe, "-test.run=^TestQualityProcess$", "--", mode}, CWD: ".", Format: "json", TimeoutSeconds: 5}
	}
	policy := Policy{Schema: "mulix.quality.v1", Suites: []Suite{suite("steady", "counted-pass"), suite("flaky", "flaky")}}
	data, err := yaml.Marshal(policy)
	if err != nil {
		t.Fatal(err)
	}
	put(t, p.Root, PolicyPath, string(data))
	return policy, func() int {
		data, _ := os.ReadFile(count)
		return strings.Count(string(data), "ran\n")
	}
}

func suiteByID(t *testing.T, r RunRecord, id string) SuiteResult {
	t.Helper()
	for _, s := range r.Suites {
		if s.ID == id {
			return s
		}
	}
	t.Fatalf("run %s has no suite %s", r.ID, id)
	return SuiteResult{}
}

// A final run on the same inputs as the previous one reuses the suites that
// run executed and passed, reruns the rest, and names a suite that failed
// before and passes now as unstable (ADR 0013).
func TestFinalRunReusesSuitesPassedOnTheSameInputs(t *testing.T) {
	p := nativeApprovalFixture(t)
	policy, steadyRuns := reusePolicy(t, p)
	c := mustLoadQualityContract(t, p).WithAcceptance([]AcceptanceEntry{{Criterion: "AC-001", Suite: "steady", Test: "fixture#TestValue"}})
	verify := func(previous *RunRecord) RunRecord {
		t.Helper()
		r, _ := RunWith(t.Context(), p, c, policy, 0, "verify", t.TempDir(), RunOptions{Previous: previous})
		return r
	}

	first := verify(nil)
	if first.Success || steadyRuns() != 1 || suiteByID(t, first, "flaky").passed() {
		t.Fatalf("the first run should fail on flaky alone: %+v", first)
	}

	second := verify(&first)
	if !second.Success {
		t.Fatalf("the retry failed: %s", second.Error)
	}
	steady, flaky := suiteByID(t, second, "steady"), suiteByID(t, second, "flaky")
	if steady.ReusedFrom != first.ID || !steady.ReusedStarted.Equal(first.Started) || steadyRuns() != 1 {
		t.Fatalf("steady ran again instead of being reused: %+v (runs %d)", steady, steadyRuns())
	}
	if flaky.ReusedFrom != "" || flaky.FailedBefore != first.ID {
		t.Fatalf("flaky was not rerun and named unstable: %+v", flaky)
	}
	if got := ReusedSuites(second); len(got) != 1 || got[0] != "steady" {
		t.Fatalf("reused suites = %v", got)
	}
	summary := Summary(second)
	for _, want := range []string{"- Suite steady: exit 0; passed 1, failed 0, skipped 0 (reused from run " + first.ID, "  - Unstable: failed in run " + first.ID + " on the same inputs\n"} {
		if !strings.Contains(summary, want) {
			t.Fatalf("summary lacks %q:\n%s", want, summary)
		}
	}

	// A rerun after a green run reuses nothing.
	third := verify(&second)
	if !third.Success || steadyRuns() != 2 || len(ReusedSuites(third)) != 0 {
		t.Fatalf("a rerun after a green run reused results: %+v (steady runs %d)", third, steadyRuns())
	}

	// Only what a run executed is reused: steady was reused in second, so a
	// retry after it runs steady again and reuses flaky.
	failedSecond := second
	failedSecond.Success, failedSecond.Error = false, "verification invalidated by phase transition"
	retry := verify(&failedSecond)
	if !retry.Success || steadyRuns() != 3 || suiteByID(t, retry, "steady").ReusedFrom != "" || suiteByID(t, retry, "flaky").ReusedFrom != second.ID {
		t.Fatalf("a reused result was reused again: %+v (steady runs %d)", retry, steadyRuns())
	}

	// Changed inputs reuse nothing.
	put(t, p.Root, "value.go", exactValueImplementation+"\n// changed\n")
	failedRetry := retry
	failedRetry.Success = false
	fourth := verify(&failedRetry)
	if !fourth.Success || steadyRuns() != 4 || len(ReusedSuites(fourth)) != 0 {
		t.Fatalf("a run on changed inputs reused results: %+v", fourth)
	}

	// A changed suite definition is not reused either.
	changed := policy
	changed.Suites = append([]Suite(nil), policy.Suites...)
	changed.Suites[1].TimeoutSeconds = 6
	data, err := yaml.Marshal(changed)
	if err != nil {
		t.Fatal(err)
	}
	put(t, p.Root, PolicyPath, string(data))
	c = mustLoadQualityContract(t, p).WithAcceptance(c.acceptance)
	policy = changed
	failedFourth := fourth
	failedFourth.Success = false
	fifth := verify(&failedFourth)
	if !fifth.Success || suiteByID(t, fifth, "flaky").ReusedFrom != "" {
		t.Fatalf("a suite whose definition changed was reused: %+v", fifth)
	}
}

// Task runs and named runs never reuse; neither does a pending record.
func TestOnlyFinalRunsReuse(t *testing.T) {
	p := nativeApprovalFixture(t)
	policy, steadyRuns := reusePolicy(t, p)
	c := mustLoadQualityContract(t, p).WithAcceptance([]AcceptanceEntry{{Criterion: "AC-001", Suite: "steady", Test: "fixture#TestValue"}})
	first, _ := RunWith(t.Context(), p, c, policy, 0, "verify", t.TempDir(), RunOptions{})
	pending := first
	pending.ID = "pending-x"
	if r, _ := RunWith(t.Context(), p, c, policy, 0, "verify", t.TempDir(), RunOptions{Previous: &pending}); len(ReusedSuites(r)) != 0 || steadyRuns() != 2 {
		t.Fatalf("a pending record was reused: %+v", r)
	}
	named, err := c.ForNamed(nil, c.acceptance)
	if err != nil {
		t.Fatal(err)
	}
	if r, err := RunWith(t.Context(), p, named, policy, 0, NamedStage, t.TempDir(), RunOptions{Previous: &first}); err != nil || len(ReusedSuites(r)) != 0 || steadyRuns() != 3 {
		t.Fatalf("a named run reused results: %v %+v", err, r)
	}
}

// A named run names every closing receipt's tests and every mapped one,
// each once.
func TestForNamedCollectsRegisteredAndMappedTests(t *testing.T) {
	p := nativeApprovalFixture(t)
	c := mustLoadQualityContract(t, p)
	green := RunRecord{Task: 1, Stage: "green", Success: true, Tests: []TestRef{{Suite: "unit", Test: "fixture#TestValue", File: "value_test.go"}, {Suite: "unit", Test: "fixture#TestZero", File: "value_test.go"}}}
	mapping := []AcceptanceEntry{{Criterion: "AC-001", Suite: "unit", Test: "fixture#TestValue"}, {Criterion: "AC-001", Suite: "api", Test: "final.feature#Join"}}
	named, err := c.ForNamed([]RunRecord{green}, mapping)
	if err != nil {
		t.Fatal(err)
	}
	if len(named.named) != 3 || named.named[2].Suite != "api" || len(named.acceptance) != 2 {
		t.Fatalf("named tests = %+v", named.named)
	}
	if _, err := c.ForNamed(nil, nil); err == nil || !strings.Contains(err.Error(), "names no tests yet") {
		t.Fatalf("an empty named run was accepted: %v", err)
	}
	if _, err := (Contract{}).ForNamed(nil, mapping); err == nil || !strings.Contains(err.Error(), "register their tests") {
		t.Fatalf("a legacy contract made a named run: %v", err)
	}
	if !c.RegistersTests() || (Contract{}).RegistersTests() {
		t.Fatal("RegistersTests misreports the contract kind")
	}
}
