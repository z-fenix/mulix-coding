package cliutil

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/z-fenix/mulix-coding/internal/lockfile"
	"github.com/z-fenix/mulix-coding/internal/quality"
	"github.com/z-fenix/mulix-coding/internal/queue"
	"github.com/z-fenix/mulix-coding/internal/state"
)

// logicTest is a change's one mapped test in the logic suite.
func logicTest(name, line string) (files map[string]string, mapped string) {
	file := "tests/logic/" + name + ".t"
	return map[string]string{file: line + "\n"}, "logic " + file + "::" + strings.Fields(line)[0]
}

// ready takes a change all the way into the queue. files are extra ones.
func (p *queueProject) ready(name, from, line string, files map[string]string) *queuedChange {
	p.t.Helper()
	delivered, mapped := logicTest(name, line)
	for path, text := range files {
		delivered[path] = text
	}
	c := p.change(name, from, delivered, mapped)
	c.deliver()
	c.add()
	return c
}

func (c *queuedChange) add() string {
	c.p.t.Helper()
	return c.run("queue", "add", "--approved", "合并吧")
}

func (p *queueProject) store() *queue.Store {
	p.t.Helper()
	store, err := queue.Open(p.t.Context(), p.root)
	if err != nil {
		p.t.Fatal(err)
	}
	return store
}

func (p *queueProject) queue() queue.Queue {
	p.t.Helper()
	q, err := p.store().Load()
	if err != nil {
		p.t.Fatal(err)
	}
	return q
}

func (p *queueProject) waits() string {
	var ids []string
	for _, e := range p.queue().Entries {
		ids = append(ids, e.Change)
	}
	return strings.Join(ids, " ")
}

// why is the reason for which the change left the queue.
func (c *queuedChange) why() string {
	for _, d := range c.p.queue().Left {
		if d.Change == c.id {
			return d.Reason
		}
	}
	return ""
}

func (p *queueProject) run(args ...string) string {
	p.t.Helper()
	return qualityCommand(p.t, append([]string{"queue", "run"}, args...)...)
}

func (p *queueProject) stops(reason string, args ...string) {
	p.t.Helper()
	rejectDeliveryCommand(p.t, reason, append([]string{"queue", "run"}, args...)...)
}

// during runs a script in the middle of the next suite.
func (p *queueProject) during(script string) {
	p.t.Helper()
	qualityCLIFile(p.t, p.trees, "during", "set -e\n"+script+"\n")
}

func (c *queuedChange) archived(want bool) {
	c.p.t.Helper()
	if got := c.state().Archived; got != want {
		c.p.t.Fatalf("change %s: archived = %v", c.id, got)
	}
}

// shows checks what mulix status says of the change.
func (p *queueProject) shows(c *queuedChange, want string) {
	p.t.Helper()
	status := qualityCommand(p.t, "status")
	for line := range strings.Lines(status) {
		if strings.HasPrefix(line, "  "+c.id+": ") && strings.Contains(line, want) {
			return
		}
	}
	p.t.Fatalf("mulix status does not say %q of %s:\n%s", want, c.id, status)
}

func shorten(t *testing.T, wait *time.Duration, to time.Duration) {
	t.Helper()
	old := *wait
	*wait = to
	t.Cleanup(func() { *wait = old })
}

type writer func([]byte) (int, error)

func (w writer) Write(line []byte) (int, error) { return w(line) }

// One queue of a project runs at a time on a machine: another run waits for it
// (AC-016).
func TestOneQueueRunsAtATime(t *testing.T) {
	p := newQueueProject(t, queuePolicy(t, ""))
	first := p.ready("first", "", "works pass", nil)
	p.starts()
	lock, err := lockfile.AcquireMachine(t.Context(), p.store().RunKey(), "another run", nil)
	if errors.Is(err, lockfile.ErrUnsupported) {
		t.Skip("no file locks here")
	}
	if err != nil {
		t.Fatal(err)
	}
	started := make(chan string, 1)
	var said bytes.Buffer
	cmd := NewRootCmd()
	cmd.SetArgs([]string{"queue", "run"})
	cmd.SetOut(io.Discard)
	cmd.SetErr(writer(func(line []byte) (int, error) {
		if said.Len() == 0 { // it waits
			started <- strings.Join(p.starts(), "\n")
			_ = lock.Release()
		}
		return said.Write(line)
	}))
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if early := <-started; early != "" || !strings.HasPrefix(said.String(), "waiting for this project's merge queue, run by another run; Ctrl-C stops waiting\n") {
		t.Fatalf("it ran %q beside the other one and said:\n%s", early, said.String())
	}
	first.archived(true)
}

// Two changes that wait are merged in turn into one batch, every test of every
// suite runs on it once, and that very commit becomes the target branch. Both
// are archived with it as their full backstop (AC-016, AC-018, AC-021, AC-022).
func TestTheQueueMergesABatch(t *testing.T) {
	p := newQueueProject(t, queuePolicy(t, "prepare: {command: "+treeCommand(t, "queue", "prepare")+"}\npreflight: {command: "+treeCommand(t, "queue", "ready")+"}\n"))
	base := p.remoteTip()
	first := p.ready("first", "", "works pass", nil)
	second := p.ready("second", "", "works pass", nil)
	if got := p.waits(); got != first.id+" "+second.id {
		t.Fatalf("the queue holds %q", got)
	}
	p.starts()
	out := p.run()
	first.archived(true)
	second.archived(true)

	tip := p.remoteTip()
	line := strings.Fields(p.git(p.remote, "log", "--first-parent", "--reverse", "--format=%H", base+"..main"))
	if len(line) != 2 || line[1] != tip || p.git(p.remote, "log", "-1", "--format=%P", line[0]) != base+" "+p.git(first.root, "rev-parse", "HEAD") {
		t.Fatalf("the target branch went through %q", line)
	}
	if subject := p.git(p.remote, "log", "-1", "--format=%s", line[0]); subject != "Merge value returns two (team/project#10)" {
		t.Fatalf("the merge says %q", subject)
	}
	starts := p.starts()
	short := tip[:12]
	// How many shards of logic run depends on the machine's load.
	want := []string{"checks run " + short, "logic list " + short, "logic run " + short, "queue prepare " + short, "queue ready " + short}
	var got []string
	for _, s := range starts {
		got = append(got, strings.Join(strings.Fields(s)[:3], " "))
	}
	slices.Sort(got)
	if got = slices.Compact(got); !slices.Equal(got, want) {
		t.Fatalf("the batch ran %q", starts)
	}
	for i, c := range []*queuedChange{first, second} {
		s := c.state()
		if s.Integration.Evidence.ResultOID != line[i] || s.Integration.Evidence.ForgeOID != "" || s.Regression.Source != quality.RegressionBatch || s.Regression.Commit != tip || !slices.Equal(s.Regression.Suites, []string{"checks", "logic"}) {
			t.Fatalf("change %s: %+v, %+v", c.id, s.Integration.Evidence, s.Regression)
		}
		if a := s.Integration.Approval; a == nil || a.Words != "合并吧" || a.By != "human" {
			t.Fatalf("approval = %+v", a)
		}
	}
	batches, err := quality.Batches(t.Context(), p.root)
	if err != nil || len(batches) != 1 {
		t.Fatalf("batches = %v, %v", batches, err)
	}
	if b := batches[0]; b.Base != base || len(b.Changes) != 2 || b.Changes[1].Merge != tip || b.Changes[1].Tests[0].String() != "`logic` `tests/logic/second.t::works` (AC-001) passed" {
		t.Fatalf("batch = %+v", b)
	}
	if q := p.queue(); len(q.Entries)+len(q.Left)+len(q.Closing) != 0 || q.Running != nil {
		t.Fatalf("the queue keeps %+v", q)
	}
	if _, err := os.Stat(p.store().Checkout()); !os.IsNotExist(err) || strings.Contains(p.git(p.root, "worktree", "list"), "checkout") {
		t.Fatalf("the queue's worktree stays: %v", err)
	}
	for _, want := range []string{"Testing batch " + tip, "Every suite passed on " + tip, "Pushed " + tip + " to origin/main.", "Change " + first.id + " is archived (", "The merge queue is empty."} {
		if !strings.Contains(out, want) {
			t.Fatalf("the run does not say %q:\n%s", want, out)
		}
	}
	if out := p.run(); !strings.Contains(out, "The merge queue is empty.") || len(p.starts()) != 0 {
		t.Fatalf("an empty queue ran something:\n%s", out)
	}
}

// A change joins only when it is ready in every respect, and is told all that
// it lacks (AC-015).
func TestJoiningTheQueue(t *testing.T) {
	p := newQueueProject(t, queuePolicy(t, ""))
	files, mapped := logicTest("first", "works pass")
	c := p.change("first", "", files, mapped)
	c.refuses("only a change in its archive phase, unarchived, can join the merge queue; this one is in verify", "queue", "add")
	c.run("verify")
	c.run("state", "transition", "verify-pass")
	c.refuses("its candidate: run mulix integration prepare", "queue", "add")
	c.commit("the change's record")
	c.run("integration", "prepare")
	c.refuses("cannot join the merge queue yet:\n- its PR, recorded with mulix integration link\n- a human's approval of the merge: show them the PR, and pass on what they say with --approved", "queue", "add")
	p.git(c.root, "push", "-q", "origin", c.branch)
	c.number = "10"
	c.request("")
	c.run("integration", "link", "10")
	c.refuses("cannot join the merge queue yet:\n- a human's approval of the merge", "queue", "add")
	if c.state().Integration.Approval != nil || p.waits() != "" {
		t.Fatal("a refusal left something behind")
	}

	head := p.git(c.root, "rev-parse", "HEAD")
	older := p.git(c.root, "rev-parse", "HEAD~1")
	c.request(`"head":"` + older + `","state":"open"`)
	c.refuses("a PR at the candidate "+head+": #10 is at "+older, "queue", "add", "--approved", "合并")
	c.request(`"head":"` + head + `","state":"closed"`)
	c.refuses("an open PR: #10 is closed", "queue", "add", "--approved", "合并")
	c.request(`"head":"` + head + `","state":"open","base":"develop"`)
	c.refuses("a PR into main: #10 goes into develop", "queue", "add", "--approved", "合并")
	c.request("")
	qualityCLIFile(t, c.root, "value.txt", "two\n")
	c.refuses("a review and a final run that hold: ", "queue", "add", "--approved", "合并")
	qualityCLIFile(t, c.root, "value.txt", "one\n")

	p.shows(c, "needs the human's approval and mulix queue add")
	if out := c.add(); !strings.Contains(out, "position 1: candidate "+head+", PR #10") {
		t.Fatalf("queue add says:\n%s", out)
	}
	if out := c.run("queue", "add"); !strings.Contains(out, "position 1") || len(p.queue().Entries) != 1 {
		t.Fatalf("a second add changed the queue:\n%s", out)
	}
	p.shows(c, "needs mulix queue run: it waits in the merge queue, position 1 of 1")
	// Also while its policy does not load.
	qualityCLIFile(t, c.root, quality.PolicyPath, "suites: {\n")
	if out := c.run("queue", "remove", "--reason", "wait for the docs"); !strings.Contains(out, "Change "+c.id+" left the merge queue: it was taken out: wait for the docs") || p.waits() != "" {
		t.Fatalf("queue remove says:\n%s", out)
	}
	p.git(c.root, "checkout", "-q", "--", quality.PolicyPath)
	p.shows(c, "needs another mulix queue add once that is settled: it left the merge queue: it was taken out: wait for the docs")
	c.refuses("does not wait in the merge queue", "queue", "remove")
	// The approval was for this candidate, which is still the same.
	c.run("queue", "add")
}

// A project that has no queue on its target branch keeps merging as before.
func TestNoQueueOnTheTargetBranch(t *testing.T) {
	p := newQueueProject(t, strings.Replace(queuePolicy(t, ""), "queue: true\n", "", 1))
	files, mapped := logicTest("first", "works pass")
	c := p.change("first", "", files, mapped)
	c.deliver()
	c.refuses("on origin/main does not say queue: true, so the project has no merge queue: a human merges the PR", "queue", "add", "--approved", "合并")
	p.stops("so the project has no merge queue")

	c.mergeOnTheForge()
	c.run("state", "transition", "archived")
	if s := c.state(); s.Regression.Source != quality.RegressionFinalRun {
		t.Fatalf("regression = %+v", s.Regression)
	}
}

// mergeOnTheForge merges the change's PR with the platform's button.
func (c *queuedChange) mergeOnTheForge() string {
	c.p.t.Helper()
	dir := filepath.Join(c.p.t.TempDir(), "forge")
	c.p.git(c.p.root, "clone", "-q", c.p.remote, dir)
	c.p.git(dir, "merge", "-q", "--no-ff", "-m", "Merge pull request #"+c.number, "origin/"+c.branch)
	c.p.git(dir, "push", "-q", "origin", "main")
	return c.p.remoteTip()
}

// The own final run of one change goes on while the queue tests another
// (AC-014), and a change can be taken out meanwhile (AC-015): the batch is not
// pushed with it, and the others go again without it.
func TestAChangeLeavesWhileItsBatchRuns(t *testing.T) {
	p := newQueueProject(t, queuePolicy(t, ""))
	first := p.ready("first", "", "works pass", nil)
	second := p.ready("second", "", "works pass", nil)
	files, mapped := logicTest("third", "works pass")
	third := p.change("third", "", files, mapped)
	mulix := p.mulixScript()
	p.during("(cd '" + third.root + "' && " + mulix + " verify)\n(cd '" + first.root + "' && " + mulix + " queue remove --reason 'not yet')")
	base := p.remoteTip()
	out := p.run()
	if !third.state().FinalRun.Success {
		t.Fatal("the third change could not verify while the queue ran")
	}
	if !strings.Contains(out, "Change "+first.id+" no longer waits as it was tested, so this batch is not pushed") || first.why() != "it was taken out: not yet" {
		t.Fatalf("the run says:\n%s", out)
	}
	first.archived(false)
	second.archived(true)
	if n := p.git(p.remote, "rev-list", "--first-parent", "--count", base+"..main"); n != "1" {
		t.Fatalf("%s merges were pushed", n)
	}
}

// mulixScript is a command that runs mulix as a process of its own.
func (p *queueProject) mulixScript() string {
	p.t.Helper()
	exe, err := os.Executable()
	if err != nil {
		p.t.Fatal(err)
	}
	// A suite's process is this binary too, whose TestMain sets other places.
	env := "MULIX_RUN_ARGS=1"
	for _, name := range []string{quality.RegressionDirEnv, lockfile.MachineDirEnv} {
		env += " " + name + "='" + os.Getenv(name) + "'"
	}
	return env + " '" + exe + "'"
}

// A change that conflicts leaves with the names of the files; the others go on
// (AC-023).
func TestAConflictLeavesTheQueue(t *testing.T) {
	p := newQueueProject(t, queuePolicy(t, ""))
	first := p.ready("first", "", "works pass", map[string]string{"value.txt": "first\n"})
	second := p.ready("second", "", "works pass", map[string]string{"value.txt": "second\n"})
	third := p.ready("third", "", "works pass", nil)
	out := p.run()
	first.archived(true)
	second.archived(false)
	third.archived(true)
	if why := second.why(); !strings.Contains(why, "it conflicts with origin/main and the changes before it in value.txt;") || !strings.Contains(out, "Change "+second.id+" left the merge queue: it conflicts with") {
		t.Fatalf("why = %q:\n%s", why, out)
	}
	if got := p.git(p.remote, "show", "main:value.txt"); got != "first" {
		t.Fatalf("value.txt = %q", got)
	}
}

// A change that contains the commits of another one comes after it, waits for
// it, and leaves with it (AC-024).
func TestAChangeThatContainsAnother(t *testing.T) {
	p := newQueueProject(t, queuePolicy(t, ""))
	files, mapped := logicTest("lower", "works pass")
	lower := p.change("lower", "", files, mapped)
	files, mapped = logicTest("upper", "works pass")
	upper := p.change("upper", lower.branch, files, mapped)
	upper.deliver()
	upper.refuses("- change "+lower.id+" first: this one contains commits of it, and it does not wait in the queue", "queue", "add", "--approved", "合并")
	lower.deliver()
	lower.add()
	upper.add()

	if out := lower.run("queue", "remove"); !strings.Contains(out, "Change "+upper.id+" left the merge queue: it contains commits of "+lower.id) || p.waits() != "" {
		t.Fatalf("taking out the lower change says:\n%s", out)
	}
	lower.add()
	upper.add()
	// The order in which they came does not matter.
	if err := p.store().Update(t.Context(), func(q *queue.Queue) error { slices.Reverse(q.Entries); return nil }); err != nil {
		t.Fatal(err)
	}
	p.run()
	lower.archived(true)
	upper.archived(true)
	line := strings.Fields(p.git(p.remote, "log", "--first-parent", "--reverse", "-2", "--format=%H", "main"))
	if lower.state().Integration.Evidence.ResultOID != line[0] || upper.state().Integration.Evidence.ResultOID != line[1] {
		t.Fatalf("merged in the wrong order: %q", line)
	}
}

// When the lower change conflicts, the upper one leaves with it.
func TestAnUpperChangeLeavesWithTheLower(t *testing.T) {
	p := newQueueProject(t, queuePolicy(t, ""))
	files, mapped := logicTest("lower", "works pass")
	files["value.txt"] = "lower\n"
	lower := p.change("lower", "", files, mapped)
	files, mapped = logicTest("upper", "works pass")
	upper := p.change("upper", lower.branch, files, mapped)
	lower.deliver()
	upper.deliver()
	other := p.ready("other", "", "works pass", map[string]string{"value.txt": "other\n"})
	lower.add()
	upper.add()
	p.run()
	other.archived(true)
	if !strings.Contains(lower.why(), "it conflicts with") || !strings.Contains(upper.why(), "it contains commits of "+lower.id+", which left the queue") {
		t.Fatalf("lower: %q, upper: %q", lower.why(), upper.why())
	}
}

// Each change is checked again right before the push; one that no longer holds
// leaves, and the others are tested again without it (AC-020).
func TestEveryChangeIsCheckedBeforeThePush(t *testing.T) {
	p := newQueueProject(t, queuePolicy(t, ""))
	pull := func(c *queuedChange, fields string) string {
		return `printf '{` + fields + `}' > '` + filepath.Join(p.fake, "pull-"+c.number+".json") + "'"
	}
	cases := []struct {
		name, want string
		during     func(c *queuedChange) string
	}{
		{"phase", "it went back to be changed: the human saw a mistake", func(c *queuedChange) string {
			return "(cd '" + c.root + "' && " + p.mulixScript() + " state transition archive-feedback --reason 'the human saw a mistake')"
		}},
		{"closed", "it lacks an open PR: #11 is closed", func(c *queuedChange) string {
			return pull(c, `"head":"`+p.git(c.root, "rev-parse", "HEAD")+`","state":"closed"`)
		}},
		{"pushed", "it lacks a PR at the candidate ", func(c *queuedChange) string {
			return pull(c, `"head":"`+p.git(c.root, "rev-parse", "HEAD~1")+`","state":"open"`)
		}},
		{"content", "it lacks a review and a final run that hold: ", func(c *queuedChange) string {
			return "echo two > '" + filepath.Join(c.root, "value.txt") + "'"
		}},
		{"approval", "it lacks an approval of the merge", func(c *queuedChange) string {
			file := state.PathFor(c.root, c.id)
			return "sed '/^  approval:/,/^    at:/d' '" + file + "' > '" + file + ".new' && mv '" + file + ".new' '" + file + "'"
		}},
		{"holds", "", func(*queuedChange) string { return "" }},
	}
	var changes []*queuedChange
	script := ""
	for _, tc := range cases {
		c := p.ready(tc.name, "", "works pass", nil)
		changes = append(changes, c)
		script += tc.during(c) + "\n"
	}
	p.during(script)
	base := p.remoteTip()
	p.run()
	for i, tc := range cases {
		c := changes[i]
		if s := c.state(); s.Archived != (tc.want == "") || !strings.HasPrefix(c.why(), tc.want) {
			t.Errorf("%s: archived %v, left for %q, want %q", tc.name, s.Archived, c.why(), tc.want)
		}
	}
	if n := p.git(p.remote, "rev-list", "--first-parent", "--count", base+"..main"); n != "1" {
		t.Fatalf("%s merges were pushed", n)
	}
}

// A target branch that moved while the batch was tested is never forced: the
// batch is made and tested anew on top (AC-021).
func TestTheTargetBranchMovesMeanwhile(t *testing.T) {
	p := newQueueProject(t, queuePolicy(t, ""))
	first := p.ready("first", "", "works pass", nil)
	forge := filepath.Join(t.TempDir(), "forge")
	p.during("git clone -q '" + p.remote + "' '" + forge + "'\ncd '" + forge + "'\necho other > other.txt\ngit add other.txt\ngit commit -qm other\ngit push -q origin main")
	p.starts()
	out := p.run()
	first.archived(true)
	if !strings.Contains(out, "origin/main moved to ") || p.git(p.remote, "log", "--format=%s", "-1", "main^1") != "other" {
		t.Fatalf("the run says:\n%s", out)
	}
	if n := strings.Count(strings.Join(p.starts(), "\n"), "checks run "); n != 2 {
		t.Fatalf("the checks ran %d times", n)
	}
}

// A push the forge refuses for another reason stops the queue and sends no
// change away.
func TestARefusedPushStops(t *testing.T) {
	p := newQueueProject(t, queuePolicy(t, ""))
	files, mapped := logicTest("past", "works pass")
	past := p.change("past", "", files, mapped)
	past.deliver()
	merged := past.mergeOnTheForge()
	first := p.ready("first", "", "works pass", nil)
	hook := filepath.Join(p.remote, "hooks", "pre-receive")
	qualityCLIFile(t, p.remote, "hooks/pre-receive", "#!/bin/sh\necho 'main is protected' >&2\nexit 1\n")
	if err := os.Chmod(hook, 0755); err != nil {
		t.Fatal(err)
	}
	base := p.remoteTip()
	p.stops("every test passed, but the batch could not be pushed, and no change left: ")
	// What never reached the target branch proves nothing of it.
	past.refuses("archive needs a batch of the merge queue that holds merge result "+merged, "state", "transition", "archived")
	if p.remoteTip() != base || p.waits() != first.id || p.queue().Running != nil {
		t.Fatalf("the queue holds %+v", p.queue())
	}
}

// What a change's end lacks after the push keeps no other change, shows in
// mulix status, and is done by the next run without testing again (AC-022,
// AC-025).
func TestTheEndOfAChangeIsMadeUpFor(t *testing.T) {
	shorten(t, &closeWait, 100*time.Millisecond)
	p := newQueueProject(t, queuePolicy(t, ""))
	first := p.ready("first", "", "works pass", nil)
	second := p.ready("second", "", "works pass", nil)
	first.request(fmt.Sprintf(`"head":%q,"state":"open","lag":true`, p.git(first.root, "rev-parse", "HEAD")))
	out := p.run()
	first.archived(false)
	second.archived(true)
	if !strings.Contains(out, "- "+first.id+": it merged, but could not be archived: the linked request has not verifiably merged") {
		t.Fatalf("the run says:\n%s", out)
	}
	p.shows(first, "needs mulix queue run, which does what is missing: it merged, but could not be archived: the linked request")
	p.starts()
	// The forge may name another commit of the push than the change's own.
	tip := p.remoteTip()
	first.request(fmt.Sprintf(`"head":%q,"state":"open","result":%q`, p.git(first.root, "rev-parse", "HEAD"), tip))
	out = p.run()
	first.archived(true)
	if starts := p.starts(); len(starts) != 0 || len(p.queue().Closing) != 0 {
		t.Fatalf("closing a change started %q and left %+v", starts, p.queue().Closing)
	}
	own := p.git(p.remote, "rev-parse", "main~1")
	if e := first.state().Integration.Evidence; e.ResultOID != own || e.ForgeOID != tip || !strings.Contains(out, "). It merged as "+own+"; the forge names "+tip+".") {
		t.Fatalf("evidence = %+v:\n%s", e, out)
	}
}

// The run closes the change's Issues too. When the tracker fails there, the next
// run, or mulix tracker close, does it (AC-022).
func TestTheQueueClosesTheIssues(t *testing.T) {
	p := newQueueProject(t, queuePolicy(t, ""))
	p.published = true
	first := p.ready("first", "", "works pass", nil)
	p.published = false
	issues := p.trackerFixture.remote()
	broken := slices.Clone(issues)
	broken[0].ID++ // never close another Issue at the same number
	data, err := json.Marshal(broken)
	if err != nil {
		t.Fatal(err)
	}
	p.during("cat > '" + filepath.Join(p.fake, "issues.json") + "' <<'END'\n" + string(data) + "\nEND")
	p.run()
	first.archived(false)
	p.shows(first, "it merged, but could not be archived: tracker sync: ")

	p.setRemote(issues)
	p.run()
	first.archived(true)
	for _, issue := range p.trackerFixture.remote() {
		if issue.Status != "closed" {
			t.Fatalf("Issue %d is %s", issue.Number, issue.Status)
		}
	}
	if q := p.queue(); len(q.Closing) != 0 {
		t.Fatalf("the queue keeps %+v", q.Closing)
	}
}

// An item that a list lost stops the batch until it is back, or a human lets it
// go: then until one batch has passed without it (AC-019).
func TestAHumanLetsAListedItemGo(t *testing.T) {
	policy := queuePolicy(t, "")
	p := newQueueProject(t, policy)
	p.ready("first", "", "works pass", nil)
	p.run()
	rejectDeliveryCommand(t, "no batch has seen the list of suite logic lack anything; mulix queue run finds that out", "queue", "waive", "--missing", "logic", "--reason", "moved")

	// The list skips a file that is still there.
	qualityCLIFile(t, p.trees, "skip", "tests/logic/old.t")
	second := p.ready("second", "", "works pass", nil)
	p.stops("- suite `logic`: the lists lost 1 item(s) that it had in the last batch that passed, whose files did not change since: `tests/logic/old.t`\nAdd a change that repairs it, or let a human let an item go with mulix queue waive --missing SUITE[:ITEM]")
	for args, want := range map[string]string{
		"--reason moved":                          "name what may pass: --test SUITE:TEST or --missing SUITE[:ITEM]",
		"--missing logic:tests/logic/old.t":       "a waiver needs --reason",
		"--missing logic:tests/x.t --reason gone": "no batch has seen the list of suite logic lack `tests/x.t`",
		"--missing checks --reason gone":          "no batch has seen the list of suite checks lack anything",
	} {
		rejectDeliveryCommand(t, want, append([]string{"queue", "waive"}, strings.Fields(args)...)...)
	}
	if out := qualityCommand(t, "queue", "waive", "--missing", "logic:tests/logic/old.t", "--reason", "covered by the new one"); !strings.Contains(out, "may lack `tests/logic/old.t` with whatever merges next") {
		t.Fatalf("waive says:\n%s", out)
	}
	// A batch that is not pushed does not use the waiver up.
	p.during("git clone -q '" + p.remote + "' '" + p.trees + "/forge'\ncd '" + p.trees + "/forge'\necho other > other.txt\ngit add other.txt\ngit commit -qm other\ngit push -q origin main")
	if out := p.run(); !strings.Contains(out, "Gone from the lists, as a human agreed: logic:tests/logic/old.t") || !strings.Contains(out, "origin/main moved to ") {
		t.Fatalf("the run says:\n%s", out)
	}
	second.archived(true)
	if q := p.queue(); len(q.Missing) != 0 || len(q.Lost) != 0 {
		t.Fatalf("the waiver outlives its use: %+v", q)
	}
}

// An item that goes with one change is waived for that change only, and that
// has to join again (AC-019).
func TestAHumanLetsAnItemGoWithItsChange(t *testing.T) {
	p := newQueueProject(t, queuePolicy(t, ""))
	p.ready("first", "", "works pass", nil)
	p.run()
	bad := p.ready("bad", "", "works pass", map[string]string{"tests/logic/skip": "tests/logic/old.t"})
	good := p.ready("good", "", "works pass", nil)
	p.run()
	good.archived(true)
	if why := bad.why(); !strings.Contains(why, "the lists lost 1 item(s) that it had in the last batch that passed, whose files did not change since: `tests/logic/old.t`") || !strings.Contains(why, "let a human say so with mulix queue waive --missing SUITE[:ITEM]") {
		t.Fatalf("it left for %q", why)
	}
	if out := qualityCommand(t, "queue", "waive", "--missing", "logic", "--reason", "covered elsewhere"); !strings.Contains(out, "may lack `tests/logic/old.t` with change "+bad.id+", which has to be added again") {
		t.Fatalf("waive says:\n%s", out)
	}
	other := p.ready("other", "", "works pass", nil)
	if out := p.run(); strings.Contains(out, "Gone from the lists") || len(p.queue().Missing) != 1 {
		t.Fatalf("another change used the waiver:\n%s", out)
	}
	other.archived(true)
	bad.run("queue", "add")
	p.run()
	bad.archived(true)
	if q := p.queue(); len(q.Missing) != 0 || len(q.Lost) != 0 {
		t.Fatalf("the waiver outlives its use: %+v", q)
	}
}

// Nor does an item go unseen with the name of its suite: the search finds the
// change that renamed the one and dropped the other (AC-019).
func TestASuiteTakesAnItemAlong(t *testing.T) {
	policy := queuePolicy(t, "")
	p := newQueueProject(t, policy)
	p.ready("first", "", "works pass", nil)
	p.run()
	renamed := strings.Replace(policy, "  - id: logic\n", "  - id: rules\n", 1)
	files := map[string]string{quality.PolicyPath: renamed, "tests/logic/skip": "tests/logic/old.t"}
	bad := p.change("bad", "", files, "checks tests/checks/style.t::style")
	bad.deliver()
	bad.add()
	good := p.change("good", "", map[string]string{"value.txt": "two\n"}, "checks tests/checks/style.t::style")
	good.deliver()
	good.add()
	p.run()
	good.archived(true)
	if why := bad.why(); !strings.HasPrefix(why, "the batch fails from it on: suite `logic`: the lists lost 1 item(s) that it had in the last batch that passed, whose files did not change since: `tests/logic/old.t`") {
		t.Fatalf("it left for %q", why)
	}
	qualityCommand(t, "queue", "waive", "--missing", "logic:tests/logic/old.t", "--reason", "nobody needs it")
	bad.run("queue", "add")
	if out := p.run(); !strings.Contains(out, "Gone from the lists, as a human agreed: logic:tests/logic/old.t") {
		t.Fatalf("the run says:\n%s", out)
	}
	bad.archived(true)
}

// A run that died after the push only closes what it pushed; one that died
// before is as if it had not been (AC-025).
func TestAnInterruptedRun(t *testing.T) {
	p := newQueueProject(t, queuePolicy(t, ""))
	first := p.ready("first", "", "works pass", nil)
	// Whatever the run started waits until it is dead.
	at, dead := filepath.Join(p.trees, "at"), filepath.Join(p.trees, "dead")
	hold := "touch '" + at + "'\nn=0\nwhile [ ! -e '" + dead + "' ] && [ $n -lt 600 ]; do sleep 0.1; n=$((n+1)); done\n"
	killed := func() {
		t.Helper()
		_ = os.Remove(at)
		_ = os.Remove(dead)
		exe, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(exe, "queue", "run")
		cmd.Dir, cmd.Env = p.root, append(os.Environ(), "MULIX_RUN_ARGS=1")
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		for range 1200 {
			if _, err := os.Stat(at); err == nil {
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		_ = cmd.Process.Kill()
		if err := cmd.Wait(); err == nil {
			t.Fatal("the run was not killed")
		}
		if err := os.WriteFile(dead, nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	// The first run dies in the middle of the suites.
	p.during(hold)
	killed()
	if q := p.queue(); q.Running == nil || p.waits() != first.id {
		t.Fatalf("the queue holds %+v", q)
	}
	// The second one dies as soon as the forge has its push.
	qualityCLIFile(t, p.remote, "hooks/post-receive", "#!/bin/sh\n"+hold)
	if err := os.Chmod(filepath.Join(p.remote, "hooks", "post-receive"), 0755); err != nil {
		t.Fatal(err)
	}
	killed()
	first.archived(false)
	merged := p.remoteTip()
	if q := p.queue(); q.Running == nil || !q.Running.Pushing || q.Running.Commit != merged {
		t.Fatalf("the queue holds %+v, the target branch is at %s", q, merged)
	}
	p.starts()
	p.run()
	first.archived(true)
	if starts := p.starts(); len(starts) != 0 || p.remoteTip() != merged {
		t.Fatalf("the third run started %q", starts)
	}
}

// A change merged on the forge past the queue archives only once a batch has
// run and passed its tests; with nothing else to test that runs on the target
// branch itself (AC-012).
func TestAChangeMergedPastTheQueue(t *testing.T) {
	p := newQueueProject(t, queuePolicy(t, ""))
	files, mapped := logicTest("first", "works pass")
	first := p.change("first", "", files, mapped)
	first.deliver()
	files, mapped = logicTest("second", "works pass")
	files["tests/logic/second.t"] = "other pass\n"
	second := p.change("second", "", map[string]string{"tests/logic/second.t": "works pass\n"}, mapped)
	second.deliver()
	merged := first.mergeOnTheForge()
	first.refuses("archive needs a batch of the merge queue that holds merge result "+merged, "state", "transition", "archived")
	first.refuses("the project has a merge queue, which runs every test: run mulix queue run", "regression", "run")
	p.shows(first, "needs mulix queue run, which tests and archives what merged past the queue: it merged as "+merged)
	first.refuses("nothing: its candidate", "queue", "add", "--approved", "合并")

	// Someone takes the second change's test away after it merged.
	second.mergeOnTheForge()
	forge := filepath.Join(t.TempDir(), "forge")
	p.git(p.root, "clone", "-q", p.remote, forge)
	qualityCLIFile(t, forge, "tests/logic/second.t", "other pass\n")
	p.git(forge, "commit", "-qam", "lose a test")
	p.git(forge, "push", "-q", "origin", "main")
	tip := p.remoteTip()

	out := p.run()
	if !strings.Contains(out, "Testing origin/main at "+tip+", for changes that merged past the queue:") || p.remoteTip() != tip {
		t.Fatalf("the run says:\n%s", out)
	}
	first.archived(true)
	if s := first.state(); s.Integration.Evidence.ResultOID != merged || s.Regression.Commit != tip {
		t.Fatalf("evidence = %+v, %+v", s.Integration.Evidence, s.Regression)
	}
	second.archived(false)
	if !strings.Contains(out, "- "+second.id+": it merged past the queue, and in the batch on "+tip+" `logic` `tests/logic/second.t::works` (AC-001) did not run; fix that in a new change") {
		t.Fatalf("the run does not say what the second change lacks:\n%s", out)
	}
	p.starts()
	if p.run(); len(p.starts()) != 0 {
		t.Fatal("the same commit was tested again for nothing")
	}

	// A later batch that has the test again proves it.
	third := p.ready("third", "", "works pass", map[string]string{"tests/logic/second.t": "works pass\n"})
	p.run()
	third.archived(true)
	second.archived(true)
}

// A squash leaves no trace of the candidate: only the forge can tell that the
// change merged, and as what.
func TestASquashedChange(t *testing.T) {
	p := newQueueProject(t, queuePolicy(t, ""))
	files, mapped := logicTest("first", "works pass")
	first := p.change("first", "", files, mapped)
	first.deliver()
	forge := filepath.Join(t.TempDir(), "forge")
	p.git(p.root, "clone", "-q", p.remote, forge)
	p.git(forge, "merge", "-q", "--squash", "origin/"+first.branch)
	p.git(forge, "commit", "-qm", "Deliver first (#10)")
	p.git(forge, "push", "-q", "origin", "main")
	tip := p.remoteTip()
	first.request(fmt.Sprintf(`"head":%q,"state":"squashed","result":%q`, p.git(first.root, "rev-parse", "HEAD"), tip))
	p.run()
	first.archived(true)
	if e := first.state().Integration.Evidence; e.ResultOID != tip || e.ForgeOID != "" {
		t.Fatalf("evidence = %+v", e)
	}
}

// The queue stops, and sends nobody away, when its worktree cannot be readied
// or a suite's environment is missing (AC-017).
func TestTheQueueStopsWithoutBlame(t *testing.T) {
	p := newQueueProject(t, queuePolicy(t, "prepare: {command: "+treeCommand(t, "queue", "prepare")+"}\npreflight: {command: "+treeCommand(t, "queue", "ready")+"}\n"))
	first := p.ready("first", "", "works pass", nil)
	for _, tc := range []struct{ broken, want string }{
		{"fail-queue-prepare", "the batch could not start, and no change left: the prepare command failed"},
		{"fail-queue-ready", "the batch stopped, and no change left: preflight failed"},
	} {
		qualityCLIFile(t, p.trees, tc.broken, "")
		p.starts()
		p.stops(tc.want)
		if starts := strings.Join(p.starts(), "\n"); strings.Contains(starts, " run ") || p.waits() != first.id {
			t.Fatalf("%s: ran %q, the queue holds %q", tc.broken, starts, p.waits())
		}
		if err := os.Remove(filepath.Join(p.trees, tc.broken)); err != nil {
			t.Fatal(err)
		}
	}
	p.stops(`has no place "server"; it names none`, "--place", "server")
}

// The queue can run at a place that the project names, and the archive says so
// (AC-007, AC-009).
func TestTheQueueRunsAtAPlace(t *testing.T) {
	enter := t.TempDir()
	qualityCLIFile(t, enter, "enter.sh", "#!/bin/sh\necho \"$MULIX_COMMIT\" >> '"+enter+"/entered'\nexec \"$@\"\n")
	p := newQueueProject(t, queuePolicy(t, "prepare: {command: "+treeCommand(t, "queue", "prepare")+"}\npreflight: {command: "+treeCommand(t, "queue", "ready")+"}\nplaces:\n  server: {command: "+fmt.Sprintf("[sh, %q]", filepath.Join(enter, "enter.sh"))+", shards: 2}\n"))
	first := p.ready("first", "", "works pass", nil)
	out := p.run("--place", "server")
	first.archived(true)
	tip := p.remoteTip()
	entered := strings.Fields(trackerRead(t, filepath.Join(enter, "entered")))
	// prepare, preflight, checks, the list and two shards, whatever the load here
	if len(entered) != 6 || slices.ContainsFunc(entered, func(c string) bool { return c != tip }) {
		t.Fatalf("entered with %q", entered)
	}
	if s := first.state(); s.Regression.Place != "server" || !strings.Contains(out, "Testing batch "+tip+" at place server") {
		t.Fatalf("regression = %+v:\n%s", s.Regression, out)
	}
}

// A change that was under way when the project got its queue goes by the new
// policy once it merges, whatever its own checkout still says (AC-041).
func TestTheQueueComesWhileAChangeIsUnderWay(t *testing.T) {
	with := queuePolicy(t, "") + "  - {id: stack, command: " + treeCommand(t, "stack", "run") + ", cwd: ., format: json, preflight: {command: " + treeCommand(t, "stack", "ready") + "}}\n"
	p := newQueueProject(t, strings.Replace(with, "queue: true\n", "", 1))
	files, mapped := logicTest("first", "works pass")
	files["tests/stack/up.t"] = "up pass\n"
	first := p.change("first", "", files, mapped)
	// The first change still owes a suite: the batch pays that too.
	qualityCLIFile(t, p.trees, "fail-stack-ready", "")
	first.run("owed", "accept", "--suite", "stack", "--reason", "no Docker here")
	first.deliver()
	if err := os.Remove(filepath.Join(p.trees, "fail-stack-ready")); err != nil {
		t.Fatal(err)
	}
	files, mapped = logicTest("second", "works pass")
	files["tests/stack/up.t"] = "up pass\n"
	second := p.change("second", "", files, mapped)
	second.deliver()
	qualityCLIFile(t, p.root, quality.PolicyPath, with)
	p.git(p.root, "commit", "-qam", "open the merge queue")
	p.git(p.root, "push", "-q", "origin", "main")

	first.mergeOnTheForge()
	first.refuses("archive needs a batch of the merge queue", "state", "transition", "archived")
	p.shows(first, "needs mulix queue run, which tests and archives what merged past the queue")
	second.add()
	p.run()
	first.archived(true)
	second.archived(true)
	if s := first.state(); len(s.OwedPayments) != 1 || s.OwedPayments[0].Commit != p.remoteTip() || s.Integration.Evidence.ForgeOID != "" {
		t.Fatalf("payments = %+v, evidence = %+v", s.OwedPayments, s.Integration.Evidence)
	}
}
