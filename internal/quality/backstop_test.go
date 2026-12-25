package quality

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/z-fenix/mulix-coding/internal/gitread"
)

// The final run stands for the full backstop only when it ran every suite
// whole on exactly the project content that merged (AC-022).
func TestFinalRunGap(t *testing.T) {
	f := newRegressionFixture(t)
	other := func(name string) string {
		t.Helper()
		put(t, f.mergedDir, name, "of someone else\n")
		fixtureGit(t, f.p, "-C", f.mergedDir, "add", "--force", name)
		fixtureGit(t, f.p, "-C", f.mergedDir, "commit", "-qm", "another change")
		commit := gitLine(t, f.mergedDir, "rev-parse", "HEAD")
		fixtureGit(t, f.p, "-C", f.mergedDir, "switch", "-q", "--detach", f.merged)
		return commit
	}
	run := func(edit func(*RunRecord)) *RunRecord {
		r := &RunRecord{ID: "final", Success: true, Committed: true, Snapshot: Snapshot{Revision: f.candidate}, Suites: []SuiteResult{{ID: "unit", Passed: 1}, {ID: "legacy", Scope: ScopeWhole, Passed: 1}}}
		if edit != nil {
			edit(r)
		}
		return r
	}
	for name, tc := range map[string]struct {
		run          *RunRecord
		merged, want string
	}{
		"exactly what merged":    {run(nil), f.merged, ""},
		"only records differ":    {run(nil), other(".mulix/.runtime/other/report.md"), ""},
		"no final run":           {nil, f.merged, "no final run passed"},
		"a failed run":           {run(func(r *RunRecord) { r.Success = false }), f.merged, "no final run passed"},
		"a selected suite":       {run(func(r *RunRecord) { r.Suites[1].Scope = "selected" }), f.merged, "suite legacy ran only the tests that the change touches (scope selected)"},
		"uncommitted content":    {run(func(r *RunRecord) { r.Committed = false }), f.merged, "the final run saw uncommitted content"},
		"another change with it": {run(nil), other("others.txt"), "what merged differs from what the final run tested: others.txt"},
		"a merge not fetched":    {run(nil), strings.Repeat("f", 40), "this clone cannot compare merge result"},
	} {
		if got := FinalRunGap(t.Context(), f.p, f.policy, tc.run, tc.merged); tc.want == "" && got != "" || !strings.Contains(got, tc.want) {
			t.Errorf("%s: gap = %q, want %q", name, got, tc.want)
		}
	}
}

// Without a declared regression every suite runs on the target branch, and a
// repeated run only runs what has not passed there (AC-023).
func TestEverySuiteRunsOnTheTarget(t *testing.T) {
	f := newRegressionFixture(t)
	f.setPolicy(nil)
	f.print("unit", "merged", results("fixture#TestValue pass"))
	f.print("gate", "merged", results("gate#Coverage pass"))
	f.print("legacy", "merged", results("old#Calendar fail", "old#Clock pass"), results("old#Calendar pass", "old#Clock pass"))
	r, err := f.run(f.mergedDir)
	if err != nil || r.Passed() || r.Commit != f.merged || strings.Join(r.Failures(nil), ",") != "legacy:old#Calendar" ||
		!strings.Contains(r.String(), "every suite on "+f.merged) || !strings.Contains(r.String(), ": passed 3, failed 1, skipped 0; failed: legacy:old#Calendar") {
		t.Fatalf("every suite = %s, %v", r, err)
	}
	if e := LocalEvidence(r, nil); e.Source != RegressionSuites || strings.Join(e.Suites, ",") != "unit,gate" || !strings.Contains(e.String(), "every suite on "+f.merged+": passed 3, failed 1") {
		t.Fatalf("evidence = %+v", e)
	}
	received := func(want int, suites ...string) {
		t.Helper()
		for _, suite := range suites {
			if got := f.received(suite, "merged"); len(got) != want {
				t.Fatalf("suite %s ran %d time(s), want %d", suite, len(got), want)
			}
		}
	}
	received(1, "unit", "legacy", "gate")
	if r, err = f.run(f.mergedDir); err != nil || !r.Passed() || r.Suite.Passed != 4 {
		t.Fatalf("every suite again = %s, %v", r, err)
	}
	received(0, "unit", "gate")
	received(1, "legacy")
	if got := f.local(f.merged); len(got) != 1 || !got[0].Passed() {
		t.Fatalf("kept = %+v", got)
	}

	// The target branch's policy says what every test is by now, not the one of
	// the change's checkout.
	f.setRegression(20)
	data, err := os.ReadFile(filepath.Join(f.p.Root, filepath.FromSlash(PolicyPath)))
	if err != nil {
		t.Fatal(err)
	}
	put(t, f.mergedDir, PolicyPath, string(data))
	fixtureGit(t, f.p, "-C", f.mergedDir, "commit", "-qam", "declare regression")
	fixtureGit(t, f.p, "update-ref", "refs/heads/main", gitLine(t, f.mergedDir, "rev-parse", "HEAD"))
	f.setPolicy(nil)
	f.print(RegressionSuiteID, "merged", results("old#Calendar fail"), results("old#Calendar pass"))
	r, err = f.run(f.mergedDir)
	if err != nil || strings.Join(r.Failures(nil), ",") != "regression:old#Calendar" {
		t.Fatalf("the target's regression command = %s, %v", r, err)
	}
	if _, err := RunRegressionBaseline(t.Context(), f.p, f.policy, r, f.checkout, 1, t.TempDir(), t.Output(), f.base); err == nil || !strings.Contains(err.Error(), "suite regression: the change's quality policy has no such suite") {
		t.Fatalf("a baseline run of a suite the change's policy lacks: %v", err)
	}
	if r, err = f.run(f.mergedDir); err != nil || !r.Passed() || len(r.Suites) != 1 {
		t.Fatalf("the target's regression command again = %s, %v", r, err)
	}
	received(0, "unit", "legacy", "gate")
}

// What did not finish is no failure; what broke hides other failures.
func TestEverySuiteResultTellsUnfinishedFromBroken(t *testing.T) {
	passed := SuiteResult{ID: "unit", Passed: 1, Definition: "u"}
	stopped := SuiteResult{ID: "legacy", ExitCode: -1, Incomplete: IncompleteTimeout, Error: "timed out\nafter 60s", Definition: "l"}
	failed := SuiteResult{ID: "gate", ExitCode: 1, Failed: 1, Tests: []TestResult{{Name: "gate#Coverage", Status: "fail"}}, Definition: "g"}
	r := RegressionResult{Commit: "c", Suite: SuiteResult{ID: RegressionSuiteID}, Suites: []SuiteResult{passed, stopped}}
	if r.Passed() || r.Unfinished() != "suite legacy: timed out after 60s" || !strings.Contains(r.String(), "; did not finish: suite legacy: timed out after 60s") {
		t.Fatalf("unfinished = %q, %s", r.Unfinished(), r)
	}
	r.Suites = []SuiteResult{passed, failed, stopped}
	if r.Unfinished() != "" || !strings.HasPrefix(r.Broken(), "suite legacy: ") {
		t.Fatalf("unfinished = %q, broken = %q", r.Unfinished(), r.Broken())
	}
	// A waiver counts for the suite as it was defined there.
	r.Suites = []SuiteResult{passed, failed}
	waiver := func(definition string) []BaselineWaiver {
		return []BaselineWaiver{{Baseline: BaselineResult{Suite: "gate", Test: "gate#Coverage", Definition: definition}}}
	}
	if r.PassedWith(waiver("another")) || !r.PassedWith(waiver("g")) || len(LocalEvidence(r, waiver("g")).Waivers) != 1 {
		t.Fatalf("a waiver of the suite: %v", r.Failures(waiver("g")))
	}
}

// A Karate suite runs the change's own scenarios, so what it proved serves
// that change alone.
func TestKarateBackstopServesOneChange(t *testing.T) {
	f := newRegressionFixture(t)
	f.setPolicy(nil)
	repository, err := gitread.Repository(t.Context(), f.p.Root)
	if err != nil {
		t.Fatal(err)
	}
	keep := func(change string) {
		t.Helper()
		if err := saveRegression(RegressionResult{Repository: repository, Commit: f.merged, Definition: everySuite(change), Change: change, Finished: time.Now().UTC(), Suites: []SuiteResult{{ID: "unit", Passed: 1}}}); err != nil {
			t.Fatal(err)
		}
	}
	keep("another")
	if got := f.local(f.merged); len(got) != 0 {
		t.Fatalf("another change's Karate result counts: %+v", got)
	}
	keep(f.p.Change)
	if got := f.local(f.merged); len(got) != 1 || got[0].Change != f.p.Change {
		t.Fatalf("results = %+v", got)
	}
	s := Suite{ID: "api", Format: KarateFormat}
	if afterMerge(s, "one") == afterMerge(s, "two") || afterMerge(Suite{ID: "unit"}, "one") != afterMerge(Suite{ID: "unit"}, "two") {
		t.Fatal("only a Karate suite's results belong to one change")
	}
}

// The target branch is the policy's base or the recorded integration target.
// mulix fetches it and moves a worktree on no branch to its newest commit
// (AC-024).
func TestCheckoutFollowsTheTargetBranch(t *testing.T) {
	f := newRegressionFixture(t)
	ctx, root := t.Context(), f.p.Root
	remote := filepath.Join(t.TempDir(), "remote")
	gitLine(t, root, "init", "-q", "--bare", "-b", "main", remote)
	gitLine(t, root, "remote", "add", "origin", remote)
	gitLine(t, root, "push", "-q", "origin", "main")
	advance := func(parent string) string {
		t.Helper()
		commit := f.commit(parent)
		gitLine(t, root, "push", "-q", remote, commit+":refs/heads/main")
		return commit
	}
	byBase, byTarget := f.p, f.p
	byBase.Target, byTarget.Target = "", "refs/heads/main"
	at := f.merged
	for name, tc := range map[string]struct {
		p      Project
		policy Policy
	}{
		"the policy's base":   {byBase, Policy{Base: "origin/main"}},
		"the recorded target": {byTarget, Policy{}},
	} {
		next := advance(at)
		if err := FetchTarget(ctx, tc.p, tc.policy); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if branch, err := targetBranch(ctx, tc.p, tc.policy.Base, f.merged); err != nil || branch != "origin/main" {
			t.Fatalf("%s: target branch = %q, %v", name, branch, err)
		}
		from, to, err := AdvanceCheckout(ctx, tc.p, tc.policy, f.mergedDir, f.merged)
		if err != nil || from != at || to != next || gitLine(t, f.mergedDir, "rev-parse", "HEAD") != next {
			t.Fatalf("%s: moved from %q to %q, %v; want %s to %s", name, from, to, err, at, next)
		}
		if from, to, err := AdvanceCheckout(ctx, tc.p, tc.policy, f.mergedDir, f.merged); err != nil || from != "" || to != "" {
			t.Fatalf("%s: moved a current worktree from %q to %q, %v", name, from, to, err)
		}
		at = next
	}

	remotePolicy := Policy{Base: "origin/main"}
	gitLine(t, f.mergedDir, "switch", "-q", "-c", "mine", f.merged)
	if from, to, err := AdvanceCheckout(ctx, f.p, remotePolicy, f.mergedDir, f.merged); err != nil || from != "" || to != "" || gitLine(t, f.mergedDir, "rev-parse", "HEAD") != f.merged {
		t.Fatalf("moved a branch from %q to %q, %v", from, to, err)
	}
	gitLine(t, f.mergedDir, "switch", "-q", "--detach")
	put(t, f.mergedDir, "left.txt", "left behind\n")
	if _, _, err := AdvanceCheckout(ctx, f.p, remotePolicy, f.mergedDir, f.merged); err == nil || !strings.Contains(err.Error(), "uncommitted changes: left.txt") {
		t.Fatalf("moved a dirty worktree: %v", err)
	}
	if err := os.Remove(filepath.Join(f.mergedDir, "left.txt")); err != nil {
		t.Fatal(err)
	}
	beside := f.commit(f.before)
	if _, _, err := AdvanceCheckout(ctx, f.p, remotePolicy, f.mergedDir, beside); err == nil || !strings.Contains(err.Error(), "does not contain the change's merge result "+beside) {
		t.Fatalf("moved to a target without the merge: %v", err)
	}
	if _, err := targetBranch(ctx, byTarget, "", beside); err == nil || !strings.Contains(err.Error(), "no branch main in this clone contains") {
		t.Fatalf("a target without the merge: %v", err)
	}
	if _, err := targetBranch(ctx, byBase, "", f.merged); err == nil || !strings.Contains(err.Error(), "mulix integration target") {
		t.Fatalf("an unknown target: %v", err)
	}

	// A local target needs no remote; one that does not answer is reported.
	if err := os.RemoveAll(remote); err != nil {
		t.Fatal(err)
	}
	if err := FetchTarget(ctx, byBase, Policy{Base: "main"}); err != nil {
		t.Fatal(err)
	}
	for _, policy := range []Policy{remotePolicy, {Base: "absent"}} {
		if err := FetchTarget(ctx, byBase, policy); err == nil {
			t.Fatalf("fetching %s from nowhere passed", policy.Base)
		}
	}
	if !slices.Contains([]string{f.merged, at}, gitLine(t, root, "rev-parse", "origin/main")) {
		t.Fatal("a failed fetch moved the target")
	}
}
