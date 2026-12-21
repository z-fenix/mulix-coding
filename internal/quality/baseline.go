package quality

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/z-fenix/mulix-coding/internal/gitread"
)

// A test that fails in the final run may fail without the change too. The
// runner shows that on the change's base commit, and a human may then waive
// that one failure (基线失败豁免, ADR 0015). A waiver knows a test only by its
// identity: whether both failures have the same cause is the human's call.

// WaivedTestsEnv is the variable through which the final run hands every
// non-Karate suite the waived tests of all suites, in the form of TestsEnv,
// when there are any. A gate that depends on other suites' results, such as
// differential coverage, may leave them out.
const WaivedTestsEnv = "MULIX_WAIVED_TESTS"

// MaxBaselineRepeat bounds how often one baseline run repeats each suite.
const MaxBaselineRepeat = 20

const baselineStage = "baseline"

// BaselineResult is how a test that failed in a final run came out on the
// change's base commit. A run in which it was absent or skipped counts for
// nothing.
type BaselineResult struct {
	Suite string `yaml:"suite" json:"suite"`
	Test  string `yaml:"test" json:"test"`
	// Definition is the digest of the suite definition it ran under.
	Definition string    `yaml:"definition_sha256" json:"definition_sha256"`
	Commit     string    `yaml:"commit" json:"commit"`
	Failed     int       `yaml:"failed" json:"failed"`
	Total      int       `yaml:"total" json:"total"`
	At         time.Time `yaml:"at" json:"at"`
}

func (b BaselineResult) String() string {
	if b.Total == 0 {
		return fmt.Sprintf("did not run on base %s", b.Commit)
	}
	return fmt.Sprintf("failed %d of %d run(s) on base %s", b.Failed, b.Total, b.Commit)
}

// BaselineWaiver is a human's decision to let one test fail in the final run.
// It holds until the suite's definition changes or the change is amended; a
// base that moves with the target branch leaves it valid.
type BaselineWaiver struct {
	Baseline BaselineResult `yaml:"baseline" json:"baseline"`
	// Issue tracks the failure: an Issue number on the change's tracker, or
	// a project file for a local Markdown tracker.
	Issue  string    `yaml:"issue" json:"issue"`
	Reason string    `yaml:"reason" json:"reason"`
	At     time.Time `yaml:"at" json:"at"`
	// IssueOpenAt is when verify-pass last found Issue open; without it the
	// waiver counts for nothing in archive. Only the change's state keeps it,
	// never a receipt.
	IssueOpenAt time.Time `yaml:"issue_open_at,omitempty" json:"issue_open_at,omitzero"`
}

func (w BaselineWaiver) names(suite, test string) bool {
	return w.Baseline.Suite == suite && w.Baseline.Test == test
}

func (w BaselineWaiver) same(o BaselineWaiver) bool {
	return o.names(w.Baseline.Suite, w.Baseline.Test) && w.Baseline.Definition == o.Baseline.Definition &&
		w.Issue == o.Issue && w.Reason == o.Reason && w.At.Equal(o.At)
}

var issueNumber = regexp.MustCompile(`^[1-9][0-9]*$`)

// IsIssueNumber reports whether issue is a forge's Issue number.
func IsIssueNumber(issue string) bool { return issueNumber.MatchString(issue) }

// IssueRef is the waiver's tracking Issue as people write it.
func (w BaselineWaiver) IssueRef() string {
	if IsIssueNumber(w.Issue) {
		return "Issue #" + w.Issue
	}
	return "Issue " + w.Issue
}

func (w BaselineWaiver) String() string {
	return fmt.Sprintf("`%s` `%s`: %s; %s; %s", w.Baseline.Suite, w.Baseline.Test, w.Baseline, w.IssueRef(), w.Reason)
}

// unwaivable names why a test of the change can never be waived, or returns
// "". A RED test fails on the base by design, so waiving one would pass
// unfinished behavior off as an old failure.
func unwaivable(c Contract, policy Policy, records []RunRecord, mapping []AcceptanceEntry, suite, test string) string {
	for _, s := range policy.Suites {
		if s.ID == suite && s.Format == KarateFormat {
			return "Karate scenarios belong to the change"
		}
	}
	for _, e := range mapping {
		if e.Suite == suite && e.Test == test {
			return "it is mapped to " + e.Criterion
		}
	}
	if c.native == nil {
		for _, tc := range c.SelectedCases(0) {
			if tc.Suite == suite && tc.Test == test {
				return "the plan maps it to " + tc.Criterion
			}
		}
	}
	for _, r := range records {
		if r.Task != 0 && slices.ContainsFunc(r.Tests, func(t TestRef) bool { return t.Suite == suite && t.Test == test }) {
			return fmt.Sprintf("Task %d registered it", r.Task)
		}
	}
	return ""
}

// WithWaivers attaches the waivers the final run may pass on: those whose
// suite is still defined as it was, for tests that are not the change's own.
func (c Contract) WithWaivers(policy Policy, records []RunRecord, mapping []AcceptanceEntry, waivers []BaselineWaiver) Contract {
	c.waivers = waiversInForce(c, policy, records, mapping, waivers)
	return c
}

func waiversInForce(c Contract, policy Policy, records []RunRecord, mapping []AcceptanceEntry, waivers []BaselineWaiver) []BaselineWaiver {
	definitions := suiteDigests(policy)
	var out []BaselineWaiver
	for _, w := range waivers {
		b := w.Baseline
		if definitions[b.Suite] == b.Definition && unwaivable(c, policy, records, mapping, b.Suite, b.Test) == "" {
			w.IssueOpenAt = time.Time{}
			out = append(out, w)
		}
	}
	return out
}

// waivedTests are the identities WaivedTestsEnv carries.
func waivedTests(waivers []BaselineWaiver) []string {
	var names []string
	for _, w := range waivers {
		names = append(names, w.Baseline.Test)
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// coversWaived reports whether every test waived before still is.
func coversWaived(now, before []BaselineWaiver) bool {
	names := waivedTests(now)
	return !slices.ContainsFunc(waivedTests(before), func(test string) bool { return !slices.Contains(names, test) })
}

// unwaived lists the tests that failed in the suite without a waiver.
func (s SuiteResult) unwaived(waivers []BaselineWaiver) []string {
	var out []string
	for _, t := range s.Tests {
		if t.Status == "fail" && !slices.ContainsFunc(waivers, func(w BaselineWaiver) bool { return w.names(s.ID, t.Name) }) {
			out = append(out, t.Name)
		}
	}
	return out
}

// broken names why the suite's result may not hold every failure, so that no
// waiver covers it, or returns "". A suite that stops at its first failure
// looks complete: its project must let it run on.
func (s SuiteResult) broken() string {
	switch {
	case s.Error != "":
		return s.Error
	case s.StoppedEarly:
		return "a test package stopped before it ran every test"
	case s.killed():
		return fmt.Sprintf("its command was killed or could not run (exit %d)", s.ExitCode)
	case (s.ExitCode == 0) != (s.Failed == 0) || s.Failed != len(s.unwaived(nil)):
		return fmt.Sprintf("exit %d does not match %d failed test(s)", s.ExitCode, s.Failed)
	}
	return ""
}

// killed reports an exit that is the shell's or a signal's, not a test
// runner's: 126 and 127 for a command that cannot run, 128 and up for a
// signal, and Windows exception codes.
func (s SuiteResult) killed() bool { return s.ExitCode < 0 || s.ExitCode >= 126 }

// failuresWaived reports whether the suite delivered its results and waived
// tests are all that failed in it.
func (s SuiteResult) failuresWaived(waivers []BaselineWaiver) bool {
	return s.Failed > 0 && s.broken() == "" && len(s.unwaived(waivers)) == 0
}

func (s SuiteResult) passedWith(waivers []BaselineWaiver) bool {
	return s.passed() || s.failuresWaived(waivers)
}

// UsedWaivers are the waivers whose test failed in the run.
func (r RunRecord) UsedWaivers() []BaselineWaiver { return r.splitWaivers(true) }

func (r RunRecord) splitWaivers(used bool) []BaselineWaiver {
	results := suiteResults(r)
	return slices.DeleteFunc(slices.Clone(r.Waivers), func(w BaselineWaiver) bool {
		return (results[w.Baseline.Suite][w.Baseline.Test] == "fail") != used
	})
}

// Uses reports whether the run passed on this very waiver.
func (r RunRecord) Uses(w BaselineWaiver) bool {
	return slices.ContainsFunc(r.UsedWaivers(), w.same)
}

// checkWaivers requires every waiver the run passed on to be in force still.
func (r RunRecord) checkWaivers(inForce []BaselineWaiver) error {
	for _, w := range r.UsedWaivers() {
		if !slices.ContainsFunc(inForce, w.same) {
			return fmt.Errorf("verification passed on a waiver of `%s` `%s` that no longer holds; run mulix verify again", w.Baseline.Suite, w.Baseline.Test)
		}
	}
	return nil
}

func waiverSummary(r RunRecord) string {
	var b strings.Builder
	if used := r.splitWaivers(true); len(used) > 0 {
		fmt.Fprintf(&b, "- Waived failures: %d; not every test passed, a human let these fail because they fail on the base too\n", len(used))
		for _, w := range used {
			fmt.Fprintf(&b, "  - %s\n", w)
		}
	}
	if unused := r.splitWaivers(false); len(unused) > 0 {
		results := suiteResults(r)
		fmt.Fprintf(&b, "- Unused waivers: %d; these tests did not fail in this run\n", len(unused))
		for _, w := range unused {
			fmt.Fprintf(&b, "  - %s (%s)\n", w, resultStatus(results, w.Baseline.Suite, w.Baseline.Test))
		}
	}
	return b.String()
}

// DescribeWaivers lists a change's waivers, one line each, with what the
// latest final run made of it.
func DescribeWaivers(root string, records []RunRecord, waivers []BaselineWaiver) []string {
	policy, err := LoadPolicy(root)
	definitions := suiteDigests(policy)
	final, ran := Latest(records, 0, "verify")
	var out []string
	for _, w := range waivers {
		status := "not part of the latest final run"
		switch {
		case ran && final.Uses(w):
			status = "used by final run " + final.ID
		case err != nil:
			status = "unknown: the quality policy does not load"
		case definitions[w.Baseline.Suite] != w.Baseline.Definition:
			status = "void: the suite's definition changed"
		case ran && slices.ContainsFunc(final.Waivers, w.same):
			status = "not used by final run " + final.ID + ": the test did not fail"
		}
		out = append(out, fmt.Sprintf("%s (%s)", w, status))
	}
	return out
}

// NewBaselineWaiver checks a human's decision to waive one failing test: a run
// on base, the change's base commit now, must show the failure, and the change
// must not own the test. A test that failed on an older base may pass on the
// one merged since, and its failure is then the change's.
func NewBaselineWaiver(c Contract, policy Policy, records []RunRecord, mapping []AcceptanceEntry, results []BaselineResult, base, test, issue, reason string) (BaselineWaiver, error) {
	suite, name, ok := strings.Cut(test, ":")
	if !ok || suite == "" || strings.TrimSpace(name) == "" {
		return BaselineWaiver{}, fmt.Errorf("test %q must read suite:identity, as mulix baseline run prints it", test)
	}
	definition, ok := suiteDigests(policy)[suite]
	if !ok {
		return BaselineWaiver{}, fmt.Errorf("the quality policy has no suite %s", suite)
	}
	if reason = oneLine(reason); !concrete(reason) {
		return BaselineWaiver{}, fmt.Errorf("a waiver needs --reason: why this failure is not the change's")
	}
	baseline := BaselineResult{Suite: suite, Test: name}
	i := slices.IndexFunc(results, func(b BaselineResult) bool { return b.Suite == suite && b.Test == name })
	if i >= 0 {
		baseline = results[i]
	}
	if why := unwaivable(c, policy, records, mapping, suite, name); why == "" && i < 0 {
		return BaselineWaiver{}, fmt.Errorf("`%s` `%s` has no baseline record; run mulix baseline run --checkout DIR first", suite, name)
	} else if why == "" && baseline.Commit != base {
		return BaselineWaiver{}, fmt.Errorf("the baseline record of `%s` `%s` is from %s, but the change's base is now %s; run mulix baseline run in a worktree of that commit", suite, name, baseline.Commit, base)
	} else if why == "" && baseline.Definition != definition {
		return BaselineWaiver{}, fmt.Errorf("suite %s changed since the baseline record of `%s`; run mulix verify and mulix baseline run again", suite, name)
	}
	if why := baseline.WaiverRefusal(c, policy, records, mapping); why != "" {
		return BaselineWaiver{}, fmt.Errorf("`%s` `%s` cannot be waived: %s", suite, name, why)
	}
	return BaselineWaiver{Baseline: baseline, Issue: issue, Reason: reason, At: time.Now().UTC()}, nil
}

// AddWaiver records w, replacing an earlier waiver of the same test.
func AddWaiver(waivers []BaselineWaiver, w BaselineWaiver) []BaselineWaiver {
	kept := slices.DeleteFunc(slices.Clone(waivers), func(o BaselineWaiver) bool { return o.names(w.Baseline.Suite, w.Baseline.Test) })
	return append(kept, w)
}

// AddBaselineResults records what a baseline run observed. Runs of the same
// suite definition on the same commit add up, so repeating a run until it
// shows a failure keeps the passes in the count; any other record of the test
// is replaced.
func AddBaselineResults(results, observed []BaselineResult) []BaselineResult {
	out := slices.Clone(results)
	for _, b := range observed {
		i := slices.IndexFunc(out, func(o BaselineResult) bool { return o.Suite == b.Suite && o.Test == b.Test })
		if i < 0 {
			out = append(out, b)
			continue
		}
		if out[i].Definition == b.Definition && out[i].Commit == b.Commit {
			b.Failed, b.Total = b.Failed+out[i].Failed, b.Total+out[i].Total
		}
		out[i] = b
	}
	return out
}

// BaselineRun is what RunBaseline observed.
type BaselineRun struct {
	Commit  string
	Results []BaselineResult
	// Unusable says, per suite, how many of its repetitions gave no usable
	// result and why; they count for nothing.
	Unusable []string
	// Skipped names suites whose failures no baseline run can make waivable,
	// and why.
	Skipped []string
	// Output is the path prefix of the suites' output there.
	Output string
}

// WaiverRefusal names why a human cannot waive the test a base run observed,
// or returns "" when that is theirs to decide.
func (b BaselineResult) WaiverRefusal(c Contract, policy Policy, records []RunRecord, mapping []AcceptanceEntry) string {
	if why := unwaivable(c, policy, records, mapping, b.Suite, b.Test); why != "" {
		return why
	}
	if b.Failed == 0 {
		return "it " + b.String()
	}
	return ""
}

// RunBaseline repeats the tests that failed in the latest final run, and only
// those, on the change's base commit. The caller prepares checkout, a worktree
// of that commit with its dependencies installed, and keeps it: mulix only
// checks that it is what it should be (ADR 0015).
func RunBaseline(ctx context.Context, p Project, c Contract, policy Policy, records []RunRecord, checkout string, repeat int, scratch string, log io.Writer) (BaselineRun, error) {
	var run BaselineRun
	if repeat < 1 || repeat > MaxBaselineRepeat {
		return run, fmt.Errorf("--repeat must be 1..%d", MaxBaselineRepeat)
	}
	final, ok := Latest(records, 0, "verify")
	if !ok || strings.HasPrefix(final.ID, "pending-") {
		return run, fmt.Errorf("no finished final run to compare; run mulix verify first")
	}
	failing := map[string][]TestRef{}
	for _, s := range final.Suites {
		if s.Owed != nil {
			continue
		}
		names := s.unwaived(nil)
		if s.Format == KarateFormat && len(names) > 0 {
			run.Skipped = append(run.Skipped, fmt.Sprintf("suite %s: Karate scenarios belong to the change", s.ID))
			continue
		}
		if why := s.broken(); why != "" {
			run.Skipped = append(run.Skipped, fmt.Sprintf("suite %s broke in final run %s: %s", s.ID, final.ID, oneLine(why)))
			continue
		}
		for _, name := range names {
			failing[s.ID] = append(failing[s.ID], TestRef{Suite: s.ID, Test: name})
		}
		if len(failing[s.ID]) > 0 && suiteDigests(policy)[s.ID] != s.Definition {
			return run, fmt.Errorf("suite %s changed since final run %s; run mulix verify again first", s.ID, final.ID)
		}
	}
	if len(failing) == 0 {
		err := fmt.Errorf("final run %s has no failing test that could be waived", final.ID)
		if len(run.Skipped) > 0 {
			err = fmt.Errorf("%w: %s", err, strings.Join(run.Skipped, "; "))
		}
		return run, err
	}
	var err error
	if run.Commit, err = BaseCommit(ctx, p.Root, policy); err != nil {
		return run, err
	}
	root, err := baselineCheckout(ctx, p.Root, checkout, run.Commit)
	if err != nil {
		return run, err
	}
	// Without this check, a database that is down would look like an old
	// failure (ADR 0013). It is the change's own preflight: the base may not
	// have one yet.
	if err := RunPreflight(ctx, p, policy, log); err != nil {
		return run, err
	}
	id, err := newRunID()
	if err != nil {
		return run, err
	}
	run.Output = filepath.Join(scratch, id)
	base := Project{Root: root, Change: p.Change}
	for _, suite := range policy.Suites {
		tests := failing[suite.ID]
		if len(tests) == 0 {
			continue
		}
		results, unusable, err := repeatTests(ctx, base, c, suite, tests, run.Commit, repeat, scratch, id, log)
		if err != nil {
			return run, err
		}
		if unusable != "" {
			run.Unusable = append(run.Unusable, unusable)
		}
		run.Results = append(run.Results, results...)
	}
	if _, err := baselineCheckout(ctx, p.Root, checkout, run.Commit); err != nil {
		return run, fmt.Errorf("check the checkout after the baseline run: %w; nothing was recorded", err)
	}
	return run, nil
}

// repeatTests runs suite repeat times in base, a checkout of commit, with
// tests named in it, and counts how each came out. A run that gives no usable
// result counts for nothing: unusable says how many did and why, and when all
// did there are no results.
func repeatTests(ctx context.Context, base Project, c Contract, suite Suite, tests []TestRef, commit string, repeat int, scratch, id string, log io.Writer) ([]BaselineResult, string, error) {
	c.named = tests
	results := make([]BaselineResult, len(tests))
	for i, t := range tests {
		results[i] = BaselineResult{Suite: t.Suite, Test: t.Test, Definition: suiteDigest(suite), Commit: commit}
	}
	unusable, why := 0, ""
	for n := range repeat {
		fmt.Fprintf(log, "baseline: suite %s, run %d of %d\n", suite.ID, n+1, repeat)
		r := executeSuite(ctx, base, c, suite, 0, baselineStage, scratch, fmt.Sprintf("%s-%d", id, n+1), Snapshot{})
		if err := ctx.Err(); err != nil {
			return nil, "", err
		}
		if reason := r.unusable(); reason != "" {
			unusable, why = unusable+1, reason
			continue
		}
		statuses := suiteResults(RunRecord{Suites: []SuiteResult{r}})[suite.ID]
		for i, t := range tests {
			switch statuses[t.Test] {
			case "fail":
				results[i].Failed++
				results[i].Total++
			case "pass":
				results[i].Total++
			}
		}
	}
	note := ""
	if unusable > 0 {
		note = fmt.Sprintf("suite %s gave no usable result in %d of %d run(s): %s", suite.ID, unusable, repeat, oneLine(why))
	}
	if unusable == repeat {
		return nil, note, nil
	}
	for i := range results {
		results[i].At = time.Now().UTC()
	}
	return results, note, nil
}

// unusable names why a suite's result on the base says nothing about its
// tests, or returns "". Running none of them says they are not there, but only
// when the command worked: one whose dependencies are missing runs none
// either. A test that passed counts even if the suite then exits nonzero, as a
// threshold it misses on so few tests makes it.
func (s SuiteResult) unusable() string {
	switch {
	case s.Error == noTestsError(s.ID) && s.ExitCode == 0:
		return ""
	case s.Error != "":
		return fmt.Sprintf("%s (exit %d)", s.Error, s.ExitCode)
	case s.killed() || s.ExitCode == 0 && s.Failed > 0:
		return fmt.Sprintf("exit %d does not match %d failed test(s)", s.ExitCode, s.Failed)
	}
	return ""
}

// baselineCheckout checks that dir is a clean checkout of commit in the same
// repository, and returns the project's directory in it.
func baselineCheckout(ctx context.Context, root, dir, commit string) (string, error) {
	project, _, err := worktreeAt(ctx, root, dir, "git worktree add --detach DIR "+commit, func(head string) error {
		if head != commit {
			return fmt.Errorf("it is at %s, not at the change's base commit; run git -C DIR switch --detach %s", head, commit)
		}
		return nil
	})
	return project, err
}

// worktreeAt checks that dir is a clean worktree of root's repository whose
// HEAD at accepts, and returns the project's directory in it and that HEAD.
// prepare is the command that makes one.
func worktreeAt(ctx context.Context, root, dir, prepare string, at func(head string) error) (string, string, error) {
	repository, err := gitread.Repository(ctx, root)
	if err != nil {
		return "", "", err
	}
	_, prefix, err := gitread.Worktree(ctx, root)
	if err != nil {
		return "", "", err
	}
	if dir, err = filepath.Abs(dir); err != nil {
		return "", "", err
	}
	if other, err := gitread.Repository(ctx, dir); err != nil || other != repository {
		return "", "", fmt.Errorf("%s is not a worktree of this repository; prepare one with %s", dir, prepare)
	}
	head, err := gitread.Commit(ctx, dir, "HEAD")
	if err != nil {
		return "", "", err
	}
	if err := at(head); err != nil {
		return "", "", fmt.Errorf("%s: %w", dir, err)
	}
	dirty, err := gitread.Uncommitted(ctx, dir)
	if err != nil {
		return "", "", err
	}
	if len(dirty) > 0 {
		return "", "", fmt.Errorf("%s has uncommitted changes: %s; remove or ignore them, since the run would test them too", dir, listFiles(dirty))
	}
	top, _, err := gitread.Worktree(ctx, dir)
	if err != nil {
		return "", "", err
	}
	return filepath.Join(top, prefix), head, nil
}
