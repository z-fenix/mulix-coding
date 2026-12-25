package cliutil

import (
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
	lines := func() (string, string) {
		t.Helper()
		out := qualityCommand(t, "status")
		_, human, _ := strings.Cut(out, "waiting for the human: ")
		return out, strings.TrimSpace(human)
	}
	if out, _ := lines(); strings.Contains(out, "under way") || strings.Contains(out, "waiting") {
		t.Fatalf("without a change:\n%s", out)
	}
	shows := func(out, title string, c *queuedChange, want string) {
		t.Helper()
		_, list, found := strings.Cut(out, title+", in every worktree:\n")
		top := p.git(c.root, "rev-parse", "--show-toplevel")
		if want = strings.ReplaceAll(want, "TREE", "worktree "+top); !found || !strings.Contains(list, "  "+c.id+": "+want) {
			t.Fatalf("status lacks %q of %s:\n%s", want, c.id, out)
		}
	}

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
	shows(out, "under way", draft, "specify; TREE; next: the human's answers and confirmation of the spec and its tasks\n")
	shows(out, "under way", asks, "verify; TREE; next: Check current review and final test evidence")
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
	const archive = "waiting to merge or to be closed"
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
