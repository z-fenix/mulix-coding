package cliutil

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/z-fenix/mulix-coding/internal/gitread"
	"github.com/z-fenix/mulix-coding/internal/quality"
	"github.com/z-fenix/mulix-coding/internal/queue"
	"github.com/z-fenix/mulix-coding/internal/state"
)

// Once the batch is on its way to the target branch, nothing can take a change
// out of it any more: not the queue's command, and not a step back in the
// change's own flow (AC-015, AC-020).
func TestAChangeThatIsBeingMergedStays(t *testing.T) {
	p := newQueueProject(t, queuePolicy(t, ""))
	c := p.ready("first", "", "works pass", nil)
	amend := amendCommand(c, "tasks")
	said := filepath.Join(t.TempDir(), "said")
	mulix := p.mulixScript()
	hook := filepath.Join(p.root, ".git", "hooks", "pre-push")
	qualityCLIFile(t, p.root, ".git/hooks/pre-push", "#!/bin/sh\nunset GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE\ncd '"+c.root+"'\n("+
		mulix+" state transition archive-feedback --reason 'a mistake'\n"+mulix+" queue remove\n"+
		mulix+" state transition verify-fail --force --reason again\n"+mulix+" "+amend+"\n"+
		"git commit -q --allow-empty -m again\n"+mulix+" integration prepare\n) > '"+said+"' 2>&1\nexit 0\n")
	if err := os.Chmod(hook, 0755); err != nil {
		t.Fatal(err)
	}
	p.run()
	c.archived(true)
	data, _ := os.ReadFile(said)
	if n := strings.Count(string(data), "change "+c.id+" is being merged right now: every test passed and the batch is on its way to the target branch"); n != 5 {
		t.Fatalf("%d of 5 were refused:\n%s", n, data)
	}
}

// A change that contains commits of another leaves with it, also when that
// one's own checkout is gone (AC-024).
func TestALowerChangeWithoutItsCheckout(t *testing.T) {
	p := newQueueProject(t, queuePolicy(t, ""))
	files, mapped := logicTest("lower", "works pass")
	lower := p.change("lower", "", files, mapped)
	files, mapped = logicTest("upper", "works pass")
	upper := p.change("upper", lower.branch, files, mapped)
	lower.deliver() // it goes on after the upper one began
	upper.deliver()
	lower.add()
	upper.add()
	other := p.ready("other", "", "works pass", nil)
	p.git(p.root, "worktree", "remove", "--force", lower.root)
	p.run()
	other.archived(true)
	if !strings.Contains(lower.why(), "its state cannot be read any more") || !strings.Contains(upper.why(), "it contains commits of "+lower.id+", which left the queue") {
		t.Fatalf("lower: %q, upper: %q", lower.why(), upper.why())
	}
	if files := p.git(p.remote, "ls-tree", "-r", "--name-only", "main", "tests/logic"); strings.Contains(files, "lower") {
		t.Fatalf("the lower change was merged:\n%s", files)
	}
}

// Two changes that belong together and both cannot merge leave once each, and
// the rest goes on (AC-020).
func TestRelatedChangesLeaveTogether(t *testing.T) {
	p := newQueueProject(t, queuePolicy(t, ""))
	files, mapped := logicTest("lower", "works pass")
	lower := p.change("lower", "", files, mapped)
	files, mapped = logicTest("upper", "works pass")
	upper := p.change("upper", lower.branch, files, mapped)
	for _, c := range []*queuedChange{lower, upper} {
		c.deliver()
		c.add()
	}
	other := p.ready("other", "", "works pass", nil)
	for _, c := range []*queuedChange{lower, upper} {
		c.request(`"head":"` + p.git(c.root, "rev-parse", "HEAD") + `","state":"closed"`)
	}
	p.run()
	other.archived(true)
	if !strings.Contains(lower.why(), "is closed") || upper.why() == "" || p.waits() != "" {
		t.Fatalf("lower: %q, upper: %q", lower.why(), upper.why())
	}
}

// A change that was prepared and added again while its batch ran keeps its new
// place: only what it was before is not merged (AC-020).
func TestAChangeIsAddedAgainMeanwhile(t *testing.T) {
	p := newQueueProject(t, queuePolicy(t, ""))
	c := p.ready("first", "", "works pass", nil)
	old := c.state().Integration.Candidate.OID
	mulix := p.mulixScript()
	p.during("cd '" + c.root + "'\ngit commit -q --allow-empty -m again\n" + mulix + " integration prepare\ngit push -q origin " + c.branch + "\n" +
		`printf '{"head":"%s","state":"open"}' "$(git rev-parse HEAD)" > '` + filepath.Join(p.fake, "pull-"+c.number+".json") + "'\n" +
		mulix + " integration link " + c.number + "\nif " + mulix + " queue add; then exit 1; fi\n" + mulix + " queue add --approved '还是合并'")
	out := p.run()
	c.archived(true)
	if now := c.state().Integration; now.Candidate.OID == old || now.Approval.Words != "还是合并" || c.why() != "" || !strings.Contains(out, "no longer waits as it was tested") {
		t.Fatalf("integration = %+v; the run says:\n%s", now, out)
	}
}

// A human who merges one change with the forge's button while a batch runs
// sends nobody away: the batch is made anew (AC-021).
func TestAButtonIsPressedMeanwhile(t *testing.T) {
	p := newQueueProject(t, queuePolicy(t, ""))
	files, mapped := logicTest("lower", "works pass")
	lower := p.change("lower", "", files, mapped)
	files, mapped = logicTest("upper", "works pass")
	upper := p.change("upper", lower.branch, files, mapped)
	for _, c := range []*queuedChange{lower, upper} {
		c.deliver()
		c.add()
	}
	forge := filepath.Join(t.TempDir(), "forge")
	p.during("git clone -q '" + p.remote + "' '" + forge + "'\ncd '" + forge + "'\ngit merge -q --no-ff -m 'Merge by button' origin/" + lower.branch + "\ngit push -q origin main")
	out := p.run()
	lower.archived(true)
	upper.archived(true)
	if strings.Contains(out, "left the merge queue") || !strings.Contains(out, "origin/main moved to ") {
		t.Fatalf("the run says:\n%s", out)
	}
}

// After a run that died while it pushed, the queue does not pretend that it
// goes on: a change can be taken out, unless it did merge (AC-015, AC-025).
func TestARunThatDiedWhilePushing(t *testing.T) {
	p := newQueueProject(t, queuePolicy(t, ""))
	first := p.ready("first", "", "works pass", nil)
	second := p.ready("second", "", "works pass", nil)
	die := func() {
		if err := p.store().Update(t.Context(), func(q *queue.Queue) error {
			q.Running = &queue.Batch{Base: p.remoteTip(), Commit: p.remoteTip(), Changes: []string{first.id, second.id}, PID: 1 << 30, Pushing: true}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	die()
	p.shows(first, "needs mulix queue run: it waits in the merge queue, position 1 of 2")
	first.run("queue", "remove", "--reason", "not yet")
	if first.why() != "it was taken out: not yet" || p.waits() != second.id {
		t.Fatalf("the queue holds %+v", p.queue())
	}
	second.mergeOnTheForge()
	second.refuses("change "+second.id+" has merged; mulix queue run archives it", "queue", "remove")
	p.run()
	second.archived(true)
	first.archived(false)
}

// Suites may be renamed or divided when the queue comes: a test that a change
// names counts where it runs now (AC-041).
func TestASuiteIsRenamedMeanwhile(t *testing.T) {
	policy := queuePolicy(t, "")
	p := newQueueProject(t, policy)
	files, mapped := logicTest("past", "works pass")
	past := p.change("past", "", files, mapped)
	past.deliver()
	good := p.ready("good", "", "works pass", nil)
	bad := p.ready("bad", "", "works is value.txt one", nil)
	p.push(map[string]string{quality.PolicyPath: strings.Replace(policy, "id: logic", "id: rules", 1), "value.txt": "two\n"})
	past.mergeOnTheForge()
	p.run()
	past.archived(true)
	good.archived(true)
	if why := bad.why(); !strings.Contains(why, "`rules` `tests/logic/bad.t::works`") {
		t.Fatalf("the bad change left for %q", why)
	}
}

// amendCommand is the confirmed amendment of the change, as a shell takes it.
func amendCommand(c *queuedChange, to string) string {
	c.p.t.Helper()
	out := c.run("amend", to, "--reason", "split", "--dry-run")
	_, token, ok := strings.Cut(out, "\ntoken: ")
	if !ok {
		c.p.t.Fatalf("the preview has no token:\n%s", out)
	}
	return "amend " + to + " --reason split --expect " + strings.TrimSpace(token)
}

// Whatever takes a change back out of archive takes it out of the queue: no
// batch merges what its human wants changed (AC-015).
func TestAChangeThatGoesBackLeaves(t *testing.T) {
	p := newQueueProject(t, queuePolicy(t, ""))
	amended := p.ready("amended", "", "works pass", nil)
	failed := p.ready("failed", "", "works pass", nil)
	amended.run(strings.Fields(amendCommand(amended, "tasks"))...)
	if amended.why() != "it is being amended: split" || p.waits() != failed.id {
		t.Fatalf("it left for %q, the queue holds %q", amended.why(), p.waits())
	}
	failed.run("state", "transition", "verify-fail", "--force", "--reason", "it fails here")
	if failed.why() != "it went back to be changed: it fails here" || p.waits() != "" {
		t.Fatalf("it left for %q, the queue holds %q", failed.why(), p.waits())
	}
}

// When nobody can see whether a push arrived, the change stays in the queue as
// one that is on its way, and the next run finds out (AC-022, AC-025).
func TestAPushThatNobodySawArrive(t *testing.T) {
	p := newQueueProject(t, queuePolicy(t, ""))
	c := p.ready("first", "", "works pass", nil)
	// The push arrives, and nobody can fetch right after it.
	hook := filepath.Join(p.remote, "hooks", "post-receive")
	qualityCLIFile(t, p.remote, "hooks/post-receive", "#!/bin/sh\nunset GIT_DIR\ngit -C '"+p.root+"' config remote.origin.url nowhere\n")
	if err := os.Chmod(hook, 0755); err != nil {
		t.Fatal(err)
	}
	url := p.git(p.root, "config", "remote.origin.url")
	p.stops("the target branch could not be fetched")
	if q := p.queue(); q.Running == nil || !q.Running.Pushing || p.waits() != c.id {
		t.Fatalf("the queue holds %+v", q)
	}
	c.refuses("whether it arrived cannot be seen", "queue", "remove")
	p.git(p.root, "config", "remote.origin.url", url)
	if err := os.Remove(hook); err != nil {
		t.Fatal(err)
	}
	c.refuses("change "+c.id+" has merged; mulix queue run archives it", "queue", "remove")
	p.run()
	c.archived(true)
}

// A run goes on when the change in whose checkout it was started is archived
// and cleaned up, while the next batch is tested (AC-017, AC-018).
func TestARunOutlivesTheCheckoutItStartedIn(t *testing.T) {
	p := newQueueProject(t, queuePolicy(t, ""))
	first := p.ready("first", "", "works pass", nil)
	files, mapped := logicTest("second", "works pass")
	second := p.change("second", "", files, mapped)
	second.deliver()
	mulix := p.mulixScript()
	// The second change joins during the first batch; as soon as that is on the
	// forge, the next suite to run is one of the second batch.
	p.during("cd '" + second.root + "' && " + mulix + " queue add --approved yes")
	cleanUp := filepath.Join(t.TempDir(), "clean up")
	if err := os.WriteFile(cleanUp, []byte("set -e\ncd '"+p.root+"' && "+mulix+" cleanup --change "+first.id+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	hook := filepath.Join(p.remote, "hooks", "post-receive")
	qualityCLIFile(t, p.remote, "hooks/post-receive", "#!/bin/sh\nif [ -e '"+cleanUp+"' ]; then mv '"+cleanUp+"' '"+filepath.Join(p.trees, "during")+"'; fi\n")
	if err := os.Chmod(hook, 0755); err != nil {
		t.Fatal(err)
	}
	out := first.run("queue", "run")
	if _, err := os.Stat(first.root); !os.IsNotExist(err) {
		t.Fatalf("the first change's worktree is still there: %v\n%s", err, out)
	}
	second.archived(true)
	if n := strings.Count(out, "Pushed "); n != 2 || !strings.Contains(out, "The merge queue is empty.") {
		t.Fatalf("%d batches were pushed:\n%s", n, out)
	}
	if list := p.git(p.root, "worktree", "list"); strings.Contains(list, "prunable") || strings.Contains(list, "checkout") {
		t.Fatalf("the queue left its own worktree:\n%s", list)
	}
}

// A read of Git that takes too long on a busy machine stops the run, and is no
// reason to send a change back (AC-025, AC-029).
func TestABusyMachineReturnsNobody(t *testing.T) {
	p := newQueueProject(t, queuePolicy(t, ""))
	first := p.ready("first", "", "works pass", nil)
	p.starts()
	r := queueRun{cmd: NewRootCmd(), store: p.store(), log: io.Discard, tried: map[string]bool{}}
	if err := r.settleIn(t.Context(), p.root); err != nil {
		t.Fatal(err)
	}
	target, err := r.target(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	// Whichever read it is that comes too late: the change stays.
	ctx, done := gitread.Patient(t.Context(), time.Nanosecond)
	defer done()
	if _, why, _ := r.holds(ctx, target, p.queue().Entries[0]); why == "" {
		t.Fatal("no read was late")
	}
	if waiting, err := r.waiting(ctx, target); err == nil || !errors.Is(context.Cause(ctx), gitread.ErrTooSlow) || p.waits() != first.id {
		t.Fatalf("%d wait on, %v; the queue holds %q", len(waiting), err, p.waits())
	}
	merged := func(change func(q *queue.Queue)) {
		t.Helper()
		if err := p.store().Update(t.Context(), func(q *queue.Queue) error { change(q); return nil }); err != nil {
			t.Fatal(err)
		}
	}
	merged(func(q *queue.Queue) { q.Merged("2026-01-01-another", p.root) })
	if err := r.closeArchived(ctx); err == nil || len(p.queue().Closing) != 1 {
		t.Fatalf("a change whose Issues are to be closed was forgotten: %v", err)
	}
	broken := state.PathFor(p.root, "2026-01-01-another")
	if err := errors.Join(os.MkdirAll(filepath.Dir(broken), 0755), os.WriteFile(broken, []byte("schema: another\n"), 0600)); err != nil {
		t.Fatal(err)
	}
	if err := r.closeArchived(t.Context()); err != nil || len(p.queue().Closing) != 1 || !strings.Contains(p.queue().Closing[0].Why, "its state cannot be read") {
		t.Fatalf("a change whose state cannot be read was forgotten: %v, %+v", err, p.queue().Closing)
	}
	if err := os.RemoveAll(filepath.Dir(broken)); err != nil {
		t.Fatal(err)
	}
	r.root = t.TempDir() // Git lists no checkouts there
	if err := r.closeArchived(t.Context()); err == nil || len(p.queue().Closing) != 1 {
		t.Fatalf("a change in a checkout that Git did not list was forgotten: %v", err)
	}
	merged(func(q *queue.Queue) { q.Closed("2026-01-01-another") })

	shorten(t, &queueReads, time.Nanosecond)
	p.stops("no answer within 1ns: the machine is too busy")
	if starts := p.starts(); len(starts) != 0 || p.waits() != first.id || first.why() != "" {
		t.Fatalf("it started %q, the queue holds %q", starts, p.waits())
	}
	shorten(t, &queueReads, 10*time.Minute)
	p.run()
	first.archived(true)
}

// Every read of a run may take its time, also those that check the evidence of a
// change and archive it (AC-025, AC-029).
func TestEveryReadOfTheQueueIsPatient(t *testing.T) {
	p := newQueueProject(t, queuePolicy(t, ""))
	first := p.ready("first", "", "works pass", nil)
	// This one took the target branch in since its final run, so Git has to tell
	// that its evidence still holds.
	files, mapped := logicTest("second", "works pass")
	second := p.change("second", "", files, mapped)
	p.push(map[string]string{"other.txt": "other\n"})
	p.git(p.root, "fetch", "-q", "origin")
	second.run("verify")
	second.run("state", "transition", "verify-pass")
	second.commit("the change's record")
	p.git(second.root, "merge", "-q", "--no-edit", "origin/main")
	second.run("integration", "prepare")
	p.git(second.root, "push", "-q", "origin", second.branch)
	second.number = "20"
	second.request("")
	second.run("integration", "link", "20")
	second.add()
	shorten(t, &gitread.Quick, time.Nanosecond)
	p.run()
	shorten(t, &gitread.Quick, 15*time.Second)
	first.archived(true)
	second.archived(true)
}

// A forge that does not answer right after a full run is asked again, before
// the push and after it (AC-025).
func TestAForgeThatIsSilentForAMoment(t *testing.T) {
	p := newQueueProject(t, queuePolicy(t, ""))
	first := p.ready("first", "", "works pass", nil)
	p.during("touch '" + filepath.Join(p.fake, "silent") + "'")
	if out := p.run(); strings.Count(out, "Testing batch ") != 1 {
		t.Fatalf("the batch was tested again:\n%s", out)
	}
	first.archived(true)
	if _, err := os.Stat(filepath.Join(p.fake, "silent")); !os.IsNotExist(err) {
		t.Fatalf("the forge was not asked: %v", err)
	}
}
