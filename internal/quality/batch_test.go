package quality

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/z-fenix/mulix-coding/internal/gitread"
)

// batchFixture is a queue's checkout whose suites print what a test prepared.
type batchFixture struct {
	*baselineFixture
	bench *Bench
}

func newBatchFixture(t *testing.T, edit func(*Policy)) *batchFixture {
	t.Helper()
	setCores(t, 8, 0)
	f := newBaselineFixture(t)
	f.sharded(2, "legacy")
	shards := slices.Clone(f.policy.Suites)
	f.setPolicy(func(p *Policy) {
		p.Suites, p.Queue, p.Base = shards, true, "origin/main"
		if edit != nil {
			edit(p)
		}
	})
	f.print("unit", "change", results("fixture#TestValue pass"))
	f.print("gate", "change", results("gate#Coverage pass"))
	f.script("legacy", "tests/a.py tests/b.py", "tests/a.py: tests/a.py::one pass", "tests/b.py: tests/b.py::one pass")
	put(t, f.p.Root, "tests/a.py", "a\n")
	put(t, f.p.Root, "tests/b.py", "b\n")
	bench, err := OpenBench(f.p.Root, t.TempDir(), t.Output())
	if err != nil {
		t.Fatal(err)
	}
	return &batchFixture{f, bench}
}

func (f *batchFixture) commit() string {
	f.t.Helper()
	fixtureGit(f.t, f.p, "add", "-A")
	fixtureGit(f.t, f.p, "commit", "-q", "--allow-empty", "-m", "a commit")
	oid, err := gitread.Commit(f.t.Context(), f.p.Root, "HEAD")
	if err != nil {
		f.t.Fatal(err)
	}
	return oid
}

// run readies the checkout and runs a batch on what it holds.
func (f *batchFixture) run(in BatchRun) (BatchResult, []BatchFailure, error) {
	f.t.Helper()
	commit := f.commit()
	if err := f.bench.Ready(f.t.Context(), commit); err != nil {
		f.t.Fatal(err)
	}
	if in.Base == "" {
		in.Base = commit
	}
	return f.bench.RunEvery(f.t.Context(), in)
}

func told(failures []BatchFailure) string {
	var lines []string
	for _, f := range failures {
		lines = append(lines, f.String())
	}
	return strings.Join(lines, "\n")
}

func batched(change string, tests ...string) BatchChange {
	var mapping []AcceptanceEntry
	for _, test := range tests {
		suite, name, _ := strings.Cut(test, " ")
		mapping = append(mapping, AcceptanceEntry{Criterion: "AC-001", Suite: suite, Test: name})
	}
	return BatchChange{Change: change, Tests: MappedTests(mapping)}
}

// Every test that a change maps has to run and pass in the batch; the result
// keeps their states change by change (AC-018).
func TestABatchJudgesEveryMappedTest(t *testing.T) {
	f := newBatchFixture(t, nil)
	f.print("gate", "change", results("gate#Coverage pass", "gate#Later skip"))
	f.script("legacy", "tests/a.py tests/b.py", "tests/a.py: tests/a.py::one pass", "tests/b.py: tests/b.py::one fail")
	past := batched("past", "gate gate#Later")
	past.Before, past.Merge = true, f.commit()
	fixtureGit(t, f.p, "commit", "-q", "--allow-empty", "-m", "a merge")
	past.Merge = f.commit()
	result, failures, err := f.run(BatchRun{Changes: []BatchChange{
		batched("first", "unit fixture#TestValue", "gate gate#Later"),
		batched("second", "legacy tests/a.py::gone", "legacy tests/b.py::one"),
		past,
	}})
	if err != nil {
		t.Fatal(err)
	}
	if result.Passed || len(failures) != 3 {
		t.Fatalf("failures:\n%s", told(failures))
	}
	for _, want := range []BatchFailure{
		{Suite: "legacy", Test: "tests/b.py::one", Why: "failed"},
		{Suite: "gate", Test: "gate#Later", Why: "first maps it to AC-001, and it was skipped", Owner: "first"},
		{Suite: "legacy", Test: "tests/a.py::gone", Why: "second maps it to AC-001, and it did not run", Owner: "second"},
	} {
		if !slices.ContainsFunc(failures, func(f BatchFailure) bool { return f.String() == want.String() && f.Owner == want.Owner }) {
			t.Errorf("no %+v in:\n%s", want, told(failures))
		}
	}
	var states []string
	for _, c := range result.Changes {
		for _, m := range c.Tests {
			states = append(states, c.Change+" "+m.Test+" "+m.Status)
		}
	}
	if want := []string{"first fixture#TestValue pass", "first gate#Later skip", "second tests/a.py::gone ", "second tests/b.py::one fail", "past gate#Later skip"}; !slices.Equal(states, want) {
		t.Fatalf("states %q, want %q", states, want)
	}

	// A change that merged before the batch keeps nobody from merging.
	f.script("legacy", "tests/a.py tests/b.py", "tests/a.py: tests/a.py::one pass", "tests/b.py: tests/b.py::one pass")
	result, failures, err = f.run(BatchRun{Changes: []BatchChange{batched("first", "unit fixture#TestValue"), past}})
	if err != nil || !result.Passed {
		t.Fatalf("%v:\n%s", err, told(failures))
	}
	mapping := []AcceptanceEntry{{Criterion: "AC-001", Suite: "unit", Test: "fixture#TestValue"}}
	if !result.Changes[0].Proves(mapping) || result.Changes[1].Proves([]AcceptanceEntry{{Criterion: "AC-001", Suite: "gate", Test: "gate#Later"}}) {
		t.Fatalf("changes = %+v", result.Changes)
	}
	mapping[0].Criterion = "AC-002"
	if result.Changes[0].Proves(mapping) || result.Changes[0].Proves(nil) {
		t.Fatal("the batch proves a mapping it never saw")
	}
}

// What a list named in the last batch that passed is missing when it is gone
// though its file did not change since. A finer or a coarser item covers it, a
// human may let it go, and one whose file nobody can tell is only told (AC-019).
func TestAnItemThatTheListLost(t *testing.T) {
	f := newBatchFixture(t, nil)
	f.script("legacy", "tests/a.py tests/b.py tests/c.py::x nowhere", "tests/a.py: tests/a.py::one pass", "tests/b.py: tests/b.py::one pass", "tests/c.py::x: tests/c.py::x pass", "nowhere: nowhere pass")
	put(t, f.p.Root, "tests/c.py", "c\n")
	first, failures, err := f.run(BatchRun{Changes: []BatchChange{batched("first", "unit fixture#TestValue")}})
	if err != nil || !first.Passed {
		t.Fatalf("%v:\n%s", err, told(failures))
	}
	if err := SaveBatch(first); err != nil {
		t.Fatal(err)
	}

	script := func(items ...string) {
		var lines []string
		for _, item := range items {
			test := item
			if !strings.Contains(item, "::") && item != "nowhere" {
				test += "::one"
			}
			lines = append(lines, item+": "+test+" pass")
		}
		f.script("legacy", strings.Join(items, " "), lines...)
	}
	try := func(allowed ...string) (BatchResult, string) {
		t.Helper()
		before, err := LastBatch(t.Context(), f.p.Root, "HEAD")
		if err != nil || before == nil || before.Commit != first.Commit || len(before.lists["legacy"]) != 4 {
			t.Fatalf("the last batch = %+v, %v", before, err)
		}
		result, failures, err := f.run(BatchRun{Before: before, Allowed: allowed, Changes: []BatchChange{batched("second", "unit fixture#TestValue")}})
		if err != nil {
			t.Fatal(err)
		}
		return result, told(failures)
	}
	script("tests/a.py", "tests/c.py", "nowhere")
	if _, failed := try(); failed != "suite `legacy`: the lists lost 1 item(s) that it had in the last batch that passed, whose files did not change since: `tests/b.py`" {
		t.Fatalf("a lost item:\n%s", failed)
	}
	if r, failed := try("legacy:tests/b.py"); failed != "" || !slices.Equal(r.Allowed, []string{"legacy:tests/b.py"}) {
		t.Fatalf("a human let it go: %q\n%s", r.Allowed, failed)
	}
	if r, failed := try("legacy"); failed != "" || !slices.Equal(r.Allowed, []string{"legacy:tests/b.py"}) {
		t.Fatalf("a human let the suite's go: %q\n%s", r.Allowed, failed)
	}
	// tests/b.py goes on in a finer item, tests/c.py::x in a coarser one.
	script("tests/a.py", "tests/b.py::one", "tests/c.py", "nowhere")
	if r, failed := try(); failed != "" || len(r.Unlisted) != 0 {
		t.Fatalf("items that others cover: %q\n%s", r.Unlisted, failed)
	}
	script("tests/a.py", "tests/b.py", "tests/c.py::x")
	if r, failed := try(); failed != "" || !slices.Equal(r.Unlisted, []string{"legacy:nowhere"}) {
		t.Fatalf("an item of no known file: %q\n%s", r.Unlisted, failed)
	}
	// Whoever changes or deletes the file may drop its items.
	if err := os.Remove(filepath.Join(f.p.Root, "tests/b.py")); err != nil {
		t.Fatal(err)
	}
	put(t, f.p.Root, "tests/c.py", "changed\n")
	script("tests/a.py", "nowhere")
	if _, failed := try(); failed != "" {
		t.Fatalf("items whose files changed:\n%s", failed)
	}
}

// The items of a suite that is renamed, divided, removed or without its list now
// have to go on in another one that did not have them, or in its results
// (AC-019).
func TestASuiteThatGoesTakesNoItemAlong(t *testing.T) {
	f := newBatchFixture(t, nil)
	suites := slices.Clone(f.policy.Suites)
	legacy := suites[1]
	named := func(id string) Suite {
		s := legacy
		s.ID = id
		s.Command, s.List = slices.Clone(s.Command), slices.Clone(s.List)
		for _, argv := range [][]string{s.Command, s.List} {
			argv[slices.Index(argv, "legacy")] = id
		}
		return s
	}
	both := []string{"tests/a.py: tests/a.py::one pass", "tests/b.py: tests/b.py::one pass"}
	policy := func(more ...Suite) {
		f.setPolicy(func(p *Policy) {
			p.Suites, p.Queue, p.Base = append([]Suite{suites[0], suites[2]}, more...), true, "origin/main"
		})
	}
	// Two suites run tests/b.py, each in its own way.
	f.script("other", "tests/b.py", both[1:]...)
	policy(legacy, named("other"))
	before, failures, err := f.run(BatchRun{})
	if err != nil || !before.Passed {
		t.Fatalf("%v:\n%s", err, told(failures))
	}
	try := func(allowed ...string) string {
		t.Helper()
		r, failures, err := f.run(BatchRun{Before: &before, Allowed: allowed})
		if err != nil || len(r.Unlisted) != 0 || !slices.Equal(r.Allowed, allowed) {
			t.Fatalf("%v, unlisted %q, allowed %q", err, r.Unlisted, r.Allowed)
		}
		return told(failures)
	}
	lacks := func(suite string, items ...string) string {
		return fmt.Sprintf("suite `%s`: the lists lost %d item(s) that it had in the last batch that passed, whose files did not change since: %s", suite, len(items), quoteTests(items))
	}
	check := func(what, got string, want ...string) {
		t.Helper()
		if got != strings.Join(want, "\n") {
			t.Fatalf("%s:\n%s", what, got)
		}
	}

	f.script("rules", "tests/a.py tests/b.py", both...)
	policy(named("rules"), named("other"))
	check("a new name", try())
	f.script("rules", "tests/a.py", both[:1]...)
	check("a new name for less", try(), lacks("legacy", "tests/b.py"))
	check("a human lets it go", try("legacy:tests/b.py"))
	f.script("rest", "tests/b.py", both[1:]...)
	policy(named("rules"), named("rest"), named("other"))
	check("divided", try())
	policy(named("other"))
	check("removed", try(), lacks("legacy", "tests/a.py", "tests/b.py"))
	policy()
	check("both removed", try(), lacks("legacy", "tests/a.py", "tests/b.py"), lacks("other", "tests/b.py"))

	// Without its list a suite is known by what it ran.
	bare := suites[0]
	bare.ID, bare.Command = "legacy", slices.Clone(bare.Command)
	bare.Command[slices.Index(bare.Command, "unit")] = "legacy"
	policy(bare, named("other"))
	f.print("legacy", "change", results("tests/a.py::one pass", "tests/b.py::one pass"))
	check("no list", try())
	f.print("legacy", "change", results("tests/a.py::one pass"))
	check("no list, and less", try(), lacks("legacy", "tests/b.py"))
	// What a suite that ran before without a list has now may be nothing new.
	f.print("gate", "change", results("gate#Coverage pass", "tests/b.py::one pass"))
	check("in a suite that nobody knows", try(), lacks("legacy", "tests/b.py"))
	// A suite that breaks does not tell what it has, and fails the batch.
	f.print("legacy", "change", "exit 2\n")
	if got := try(); strings.Contains(got, "lost") || !strings.HasPrefix(got, "suite `legacy`: ") {
		t.Fatalf("a broken suite:\n%s", got)
	}
}

// Batches are found from any commit that goes on from theirs, by the project
// they tested, newest first.
func TestTheLastBatchThatPassed(t *testing.T) {
	f := newBatchFixture(t, nil)
	if last, err := LastBatch(t.Context(), f.p.Root, "HEAD"); err != nil || last != nil {
		t.Fatalf("no batch ran yet: %+v, %v", last, err)
	}
	var commits []string
	for range 2 {
		r, _, err := f.run(BatchRun{})
		if err != nil {
			t.Fatal(err)
		}
		if err := SaveBatch(r); err != nil {
			t.Fatal(err)
		}
		commits = append(commits, r.Commit)
	}
	failed, _, err := f.run(BatchRun{Changes: []BatchChange{batched("first", "unit fixture#Gone")}})
	if err != nil || failed.Passed {
		t.Fatalf("the third batch = %+v, %v", failed, err)
	}
	if err := SaveBatch(failed); err != nil {
		t.Fatal(err)
	}
	all, err := Batches(t.Context(), f.p.Root)
	if err != nil || len(all) != 2 || all[0].Commit != commits[1] || all[1].Commit != commits[0] {
		t.Fatalf("batches = %+v, %v", all, err)
	}
	for at, want := range map[string]string{"HEAD": commits[1], commits[0]: commits[0]} {
		commit, err := gitread.Commit(t.Context(), f.p.Root, at)
		if err != nil {
			t.Fatal(err)
		}
		if last, err := LastBatch(t.Context(), f.p.Root, commit); err != nil || last == nil || last.Commit != want {
			t.Fatalf("the last batch at %s = %+v, %v; want %s", at, last, err, want)
		}
	}
	// A second batch on the same commit, for changes that merged past the
	// queue, leaves the first one's proof alone.
	for _, name := range []string{"first", "second"} {
		r, _, err := f.run(BatchRun{Changes: []BatchChange{batched(name, "unit fixture#TestValue")}})
		if err != nil || !r.Passed {
			t.Fatalf("the batch of %s = %+v, %v", name, r, err)
		}
		r.Commit = commits[1]
		if err := SaveBatch(r); err != nil {
			t.Fatal(err)
		}
	}
	if last, err := LastBatch(t.Context(), f.p.Root, commits[1]); err != nil || len(last.Changes) != 2 || last.Changes[0].Change != "second" || last.Changes[1].Change != "first" {
		t.Fatalf("the last batch = %+v, %v", last, err)
	}
	// Lists that cannot be read stop the queue, which says how to go on.
	dir, err := RegressionDir()
	if err != nil {
		t.Fatal(err)
	}
	path := regressionPath(dir, all[0].Repository, commits[1], all[0].Definition)
	if err := os.WriteFile(listsPath(path), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := LastBatch(t.Context(), f.p.Root, commits[1]); err == nil || !strings.HasSuffix(err.Error(), "; remove "+path+", and the next batch is compared with the one before it") {
		t.Fatalf("broken lists: %v", err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if last, err := LastBatch(t.Context(), f.p.Root, commits[1]); err != nil || last == nil || last.Commit != commits[0] {
		t.Fatalf("the batch before it = %+v, %v", last, err)
	}
	// Another project of the same repository has batches of its own.
	put(t, f.p.Root, "web/keep", "")
	if all, err := Batches(t.Context(), filepath.Join(f.p.Root, "web")); err != nil || len(all) != 0 {
		t.Fatalf("web has %+v, %v", all, err)
	}
}

// A suite that does not finish runs once more; when that is no use either, the
// batch stops and tells no failure (AC-029).
func TestABatchStopsWithoutBlame(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not report signals")
	}
	f := newBatchFixture(t, nil)
	f.print("gate", "change", "exit 137\n", results("gate#Coverage pass"))
	if result, failures, err := f.run(BatchRun{}); err != nil || !result.Passed || len(f.received("gate", "change")) != 2 {
		t.Fatalf("the second time it finishes: %v\n%s", err, told(failures))
	}
	f.print("gate", "change", "exit 137\n")
	if _, failures, err := f.run(BatchRun{}); err == nil || !strings.HasPrefix(err.Error(), "suite gate did not finish, not the second time either: killed (exit 137 is signal 9); no change is to blame") || len(failures) != 0 || len(f.received("gate", "change")) != 2 {
		t.Fatalf("it never finishes: %v\n%s", err, told(failures))
	}

	// Also when it had reported a failure by then. Only what may be the batch's own
	// stands, however the second time ends (ADR 0019).
	base := f.commit()
	put(t, f.p.Root, "tests/a.py", "changed\n")
	with := func(test string) string { return results("gate#Coverage pass", test) }
	const own, other = "tests/a.py::two", "tests/b.py::two"
	const killed = "suite `gate`: killed (exit 137 is signal 9), after it reported 1 failed test(s)"
	const stops = "suite gate did not finish, not the second time either: killed (exit 137 is signal 9); no change is to blame"
	for _, tc := range []struct{ name, first, second, told, err, unstable string }{
		{"it fails again", other + " fail", with(other + " fail"), "`gate` `" + other + "`: failed", "", ""},
		{"it passes then", other + " fail", with(other + " pass"), "", "", other},
		{"it does not run then", other + " fail", with(other + " skip"), killed, "", ""},
		{"it is stopped before that", other + " fail", "exit 137\n" + results("gate#Coverage pass"), "", stops, ""},
		{"it is stopped after it again", other + " fail", "exit 137\n" + with(other+" fail"), killed, "", ""},
		{"the batch's own passes then", own + " fail", with(own + " pass"), killed, "", ""},
		{"the batch's own, stopped before that", own + " fail", "exit 137\n" + results("gate#Coverage pass"), killed, "", ""},
	} {
		f.print("gate", "change", "exit 137\n"+with(tc.first), tc.second)
		f.received("gate", "change")
		result, failures, err := f.run(BatchRun{Base: base})
		if told(failures) != tc.told || (err == nil) != (tc.err == "") || err != nil && !strings.HasPrefix(err.Error(), tc.err) || len(f.received("gate", "change")) != 2 {
			t.Errorf("%s: %v\n%s", tc.name, err, told(failures))
		}
		unstable := ""
		for _, s := range result.Suites {
			if s.FirstAttempt != nil {
				unstable += strings.Join(s.FirstAttempt.Failed, " ")
			}
		}
		if unstable != tc.unstable || err == nil && result.Passed != (tc.told == "") {
			t.Errorf("%s: passed %v, unstable %q", tc.name, result.Passed, unstable)
		}
	}
}

// The batch goes by the policy as every run does: groups run at once (AC-016),
// a failure that no change of the batch is near gets a second attempt (ADR
// 0019), each suite needs its environment (AC-029), and at a place its commit
// (AC-008).
func TestABatchGoesByThePolicy(t *testing.T) {
	f := newBatchFixture(t, func(p *Policy) { p.Parallel = [][]string{{"unit", "gate"}} })
	t.Setenv("MULIX_QUALITY_MEET", "unit gate") // each waits for the other to start
	base := f.commit()
	put(t, f.p.Root, "tests/a.py", "changed\n")
	flaky := func(test string) {
		f.print("gate", "change", results("gate#Coverage pass", test+" fail"), results("gate#Coverage pass", test+" pass"))
	}
	flaky("tests/b.py::two")
	result, failures, err := f.run(BatchRun{Base: base})
	if err != nil || !result.Passed || !slices.ContainsFunc(result.Suites, func(s SuiteResult) bool {
		return s.ID == "gate" && s.FirstAttempt != nil && slices.Equal(s.FirstAttempt.Failed, []string{"tests/b.py::two"})
	}) {
		t.Fatalf("%v, suites %+v:\n%s", err, result.Suites, told(failures))
	}
	flaky("tests/a.py::two")
	if _, failures, err = f.run(BatchRun{Base: base}); err != nil || told(failures) != "`gate` `tests/a.py::two`: failed" {
		t.Fatalf("a test of the batch's own: %v\n%s", err, told(failures))
	}

	f.received("gate", "change")
	f.bench.at = &elsewhere{name: "far", command: place(t, 4).Command, shards: 4}
	t.Setenv("MULIX_QUALITY_SAYS", batchCommit)
	if _, failures, err := f.run(BatchRun{}); err == nil || !strings.Contains(err.Error(), " ran on "+batchCommit+" at place far, not on ") || !strings.HasSuffix(err.Error(), "; this run counts for nothing") || len(failures) != 0 {
		t.Fatalf("another commit: %v\n%s", err, told(failures))
	}
	f.bench.at = nil

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	suites := slices.Clone(f.policy.Suites)
	suites[2].Preflight = &Preflight{Command: []string{exe, "-test.run=^TestQualityProcess$", "--", "gate", "files-ready"}, CWD: "."}
	f.setPolicy(func(p *Policy) { p.Suites, p.Queue, p.Base = suites, true, "origin/main" })
	put(t, f.dir, "down", "")
	f.received("gate", "change")
	f.received("unit", "change")
	if _, failures, err := f.run(BatchRun{}); err == nil || !strings.HasPrefix(err.Error(), "the queue needs every suite, and the environment of some is missing: suite gate: ") || len(failures) != 0 {
		t.Fatalf("no environment: %v\n%s", err, told(failures))
	}
	if ran := append(f.received("unit", "change"), f.received("gate", "change")...); len(ran) != 0 {
		t.Fatalf("suites ran all the same: %q", ran)
	}
}

// The output of a slow machine may take its time in a batch, and nobody is to
// blame for what the machine lacks (AC-029). What a change leaves running, and a
// command that cannot start as it is, break the suite (AC-027).
func TestABatchTellsTheMachineFromTheChange(t *testing.T) {
	f := newBatchFixture(t, nil)
	held := func() { put(t, f.dir, "gate.held", "") }
	held()
	if result, failures, err := f.run(BatchRun{}); err != nil || !result.Passed || len(f.received("gate", "change")) != 1 {
		t.Fatalf("its output takes a while: %v\n%s", err, told(failures))
	}
	held()
	own := execution{p: f.p, stage: finalStage, scratch: t.TempDir()}.alone(t.Context(), f.policy.Suites[2], "gate")
	if own.Incomplete != "" || own.passed() || own.Error != exec.ErrWaitDelay.Error() {
		t.Fatalf("a change's own run: %+v", own.SuiteResult)
	}

	// The suite's time is that of its command: when it is over before the output
	// is, the results count all the same.
	suites := slices.Clone(f.policy.Suites)
	f.setPolicy(func(p *Policy) {
		p.Suites, p.Queue, p.Base = slices.Clone(suites), true, "origin/main"
		p.Suites[2].TimeoutSeconds = 4
	})
	held()
	f.print("gate", "change", results("gate#Coverage fail"))
	f.received("gate", "change")
	if _, failures, err := f.run(BatchRun{}); err != nil || told(failures) != "`gate` `gate#Coverage`: failed" || len(f.received("gate", "change")) != 1 {
		t.Fatalf("its time is over before its output is: %v\n%s", err, told(failures))
	}
	f.print("gate", "change", results("gate#Coverage pass"))
	f.setPolicy(func(p *Policy) { p.Suites, p.Queue, p.Base = suites, true, "origin/main" })

	old := batchOutputWait
	defer func() { batchOutputWait = old }()
	batchOutputWait = 500 * time.Millisecond
	waived := BatchRun{Waivers: []BaselineWaiver{{Baseline: BaselineResult{Suite: "gate", Test: "gate#Old", Definition: suiteDigests(f.policy)["gate"]}}}}
	// Also when the exit code says nothing of it: a failure may have come late.
	for _, printed := range []string{results("gate#Coverage pass"), results("gate#Coverage pass", "gate#Old fail")} {
		held()
		f.print("gate", "change", printed)
		if _, failures, err := f.run(waived); err != nil || told(failures) != "suite `gate`: its output did not end within 500ms of the command itself; does something that it started still run?" {
			t.Fatalf("its output never ends: %v\n%s", err, told(failures))
		}
	}
	batchOutputWait = old

	if runtime.GOOS != "windows" { // no exit code names a signal there
		f.print("gate", "change", "exit 137\n"+results("gate#Old fail"), results("gate#Coverage pass", "gate#Old fail"))
		f.received("gate", "change")
		if result, failures, err := f.run(waived); err != nil || !result.Passed || len(f.received("gate", "change")) != 2 {
			t.Fatalf("killed after a waived failure: %v\n%s", err, told(failures))
		}
	}

	f.setPolicy(func(p *Policy) {
		p.Suites, p.Queue, p.Base = slices.Clone(f.bench.policy.Suites), true, "origin/main"
		p.Suites[1].List = []string{"no-such-command"}
		p.Suites[2].Command = []string{"no-such-command"}
	})
	if _, failures, err := f.run(BatchRun{}); err != nil || len(failures) != 2 || !strings.HasPrefix(told(failures), "suite `legacy`: its list command: ") {
		t.Fatalf("no command: %v\n%s", err, told(failures))
	}

	batch, final := execution{stage: batchStage}, execution{stage: finalStage}
	full := &os.PathError{Op: "write", Path: "x", Err: machineErrors[0]}
	if batch.machines(fmt.Errorf("a file: %w", full)) != IncompleteKilled || final.machines(full) != "" || batch.machines(os.ErrNotExist) != "" {
		t.Fatal("the machine's errors are mistaken")
	}
	one := func(status string, r SuiteResult) shardRun {
		r.Tests = []TestResult{{Name: "a.py::" + status, Status: status}}
		return shardRun{items: []string{"a.py::" + status}, result: r}
	}
	w := wholeRun{items: []string{"a.py::fail", "a.py::pass"}, shards: []shardRun{one("fail", SuiteResult{ID: "legacy", ExitCode: 1, Failed: 1}), one("pass", SuiteResult{ID: "legacy", Incomplete: IncompleteTimeout, Error: "timed out"})}}
	batch.c.waivers = []BaselineWaiver{{Baseline: BaselineResult{Suite: "legacy", Test: "a.py::fail"}}}
	final.c.waivers = batch.c.waivers
	for x, want := range map[*execution]string{&batch: IncompleteTimeout, &final: ""} {
		if w.merge(*x, Suite{ID: "legacy"}); w.Incomplete != want {
			t.Fatalf("a shard timed out beside a waived failure in a %s: %+v", x.stage, w.SuiteResult)
		}
	}
	// Beside a shard that broke by itself, one that was stopped changes nothing.
	for broken, want := range map[bool]bool{false: true, true: false} {
		w.shards[1].result.Incomplete, w.shards[1].result.cut = "", !broken
		w.shards[0].result.cut = false
		batch.c.waivers = nil
		if w.merge(batch, Suite{ID: "legacy"}); w.stopped() != want || w.Error == "" {
			t.Fatalf("a shard that broke by itself: %v: %+v", broken, w.SuiteResult)
		}
	}
}

func TestABatchKeepsItsCheckout(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	f := newBatchFixture(t, func(p *Policy) {
		p.Prepare = &Preflight{Command: []string{exe, "-test.run=^TestQualityProcess$", "--", "touch"}, CWD: "."}
	})
	t.Setenv("MULIX_QUALITY_TOUCH", "ignored/deps")
	commit := f.commit()
	if err := f.bench.Ready(t.Context(), commit); err != nil {
		t.Fatalf("what Git ignores may change: %v", err)
	}
	t.Setenv("MULIX_QUALITY_TOUCH", "stray")
	if err := f.bench.Ready(t.Context(), commit); err == nil || !strings.HasPrefix(err.Error(), "the prepare command changed the queue's checkout, so it no longer is what will be pushed: stray;") {
		t.Fatalf("a stray file: %v", err)
	}
	if err := os.Remove(filepath.Join(f.p.Root, "stray")); err != nil {
		t.Fatal(err)
	}
	fixtureGit(t, f.p, "commit", "-q", "--allow-empty", "-m", "another")
	t.Setenv("MULIX_QUALITY_TOUCH", "ignored/deps")
	if err := f.bench.Ready(t.Context(), commit); err == nil || !strings.HasPrefix(err.Error(), "the prepare command moved the queue's checkout from "+commit) {
		t.Fatalf("another commit: %v", err)
	}
}
