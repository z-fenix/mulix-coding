package quality

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// A suite may check its own environment. That needs a target branch to run on
// later, and a suite whose tests can wait that long.
func TestSuiteDeclaresItsOwnPreflight(t *testing.T) {
	const head = "schema: mulix.quality.v1\n"
	const based = head + "base: origin/main\n"
	suite := func(preflight string) string {
		return "suites:\n  - id: stack\n    command: [stack-tests]\n    cwd: .\n    format: json\n    preflight:\n" + preflight
	}
	p := fixture(t)
	put(t, p.Root, PolicyPath, based+preflightSuite)
	put(t, p.Root, PolicyDir+"/stack.yaml", suite("      command: [stack-up]\n"))
	policy, err := LoadPolicy(p.Root)
	if err != nil {
		t.Fatal(err)
	}
	if pf := policy.Suites[1].Preflight; pf == nil || pf.CWD != "." || pf.TimeoutSeconds != DefaultPreflightTimeout {
		t.Fatalf("a suite's preflight lacks its defaults: %+v", pf)
	}
	if err := os.Remove(p.Root + "/" + PolicyDir + "/stack.yaml"); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct{ policy, want string }{
		"no base":       {head + suite("      command: [stack-up]\n"), "suite stack declares a preflight, so .mulix/quality.yaml needs base"},
		"karate":        {based + "suites:\n  - id: api\n    format: karate-jsonl\n    karate:\n      version: " + KarateVersion + "\n      sha256: " + strings.Repeat("a", 64) + "\n    preflight:\n      command: [stack-up]\n", "Karate scenarios belong to the change"},
		"no command":    {based + suite("      command: []\n"), "suite stack preflight needs a command"},
		"escaping cwd":  {based + suite("      command: [stack-up]\n      cwd: ../elsewhere\n"), "suite stack preflight: invalid suite cwd"},
		"long timeout":  {based + suite("      command: [stack-up]\n      timeout_seconds: 3600\n"), "1..1800"},
		"unknown field": {based + suite("      command: [stack-up]\n      retries: 2\n"), "retries"},
	} {
		t.Run(name, func(t *testing.T) {
			put(t, p.Root, PolicyPath, tc.policy)
			if _, err := LoadPolicy(p.Root); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("policy error = %v, want %q", err, tc.want)
			}
		})
	}
}

// Declaring a preflight for a suite says nothing about what it runs.
func TestSuitePreflightKeepsItsDefinition(t *testing.T) {
	s := Suite{ID: "unit", Command: []string{"unit-tests"}, CWD: ".", Format: "json"}
	before := suiteDigest(s)
	s.Preflight = &Preflight{Command: []string{"stack-up"}, CWD: ".", TimeoutSeconds: 60}
	if suiteDigest(s) != before {
		t.Fatal("a preflight changed the suite's definition")
	}
	s.TimeoutSeconds = 60
	if suiteDigest(s) == before {
		t.Fatal("another timeout kept the suite's definition")
	}
}

// owedFixture is the scope fixture with a web suite that runs whole and has
// its own preflight, which passes or fails as told.
func owedFixture(t *testing.T) (f *scopeFixture, preflight func(mode string)) {
	t.Helper()
	f = newScopeFixture(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	preflight = func(mode string) {
		t.Helper()
		f.policy.Suites[1].Impact = nil
		f.policy.Suites[1].Preflight = &Preflight{Command: []string{exe, "-test.run=^TestQualityProcess$", "--", mode}, CWD: ".", TimeoutSeconds: 10}
		data, err := yaml.Marshal(f.policy)
		if err != nil {
			t.Fatal(err)
		}
		put(t, f.p.Root, PolicyPath, string(data))
	}
	preflight("fail")
	f.print("web", `{"name":"web#App","status":"pass"}`+"\n")
	return f, preflight
}

var (
	provenByUnit = AcceptanceEntry{Criterion: "AC-001", Suite: "unit", Test: "fixture#TestValue"}
	provenByWeb  = AcceptanceEntry{Criterion: "AC-001", Suite: "web", Test: "web#App"}
)

func (f *scopeFixture) owe(owed []OwedSuite) (Contract, error) {
	f.t.Helper()
	missing, err := RunSuitePreflights(f.t.Context(), f.p, f.policy, nil, &bytes.Buffer{})
	if err != nil {
		f.t.Fatal(err)
	}
	return mustLoadQualityContract(f.t, f.p).WithOwed(f.policy, missing, owed)
}

func TestFinalRunLeavesOutAnOwedSuite(t *testing.T) {
	f, _ := owedFixture(t)
	_, err := f.owe(nil)
	var missing *MissingSuitesError
	if !errors.As(err, &missing) || len(missing.Suites) != 1 || missing.Suites[0].Suite != "web" || !strings.Contains(err.Error(), "this is not a test result") {
		t.Fatalf("a missing environment nobody accepted: %v", err)
	}
	c := mustLoadQualityContract(t, f.p)
	web, err := NewOwedSuite(c, f.policy, []AcceptanceEntry{provenByUnit}, nil, nil, "source", "web", " no browser\n here ")
	if err != nil || web.Reason != "no browser here" {
		t.Fatalf("owed %+v, %v", web, err)
	}
	web.Preflight = "exited 1"
	if c, err = f.owe([]OwedSuite{web}); err != nil {
		t.Fatal(err)
	}
	run := func(c Contract, opts RunOptions, mapped ...AcceptanceEntry) (RunRecord, error) {
		return Run(t.Context(), f.p, c.ForFinal(mapped), t.TempDir(), opts)
	}
	r, err := run(c, RunOptions{}, provenByUnit, provenByWeb)
	if err != nil || !r.Success || f.received("web") != "" {
		t.Fatalf("a final run without the owed suite: %v %+v", err, r)
	}
	if left := r.OwedSuites(); len(left) != 1 || !left[0].same(web) || r.Suites[1].Definition != suiteDigest(f.policy.Suites[1]) {
		t.Fatalf("the record does not say what was left out: %+v", r.Suites[1])
	}
	summary := Summary(r)
	for _, want := range []string{"- Suite web: owed, not run: no browser here\n", "  - Preflight: exited 1\n", "- AC-001: pass (`unit` `fixture#TestValue`; `web` `web#App` not run, its suite is owed)\n"} {
		if !strings.Contains(summary, want) {
			t.Fatalf("summary lacks %q:\n%s", want, summary)
		}
	}
	folded := string(ReportWithRun(ReportWithRun(nil, r), reportRun("later", true, SuiteResult{ID: "unit", Passed: 1})))
	if !strings.Contains(folded, ": pass; 2 suite(s), 1 owed and not run (web)\n") {
		t.Fatalf("the folded run hides the owed suite:\n%s", folded)
	}

	// The record cannot dress an owed suite up as anything else.
	for name, edit := range map[string]func(*RunRecord){
		"with results":   func(r *RunRecord) { r.Suites[1].Tests = []TestResult{{Name: "web#App", Status: "pass"}} },
		"with a count":   func(r *RunRecord) { r.Suites[1].Passed = 1 },
		"without reason": func(r *RunRecord) { r.Suites[1].Owed = &OwedSuite{Suite: "web"} },
		"for another":    func(r *RunRecord) { r.Suites[1].Owed = &OwedSuite{Suite: "unit", Reason: "x"} },
		"twice":          func(r *RunRecord) { r.Suites = append(r.Suites, r.Suites[1]) },
	} {
		edited := r
		edited.Suites = slices.Clone(r.Suites)
		edit(&edited)
		if outcome(c, edited) == nil {
			t.Errorf("a record of an owed suite %s passed", name)
		}
	}

	// Every criterion needs a test that ran before the merge.
	if err := c.CheckOwedMapping([]AcceptanceEntry{provenByWeb}); err == nil || !strings.Contains(err.Error(), "only owed suites could prove AC-001 (`web` `web#App`)") {
		t.Fatalf("a criterion proved by nothing was accepted: %v", err)
	}
	r, err = run(c, RunOptions{}, provenByWeb)
	requireRunError(t, r, err, "acceptance criteria without a passing mapped test: AC-001")
	if summary := Summary(r); !strings.Contains(summary, "- AC-001: no passing mapped test (`web` `web#App` not run, its suite is owed)\n") {
		t.Fatalf("summary:\n%s", summary)
	}

	// Once the environment is back the suite runs like any other, and the run
	// it was left out of is no earlier failure.
	r, err = run(mustLoadQualityContract(t, f.p), RunOptions{Previous: &r}, provenByWeb)
	if err != nil || r.Suites[1].Passed != 1 || r.Suites[1].FailedBefore != "" || len(ReusedSuites(r)) != 1 {
		t.Fatalf("the run after the environment came back: %v %+v", err, r.Suites)
	}
}

// The decision ends when the suite runs, or when it or its preflight is
// defined anew.
func TestOwedDecisionEnds(t *testing.T) {
	f, preflight := owedFixture(t)
	c := mustLoadQualityContract(t, f.p)
	web, err := NewOwedSuite(c, f.policy, []AcceptanceEntry{provenByUnit}, nil, nil, "", "web", "no browser")
	if err != nil {
		t.Fatal(err)
	}
	owed := AddOwed(AddOwed(nil, web), web)
	if len(owed) != 1 || len(OwedInForce(f.policy, owed)) != 1 {
		t.Fatalf("owed = %+v", owed)
	}
	ran := RunRecord{Suites: []SuiteResult{{ID: "web", Failed: 1}}}
	left := RunRecord{Suites: []SuiteResult{{ID: "web", Owed: &web}}}
	if len(RemainingOwed(f.policy, owed, left)) != 1 || len(RemainingOwed(f.policy, owed, RunRecord{})) != 1 || len(RemainingOwed(f.policy, owed, ran)) != 0 {
		t.Fatal("only a run of the suite ends the decision")
	}
	preflight("pass")
	if len(OwedInForce(f.policy, owed)) != 0 {
		t.Fatal("the decision outlived the preflight it was made on")
	}
	preflight("fail")
	f.policy.Suites[1].TimeoutSeconds++
	if len(OwedInForce(f.policy, owed)) != 0 {
		t.Fatal("the decision outlived the suite's definition")
	}
	f.policy.Suites = f.policy.Suites[:1]
	if len(OwedInForce(f.policy, owed)) != 0 {
		t.Fatal("the decision outlived the suite")
	}
}

// Suites that need the same environment ask for it once.
func TestSuitePreflightsRunOnce(t *testing.T) {
	f, preflight := owedFixture(t)
	preflight("pass")
	twin := f.policy.Suites[1]
	twin.ID = "twin"
	f.policy.Suites = append(f.policy.Suites, twin)
	var out bytes.Buffer
	missing, err := RunSuitePreflights(t.Context(), f.p, f.policy, nil, &out)
	if err != nil || len(missing) != 0 || strings.Count(out.String(), "fixture#TestValue") != 1 {
		t.Fatalf("missing %+v, %v, output:\n%s", missing, err, out.String())
	}
	f.policy.Suites[1].Preflight, f.policy.Suites[2].Preflight = &Preflight{Command: []string{"mulix-no-such-command"}, CWD: "."}, &Preflight{Command: []string{"mulix-no-such-command"}, CWD: "."}
	if missing, err = RunSuitePreflights(t.Context(), f.p, f.policy, []string{"twin"}, &out); err != nil || len(missing) != 1 || missing[0].Suite != "twin" {
		t.Fatalf("missing %+v, %v", missing, err)
	}
}

func TestAddSuiteFailuresFollowsTheContent(t *testing.T) {
	run := func(id, source string, suites ...SuiteResult) RunRecord {
		return RunRecord{ID: id, Snapshot: Snapshot{Source: source}, Suites: suites}
	}
	failing, passing := SuiteResult{ID: "web", ExitCode: 1, Failed: 1, Definition: "web 1", Tests: []TestResult{{Name: "web#App", Status: "fail"}, {Name: "web#Fine", Status: "pass"}}}, SuiteResult{ID: "web", Passed: 1, Definition: "web 1"}
	failures := AddSuiteFailures(nil, run("one", "a", failing, SuiteResult{ID: "unit", Passed: 1}))
	if want := []SuiteFailure{{Suite: "web", Source: "a", Run: "one", Definition: "web 1", Failed: []string{"web#App"}}}; !reflect.DeepEqual(failures, want) {
		t.Fatalf("failures = %+v", failures)
	}
	if got := AddSuiteFailures(failures, run("pending", "")); !reflect.DeepEqual(got, failures) {
		t.Fatalf("an unfinished run changed the record: %+v", got)
	}
	if got := AddSuiteFailures(failures, run("two", "a", SuiteResult{ID: "web", Owed: &OwedSuite{}})); !reflect.DeepEqual(got, failures) {
		t.Fatalf("leaving the suite out changed the record: %+v", got)
	}
	if got := AddSuiteFailures(failures, run("two", "b", passing)); !reflect.DeepEqual(got, failures) {
		t.Fatalf("a pass on other content ended the record: %+v", got)
	}
	if got := AddSuiteFailures(failures, run("two", "a", SuiteResult{ID: "web", Incomplete: IncompleteTimeout, Error: "timed out"}, SuiteResult{ID: "api", Incomplete: IncompleteKilled, Error: "killed"})); !reflect.DeepEqual(got, failures) {
		t.Fatalf("a run that did not finish changed the failures: %+v", got)
	}
	passed := []SuiteFailure{{Suite: "web", Source: "a", Run: "one", Definition: "web 1", Failed: []string{"web#App"}, Passed: true}}
	if got := AddSuiteFailures(failures, run("two", "a", passing)); !reflect.DeepEqual(got, passed) || failures[0].Passed {
		t.Fatalf("a pass on the same content is not recorded: %+v", got)
	}
	if got := AddSuiteFailures(passed, run("three", "a", failing)); !reflect.DeepEqual(got, []SuiteFailure{{Suite: "web", Source: "a", Run: "three", Definition: "web 1", Failed: []string{"web#App"}}}) {
		t.Fatalf("a later failure does not replace the record: %+v", got)
	}
	// A suite that passed its second attempt failed too, in the run that made it.
	again := passing
	again.FirstAttempt = &FirstAttempt{Failed: []string{"web#App"}}
	if got := AddSuiteFailures(nil, run("four", "a", again)); !reflect.DeepEqual(got, []SuiteFailure{{Suite: "web", Source: "a", Run: "four", Definition: "web 1", Failed: []string{"web#App"}, Passed: true}}) {
		t.Fatalf("failures = %+v", got)
	}
	again.ReusedFrom = "four"
	if got := AddSuiteFailures(passed, run("five", "a", again)); !reflect.DeepEqual(got, passed) {
		t.Fatalf("a reused result counts as a new failure: %+v", got)
	}
	// No test accounts for a suite that broke, so no waiver explains it.
	broken := failing
	broken.Error = "invalid test JSON"
	if got := AddSuiteFailures(nil, run("six", "a", broken)); len(got) != 1 || got[0].Failed != nil {
		t.Fatalf("failures = %+v", got)
	}
}

// After the merge the owed suites run whole on the target branch. A pass pays;
// a failure is kept as seen; a missing environment records nothing.
func TestOwedSuitesRunOnTheMergeResult(t *testing.T) {
	f := newRegressionFixture(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	preflight := func(mode string) *Preflight {
		return &Preflight{Command: []string{exe, "-test.run=^TestQualityProcess$", "--", mode}, CWD: ".", TimeoutSeconds: 10}
	}
	f.setPolicy(func(p *Policy) { p.Suites[1].Preflight, p.Suites[2].Preflight = preflight("pass"), preflight("fail") })
	run := func(checkout string, suites ...string) (OwedRun, error) {
		t.Helper()
		return RunOwed(t.Context(), f.p, f.policy, suites, checkout, f.merged, t.TempDir(), t.Output())
	}
	kept := func(suite, merged string) []RegressionResult {
		t.Helper()
		got, err := SuiteResults(t.Context(), f.p, f.policy, suite, merged)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}

	if _, err := run(f.checkout, "legacy"); err == nil || !strings.Contains(err.Error(), "does not contain the change's merge result "+f.merged) {
		t.Fatalf("an owed suite ran before the merge: %v", err)
	}
	f.print("legacy", "merged", results("old#Calendar fail", "old#Clock pass"), results("old#Calendar pass", "old#Clock skip"))
	got, err := run(f.mergedDir, "legacy", "gate")
	if err != nil || got.Commit != f.merged || len(got.Results) != 1 || len(got.Missing) != 1 || got.Missing[0].Suite != "gate" {
		t.Fatalf("owed run = %+v, %v", got, err)
	}
	if _, paid := got.Results[0].Payment(); paid || len(kept("legacy", f.merged)) != 1 || len(kept("gate", f.merged)) != 0 {
		t.Fatalf("a failure paid, or a suite that did not run was recorded: %+v", got.Results[0])
	}

	if got, err = run(f.mergedDir, "legacy"); err != nil || len(got.Results) != 1 {
		t.Fatalf("owed run = %+v, %v", got, err)
	}
	payment, paid := got.Results[0].Payment()
	if want := "`legacy` passed on " + f.merged + ": passed 1, skipped 1"; !paid || payment.String() != want || !payment.Pays(f.policy, f.p.Change, "legacy") || payment.Pays(f.policy, f.p.Change, "gate") {
		t.Fatalf("payment = %v %q, want %q", paid, payment, want)
	}
	if received := f.received("legacy", "merged"); len(received) != 2 || received[1] != `tests="" waived=""` {
		t.Fatalf("the suite did not run whole: %q", received)
	}

	// The result serves what the commit contains, and nothing later.
	later := f.commit(f.merged)
	if len(kept("legacy", f.merged)) == 0 || len(kept("legacy", later)) != 0 {
		t.Fatalf("results = %+v, for a later merge %+v", kept("legacy", f.merged), kept("legacy", later))
	}
	for commit, want := range map[string]bool{f.merged: true, later: false} {
		if covers, err := Covers(t.Context(), f.p.Root, commit, payment.Commit); err != nil || covers != want {
			t.Fatalf("the payment covers %s = %v, %v", commit, covers, err)
		}
	}
	backstop := BackstopPayment("legacy", RegressionEvidence{Commit: later})
	if all := AddPayment(AddPayment(nil, payment), backstop); len(all) != 1 || all[0].Commit != later || !strings.Contains(all[0].String(), "with the full backstop") || all[0].Pays(f.policy, f.p.Change, "legacy") {
		t.Fatalf("payments = %+v", all)
	}
	if _, err := SuiteResults(t.Context(), f.p, f.policy, "gone", f.merged); err == nil {
		t.Fatal("a suite the policy lacks has results")
	}

	// A suite that changes its checkout proves nothing about the commit.
	litter := filepath.Join(f.mergedDir, "litter.txt")
	t.Setenv("MULIX_QUALITY_LITTER", litter)
	if _, err := run(f.mergedDir, "legacy"); err == nil || !strings.Contains(err.Error(), "check the checkout after suite legacy") || !strings.Contains(err.Error(), "its result was not recorded") {
		t.Fatalf("a littered checkout was recorded: %v", err)
	}
	t.Setenv("MULIX_QUALITY_LITTER", "")
	if err := os.Remove(litter); err != nil {
		t.Fatal(err)
	}

	// Another definition is another suite; the project's preflight comes first.
	f.policy.Suites[1].TimeoutSeconds++
	if payment.Pays(f.policy, f.p.Change, "legacy") || len(kept("legacy", f.merged)) != 0 {
		t.Fatal("a result outlived the suite's definition")
	}
	f.policy.Preflight = preflight("fail")
	var down *PreflightError
	if _, err := run(f.mergedDir, "legacy"); !errors.As(err, &down) {
		t.Fatalf("owed suites ran without the project's environment: %v", err)
	}
	f.policy.Suites[1].Impact = &Impact{Paths: []string{"web/**"}}
	if !PaidByBackstop(f.policy, "legacy") || PaidByBackstop(f.policy, "gate") || PaidByBackstop(f.policy, "gone") {
		t.Fatal("only a suite that selects by impact is paid by the full backstop")
	}
}

func TestOwedDecisionNeedsAReasonAndACleanRecord(t *testing.T) {
	f, _ := owedFixture(t)
	c := mustLoadQualityContract(t, f.p)
	first, err := NewOwedSuite(c, f.policy, []AcceptanceEntry{provenByUnit}, nil, nil, "now", "web", "no browser")
	if err != nil {
		t.Fatal(err)
	}
	f.policy.Suites[0].Preflight = f.policy.Suites[1].Preflight
	for name, tc := range map[string]struct {
		suite, reason, want string
		mapping             []AcceptanceEntry
		owed                []OwedSuite
		failures            []SuiteFailure
	}{
		"unknown suite": {suite: "gone", reason: "x", want: `no suite "gone"`},
		"blank reason":  {suite: "web", reason: " \n", want: "needs --reason"},
		"failed here":   {suite: "web", reason: "no browser", want: "in final run r1", failures: []SuiteFailure{{Suite: "web", Source: "now", Run: "r1"}}},
		"sole proof":    {suite: "web", reason: "no browser", want: "no other suite would prove AC-001", mapping: []AcceptanceEntry{provenByWeb}},
		"both owed":     {suite: "unit", reason: "no toolchain", want: "no other suite would prove AC-001", mapping: []AcceptanceEntry{provenByUnit, provenByWeb}, owed: []OwedSuite{first}},
	} {
		if _, err := NewOwedSuite(c, f.policy, tc.mapping, tc.owed, tc.failures, "now", tc.suite, tc.reason); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: error = %v, want %q", name, err, tc.want)
		}
	}
	f.policy.Suites[1].Preflight = nil
	if _, err := NewOwedSuite(c, f.policy, nil, nil, nil, "now", "web", "no browser"); err == nil || !strings.Contains(err.Error(), "declares no preflight") {
		t.Errorf("a suite without a preflight can be owed: %v", err)
	}
	// A failure on other content does not count against the suite.
	f.policy.Suites[1].Preflight = f.policy.Suites[0].Preflight
	if _, err := NewOwedSuite(c, f.policy, []AcceptanceEntry{provenByUnit}, nil, []SuiteFailure{{Suite: "web", Source: "before", Run: "r1"}, {Suite: "web", Source: "now", Run: "r2", Passed: true}}, "now", "web", "no browser"); err != nil {
		t.Errorf("an old failure blocks the decision: %v", err)
	}
}
