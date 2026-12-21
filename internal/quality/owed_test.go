package quality

import (
	"bytes"
	"errors"
	"os"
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
func TestSuitePreflightKeepsTaskReceipts(t *testing.T) {
	f, _, green := closedTask(t)
	f.setPolicy(func(p *Policy) {
		p.Base = "main"
		p.Suites[0].Preflight = &Preflight{Command: []string{"stack-up"}, CWD: ".", TimeoutSeconds: 60}
	})
	if got, err := f.close(); err != nil || got.ID != green.ID {
		t.Fatalf("a preflight ended the task's receipt: %v", err)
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
		return RunWith(t.Context(), f.p, c.ForFinal(nil, mapped), f.policy, 0, "verify", t.TempDir(), opts)
	}
	r, err := run(c, RunOptions{}, provenByUnit, provenByWeb)
	if err != nil || !r.Success || f.received("web") != "" {
		t.Fatalf("a final run without the owed suite: %v %+v", err, r)
	}
	if left := r.OwedSuites(); len(left) != 1 || !left[0].same(web) || r.Suites[1].Definition != suiteDigest(f.policy.Suites[1]) {
		t.Fatalf("the receipt does not say what was left out: %+v", r.Suites[1])
	}
	summary := Summary(r)
	for _, want := range []string{"- Suite web: owed, not run: no browser here\n", "  - Preflight: exited 1\n", "- AC-001: pass (`unit` `fixture#TestValue`; `web` `web#App` not run, its suite is owed)\n"} {
		if !strings.Contains(summary, want) {
			t.Fatalf("summary lacks %q:\n%s", want, summary)
		}
	}
	folded := string(ReportWithRun(ReportWithRun(nil, r), reportRun("later", true, SuiteResult{ID: "unit", Passed: 1})))
	if !strings.Contains(folded, " verify: pass; 2 suite(s), 1 owed and not run (web)\n") {
		t.Fatalf("the folded run hides the owed suite:\n%s", folded)
	}

	// The receipt cannot dress an owed suite up as anything else.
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
			t.Errorf("a receipt of an owed suite %s passed", name)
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
	failing, passing := SuiteResult{ID: "web", ExitCode: 1, Failed: 1}, SuiteResult{ID: "web", Passed: 1}
	failures := AddSuiteFailures(nil, run("one", "a", failing, SuiteResult{ID: "unit", Passed: 1}))
	if want := []SuiteFailure{{Suite: "web", Source: "a", Run: "one"}}; !slices.Equal(failures, want) {
		t.Fatalf("failures = %+v", failures)
	}
	if got := AddSuiteFailures(failures, run("pending", "")); !slices.Equal(got, failures) {
		t.Fatalf("an unfinished run changed the record: %+v", got)
	}
	if got := AddSuiteFailures(failures, run("two", "a", SuiteResult{ID: "web", Owed: &OwedSuite{}})); !slices.Equal(got, failures) {
		t.Fatalf("leaving the suite out changed the record: %+v", got)
	}
	if got := AddSuiteFailures(failures, run("two", "b", passing)); !slices.Equal(got, failures) {
		t.Fatalf("a pass on other content ended the record: %+v", got)
	}
	if got := AddSuiteFailures(failures, run("two", "a", passing)); len(got) != 0 {
		t.Fatalf("a pass on the same content left the record: %+v", got)
	}
}

// A plan that declares its tests has no mapping to weigh a decision against.
func TestDeclaredPlanOwesNothing(t *testing.T) {
	f, _ := owedFixture(t)
	legacy := Contract{}
	if _, err := NewOwedSuite(legacy, f.policy, nil, nil, nil, "", "web", "no browser"); err == nil || !strings.Contains(err.Error(), "declares its tests") {
		t.Fatalf("a declared plan owes a suite: %v", err)
	}
	var missing *MissingSuitesError
	if _, err := legacy.WithOwed(f.policy, []MissingSuite{{Suite: "web", Err: errors.New("down")}}, []OwedSuite{{Suite: "web"}}); !errors.As(err, &missing) {
		t.Fatalf("a declared plan's run left a suite out: %v", err)
	}
}
