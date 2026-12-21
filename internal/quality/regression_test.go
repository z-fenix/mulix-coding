package quality

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestPolicyDeclaresRegression(t *testing.T) {
	p := fixture(t)
	const head = "schema: mulix.quality.v1\nbase: origin/main\nsuites:\n  - id: unit\n    command: [unit-tests]\n    cwd: .\n    format: json\n"
	for name, tc := range map[string]struct {
		regression string
		check      func(Regression) bool
	}{
		"workflow":      {"  workflow: ci.yml\n", func(r Regression) bool { return r.Workflow == "ci.yml" && r.CWD == "" && r.TimeoutSeconds == 0 }},
		"command":       {"  command: [make, test-all]\n", func(r Regression) bool { return r.CWD == "." && r.TimeoutSeconds == DefaultRegressionTimeout }},
		"both":          {"  workflow: full.yaml\n  command: [make, test-all]\n  timeout_seconds: 7200\n", func(r Regression) bool { return r.Workflow == "full.yaml" && r.TimeoutSeconds == 7200 }},
		"command's cwd": {"  command: [make, test-all]\n  cwd: .mulix\n", func(r Regression) bool { return r.CWD == ".mulix" }},
	} {
		t.Run(name, func(t *testing.T) {
			put(t, p.Root, PolicyPath, head+"regression:\n"+tc.regression)
			policy, err := LoadPolicy(p.Root)
			if err != nil || policy.Regression == nil || !tc.check(*policy.Regression) {
				t.Fatalf("regression = %+v, %v", policy.Regression, err)
			}
		})
	}
	for name, tc := range map[string]struct{ policy, want string }{
		"nothing":            {head + "regression: {}\n", "needs workflow, command or both"},
		"a path":             {head + "regression:\n  workflow: .github/workflows/ci.yml\n", "must be a file name in .github/workflows"},
		"not yaml":           {head + "regression:\n  workflow: ci.json\n", "must be a file name"},
		"cwd alone":          {head + "regression:\n  workflow: ci.yml\n  cwd: .\n", "without a command"},
		"empty argv":         {head + "regression:\n  command: ['']\n", "needs an argv"},
		"no base":            {strings.Replace(head, "base: origin/main\n", "", 1) + "regression:\n  command: [make]\n", "regression command needs base"},
		"missing cwd":        {head + "regression:\n  command: [make]\n  cwd: absent\n", "quality policy regression"},
		"timeout":            {head + "regression:\n  command: [make]\n  timeout_seconds: 14401\n", "timeout must be 1..14400"},
		"unknown field":      {head + "regression:\n  command: [make]\n  branch: main\n", "branch"},
		"impact without one": {strings.Replace(head, "format: json\n", "format: json\n    impact:\n      paths: ['**']\n", 1), "needs regression"},
	} {
		t.Run(name, func(t *testing.T) {
			put(t, p.Root, PolicyPath, tc.policy)
			if _, err := LoadPolicy(p.Root); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("policy error = %v, want %q", err, tc.want)
			}
		})
	}
}

// regressionFixture is a change merged into main with a merge commit, as a
// forge merges it, with a worktree of the merge result.
type regressionFixture struct {
	*baselineFixture
	candidate, before, merged, mergedDir string
}

func gitLine(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=Mulix Fixture", "-c", "user.email=fixture@example.invalid", "-c", "maintenance.auto=false"}, args...)...)
	cmd.Env = append(cmd.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git %v: %v", args, err)
	}
	return strings.TrimSpace(string(out))
}

func newRegressionFixture(t *testing.T) *regressionFixture {
	t.Helper()
	f := &regressionFixture{baselineFixture: newBaselineFixture(t)}
	t.Setenv(RegressionDirEnv, t.TempDir())
	f.setRegression(20)
	root := f.p.Root
	f.candidate, f.before = gitLine(t, root, "rev-parse", "HEAD"), gitLine(t, root, "rev-parse", "main")
	f.merged = f.commit(f.before, f.candidate)
	fixtureGit(t, f.p, "update-ref", "refs/heads/main", f.merged)
	f.mergedDir = filepath.Join(t.TempDir(), "merged")
	fixtureGit(t, f.p, "worktree", "add", "-q", "--detach", f.mergedDir, f.merged)
	t.Setenv("MULIX_QUALITY_MERGED", f.mergedDir)
	return f
}

// setRegression declares the regression command with a timeout, which tells
// one definition from another.
func (f *regressionFixture) setRegression(timeout int) {
	f.t.Helper()
	exe, err := os.Executable()
	if err != nil {
		f.t.Fatal(err)
	}
	f.setPolicy(func(p *Policy) {
		p.Regression = &Regression{Command: []string{exe, "-test.run=^TestQualityProcess$", "--", RegressionSuiteID, "trees"}, CWD: ".", TimeoutSeconds: timeout}
	})
}

// commit makes a commit with the candidate's tree on the given parents.
func (f *regressionFixture) commit(parents ...string) string {
	f.t.Helper()
	args := []string{"commit-tree", f.candidate + "^{tree}", "-m", "fixture"}
	for _, p := range parents {
		args = append(args, "-p", p)
	}
	return gitLine(f.t, f.p.Root, args...)
}

func (f *regressionFixture) run(checkout string) (RegressionResult, error) {
	f.t.Helper()
	policy, err := LoadPolicy(f.p.Root)
	if err != nil {
		f.t.Fatal(err)
	}
	return RunRegression(f.t.Context(), f.p, policy, checkout, f.merged, f.t.TempDir(), f.t.Output())
}

func (f *regressionFixture) local(merged string) []RegressionResult {
	f.t.Helper()
	policy, err := LoadPolicy(f.p.Root)
	if err != nil {
		f.t.Fatal(err)
	}
	results, err := LocalRegressions(f.t.Context(), f.p.Root, policy, merged)
	if err != nil {
		f.t.Fatal(err)
	}
	return results
}

func (f *regressionFixture) base(commit string) error {
	return CheckRegressionBase(f.t.Context(), f.p.Root, commit, f.merged, f.candidate, f.before)
}

// The full backstop runs only in a clean worktree of the target branch that
// holds the change's merge result (AC-016).
func TestRegressionRunNeedsAWorktreeOfTheMergedTarget(t *testing.T) {
	f := newRegressionFixture(t)
	f.print(RegressionSuiteID, "merged", results("old#Calendar pass", "old#Clock pass"))
	ahead := f.commit(f.merged)
	elsewhere := filepath.Join(t.TempDir(), "ahead")
	fixtureGit(t, f.p, "worktree", "add", "-q", "--detach", elsewhere, ahead)
	for name, tc := range map[string]struct{ checkout, want string }{
		"before the merge":     {f.checkout, "does not contain the change's merge result " + f.merged},
		"not on main":          {elsewhere, "is not a commit of main"},
		"not this repository":  {t.TempDir(), "is not a worktree of this repository; prepare one with git worktree add --detach DIR main"},
		"not even a directory": {filepath.Join(t.TempDir(), "absent"), "is not a worktree of this repository"},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := f.run(tc.checkout); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
		})
	}
	put(t, f.mergedDir, "left.txt", "left behind\n")
	if _, err := f.run(f.mergedDir); err == nil || !strings.Contains(err.Error(), "uncommitted changes: left.txt") {
		t.Fatalf("a dirty checkout ran: %v", err)
	}
	if err := os.Remove(filepath.Join(f.mergedDir, "left.txt")); err != nil {
		t.Fatal(err)
	}
	// A suite that leaves files behind changes the checkout under the run.
	t.Setenv("MULIX_QUALITY_LITTER", filepath.Join(f.mergedDir, "litter.txt"))
	if _, err := f.run(f.mergedDir); err == nil || !strings.Contains(err.Error(), "check the checkout after the full backstop") {
		t.Fatalf("a littered checkout was recorded: %v", err)
	}
	t.Setenv("MULIX_QUALITY_LITTER", "")
	if err := os.Remove(filepath.Join(f.mergedDir, "litter.txt")); err != nil {
		t.Fatal(err)
	}
	if got := f.local(f.merged); len(got) != 0 {
		t.Fatalf("a refused run was kept: %+v", got)
	}
	f.setPolicy(func(p *Policy) { p.Regression = &Regression{Workflow: "ci.yml"} })
	if _, err := f.run(f.mergedDir); err == nil || !strings.Contains(err.Error(), "declares no regression command") {
		t.Fatalf("a policy without a command ran: %v", err)
	}
}

// One result on a commit serves every change whose merge result it holds,
// and only the policy's current command counts (AC-017).
func TestLocalRegressionsServeEveryChangeTheyContain(t *testing.T) {
	f := newRegressionFixture(t)
	f.print(RegressionSuiteID, "merged", results("old#Calendar pass", "old#Clock pass"))
	r, err := f.run(f.mergedDir)
	if err != nil || !r.Passed() || r.Commit != f.merged || r.Suite.Passed != 2 || len(r.Suite.Tests) != 0 {
		t.Fatalf("full backstop = %+v, %v", r, err)
	}
	if got := f.received(RegressionSuiteID, "merged"); len(got) != 1 || got[0] != `tests="" listed=false` {
		t.Fatalf("the full backstop was handed a test list: %q", got)
	}
	// An earlier merge on main is in it too, a commit beside main is not.
	beside := f.commit(f.before)
	for commit, want := range map[string]int{f.merged: 1, f.before: 1, f.candidate: 1, beside: 0} {
		if got := f.local(commit); len(got) != want {
			t.Fatalf("results covering %s: %d, want %d", commit, len(got), want)
		}
	}
	// Each commit keeps its latest run; a later commit adds one, newest first.
	f.print(RegressionSuiteID, "merged", results("old#Calendar fail", "old#Clock pass"))
	if r, err := f.run(f.mergedDir); err != nil || r.Passed() || strings.Join(r.Failures(nil), ",") != "old#Calendar" {
		t.Fatalf("failing full backstop = %+v, %v", r, err)
	}
	later := f.commit(f.merged)
	fixtureGit(t, f.p, "update-ref", "refs/heads/main", later)
	fixtureGit(t, f.p, "-C", f.mergedDir, "switch", "-q", "--detach", later)
	f.print(RegressionSuiteID, "merged", results("old#Calendar pass", "old#Clock pass"))
	if _, err := f.run(f.mergedDir); err != nil {
		t.Fatal(err)
	}
	got := f.local(f.merged)
	if len(got) != 2 || got[0].Commit != later || !got[0].Passed() || got[1].Commit != f.merged || got[1].Passed() {
		t.Fatalf("results = %+v", got)
	}
	if !strings.Contains(got[1].String(), "passed 1, failed 1, skipped 0; failed: old#Calendar") {
		t.Fatalf("a failing result reads %q", got[1])
	}
	f.setRegression(30)
	if got := f.local(f.merged); len(got) != 0 {
		t.Fatalf("results of another command count: %+v", got)
	}
}

// The full backstop must run whole: a selected scope is no full backstop, and
// an unreadable result is no evidence.
func TestRegressionMustRunWhole(t *testing.T) {
	f := newRegressionFixture(t)
	f.print(RegressionSuiteID, "merged", `{"scope":"selected","reason":"web only"}`+"\n"+results("old#Calendar pass"))
	r, err := f.run(f.mergedDir)
	if err != nil || r.Passed() || !strings.Contains(r.Broken(), "reported scope selected; it must run every test") {
		t.Fatalf("a selected full backstop = %+v, %v", r, err)
	}
	f.print(RegressionSuiteID, "merged", "")
	if r, err := f.run(f.mergedDir); err != nil || r.Passed() || !strings.Contains(r.Broken(), "executed no non-skipped tests") {
		t.Fatalf("an empty full backstop = %+v, %v", r, err)
	}
	dir, err := RegressionDir()
	if err != nil {
		t.Fatal(err)
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*", "*.yaml"))
	if len(files) != 1 {
		t.Fatalf("results kept: %v", files)
	}
	if err := os.WriteFile(files[0], []byte("not: [a result\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := f.local(f.merged); len(got) != 0 {
		t.Fatalf("an unreadable result counts: %+v", got)
	}
	t.Setenv(RegressionDirEnv, "relative")
	if _, err := RegressionDir(); err == nil {
		t.Fatal("a relative directory was accepted")
	}
}

// A baseline for the full backstop's failures is a commit the target branch
// had before the change merged.
func TestRegressionBaseIsTheTargetBeforeTheMerge(t *testing.T) {
	f := newRegressionFixture(t)
	ctx := t.Context()
	advanced := f.commit(f.before)            // main moved on before the merge
	merged := f.commit(advanced, f.candidate) // the merge commit
	after := f.commit(merged)
	orphan := f.commit()
	check := func(commit, tip, before string) error {
		return CheckRegressionBase(ctx, f.p.Root, commit, tip, f.candidate, before)
	}
	for name, tc := range map[string]struct {
		commit, tip, before, want string
	}{
		"its first parent":      {advanced, merged, "", ""},
		"an older one":          {f.before, merged, "", ""},
		"the recorded before":   {f.before, merged, f.before, ""},
		"after recorded before": {advanced, merged, f.before, "comes after " + f.before},
		"the merged branch":     {f.candidate, merged, "", "is not a commit the target branch had"},
		"the merge itself":      {merged, merged, "", "is not a commit the target branch had"},
		"a later commit":        {after, merged, "", "is not a commit the target branch had"},
		"with the change":       {merged, after, "", "contains the change's candidate"},
		"another history":       {orphan, merged, "", "is not a commit the target branch had"},
	} {
		t.Run(name, func(t *testing.T) {
			err := check(tc.commit, tc.tip, tc.before)
			if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
		})
	}
	if err := check("HEAD", merged, ""); err == nil {
		t.Fatal("a symbolic commit was accepted")
	}
	if got := RegressionBaseHint(ctx, f.p.Root, merged, ""); got != advanced {
		t.Fatalf("hint = %s, want the merge's first parent", got)
	}
	if got := RegressionBaseHint(ctx, f.p.Root, merged, f.before); got != f.before {
		t.Fatalf("hint = %s, want the recorded commit", got)
	}
	if got := RegressionBaseHint(ctx, f.p.Root, orphan, ""); got != orphan+"^1" {
		t.Fatalf("hint for a root commit = %s", got)
	}
}

// A failure of the full backstop that the target branch had before the merge
// may be waived by the same rules as a final run's (AC-018).
func TestRegressionWaiversFollowTheBaselineRules(t *testing.T) {
	f := newRegressionFixture(t)
	f.print(RegressionSuiteID, "merged", results("old#Calendar fail", "fixture#TestValue fail", "old#Clock pass"))
	failed, err := f.run(f.mergedDir)
	if err != nil || failed.Passed() {
		t.Fatalf("full backstop = %+v, %v", failed, err)
	}
	policy, err := LoadPolicy(f.p.Root)
	if err != nil {
		t.Fatal(err)
	}
	baseline := func(r RegressionResult, checkout string) (BaselineRun, error) {
		return RunRegressionBaseline(t.Context(), f.p, policy, r, checkout, 1, t.TempDir(), t.Output(), f.base)
	}
	if _, err := baseline(failed, f.mergedDir); err == nil || !strings.Contains(err.Error(), "is not a commit the target branch had") {
		t.Fatalf("a baseline after the merge ran: %v", err)
	}
	f.print(RegressionSuiteID, "base", results("old#Calendar fail", "fixture#TestValue fail"))
	run, err := baseline(failed, f.checkout)
	if err != nil || run.Commit != f.before || counts(run.Results) != "regression:fixture#TestValue 1/1, regression:old#Calendar 1/1" {
		t.Fatalf("baseline of the full backstop = %+v, %v", run, err)
	}
	if got := f.received(RegressionSuiteID, "base"); len(got) != 1 || got[0] != `tests="fixture#TestValue\nold#Calendar" listed=true` {
		t.Fatalf("the baseline run was handed %q", got)
	}
	for name, r := range map[string]RegressionResult{
		"passed":  {Definition: failed.Definition, Suite: SuiteResult{Passed: 1}},
		"broken":  {Definition: failed.Definition, Suite: SuiteResult{ExitCode: 137, Failed: 1, Tests: []TestResult{{Name: "old#Calendar", Status: "fail"}}}},
		"changed": {Definition: "other", Suite: failed.Suite},
	} {
		if _, err := baseline(r, f.checkout); err == nil {
			t.Fatalf("a baseline run of a %s full backstop ran", name)
		}
	}
	if _, err := RunRegressionBaseline(t.Context(), f.p, policy, failed, f.checkout, 0, t.TempDir(), t.Output(), f.base); err == nil {
		t.Fatal("--repeat 0 was accepted")
	}

	c := f.contract()
	f.records = []RunRecord{{Task: 1, Stage: "green", Tests: []TestRef{{Suite: "unit", Test: "old#Registered"}}}}
	waive := func(results []BaselineResult, test, reason string, base func(string) error) (BaselineWaiver, error) {
		return NewRegressionWaiver(c, policy, f.records, f.mapped, results, test, "77", reason, base)
	}
	passed := run.Results[1]
	passed.Test, passed.Failed = "old#Clock", 0
	seen := append(run.Results, passed)
	refuse := errors.New("refused")
	for _, tc := range []struct{ test, reason, want string }{
		{"legacy:old#Calendar", "known", "only the full backstop's failures"},
		{"old#Calendar", "known", "must read regression:identity"},
		{"regression:old#Calendar", "", "needs --reason"},
		{"regression:fixture#TestValue", "known", "maps `unit` `fixture#TestValue` to AC-001"},
		{"regression:old#Absent", "known", "has no baseline record"},
		{"regression:old#Clock", "known", "it failed 0 of 1 run(s)"},
		{"regression:old#Registered", "known", "Task 1 registered `unit` `old#Registered`"},
	} {
		if _, err := waive(seen, tc.test, tc.reason, f.base); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s: error = %v, want %q", tc.test, err, tc.want)
		}
	}
	if _, err := waive(seen, "regression:old#Calendar", "known", func(string) error { return refuse }); err == nil || !strings.Contains(err.Error(), "no longer fits: refused") {
		t.Fatalf("a base the rule refuses was accepted: %v", err)
	}
	w, err := waive(seen, "regression:old#Calendar", "fails on main since the calendar change", f.base)
	if err != nil || w.Baseline.Commit != f.before {
		t.Fatalf("waiver = %+v, %v", w, err)
	}
	// The change's own failure stays: the result passes only without it.
	inForce := RegressionWaiversInForce(c, policy, f.records, f.mapped, []BaselineWaiver{w})
	if len(inForce) != 1 || failed.PassedWith(inForce) || strings.Join(failed.Failures(inForce), ",") != "fixture#TestValue" {
		t.Fatalf("waivers in force = %+v", inForce)
	}
	failed.Suite.Tests = slices.DeleteFunc(failed.Suite.Tests, func(t TestResult) bool { return t.Name != "old#Calendar" })
	failed.Suite.Failed = 1
	if !failed.PassedWith(inForce) {
		t.Fatal("the waived failure still fails the full backstop")
	}
	e := LocalEvidence(failed, inForce)
	if len(e.Waivers) != 1 || !strings.Contains(e.String(), "failed 1, skipped 0; 1 failure(s) waived, not every test passed") {
		t.Fatalf("evidence = %s", e)
	}
	if got := (RegressionEvidence{Source: RegressionWorkflow, Workflow: "ci.yml", Run: "9", Commit: f.merged, URL: "https://ci", At: time.Now()}).String(); got != "workflow ci.yml run 9 passed on "+f.merged+" (https://ci)" {
		t.Fatalf("workflow evidence reads %q", got)
	}

	// A changed command voids the waiver and the record.
	f.setRegression(30)
	if policy, err = LoadPolicy(f.p.Root); err != nil {
		t.Fatal(err)
	}
	if got := RegressionWaiversInForce(c, policy, f.records, f.mapped, []BaselineWaiver{w}); len(got) != 0 {
		t.Fatalf("a waiver of another command holds: %+v", got)
	}
	if _, err := NewRegressionWaiver(c, policy, f.records, f.mapped, seen, "regression:old#Calendar", "77", "known", f.base); err == nil || !strings.Contains(err.Error(), "regression command changed") {
		t.Fatalf("a record of another command was used: %v", err)
	}
	policy.Regression = nil
	if got := RegressionWaiversInForce(c, policy, f.records, f.mapped, []BaselineWaiver{w}); got != nil {
		t.Fatalf("waivers hold without a command: %+v", got)
	}
	if _, err := NewRegressionWaiver(c, policy, f.records, f.mapped, seen, "regression:old#Calendar", "77", "known", f.base); err == nil || !strings.Contains(err.Error(), "declares no regression command") {
		t.Fatalf("a waiver without a command: %v", err)
	}
}
