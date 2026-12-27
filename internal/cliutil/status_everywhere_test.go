package cliutil

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/quality"
	"github.com/z-fenix/mulix-coding/internal/state"
)

// mulix status lists every change of every worktree: its phase, its place in
// the merge queue or why it left that, what it waits for, and which of them
// wait for the human (AC-039).
func TestStatusShowsEveryChange(t *testing.T) {
	p := newQueueProject(t, queuePolicy(t, ""))
	lines := func() (string, string) { t.Helper(); return p.status() }
	if out, _ := lines(); strings.Contains(out, "under way") || strings.Contains(out, "waiting") {
		t.Fatalf("without a change:\n%s", out)
	}
	shows := func(out, title string, c *queuedChange, want string) { t.Helper(); c.listed(out, title, want) }

	draft := &queuedChange{p: p, root: filepath.Join(t.TempDir(), "draft")}
	p.git(p.root, "worktree", "add", "-q", "--detach", draft.root, "origin/main")
	draft.run("new", "Draft", "--global")
	id, err := state.Active(draft.root)
	if err != nil {
		t.Fatal(err)
	}
	draft.id = id
	files, mapped := logicTest("asks", "works pass")
	asks := p.change("asks", "", files, mapped)
	out, human := lines()
	shows(out, "under way", draft, "specify; TREE; next: its spec and tasks\n")
	shows(out, "under way", asks, "verify; TREE; next: Check current review and final test evidence")
	if human != "" {
		t.Fatalf("a spec that is being written waits for the human:\n%s", out)
	}
	qualityCLIFile(t, draft.root, draft.state().SpecPath, fakeTrackerSpec)
	out, human = lines()
	shows(out, "under way", draft, "specify; TREE; next: the human's confirmation of the spec and its tasks\n")
	if human != draft.id {
		t.Fatalf("the human is asked for %q", human)
	}

	asks.deliver()
	back := p.ready("back", "", "works pass", nil)
	waits := p.ready("waits", "", "works pass", nil)
	left := p.ready("left", "", "works pass", nil)
	left.run("queue", "remove", "--reason", "after the release")
	back.run("state", "transition", "archive-feedback", "--reason", "one more case")
	out, human = lines()
	shows(out, "under way", back, "build; TREE; next: ")
	if !strings.Contains(out, "; it left the merge queue: it went back to be changed: one more case\n") {
		t.Fatalf("status does not say why the change left:\n%s", out)
	}
	const archive = inArchiveTitle
	shows(out, archive, asks, "PR #10 of team/project; TREE; needs the human's approval and mulix queue add\n")
	shows(out, archive, waits, "PR #12 of team/project; TREE; needs mulix queue run: it waits in the merge queue, position 1 of 1\n")
	shows(out, archive, left, "PR #13 of team/project; TREE; needs another mulix queue add once that is settled: it left the merge queue: it was taken out: after the release\n")
	if human != asks.id+", "+draft.id && human != draft.id+", "+asks.id {
		t.Fatalf("the human is asked for %q", human)
	}

	// The standing approval leaves nothing to ask about the merge.
	p.push(map[string]string{quality.ConstitutionPath: "# C\n\n## Standing merge approval\n\nMerge what passed.\n"})
	p.git(p.root, "fetch", "-q", "origin")
	out, human = lines()
	shows(out, archive, asks, "PR #10 of team/project; TREE; needs mulix queue add: its merge is approved\n")
	if human != draft.id {
		t.Fatalf("the human is asked for %q", human)
	}
}

// status is what mulix status prints, and the changes it says wait for the
// human.
func (p *queueProject) status() (out, human string) {
	p.t.Helper()
	out = qualityCommand(p.t, "status")
	_, human, _ = strings.Cut(out, "waiting for the human: ")
	return out, strings.TrimSpace(human)
}

// top is the checkout that holds dir, spelled as mulix prints it.
func (p *queueProject) top(dir string) string {
	p.t.Helper()
	return filepath.FromSlash(p.git(dir, "rev-parse", "--show-toplevel"))
}

const inArchiveTitle = "in archive, waiting to merge or to be closed"

// listed checks the change's line under the title; TREE stands for its worktree.
func (c *queuedChange) listed(out, title, want string) {
	c.p.t.Helper()
	_, list, found := strings.Cut(out, title+", in every worktree:\n")
	top := c.p.top(c.root)
	if want = strings.ReplaceAll(want, "TREE", "worktree "+top); !found || !strings.Contains(list, "  "+c.id+": "+want) {
		c.p.t.Fatalf("status lacks %q of %s:\n%s", want, c.id, out)
	}
}

// A queue that stopped says why until it runs again, and asks for the human
// when the target branch fails by itself (AC-039).
func TestStatusShowsAStoppedQueue(t *testing.T) {
	p := newQueueProject(t, queuePolicy(t, "prepare: {command: "+treeCommand(t, "queue", "prepare")+"}\n"))
	c := p.ready("first", "", "works pass", nil)
	waits := "PR #10 of team/project; TREE; needs mulix queue run: it waits in the merge queue, position 1 of 1"
	const unprepared = "the batch could not start, and no change left: the prepare command failed"
	qualityCLIFile(t, p.trees, "fail-queue-prepare", "")
	p.stops(unprepared)
	out, human := p.status()
	c.listed(out, inArchiveTitle, waits+"; the last run stopped: "+unprepared)
	if human != "" {
		t.Fatalf("the human is asked for %q", human)
	}
	if err := os.Remove(filepath.Join(p.trees, "fail-queue-prepare")); err != nil {
		t.Fatal(err)
	}
	p.push(map[string]string{"tests/logic/old.t": "old fail\n"})
	p.stops("the queue stops: origin/main fails by itself")
	out, human = p.status()
	c.listed(out, inArchiveTitle, waits+"; the last run stopped: the queue stops: origin/main fails by itself")
	if human != c.id || !strings.Contains(out, "- `logic` `tests/logic/old.t::old` Add a change that repairs it, or let a human waive a test") {
		t.Fatalf("the human is asked for %q:\n%s", human, out)
	}
	p.push(map[string]string{"tests/logic/old.t": "old pass\n"})
	p.run()
	c.archived(true)
	if p.queue().Stopped != nil {
		t.Fatal("the queue still says that it stopped")
	}
}

// Whether a change goes through the queue is the target branch's to say, not
// the change's own checkout's (AC-039, AC-041).
func TestStatusGoesByTheTargetBranch(t *testing.T) {
	with := queuePolicy(t, "")
	p := newQueueProject(t, strings.Replace(with, "queue: true\n", "", 1))
	files, mapped := logicTest("opens", "works pass")
	files[quality.PolicyPath] = with
	opens := p.change("opens", "", files, mapped)
	opens.deliver()
	files, mapped = logicTest("older", "works pass")
	older := p.change("older", "", files, mapped)
	older.deliver()
	out, human := p.status()
	for _, c := range []*queuedChange{opens, older} {
		c.listed(out, inArchiveTitle, "PR #"+c.number+" of team/project; TREE; needs the human's merge\n")
	}
	if !strings.Contains(human, opens.id) || !strings.Contains(human, older.id) {
		t.Fatalf("the human is asked for %q", human)
	}

	p.push(map[string]string{quality.PolicyPath: with})
	p.git(p.root, "fetch", "-q", "origin")
	older.request(`"head":"` + p.git(older.root, "rev-parse", "HEAD") + `","state":"open"`)
	out, _ = p.status()
	older.listed(out, inArchiveTitle, "PR #11 of team/project; TREE; needs the human's approval and mulix queue add\n")
	older.commit("one more")
	older.run("integration", "prepare")
	out, human = p.status()
	older.listed(out, inArchiveTitle, "no PR yet for team/project; TREE; needs its PR, recorded with mulix integration link, and mulix queue add\n")
	if human != opens.id {
		t.Fatalf("the human is asked for %q", human)
	}

	// A PR that somebody closed, and a review that keeps blocking.
	opens.request(`"head":"` + p.git(opens.root, "rev-parse", "HEAD") + `","state":"closed"`)
	out, human = p.status()
	opens.listed(out, inArchiveTitle, "PR #10 of team/project; TREE; needs a decision: its PR was closed without merging\n")
	if human != opens.id {
		t.Fatalf("the human is asked for %q", human)
	}
}

// A state that this mulix cannot read hides no change (AC-039).
func TestStatusNamesAnUnreadableState(t *testing.T) {
	p := newQueueProject(t, queuePolicy(t, ""))
	files, mapped := logicTest("first", "works pass")
	c := p.change("first", "", files, mapped)
	qualityCLIFile(t, c.root, ".mulix/.runtime/"+c.id+"/state.yaml", "schema: mulix.later\n")
	out, _ := p.status()
	if top := p.top(c.root); !strings.Contains(out, "  "+c.id+": its state cannot be read; worktree "+top+": ") {
		t.Fatalf("status:\n%s", out)
	}
}
