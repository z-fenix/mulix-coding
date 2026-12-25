package quality

import (
	"context"
	"fmt"
	"slices"
	"strings"
)

// With a merge queue (合入队列, ADR 0020) a change's own final run proves the
// change alone: it runs whole only the suites every change runs, and of the
// others the tests its acceptance mapping names. The queue runs every test
// before anything merges, so whatever this run leaves out is not owed, but the
// run never stands for the full backstop either.

func (p Policy) validateQueue() error {
	if !p.Queue {
		return nil
	}
	if p.Base == "" {
		return fmt.Errorf("%s has queue: true, so it needs base: the branch on the forge that the queue pushes to, e.g. origin/main", PolicyPath)
	}
	if p.Regression != nil {
		return fmt.Errorf("%s has queue: true, so remove regression: the queue runs every suite whole before anything merges, and that is the full backstop", PolicyPath)
	}
	for _, s := range p.Suites {
		if s.Impact != nil {
			return fmt.Errorf("%s has queue: true, so remove impact from suite %s: a change runs the tests its acceptance mapping names, or the whole suite with every_change: true, and the queue runs the rest", PolicyPath, s.ID)
		}
		if s.Format == KarateFormat {
			return fmt.Errorf("%s has queue: true, but suite %s runs Karate scenarios, which belong to one change and cannot run for a batch; remove the suite or queue: true", PolicyPath, s.ID)
		}
	}
	return nil
}

// ownScope says how the change's own final run takes a suite under a queue:
// "" whole, ScopeNamed the tests in names, and ScopeQueued not at all, with the
// reason.
func (c Contract) ownScope(s Suite) (scope string, names []string, reason string) {
	if !c.Policy().Queue {
		return "", nil, ""
	}
	if why := c.absent(s.ID); why != "" {
		return ScopeQueued, nil, why
	}
	return c.wantedScope(s)
}

// absent says why the suite cannot run here, or returns "".
func (c Contract) absent(suite string) string {
	i := slices.IndexFunc(c.missing, func(m MissingSuite) bool { return m.Suite == suite })
	if i < 0 {
		return ""
	}
	return "its environment is missing here: " + oneLine(c.missing[i].Err.Error())
}

// wantedScope is ownScope where every environment is there.
func (c Contract) wantedScope(s Suite) (scope string, names []string, reason string) {
	if s.EveryChange {
		return "", nil, ""
	}
	for _, t := range c.includedTests(s.ID) {
		names = append(names, t.Test)
	}
	if len(names) == 0 {
		return ScopeQueued, nil, "the acceptance mapping names none of its tests"
	}
	return ScopeNamed, names, fmt.Sprintf("%d test(s) that the acceptance mapping names", len(names))
}

// CheckLeftToQueue refuses to leave a suite whose environment is missing to the
// queue when it has run and failed on the same content, source: that failure
// is known, and this run would hide it.
func (c Contract) CheckLeftToQueue(failures []SuiteFailure, source string) error {
	for _, m := range c.missing {
		i := slices.IndexFunc(failures, func(f SuiteFailure) bool { return f.Suite == m.Suite && f.Source == source && !f.Passed })
		if i < 0 {
			continue
		}
		which := ""
		if failed := failures[i].Failed; len(failed) > 0 {
			which = " (" + quoteTests(failed) + ")"
		}
		return fmt.Errorf("suite %s ran and failed on this very content in final run %s%s, and its environment is missing now: %w; the merge queue cannot make up for a failure that is known. Fix it, or get the environment ready and run mulix verify again. Nothing ran and nothing was recorded", m.Suite, failures[i].Run, which, m.Err)
	}
	return nil
}

// OwnSuites are the suites the change's final run takes something of, whose
// environment it needs, or nil for all of them.
func OwnSuites(policy Policy, mapping []AcceptanceEntry) []string {
	if !policy.Queue {
		return nil
	}
	own := []string{}
	for _, s := range policy.Suites {
		if s.EveryChange || slices.ContainsFunc(mapping, func(e AcceptanceEntry) bool { return e.Suite == s.ID }) {
			own = append(own, s.ID)
		}
	}
	return own
}

// own runs what the change's final run takes of the suite. Like whole, it
// releases the slot the caller took.
func (x execution) own(ctx context.Context, s Suite, id string) wholeRun {
	scope, names, reason := x.c.ownScope(s)
	if scope != ScopeNamed {
		return x.whole(ctx, s, id)
	}
	defer x.slots.release()
	run, err := newRunID()
	if err != nil {
		return wholeRun{SuiteResult: SuiteResult{ID: s.ID, ExitCode: -1, Error: err.Error()}}
	}
	result, _ := x.part(ctx, s, id, suitePart{run: run, tests: names})
	result.Scope, result.ScopeReason = scope, reason
	return wholeRun{SuiteResult: result, named: true}
}

// leftToQueue stands in the run record for a suite the final run did not run.
func leftToQueue(s Suite, reason string) SuiteResult {
	return SuiteResult{ID: s.ID, Command: slices.Clone(s.Command), CWD: s.CWD, Format: s.Format, ExitCode: -1, Definition: suiteDigest(s), Scope: ScopeQueued, ScopeReason: reason}
}

// queued reports whether the suite was left to the queue.
func (s SuiteResult) queued() bool { return s.Scope == ScopeQueued }

// unrun reports whether the final run left the suite out: it has no result.
func (s SuiteResult) unrun() bool { return s.Owed != nil || s.queued() }

func checkQueuedResult(s SuiteResult) error {
	if !concrete(s.ScopeReason) || s.Error != "" || len(s.Tests) != 0 || s.Passed+s.Failed+s.Skipped != 0 {
		return fmt.Errorf("suite %s is left to the queue only with a reason and without results", s.ID)
	}
	return nil
}

// ranAny reports whether one of the tests has a result other than skipped.
func (s SuiteResult) ranAny(tests []string) bool {
	return slices.ContainsFunc(s.Tests, func(t TestResult) bool { return t.Status != "skip" && slices.Contains(tests, t.Name) })
}

// Untested are the criteria that no test proved yet, because the suites that
// prove them are left to the queue.
func (r RunRecord) Untested() []string {
	results := suiteResults(r)
	var out []string
	for _, e := range r.Acceptance {
		if !slices.Contains(out, e.Criterion) && len(passingTests(r, results, e.Criterion)) == 0 && r.leftToQueue(e.Criterion) {
			out = append(out, e.Criterion)
		}
	}
	return out
}

// leftToQueue reports whether a suite that is left to the queue would prove
// the criterion.
func (r RunRecord) leftToQueue(criterion string) bool {
	return slices.ContainsFunc(r.Acceptance, func(e AcceptanceEntry) bool {
		return e.Criterion == criterion && slices.ContainsFunc(r.Suites, func(s SuiteResult) bool { return s.ID == e.Suite && s.queued() })
	})
}

// QueueNotes says what the change's own final run left to the merge queue, for
// the report and for whoever reads the request.
func (r RunRecord) QueueNotes() []string {
	var out []string
	for _, s := range r.Suites {
		switch s.Scope {
		case ScopeQueued:
			out = append(out, fmt.Sprintf("Left to the merge queue: suite `%s`: %s", s.ID, s.ScopeReason))
		case ScopeNamed:
			out = append(out, fmt.Sprintf("Named tests only: suite `%s`: %s", s.ID, s.ScopeReason))
		}
	}
	if untested := r.Untested(); len(untested) > 0 {
		out = append(out, "Not tested yet: "+strings.Join(untested, ", ")+": the merge queue runs the tests that prove them")
	}
	return out
}

// queuedSummary is a suite left to the queue in a report.
func queuedSummary(s SuiteResult) string {
	return fmt.Sprintf("- Suite %s: left to the merge queue: %s\n  - Command: %q (cwd %s)\n", s.ID, oneLine(s.ScopeReason), s.Command, s.CWD)
}
