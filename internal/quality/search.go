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
)

// A batch that failed says which tests failed, not whose change did it. The
// merge commits of its changes are all still there, so mulix looks for the
// first one on which each failure shows, running only what failed (ADR 0020).

// Blame is what the search found about the failures of a batch.
type Blame struct {
	// Returned are the changes that some failure begins with.
	Returned []Returned
	// Base are the tests that fail on the target branch itself, and Broken the
	// suites that give no result there: no change is to blame.
	Base   []BaselineResult
	Broken []BatchFailure
	// Loose are the failures that did not show again and that no change is
	// near: the batch has to be divided.
	Loose []BatchFailure
}

// Returned is a change that has to leave, with what begins with it.
type Returned struct {
	Change   string
	Failures []BatchFailure
}

// Search is what it takes to look for the cause of a batch's failures.
type Search struct {
	// Batch is what failed, on the commit that the bench ran it on.
	Batch    BatchRun
	Failures []BatchFailure
	// Move puts the bench's checkout at a commit.
	Move func(ctx context.Context, commit string) error
	Log  io.Writer
}

// suspect is one failure while its cause is looked for. The commits are those
// of the search: it does not show on commits[good], and does on commits[bad].
type suspect struct {
	BatchFailure
	good, bad int
	// from is the first commit on which an absent test counts as failing: the
	// merge of the change that maps it. Before that it need not be there.
	from int
}

// Search finds out what each failure begins with. An error means that this
// could not be found out, for a reason that is no change's.
func (b *Bench) Search(ctx context.Context, in Search) (Blame, error) {
	var blame Blame
	commits, own := []string{in.Batch.Base}, []BatchChange{}
	for _, c := range in.Batch.Changes {
		if !c.Before {
			commits, own = append(commits, c.Merge), append(own, c)
		}
	}
	last := len(own)
	id, err := newRunID()
	if err != nil {
		return blame, err
	}
	s := searching{Bench: b, in: in, id: id, commits: commits, definitions: suiteDigests(b.policy)}
	if last == 0 {
		// The batch was the target branch itself.
		for _, f := range in.Failures {
			blame.onBase(f, s.baseResult(f))
		}
		return blame, nil
	}
	var open []*suspect
	for _, f := range in.Failures {
		p := &suspect{BatchFailure: f, bad: last, from: last + 1}
		for i, c := range own {
			if slices.ContainsFunc(c.Tests, func(t MappedTest) bool { return t.Suite == f.Suite && t.Test == f.Test }) {
				p.from = i + 1
			}
		}
		open = append(open, p)
	}
	files := b.batchFiles(ctx, in.Batch)
	if files.err != nil {
		return blame, files.err
	}

	// On the target branch first: what fails there is nobody's, unless a change
	// says it makes that test pass, and does.
	seen, err := s.probe(ctx, 0, open)
	if err != nil {
		return blame, err
	}
	s.definitions = suiteDigests(s.policy)
	var mended []*suspect
	open = slices.DeleteFunc(open, func(p *suspect) bool {
		if !seen[p] {
			return false
		}
		if p.from < last {
			mended = append(mended, p)
		} else {
			blame.onBase(p.BatchFailure, s.baseResult(p.BatchFailure))
		}
		return true
	})
	for _, p := range mended {
		seen, err := s.probe(ctx, p.from, []*suspect{p})
		if err != nil {
			return blame, err
		}
		if seen[p] {
			blame.onBase(p.BatchFailure, s.baseResult(p.BatchFailure))
			continue
		}
		p.good = p.from
		open = append(open, p)
	}

	// With more than one change, does it show again at all?
	if last > 1 && len(open) > 0 {
		if seen, err = s.probe(ctx, last, open); err != nil {
			return blame, err
		}
		open = slices.DeleteFunc(open, func(p *suspect) bool {
			if seen[p] {
				return false
			}
			near, failed := s.near(ctx, own, files, p.BatchFailure)
			err = errors.Join(err, failed)
			for _, change := range near {
				blame.returns(change, p.BatchFailure)
			}
			if len(near) == 0 {
				blame.Loose = append(blame.Loose, p.BatchFailure)
			}
			return true
		})
		if err != nil {
			return blame, err
		}
	}
	for {
		i := slices.IndexFunc(open, func(p *suspect) bool { return p.bad-p.good > 1 })
		if i < 0 {
			break
		}
		at := (open[i].good + open[i].bad) / 2
		var here []*suspect
		for _, p := range open {
			if p.good < at && at < p.bad {
				here = append(here, p)
			}
		}
		if seen, err = s.probe(ctx, at, here); err != nil {
			return blame, err
		}
		for _, p := range here {
			if seen[p] {
				p.bad = at
			} else {
				p.good = at
			}
		}
	}
	for _, p := range open {
		blame.returns(own[p.bad-1].Change, p.BatchFailure)
	}
	return blame, nil
}

func (b *Blame) returns(change string, f BatchFailure) {
	i := slices.IndexFunc(b.Returned, func(r Returned) bool { return r.Change == change })
	if i < 0 {
		i, b.Returned = len(b.Returned), append(b.Returned, Returned{Change: change})
	}
	b.Returned[i].Failures = append(b.Returned[i].Failures, f)
}

func (b *Blame) onBase(f BatchFailure, r BaselineResult) {
	if f.Test == "" {
		b.Broken = append(b.Broken, f)
		return
	}
	b.Base = append(b.Base, r)
}

// searching is a search under way.
type searching struct {
	*Bench
	in      Search
	id      string
	commits []string
	runs    int
	// definitions are the suites' on the target branch.
	definitions map[string]string
}

// baseResult records that the test failed on the target branch.
func (s *searching) baseResult(f BatchFailure) BaselineResult {
	return BaselineResult{Suite: f.Suite, Test: f.Test, Definition: s.definitions[f.Suite], Commit: s.commits[0], Failed: 1, Total: 1, At: time.Now().UTC()}
}

// near are the changes that map the test, or touched the file that holds it.
func (s *searching) near(ctx context.Context, own []BatchChange, files changeFiles, f BatchFailure) ([]string, error) {
	suite, ok := s.policy.suite(f.Suite)
	if f.Test == "" || !ok {
		return nil, nil
	}
	holding := files.holding(suite, f.Test)
	var out []string
	for _, c := range own {
		if slices.ContainsFunc(c.Tests, func(t MappedTest) bool { return t.Suite == f.Suite && t.Test == f.Test }) {
			out = append(out, c.Change)
			continue
		}
		touched, err := changedBetween(ctx, s.root, c.Merge+"^1", c.Merge)
		if err != nil {
			return nil, err
		}
		if slices.ContainsFunc(holding, func(file string) bool { return slices.Contains(touched, file) }) {
			out = append(out, c.Change)
		}
	}
	return out, nil
}

// probe runs, on commits[at], what the suspects failed in, and says which of
// them show there.
func (s *searching) probe(ctx context.Context, at int, suspects []*suspect) (map[*suspect]bool, error) {
	seen := map[*suspect]bool{}
	if len(suspects) == 0 {
		return seen, nil
	}
	commit := s.commits[at]
	where := "the target branch at " + commit
	if at > 0 {
		where = fmt.Sprintf("%s, where change %d of %d came in", commit, at, len(s.commits)-1)
	}
	fmt.Fprintf(s.in.Log, "queue: looking for %d failure(s) on %s\n", len(suspects), where)
	if err := s.in.Move(ctx, commit); err != nil {
		return nil, err
	}
	if err := s.Ready(ctx, commit); err != nil {
		return nil, err
	}
	bySuite := map[string][]*suspect{}
	var suites []string
	for _, p := range suspects {
		if bySuite[p.Suite] == nil {
			suites = append(suites, p.Suite)
		}
		bySuite[p.Suite] = append(bySuite[p.Suite], p)
	}
	for _, id := range suites {
		suite, ok := s.policy.suite(id)
		if !ok {
			continue // a later change brought it: nothing of it fails here
		}
		if err := s.probeSuite(ctx, at, suite, bySuite[id], seen); err != nil {
			return nil, err
		}
		if err := s.unchanged(ctx, "suite "+id); err != nil {
			return nil, err
		}
	}
	return seen, nil
}

func (s *searching) probeSuite(ctx context.Context, at int, suite Suite, suspects []*suspect, seen map[*suspect]bool) error {
	var names []string
	for _, p := range suspects {
		switch {
		case p.Test != "":
			names = append(names, p.Test)
		case len(p.Gone) > 0:
			now, err := s.listed(ctx, suite)
			if err != nil {
				return err
			}
			seen[p] = len(uncovered(p.Gone, now)) > 0
		default:
			result, err := s.finished(ctx, suite, func(x execution, id string) SuiteResult { return x.alone(ctx, suite, id).SuiteResult })
			if err != nil {
				return err
			}
			seen[p] = result.broken() != ""
		}
	}
	statuses := map[string]string{}
	if err := s.named(ctx, suite, s.present(ctx, suite, names), statuses); err != nil {
		return err
	}
	for _, p := range suspects {
		if p.Test == "" {
			continue
		}
		status := statuses[p.Test]
		// A test that is not there does not fail there, but for the change that
		// maps it: from its merge on the test has to pass.
		seen[p] = status == "fail" || status != "pass" && at >= p.from
	}
	return nil
}

// present are the tests that can be there: the name of a test begins with that
// of its file in many suites, and some fail as a whole when one names a file
// that is not there.
func (s *searching) present(ctx context.Context, suite Suite, names []string) []string {
	files, _, err := sourcePaths(Project{Root: s.root})
	if err != nil {
		return names // they are run then, one by one if need be
	}
	return slices.DeleteFunc(slices.Clone(names), func(name string) bool {
		file, _, ok := strings.Cut(name, "::")
		if !ok || filepath.Ext(file) == "" || !strings.Contains(file, "/") {
			return false
		}
		return !slices.ContainsFunc([]string{suite.CWD, "."}, func(base string) bool {
			return slices.Contains(files, filepath.ToSlash(filepath.Join(base, file)))
		})
	})
}

// named runs the tests by their names. A suite that gives no result for all of
// them, as many do when one does not exist, gets them in smaller parts.
func (s *searching) named(ctx context.Context, suite Suite, names []string, statuses map[string]string) error {
	if len(names) == 0 {
		return nil
	}
	result, err := s.finished(ctx, suite, func(x execution, id string) SuiteResult {
		x.slots = newSlots(1)
		run, err := newRunID()
		if err != nil {
			return SuiteResult{ID: suite.ID, ExitCode: -1, Error: err.Error()}
		}
		r, _ := x.part(ctx, suite, id, suitePart{run: run, tests: names})
		return r
	})
	if err != nil {
		return err
	}
	for _, t := range result.Tests {
		statuses[t.Name] = t.Status
	}
	if len(names) == 1 || result.broken() == "" {
		return nil
	}
	half := len(names) / 2
	if err := s.named(ctx, suite, names[:half], statuses); err != nil {
		return err
	}
	return s.named(ctx, suite, names[half:], statuses)
}

// finished is a run that came to its end, at the second attempt at the latest.
func (s *searching) finished(ctx context.Context, suite Suite, run func(x execution, id string) SuiteResult) (SuiteResult, error) {
	var result SuiteResult
	for range 2 {
		s.runs++
		result = run(s.execution(), fmt.Sprintf("%s.search%d", s.id, s.runs))
		if err := ctx.Err(); err != nil {
			return result, err
		}
		if err := s.at.misled(); err != nil {
			return result, fmt.Errorf("%w; this run counts for nothing", err)
		}
		if result.Incomplete == "" {
			return result, nil
		}
	}
	return result, fmt.Errorf("suite %s did not finish on %s, not the second time either: %s; no change is to blame for that", suite.ID, s.commit, oneLine(result.Error))
}

func (s *searching) listed(ctx context.Context, suite Suite) ([]string, error) {
	if len(suite.List) == 0 {
		return nil, nil
	}
	var items []string
	_, err := s.finished(ctx, suite, func(x execution, id string) SuiteResult {
		run, err := newRunID()
		if err != nil {
			return SuiteResult{Error: err.Error()}
		}
		var r SuiteResult
		items, r.Incomplete, err = x.list(ctx, suite, id, run)
		if err != nil {
			r.Error = err.Error()
		}
		return r
	})
	return items, err
}

// execution is how the search runs a suite on the commit that is checked out.
func (s *searching) execution() execution {
	policy := s.policy
	policy.Queue = false
	c := Contract{version: &contractVersion{policy: policy}, waivers: s.in.Batch.Waivers}
	return execution{p: Project{Root: s.root}, c: c, stage: batchStage, scratch: s.scratch, idle: s.idle, at: s.at}
}

// NewQueueWaiver checks a human's decision to let a test fail in every batch
// (ADR 0020): the queue has seen it fail on the target branch, in results, and
// no change of mapping, those that wait, has it for a criterion.
func NewQueueWaiver(policy Policy, mapping []AcceptanceEntry, results []BaselineResult, test, issue, reason string) (BaselineWaiver, error) {
	suite, name, ok := strings.Cut(test, ":")
	if !ok || suite == "" || strings.TrimSpace(name) == "" {
		return BaselineWaiver{}, fmt.Errorf("test %q must read suite:identity, as mulix queue run prints it", test)
	}
	i := slices.IndexFunc(results, func(b BaselineResult) bool { return b.Suite == suite && b.Test == name })
	if i < 0 {
		return BaselineWaiver{}, fmt.Errorf("the queue has not seen `%s` `%s` fail on the target branch itself; mulix queue run finds that out", suite, name)
	}
	if definition, ok := suiteDigests(policy)[suite]; !ok || definition != results[i].Definition {
		return BaselineWaiver{}, fmt.Errorf("suite %s is defined anew since `%s` failed on the target branch; run mulix queue run again", suite, name)
	}
	return NewBaselineWaiver(policy, mapping, results, results[i].Commit, test, issue, reason)
}
