package quality

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

// baselineFixture is a native change on its own branch off main, with a unit
// suite that passes, a legacy suite whose results the test prepares for each
// tree, and a gate that depends on the other suites' results. checkout is a
// worktree of the base commit.
type baselineFixture struct {
	t        *testing.T
	p        Project
	policy   Policy
	dir      string
	checkout string
	waivers  []BaselineWaiver
	records  []RunRecord
	mapped   []AcceptanceEntry
}

// results prints one line per "name status" pair.
func results(pairs ...string) string {
	var b strings.Builder
	for _, pair := range pairs {
		name, status, _ := strings.Cut(pair, " ")
		fmt.Fprintf(&b, "{\"name\":%q,\"status\":%q}\n", name, status)
	}
	return b.String()
}

func newBaselineFixture(t *testing.T) *baselineFixture {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("Git is required for a checkout of the base commit")
	}
	t.Setenv("MULIX_QUALITY_PROCESS", "1")
	f := &baselineFixture{t: t, p: nativeApprovalFixture(t), dir: t.TempDir(), checkout: filepath.Join(t.TempDir(), "base")}
	f.mapped = []AcceptanceEntry{{Criterion: "AC-001", Suite: "unit", Test: "fixture#TestValue"}}
	t.Setenv("MULIX_QUALITY_PRINT", f.dir)
	t.Setenv("MULIX_QUALITY_CHECKOUT", f.checkout)
	f.setPolicy(nil)
	put(t, f.p.Root, ".gitignore", "/.mulix/.runtime/\nignored/\n")
	fixtureGit(t, f.p, "init", "-q", "-b", "main")
	fixtureGit(t, f.p, "add", "-A")
	fixtureGit(t, f.p, "commit", "-qm", "base")
	fixtureGit(t, f.p, "worktree", "add", "-q", "--detach", f.checkout)
	fixtureGit(t, f.p, "switch", "-q", "-c", "change")
	put(t, f.p.Root, "value.go", exactValueImplementation+"\n// changed by the change\n")
	fixtureGit(t, f.p, "commit", "-qam", "change the value")
	f.print("unit", "change", results("fixture#TestValue pass"))
	f.print("gate", "change", results("gate#Coverage pass"))
	return f
}

func (f *baselineFixture) setPolicy(edit func(*Policy)) {
	f.t.Helper()
	exe, err := os.Executable()
	if err != nil {
		f.t.Fatal(err)
	}
	suite := func(id string) Suite {
		return Suite{ID: id, Command: []string{exe, "-test.run=^TestQualityProcess$", "--", id, "trees"}, CWD: ".", Format: "json", TimeoutSeconds: 20}
	}
	f.policy = Policy{Schema: "mulix.quality.v1", Base: "main", Suites: []Suite{suite("unit"), suite("legacy"), suite("gate")}}
	if edit != nil {
		edit(&f.policy)
	}
	data, err := yaml.Marshal(f.policy)
	if err != nil {
		f.t.Fatal(err)
	}
	put(f.t, f.p.Root, PolicyPath, string(data))
}

// print sets what a suite prints in a tree, one argument per execution.
func (f *baselineFixture) print(suite, tree string, runs ...string) {
	f.t.Helper()
	if err := os.WriteFile(filepath.Join(f.dir, suite+"."+tree), []byte(strings.Join(runs, "---\n")), 0600); err != nil {
		f.t.Fatal(err)
	}
}

// received returns what each execution of a suite in a tree received, then
// forgets it.
func (f *baselineFixture) received(suite, tree string) []string {
	f.t.Helper()
	path := filepath.Join(f.dir, suite+"."+tree+".env")
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	_ = os.Remove(path)
	return strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
}

func (f *baselineFixture) contract() Contract {
	f.t.Helper()
	return mustLoadQualityContract(f.t, f.p)
}

// final takes a final run as the command does and keeps its record.
func (f *baselineFixture) final() (RunRecord, error) {
	f.t.Helper()
	var opts RunOptions
	if previous, ok := Latest(f.records, 0, "verify"); ok {
		opts.Previous = &previous
	}
	c := f.contract().ForFinal(f.records, f.mapped).WithWaivers(f.policy, f.records, f.mapped, f.waivers)
	r, err := RunWith(f.t.Context(), f.p, c, f.policy, 0, "verify", f.t.TempDir(), opts)
	f.records = append(slices.DeleteFunc(f.records, func(r RunRecord) bool { return r.Task == 0 }), r)
	return r, err
}

func (f *baselineFixture) baseline(repeat int) (BaselineRun, error) {
	f.t.Helper()
	return RunBaseline(f.t.Context(), f.p, f.contract(), f.policy, f.records, f.checkout, repeat, f.t.TempDir(), f.t.Output())
}

func (f *baselineFixture) waive(seen []BaselineResult, tests ...string) {
	f.t.Helper()
	for _, test := range tests {
		w, err := NewBaselineWaiver(f.contract(), f.policy, f.records, f.mapped, seen, seen[0].Commit, test, "77", "fails on main since the calendar change")
		if err != nil {
			f.t.Fatal(err)
		}
		f.waivers = AddWaiver(f.waivers, w)
	}
}

func counts(run []BaselineResult) string {
	var out []string
	for _, b := range run {
		out = append(out, fmt.Sprintf("%s:%s %d/%d", b.Suite, b.Test, b.Failed, b.Total))
	}
	return strings.Join(out, ", ")
}

// A baseline run repeats only the final run's failing tests on the base
// commit and counts how each came out there; an absent or skipped test was
// not run (ADR 0015).
func TestBaselineRunCountsFailuresOnTheBase(t *testing.T) {
	f := newBaselineFixture(t)
	f.print("legacy", "change", results("old#Calendar fail", "old#Flaky fail", "old#New fail", "old#Off fail", "old#Fine pass"))
	if r, err := f.final(); err == nil || r.Success {
		t.Fatal("a final run with failing tests passed")
	}
	f.print("legacy", "base",
		results("old#Calendar fail", "old#Flaky pass", "old#Off skip"),
		results("old#Calendar fail", "old#Flaky fail", "old#Off skip"),
		"exit 2\nnot a result\n",
		results("old#Calendar fail", "old#Flaky pass", "old#Off skip"))
	run, err := f.baseline(4)
	if err != nil {
		t.Fatal(err)
	}
	// The human judges the failure itself, so its output stays readable.
	if out, err := os.ReadFile(run.Output + "-1-legacy-stdout.log"); err != nil || !strings.Contains(string(out), "old#Calendar") {
		t.Fatalf("output of the first run: %q, %v", out, err)
	}
	if got := counts(run.Results); got != "legacy:old#Calendar 3/3, legacy:old#Flaky 1/3, legacy:old#New 0/0, legacy:old#Off 0/0" {
		t.Fatalf("counts = %s", got)
	}
	if head := strings.TrimSpace(gitOutput(t, f.checkout, "rev-parse", "HEAD")); run.Commit != head || run.Results[0].Commit != head || run.Results[0].At.IsZero() {
		t.Fatalf("the record does not name the base commit: %+v", run)
	}
	if len(run.Unusable) != 1 || !strings.Contains(run.Unusable[0], "suite legacy gave no usable result in 1 of 4 run(s): invalid test JSON") {
		t.Fatalf("unusable = %q", run.Unusable)
	}
	received := f.received("legacy", "base")
	if len(received) != 4 || received[0] != `tests="old#Calendar\nold#Flaky\nold#New\nold#Off" waived=""` {
		t.Fatalf("the base run received %q", received)
	}
	if f.received("unit", "base") != nil || f.received("gate", "base") != nil {
		t.Fatal("a suite without failures ran on the base")
	}

	// Another run on the same commit adds up; one on another commit replaces.
	again := AddBaselineResults(run.Results, []BaselineResult{{Suite: "legacy", Test: "old#Flaky", Definition: run.Results[1].Definition, Commit: run.Commit, Failed: 1, Total: 2}})
	if got := counts(again); !strings.Contains(got, "old#Flaky 2/5") || len(again) != 4 {
		t.Fatalf("repeated counts = %s", got)
	}
	moved := AddBaselineResults(again, []BaselineResult{{Suite: "legacy", Test: "old#Flaky", Definition: run.Results[1].Definition, Commit: "other", Total: 1}})
	if got := counts(moved); !strings.Contains(got, "old#Flaky 0/1") || counts(again) == got {
		t.Fatalf("counts on another commit = %s", got)
	}
}

func gitOutput(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).Output()
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

// The final run passes on waivers only when every failure is waived, keeps
// its results and says so; a retry reuses the suite, and a gate learns which
// tests it may leave out (AC-009, AC-012).
func TestFinalRunPassesOnWaivedFailures(t *testing.T) {
	f := newBaselineFixture(t)
	f.print("legacy", "change", results("old#Calendar fail", "old#Flaky fail", "old#Fine pass"))
	// The gate refuses until it may leave out every failing test.
	f.print("gate", "change", results("gate#Coverage fail"), results("gate#Coverage fail"), results("gate#Coverage pass"))
	first, _ := f.final()
	if got := f.received("gate", "change"); len(got) != 1 || got[0] != `tests="" waived=""` {
		t.Fatalf("a run without waivers handed the gate %q", got)
	}
	f.print("legacy", "base", results("old#Calendar fail", "old#Flaky pass"), results("old#Calendar fail", "old#Flaky fail"))
	run, err := f.baseline(2)
	if err != nil {
		t.Fatal(err)
	}

	f.waive(run.Results, "legacy:old#Calendar")
	second, err := f.final()
	requireRunError(t, second, err, "suite legacy failed (exit 1)", "failures without a waiver: old#Flaky")
	if strings.Contains(Summary(second), "failures waived") {
		t.Fatalf("a suite with an unwaived failure reads as waived:\n%s", Summary(second))
	}

	f.waive(run.Results, "legacy:old#Flaky")
	third, err := f.final()
	if err != nil || !third.Success {
		t.Fatalf("the run did not pass on its waivers: %v", err)
	}
	if got := f.received("gate", "change"); len(got) != 2 || got[1] != `tests="" waived="old#Calendar\nold#Flaky"` {
		t.Fatalf("the gate received %q", got)
	}
	legacy, gate := suiteByID(t, third, "legacy"), suiteByID(t, third, "gate")
	if legacy.ReusedFrom != second.ID || gate.ReusedFrom != "" || gate.FailedBefore != second.ID || !gate.WaiversChanged || first.Waivers != nil {
		t.Fatalf("the retry should reuse legacy and run the gate, which may be unstable: %+v, %+v", legacy, gate)
	}
	summary := withoutTimes(Summary(third))
	for _, want := range []string{
		"- Suite legacy: exit 1; passed 1, failed 2, skipped 0; failures waived (reused from run " + second.ID,
		"  - Failed before: in run " + second.ID + " on the same inputs, with other waivers; unstable unless a waiver explains it\n",
		"- Waived failures: 2; not every test passed",
		"  - `legacy` `old#Calendar`: failed 2 of 2 run(s) on base " + run.Commit + "; Issue #77; fails on main since the calendar change\n",
		"  - `legacy` `old#Flaky`: failed 1 of 2 run(s) on base " + run.Commit,
	} {
		if !strings.Contains(summary, want) {
			t.Fatalf("summary lacks %q:\n%s", want, summary)
		}
	}
	if strings.Contains(summary, "Unused waivers") {
		t.Fatalf("used waivers read as unused:\n%s", summary)
	}

	// The next run folds it into one line that still shows the waivers.
	f.print("legacy", "change", results("old#Calendar fail", "old#Flaky pass", "old#Fine pass"))
	fourth, err := f.final()
	if err != nil || len(ReusedSuites(fourth)) != 0 {
		t.Fatalf("a rerun after a green run: %v, reused %v", err, ReusedSuites(fourth))
	}
	report := ReportWithRun(ReportWithRun(nil, third), fourth)
	if want := " verify: pass; 3 suite(s), 1 reused, 2 failure(s) waived\n"; !strings.Contains(string(report), want) {
		t.Fatalf("history lacks %q:\n%s", want, report)
	}
	if want := "- Unused waivers: 1; these tests did not fail in this run\n  - `legacy` `old#Flaky`: "; !strings.Contains(string(report), want) || len(fourth.UsedWaivers()) != 1 {
		t.Fatalf("report lacks %q:\n%s", want, report)
	}

	lines := DescribeWaivers(f.p.Root, f.records, f.waivers)
	if len(lines) != 2 || !strings.HasSuffix(lines[0], "(used by final run "+fourth.ID+")") || !strings.HasSuffix(lines[1], ": the test did not fail)") {
		t.Fatalf("waivers = %q", lines)
	}
}

// A waiver covers one failing test, never a suite that broke (AC-009).
func TestWaiversDoNotCoverBrokenSuites(t *testing.T) {
	waiver := BaselineWaiver{Baseline: BaselineResult{Suite: "legacy", Test: "old#Calendar", Failed: 1, Total: 1}}
	fail := []TestResult{{Name: "old#Calendar", Status: "fail"}}
	for name, tc := range map[string]struct {
		suite SuiteResult
		want  bool
	}{
		"waived":                   {SuiteResult{ID: "legacy", ExitCode: 1, Failed: 1, Tests: fail}, true},
		"incomplete results":       {SuiteResult{ID: "legacy", ExitCode: 1, Failed: 1, Tests: fail, Error: "stdout capture: exceeds"}, false},
		"no failing test":          {SuiteResult{ID: "legacy", ExitCode: 1, Passed: 1, Tests: []TestResult{{Name: "old#Calendar", Status: "pass"}}}, false},
		"exit does not match":      {SuiteResult{ID: "legacy", ExitCode: 0, Failed: 1, Tests: fail}, false},
		"killed":                   {SuiteResult{ID: "legacy", ExitCode: -1, Failed: 1, Tests: fail}, false},
		"stopped early":            {SuiteResult{ID: "legacy", ExitCode: 1, Failed: 1, Tests: fail, StoppedEarly: true}, false},
		"killed by a signal":       {SuiteResult{ID: "legacy", ExitCode: 137, Failed: 1, Tests: fail}, false},
		"same name, another suite": {SuiteResult{ID: "unit", ExitCode: 1, Failed: 1, Tests: fail}, false},
		"unnamed failure":          {SuiteResult{ID: "legacy", ExitCode: 1, Failed: 2, Tests: fail}, false},
		"another failure":          {SuiteResult{ID: "legacy", ExitCode: 1, Failed: 2, Tests: append(slices.Clone(fail), TestResult{Name: "old#New", Status: "fail"})}, false},
	} {
		if got := tc.suite.failuresWaived([]BaselineWaiver{waiver}); got != tc.want {
			t.Errorf("%s: waived = %v, want %v", name, got, tc.want)
		}
	}
}

// A Go package that panics or exits leaves no trace of the tests after that,
// so waiving the failure that ended it would hide them.
func TestStoppedEarlyFindsPackagesThatDidNotFinish(t *testing.T) {
	event := func(action, test, output string) string {
		return fmt.Sprintf("{\"Action\":%q,\"Package\":\"p\",\"Test\":%q,\"Output\":%q}\n", action, test, output)
	}
	for name, tc := range map[string]struct {
		out  string
		want bool
	}{
		"finished":      {event("fail", "TestA", "") + event("output", "", "FAIL\n") + event("output", "", "FAIL\tp\t0.1s\n") + event("fail", "", ""), false},
		"panicked":      {event("output", "TestA", "panic: boom\n") + event("fail", "TestA", "") + event("output", "", "FAIL\tp\t0.1s\n") + event("fail", "", ""), true},
		"printed by it": {event("output", "TestA", "FAIL\n") + event("fail", "TestA", "") + event("fail", "", ""), true},
		"passed":        {event("pass", "TestA", "") + event("pass", "", ""), false},
	} {
		if got := stoppedEarly([]byte(tc.out)); got != tc.want {
			t.Errorf("%s: stopped early = %v", name, got)
		}
	}
}

// A run whose failures are waived says why a broken suite still fails.
func TestFinalRunNamesTheBrokenSuiteBehindAWaiver(t *testing.T) {
	f := newBaselineFixture(t)
	f.print("legacy", "change", results("old#Calendar fail"))
	f.print("legacy", "base", results("old#Calendar fail"))
	f.final()
	run, err := f.baseline(1)
	if err != nil {
		t.Fatal(err)
	}
	f.waive(run.Results, "legacy:old#Calendar")
	f.print("legacy", "change", "exit 137\n"+results("old#Calendar fail"))
	f.records = nil
	r, err := f.final()
	requireRunError(t, r, err, "suite legacy failed (exit 137); waivers do not cover it, because its command was killed or could not run")
	if run, err := f.baseline(1); err == nil || len(run.Skipped) != 1 || !strings.Contains(err.Error(), "no failing test that could be waived: suite legacy broke in final run "+r.ID) {
		t.Fatalf("a broken suite was repeated on the base: %+v, %v", run, err)
	}
}

// Only a failure the base run showed, and only of a test that is not the
// change's own, may be waived (AC-010, AC-011).
func TestWaiverRefusals(t *testing.T) {
	f := newBaselineFixture(t)
	f.policy.Suites = append(f.policy.Suites, Suite{ID: "api", Format: KarateFormat})
	definition := suiteDigests(f.policy)
	result := func(suite, test string, failed, total int) BaselineResult {
		return BaselineResult{Suite: suite, Test: test, Definition: definition[suite], Commit: "base", Failed: failed, Total: total}
	}
	changed, older := result("legacy", "old#Changed", 1, 1), result("legacy", "old#Older", 1, 1)
	changed.Definition, older.Commit = "before", "before"
	seen := []BaselineResult{
		result("legacy", "old#Calendar", 1, 3), result("legacy", "old#Passes", 0, 3), result("legacy", "old#Absent", 0, 0), changed, older,
		result("unit", "fixture#TestValue", 1, 1), result("unit", "fixture#TestTask", 1, 1), result("api", "scenario", 1, 1),
	}
	f.records = []RunRecord{{Task: 2, Stage: "red", Tests: []TestRef{{Suite: "unit", Test: "fixture#TestTask"}}}}
	for _, tc := range []struct{ test, reason, want string }{
		{"legacy:old#Calendar", "known", ""},
		{"legacy:old#Calendar", "  \n ", "needs --reason"},
		{"legacy:old#Calendar", "TBD", "needs --reason"},
		{"old#Calendar", "known", "suite:identity"},
		{"other:old#Calendar", "known", "no suite other"},
		{"legacy:old#Unseen", "known", "has no baseline record"},
		{"legacy:old#Passes", "known", "it failed 0 of 3 run(s) on base"},
		{"legacy:old#Absent", "known", "it did not run on base"},
		{"legacy:old#Older", "known", "is from before, but the change's base is now base"},
		{"legacy:old#Changed", "known", "suite legacy changed since the baseline record"},
		{"unit:fixture#TestValue", "known", "mapped to AC-001"},
		{"unit:fixture#TestTask", "known", "Task 2 registered it"},
		{"api:scenario", "known", "Karate scenarios belong to the change"},
	} {
		w, err := NewBaselineWaiver(f.contract(), f.policy, f.records, f.mapped, seen, "base", tc.test, "77", tc.reason)
		if tc.want == "" {
			if err != nil || w.Baseline != seen[0] || w.Issue != "77" || w.At.IsZero() {
				t.Errorf("%s: %+v, %v", tc.test, w, err)
			}
		} else if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s (%q): %v, want %q", tc.test, tc.reason, err, tc.want)
		}
	}
	legacy := f.contract()
	legacy.native = nil
	legacy.Cases = []Case{{ID: "TC-001", Task: 1, Criterion: "AC-001", Suite: "legacy", Test: "old#Calendar"}}
	if _, err := NewBaselineWaiver(legacy, f.policy, nil, nil, seen, "base", "legacy:old#Calendar", "77", "known"); err == nil || !strings.Contains(err.Error(), "the plan maps it to AC-001") {
		t.Errorf("a planned test was waived: %v", err)
	}
}

// A waiver holds until its suite's definition changes or its test becomes the
// change's own; a receipt that passed on one that no longer holds is void.
func TestWaiversStayInForceOnlyForTheSameSuiteAndTest(t *testing.T) {
	f := newBaselineFixture(t)
	f.print("legacy", "change", results("old#Calendar fail"))
	f.print("legacy", "base", results("old#Calendar fail"))
	f.final()
	run, err := f.baseline(1)
	if err != nil {
		t.Fatal(err)
	}
	f.waive(run.Results, "legacy:old#Calendar")
	passed, err := f.final()
	if err != nil {
		t.Fatal(err)
	}
	check := func(mapping []AcceptanceEntry) error {
		return passed.checkWaivers(waiversInForce(f.contract(), f.policy, f.records, mapping, f.waivers))
	}
	if err := check(f.mapped); err != nil {
		t.Fatal(err)
	}
	// verify-pass's note that the Issue was open is not part of the waiver.
	f.waivers[0].IssueOpenAt = time.Now()
	if err := check(f.mapped); err != nil || !passed.Uses(f.waivers[0]) {
		t.Fatalf("the open Issue's note voided the waiver: %v", err)
	}
	own := append(slices.Clone(f.mapped), AcceptanceEntry{Criterion: "AC-001", Suite: "legacy", Test: "old#Calendar"})
	if err := check(own); err == nil || !strings.Contains(err.Error(), "no longer holds") {
		t.Fatalf("a mapped test stayed waived: %v", err)
	}

	// New commits on the target branch, and a base moved onto them, do not
	// void it.
	fixtureGit(t, f.p, "switch", "-q", "main")
	put(t, f.p.Root, "later.txt", "later\n")
	fixtureGit(t, f.p, "add", "later.txt")
	fixtureGit(t, f.p, "commit", "-qm", "later")
	fixtureGit(t, f.p, "switch", "-q", "change")
	fixtureGit(t, f.p, "merge", "-q", "--no-edit", "main")
	if r, err := f.final(); err != nil || len(r.UsedWaivers()) != 1 {
		t.Fatalf("merging the target branch voided the waiver: %v", err)
	}

	// Recording the waiver again makes the old receipt void, and the retry
	// reuses what it passed.
	f.waivers = AddWaiver(f.waivers, BaselineWaiver{Baseline: f.waivers[0].Baseline, Issue: "78", Reason: "known", At: time.Now()})
	before, _ := Latest(f.records, 0, "verify")
	if len(f.waivers) != 1 || before.checkWaivers(f.waivers) == nil {
		t.Fatalf("the replaced waiver still holds: %+v", f.waivers)
	}
	if r, err := f.final(); err != nil || len(ReusedSuites(r)) != 3 || r.UsedWaivers()[0].Issue != "78" {
		t.Fatalf("the run on the new waiver: %v, reused %v", err, ReusedSuites(r))
	}

	// Withdrawn, its failure fails the run again, and no suite that was told
	// to leave the test out is reused.
	kept := f.waivers
	f.waivers = nil
	if r, err := f.final(); err == nil || len(ReusedSuites(r)) != 0 {
		t.Fatalf("a run without the waiver passed or reused: %v", ReusedSuites(r))
	}
	f.waivers = kept

	f.setPolicy(func(p *Policy) { p.Suites[1].TimeoutSeconds = 21 })
	if r, err := f.final(); err == nil || len(r.Waivers) != 0 {
		t.Fatalf("a changed suite definition kept the waiver: %+v", r.Waivers)
	}
	if lines := DescribeWaivers(f.p.Root, f.records, f.waivers); len(lines) != 1 || !strings.HasSuffix(lines[0], "(void: the suite's definition changed)") {
		t.Fatalf("waivers = %q", lines)
	}
	f.setPolicy(nil)
	if lines := DescribeWaivers(f.p.Root, f.records, f.waivers); !strings.HasSuffix(lines[0], "(not part of the latest final run)") {
		t.Fatalf("waivers = %q", lines)
	}
	put(t, f.p.Root, PolicyPath, "schema: unknown\n")
	if lines := DescribeWaivers(f.p.Root, f.records, f.waivers); !strings.Contains(lines[0], "does not load") {
		t.Fatalf("waivers = %q", lines)
	}
}

// Everything that could pass something else off as an old failure stops the
// baseline run before it records anything (AC-010).
func TestBaselineRunRefusals(t *testing.T) {
	f := newBaselineFixture(t)
	refuse := func(want string) {
		t.Helper()
		if run, err := f.baseline(1); err == nil || !strings.Contains(err.Error(), want) || len(run.Results) != 0 {
			t.Fatalf("baseline run: %v, results %v; want %q", err, run.Results, want)
		}
	}
	refuse("run mulix verify first")
	f.records = []RunRecord{{ID: "pending-x", Stage: "verify"}}
	refuse("no finished final run")
	f.records = nil
	f.print("legacy", "change", results("old#Calendar pass"))
	if _, err := f.final(); err != nil {
		t.Fatal(err)
	}
	refuse("no failing test")
	f.print("legacy", "change", results("old#Calendar fail"))
	f.print("legacy", "base", results("old#Calendar fail"))
	f.final()
	for _, repeat := range []int{0, MaxBaselineRepeat + 1} {
		if _, err := f.baseline(repeat); err == nil || !strings.Contains(err.Error(), "1..20") {
			t.Fatalf("--repeat %d: %v", repeat, err)
		}
	}

	checkout := f.checkout
	f.checkout = t.TempDir()
	refuse("not a worktree of this repository")
	f.checkout = f.p.Root
	refuse("not at the change's base commit")
	f.checkout = checkout
	put(t, checkout, "left.txt", "left over\n")
	refuse("uncommitted changes: left.txt")
	if err := os.Remove(filepath.Join(checkout, "left.txt")); err != nil {
		t.Fatal(err)
	}
	// Installed dependencies are ignored files.
	put(t, checkout, "ignored/dependency.txt", "installed\n")
	if run, err := f.baseline(1); err != nil || counts(run.Results) != "legacy:old#Calendar 1/1" {
		t.Fatalf("baseline run: %v, %v", run.Results, err)
	}

	// A suite that gives no usable result shows nothing.
	f.print("legacy", "base", "exit 0\n"+results("old#Calendar fail"))
	if run, err := f.baseline(2); err != nil || len(run.Results) != 0 || len(run.Unusable) != 1 || !strings.Contains(run.Unusable[0], "2 of 2 run(s): exit 0 does not match 1 failed test(s)") {
		t.Fatalf("baseline run: %+v, %v", run, err)
	}
	// Running none of the named tests shows they are not there.
	f.print("legacy", "base", "exit 0\n")
	if run, err := f.baseline(1); err != nil || counts(run.Results) != "legacy:old#Calendar 0/0" {
		t.Fatalf("baseline run: %+v, %v", run, err)
	}
	// Unless the command did not work, as without its dependencies.
	f.print("legacy", "base", "exit 127\n")
	if run, err := f.baseline(1); err != nil || len(run.Results) != 0 || len(run.Unusable) != 1 || !strings.Contains(run.Unusable[0], "(exit 127)") {
		t.Fatalf("baseline run: %+v, %v", run, err)
	}

	exe, _ := os.Executable()
	f.setPolicy(func(p *Policy) {
		p.Preflight = &Preflight{Command: []string{exe, "-test.run=^TestQualityProcess$", "--", "fail"}, CWD: "."}
	})
	refuse("the environment is not ready")
	f.setPolicy(func(p *Policy) { p.Base = "" })
	refuse("declares no base")
	f.setPolicy(func(p *Policy) { p.Suites[1].TimeoutSeconds = 21 })
	refuse("suite legacy changed since final run")

	f.setPolicy(nil)
	f.records = []RunRecord{{ID: "karate", Stage: "verify", Suites: []SuiteResult{{ID: "api", Format: KarateFormat, Failed: 1, Tests: []TestResult{{Name: "s", Status: "fail"}}}}}}
	if run, err := f.baseline(1); err == nil || len(run.Skipped) != 1 || !strings.Contains(err.Error(), "suite api: Karate scenarios belong to the change") {
		t.Fatalf("a Karate scenario was not named: %+v, %v", run, err)
	}
}

// A test run that leaves files in the checkout makes its own result doubtful.
func TestBaselineRunRefusesACheckoutItsSuitesChange(t *testing.T) {
	f := newBaselineFixture(t)
	f.print("legacy", "change", results("old#Calendar fail"))
	f.print("legacy", "base", results("old#Calendar fail"))
	f.final()
	f.t.Setenv("MULIX_QUALITY_LITTER", "litter.txt")
	if run, err := f.baseline(1); err == nil || !strings.Contains(err.Error(), "nothing was recorded") {
		t.Fatalf("baseline run in a changed checkout: %+v, %v", run, err)
	}
}

func TestSuiteEnvHandsOnWaivedTests(t *testing.T) {
	waive := func(suite, test string) BaselineWaiver {
		return BaselineWaiver{Baseline: BaselineResult{Suite: suite, Test: test}}
	}
	c := Contract{waivers: []BaselineWaiver{waive("web", "b"), waive("unit", "a"), waive("unit", "b")}}
	env, err := suiteEnv([]string{"PATH=/bin", WaivedTestsEnv + "=stale"}, c, Suite{ID: "unit"}, 0, "verify")
	if err != nil || !slices.Equal(env, []string{"PATH=/bin", WaivedTestsEnv + "=a\nb"}) {
		t.Fatalf("env = %q, %v", env, err)
	}
	c.waivers = append(c.waivers, waive("unit", "two\nlines"))
	if _, err := suiteEnv(nil, c, Suite{ID: "unit"}, 0, "verify"); err == nil || !strings.Contains(err.Error(), "spans lines") {
		t.Fatalf("a multiline identity was handed on: %v", err)
	}
	if env, err := suiteEnv([]string{WaivedTestsEnv + "=stale"}, c, Suite{ID: "unit"}, 1, "green"); err != nil || !slices.Equal(env, []string{TestsEnv + "="}) {
		t.Fatalf("a task run received %q, %v", env, err)
	}
}

func TestWaiverNamesItsIssue(t *testing.T) {
	for issue, want := range map[string]string{"77": "Issue #77", "docs/flaky.md": "Issue docs/flaky.md"} {
		if got := (BaselineWaiver{Issue: issue}).IssueRef(); got != want {
			t.Errorf("%s reads %q, want %q", issue, got, want)
		}
	}
}
