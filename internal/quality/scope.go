package quality

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/z-fenix/mulix-coding/internal/gitread"
)

// A suite's scope (套件范围, ADR 0015) is how much of itself it ran in the
// final run. A suite that declares impact picks its tests by the change and
// says so; one that does not is taken to run whole.
const (
	ScopeWhole    = "whole"
	ScopeSelected = "selected"
	// ScopeNone means the suite tested nothing because the change does not
	// touch it. It is never a pass.
	ScopeNone = "none"
	// ScopeNamed (只跑点名) and ScopeQueued (留给队列) are what a change's own
	// final run takes of a suite under a merge queue (ADR 0020): only the tests
	// its acceptance mapping names, or nothing.
	ScopeNamed  = "named"
	ScopeQueued = "queued"
)

// IncludeTestsEnv is the variable through which the final run hands a suite
// that selects by impact the tests the change names there, in the form of
// TestsEnv. Whatever else the suite selects, it must run them.
const IncludeTestsEnv = "MULIX_INCLUDE_TESTS"

// Impact declares that a suite selects its tests by the change's impact.
// Paths are the files it covers: when the change touches one, the suite
// cannot report that it is not applicable.
type Impact struct {
	Paths []string `yaml:"paths" json:"paths"`
}

func (i Impact) validate() error {
	if len(i.Paths) == 0 {
		return fmt.Errorf("impact needs at least one path pattern")
	}
	return validatePatterns("impact", i.Paths)
}

func validatePatterns(field string, patterns []string) error {
	for _, pattern := range patterns {
		invalid := strings.TrimSpace(pattern) != pattern || strings.HasPrefix(pattern, "!") || strings.Contains(pattern, `\`)
		for _, part := range strings.Split(pattern, "/") {
			_, err := path.Match(part, "")
			invalid = invalid || err != nil || part == "" || part == "." || part == ".." || part != "**" && strings.Contains(part, "**")
		}
		if invalid {
			return fmt.Errorf("%s path pattern %q must be relative to the project root, like web/** or **/*.css: no leading or trailing slash, no ! or backslash, and ** only as a whole segment", field, pattern)
		}
	}
	return nil
}

// touched lists the files the impact paths cover.
func (i Impact) touched(files []string) []string { return matching(i.Paths, files) }

// matching lists the files that any of the patterns covers.
func matching(patterns, files []string) []string {
	var out []string
	for _, file := range files {
		parts := strings.Split(file, "/")
		if slices.ContainsFunc(patterns, func(pattern string) bool { return covers(strings.Split(pattern, "/"), parts) }) {
			out = append(out, file)
		}
	}
	return out
}

// covers matches a pattern against a file segment by segment. A pattern that
// matches one of the file's directories covers the file too: naming a
// directory must not quietly cover nothing.
func covers(pattern, file []string) bool {
	if len(pattern) == 0 {
		return true
	}
	if pattern[0] == "**" {
		for i := range len(file) + 1 {
			if covers(pattern[1:], file[i:]) {
				return true
			}
		}
		return false
	}
	if len(file) == 0 {
		return false
	}
	ok, _ := path.Match(pattern[0], file[0])
	return ok && covers(pattern[1:], file[1:])
}

// listFiles joins files for a message, the first 20 by name.
func listFiles(files []string) string {
	const limit = 20
	if len(files) <= limit {
		return strings.Join(files, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(files[:limit], ", "), len(files)-limit)
}

// suiteScope is the scope line a suite prints among its results.
type suiteScope struct {
	Scope  string `json:"scope"`
	Reason string `json:"reason"`
}

func parseScope(line []byte) (*suiteScope, error) {
	var s suiteScope
	dec := json.NewDecoder(bytes.NewReader(line))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&s); err != nil {
		return nil, fmt.Errorf("invalid scope line: %w", err)
	}
	if s.Scope != ScopeWhole && s.Scope != ScopeSelected && s.Scope != ScopeNone {
		return nil, fmt.Errorf("a suite's scope must be whole, selected or none, got %q", s.Scope)
	}
	// The reason goes on one line of the report.
	s.Reason = oneLine(s.Reason)
	if s.Scope == ScopeNone && !concrete(s.Reason) {
		return nil, fmt.Errorf("scope none needs a reason")
	}
	return &s, nil
}

// takeScope records the scope a suite reported. Only the final run needs it:
// a baseline run already says which tests it asked for.
func (r *SuiteResult) takeScope(s Suite, reported *suiteScope, final bool) error {
	switch {
	case s.Impact == nil && reported != nil:
		return fmt.Errorf("suite %s reports a scope but declares no impact; declare its impact paths in the quality policy", s.ID)
	case s.Impact == nil || !final:
		return nil
	case reported == nil:
		return fmt.Errorf(`suite %s declares impact but reported no scope; in the final run it prints one {"scope":"whole|selected|none","reason":"…"} line`, s.ID)
	}
	r.Scope, r.ScopeReason = reported.Scope, reported.Reason
	if r.Scope == ScopeNone && len(r.Tests) != 0 {
		return fmt.Errorf("suite %s reports that it is not applicable but also %d test result(s)", s.ID, len(r.Tests))
	}
	return nil
}

// notApplicable reports whether the suite tested nothing and nothing speaks
// against that.
func (s SuiteResult) notApplicable() bool { return s.Scope == ScopeNone && s.passed() }

// checkScopeRecorded requires a final run's result to carry a scope exactly
// when the policy's suite selects by impact, or leaves tests to the queue.
func checkScopeRecorded(policy Policy, s Suite, r SuiteResult) error {
	ok := (s.Impact != nil) == (r.Scope != "") && r.Scope != ScopeNamed && r.Scope != ScopeQueued
	if policy.Queue {
		ok = r.Scope == ScopeQueued || r.Scope == ScopeNamed && !s.EveryChange || r.Scope == "" && s.EveryChange
	}
	if !ok {
		return fmt.Errorf("verification does not record the scope of suite %s as the current policy needs; run mulix verify again", s.ID)
	}
	return nil
}

// selects reports whether a suite picks its tests by the change's impact.
func (p Policy) selects() bool {
	return slices.ContainsFunc(p.Suites, func(s Suite) bool { return s.Impact != nil })
}

// ChangeBase returns the commit the change is compared with: where HEAD and
// the policy's base parted. It is empty when no suite selects by impact, and
// reads only local refs: mulix never fetches.
func ChangeBase(ctx context.Context, root string, policy Policy) (string, error) {
	if !policy.selects() {
		return "", nil
	}
	return BaseCommit(ctx, root, policy)
}

// BaseCommit is the commit where the change left the policy's base.
func BaseCommit(ctx context.Context, root string, policy Policy) (string, error) {
	if policy.Base == "" {
		return "", fmt.Errorf("%s declares no base; add base: the target branch the change is compared with, e.g. origin/main", PolicyPath)
	}
	target, err := gitread.Commit(ctx, root, policy.Base)
	if err != nil {
		return "", fmt.Errorf("quality policy base %q is not a commit in this repository; fetch it or correct base in %s: %w", policy.Base, PolicyPath, err)
	}
	head, err := gitread.Commit(ctx, root, "HEAD")
	if err != nil {
		return "", err
	}
	base, err := gitread.MergeBase(ctx, root, head, target)
	if err != nil {
		return "", fmt.Errorf("compare the change with quality policy base %q: %w", policy.Base, err)
	}
	return base, nil
}

// changedFiles lists the change's files since base, without the workflow's
// own output.
func changedFiles(ctx context.Context, p Project, base string) ([]string, error) {
	files, err := gitread.ChangedFiles(ctx, p.Root, base)
	return slices.DeleteFunc(files, excluded), err
}

// ForFinal returns the contract of the final run: the acceptance mapping it
// judges, and the mapped tests in suites that select by impact, or that run
// only the named tests under a merge queue: those suites must run them.
func (c Contract) ForFinal(mapping []AcceptanceEntry) Contract {
	c.acceptance, c.included = mapping, nil
	selects := map[string]bool{}
	for _, s := range c.Policy().Suites {
		selects[s.ID] = s.Impact != nil || c.Policy().Queue && !s.EveryChange
	}
	for _, e := range mapping {
		if t := (TestRef{Suite: e.Suite, Test: e.Test}); selects[e.Suite] && !slices.Contains(c.included, t) {
			c.included = append(c.included, t)
		}
	}
	return c
}

// includedTests are the tests of one suite the final run must include.
func (c Contract) includedTests(suite string) []TestRef {
	return slices.DeleteFunc(slices.Clone(c.included), func(t TestRef) bool { return t.Suite != suite })
}

// ranAll reports whether the result holds every given test as executed.
func (s SuiteResult) ranAll(tests []TestRef) bool {
	ran := map[string]bool{}
	for _, t := range s.Tests {
		ran[t.Name] = t.Status != "skip"
	}
	return !slices.ContainsFunc(tests, func(t TestRef) bool { return !ran[t.Test] })
}
