package quality

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// order returns the order in which the suites started (+) and ended (-) since
// the last call.
func (f *baselineFixture) order() string {
	f.t.Helper()
	path := filepath.Join(f.dir, "order")
	data, _ := os.ReadFile(path)
	_ = os.Remove(path)
	return strings.TrimSpace(string(data))
}

// The fixture's value_test.go is the same as on the base; value.go is the
// change's.
const (
	untouched = "value_test.go::old"
	touched   = "value.go::new"
)

// A suite whose failing tests are not the change's runs once more before the
// next suite starts. When it passes then, the run passes and the report calls
// the suite unstable (AC-001, AC-005).
func TestAFailedSuiteRunsAgainInTheSameRun(t *testing.T) {
	f := newBaselineFixture(t)
	f.print("legacy", "change", results(untouched+" fail", "value_test.go#other fail", "old#Fine pass"), results(untouched+" pass", "value_test.go#other pass", "old#Fine pass"))
	run, err := f.final()
	if err != nil || !run.Success {
		t.Fatalf("the run failed: %v", err)
	}
	if got, want := f.order(), "+unit -unit +legacy -legacy +legacy -legacy +gate -gate"; got != want {
		t.Fatalf("order = %q, want %q", got, want)
	}
	legacy := suiteByID(t, run, "legacy")
	first := legacy.FirstAttempt
	if legacy.Failed != 0 || legacy.Passed != 3 || legacy.Rerun != "" || first == nil ||
		!slices.Equal(first.Failed, []string{"value_test.go#other", untouched}) || first.Seconds < 0.1 ||
		!fullSHA256.MatchString(first.StdoutDigest) || first.StdoutDigest == legacy.StdoutDigest {
		t.Fatalf("legacy = %+v, first attempt %+v", legacy, first)
	}
	const unstable = "`value_test.go#other`, `" + untouched + "` failed, then passed when the suite ran again in the same run"
	report := string(ReportWithRun(nil, run))
	if want := "  - Unstable: " + unstable + "\n"; !strings.Contains(report, want) {
		t.Fatalf("report lacks %q:\n%s", want, report)
	}
	if got := UnstableSuites(run); !slices.Equal(got, []string{"suite `legacy`: " + unstable}) {
		t.Fatalf("unstable suites = %q", got)
	}
	next := string(ReportWithRun([]byte(report), reportRun("next", true)))
	if want := ": pass; 3 suite(s); unstable: legacy\n"; !strings.Contains(next, want) {
		t.Fatalf("history lacks %q:\n%s", want, next)
	}
}

// A failure that may be the change's own, or that mulix cannot place, stands
// without another attempt, and the report says why (AC-002, AC-003, AC-005).
func TestAFailureThatMayBeTheChangesStands(t *testing.T) {
	for _, tc := range []struct {
		name, first, why string
		prepare          func(f *baselineFixture)
	}{
		{name: "mapped to a criterion", first: results(untouched + " fail"), why: "`" + untouched + "`: it is mapped to AC-001",
			prepare: func(f *baselineFixture) {
				f.mapped = append(f.mapped, AcceptanceEntry{Criterion: "AC-001", Suite: "legacy", Test: untouched})
			}},
		{name: "in a file the change committed", first: results(untouched+" fail", touched+" fail"), why: "`" + touched + "`: the change touched value.go"},
		{name: "in a file edited since", first: results(untouched + " fail"), why: "`" + untouched + "`: the change touched value_test.go",
			prepare: func(f *baselineFixture) {
				data, _ := os.ReadFile(filepath.Join(f.p.Root, "value_test.go"))
				put(f.t, f.p.Root, "value_test.go", string(data)+"\n// edited\n")
			}},
		{name: "in a new file", first: results("new_test.py::test_it fail"), why: "`new_test.py::test_it`: the change touched new_test.py",
			prepare: func(f *baselineFixture) { put(f.t, f.p.Root, "new_test.py", "") }},
		{name: "with a name that tells no file", first: results(untouched+" fail", "old#Calendar fail"), why: "`old#Calendar`: its name does not tell mulix which file holds it"},
		{name: "without a base", first: results(untouched + " fail"), why: PolicyPath + " declares no base",
			prepare: func(f *baselineFixture) { f.setPolicy(func(p *Policy) { p.Base = "" }) }},
		{name: "with a base this clone lacks", first: results(untouched + " fail"), why: `quality policy base "origin/main" is not a commit in this repository`,
			prepare: func(f *baselineFixture) { f.setPolicy(func(p *Policy) { p.Base = "origin/main" }) }},
		{name: "on a branch without changes", first: results(untouched + " fail"), why: "the change touched nothing since it left the target branch",
			prepare: func(f *baselineFixture) { fixtureGit(f.t, f.p, "branch", "-f", "main", "HEAD") }},
		{name: "in a suite that broke", first: "exit 3\n" + results(untouched+" pass"), why: "it gave no complete result: exit 3 does not match 0 failed test(s)"},
		{name: "in a suite without results", first: "exit 1\n", why: "it gave no complete result"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newBaselineFixture(t)
			if tc.prepare != nil {
				tc.prepare(f)
			}
			f.print("legacy", "change", tc.first, results(untouched+" pass", touched+" pass", "old#Calendar pass"))
			run, err := f.final()
			requireRunError(t, run, err, "legacy")
			legacy := suiteByID(t, run, "legacy")
			if got := f.received("legacy", "change"); len(got) != 1 {
				t.Fatalf("the suite ran %d times", len(got))
			}
			if !strings.HasPrefix(legacy.Rerun, "none: "+tc.why) || legacy.FirstAttempt != nil {
				t.Fatalf("rerun = %q, want why %q", legacy.Rerun, tc.why)
			}
			summary := Summary(run)
			if !strings.Contains(summary, "  - Rerun: "+legacy.Rerun+"\n") || strings.Contains(summary, "Unstable") {
				t.Fatalf("summary does not say why the failure stands:\n%s", summary)
			}
			if next := string(ReportWithRun([]byte(summary), reportRun("next", true))); !strings.Contains(next, "; failed: legacy\n") || strings.Contains(next, "Rerun: ") {
				t.Fatalf("history = %s", next)
			}
		})
	}
}

// A suite that does not pass its second attempt, with every test that failed
// before, keeps its first result. There is no third (AC-004).
func TestASecondFailureStands(t *testing.T) {
	first := results(untouched+" fail", "old#Fine pass")
	for _, tc := range []struct{ name, second, why string }{
		{"fails again", first, "failed again: `" + untouched + "`"},
		{"fails elsewhere", results(untouched+" pass", "old#Fine fail"), "failed again: `old#Fine`"},
		{"skips the test", results(untouched+" skip", "old#Fine pass"), "`" + untouched + "` did not run the second time"},
		{"loses the test", results("old#Fine pass"), "`" + untouched + "` did not run the second time"},
		{"breaks", "exit 3\n" + results(untouched+" pass"), "gave no complete result: exit 3 does not match 0 failed test(s)"},
		{"prints nonsense", "PASS\n", "gave no complete result: invalid test JSON"},
		{"does not finish", "exit 137\n" + results(untouched+" pass"), "did not finish: killed (exit 137 is signal 9)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if runtime.GOOS == "windows" && strings.Contains(tc.second, "137") {
				t.Skip("Windows does not report signals")
			}
			f := newBaselineFixture(t)
			f.print("legacy", "change", first, tc.second, results(untouched+" pass", "old#Fine pass"))
			run, err := f.final()
			requireRunError(t, run, err, "suite legacy failed (exit 1)")
			legacy := suiteByID(t, run, "legacy")
			if got := f.received("legacy", "change"); len(got) != 2 {
				t.Fatalf("the suite ran %d times", len(got))
			}
			if !strings.HasPrefix(legacy.Rerun, tc.why) || legacy.FirstAttempt != nil || run.Incomplete || !slices.Equal(legacy.unwaived(nil), []string{untouched}) {
				t.Fatalf("legacy = %+v, want its first result and rerun %q", legacy, tc.why)
			}
			if summary := Summary(run); !strings.Contains(summary, "  - Rerun: "+tc.why) || strings.Contains(summary, "Unstable") {
				t.Fatalf("summary:\n%s", summary)
			}
			if got := UnstableSuites(run); len(got) != 0 {
				t.Fatalf("a failed suite counts as unstable: %q", got)
			}
		})
	}
}

// Only failures without a waiver call for another attempt or rule it out, and
// only they have to pass in it (AC-001, AC-002).
func TestARerunLeavesWaivedFailuresAlone(t *testing.T) {
	f := newBaselineFixture(t)
	f.print("legacy", "change", results(touched+" fail"))
	if _, err := f.final(); err == nil {
		t.Fatal("the failure passed without a waiver")
	}
	f.print("legacy", "base", results(touched+" fail"))
	seen, err := f.baseline(1)
	if err != nil {
		t.Fatal(err)
	}
	f.waive(seen.Results, "legacy:"+touched)
	f.last = nil
	f.received("legacy", "change")

	f.print("legacy", "change", results(touched+" fail", untouched+" fail"), results(touched+" fail", untouched+" pass"))
	run, err := f.final()
	legacy := suiteByID(t, run, "legacy")
	if err != nil || legacy.FirstAttempt == nil || !slices.Equal(legacy.FirstAttempt.Failed, []string{untouched}) || !legacy.failuresWaived(run.Waivers) {
		t.Fatalf("run = %v, legacy = %+v", err, legacy)
	}
	f.received("legacy", "change")
	f.last = nil
	if run, err = f.final(); err != nil || suiteByID(t, run, "legacy").FirstAttempt != nil || len(f.received("legacy", "change")) != 1 {
		t.Fatalf("a suite that passes with its waivers ran again: %v", err)
	}

	// A failure waived since does not make its suite unstable (AC-005).
	f.failures = []SuiteFailure{{Suite: "legacy", Source: run.Snapshot.Source, Run: "one", Definition: suiteByID(t, run, "legacy").Definition, Failed: []string{touched}}}
	if run, err = f.final(); err != nil || len(UnstableSuites(run)) != 0 {
		t.Fatalf("run = %v, unstable suites = %q", err, UnstableSuites(run))
	}
	// One that contract 12 recorded names no test, waiver or definition.
	f.last, f.failures = nil, []SuiteFailure{{Suite: "legacy", Source: run.Snapshot.Source, Run: "one"}}
	if run, err = f.final(); err != nil || !slices.Equal(UnstableSuites(run), []string{"suite `legacy`: failed in run one on the same content"}) {
		t.Fatalf("run = %v, unstable suites = %q", err, UnstableSuites(run))
	}
}

// A suite stays unstable on the content it failed on, whether a later run
// reuses its result or it passes afresh (AC-005).
func TestReuseKeepsASuiteUnstable(t *testing.T) {
	f := newBaselineFixture(t)
	f.print("legacy", "change", results(untouched+" fail"), results(untouched+" pass"))
	f.print("gate", "change", results("gate#Coverage fail"), results("gate#Coverage pass"), results("gate#Coverage fail"))
	first, err := f.final()
	requireRunError(t, first, err, "suite gate failed")
	second, err := f.final()
	if err != nil {
		t.Fatal(err)
	}
	legacy, gate := suiteByID(t, second, "legacy"), suiteByID(t, second, "gate")
	if legacy.ReusedFrom != first.ID || legacy.FirstAttempt == nil || gate.FailedBefore != first.ID {
		t.Fatalf("legacy = %+v, gate = %+v", legacy, gate)
	}
	const again = "suite `legacy`: `" + untouched + "` failed, then passed when the suite ran again in the same run"
	if got := UnstableSuites(second); !slices.Equal(got, []string{again, "suite `gate`: failed in run " + first.ID + " on the same content"}) {
		t.Fatalf("unstable suites = %q", got)
	}
	if next := string(ReportWithRun(ReportWithRun(nil, second), reportRun("next", true))); !strings.Contains(next, ": pass; 3 suite(s), 2 reused; unstable: legacy (earlier), gate\n") {
		t.Fatalf("history = %s", next)
	}

	// The mark of an earlier run's failure outlives reuse too. What was reused
	// already runs afresh, and passes.
	mark := "failed in run " + first.ID + " on the same content"
	legacyMark, gateMark := "suite `legacy`: "+mark, "suite `gate`: "+mark
	marked := []string{legacyMark + " and passed since", gateMark + " and passed since"}
	retried := second
	retried.Success = false
	f.last = &retried
	third, err := f.final()
	if err != nil || suiteByID(t, third, "legacy").ReusedFrom != "" || suiteByID(t, third, "gate").ReusedFrom != second.ID || !slices.Equal(UnstableSuites(third), []string{legacyMark + " and passed since", gateMark}) {
		t.Fatalf("run = %v, unstable suites = %q", err, UnstableSuites(third))
	}

	if next := string(ReportWithRun(ReportWithRun(nil, third), reportRun("next", true))); !strings.Contains(next, "; unstable: legacy (earlier), gate (earlier)\n") {
		t.Fatalf("history = %s", next)
	}

	// So does it outlive a run after a green one, one that ended before any
	// suite ran, and one that takes nothing.
	f.print("gate", "change", results("gate#Coverage pass"))
	for _, last := range []*RunRecord{f.last, {ID: "pending-1", Error: "execution started but has not completed"}} {
		f.last = last
		if run, err := f.final(); err != nil || len(ReusedSuites(run)) != 0 || !slices.Equal(UnstableSuites(run), marked) {
			t.Fatalf("run = %v, unstable suites = %q", err, UnstableSuites(run))
		}
	}
	fresh, err := Run(t.Context(), f.p, f.contract().ForFinal(f.mapped), t.TempDir(), RunOptions{Previous: &first, Fresh: true})
	if err != nil || len(ReusedSuites(fresh)) != 0 || !slices.Equal(UnstableSuites(fresh), []string{legacyMark + " and passed since", gateMark}) {
		t.Fatalf("run = %v, unstable suites = %q", err, UnstableSuites(fresh))
	}

	// Another definition of the suite, or other content, is another matter.
	f.setPolicy(func(p *Policy) { p.Suites[1].TimeoutSeconds++ })
	if redefined, err := f.final(); err != nil || !slices.Equal(UnstableSuites(redefined), marked[1:]) {
		t.Fatalf("run = %v, unstable suites = %q", err, UnstableSuites(redefined))
	}
	put(t, f.p.Root, "value.go", exactValueImplementation+"\n// changed again\n")
	if changed, err := f.final(); err != nil || len(UnstableSuites(changed)) != 0 {
		t.Fatalf("run = %v, unstable suites = %q", err, UnstableSuites(changed))
	}
}

// What a contract-12 mulix recorded keeps counting: a retry reuses the suite
// that now passes on a waiver and leaves the owed one out (AC-013).
func TestRecordsOfTheContractBeforeKeepCounting(t *testing.T) {
	f := newBaselineFixture(t)
	f.setPolicy(func(p *Policy) {
		p.Suites[2].Preflight = &Preflight{Command: []string{"stack-up"}, CWD: ".", TimeoutSeconds: 5}
	})
	gate, _ := f.policy.suite("gate")
	final := func(previous *RunRecord) (RunRecord, error) {
		c := f.contract().ForFinal(f.mapped).WithWaivers(f.mapped, f.waivers)
		c.owed = []OwedSuite{{Suite: gate.ID, Definition: owedDefinition(gate), Reason: "no stack here", Preflight: "exited 3"}}
		return Run(t.Context(), f.p, c, t.TempDir(), RunOptions{Previous: previous})
	}
	f.print("legacy", "change", results("old#Calendar fail"))
	failed, err := final(nil)
	requireRunError(t, failed, err, "suite legacy failed")
	f.last = &failed
	f.print("legacy", "base", results("old#Calendar fail"))
	seen, err := f.baseline(1)
	if err != nil {
		t.Fatal(err)
	}
	f.waive(seen.Results, "legacy:old#Calendar")

	// A record of contract 12 lacks what contract 13 adds.
	data, err := yaml.Marshal(failed)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := yaml.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	for _, s := range raw["suites"].([]any) {
		delete(s.(map[string]any), "rerun")
	}
	if data, err = yaml.Marshal(raw); err != nil {
		t.Fatal(err)
	}
	var before RunRecord
	if err := decodeStrict(data, &before); err != nil || suiteByID(t, before, "legacy").Rerun != "" {
		t.Fatalf("record = %+v, %v", before, err)
	}
	run, err := final(&before)
	if err != nil || !slices.Equal(ReusedSuites(run), []string{"unit", "legacy"}) || len(run.UsedWaivers()) != 1 || suiteByID(t, run, "gate").Owed == nil {
		t.Fatalf("run = %v, reused %q", err, ReusedSuites(run))
	}
}

// The names of tests tell their files (AC-002, AC-003).
func TestTestNamesTellTheirFiles(t *testing.T) {
	root := t.TempDir()
	put(t, root, "go.mod", "module example.org/app // the app\n")
	put(t, root, "tools/go.mod", "module \"example.org/tools\"\n")
	put(t, root, "plain/readme", "no module here")
	work := changeFiles{root: root, all: []string{
		"value_test.go", "value.go", "store/save_test.go", "store/open_test.go", "store/save.go", "tools/gen/gen_test.go",
		"tests/test_a.py", "web/src/a.spec.ts", "src/a.spec.ts", "web/src/b.spec.ts",
		"core/src/test/java/com/shop/PriceTest.java", "core/src/test/resources/com/shop/PriceTest.sql", "api/src/test/java/com/shop/PriceTest.java", "PriceTest.java", "ruff.toml",
	}}
	for _, tc := range []struct {
		format, cwd, test string
		want              []string
	}{
		{"json", ".", "tests/test_a.py::test_b[x#1]", []string{"tests/test_a.py"}},
		{"json", ".", "tests/test_a.py::TestA::test_b", []string{"tests/test_a.py"}},
		{"json", ".", "src/a.spec.ts#shows a::b", []string{"src/a.spec.ts"}},
		{"json", "web", "src/b.spec.ts#shows", []string{"web/src/b.spec.ts"}},
		{"json", "web", "web/src/b.spec.ts#shows", []string{"web/src/b.spec.ts"}},
		{"json", "web", "src/a.spec.ts#shows", []string{"src/a.spec.ts", "web/src/a.spec.ts"}},
		{"json", ".", "./tests/test_a.py::test_b", []string{"tests/test_a.py"}},
		{"json", ".", "com.shop.PriceTest#rounds", []string{"api/src/test/java/com/shop/PriceTest.java", "core/src/test/java/com/shop/PriceTest.java", "core/src/test/resources/com/shop/PriceTest.sql"}},
		{"json", ".", "com.shop.PriceTest$Nested#rounds(int)[1]", []string{"api/src/test/java/com/shop/PriceTest.java", "core/src/test/java/com/shop/PriceTest.java", "core/src/test/resources/com/shop/PriceTest.sql"}},
		{"json", ".", "PriceTest#rounds", nil},
		{"json", ".", "tests/gone.py::test_b", nil},
		{"json", ".", "../tests/test_a.py::test_b", nil},
		{"json", ".", "tests::test_b", nil},
		{"json", ".", "ruff", nil},
		{"json", ".", "tests/test_a.py", nil},
		{"json", ".", "", nil},
		{"go-json", ".", "example.org/app#TestValue/zero", []string{"value_test.go"}},
		{"go-json", ".", "example.org/app/store#TestSave", []string{"store/save_test.go", "store/open_test.go"}},
		{"go-json", "store", "example.org/app/store#TestSave", []string{"store/save_test.go", "store/open_test.go"}},
		{"go-json", "tools", "example.org/tools/gen#TestGen", []string{"tools/gen/gen_test.go"}},
		{"go-json", ".", "example.org/application#TestValue", nil},
		{"go-json", ".", "example.org/app/gone#TestValue", nil},
		{"go-json", "tools", "example.org/app#TestValue", nil},
	} {
		got := work.holding(Suite{Format: tc.format, CWD: tc.cwd}, tc.test)
		slices.Sort(got)
		slices.Sort(tc.want)
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s in %s: %q is in %q, want %q", tc.format, tc.cwd, tc.test, got, tc.want)
		}
	}
	if got := (changeFiles{root: t.TempDir(), all: []string{"value_test.go"}}).holding(Suite{Format: "go-json", CWD: "."}, "example.org/app#TestValue"); got != nil {
		t.Errorf("without a go.mod the test is in %q", got)
	}
}

// Go names packages, not files: any test file the change touched in the
// package may hold the failure (AC-002).
func TestAChangedGoTestFileMakesItsPackageTheChanges(t *testing.T) {
	work := changeFiles{root: t.TempDir(), all: []string{"store/open_test.go", "store/save_test.go"}, changed: []string{"store/save_test.go"}}
	put(t, work.root, "go.mod", "module example.org/app\n")
	s := Suite{ID: "unit", Format: "go-json", CWD: "."}
	failed := SuiteResult{ID: "unit", Format: "go-json", ExitCode: 1, Failed: 1, Tests: []TestResult{{Name: "example.org/app/store#TestOpen", Status: "fail"}}}
	if got := work.standing(Contract{}, s, failed); got != "`example.org/app/store#TestOpen`: the change touched store/save_test.go" {
		t.Fatalf("standing = %q", got)
	}
	work.changed = []string{"store/open.go"} // no test file
	if got := work.standing(Contract{}, s, failed); got != "" {
		t.Fatalf("standing = %q, want another attempt", got)
	}
	failed.StoppedEarly = true
	if got := work.standing(Contract{}, s, failed); !strings.HasPrefix(got, "it gave no complete result: a test package stopped before it ran every test") {
		t.Fatalf("standing = %q", got)
	}
	karate := SuiteResult{ID: "karate", Format: KarateFormat, ExitCode: 1, Failed: 1, Tests: []TestResult{{Name: "a.feature#x", Status: "fail"}}}
	s = Suite{ID: "karate", Format: KarateFormat}
	if got := work.standing(Contract{version: &contractVersion{policy: Policy{Suites: []Suite{s}}}}, s, karate); !strings.Contains(got, "Karate scenarios belong to the change") {
		t.Fatalf("standing = %q", got)
	}
}

// Waivers, owed suites and reuse are bound to a suite's definition: what a
// contract-12 mulix recorded keeps counting (AC-013).
func TestSuiteDefinitionsKeepTheirDigest(t *testing.T) {
	s := Suite{ID: "web", Command: []string{"node", "test.mjs"}, CWD: "web", Format: "json", TimeoutSeconds: 900, Impact: &Impact{Paths: []string{"web/**"}}}
	if got := suiteDigest(s); got != "d77e46e5f980b1c914aee848057429d18e9a2bff9d11c2cf8299e7f9a12441bc" {
		t.Fatalf("digest = %s", got)
	}
}

// A test file the change deleted may have held what the others of its package
// rely on (AC-002).
func TestADeletedGoTestFileCountsAsChanged(t *testing.T) {
	f := newBaselineFixture(t)
	fixtureGit(t, f.p, "rm", "-q", "value_test.go")
	put(t, f.p.Root, "other_test.go", "package fixture\n")
	fixtureGit(t, f.p, "add", "-A")
	fixtureGit(t, f.p, "commit", "-qm", "delete a test file")
	files := readChangeFiles(t.Context(), f.p, f.policy)
	failed := SuiteResult{ExitCode: 1, Failed: 1, Tests: []TestResult{{Name: "fixture#TestOther", Status: "fail"}}}
	fixtureGit(t, f.p, "rm", "-q", "other_test.go")
	if got := files.standing(Contract{}, Suite{ID: "unit", Format: "go-json", CWD: "."}, failed); !strings.HasPrefix(got, "`fixture#TestOther`: the change touched ") || !slices.Contains(files.holding(Suite{Format: "go-json", CWD: "."}, "fixture#TestOther"), "value_test.go") {
		t.Fatalf("standing = %q", got)
	}
}

// How long a test took differs from run to run, and whether a suite runs again
// or passes does not hang on it (AC-040).
func TestTimingsDecideNothing(t *testing.T) {
	timed := func(seconds string, lines ...string) string {
		return strings.ReplaceAll(results(lines...), "}\n", `,"seconds":`+seconds+"}\n")
	}
	f := newBaselineFixture(t)
	f.print("legacy", "change", timed("1.5", untouched+" fail", "old#Fine pass"), timed("0.25", untouched+" pass", "old#Fine pass"))
	run, err := f.final()
	if err != nil || !run.Success {
		t.Fatalf("the run failed: %v", err)
	}
	legacy := suiteByID(t, run, "legacy")
	if legacy.FirstAttempt == nil || !slices.Equal(legacy.FirstAttempt.Failed, []string{untouched}) || !slices.Equal(legacy.Tests, []TestResult{{Name: "old#Fine", Status: "pass"}, {Name: untouched, Status: "pass"}}) {
		t.Fatalf("legacy = %+v", legacy)
	}
}
