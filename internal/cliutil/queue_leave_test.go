package cliutil

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/quality"
	"github.com/z-fenix/mulix-coding/internal/queue"
)

// Once the batch is on its way to the target branch, nothing can take a change
// out of it any more: not the queue's command, and not a step back in the
// change's own flow (AC-015, AC-020).
func TestAChangeThatIsBeingMergedStays(t *testing.T) {
	p := newQueueProject(t, queuePolicy(t, ""))
	c := p.ready("first", "", "works pass", nil)
	said := filepath.Join(t.TempDir(), "said")
	mulix := p.mulixScript()
	hook := filepath.Join(p.root, ".git", "hooks", "pre-push")
	qualityCLIFile(t, p.root, ".git/hooks/pre-push", "#!/bin/sh\nunset GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE\ncd '"+c.root+"'\n("+
		mulix+" state transition archive-feedback --reason 'a mistake'\n"+mulix+" queue remove\n"+
		"git commit -q --allow-empty -m again\n"+mulix+" integration prepare\n) > '"+said+"' 2>&1\nexit 0\n")
	if err := os.Chmod(hook, 0755); err != nil {
		t.Fatal(err)
	}
	p.run()
	c.archived(true)
	data, _ := os.ReadFile(said)
	if n := strings.Count(string(data), "change "+c.id+" is being merged right now: every test passed and the batch is on its way to the target branch"); n != 3 {
		t.Fatalf("%d of 3 were refused:\n%s", n, data)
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
