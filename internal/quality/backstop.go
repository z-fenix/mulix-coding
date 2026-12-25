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
	"github.com/z-fenix/mulix-coding/internal/gitwrite"
)

// Every change has a full backstop (ADR 0018). A project that declares
// `regression` says itself what runs every test; for any other it is every
// suite of the quality policy, as the target branch has it. Neither is needed
// when the final run saw exactly what merged and ran every suite whole.

// everySuite is the definition of a backstop that ran every suite. The commit
// it ran on fixes the policy. Karate scenarios are a change's own, so with a
// Karate suite the result serves that change alone.
func everySuite(change string) string {
	return Digest([]byte("mulix.every-suite.v1\x00" + change))
}

// FinalRunGap says what the final run left to test on merged, the change's
// merge result, or returns "" when it ran every suite whole on that very
// content. Owed suites are not its to tell: they are paid on their own. Under a
// merge queue there is always a gap: the queue runs every test (ADR 0020).
func FinalRunGap(ctx context.Context, p Project, policy Policy, run *RunRecord, merged string) string {
	if policy.Queue {
		return "the project has a merge queue, and a change's own final run never stands for a run of every test"
	}
	if run == nil || !run.Success {
		return "no final run passed"
	}
	for _, s := range run.Suites {
		if s.Scope != "" && s.Scope != ScopeWhole {
			if s.Scope == ScopeNamed || s.queued() {
				return fmt.Sprintf("the change's final run left suite %s to the merge queue, in whole or in part (scope %s)", s.ID, s.Scope)
			}
			return fmt.Sprintf("suite %s ran only the tests that the change touches (scope %s)", s.ID, s.Scope)
		}
	}
	if !run.Committed {
		return "the final run saw uncommitted content"
	}
	top, prefix, err := gitread.Worktree(ctx, p.Root)
	if err != nil {
		return err.Error()
	}
	if prefix = filepath.ToSlash(prefix); prefix != "" {
		prefix += "/"
	}
	names, err := gitread.DiffNames(ctx, top, run.Snapshot.Revision, merged)
	if err != nil {
		return fmt.Sprintf("this clone cannot compare merge result %s with what the final run tested (%v)", merged, err)
	}
	names = slices.DeleteFunc(names, func(name string) bool {
		rel, ok := strings.CutPrefix(name, prefix)
		return ok && excluded(rel)
	})
	if len(names) > 0 {
		return "what merged differs from what the final run tested: " + listFiles(names)
	}
	return ""
}

// targetBranch names the target branch as this clone has it: the policy's base
// or, without one, the recorded integration target where it holds merged.
func targetBranch(ctx context.Context, p Project, base, merged string) (string, error) {
	if base != "" {
		return base, nil
	}
	branch, ok := strings.CutPrefix(p.Target, "refs/heads/")
	if !ok {
		return "", fmt.Errorf("mulix cannot tell the target branch; name it as base in %s, or record it with mulix integration target", PolicyPath)
	}
	refs, err := gitread.Refs(ctx, p.Root, p.Target, "refs/remotes/*/"+branch)
	if err != nil {
		return "", err
	}
	var best gitread.Ref
	for _, ref := range refs {
		if has, err := gitread.IsAncestor(ctx, p.Root, merged, ref.OID); err != nil || !has {
			continue
		}
		if later, err := gitread.IsAncestor(ctx, p.Root, best.OID, ref.OID); best.OID == "" || err == nil && later {
			best = ref
		}
	}
	if best.OID == "" {
		return "", fmt.Errorf("no branch %s in this clone contains the change's merge result %s; fetch it", branch, merged)
	}
	return strings.TrimPrefix(strings.TrimPrefix(best.Name, "refs/heads/"), "refs/remotes/"), nil
}

// FetchTarget asks the remotes for the target branch's newest commit. A target
// this repository keeps itself needs none.
func FetchTarget(ctx context.Context, p Project, policy Policy) error {
	var refs []string
	if policy.Base != "" {
		name, err := gitread.FullName(ctx, p.Root, policy.Base)
		if err != nil {
			return err
		}
		refs = append(refs, name)
	} else if branch, ok := strings.CutPrefix(p.Target, "refs/heads/"); ok {
		known, err := gitread.Refs(ctx, p.Root, "refs/remotes/*/"+branch)
		if err != nil {
			return err
		}
		for _, ref := range known {
			refs = append(refs, ref.Name)
		}
	}
	var failed error
	for _, ref := range refs {
		if remote, branch, ok := gitread.RemoteBranch(ctx, p.Root, ref); ok {
			failed = errors.Join(failed, gitwrite.Fetch(ctx, p.Root, remote, branch))
		}
	}
	return failed
}

// AdvanceCheckout moves checkout, a clean worktree on no branch, to the newest
// commit of the target branch this clone knows, and returns the commits it
// moved between, both "" when it stayed: it is there already, or on a branch
// that is not mulix's to move.
func AdvanceCheckout(ctx context.Context, p Project, policy Policy, checkout, merged string) (from, to string, err error) {
	branch, err := targetBranch(ctx, p, policy.Base, merged)
	if err != nil {
		return "", "", err
	}
	_, head, err := worktreeAt(ctx, p.Root, checkout, "git worktree add --detach DIR "+branch, func(string) error { return nil })
	if err != nil {
		return "", "", err
	}
	tip, err := gitread.Commit(ctx, p.Root, branch)
	if err != nil {
		return "", "", fmt.Errorf("target branch %q is not a commit in this repository; fetch it: %w", branch, err)
	}
	if on, err := gitread.Branch(ctx, checkout); err != nil || on != "" || head == tip {
		return "", "", err
	}
	if has, err := gitread.IsAncestor(ctx, p.Root, merged, tip); err != nil || !has {
		return "", "", fmt.Errorf("%s (%s) does not contain the change's merge result %s; fetch it", branch, tip, merged)
	}
	return head, tip, gitwrite.SwitchDetached(ctx, checkout, tip)
}

// runEverySuite runs, in the checkout, every suite of the policy it holds that
// has not passed on this commit yet, and keeps each result and, once every
// suite has one, their sum. An owed suite is paid by it like any other. Where
// the target branch declares a regression command by now, that is every test.
func (t targetCheckout) runEverySuite(ctx context.Context, scratch string, log io.Writer) (RegressionResult, error) {
	result := RegressionResult{Repository: t.repository, Commit: t.commit, Definition: everySuite(""), Change: t.project.Change, Started: time.Now().UTC(), Output: scratch}
	there := t.there()
	policy, err := LoadPolicy(there.Root)
	if err != nil {
		return result, fmt.Errorf("the quality policy on %s: %w", t.commit, err)
	}
	if reg := policy.Regression; reg != nil && len(reg.Command) > 0 {
		policy.Suites = []Suite{reg.suite()}
	}
	if err := RunPreflight(ctx, there, policy, log); err != nil {
		return result, err
	}
	done, open := map[string]RegressionResult{}, []string{}
	for _, s := range policy.Suites {
		if s.Format == KarateFormat {
			result.Definition = everySuite(t.project.Change)
		}
		if r, ok := loadRegression(t.repository, t.commit, afterMerge(s, t.project.Change)); ok && r.Passed() {
			done[s.ID] = r
		} else {
			open = append(open, s.ID)
		}
	}
	missing, err := RunSuitePreflights(ctx, there, policy, open, log)
	if err != nil {
		return result, err
	}
	for _, s := range policy.Suites {
		if slices.ContainsFunc(missing, func(m MissingSuite) bool { return m.Suite == s.ID }) {
			continue
		}
		r, known := done[s.ID]
		if known {
			fmt.Fprintf(log, "full backstop: %s (already on this machine)\n", r)
		} else {
			fmt.Fprintf(log, "full backstop: running suite %s on %s\n", s.ID, t.commit)
			if r, err = t.run(ctx, s, regressionStage, scratch); err != nil {
				return result, err
			}
			fmt.Fprintf(log, "full backstop: %s\n  Output: %s\n", r, r.Files())
		}
		result.Suites = append(result.Suites, r.Suite)
		result.Suite.Passed += r.Suite.Passed
		result.Suite.Failed += r.Suite.Failed
		result.Suite.Skipped += r.Suite.Skipped
		result.Suite.Seconds += r.Suite.Seconds
	}
	result.Suite.ID = RegressionSuiteID
	result.Finished = time.Now().UTC()
	if len(missing) > 0 {
		var lines []string
		for _, m := range missing {
			lines = append(lines, fmt.Sprintf("suite %s: %v", m.Suite, m.Err))
		}
		return result, fmt.Errorf("the full backstop needs every suite, and the environment of some is missing: %s; prepare it and run this again, which runs only what has not passed on %s", strings.Join(lines, "; "), t.commit)
	}
	return result, saveRegression(result)
}

// parts are the suites the result holds: the regression command, or every
// suite of a project without one.
func (r RegressionResult) parts() []SuiteResult {
	if len(r.Suites) > 0 {
		return r.Suites
	}
	return []SuiteResult{r.Suite}
}

// name is how a waiver and a baseline run name a failing test of a part.
func (r RegressionResult) name(s SuiteResult, test string) string {
	if len(r.Suites) > 0 {
		return s.ID + ":" + test
	}
	return test
}

// waiversOf are the waivers given for the part as it was defined there.
func (r RegressionResult) waiversOf(s SuiteResult, waivers []BaselineWaiver) []BaselineWaiver {
	definition := s.Definition
	if len(r.Suites) == 0 {
		definition = r.Definition
	}
	return slices.DeleteFunc(slices.Clone(waivers), func(w BaselineWaiver) bool { return w.Baseline.Definition != definition })
}

// Unfinished names the suites that did not finish and why, when no suite
// failed, or returns "" (ADR 0013).
func (r RegressionResult) Unfinished() string {
	var out []string
	for _, s := range r.parts() {
		if s.Incomplete != "" {
			out = append(out, r.about(s, s.Error))
		} else if !s.passed() {
			return ""
		}
	}
	return strings.Join(out, "; ")
}

func (r RegressionResult) about(s SuiteResult, why string) string {
	if len(r.Suites) > 0 {
		return "suite " + s.ID + ": " + oneLine(why)
	}
	return oneLine(why)
}
