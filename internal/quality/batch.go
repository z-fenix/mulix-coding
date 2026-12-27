package quality

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/z-fenix/mulix-coding/internal/fileutil"
	"github.com/z-fenix/mulix-coding/internal/gitread"
)

// A merge queue (合入队列, ADR 0020) merges the changes that wait into the
// target branch, in a checkout of its own, and runs every test of every suite
// on the result, the batch commit (批次提交), before it pushes that very commit.
// This file runs the suites there and judges them; whoever merges, pushes and
// archives is not its concern.

// MappedTest is one test a change's acceptance mapping names, and how it came
// out: "" when it did not run.
type MappedTest struct {
	Criterion string `yaml:"criterion"`
	Suite     string `yaml:"suite"`
	Test      string `yaml:"test"`
	Status    string `yaml:"status,omitempty"`
	// RanIn is the suite that ran it when that is another one: the project has
	// divided or renamed its suites since the change's own run.
	RanIn string `yaml:"ran_in,omitempty"`
}

func (t MappedTest) String() string {
	how := map[string]string{"": "did not run", "skip": "was skipped", "fail": "failed", "pass": "passed"}[t.Status]
	if t.RanIn != "" {
		how += " in suite `" + t.RanIn + "`"
	}
	return fmt.Sprintf("`%s` `%s` (%s) %s", t.Suite, t.Test, t.Criterion, how)
}

// BatchChange is a change whose tests a batch has to show.
type BatchChange struct {
	Change  string `yaml:"change"`
	Request string `yaml:"request"`
	// Candidate is the verified commit, and Merge the one that brought it in.
	Candidate string `yaml:"candidate_oid"`
	Merge     string `yaml:"merge_oid"`
	// Before marks a change that had merged without the queue: a test of its
	// own that does not pass keeps only that change from its archive.
	Before bool         `yaml:"merged_before,omitempty"`
	Tests  []MappedTest `yaml:"tests"`
	// Definitions are the digests of the suites under which the change's own
	// final run ran, by ID.
	Definitions map[string]string `yaml:"-"`
}

// Definitions are the digests of the suites as the run had them, by ID.
func (r RunRecord) Definitions() map[string]string {
	out := map[string]string{}
	for _, s := range r.Suites {
		out[s.ID] = s.Definition
	}
	return out
}

// MappedTests is what a batch has to show for a change's mapping.
func MappedTests(mapping []AcceptanceEntry) []MappedTest {
	var out []MappedTest
	for _, e := range mapping {
		out = append(out, MappedTest{Criterion: e.Criterion, Suite: e.Suite, Test: e.Test})
	}
	return out
}

// maps reports whether the change names the test that failed.
func (c BatchChange) maps(f BatchFailure) bool {
	return f.Test != "" && slices.ContainsFunc(c.Tests, func(t MappedTest) bool {
		return t.Test == f.Test && (t.Suite == f.Suite || t.RanIn == f.Suite)
	})
}

// Unproved are the change's tests that did not pass in the batch.
func (c BatchChange) Unproved() []MappedTest {
	return slices.DeleteFunc(slices.Clone(c.Tests), func(t MappedTest) bool { return t.Status == "pass" })
}

// Proves reports whether the batch ran every test of the mapping, for the same
// criteria, and each passed.
func (c BatchChange) Proves(mapping []AcceptanceEntry) bool {
	return len(mapping) > 0 && !slices.ContainsFunc(MappedTests(mapping), func(t MappedTest) bool {
		return !slices.ContainsFunc(c.Tests, func(ran MappedTest) bool {
			return ran.Criterion == t.Criterion && ran.Suite == t.Suite && ran.Test == t.Test && ran.Status == "pass"
		})
	})
}

// BatchResult is a run of every suite on a batch commit. Of the tests it keeps
// the changes' own and those that failed.
type BatchResult struct {
	Repository string        `yaml:"repository"`
	Commit     string        `yaml:"commit"`
	Definition string        `yaml:"definition_sha256"`
	Base       string        `yaml:"base"`
	Place      string        `yaml:"place,omitempty"`
	Started    time.Time     `yaml:"started_at"`
	Finished   time.Time     `yaml:"finished_at"`
	Output     string        `yaml:"output"`
	Passed     bool          `yaml:"passed"`
	Changes    []BatchChange `yaml:"changes"`
	Suites     []SuiteResult `yaml:"suites"`
	// Waivers are the failures of the target branch it passed on.
	Waivers []BaselineWaiver `yaml:"waivers,omitempty"`
	// Unlisted are the items that the lists of the last batch that passed
	// named and those of this one do not, whose file mulix cannot tell, and
	// Allowed those whose absence a human let pass.
	Unlisted []string `yaml:"unlisted,omitempty"`
	Allowed  []string `yaml:"allowed_missing,omitempty"`

	lists map[string][]string
	// statuses are those of every test, by suite.
	statuses map[string]map[string]string
}

// BatchFailure is what keeps a batch from passing: a test, or a suite as a
// whole when Test is "".
type BatchFailure struct {
	Suite, Test, Why string
	// Owner is the change that maps a test which did not fail, but did not
	// pass either.
	Owner string
	// Gone are the items of the suite's list that the project lost, itself
	// perhaps with them.
	Gone []string
}

func (f BatchFailure) String() string {
	if len(f.Gone) > 0 {
		return fmt.Sprintf("suite `%s`: the lists lost %d item(s) that it had in the last batch that passed, whose files did not change since: %s", f.Suite, len(f.Gone), quoteTests(f.Gone))
	}
	if f.Test == "" {
		return fmt.Sprintf("suite `%s`: %s", f.Suite, oneLine(f.Why))
	}
	return strings.TrimSuffix(fmt.Sprintf("`%s` `%s`: %s", f.Suite, f.Test, oneLine(f.Why)), ": ")
}

// Bench is the queue's checkout, and the place its commands run at.
type Bench struct {
	root, scratch string
	log           io.Writer
	at            *elsewhere
	idle          int
	policy        Policy
	commit        string
}

// OpenBench is the bench for the queue's project directory at root. scratch
// takes the output of its commands.
func OpenBench(root, scratch string, log io.Writer) (*Bench, error) {
	if _, err := LoadPolicy(root); err != nil {
		return nil, err
	}
	return &Bench{root: root, scratch: scratch, log: log}, nil
}

// Enter readies the place called name, or this machine for "". The place is as
// the policy in the checkout has it: call it with the target branch checked
// out, before anything of a batch merged.
func (b *Bench) Enter(ctx context.Context, name string) error {
	policy, err := LoadPolicy(b.root)
	if err != nil {
		return err
	}
	b.at, err = openPlace(ctx, b.root, policy, name, "", b.log)
	return err
}

// Ready prepares the checkout, which is at commit by now, for its suites. An
// error is no change's fault: nothing ran.
func (b *Bench) Ready(ctx context.Context, commit string) error {
	policy, err := LoadPolicy(b.root)
	if err != nil {
		return err
	}
	if !policy.Queue {
		return fmt.Errorf("%s on %s has no queue: true", PolicyPath, commit)
	}
	b.policy, b.commit, b.idle = policy, commit, idleCores()
	if b.at != nil {
		b.at.commit, b.at.wrong = commit, nil
	}
	if policy.Prepare != nil {
		fmt.Fprintf(b.log, "queue: preparing the checkout at %s\n", commit)
	}
	if err := policy.prepare(ctx, b.root, b.at, b.log); err != nil {
		return err
	}
	return b.unchanged(ctx, "the prepare command")
}

// unchanged checks that the checkout is still exactly the commit, but for what
// Git ignores.
func (b *Bench) unchanged(ctx context.Context, what string) error {
	head, err := gitread.Commit(ctx, b.root, "HEAD")
	if err != nil {
		return err
	}
	if head != b.commit {
		return fmt.Errorf("%s moved the queue's checkout from %s to %s", what, b.commit, head)
	}
	dirty, err := gitread.Uncommitted(ctx, b.root)
	if err != nil {
		return err
	}
	if len(dirty) > 0 {
		return fmt.Errorf("%s changed the queue's checkout, so it no longer is what will be pushed: %s; have Git ignore what the commands write", what, listFiles(dirty))
	}
	return nil
}

// preflights checks the environment of the suites named.
func (b *Bench) preflights(ctx context.Context, suites []string) error {
	if err := b.policy.preflightAt(ctx, b.root, b.at, b.log); err != nil {
		return err
	}
	missing, err := b.policy.suitePreflightsAt(ctx, b.root, suites, b.at, b.log)
	if err != nil || len(missing) == 0 {
		return err
	}
	var lines []string
	for _, m := range missing {
		lines = append(lines, fmt.Sprintf("suite %s: %v", m.Suite, m.Err))
	}
	return fmt.Errorf("the queue needs every suite, and the environment of some is missing: %s", strings.Join(lines, "; "))
}

// BatchRun is what RunEvery has to run and judge.
type BatchRun struct {
	Base    string
	Changes []BatchChange
	// Before is the last batch that passed on a commit this one goes on from,
	// or nil, and Allowed the items a human let go from its lists: SUITE or
	// SUITE:ITEM.
	Before  *BatchResult
	Allowed []string
	Waivers []BaselineWaiver
}

// mapping is what the changes that the batch merges map, whom each belongs to
// included.
func (in BatchRun) mapping() []AcceptanceEntry {
	var out []AcceptanceEntry
	for _, c := range in.Changes {
		if !c.Before {
			out = append(out, c.entries()...)
		}
	}
	return out
}

func (c BatchChange) entries() []AcceptanceEntry {
	var out []AcceptanceEntry
	for _, t := range c.Tests {
		out = append(out, AcceptanceEntry{Criterion: t.Criterion + " of " + c.Change, Suite: t.Suite, Test: t.Test})
	}
	return out
}

// RunEvery runs every suite whole on the bench's commit and says what keeps the
// batch from passing. An error means that nothing was found out about any
// change: something else kept the suites from running to their end.
func (b *Bench) RunEvery(ctx context.Context, in BatchRun) (BatchResult, []BatchFailure, error) {
	id, err := newRunID()
	if err != nil {
		return BatchResult{}, nil, err
	}
	result := BatchResult{Commit: b.commit, Base: in.Base, Started: time.Now().UTC(), Output: filepath.Join(b.scratch, id), lists: map[string][]string{}}
	if b.at != nil {
		result.Place = b.at.name
	}
	if result.Repository, err = gitread.Repository(ctx, b.root); err != nil {
		return result, nil, err
	}
	if result.Definition, err = batchDefinition(ctx, b.root); err != nil {
		return result, nil, err
	}
	if err := b.preflights(ctx, nil); err != nil {
		return result, nil, err
	}
	mapping := in.mapping()
	var before []AcceptanceEntry
	for _, c := range in.Changes {
		if c.Before {
			before = append(before, c.entries()...)
		}
	}
	in.Waivers = waiversInForce(b.policy, mapping, in.Waivers)
	// Every suite runs whole here, whatever a change's own run leaves to the
	// queue.
	policy := b.policy
	policy.Queue = false
	c := Contract{version: &contractVersion{policy: policy}, acceptance: append(mapping, before...), waivers: in.Waivers}
	p := Project{Root: b.root}
	record := RunRecord{ID: id, Waivers: in.Waivers}
	run := suiteRuns{p: p, c: c, scratch: b.scratch, record: &record, files: b.batchFiles(ctx, in), idle: b.idle, stage: batchStage, at: b.at}
	ran := map[string]SuiteResult{}
	for _, suite := range policy.Suites {
		if _, ok := ran[suite.ID]; ok {
			continue // it ran with an earlier suite
		}
		group := policy.groupOf(suite.ID)
		var names []string
		for _, s := range group {
			names = append(names, s.ID)
		}
		fmt.Fprintf(b.log, "queue: running %s on %s\n", strings.Join(names, ", "), b.commit)
		for i, r := range run.runGroup(ctx, group) {
			if r.stopped() && ctx.Err() == nil && b.at.misled() == nil {
				fmt.Fprintf(b.log, "queue: suite %s did not finish (%s); running it once more\n", r.ID, oneLine(r.Error))
				r = run.onceMore(ctx, group[i], r)
			}
			ran[r.ID] = r
			fmt.Fprintf(b.log, "queue: %s\n", RegressionResult{Commit: b.commit, Finished: time.Now().UTC(), Definition: r.Definition, Output: result.Output, Suite: r})
		}
		if err := ctx.Err(); err != nil {
			return result, nil, err
		}
		if err := b.at.misled(); err != nil {
			return result, nil, fmt.Errorf("%w; this run counts for nothing", err)
		}
		if err := b.unchanged(ctx, "suite "+strings.Join(names, " or suite ")); err != nil {
			return result, nil, err
		}
	}
	result.Finished = time.Now().UTC()
	statuses := map[string]map[string]string{}
	result.statuses = statuses
	for _, s := range policy.Suites {
		r := ran[s.ID]
		if r.Incomplete != "" {
			return result, nil, result.unfinished(r)
		}
		statuses[s.ID] = map[string]string{}
		for _, t := range r.Tests {
			statuses[s.ID][t.Name] = t.Status
		}
		if r.items != nil {
			result.lists[s.ID] = r.items
		}
		r.Tests = slices.DeleteFunc(slices.Clone(r.Tests), func(t TestResult) bool { return t.Status != "fail" })
		result.Suites = append(result.Suites, r)
	}
	var failures []BatchFailure
	fail := func(f BatchFailure) {
		if !slices.ContainsFunc(failures, func(o BatchFailure) bool { return o.Suite == f.Suite && (o.Test == f.Test || o.Test == "") }) {
			failures = append(failures, f)
		}
	}
	missing, err := result.checkLists(ctx, b.root, policy, in)
	if err != nil {
		return result, nil, err
	}
	for _, s := range result.Suites {
		if why := s.broken(); why != "" {
			fail(BatchFailure{Suite: s.ID, Why: why})
		} else if gone := missing[s.ID]; len(gone) > 0 {
			fail(BatchFailure{Suite: s.ID, Gone: gone})
		}
		for _, test := range s.unwaived(in.Waivers) {
			fail(BatchFailure{Suite: s.ID, Test: test, Why: "failed"})
		}
		for _, w := range in.Waivers {
			if w.Baseline.Suite == s.ID && slices.Contains(s.unwaived(nil), w.Baseline.Test) {
				result.Waivers = append(result.Waivers, w)
			}
		}
	}
	for _, id := range slices.Sorted(maps.Keys(missing)) {
		if _, ok := ran[id]; !ok { // the suite went, and with it its items
			fail(BatchFailure{Suite: id, Gone: missing[id]})
		}
	}
	for _, change := range in.Changes {
		change.Tests = slices.Clone(change.Tests)
		for i := range change.Tests {
			t := &change.Tests[i]
			result.find(t, change.Definitions)
			if t.Status != "pass" && !change.Before {
				suite := t.Suite
				if t.RanIn != "" {
					suite = t.RanIn
				}
				fail(BatchFailure{Suite: suite, Test: t.Test, Why: fmt.Sprintf("%s maps it to %s, and it %s", change.Change, t.Criterion, strings.TrimPrefix(t.String(), fmt.Sprintf("`%s` `%s` (%s) ", t.Suite, t.Test, t.Criterion))), Owner: change.Change})
			}
		}
		result.Changes = append(result.Changes, change)
	}
	result.Passed = len(failures) == 0
	return result, failures, nil
}

// unfinished is the error of a batch in which something stopped the suite twice.
func (r BatchResult) unfinished(s SuiteResult) error {
	return fmt.Errorf("suite %s did not finish, not the second time either: %s; no change is to blame for that. Output: %s", s.ID, oneLine(s.Error), RegressionResult{Output: r.Output, Suite: s}.Files())
}

// onceMore runs a suite of a batch again that something stopped. A failure that
// it had reported by then is not forgotten: when it may be the batch's own, or
// the suite then finishes without passing that test, the first result stands
// (ADR 0019).
func (r suiteRuns) onceMore(ctx context.Context, s Suite, first SuiteResult) SuiteResult {
	second := r.judged(s, r.on().alone(ctx, s, r.record.ID+".once-more")).SuiteResult
	failed := first.unwaived(r.record.Waivers)
	for _, test := range failed {
		switch status := statusOf(second, test); {
		case status == "fail":
		case r.files.standingTests(r.c, s, []string{test}) != "", second.Incomplete == "" && status != "pass":
			return first
		}
	}
	if len(failed) > 0 && second.passedWith(r.record.Waivers) {
		second.FirstAttempt = &FirstAttempt{Failed: failed, Seconds: first.Seconds, StdoutDigest: first.StdoutDigest, StderrDigest: first.StderrDigest}
	}
	return second
}

// find sets how a mapped test came out. A suite that is gone or defined anew
// since the change's own run may have handed the test to another one, which the
// change need not know (ADR 0020).
func (r BatchResult) find(t *MappedTest, definitions map[string]string) {
	t.Status, t.RanIn = r.statuses[t.Suite][t.Test], ""
	if t.Status != "" {
		return
	}
	if i := slices.IndexFunc(r.Suites, func(s SuiteResult) bool { return s.ID == t.Suite }); i >= 0 && (definitions == nil || r.Suites[i].Definition == definitions[t.Suite]) {
		return
	}
	for _, s := range r.Suites {
		if status := r.statuses[s.ID][t.Test]; status != "" && (t.Status == "" || status != "pass") {
			t.Status, t.RanIn = status, s.ID
		}
	}
}

// batchFiles tells which tests are those of the batch's changes: a failure of
// one of them gets no second attempt (ADR 0019).
func (b *Bench) batchFiles(ctx context.Context, in BatchRun) changeFiles {
	f := changeFiles{root: b.root, base: in.Base}
	between := [][2]string{{in.Base, b.commit}}
	for _, c := range in.Changes {
		if c.Before {
			between = append(between, [2]string{c.Merge + "^1", c.Merge})
		}
	}
	for _, ends := range between {
		names, err := changedBetween(ctx, b.root, ends[0], ends[1])
		if err != nil {
			f.err = err
			return f
		}
		f.changed = append(f.changed, names...)
	}
	if f.all, _, f.err = sourcePaths(Project{Root: b.root}); f.err == nil {
		f.all = append(f.all, f.changed...)
		slices.Sort(f.all)
		f.all = slices.Compact(f.all)
	}
	return f
}

// changedBetween lists the project's files that differ between two commits,
// but for mulix's own.
func changedBetween(ctx context.Context, root, from, to string) ([]string, error) {
	var ends [2]string
	for i, name := range []string{from, to} {
		var err error
		if ends[i], err = gitread.Commit(ctx, root, name); err != nil {
			return nil, err
		}
	}
	names, err := gitread.DiffNames(ctx, root, ends[0], ends[1])
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(names, excluded), nil
}

// checkLists looks for the items that the last batch that passed had and this
// one has not, by the suite whose list named them. One is missing when its file
// did not change since: something lost it.
func (r *BatchResult) checkLists(ctx context.Context, root string, policy Policy, in BatchRun) (map[string][]string, error) {
	if in.Before == nil {
		return nil, nil
	}
	changed, err := changedBetween(ctx, root, in.Before.Commit, r.Commit)
	if err != nil {
		return nil, err
	}
	out, err := gitread.Output(ctx, root, "ls-tree", "-rz", "--name-only", in.Before.Commit, "--", ".")
	if err != nil {
		return nil, err
	}
	was, err := PolicyAt(ctx, root, in.Before.Commit)
	if err != nil {
		return nil, err
	}
	files := changeFiles{root: root, all: strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00"), changed: changed}
	missing := map[string][]string{}
	for _, id := range slices.Sorted(maps.Keys(in.Before.lists)) {
		// The batch fails for a suite that is broken: what that may have waits.
		gone, _, err := in.Before.gone(id, in.Before.lists[id], policy, func(s Suite) (listing, error) { return r.has(s.ID), nil })
		if err != nil {
			return nil, err
		}
		suite, _ := was.suite(id)
		for _, item := range gone {
			holding := files.holdingItem(suite, item)
			name := id + ":" + item
			switch {
			case slices.ContainsFunc(holding, func(file string) bool { return slices.Contains(changed, file) }):
			case slices.Contains(in.Allowed, name) || slices.Contains(in.Allowed, id):
				r.Allowed = append(r.Allowed, name)
			case len(holding) == 0:
				r.Unlisted = append(r.Unlisted, name)
			default:
				missing[id] = append(missing[id], item)
			}
		}
	}
	return missing, nil
}

// has is what the suite had in the batch: the items of its list, or without
// one the tests it ran.
func (r *BatchResult) has(suite string) listing {
	if items, ok := r.lists[suite]; ok {
		return listing{items, true}
	}
	i := slices.IndexFunc(r.Suites, func(s SuiteResult) bool { return s.ID == suite })
	return listing{slices.Collect(maps.Keys(r.statuses[suite])), i >= 0 && r.Suites[i].broken() == ""}
}

// gone are those of the items, which the suite had in r, that no suite of policy
// took over. That is the suite itself, or one that did not have the item in r:
// two suites may run the same files in two ways, and neither stands in for the
// other. has says what a suite has now; those without a list, which may have to
// run for that, are asked last. unsure are the items that one of them may have,
// but does not work.
func (r *BatchResult) gone(suite string, items []string, policy Policy, has func(Suite) (listing, error)) (gone, unsure []string, err error) {
	order := slices.Clone(policy.Suites)
	rank := func(s Suite) int {
		switch {
		case s.ID == suite:
			return 0
		case len(s.List) > 0:
			return 1
		}
		return 2
	}
	slices.SortStableFunc(order, func(a, b Suite) int { return rank(a) - rank(b) })
	items = slices.Clone(items)
	doubt := map[string]bool{}
	for _, s := range order {
		had := func(string) bool { return false }
		if s.ID != suite {
			if list, ok := r.lists[s.ID]; ok {
				had = coveredBy(list)
			} else if slices.ContainsFunc(r.Suites, func(o SuiteResult) bool { return o.ID == s.ID }) {
				continue // it had no list, so nobody knows whether it had the item
			}
		}
		if !slices.ContainsFunc(items, func(item string) bool { return !had(item) }) {
			continue
		}
		now, err := has(s)
		if err != nil {
			return nil, nil, err
		}
		covered := coveredBy(now.items)
		items = slices.DeleteFunc(items, func(item string) bool {
			may := !had(item)
			doubt[item] = doubt[item] || may && !now.works
			return may && covered(item)
		})
	}
	for _, item := range items {
		if doubt[item] {
			unsure = append(unsure, item)
		} else {
			gone = append(gone, item)
		}
	}
	return gone, unsure, nil
}

// coveredBy tells the items that those of a list name, or cover as a finer or a
// coarser one.
func coveredBy(list []string) func(item string) bool {
	coarser, finer := itemsOf(list), map[string]bool{}
	for _, item := range list {
		for i := 1; i < len(item); i++ {
			if goesOn(item, i) {
				finer[item[:i]] = true
			}
		}
	}
	return func(item string) bool { return coarser(item) != "" || finer[item] }
}

// holdingItem lists the files that hold an item of the suite's list: the file
// it names, alone or before a test's name, or what holding finds for a test.
func (f changeFiles) holdingItem(s Suite, item string) []string {
	out := f.holding(s, item)
	if len(out) == 0 {
		out = f.holding(s, item+"#")
	}
	if s.Format == "go-json" {
		return out
	}
	for _, base := range []string{s.CWD, "."} {
		if file := path.Join(base, item); slices.Contains(f.all, file) && !slices.Contains(out, file) {
			out = append(out, file)
		}
	}
	return out
}

// batchDefinition tells the batches of the project at root from those of
// another in the same repository.
func batchDefinition(ctx context.Context, root string) (string, error) {
	_, prefix, err := gitread.Worktree(ctx, root)
	return Digest([]byte("mulix.batch.v1\x00" + filepath.ToSlash(prefix))), err
}

// SaveBatch keeps a batch that passed on this machine, for the archive of every
// change in it.
func SaveBatch(r BatchResult) error {
	dir, err := RegressionDir()
	if err != nil {
		return err
	}
	file := regressionPath(dir, r.Repository, r.Commit, r.Definition)
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		return err
	}
	// Another batch on the same commit, for changes that merged past the queue,
	// takes nothing from those that the first one proved.
	var before BatchResult
	if data, err := os.ReadFile(file); err == nil && decodeStrict(data, &before) == nil && before.Passed {
		for _, c := range before.Changes {
			if !slices.ContainsFunc(r.Changes, func(now BatchChange) bool { return now.Change == c.Change && now.Candidate == c.Candidate }) {
				r.Changes = append(slices.Clone(r.Changes), c)
			}
		}
	}
	// The lists are long, and only the next batch reads them.
	lists, err := json.Marshal(r.lists)
	if err != nil {
		return err
	}
	if err := fileutil.WriteFile(listsPath(file), lists, 0600); err != nil {
		return err
	}
	data, err := yaml.Marshal(r)
	if err != nil {
		return err
	}
	return fileutil.WriteFile(file, data, 0600)
}

func listsPath(file string) string { return strings.TrimSuffix(file, ".yaml") + "-lists.json" }

// Batches lists this machine's batches that passed for the project at root,
// the newest first.
func Batches(ctx context.Context, root string) ([]BatchResult, error) {
	repository, err := gitread.Repository(ctx, root)
	if err != nil {
		return nil, err
	}
	definition, err := batchDefinition(ctx, root)
	if err != nil {
		return nil, err
	}
	dir, err := RegressionDir()
	if err != nil {
		return nil, err
	}
	folder := filepath.Dir(regressionPath(dir, repository, "", definition))
	entries, err := os.ReadDir(folder)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	var out []BatchResult
	for _, entry := range entries {
		if !entry.Type().IsRegular() || !strings.HasSuffix(entry.Name(), "-"+definition[:16]+".yaml") {
			continue
		}
		var r BatchResult
		// Another mulix may write one that this one cannot read.
		data, err := os.ReadFile(filepath.Join(folder, entry.Name()))
		if err != nil || decodeStrict(data, &r) != nil || r.Repository != repository || r.Definition != definition || !gitread.IsOID(r.Commit) || !r.Passed {
			continue
		}
		out = append(out, r)
	}
	slices.SortFunc(out, func(a, b BatchResult) int { return b.Finished.Compare(a.Finished) })
	return out, nil
}

// LastBatch is the newest batch that passed on commit or before it, with its
// lists, or nil.
func LastBatch(ctx context.Context, root, commit string) (*BatchResult, error) {
	commit, err := gitread.Commit(ctx, root, commit)
	if err != nil {
		return nil, err
	}
	batches, err := Batches(ctx, root)
	if err != nil {
		return nil, err
	}
	dir, err := RegressionDir()
	if err != nil {
		return nil, err
	}
	for _, r := range batches {
		if in, err := gitread.IsAncestor(ctx, root, r.Commit, commit); err != nil || !in {
			continue
		}
		path := regressionPath(dir, r.Repository, r.Commit, r.Definition)
		data, err := os.ReadFile(listsPath(path))
		if err == nil {
			err = json.Unmarshal(data, &r.lists)
		}
		if err != nil {
			return nil, fmt.Errorf("the lists of the last batch that passed, on %s, cannot be read: %w; remove %s, and the next batch is compared with the one before it", r.Commit, err, path)
		}
		return &r, nil
	}
	return nil, nil
}

// Evidence is what archive keeps of a batch that passed.
func (r BatchResult) Evidence() RegressionEvidence {
	e := RegressionEvidence{Source: RegressionBatch, Commit: r.Commit, Definition: r.Definition, Place: r.Place, At: r.Finished, Waivers: r.Waivers}
	for _, s := range r.Suites {
		e.Passed, e.Failed, e.Skipped = e.Passed+s.Passed, e.Failed+s.Failed, e.Skipped+s.Skipped
		if s.passed() {
			e.Suites = append(e.Suites, s.ID)
		}
	}
	return e
}

// Settled reports whether what is known of the test no longer holds after the
// batch: it passed there, or its suite is defined anew.
func (r BatchResult) Settled(b BaselineResult) bool {
	i := slices.IndexFunc(r.Suites, func(s SuiteResult) bool { return s.ID == b.Suite })
	return i < 0 || r.Suites[i].Definition != b.Definition || r.statuses[b.Suite][b.Test] == "pass"
}
