package quality

import (
	"context"
	"fmt"
	"io"
	"maps"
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
	// Batch is what failed, on the commit that the bench ran it on, with Result.
	Batch    BatchRun
	Result   BatchResult
	Failures []BatchFailure
	// Waived are failures that a waiver let pass, although the target branch may
	// have got over them. One that shows there comes back in Base; the others are
	// failures of the batch like the rest.
	Waived []BatchFailure
	// Move puts the bench's checkout at a commit.
	Move func(ctx context.Context, commit string) error
	Log  io.Writer
}

// suspect is one failure while its cause is looked for. good and bad are
// indexes of the search's commits: it does not show on the one, and does on
// the other.
type suspect struct {
	BatchFailure
	good, bad int
	// from is the first commit on which a test that gives no result counts as
	// failing: the merge of the first change that maps it.
	from int
	// waived is one of Search.Waived, and unseen one of them whose suite gives no
	// result on the target branch.
	waived, unseen bool
}

// sight is what a run on one commit tells of a failure there.
type sight int

const (
	absent sight = iota // it does not show
	shown
	hidden // the suite breaks before it could
)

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
	in.Batch.Waivers = waiversInForce(b.policy, in.Batch.mapping(), in.Batch.Waivers)
	s := searching{Bench: b, in: in, id: id, commits: commits, definitions: suiteDigests(b.policy), whole: map[string]SuiteResult{}, lists: map[string]listing{}}
	if last == 0 {
		// The batch was the target branch itself.
		for _, f := range slices.Concat(in.Failures, in.Waived) {
			blame.onBase(f, s.baseResult(f))
		}
		return blame, nil
	}
	if s.files, _, err = sourcePaths(Project{Root: b.root}); err != nil {
		return blame, err
	}
	files := b.batchFiles(ctx, in.Batch)
	if files.err != nil {
		return blame, files.err
	}
	s.batch, s.contract = files, Contract{version: &contractVersion{policy: b.policy}, acceptance: in.Batch.mapping()}
	var open []*suspect
	suspected := func(f BatchFailure) *suspect {
		p := &suspect{BatchFailure: f, bad: last, from: last + 1}
		if i := slices.IndexFunc(own, func(c BatchChange) bool { return c.maps(f) }); i >= 0 {
			p.from = i + 1
		}
		open = append(open, p)
		return p
	}
	for _, f := range in.Failures {
		if _, ok := b.policy.suite(f.Suite); !ok && f.Owner != "" {
			// The project no longer has the suite, and no other ran the test. Its
			// own change is to blame when that was so as it came in.
			i := slices.IndexFunc(own, func(c BatchChange) bool { return c.Change == f.Owner })
			at, err := PolicyAt(ctx, b.root, own[i].Merge)
			if err != nil {
				return blame, err
			}
			if _, had := at.suite(f.Suite); !had {
				blame.returns(f.Owner, f)
				continue
			}
		}
		if len(f.Gone) == 0 {
			suspected(f)
		}
		for _, item := range f.Gone { // each may have gone with another change
			suspected(BatchFailure{Suite: f.Suite, Gone: []string{item}})
		}
	}
	for _, f := range in.Waived {
		suspected(f).waived = true
	}

	// On the target branch first: what fails there is nobody's.
	seen, err := s.probe(ctx, 0, open)
	if err != nil {
		return blame, err
	}
	s.definitions = suiteDigests(s.policy)
	// By its name a test may pass that fails among all the others. No waiver
	// ends before that is known.
	doubt := slices.DeleteFunc(slices.Clone(open), func(p *suspect) bool { return !p.waived || seen[p] == shown })
	among, err := s.among(ctx, doubt)
	if err != nil {
		return blame, err
	}
	for p, is := range among {
		if is == hidden {
			p.unseen = true
		}
		if is != absent {
			seen[p] = shown
		}
	}
	var old, veiled []*suspect
	open = slices.DeleteFunc(open, func(p *suspect) bool {
		switch seen[p] {
		case shown:
			old = append(old, p)
		case hidden:
			veiled = append(veiled, p)
		}
		return seen[p] != absent
	})
	// Unless a change of the batch repaired it, and a later one broke it again.
	// Only a test that a change maps is looked at for that, or a whole suite: a
	// test that passes now and then has no culprit. For a suite that takes a run
	// for every change, but only while the target branch itself is broken.
	for at := last - 1; at > 0; at-- {
		var here []*suspect
		for _, p := range old {
			if p.Test == "" || p.from <= at {
				here = append(here, p)
			}
		}
		if seen, err = s.probe(ctx, at, here); err != nil {
			return blame, err
		}
		for _, p := range here {
			if seen[p] == shown {
				p.bad = at
			}
			if seen[p] != absent {
				continue // a suite that is broken there repaired nothing
			}
			p.good = at
			open = append(open, p)
			old = slices.DeleteFunc(old, func(o *suspect) bool { return o == p })
		}
	}
	for _, p := range old {
		result := s.baseResult(p.BatchFailure)
		if p.unseen {
			result.Seen = commits[last]
		}
		blame.onBase(p.BatchFailure, result)
	}
	// A failure that a broken suite hid there shows as soon as the suite works
	// again. It was there before as well, unless the change that repaired the
	// suite is near it.
	first := map[*suspect]sight{}
	for _, p := range veiled {
		first[p] = shown
	}
	if err := s.halve(ctx, veiled, false, func(p *suspect, at int, is sight) {
		if is == hidden {
			p.good = at
		} else {
			p.bad, first[p] = at, is
		}
	}); err != nil {
		return blame, err
	}
	for _, p := range veiled {
		switch {
		case first[p] == absent:
			p.good, p.bad = p.bad, last
			open = append(open, p)
		case p.bad >= p.from:
			blame.returns(own[p.from-1].Change, p.BatchFailure) // it brought the test
		default:
			near, err := s.near(ctx, own[p.bad-1:p.bad], files, p.BatchFailure)
			if err != nil {
				return blame, err
			}
			if len(near) > 0 {
				blame.returns(near[0], p.BatchFailure)
				continue
			}
			hidden := s.baseResult(p.BatchFailure)
			hidden.Seen = commits[p.bad]
			blame.onBase(p.BatchFailure, hidden)
		}
	}

	// Does it show again at all?
	var unfinished error
	if len(open) > 0 {
		if seen, err = s.probe(ctx, last, open); err != nil {
			return blame, err
		}
		var again, loose []*suspect
		for _, p := range open {
			if seen[p] == shown {
				again = append(again, p)
			} else {
				loose = append(loose, p)
			}
		}
		open = again
		if last == 1 {
			// Some tests fail only among all the others, and then perhaps on the
			// target branch as well.
			if seen, err = s.among(ctx, loose); err != nil {
				return blame, err
			}
		}
		for _, p := range loose {
			if last == 1 && seen[p] == shown {
				blame.onBase(p.BatchFailure, s.baseResult(p.BatchFailure))
				continue
			}
			if stopped := s.stopped(p.BatchFailure); stopped != nil {
				unfinished = stopped
				continue
			}
			near, err := s.near(ctx, own, files, p.BatchFailure)
			if err != nil {
				return blame, err
			}
			if last == 1 {
				near = []string{own[0].Change}
			}
			for _, change := range near {
				blame.returns(change, p.BatchFailure)
			}
			if len(near) == 0 {
				blame.Loose = joined(blame.Loose, p.BatchFailure)
			}
		}
	}
	if err := s.halve(ctx, open, true, func(p *suspect, at int, is sight) {
		if is == shown {
			p.bad = at
		} else {
			p.good = at
		}
	}); err != nil {
		return blame, err
	}
	for _, p := range open {
		blame.returns(own[p.bad-1].Change, p.BatchFailure)
	}
	if unfinished != nil && len(blame.Returned)+len(blame.Broken)+len(blame.Loose) == 0 && !slices.ContainsFunc(blame.Base, func(r BaselineResult) bool {
		return !slices.ContainsFunc(in.Waived, func(f BatchFailure) bool { return f.Suite == r.Suite && f.Test == r.Test })
	}) {
		return Blame{}, unfinished
	}
	return blame, nil
}

// stopped is the error when nothing but an interruption, both times, made the
// suite fail as a whole in the batch: the tests that it had reported as failed
// are none of the batch's own.
func (s *searching) stopped(f BatchFailure) error {
	i := slices.IndexFunc(s.in.Result.Suites, func(r SuiteResult) bool { return r.ID == f.Suite })
	if f.Test != "" || len(f.Gone) > 0 || i < 0 || !s.in.Result.Suites[i].cut || s.own(s.in.Result.Suites[i]) {
		return nil
	}
	return s.in.Result.unfinished(s.in.Result.Suites[i])
}

// own reports whether a failure in the result may be the batch's own.
func (s *searching) own(r SuiteResult) bool {
	suite, _ := s.contract.Policy().suite(r.ID)
	return s.batch.standingTests(s.contract, suite, r.unwaived(s.in.Batch.Waivers)) != ""
}

// halve probes between good and bad of each suspect, several at once where that
// goes, until nothing is left between them. found moves one of the two there.
// With past, a broken suite that may have a lost item does not decide who lost
// it: the first commit after it that tells does, or else the item went with the
// suite.
func (s *searching) halve(ctx context.Context, open []*suspect, past bool, found func(p *suspect, at int, is sight)) error {
	for {
		i := slices.IndexFunc(open, func(p *suspect) bool { return p.bad-p.good > 1 })
		if i < 0 {
			return nil
		}
		at := (open[i].good + open[i].bad) / 2
		var here []*suspect
		for _, p := range open {
			if p.good < at && at < p.bad {
				here = append(here, p)
			}
		}
		seen, err := s.probe(ctx, at, here)
		if err != nil {
			return err
		}
		var unsure []*suspect
		for _, p := range here {
			if past && len(p.Gone) > 0 && seen[p] == hidden {
				unsure = append(unsure, p)
				continue
			}
			found(p, at, seen[p])
		}
		for next := at + 1; len(unsure) > 0; next++ {
			var here []*suspect
			for _, p := range unsure {
				if next < p.bad {
					here = append(here, p)
				} else {
					found(p, at, shown)
				}
			}
			if seen, err = s.probe(ctx, next, here); err != nil {
				return err
			}
			unsure = nil
			for _, p := range here {
				if seen[p] == hidden {
					unsure = append(unsure, p)
				} else {
					found(p, next, seen[p])
				}
			}
		}
	}
}

func (b *Blame) returns(change string, f BatchFailure) {
	i := slices.IndexFunc(b.Returned, func(r Returned) bool { return r.Change == change })
	if i < 0 {
		i, b.Returned = len(b.Returned), append(b.Returned, Returned{Change: change})
	}
	b.Returned[i].Failures = joined(b.Returned[i].Failures, f)
}

// joined adds a failure; what a suite lost is one, however many items that is.
func joined(failures []BatchFailure, f BatchFailure) []BatchFailure {
	if len(f.Gone) > 0 {
		if i := slices.IndexFunc(failures, func(o BatchFailure) bool { return o.Suite == f.Suite && len(o.Gone) > 0 }); i >= 0 {
			failures[i].Gone = append(failures[i].Gone, f.Gone...)
			return failures
		}
	}
	return append(failures, f)
}

func (b *Blame) onBase(f BatchFailure, r BaselineResult) {
	if f.Test == "" {
		b.Broken = joined(b.Broken, f)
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
	// batch and contract, that of the batch commit, tell which tests are the
	// batch's own. files are those of the batch commit. whole are the runs of whole suites
	// and lists what their list commands said, by commit and suite.
	batch    changeFiles
	contract Contract
	files    []string
	whole    map[string]SuiteResult
	lists    map[string]listing
}

// baseResult records that the test failed on the target branch.
func (s *searching) baseResult(f BatchFailure) BaselineResult {
	return BaselineResult{Suite: f.Suite, Test: f.Test, Definition: s.definitions[f.Suite], Commit: s.commits[0], Failed: 1, Total: 1, At: time.Now().UTC()}
}

// near are the changes that map the test, or touched the file that holds it.
func (s *searching) near(ctx context.Context, own []BatchChange, files changeFiles, f BatchFailure) ([]string, error) {
	suite, ok := s.policy.suite(f.Suite)
	if f.Test == "" {
		return nil, nil
	}
	var holding []string
	if ok {
		holding = files.holding(suite, f.Test)
	}
	var out []string
	for _, c := range own {
		if c.maps(f) {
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

// move puts the checkout at commits[at] and makes it ready for the suites.
func (s *searching) move(ctx context.Context, at, failures int) error {
	commit := s.commits[at]
	where := "the target branch at " + commit
	if at > 0 {
		where = fmt.Sprintf("%s, where change %d of %d came in", commit, at, len(s.commits)-1)
	}
	fmt.Fprintf(s.in.Log, "queue: looking for %d failure(s) on %s\n", failures, where)
	if err := s.in.Move(ctx, commit); err != nil {
		return err
	}
	return s.Ready(ctx, commit)
}

// probe runs, on commits[at], what the suspects failed in, and says what it saw
// of each there.
func (s *searching) probe(ctx context.Context, at int, suspects []*suspect) (map[*suspect]sight, error) {
	seen, err := s.each(ctx, at, suspects, func(suite Suite, suspects []*suspect, seen map[*suspect]sight) error {
		return s.probeSuite(ctx, at, suite, suspects, seen)
	})
	if err == nil {
		err = s.probeLists(ctx, suspects, seen)
	}
	return seen, err
}

// probeLists looks for the items that the batch lost, in every suite that may
// have them by now.
func (s *searching) probeLists(ctx context.Context, suspects []*suspect, seen map[*suspect]sight) error {
	items := map[string][]string{}
	for _, p := range suspects {
		if len(p.Gone) > 0 {
			items[p.Suite] = append(items[p.Suite], p.Gone...)
		}
	}
	for _, id := range slices.Sorted(maps.Keys(items)) {
		gone, unsure, err := s.in.Batch.Before.gone(id, items[id], s.policy, func(suite Suite) (listing, error) { return s.has(ctx, suite) })
		if err != nil {
			return err
		}
		is := map[string]sight{}
		for _, item := range unsure {
			is[item] = hidden
		}
		for _, item := range gone {
			is[item] = shown
		}
		for _, p := range suspects {
			if p.Suite == id && len(p.Gone) > 0 {
				seen[p] = is[p.Gone[0]]
			}
		}
	}
	return nil
}

// has is what a suite has on the commit: the items of its list, or without one
// the tests it runs.
func (s *searching) has(ctx context.Context, suite Suite) (listing, error) {
	if len(suite.List) == 0 && s.commit == s.in.Result.Commit {
		return s.in.Result.has(suite.ID), nil
	}
	key := s.commit + " " + suite.ID
	if now, ok := s.lists[key]; ok {
		return now, nil
	}
	if err := s.preflights(ctx, []string{suite.ID}); err != nil {
		return listing{}, err
	}
	now, err := listing{}, error(nil)
	if len(suite.List) > 0 {
		now, err = s.listed(ctx, suite)
	} else {
		var result SuiteResult
		result, err = s.all(ctx, suite)
		now.works = result.broken() == ""
		for _, t := range result.Tests {
			now.items = append(now.items, t.Name)
		}
		s.lists[key] = now
	}
	if err != nil {
		return now, err
	}
	return now, s.unchanged(ctx, "suite "+suite.ID)
}

// among runs the suites whole on the target branch, for tests that fail only
// then.
func (s *searching) among(ctx context.Context, suspects []*suspect) (map[*suspect]sight, error) {
	return s.each(ctx, 0, suspects, func(suite Suite, suspects []*suspect, seen map[*suspect]sight) error {
		result, err := s.all(ctx, suite)
		for _, p := range suspects {
			switch status := statusOf(result, p.Test); {
			case p.Test == "":
			case status == "fail":
				seen[p] = shown
			case status == "" && result.broken() != "":
				seen[p] = hidden
			}
		}
		return err
	})
}

func (s *searching) each(ctx context.Context, at int, suspects []*suspect, look func(suite Suite, suspects []*suspect, seen map[*suspect]sight) error) (map[*suspect]sight, error) {
	seen := map[*suspect]sight{}
	if len(suspects) == 0 {
		return seen, nil
	}
	if err := s.move(ctx, at, len(suspects)); err != nil {
		return nil, err
	}
	bySuite := map[string][]*suspect{}
	var suites []string
	for _, p := range suspects {
		if len(p.Gone) > 0 {
			continue // not only its own suite tells
		}
		if _, ok := s.policy.suite(p.Suite); !ok {
			// A later change brought it, and nothing of it fails here, or one
			// removed it, with a test that has to pass from its own change on.
			if p.Test != "" && at >= p.from {
				seen[p] = shown
			}
			continue
		}
		if bySuite[p.Suite] == nil {
			suites = append(suites, p.Suite)
		}
		bySuite[p.Suite] = append(bySuite[p.Suite], p)
	}
	if len(suites) == 0 {
		return seen, nil
	}
	if err := s.preflights(ctx, suites); err != nil {
		return nil, err
	}
	for _, id := range suites {
		suite, _ := s.policy.suite(id)
		if err := look(suite, bySuite[id], seen); err != nil {
			return nil, err
		}
		if err := s.unchanged(ctx, "suite "+id); err != nil {
			return nil, err
		}
	}
	return seen, nil
}

func (s *searching) probeSuite(ctx context.Context, at int, suite Suite, suspects []*suspect, seen map[*suspect]sight) error {
	var names []string
	for _, p := range suspects {
		switch {
		case p.Test != "":
			names = append(names, p.Test)
		default:
			result, err := s.all(ctx, suite)
			if err != nil {
				return err
			}
			if result.broken() != "" {
				seen[p] = shown
			}
		}
	}
	statuses, silent := map[string]string{}, map[string]bool{}
	if err := s.named(ctx, suite, s.present(suite, names), statuses, silent); err != nil {
		return err
	}
	for _, p := range suspects {
		if p.Test == "" {
			continue
		}
		status := statuses[p.Test]
		switch {
		case status == "fail", status != "pass" && at >= p.from:
			// A test that is not there does not fail there, but for the change
			// that maps it: from its merge on the test has to pass.
			seen[p] = shown
		case status == "" && silent[p.Test]:
			is, err := s.unnamed(ctx, suite, p.Test)
			if err != nil {
				return err
			}
			seen[p] = is
		}
	}
	return nil
}

// present are the tests that can be there: the name of a test begins with that
// of its file in many suites, and some give no result at all when one names a
// file that is not there. A path that mulix does not find on the batch commit
// either tells it nothing.
func (s *searching) present(suite Suite, names []string) []string {
	files, _, err := sourcePaths(Project{Root: s.root})
	if err != nil {
		return names // they are run then, one by one if need be
	}
	in := func(files []string, name string) bool {
		file, _, ok := strings.Cut(name, "::")
		return ok && slices.ContainsFunc([]string{suite.CWD, "."}, func(base string) bool {
			return slices.Contains(files, filepath.ToSlash(filepath.Join(base, file)))
		})
	}
	return slices.DeleteFunc(slices.Clone(names), func(name string) bool { return in(s.files, name) && !in(files, name) })
}

// named runs the tests by their names. A suite that breaks may only do so
// because one of them does not exist: then it gets what its list names for
// them, or them in smaller parts. silent are those of which it says nothing
// even so.
func (s *searching) named(ctx context.Context, suite Suite, names []string, statuses map[string]string, silent map[string]bool) error {
	if len(names) == 0 {
		return nil
	}
	works, err := s.some(ctx, suite, names, statuses)
	if err != nil || works {
		return err
	}
	now, err := s.listed(ctx, suite)
	if err != nil {
		return err
	}
	if len(suite.List) > 0 && now.works {
		var items []string
		itemOf := itemsOf(now.items)
		for _, name := range names {
			if item := itemOf(name); item != "" && !slices.Contains(items, item) {
				items = append(items, item)
			}
		}
		if len(items) == 0 {
			return nil // the list knows none of them
		}
		if !slices.Equal(items, names) {
			if works, err := s.some(ctx, suite, items, statuses); err != nil || works {
				return err
			}
		}
	}
	if len(names) == 1 {
		silent[names[0]] = true
		return nil
	}
	half := len(names) / 2
	if err := s.named(ctx, suite, names[:half], statuses, silent); err != nil {
		return err
	}
	return s.named(ctx, suite, names[half:], statuses, silent)
}

// some runs a part of the suite, and reports whether its results can be
// believed: also that it ran none, when it says so without an error.
func (s *searching) some(ctx context.Context, suite Suite, names []string, statuses map[string]string) (bool, error) {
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
		return false, err
	}
	for _, t := range result.Tests {
		statuses[t.Name] = t.Status
	}
	return result.broken() == "" || result.ExitCode == 0 && len(result.Tests) == 0, nil
}

// unnamed is what there is of a test that the suite does not run by its name:
// the test may not exist, or the suite may be broken. The test nearest to it
// that passed in the batch tells which, or else the whole suite.
func (s *searching) unnamed(ctx context.Context, suite Suite, name string) (sight, error) {
	near, most := "", -1
	for other, status := range s.in.Result.statuses[suite.ID] {
		if n := common(name, other); status == "pass" && (n > most || n == most && other < near) {
			near, most = other, n
		}
	}
	if near != "" && len(s.present(suite, []string{near})) > 0 {
		statuses := map[string]string{}
		if works, err := s.some(ctx, suite, []string{near}, statuses); err != nil || works && len(statuses) > 0 {
			return absent, err
		}
	}
	result, err := s.all(ctx, suite)
	switch {
	case err != nil:
		return absent, err
	case statusOf(result, name) == "fail":
		return shown, nil
	case statusOf(result, name) == "" && result.broken() != "":
		return hidden, nil
	}
	return absent, nil
}

func common(a, b string) int {
	n := 0
	for n < len(a) && n < len(b) && a[n] == b[n] {
		n++
	}
	return n
}

func statusOf(r SuiteResult, test string) string {
	if i := slices.IndexFunc(r.Tests, func(t TestResult) bool { return t.Name == test }); i >= 0 {
		return r.Tests[i].Status
	}
	return ""
}

// all runs the whole suite, once on a commit.
func (s *searching) all(ctx context.Context, suite Suite) (SuiteResult, error) {
	key := s.commit + " " + suite.ID
	if result, ok := s.whole[key]; ok {
		return result, nil
	}
	result, err := s.finished(ctx, suite, func(x execution, id string) SuiteResult { return x.alone(ctx, suite, id).SuiteResult })
	if err == nil {
		s.whole[key] = result
	}
	return result, err
}

// finished is a run that came to its end, at the second attempt at the latest,
// or that reported a failure both times before something stopped it. What failed
// the first time failed on this commit, however the second ends.
func (s *searching) finished(ctx context.Context, suite Suite, run func(x execution, id string) SuiteResult) (SuiteResult, error) {
	var first, result SuiteResult
	for range 2 {
		first = result
		s.runs++
		result = run(s.execution(), fmt.Sprintf("%s.search%d", s.id, s.runs))
		if err := ctx.Err(); err != nil {
			return result, err
		}
		if err := s.at.misled(); err != nil {
			return result, fmt.Errorf("%w; this run counts for nothing", err)
		}
		if !result.stopped() {
			return result.withFailures(first), nil
		}
	}
	switch {
	case result.cut:
		return result.withFailures(first), nil
	case first.cut && s.own(first):
		return first, nil
	}
	return result, fmt.Errorf("suite %s did not finish on %s, not the second time either: %s; no change is to blame for that", suite.ID, s.commit, oneLine(result.Error))
}

// withFailures is the result with the tests that failed in an earlier attempt.
func (s SuiteResult) withFailures(earlier SuiteResult) SuiteResult {
	failed := earlier.unwaived(nil)
	if len(failed) == 0 {
		return s
	}
	if s.Error == "" {
		s.Error = s.broken() // which the failures would hide
	}
	for _, test := range failed {
		s.Tests = append(slices.DeleteFunc(slices.Clone(s.Tests), func(t TestResult) bool { return t.Name == test }), TestResult{Name: test, Status: "fail"})
	}
	if s.count(); s.ExitCode == 0 {
		s.ExitCode = 1
	}
	return s
}

// listing is what a suite's list command said on a commit, or what the suite
// ran without one, if it works there.
type listing struct {
	items []string
	works bool
}

func (s *searching) listed(ctx context.Context, suite Suite) (listing, error) {
	key := s.commit + " " + suite.ID
	if now, ok := s.lists[key]; ok || len(suite.List) == 0 {
		return listing{now.items, now.works || !ok}, nil
	}
	var items []string
	result, err := s.finished(ctx, suite, func(x execution, id string) SuiteResult {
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
	if err == nil {
		s.lists[key] = listing{items, result.Error == ""}
	}
	return s.lists[key], err
}

// execution is how the search runs a suite on the commit that is checked out.
func (s *searching) execution() execution {
	policy := s.policy
	policy.Queue = false
	c := Contract{version: &contractVersion{policy: policy}, waivers: s.in.Batch.Waivers}
	return execution{p: Project{Root: s.root}, c: c, stage: batchStage, scratch: s.scratch, idle: s.idle, at: s.at}
}

// NewQueueWaiver checks a human's decision to let a test fail in every batch
// (ADR 0020): the queue has seen it fail, in results, on the target branch as
// that is at tip, and no change of mapping, those that wait, has it for a
// criterion.
func NewQueueWaiver(policy Policy, mapping []AcceptanceEntry, results []BaselineResult, tip, test, issue, reason string) (BaselineWaiver, error) {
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
	if results[i].Commit != tip {
		return BaselineWaiver{}, fmt.Errorf("`%s` `%s` failed on %s, and the target branch has moved to %s since; mulix queue run finds out whether it still does", suite, name, results[i].Commit, tip)
	}
	return NewBaselineWaiver(policy, mapping, results, tip, test, issue, reason)
}
