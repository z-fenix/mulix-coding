package quality

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/z-fenix/mulix-coding/internal/gitread"
)

// A suite may need an environment this machine does not have. It declares its
// own preflight, and when that fails a human may let the change merge before
// the suite ran (套件欠账, ADR 0017). The change then archives only once the
// suite passed on the target branch after the merge.

// OwedSuite is a human's decision to leave one suite out of the final run. It
// holds until the suite's definition or its preflight changes, the change is
// amended or the suite runs.
type OwedSuite struct {
	Suite string `yaml:"suite" json:"suite"`
	// Definition is the digest of the suite's definition, preflight included.
	Definition string `yaml:"definition_sha256" json:"definition_sha256"`
	Reason     string `yaml:"reason" json:"reason"`
	// Preflight says how the suite's preflight failed when the human decided.
	Preflight string    `yaml:"preflight" json:"preflight"`
	At        time.Time `yaml:"at" json:"at"`
}

func (o OwedSuite) same(b OwedSuite) bool {
	return o.Suite == b.Suite && o.Definition == b.Definition && o.Reason == b.Reason && o.Preflight == b.Preflight && o.At.Equal(b.At)
}

// owedDefinition covers the preflight, which suiteDigest leaves out: a new
// one may find the environment the old one missed.
func owedDefinition(s Suite) string {
	return Digest([]byte("mulix.owed.v1\x00" + preflightDigest(s.Preflight) + "\x00" + suiteDigest(s)))
}

// OwedInForce are the decisions whose suite is still defined as it was.
func OwedInForce(policy Policy, owed []OwedSuite) []OwedSuite {
	return slices.DeleteFunc(slices.Clone(owed), func(o OwedSuite) bool {
		s, ok := policy.suite(o.Suite)
		return !ok || s.Preflight == nil || owedDefinition(s) != o.Definition
	})
}

func (p Policy) suite(id string) (Suite, bool) {
	i := slices.IndexFunc(p.Suites, func(s Suite) bool { return s.ID == id })
	if i < 0 {
		return Suite{}, false
	}
	return p.Suites[i], true
}

// MissingSuite is a suite whose own preflight did not pass.
type MissingSuite struct {
	Suite string
	Err   error
}

// MissingSuitesError lists suites whose environment is missing and that no
// human let the change owe. Like a PreflightError it is no test result.
type MissingSuitesError struct {
	Suites []MissingSuite
}

func (e *MissingSuitesError) Error() string {
	var lines []string
	for _, m := range e.Suites {
		lines = append(lines, fmt.Sprintf("suite %s: %v", m.Suite, m.Err))
	}
	return fmt.Sprintf("preflight failed: %s; the environment is not ready, so no suite ran and the change's state is unchanged (this is not a test result)", strings.Join(lines, "; "))
}

// RunSuitePreflights runs the preflight of every suite that declares one, or
// of those named, and returns the suites whose environment is missing.
func RunSuitePreflights(ctx context.Context, p Project, policy Policy, only []string, out io.Writer) ([]MissingSuite, error) {
	return policy.suitePreflightsAt(ctx, p.Root, only, nil, out)
}

func (p Policy) suitePreflightsAt(ctx context.Context, root string, only []string, at *elsewhere, out io.Writer) ([]MissingSuite, error) {
	var missing []MissingSuite
	// Suites often need the same environment: ask once.
	seen := map[string]error{}
	for _, s := range p.Suites {
		if s.Preflight == nil || only != nil && !slices.Contains(only, s.ID) {
			continue
		}
		key := preflightDigest(s.Preflight)
		err, known := seen[key]
		if !known {
			err = s.Preflight.runAt(ctx, root, at, out, out)
			seen[key] = err
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil {
			missing = append(missing, MissingSuite{Suite: s.ID, Err: err})
		}
	}
	return missing, nil
}

// WithOwed attaches the suites the final run leaves out: every missing one, if
// a human let the change owe it, or in any case under a merge queue, which
// runs them before the change merges (ADR 0020).
func (c Contract) WithOwed(policy Policy, missing []MissingSuite, owed []OwedSuite) (Contract, error) {
	inForce := OwedInForce(policy, owed)
	c.owed, c.missing = nil, nil
	if policy.Queue {
		c.missing = missing
		return c, nil
	}
	var refused []MissingSuite
	for _, m := range missing {
		i := slices.IndexFunc(inForce, func(o OwedSuite) bool { return o.Suite == m.Suite })
		if i < 0 {
			refused = append(refused, m)
			continue
		}
		c.owed = append(c.owed, inForce[i])
	}
	if len(refused) > 0 {
		return c, &MissingSuitesError{Suites: refused}
	}
	return c, nil
}

func (c Contract) owes(suite string) *OwedSuite {
	i := slices.IndexFunc(c.owed, func(o OwedSuite) bool { return o.Suite == suite })
	if i < 0 {
		return nil
	}
	o := c.owed[i]
	return &o
}

// CheckOwedMapping requires a test for every criterion in a suite the final
// run does not leave out: each has one that passed before the change merges.
func (c Contract) CheckOwedMapping(mapping []AcceptanceEntry) error {
	var ids []string
	for _, o := range c.owed {
		ids = append(ids, o.Suite)
	}
	if only := provenOnlyBy(c, mapping, ids); len(only) > 0 {
		return fmt.Errorf("only owed suites could prove %s, and each criterion needs a test that passes before the change merges; map one from another suite, or run on a machine that has the environment", strings.Join(only, "; "))
	}
	return nil
}

// provenOnlyBy lists the criteria whose mapped tests are all in the suites.
func provenOnlyBy(c Contract, mapping []AcceptanceEntry, suites []string) []string {
	var out []string
	for _, a := range c.Criteria {
		var tests []string
		elsewhere := false
		for _, e := range mapping {
			if e.Criterion != a.ID {
				continue
			}
			if !slices.Contains(suites, e.Suite) {
				elsewhere = true
				break
			}
			tests = append(tests, fmt.Sprintf("`%s` `%s`", e.Suite, e.Test))
		}
		if !elsewhere && len(tests) > 0 {
			out = append(out, fmt.Sprintf("%s (%s)", a.ID, strings.Join(tests, ", ")))
		}
	}
	return out
}

// SuiteFailure is a suite that ran and failed in a final run on Source, the
// digest of the delivered content.
type SuiteFailure struct {
	Suite  string `yaml:"suite" json:"suite"`
	Source string `yaml:"source" json:"source"`
	Run    string `yaml:"run" json:"run"`
	// Definition is the digest of the suite's definition; contract 12 recorded
	// neither it nor what follows. Failed are the tests that failed without a
	// waiver, none if the suite broke, and Waived is the digest of those with
	// one.
	Definition string   `yaml:"definition_sha256,omitempty" json:"definition_sha256,omitempty"`
	Failed     []string `yaml:"failed,omitempty" json:"failed,omitempty"`
	Waived     string   `yaml:"waived_sha256,omitempty" json:"waived_sha256,omitempty"`
	// Passed says that the suite has passed on that content since.
	Passed bool `yaml:"passed,omitempty" json:"passed,omitempty"`
}

// AddSuiteFailures records which suites failed in final. It outlives the
// run record, which the next attempt replaces: a suite that failed cannot be owed
// on the same content once its environment is gone, and one that passes on it
// later is unstable (ADR 0019). A run that did not finish changes nothing.
func AddSuiteFailures(failures []SuiteFailure, final RunRecord) []SuiteFailure {
	out := slices.Clone(failures)
	for _, s := range final.Suites {
		if s.unrun() || s.Incomplete != "" || final.Snapshot.Source == "" {
			continue
		}
		passed := s.passedWith(final.Waivers)
		at := slices.IndexFunc(out, func(f SuiteFailure) bool { return f.Suite == s.ID && f.Source == final.Snapshot.Source })
		if !passed || s.FirstAttempt != nil && s.ReusedFrom == "" {
			if at >= 0 {
				out = slices.Delete(out, at, at+1)
			}
			failure := SuiteFailure{Suite: s.ID, Source: final.Snapshot.Source, Run: final.ID, Definition: s.Definition, Waived: waivedDigest(final.Waivers), Passed: passed}
			if passed {
				failure.Failed = s.FirstAttempt.Failed
			} else if s.broken() == "" {
				failure.Failed = s.unwaived(final.Waivers)
			}
			out = append(out, failure)
		} else if at >= 0 {
			out[at].Passed = true
		}
	}
	return out
}

// waived reports whether a human has let every test of the failure fail since,
// so that it says nothing about the suite's stability.
func (f SuiteFailure) waived(waivers []BaselineWaiver) bool {
	return len(f.Failed) > 0 && !slices.ContainsFunc(f.Failed, func(test string) bool {
		return !slices.ContainsFunc(waivers, func(w BaselineWaiver) bool { return w.names(f.Suite, test) })
	})
}

// NewOwedSuite checks a human's decision to owe one suite; everything but the
// suite's preflight, which the caller runs and records. source is the digest
// of the delivered content now.
func NewOwedSuite(c Contract, policy Policy, mapping []AcceptanceEntry, owed []OwedSuite, failures []SuiteFailure, source, suite, reason string) (OwedSuite, error) {
	if policy.Queue {
		return OwedSuite{}, fmt.Errorf("the project has a merge queue, so no suite is owed: mulix verify leaves one whose environment is missing to the queue, which runs it before the change merges")
	}
	s, ok := policy.suite(suite)
	if !ok {
		return OwedSuite{}, fmt.Errorf("the quality policy has no suite %q", suite)
	}
	if s.Preflight == nil {
		return OwedSuite{}, fmt.Errorf("suite %s declares no preflight, so mulix cannot tell a missing environment from a failure; only a suite whose own preflight fails can be owed", suite)
	}
	if reason = oneLine(reason); !concrete(reason) {
		return OwedSuite{}, fmt.Errorf("an owed suite needs --reason: why it cannot run before the change merges, in the human's words")
	}
	if i := slices.IndexFunc(failures, func(f SuiteFailure) bool { return f.Suite == suite && f.Source == source && !f.Passed }); i >= 0 {
		return OwedSuite{}, fmt.Errorf("suite %s ran and failed on this very content in final run %s, so it cannot be owed: fix the failure, or show it on the base commit with mulix baseline run", suite, failures[i].Run)
	}
	ids := []string{suite}
	for _, o := range OwedInForce(policy, owed) {
		ids = append(ids, o.Suite)
	}
	if only := provenOnlyBy(c, mapping, ids); len(only) > 0 {
		return OwedSuite{}, fmt.Errorf("suite %s cannot be owed: no other suite would prove %s, and each criterion needs a test that passes before the change merges; map one from another suite, or run on a machine that has the environment", suite, strings.Join(only, "; "))
	}
	return OwedSuite{Suite: suite, Definition: owedDefinition(s), Reason: reason, At: time.Now().UTC()}, nil
}

// AddOwed records o, replacing an earlier decision about the same suite.
func AddOwed(owed []OwedSuite, o OwedSuite) []OwedSuite {
	return append(slices.DeleteFunc(slices.Clone(owed), func(b OwedSuite) bool { return b.Suite == o.Suite }), o)
}

// RemainingOwed drops the decisions final ended: those whose suite ran in it,
// whatever came out, and those whose suite is defined anew. Under a merge queue
// that run owes nothing.
func RemainingOwed(policy Policy, owed []OwedSuite, final RunRecord) []OwedSuite {
	if policy.Queue && len(final.OwedSuites()) == 0 {
		return nil
	}
	return slices.DeleteFunc(OwedInForce(policy, owed), func(o OwedSuite) bool {
		return slices.ContainsFunc(final.Suites, func(s SuiteResult) bool { return s.ID == o.Suite && !s.unrun() })
	})
}

// OwedSuites are the suites the run left out.
func (r RunRecord) OwedSuites() []OwedSuite {
	var out []OwedSuite
	for _, s := range r.Suites {
		if s.Owed != nil {
			out = append(out, *s.Owed)
		}
	}
	return out
}

// owedResult stands in the run record for a suite the final run left out.
func owedResult(s Suite, o OwedSuite) SuiteResult {
	return SuiteResult{ID: s.ID, Command: slices.Clone(s.Command), CWD: s.CWD, Format: s.Format, ExitCode: -1, Definition: suiteDigest(s), Owed: &o}
}

// checkOwedResult requires a suite left out to be nothing but that.
func checkOwedResult(s SuiteResult) error {
	if !concrete(s.Owed.Reason) || s.Owed.Suite != s.ID || s.Error != "" || s.Scope != "" || len(s.Tests) != 0 || s.Passed+s.Failed+s.Skipped != 0 {
		return fmt.Errorf("suite %s is owed only with a reason and without results", s.ID)
	}
	return nil
}

// OwedPayment is what archive accepts for an owed suite: a pass on the merge
// result or a later commit of the target branch.
type OwedPayment struct {
	Suite  string `yaml:"suite"`
	Commit string `yaml:"commit"`
	// Definition is the suite's digest when the suite itself ran there. A
	// suite that selects by impact is paid by the full backstop instead,
	// which Backstop describes.
	Definition string    `yaml:"definition_sha256,omitempty"`
	Backstop   string    `yaml:"backstop,omitempty"`
	Passed     int       `yaml:"passed,omitempty"`
	Skipped    int       `yaml:"skipped,omitempty"`
	At         time.Time `yaml:"at"`
}

func (p OwedPayment) String() string {
	if p.Backstop != "" {
		return fmt.Sprintf("`%s` passed on %s with the full backstop: %s", p.Suite, p.Commit, p.Backstop)
	}
	return fmt.Sprintf("`%s` passed on %s: passed %d, skipped %d", p.Suite, p.Commit, p.Passed, p.Skipped)
}

// PaidByBackstop reports whether the full backstop pays the suite: it must
// pass anyway, and on the target branch there is no change to select tests by.
func PaidByBackstop(policy Policy, suite string) bool {
	s, ok := policy.suite(suite)
	return ok && s.Impact != nil
}

// BackstopPayment is an owed suite the full backstop paid.
func BackstopPayment(suite string, e RegressionEvidence) OwedPayment {
	return OwedPayment{Suite: suite, Commit: e.Commit, Backstop: e.String(), At: e.At}
}

// SuiteResults lists this machine's results of the suite that cover merged,
// the change's merge result, the newest first.
func SuiteResults(ctx context.Context, p Project, policy Policy, suite, merged string) ([]RegressionResult, error) {
	s, ok := policy.suite(suite)
	if !ok {
		return nil, fmt.Errorf("the quality policy has no suite %q", suite)
	}
	return localResults(ctx, p.Root, afterMerge(s, p.Change), merged)
}

// Covers reports whether commit contains merged.
func Covers(ctx context.Context, root, merged, commit string) (bool, error) {
	return gitread.IsAncestor(ctx, root, merged, commit)
}

// Payment is what a result that passed is worth.
func (r RegressionResult) Payment() (OwedPayment, bool) {
	if !r.Passed() {
		return OwedPayment{}, false
	}
	return OwedPayment{Suite: r.Suite.ID, Commit: r.Commit, Definition: r.Definition, Passed: r.Suite.Passed, Skipped: r.Suite.Skipped, At: r.Finished}, true
}

// Pays reports whether the payment covers the owed suite as it is defined now.
func (p OwedPayment) Pays(policy Policy, change, suite string) bool {
	s, ok := policy.suite(suite)
	return ok && p.Suite == suite && p.Backstop == "" && p.Definition == afterMerge(s, change)
}

// AddPayment records p, replacing an earlier payment of the same suite.
func AddPayment(payments []OwedPayment, p OwedPayment) []OwedPayment {
	return append(slices.DeleteFunc(slices.Clone(payments), func(o OwedPayment) bool { return o.Suite == p.Suite }), p)
}

const owedStage = "owed"

// OwedRun is what RunOwed saw.
type OwedRun struct {
	Commit  string
	Results []RegressionResult
	// Missing are the suites whose environment is not here either; nothing
	// was recorded for them.
	Missing []MissingSuite
}

// RunOwed runs the named suites, whole, in checkout: a clean worktree of the
// repository at merged or a later commit of the policy's base. The result of
// each stays on this machine for every change merged into that commit. The
// caller prepares the checkout and holds the verification lock.
func RunOwed(ctx context.Context, p Project, policy Policy, suites []string, checkout, merged, scratch string, log io.Writer) (OwedRun, error) {
	var run OwedRun
	target, err := openTarget(ctx, p, policy, checkout, merged)
	if err != nil {
		return run, err
	}
	run.Commit = target.commit
	// The environment has to be there for the tree the suites run in.
	there := Project{Root: target.dir, Change: p.Change}
	if err := RunPreflight(ctx, there, policy, log); err != nil {
		return run, err
	}
	if run.Missing, err = RunSuitePreflights(ctx, there, policy, suites, log); err != nil {
		return run, err
	}
	for _, s := range policy.Suites {
		if !slices.Contains(suites, s.ID) || slices.ContainsFunc(run.Missing, func(m MissingSuite) bool { return m.Suite == s.ID }) {
			continue
		}
		fmt.Fprintf(log, "owed suite: running %s on %s\n", s.ID, target.commit)
		result, err := target.run(ctx, s, owedStage, scratch)
		if err != nil {
			return run, err
		}
		run.Results = append(run.Results, result)
	}
	return run, nil
}

// targetCheckout is a clean worktree of the target branch after the merge.
// base is that branch.
type targetCheckout struct {
	project                Project
	base, checkout, merged string
	repository, commit     string
	// dir is the project's directory in the worktree.
	dir string
	// idle are the idle cores before the first suite ran there.
	idle int
}

func openTarget(ctx context.Context, p Project, policy Policy, checkout, merged string) (targetCheckout, error) {
	t := targetCheckout{project: p, checkout: checkout, merged: merged}
	var err error
	if t.base, err = targetBranch(ctx, p, policy.Base, merged); err != nil {
		return t, err
	}
	if t.repository, err = gitread.Repository(ctx, p.Root); err != nil {
		return t, err
	}
	t.idle = idleCores()
	t.dir, t.commit, err = t.check(ctx)
	return t, err
}

func (t targetCheckout) check(ctx context.Context) (string, string, error) {
	return worktreeAt(ctx, t.project.Root, t.checkout, "git worktree add --detach DIR "+t.base, func(head string) error {
		return regressionCommit(ctx, t.project.Root, t.base, t.merged, head)
	})
}

// there is the change's project in the checkout.
func (t targetCheckout) there() Project {
	p := t.project
	p.Root = t.dir
	return p
}

// afterMerge tells the suite's results on the target branch from any other's.
// A Karate suite runs the change's own scenarios.
func afterMerge(s Suite, change string) string {
	if s.Format == KarateFormat {
		return Digest([]byte(suiteDigest(s) + "\x00" + change))
	}
	return suiteDigest(s)
}

// run executes one suite there and keeps its result, unless the run changed
// the checkout.
func (t targetCheckout) run(ctx context.Context, s Suite, stage, scratch string) (RegressionResult, error) {
	id, err := newRunID()
	if err != nil {
		return RegressionResult{}, err
	}
	result := RegressionResult{Repository: t.repository, Commit: t.commit, Definition: afterMerge(s, t.project.Change), Change: t.project.Change, Started: time.Now().UTC(), Output: filepath.Join(scratch, id)}
	var inputs Snapshot
	if s.Format == KarateFormat {
		c := Contract{version: &contractVersion{policy: Policy{Suites: []Suite{s}}}}
		if inputs.Karate, err = karateDigest(c); err != nil {
			return result, err
		}
		if _, inputs.KarateSources, err = testInputs(t.there(), c); err != nil {
			return result, err
		}
	}
	result.Suite = execution{p: t.there(), stage: stage, scratch: scratch, snapshot: inputs, idle: t.idle}.alone(ctx, s, id).SuiteResult
	result.Suite.Definition = result.Definition
	if err := ctx.Err(); err != nil {
		return result, err
	}
	result.Finished = time.Now().UTC()
	if _, after, err := t.check(ctx); err != nil || after != t.commit {
		if err == nil {
			err = errors.New("its HEAD moved to " + after)
		}
		what := "suite " + s.ID
		if s.regression {
			what = "the full backstop"
		}
		return result, fmt.Errorf("check the checkout after %s: %w; its result was not recorded", what, err)
	}
	result.Suite.Tests = slices.DeleteFunc(result.Suite.Tests, func(t TestResult) bool { return t.Status != "fail" })
	return result, saveRegression(result)
}
