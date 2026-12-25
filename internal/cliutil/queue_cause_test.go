package cliutil

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/quality"
)

// push commits files on the target branch directly.
func (p *queueProject) push(files map[string]string) {
	p.t.Helper()
	dir := filepath.Join(p.t.TempDir(), "forge")
	p.git(p.root, "clone", "-q", p.remote, dir)
	for path, text := range files {
		qualityCLIFile(p.t, dir, path, text)
	}
	p.git(dir, "add", "-A")
	p.git(dir, "commit", "-qm", "past every change")
	p.git(dir, "push", "-q", "origin", "main")
}

func (p *queueProject) suiteStarts(suite string) int {
	p.t.Helper()
	n := 0
	for _, line := range p.starts() {
		if strings.HasPrefix(line, suite+" run ") {
			n++
		}
	}
	return n
}

// The change that a failure begins with leaves with the tests that fail, and
// the others are tested whole again and merge (AC-026).
func TestTheBadChangeIsReturned(t *testing.T) {
	p := newQueueProject(t, queuePolicy(t, ""))
	first := p.ready("first", "", "works pass", nil)
	// Its own run does not see that it breaks another's test.
	bad := p.ready("bad", "", "works pass", map[string]string{"tests/logic/old.t": "old fail\n"})
	third := p.ready("third", "", "works pass", nil)
	out := p.run()
	first.archived(true)
	bad.archived(false)
	third.archived(true)
	if why := bad.why(); !strings.HasPrefix(why, "the batch fails from it on: `logic` `tests/logic/old.t::old`: failed. Output: ") || !strings.HasSuffix(why, "Repair it, have it reviewed and verified again, and add it again") {
		t.Fatalf("why = %q", why)
	}
	if !strings.Contains(out, "The batch failed; its output is in ") || p.git(p.remote, "show", "main:tests/logic/old.t") != "old pass" {
		t.Fatalf("the run says:\n%s", out)
	}
	p.shows(bad, "it left the merge queue: the batch fails from it on: ")
	if n := p.git(p.root, "worktree", "list"); strings.Contains(n, "checkout") {
		t.Fatalf("the queue's worktree stays:\n%s", n)
	}
}

// A failure that does not show again and is near no change divides the batch;
// what still fails alone is returned (AC-028).
func TestABatchIsDivided(t *testing.T) {
	p := newQueueProject(t, queuePolicy(t, ""))
	var changes []*queuedChange
	for _, name := range []string{"first", "second", "third"} {
		changes = append(changes, p.ready(name, "", "works pass", nil))
	}
	// A test that fails only in a run of every test that has the third change.
	p.push(map[string]string{"tests/logic/crowd.t": "crowd without tests/logic/third.t\n"})
	out := p.run()
	changes[0].archived(true)
	changes[1].archived(true)
	changes[2].archived(false)
	for _, want := range []string{
		"testing " + changes[0].id + " and " + changes[1].id + ", " + changes[2].id + " apart.",
		"testing " + changes[1].id + " and " + changes[2].id + " apart.",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("the run does not say %q:\n%s", want, out)
		}
	}
	if why := changes[2].why(); !strings.HasPrefix(why, "the batch fails from it on: `logic` `tests/logic/crowd.t::crowd`: failed") {
		t.Fatalf("why = %q", why)
	}
}

// What the target branch fails itself returns nobody: the queue stops until a
// change repairs it or a human waives the test, with an open Issue. The waiver
// holds for every batch until one passes the test (AC-030, AC-031).
func TestTheTargetBranchFailsByItself(t *testing.T) {
	p := newQueueProject(t, queuePolicy(t, ""))
	first := p.ready("first", "", "works pass", nil)
	p.push(map[string]string{"tests/logic/old.t": "old fail\n"})
	waive := func(args ...string) []string {
		return append([]string{"queue", "waive", "--test", "logic:tests/logic/old.t::old", "--reason", "the calendar changed"}, args...)
	}
	issue := func(state string) {
		t.Helper()
		data, err := json.Marshal([]fakeHostedIssue{{ID: 5077, Number: 77, NodeID: "I_77", Repo: "https://tracker.example.test/api/v3/repos/team/project", Title: "Old failure", Status: state}})
		if err != nil {
			t.Fatal(err)
		}
		qualityCLIFile(t, p.fake, "issues.json", string(data))
	}
	issue("open")
	rejectDeliveryCommand(t, "the queue has not seen `logic` `tests/logic/old.t::old` fail on the target branch itself", waive("--issue", "77")...)
	p.stops("the queue stops: origin/main fails by itself at " + p.remoteTip() + ", which is the fault of no change that waits:\n- `logic` `tests/logic/old.t::old`\nAdd a change that repairs it, or let a human waive a test with mulix queue waive --test SUITE:TEST")
	if p.waits() != first.id || len(p.queue().Base) != 1 {
		t.Fatalf("the queue holds %+v", p.queue())
	}

	rejectDeliveryCommand(t, "a waiver needs --issue", waive()...)
	issue("closed")
	rejectDeliveryCommand(t, "Issue #77 is closed; name the open Issue", waive("--issue", "77")...)
	issue("open")
	if out := qualityCommand(t, waive("--issue", "77")...); !strings.Contains(out, "Waived for every batch: `logic` `tests/logic/old.t::old`: failed 1 of 1 run(s) on base "+p.remoteTip()+"; Issue #77; the calendar changed") {
		t.Fatalf("waive says:\n%s", out)
	}
	out := p.run()
	first.archived(true)
	if s := first.state(); !strings.Contains(out, "Failed, as a human agreed: `logic` `tests/logic/old.t::old`") || len(s.Regression.Waivers) != 1 || s.Regression.Waivers[0].Issue != "77" || slices.Contains(s.Regression.Suites, "logic") {
		t.Fatalf("regression = %+v:\n%s", s.Regression, out)
	}

	// It still holds for the next batch, though not for a test that a change
	// maps to one of its criteria.
	p.published = true
	second := p.ready("second", "", "works pass", nil)
	p.published = false
	p.run()
	second.archived(true)
	if !slices.ContainsFunc(p.trackerFixture.remote(), func(i fakeHostedIssue) bool {
		return strings.Contains(strings.Join(i.Notes, "\n"), "Failures of the target branch that a human waived for the merge queue:\n\n- `logic` `tests/logic/old.t::old`: failed 1 of 1 run(s)")
	}) {
		t.Fatalf("no summary names the waiver: %+v", p.trackerFixture.remote())
	}
	files := map[string]string{"tests/logic/old.t": "old pass\n"}
	mends := p.change("mends", "", files, "logic tests/logic/old.t::old")
	mends.deliver()
	mends.add()
	rejectDeliveryCommand(t, "cannot be waived: it is mapped to AC-001 of "+mends.id, waive("--issue", "77")...)
	p.run()
	mends.archived(true)
	if q := p.queue(); len(q.Waivers) != 0 || len(q.Base) != 0 {
		t.Fatalf("the waiver outlives the failure: %+v, %+v", q.Waivers, q.Base)
	}
}

// A waiver ends with its Issue; while the tracker is silent the queue waits.
func TestAWaiverEndsWithItsIssue(t *testing.T) {
	p := newQueueProject(t, queuePolicy(t, ""))
	p.push(map[string]string{"tests/logic/old.t": "old fail\n"})
	first := p.ready("first", "", "works pass", nil)
	p.stops("the queue stops: origin/main fails by itself")
	issues := func(states ...string) {
		t.Helper()
		out := []fakeHostedIssue{}
		for _, state := range states {
			out = append(out, fakeHostedIssue{ID: 5077, Number: 77, NodeID: "I_77", Repo: "https://tracker.example.test/api/v3/repos/team/project", Title: "Old failure", Status: state})
		}
		data, err := json.Marshal(out)
		if err != nil {
			t.Fatal(err)
		}
		qualityCLIFile(t, p.fake, "issues.json", string(data))
	}
	issues("open")
	qualityCommand(t, "queue", "waive", "--test", "logic:tests/logic/old.t::old", "--issue", "#77", "--reason", "the calendar changed")
	issues()
	p.stops("holds only while its Issue is open: Issue #77 could not be read")
	issues("closed")
	p.stops("the queue stops: origin/main fails by itself")
	if q := p.queue(); len(q.Waivers) != 0 || p.waits() != first.id {
		t.Fatalf("the queue holds %+v", q)
	}
}

// known is the one Issue of the tracker, open.
func (p *queueProject) known() {
	p.t.Helper()
	qualityCLIFile(p.t, p.fake, "issues.json", `[{"id":5077,"number":77,"node_id":"I_77","repository_url":"https://tracker.example.test/api/v3/repos/team/project","title":"Old failure","state":"open"}]`)
}

// A waiver covers what the target branch fails, not what a change breaks: once
// the target branch passes the test, whoever repaired it, the waiver is over
// (AC-031).
func TestAWaiverEndsWithTheFailure(t *testing.T) {
	p := newQueueProject(t, queuePolicy(t, ""))
	p.push(map[string]string{"tests/logic/old.t": "old is state.txt good\n", "state.txt": "bad\n"})
	first := p.ready("first", "", "works pass", nil)
	p.stops("the queue stops: origin/main fails by itself")
	p.known()
	waive := []string{"queue", "waive", "--test", "logic:tests/logic/old.t::old", "--issue", "77", "--reason", "the calendar changed"}
	p.push(map[string]string{"other.txt": "other\n"})
	rejectDeliveryCommand(t, "and the target branch has moved to "+p.remoteTip()+" since; mulix queue run finds out whether it still does", waive...)
	p.stops("the queue stops: origin/main fails by itself")
	qualityCommand(t, waive...)

	// It still fails after another push, which the queue finds out.
	p.push(map[string]string{"other.txt": "another\n"})
	looks := func() int {
		return len(slices.DeleteFunc(p.starts(), func(line string) bool { return !strings.HasSuffix(line, "names=tests/logic/old.t::old") }))
	}
	looks()
	p.run()
	first.archived(true)
	if n := looks(); n != 1 {
		t.Fatalf("%d looks at the target branch", n)
	}
	second := p.ready("second", "", "works pass", nil)
	p.run()
	second.archived(true)
	if n := looks(); n != 0 {
		t.Fatalf("%d looks at what the last batch showed", n)
	}

	// A change that defines the suite anew ends it too, and has to wait.
	policy := queuePolicy(t, "")
	head, logic, _ := strings.Cut(policy, "  - id: logic\n")
	anew := p.ready("anew", "", "works pass", map[string]string{quality.PolicyPath: head + "  - id: logic\n" + strings.Replace(logic, "timeout_seconds: 60", "timeout_seconds: 90", 1)})
	p.stops("- `logic` `tests/logic/old.t::old`: a human waived it, but change " + anew.id + " defines the suite anew, and no waiver outlives that; take that one out with mulix queue remove --change " + anew.id + " until the test passes\nAdd a change that repairs it; then run mulix queue run again")
	anew.run("queue", "remove")

	// Someone repairs it past the queue, and a change breaks it again.
	breaks := p.ready("breaks", "", "works pass", map[string]string{"extra.txt": "extra\n"})
	p.push(map[string]string{"tests/logic/old.t": "old is extra.txt\n"})
	if out := p.run(); !strings.Contains(out, "`logic` `tests/logic/old.t::old` passes on origin/main again, so it is no longer waived; it fails in this batch.") || !strings.HasPrefix(breaks.why(), "the batch fails from it on: `logic` `tests/logic/old.t::old`: failed") {
		t.Fatalf("it left for %q; the run says:\n%s", breaks.why(), out)
	}
	breaks.archived(false)
	if q := p.queue(); len(q.Waivers) != 0 || len(q.Base) != 0 {
		t.Fatalf("the waiver outlives the failure: %+v", q)
	}
}

// What a human waived for one change counts in that change's own runs, not in a
// batch: there it takes the queue's own waiver (AC-031).
func TestAChangesOwnWaiverDoesNotCountInTheBatch(t *testing.T) {
	p := newQueueProject(t, queuePolicy(t, ""))
	p.push(map[string]string{"tests/checks/old.t": "old fail\n"})
	p.git(p.root, "fetch", "-q", "origin")
	files, mapped := logicTest("first", "works pass")
	first := p.change("first", "", files, mapped)
	base := filepath.Join(t.TempDir(), "base")
	p.git(p.root, "worktree", "add", "-q", "--detach", base, "origin/main")
	p.known()
	first.refuses("suite checks failed", "verify")
	first.run("baseline", "run", "--checkout", base)
	first.run("baseline", "waive", "--test", "checks:tests/checks/old.t::old", "--issue", "77", "--reason", "known since last week")
	first.deliver()
	first.add()
	p.stops("the queue stops: origin/main fails by itself")
	if p.waits() != first.id {
		t.Fatalf("the queue holds %q", p.waits())
	}
	qualityCommand(t, "queue", "waive", "--test", "checks:tests/checks/old.t::old", "--issue", "77", "--reason", "known since last week")
	p.run()
	first.archived(true)
}

// A suite that breaks without naming a test is searched whole; its change
// leaves (AC-027).
func TestASuiteThatBreaks(t *testing.T) {
	p := newQueueProject(t, queuePolicy(t, ""))
	p.push(map[string]string{"tests/logic/build.t": "compile is value.txt one\nbuilt pass\n"})
	first := p.ready("first", "", "works pass", nil)
	// The suite that breaks is none of those the change's own run needs.
	bad := p.change("bad", "", map[string]string{"value.txt": "two\n"}, "checks tests/checks/style.t::style")
	bad.deliver()
	bad.add()
	p.run()
	first.archived(true)
	if why := bad.why(); !strings.HasPrefix(why, "the batch fails from it on: suite `logic`: ") {
		t.Fatalf("why = %q", why)
	}
	if batches, err := quality.Batches(t.Context(), p.root); err != nil || len(batches) != 1 {
		t.Fatalf("%d batches are kept, %v", len(batches), err)
	}
}

// A suite that never finishes stops the queue and blames nobody (AC-029).
func TestASuiteThatNeverFinishes(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no exit code names a signal there")
	}
	p := newQueueProject(t, queuePolicy(t, ""))
	third := p.ready("third", "", "works pass", nil)
	qualityCLIFile(t, p.trees, "kill-logic-run", "")
	p.starts()
	p.stops("the batch stopped, and no change left: suite logic did not finish, not the second time either: ")
	if n := p.suiteStarts("logic"); p.waits() != third.id || n != 2 && n != 3 && n != 4 {
		t.Fatalf("logic ran %d times, the queue holds %q", n, p.waits())
	}
	if err := os.Remove(filepath.Join(p.trees, "kill-logic-run")); err != nil {
		t.Fatal(err)
	}
	p.run()
	third.archived(true)
	if batches, err := quality.Batches(t.Context(), p.root); err != nil || len(batches) != 1 {
		t.Fatalf("%d batches are kept, %v", len(batches), err)
	}
}
