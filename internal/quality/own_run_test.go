package quality

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

// queueFixture is a change of a project with a merge queue. unit runs whole
// for every change; the change maps one test of legacy to AC-002 and none of
// gate.
func queueFixture(t *testing.T) *baselineFixture {
	t.Helper()
	setCores(t, 8, 0)
	f := newBaselineFixture(t)
	spec, err := ReadProjectFile(f.p.Root, f.p.SpecPath)
	if err != nil {
		t.Fatal(err)
	}
	put(t, f.p.Root, f.p.SpecPath, strings.Replace(string(spec), "- **AC-001** (US 1) The requested value is returned unchanged.\n", "- **AC-001** (US 1) The requested value is returned unchanged.\n- **AC-002** (US 1) It is kept.\n", 1))
	put(t, f.p.Root, f.p.TasksDir+"/01-value.md", taskCardFixture("value: the requested value comes back unchanged", "- [ ] AC-001 The requested value is returned unchanged.\n- [ ] AC-002 It is kept.\n"))
	f.sharded(3, "legacy")
	f.policy.Queue, f.policy.Suites[0].EveryChange = true, true
	f.repolicy()
	f.script("legacy", "a.py b.py", "a.py: a.py::mine pass", "a.py: a.py::other pass", "b.py: b.py::one pass")
	f.mapped = append(f.mapped, AcceptanceEntry{Criterion: "AC-002", Suite: "legacy", Test: "a.py::mine"})
	return f
}

// repolicy writes the fixture's policy as it is now.
func (f *baselineFixture) repolicy() {
	f.t.Helper()
	policy := f.policy
	f.setPolicy(func(p *Policy) { *p = policy })
}

// Under a merge queue the change's own final run runs whole only what every
// change runs, and of the others the tests its mapping names; the names come
// in the same file as a shard's (AC-010). The record, the report and the notes
// for the request say what was left out (AC-011).
func TestAChangeRunsOnlyItsOwnTestsUnderAQueue(t *testing.T) {
	f := queueFixture(t)
	run, err := f.final()
	if err != nil {
		t.Fatal(err)
	}
	unit, legacy, gate := suiteByID(t, run, "unit"), suiteByID(t, run, "legacy"), suiteByID(t, run, "gate")
	if unit.Scope != "" || unit.Passed != 1 || legacy.Scope != ScopeNamed || legacy.Passed != 1 || len(legacy.Shards) != 0 || gate.Scope != ScopeQueued || len(gate.Tests) != 0 {
		t.Fatalf("unit = %+v\nlegacy = %+v\ngate = %+v", unit, legacy, gate)
	}
	if lines := f.shardRuns("legacy"); len(lines) != 1 || !strings.HasPrefix(lines[0], "shard= run=") || !strings.HasSuffix(lines[0], " items=a.py::mine") {
		t.Fatalf("legacy started %q", lines)
	}
	if got := f.received("gate", "change"); got != nil {
		t.Fatalf("gate started: %q", got)
	}
	report := string(ReportWithRun(nil, run))
	for _, want := range []string{
		"- Named tests: 1 in 1 suite(s), included through MULIX_TESTS_FILE\n",
		"  - Scope: named: 1 test(s) that the acceptance mapping names\n",
		"- Suite gate: left to the merge queue: the acceptance mapping names none of its tests\n",
		"- AC-002: pass (`legacy` `a.py::mine`)\n",
	} {
		if !strings.Contains(report, want) {
			t.Fatalf("the report lacks %q:\n%s", want, report)
		}
	}
	if want := []string{"Named tests only: suite `legacy`: 1 test(s) that the acceptance mapping names", "Left to the merge queue: suite `gate`: the acceptance mapping names none of its tests"}; !slices.Equal(run.QueueNotes(), want) {
		t.Fatalf("notes = %q", run.QueueNotes())
	}
	next := string(ReportWithRun([]byte(report), reportRun("next", true)))
	if want := ": pass; 3 suite(s), 1 with named tests only, 1 left to the merge queue (gate)\n"; !strings.Contains(next, want) || strings.Contains(next, "Scope: named") {
		t.Fatalf("history lacks %q:\n%s", want, next)
	}
}

// A named test that failed, was skipped or did not run fails the run (AC-011).
func TestEveryNamedTestHasToPass(t *testing.T) {
	for name, tc := range map[string]struct{ items, want string }{
		"failed":            {"a.py: a.py::mine fail", "suite legacy failed (exit 1)"},
		"skipped":           {"a.py: a.py::mine skip", "executed no non-skipped tests"},
		"absent":            {"a.py: a.py::other pass", "executed no non-skipped tests"},
		"one of two absent": {"a.py: a.py::mine pass", "named tests that did not run: AC-002 `legacy` `a.py::second` (absent)"},
	} {
		t.Run(name, func(t *testing.T) {
			f := queueFixture(t)
			f.script("legacy", "a.py", tc.items)
			if strings.HasPrefix(name, "one") {
				f.mapped = append(f.mapped, AcceptanceEntry{Criterion: "AC-002", Suite: "legacy", Test: "a.py::second"})
			}
			run, err := f.final()
			requireRunError(t, run, err, tc.want)
			if legacy := suiteByID(t, run, "legacy"); legacy.Scope != ScopeNamed {
				t.Fatalf("legacy = %+v", legacy)
			}
			if lines := f.shardRuns("legacy"); len(lines) != 1 {
				t.Fatalf("a mapped test ran again: %q", lines)
			}
		})
	}
}

// A suite whose environment is missing is left to the queue, tests, criteria
// and all, and nobody has to agree to that (AC-011).
func TestAMissingEnvironmentLeavesTheTestsToTheQueue(t *testing.T) {
	f := queueFixture(t)
	missing := []MissingSuite{{Suite: "legacy", Err: errors.New(`"docker" exited 1`)}}
	c, err := f.contract().WithOwed(f.policy, missing, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.CheckOwedMapping(f.mapped); err != nil {
		t.Fatal(err)
	}
	run, err := Run(t.Context(), f.p, c.ForFinal(f.mapped), t.TempDir(), RunOptions{})
	if err != nil {
		t.Fatal(err)
	}
	legacy := suiteByID(t, run, "legacy")
	if legacy.Scope != ScopeQueued || !strings.Contains(legacy.ScopeReason, `its environment is missing here: "docker" exited 1`) || !slices.Equal(run.Untested(), []string{"AC-002"}) || len(run.OwedSuites()) != 0 {
		t.Fatalf("legacy = %+v, untested %q", legacy, run.Untested())
	}
	if lines := f.shardRuns("legacy"); lines[0] != "" {
		t.Fatalf("legacy started %q", lines)
	}
	summary := Summary(run)
	for _, want := range []string{"- Not tested yet: AC-002: the merge queue runs the tests that prove them\n", "- AC-002: not tested yet (`legacy` `a.py::mine` not run, its suite is left to the merge queue)\n"} {
		if !strings.Contains(summary, want) {
			t.Fatalf("the summary lacks %q:\n%s", want, summary)
		}
	}
	if notes := run.QueueNotes(); len(notes) != 3 || !strings.HasPrefix(notes[2], "Not tested yet: AC-002") {
		t.Fatalf("notes = %q", notes)
	}
	if next := string(ReportWithRun([]byte(summary), reportRun("next", true))); strings.Contains(next, "Not tested yet") {
		t.Fatalf("history = %s", next)
	}
	// Not even a suite that every change runs whole needs a decision.
	if c, err = f.contract().WithOwed(f.policy, []MissingSuite{{Suite: "unit", Err: errors.New("no Go")}}, nil); err != nil {
		t.Fatal(err)
	}
	if scope, _, _ := c.ownScope(f.policy.Suites[0]); scope != ScopeQueued {
		t.Fatalf("scope = %q", scope)
	}
	if _, err := NewOwedSuite(f.contract(), f.policy, f.mapped, nil, nil, "source", "legacy", "no Docker here"); err == nil || !strings.Contains(err.Error(), "leaves one whose environment is missing to the queue") {
		t.Fatalf("a suite can still be owed: %v", err)
	}
	if got := OwnSuites(f.policy, f.mapped); !slices.Equal(got, []string{"unit", "legacy"}) {
		t.Fatalf("own suites = %q", got)
	}
	if got := OwnSuites(Policy{Suites: f.policy.Suites}, f.mapped); got != nil {
		t.Fatalf("without a queue the run needs every suite, got %q", got)
	}
}

// A retry reuses named tests only if they hold all that are named now.
func TestReuseUnderAQueueNeedsTheTestsNamedNow(t *testing.T) {
	f := queueFixture(t)
	f.print("unit", "change", results("fixture#TestValue fail"), results("fixture#TestValue pass"))
	if _, err := f.final(); err == nil {
		t.Fatal("unit failed and the run passed")
	}
	f.shardRuns("legacy")
	before := *f.last
	run, err := f.final()
	if err != nil {
		t.Fatal(err)
	}
	if legacy := suiteByID(t, run, "legacy"); legacy.ReusedFrom != before.ID || legacy.Scope != ScopeNamed {
		t.Fatalf("legacy = %+v", legacy)
	}
	f.last = &before
	f.mapped = append(f.mapped, AcceptanceEntry{Criterion: "AC-002", Suite: "legacy", Test: "b.py::one"})
	if run, err = f.final(); err != nil {
		t.Fatal(err)
	}
	if lines := f.shardRuns("legacy"); suiteByID(t, run, "legacy").ReusedFrom != "" || len(lines) != 1 || !strings.HasSuffix(lines[0], "items=a.py::mine,b.py::one") {
		t.Fatalf("legacy started %q", lines)
	}
}

// The change's own final run never stands for the full backstop, even when
// every suite ran whole (AC-012), and it is valid only with the scopes the
// policy asks for.
func TestAnOwnRunIsNeverTheFullBackstop(t *testing.T) {
	f := queueFixture(t)
	f.policy.Suites[1].EveryChange, f.policy.Suites[2].EveryChange = true, true
	f.repolicy()
	fixtureGit(t, f.p, "add", "-A")
	fixtureGit(t, f.p, "commit", "-qm", "all whole")
	run, err := f.final()
	if err != nil || !run.Committed {
		t.Fatalf("run = %v, committed %v", err, run.Committed)
	}
	head := strings.TrimSpace(gitOutput(t, f.p.Root, "rev-parse", "HEAD"))
	if gap := FinalRunGap(t.Context(), f.p, f.policy, &run, head); !strings.Contains(gap, "never stands for a run of every test") {
		t.Fatalf("gap = %q", gap)
	}
	// Turned off since, a run with named tests still leaves a gap.
	run.Suites[1].Scope = ScopeNamed
	if gap := FinalRunGap(t.Context(), f.p, Policy{}, &run, head); !strings.Contains(gap, "left suite legacy to the merge queue") {
		t.Fatalf("gap = %q", gap)
	}

	whole, named, queued := SuiteResult{}, SuiteResult{Scope: ScopeNamed}, SuiteResult{Scope: ScopeQueued}
	on, off := Policy{Queue: true}, Policy{}
	for name, tc := range map[string]struct {
		policy Policy
		suite  Suite
		result SuiteResult
		ok     bool
	}{
		"named under a queue":            {on, Suite{}, named, true},
		"left to the queue":              {on, Suite{}, queued, true},
		"whole although only named":      {on, Suite{}, whole, false},
		"every change, whole":            {on, Suite{EveryChange: true}, whole, true},
		"every change, only named":       {on, Suite{EveryChange: true}, named, false},
		"every change, left to queue":    {on, Suite{EveryChange: true}, queued, true},
		"named without a queue":          {off, Suite{}, named, false},
		"queued without a queue":         {off, Suite{}, queued, false},
		"named for a suite with impact":  {off, Suite{Impact: &Impact{}}, named, false},
		"queued for a suite with impact": {off, Suite{Impact: &Impact{}}, queued, false},
	} {
		if err := checkScopeRecorded(tc.policy, tc.suite, tc.result); (err == nil) != tc.ok {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := checkQueuedResult(SuiteResult{Scope: ScopeQueued, ScopeReason: "no tests", Passed: 1}); err == nil {
		t.Error("a suite left to the queue may hold results")
	}
	if got := AddSuiteFailures(nil, RunRecord{ID: "one", Snapshot: Snapshot{Source: "a"}, Suites: []SuiteResult{leftToQueue(Suite{ID: "gate"}, "no tests")}}); len(got) != 0 {
		t.Errorf("a suite left to the queue counts as failed: %+v", got)
	}
}

// A queue takes the place of impact, regression and Karate, and pushes to the
// policy's base (AC-013).
func TestPolicyWithAQueue(t *testing.T) {
	root := t.TempDir()
	load := func(text string) (Policy, error) {
		put(t, root, PolicyPath, "schema: mulix.quality.v1\nqueue: true\n"+text)
		return LoadPolicy(root)
	}
	const unit = "suites:\n  - {id: unit, command: [test], cwd: ., format: json, every_change: true}\n"
	if p, err := load("base: origin/main\n" + unit); err != nil || !p.Queue {
		t.Fatalf("policy = %+v, %v", p, err)
	}
	for text, want := range map[string]string{
		unit: "it needs base: the branch on the forge that the queue pushes to",
		"base: origin/main\nregression: {command: [all]}\n" + unit:                                                                                    "remove regression: the queue runs every suite whole",
		"base: origin/main\nregression: {workflow: ci.yml}\nsuites:\n  - {id: unit, command: [test], cwd: ., format: json, impact: {paths: [src]}}\n": "remove regression",
		"base: origin/main\nsuites:\n  - {id: api, format: karate-jsonl, karate: {version: 2.1.5.RC1, sha256: " + strings.Repeat("a", 64) + "}}\n":    "suite api runs Karate scenarios",
	} {
		if _, err := load(text); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s\ngot %v, want %q", text, err, want)
		}
	}
	impact := Policy{Queue: true, Base: "origin/main", Suites: []Suite{{ID: "web", Impact: &Impact{Paths: []string{"web"}}}}}
	if err := impact.validateQueue(); err == nil || !strings.Contains(err.Error(), "remove impact from suite web") {
		t.Fatalf("impact: %v", err)
	}
}
