package cliutil

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/gitread"
	"github.com/z-fenix/mulix-coding/internal/gitwrite"
	"github.com/z-fenix/mulix-coding/internal/quality"
	"github.com/z-fenix/mulix-coding/internal/queue"
	"github.com/z-fenix/mulix-coding/internal/state"
)

// queueRun is one mulix queue run: it holds the queue's lock.
type queueRun struct {
	cmd   *cobra.Command
	place string
	store *queue.Store
	log   io.Writer
	// root is the project in the main checkout: the one the run was started in
	// may be that of a change, which is removed once the change is archived.
	// What the run needs of that one it has read before: the target branch, by
	// the name base, and the project's tracker.
	root, base string
	branch     queueBranch
	tracker    flow.State
	untracked  error
	// tried are the changes whose end this run has tried to write.
	tried map[string]bool
	// project is the project's directory in the queue's own worktree, whose
	// top is store.Checkout(), once there is one.
	project string
	bench   *quality.Bench
	// halves are the parts of a batch that failed for a reason nobody found:
	// each goes on its own before anything else does.
	halves [][]string
	// unknown is set when a push may have arrived and nobody could see.
	unknown bool
}

func (r *queueRun) out() io.Writer { return r.cmd.OutOrStdout() }

// settleIn reads what the run needs of the checkout it was started in, and goes
// on from the main one.
func (r *queueRun) settleIn(ctx context.Context, started string) error {
	policy, err := quality.LoadPolicy(started)
	if err != nil {
		return err
	}
	if r.branch, err = findQueueBranch(ctx, started, policy); err != nil {
		return err
	}
	r.root, r.base = started, policy.Base
	r.tracker, r.untracked = projectTracker(started)
	_, prefix, err := gitread.Worktree(ctx, started)
	if err != nil {
		return err
	}
	// A bare repository has no main checkout, and an old one may lack the project.
	main := filepath.Join(mainCheckout(ctx, started), prefix)
	if _, at, err := gitread.Worktree(ctx, main); err == nil && at == prefix {
		r.root = main
	}
	return nil
}

// update changes the queue, unless the run has ended meanwhile: what it found
// out by then may be only that somebody stopped it, or that Git did not answer.
func (r *queueRun) update(ctx context.Context, change func(*queue.Queue) error) error {
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	return r.store.Update(ctx, change)
}

// forgeWait is how long a run that has passed waits before it asks a forge that
// did not answer again. Tests shorten it.
var forgeWait = 5 * time.Second

// patiently does what needs the forge up to three times while that does not
// answer: a full run would be lost with it.
func (r *queueRun) patiently(ctx context.Context, ask func() error) error {
	var silent noAnswer
	err := ask()
	for wait := forgeWait; errors.As(err, &silent) && wait <= 5*forgeWait; wait *= 5 {
		fmt.Fprintf(r.log, "queue: %s; asking again in %s\n", oneLine(err.Error()), wait)
		select {
		case <-ctx.Done():
			return context.Cause(ctx)
		case <-time.After(wait):
		}
		err = ask()
	}
	return err
}

// target is the target branch as it is on the forge now.
func (r *queueRun) target(ctx context.Context) (queueTarget, error) {
	t := queueTarget{queueBranch: r.branch}
	return t, t.fetch(ctx, r.root, r.base)
}

// all runs batch after batch until nothing waits.
func (r *queueRun) all(ctx context.Context) (err error) {
	defer func() { err = errors.Join(err, r.leaveCheckout(ctx)) }()
	defer func() {
		if slow := context.Cause(ctx); errors.Is(slow, gitread.ErrTooSlow) {
			err = slow
		} else if err == nil || slow != nil {
			return
		}
		var fails targetFails
		stop := queue.Stop{Why: oneLine(err.Error()), TargetFails: errors.As(err, &fails), At: time.Now().UTC()}
		_ = r.store.Update(context.WithoutCancel(ctx), func(q *queue.Queue) error { q.Stopped = &stop; return nil })
	}()
	r.clearLogs()
	for {
		t, err := r.target(ctx)
		if err != nil {
			return err
		}
		// What an interrupted run was at says nothing any more: whether it had
		// pushed shows in the target branch.
		if err := r.update(ctx, func(q *queue.Queue) error { q.Running, q.Stopped = nil, nil; return nil }); err != nil {
			return err
		}
		before, err := r.finish(ctx, t)
		if err != nil {
			return err
		}
		waiting, err := r.waiting(ctx, t)
		if err != nil {
			return err
		}
		if len(waiting) == 0 && !unproved(before) {
			return r.sum()
		}
		if err := r.batch(ctx, t, r.half(waiting), before); err != nil {
			return err
		}
	}
}

// half are the changes to take now: all, unless a batch had to be divided.
func (r *queueRun) half(waiting []waitingChange) []waitingChange {
	for len(r.halves) > 0 {
		part := slices.DeleteFunc(slices.Clone(waiting), func(w waitingChange) bool { return !slices.Contains(r.halves[0], w.Change) })
		if len(part) > 0 {
			return part
		}
		r.halves = r.halves[1:]
	}
	return waiting
}

// sum says what is left when nothing waits any more.
func (r *queueRun) sum() error {
	q, err := r.store.Load()
	if err != nil {
		return err
	}
	if len(q.Closing) == 0 {
		say(r.out(), "The merge queue is empty.")
		return nil
	}
	say(r.out(), "The merge queue is empty, but not every change that merged could be closed:")
	for _, c := range q.Closing {
		say(r.out(), "- %s: %s", c.Change, c.Why)
	}
	say(r.out(), "Run mulix queue run again once that is settled; it only does what is missing.")
	return nil
}

// pastChange is a change that is in the target branch, not archived, and that
// no batch has proved yet.
type pastChange struct {
	checkoutChange
	// result is the commit that brought it in.
	result string
	// judged marks one whose tests did not all pass on the target branch as it
	// is now: it goes along with others, but is no reason to test that again.
	judged bool
}

// unproved reports whether one of the changes is a reason to run a batch.
func unproved(before []pastChange) bool {
	return slices.ContainsFunc(before, func(c pastChange) bool { return !c.judged })
}

// finish closes every change that merged and whose tests a batch has shown, and
// returns those that merged past the queue: a batch has to run for them first.
func (r *queueRun) finish(ctx context.Context, t queueTarget) ([]pastChange, error) {
	var before []pastChange
	for _, c := range openChanges(ctx, r.root) {
		in := c.state.Integration
		if c.state.Phase != flow.PhaseArchive || in == nil || in.Candidate == nil || in.Target.Forge == nil || in.Target.BaseRef != "refs/heads/"+t.branch {
			continue
		}
		result, why := mergedAs(ctx, c, t)
		if why != "" {
			fmt.Fprintf(r.log, "queue: change %s: %s\n", c.state.Change, why)
		}
		if result == "" {
			continue
		}
		at, err := quality.PolicyAt(ctx, r.root, result)
		if err != nil {
			return nil, err
		}
		if !at.Queue {
			continue // it merged before the project had a queue
		}
		if err := r.update(ctx, func(q *queue.Queue) error { q.Merged(c.state.Change, c.root); return nil }); err != nil {
			return nil, err
		}
		if r.tried[c.state.Change] {
			continue
		}
		batch, notes, err := batchOf(ctx, c.root, c.state, result)
		if err != nil {
			return nil, err
		}
		if batch != nil {
			if err := r.close(ctx, c); err != nil {
				return nil, err
			}
			continue
		}
		if _, err := readArchiveEvidence(ctx, c.root, c.state); err != nil {
			if err := r.stuck(ctx, c.state.Change, "it merged past the queue, and cannot be archived: "+err.Error()); err != nil {
				return nil, err
			}
			continue
		}
		why, judged := "no batch has run its tests yet", false
		if seen := notes[t.tip]; seen != "" {
			why, judged = seen+"; fix that in a new change", true
		}
		if err := r.stuck(ctx, c.state.Change, "it merged past the queue, and "+why); err != nil {
			return nil, err
		}
		before = append(before, pastChange{checkoutChange: c, result: result, judged: judged})
	}
	return before, r.closeArchived(ctx)
}

// mergedAs is the commit that brought the change into the target branch, or
// "" when it did not merge, with whatever is worth a note.
func mergedAs(ctx context.Context, c checkoutChange, t queueTarget) (result, note string) {
	in := c.state.Integration
	if merged, err := gitread.IsAncestor(ctx, c.root, in.Candidate.OID, t.tip); err == nil && merged {
		result, err = gitread.EnteredAt(ctx, c.root, in.Candidate.OID, t.tip)
		if err != nil {
			return "", err.Error()
		}
		return result, ""
	}
	if in.Request == nil {
		return "", ""
	}
	// A squash or a rebase leaves no trace of the candidate.
	request, err := in.ReadRequest(ctx, in.Request.Number)
	if err != nil {
		return "", "its PR could not be read: " + err.Error()
	}
	if request.State != "merged" {
		return "", ""
	}
	if on, err := gitread.IsAncestor(ctx, c.root, request.ResultOID, t.tip); err != nil || !on {
		return "", fmt.Sprintf("its PR merged as %s, which is not on %s here", request.ResultOID, t.policy.Base)
	}
	return request.ResultOID, ""
}

// closeWait is how long the end of a change waits, in all, for the forge to
// notice that its PR has merged. Tests shorten it.
var closeWait = 30 * time.Second

// close archives a change that merged and closes its Issues. What stands in the
// way is noted, and keeps no other change.
func (r *queueRun) close(ctx context.Context, c checkoutChange) error {
	id := c.state.Change
	r.tried[id] = true
	err := archiveMerged(ctx, c.root, id)
	for wait := closeWait / 10; errors.Is(err, errNotMergedYet) && wait > 0 && ctx.Err() == nil; {
		fmt.Fprintf(r.log, "queue: the forge does not show the PR of %s as merged yet\n", id)
		for range 9 {
			select {
			case <-ctx.Done():
			case <-time.After(wait):
			}
			if err = archiveMerged(ctx, c.root, id); !errors.Is(err, errNotMergedYet) {
				break
			}
		}
		break
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return r.stuck(ctx, id, "it merged, but could not be archived: "+err.Error())
	}
	note := ""
	if s, err := state.Load(c.root, id); err == nil && s.Integration.Evidence.ForgeOID != "" {
		note = fmt.Sprintf(" It merged as %s; the forge names %s.", s.Integration.Evidence.ResultOID, s.Integration.Evidence.ForgeOID)
	}
	say(r.out(), "Change %s is archived%s.%s", id, at(), note)
	return r.closeIssues(ctx, c.root, id)
}

func (r *queueRun) closeIssues(ctx context.Context, root, id string) error {
	if err := writeTimeline(ctx, r.log, root, id); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return r.stuck(ctx, id, "it is archived, but its Issues could not all be closed: "+err.Error())
	}
	return r.update(ctx, func(q *queue.Queue) error { q.Closed(id); return nil })
}

func (r *queueRun) stuck(ctx context.Context, id, why string) error {
	fmt.Fprintf(r.log, "queue: change %s: %s\n", id, why)
	return r.update(ctx, func(q *queue.Queue) error { q.Stuck(id, oneLine(why)); return nil })
}

// closeArchived closes the Issues of the changes that were archived, here or by
// hand, before that was done.
func (r *queueRun) closeArchived(ctx context.Context) error {
	q, err := r.store.Load()
	if err != nil {
		return err
	}
	for _, c := range q.Closing {
		found, unread, err := readEverywhere(ctx, r.root, func(id string, _ []byte) bool { return id == c.Change })
		if err != nil {
			return err // it may be in a checkout that was not looked at
		}
		switch {
		case len(found) == 0 && len(unread) > 0:
			err = r.stuck(ctx, c.Change, unread[0].why)
		case len(found) == 0:
			err = r.update(ctx, func(q *queue.Queue) error { q.Closed(c.Change); return nil })
		case found[0].state.Archived && !r.tried[c.Change]:
			r.tried[c.Change] = true
			err = r.closeIssues(ctx, found[0].root, c.Change)
		case !found[0].state.Archived && found[0].state.Phase != flow.PhaseArchive:
			err = r.stuck(ctx, c.Change, fmt.Sprintf("it merged, but it is in %s by now; bring it back to archive", found[0].state.Phase))
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// waitingChange is an entry that may merge as far as its own state tells.
type waitingChange struct {
	queue.Entry
	state  flow.State
	within []string
}

// waiting checks every entry, lets those go that no longer hold, and orders the
// rest: a change comes after those whose commits it contains.
func (r *queueRun) waiting(ctx context.Context, t queueTarget) ([]waitingChange, error) {
	q, err := r.store.Load()
	if err != nil {
		return nil, err
	}
	open := openChanges(ctx, r.root)
	var out []waitingChange
	for _, e := range q.Entries {
		s, why, err := r.holds(ctx, t, e)
		if err != nil {
			return nil, err
		}
		if why != "" {
			if err := r.leave(ctx, e, why); err != nil {
				return nil, err
			}
			continue
		}
		within, err := changesWithin(ctx, r.root, t.tip, e.Candidate, e.Change, open)
		if err != nil {
			return nil, err
		}
		for _, id := range e.Contains {
			if q.Position(id) > 0 && !slices.Contains(within, id) {
				within = append(within, id)
			}
		}
		out = append(out, waitingChange{Entry: e, state: s, within: within})
	}
	// Leaving takes the dependents along, also those checked before.
	if q, err = r.store.Load(); err != nil {
		return nil, err
	}
	out = slices.DeleteFunc(out, func(w waitingChange) bool { return q.Position(w.Change) == 0 })
	var ordered []waitingChange
	placed := map[string]bool{}
	for len(out) > 0 {
		i := slices.IndexFunc(out, func(w waitingChange) bool {
			return !slices.ContainsFunc(w.within, func(id string) bool {
				return !placed[id] && slices.ContainsFunc(out, func(o waitingChange) bool { return o.Change == id })
			})
		})
		i = max(i, 0) // two that contain each other: in the order they came
		w := out[i]
		out = slices.Delete(out, i, i+1)
		for _, id := range w.within {
			if !placed[id] {
				if err := r.leave(ctx, w.Entry, fmt.Sprintf("it contains commits of %s, which does not wait in the queue", id)); err != nil {
					return nil, err
				}
				w.Change = ""
				break
			}
		}
		if w.Change != "" {
			placed[w.Change] = true
			ordered = append(ordered, w)
		}
	}
	return ordered, nil
}

// holds says why the entry's change may not merge any more, or returns "": it
// was checked when it joined, and is again before the batch and before the push.
func (r *queueRun) holds(ctx context.Context, t queueTarget, e queue.Entry) (flow.State, string, error) {
	s, err := state.Load(e.Root, e.Change)
	if err != nil {
		return s, "its state cannot be read any more: " + err.Error(), nil
	}
	in := s.Integration
	switch {
	case s.Archived || s.Phase != flow.PhaseArchive:
		return s, fmt.Sprintf("it is in %s by now, no longer ready to merge", s.Phase), nil
	case in == nil || in.Candidate == nil || in.Request == nil || in.Target.Forge == nil || in.Candidate.OID != e.Candidate || in.Request.Number != e.Request:
		return s, "it was prepared anew since it joined; add it again", nil
	}
	if err := checkQueueTarget(ctx, e.Root, t.policy, in.Target); err != nil {
		return s, err.Error(), nil
	}
	if why := heldEvidence(ctx, e.Root, s); why != "" {
		return s, "it lacks " + why, nil
	}
	if in.Approval == nil {
		return s, "it lacks an approval of the merge", nil
	}
	a, err := t.findApproval(ctx, e.Root, s, "")
	if err != nil {
		return s, "", err
	}
	if a.why != "" {
		return s, "its approval no longer covers it; it needs " + a.why, nil
	}
	if a.given != in.Approval {
		return s, "the constitution's standing approval is another one by now; add it again", nil
	}
	why, err := t.openRequest(ctx, in, e.Request)
	if why != "" {
		why = "it lacks " + why
	}
	return s, why, err
}

// leave sends the entry away, unless it has gone or was replaced by now.
func (r *queueRun) leave(ctx context.Context, e queue.Entry, why string) error {
	lines, err := leaveQueue(ctx, r.store, r.root, r.base, e, oneLine(why))
	for _, line := range lines {
		say(r.out(), "%s%s", line, at())
	}
	return err
}

// at is when a change left or was archived: whoever measures the flow reads
// the output of a run long after (scripts/flow_time.py).
func at() string { return " (" + time.Now().UTC().Format(time.RFC3339) + ")" }

// batch merges the changes into the target branch at t in the queue's own
// worktree, runs every test there and pushes the result. It returns without an
// error whenever the queue has to look again: after a push, and after a change
// left or the target branch moved.
func (r *queueRun) batch(ctx context.Context, t queueTarget, waiting []waitingChange, before []pastChange) error {
	if err := r.checkOut(ctx, t.tip); err != nil {
		return err
	}
	if r.bench == nil {
		var err error
		if r.bench, err = quality.OpenBench(r.project, r.store.Logs(), r.log); err != nil {
			return err
		}
	}
	if err := r.bench.Enter(ctx, r.place); err != nil {
		return err
	}
	merged, err := r.merge(ctx, t, waiting)
	if err != nil {
		return err
	}
	if len(merged) == 0 && !unproved(before) {
		return nil // every change left
	}
	commit, err := gitread.Commit(ctx, r.project, "HEAD")
	if err != nil {
		return err
	}
	running := queue.Batch{Base: t.tip, Commit: commit, Place: r.place, Started: time.Now().UTC(), PID: os.Getpid()}
	in := quality.BatchRun{Base: t.tip}
	for _, c := range merged {
		running.Changes = append(running.Changes, c.Change)
		in.Changes = append(in.Changes, c.BatchChange)
	}
	for _, c := range before {
		in.Changes = append(in.Changes, quality.BatchChange{Change: c.state.Change, Request: c.state.Integration.Request.Number, Candidate: c.state.Integration.Candidate.OID,
			Merge: c.result, Before: true, Tests: quality.MappedTests(c.state.FinalRun.Acceptance), Definitions: c.state.FinalRun.Definitions()})
	}
	if err := r.update(ctx, func(q *queue.Queue) error { q.Running = &running; return nil }); err != nil {
		return err
	}
	defer func() {
		if r.unknown {
			return // whoever looks next finds out what became of the push
		}
		_ = r.store.Update(context.WithoutCancel(ctx), func(q *queue.Queue) error { q.Running = nil; return nil })
	}()
	r.announce(t, running, in.Changes)
	result, err := r.test(ctx, t, in, merged)
	if err != nil || result == nil {
		return err
	}
	if len(merged) == 0 {
		return r.update(ctx, func(q *queue.Queue) error { settle(q, *result, nil); return nil })
	}
	return r.push(ctx, t, running, merged, *result)
}

func (r *queueRun) announce(t queueTarget, b queue.Batch, changes []quality.BatchChange) {
	where := ""
	if b.Place != "" {
		where = " at place " + b.Place
	}
	if len(b.Changes) == 0 {
		say(r.out(), "Testing %s at %s%s, for changes that merged past the queue:", t.policy.Base, b.Commit, where)
	} else {
		say(r.out(), "Testing batch %s%s, %s at %s with:", b.Commit, where, t.policy.Base, b.Base)
	}
	for _, c := range changes {
		note := ""
		if c.Before && len(b.Changes) > 0 {
			note = ", which merged past the queue"
		}
		say(r.out(), "- %s (PR #%s)%s", c.Change, c.Request, note)
	}
}

// checkOut puts the queue's own worktree at commit, and makes it first if need
// be. What Git ignores stays from one batch to the next.
func (r *queueRun) checkOut(ctx context.Context, commit string) error {
	top := r.store.Checkout()
	if r.project != "" {
		return gitwrite.Reset(ctx, top, commit)
	}
	_, prefix, err := gitread.Worktree(ctx, r.root)
	if err != nil {
		return err
	}
	if err := gitwrite.DiscardWorktree(ctx, r.root, top); err != nil {
		return fmt.Errorf("the queue's worktree from before: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(top), 0700); err != nil {
		return err
	}
	if err := gitwrite.AddWorktree(ctx, r.root, top, commit); err != nil {
		return fmt.Errorf("the queue's worktree: %w", err)
	}
	r.project = filepath.Join(top, prefix)
	return nil
}

func (r *queueRun) leaveCheckout(ctx context.Context) error {
	if r.project == "" {
		return nil
	}
	if err := gitwrite.DiscardWorktree(context.WithoutCancel(ctx), r.root, r.store.Checkout()); err != nil {
		return fmt.Errorf("the queue's worktree could not be removed: %w", err)
	}
	return nil
}

// logsKept is how long the output of the queue's suites stays: whoever repairs
// a change reads it.
const logsKept = 7 * 24 * time.Hour

func (r *queueRun) clearLogs() {
	entries, _ := os.ReadDir(r.store.Logs())
	for _, entry := range entries {
		if info, err := entry.Info(); err == nil && time.Since(info.ModTime()) > logsKept {
			_ = os.RemoveAll(filepath.Join(r.store.Logs(), entry.Name()))
		}
	}
}

// batchedChange is a change merged into the batch at hand.
type batchedChange struct {
	waitingChange
	quality.BatchChange
}

// merge takes the changes in, each with a merge commit of its own. One that
// does not fit leaves the queue, and those that contain it with it.
func (r *queueRun) merge(ctx context.Context, t queueTarget, waiting []waitingChange) ([]batchedChange, error) {
	var merged []batchedChange
	at := t.tip
	left := map[string]bool{}
	for _, w := range waiting {
		if slices.ContainsFunc(w.within, func(id string) bool { return left[id] }) {
			left[w.Change] = true // it left with that one
			continue
		}
		conflicts, err := gitwrite.Merge(ctx, r.project, w.Candidate, mergeMessage(w))
		if err != nil {
			return nil, err
		}
		why := ""
		if len(conflicts) > 0 {
			with, wait := t.policy.Base, ""
			if len(merged) > 0 {
				with += " and the changes before it"
				wait = "once those have merged, "
			}
			why = fmt.Sprintf("it conflicts with %s in %s; %smerge %s into its branch, resolve that, and have it reviewed and verified again", with, strings.Join(conflicts, ", "), wait, t.policy.Base)
		} else if policy, err := quality.LoadPolicy(r.project); err != nil {
			why = "with it the quality policy does not load: " + err.Error()
		} else if !policy.Queue || policy.Base != t.policy.Base {
			why = "with it the quality policy has another base, or no merge queue; a human merges that on the forge"
		}
		if why != "" {
			left[w.Change] = true
			if err := gitwrite.Reset(ctx, r.store.Checkout(), at); err != nil {
				return nil, err
			}
			if err := r.leave(ctx, w.Entry, why); err != nil {
				return nil, err
			}
			continue
		}
		if at, err = gitread.Commit(ctx, r.project, "HEAD"); err != nil {
			return nil, err
		}
		merged = append(merged, batchedChange{w, quality.BatchChange{Change: w.Change, Request: w.Request, Candidate: w.Candidate, Merge: at, Tests: quality.MappedTests(w.state.FinalRun.Acceptance), Definitions: w.state.FinalRun.Definitions()}})
	}
	return merged, nil
}

// mergeMessage is that of the change's merge commit.
func mergeMessage(w waitingChange) string {
	title := w.Change
	if spec, err := quality.ReadProjectFile(w.Root, w.state.SpecPath); err == nil {
		if named, _, _, ok := quality.SplitTitle(string(spec)); ok && strings.TrimSpace(named) != "" {
			title = strings.TrimSpace(strings.TrimPrefix(named, "Spec: "))
		}
	}
	ref := "#" + w.Request
	if in := w.state.Integration; in.Target.Forge != nil {
		ref = in.Target.Forge.Project + ref
	}
	return fmt.Sprintf("Merge %s (%s)\n\nChange: %s", title, ref, w.Change)
}

// test runs the batch. It returns its result when that may be pushed, and none
// when a change left or the batch has to be divided.
func (r *queueRun) test(ctx context.Context, t queueTarget, in quality.BatchRun, merged []batchedChange) (*quality.BatchResult, error) {
	commit, err := gitread.Commit(ctx, r.project, "HEAD")
	if err != nil {
		return nil, err
	}
	if in.Waivers, err = r.openWaivers(ctx); err != nil {
		return nil, err
	}
	if err := r.bench.Ready(ctx, commit); err != nil {
		return nil, fmt.Errorf("the batch could not start, and no change left: %w", err)
	}
	q, err := r.store.Load()
	if err != nil {
		return nil, err
	}
	for _, m := range q.Missing {
		if m.Change == "" || slices.ContainsFunc(merged, func(c batchedChange) bool { return c.Entry.Change == m.Change }) {
			in.Allowed = append(in.Allowed, m.Suite+":"+m.Item)
		}
	}
	if in.Before, err = quality.LastBatch(ctx, r.project, t.tip); err != nil {
		return nil, err
	}
	result, failures, err := r.bench.RunEvery(ctx, in)
	if err != nil {
		return nil, fmt.Errorf("the batch stopped, and no change left: %w", err)
	}
	// A waiver ends once the target branch passes the test. The queue sees that
	// in its own batches; after any other push it has to look.
	var doubtful []quality.BatchFailure
	for _, w := range result.Waivers {
		if !slices.ContainsFunc(q.Base, func(b quality.BaselineResult) bool {
			return b.Suite == w.Baseline.Suite && b.Test == w.Baseline.Test && b.Definition == w.Baseline.Definition && b.Commit == t.tip
		}) {
			doubtful = append(doubtful, quality.BatchFailure{Suite: w.Baseline.Suite, Test: w.Baseline.Test, Why: "failed"})
		}
	}
	if len(failures) > 0 || len(doubtful) > 0 {
		in.Changes = result.Changes // with the suites that ran their tests
		if passed, err := r.findCause(ctx, t, in, merged, result, failures, doubtful); err != nil || !passed {
			return nil, err
		}
	}
	if err := quality.SaveBatch(result); err != nil {
		return nil, err
	}
	say(r.out(), "Every suite passed on %s.", commit)
	for _, s := range result.Suites {
		if s.FirstAttempt != nil {
			say(r.out(), "Unstable: suite %s failed, then passed when it ran again: %s", s.ID, strings.Join(s.FirstAttempt.Failed, ", "))
		}
	}
	for _, w := range result.Waivers {
		say(r.out(), "Failed, as a human agreed: %s", w)
	}
	if len(result.Allowed) > 0 {
		say(r.out(), "Gone from the lists, as a human agreed: %s", strings.Join(result.Allowed, ", "))
	}
	if len(result.Unlisted) > 0 {
		say(r.out(), "No longer listed, and mulix cannot tell which file held them: %s", strings.Join(result.Unlisted, ", "))
	}
	return &result, nil
}

// findCause looks for the change that each failure of the batch begins with
// and sends it away. doubtful are the waived failures that the target branch
// may have got over. It reports whether the batch passed after all, since
// nothing but such failures is left and they are still there, and returns an
// error when the queue has to stop.
func (r *queueRun) findCause(ctx context.Context, t queueTarget, in quality.BatchRun, merged []batchedChange, result quality.BatchResult, failures, doubtful []quality.BatchFailure) (bool, error) {
	if len(failures) > 0 {
		say(r.out(), "The batch failed; its output is in %s*:", result.Output)
	}
	for _, f := range failures {
		say(r.out(), "- %s", f)
	}
	blame, err := r.bench.Search(ctx, quality.Search{Batch: in, Result: result, Failures: failures, Waived: doubtful, Log: r.log, Move: func(ctx context.Context, commit string) error {
		return gitwrite.Reset(ctx, r.store.Checkout(), commit)
	}})
	if err != nil {
		return false, fmt.Errorf("what the batch's failures begin with could not be found out, and no change left: %w", err)
	}
	// What still fails on the target branch stays waived, and stops nothing.
	still := blame.Base
	waived := func(b quality.BaselineResult) bool {
		return slices.ContainsFunc(doubtful, func(f quality.BatchFailure) bool { return f.Suite == b.Suite && f.Test == b.Test })
	}
	blame.Base = slices.DeleteFunc(slices.Clone(still), waived)
	var over []quality.BatchFailure
	for _, f := range doubtful {
		if !slices.ContainsFunc(still, func(b quality.BaselineResult) bool { return f.Suite == b.Suite && f.Test == b.Test }) {
			over = append(over, f)
			say(r.out(), "`%s` `%s` passes on %s again, so it is no longer waived; it fails in this batch.", f.Suite, f.Test, t.policy.Base)
		}
	}
	if len(failures)+len(over) == 0 {
		return true, r.update(ctx, func(q *queue.Queue) error { q.Base = quality.AddBaselineResults(q.Base, still); return nil })
	}
	alone := len(blame.Returned) == 0 && len(blame.Base) == 0 && len(blame.Broken) == 0 && len(merged) == 1
	if err := r.update(ctx, func(q *queue.Queue) error {
		q.Base = quality.AddBaselineResults(q.Base, still)
		ended := func(suite, test string) bool {
			return slices.ContainsFunc(over, func(f quality.BatchFailure) bool { return f.Suite == suite && f.Test == test })
		}
		q.Base = slices.DeleteFunc(q.Base, func(b quality.BaselineResult) bool { return ended(b.Suite, b.Test) })
		q.Waivers = slices.DeleteFunc(q.Waivers, func(w quality.BaselineWaiver) bool { return ended(w.Baseline.Suite, w.Baseline.Test) })
		lose := func(change string, failures []quality.BatchFailure) {
			for _, f := range failures {
				for _, item := range f.Gone {
					q.Lose(queue.LostItem{Suite: f.Suite, Item: item, Change: change})
				}
			}
		}
		lose("", blame.Broken)
		for _, returned := range blame.Returned {
			lose(returned.Change, returned.Failures)
		}
		if alone {
			lose(merged[0].Entry.Change, blame.Loose)
		}
		return nil
	}); err != nil {
		return false, err
	}
	stay := slices.Clone(merged)
	for _, returned := range blame.Returned {
		i := slices.IndexFunc(merged, func(c batchedChange) bool { return c.Entry.Change == returned.Change })
		if err := r.leave(ctx, merged[i].Entry, fmt.Sprintf("the batch fails from it on: %s. Output: %s*. Repair it, have it reviewed and verified again, and add it again%s", told(returned.Failures), result.Output, lettingGo(returned.Failures))); err != nil {
			return false, err
		}
		stay = slices.DeleteFunc(stay, func(c batchedChange) bool { return c.Entry.Change == returned.Change })
	}
	if len(blame.Base) > 0 || len(blame.Broken) > 0 {
		return false, r.baseFailed(ctx, t, in.Base, stay, blame)
	}
	if len(blame.Returned) > 0 || len(blame.Loose) == 0 {
		return false, nil
	}
	if alone {
		return false, r.leave(ctx, merged[0].Entry, fmt.Sprintf("the batch with it alone fails: %s. Output: %s*%s", told(blame.Loose), result.Output, lettingGo(blame.Loose)))
	}
	var ids []string
	for _, c := range merged {
		ids = append(ids, c.Entry.Change)
	}
	rest := r.halves
	if len(rest) > 0 {
		rest = rest[1:] // the part that just ran
	}
	middle := len(ids) / 2
	r.halves = append([][]string{ids[:middle], ids[middle:]}, rest...)
	say(r.out(), "No change is near what failed, and it did not fail again: testing %s and %s apart.", strings.Join(ids[:middle], ", "), strings.Join(ids[middle:], ", "))
	return false, nil
}

func told(failures []quality.BatchFailure) string {
	lines := make([]string, len(failures))
	for i, f := range failures {
		lines[i] = f.String()
	}
	return strings.Join(lines, "; ")
}

// lettingGo is the other way on from a list that lost items.
func lettingGo(failures []quality.BatchFailure) string {
	if !slices.ContainsFunc(failures, func(f quality.BatchFailure) bool { return len(f.Gone) > 0 }) {
		return ""
	}
	return `; or, if the missing items are gone for good, let a human say so with mulix queue waive --missing SUITE[:ITEM] --reason "...", and add it again`
}

// baseFailed is the end of a run whose target branch, at base, fails by itself.
// stay are the changes of the batch that still wait.
func (r *queueRun) baseFailed(ctx context.Context, t queueTarget, base string, stay []batchedChange, blame quality.Blame) error {
	q, err := r.store.Load()
	if err != nil {
		return err
	}
	var lines []string
	waivable := false
	for _, b := range blame.Base {
		line := fmt.Sprintf("`%s` `%s`", b.Suite, b.Test)
		mapped := false
		for _, c := range stay {
			for _, m := range c.Tests {
				if m.Test == b.Test && (m.Suite == b.Suite || m.RanIn == b.Suite) {
					mapped = true
					line += fmt.Sprintf(": change %s maps it to %s, but does not make it pass either; take that one out with mulix queue remove --change %s", c.Entry.Change, m.Criterion, c.Entry.Change)
				}
			}
		}
		if !mapped && slices.ContainsFunc(q.Waivers, func(w quality.BaselineWaiver) bool { return w.Baseline.Suite == b.Suite && w.Baseline.Test == b.Test }) {
			// The batch did not count the waiver: its policy has another suite.
			for _, c := range stay {
				anew, err := quality.DefinesAnew(ctx, r.root, c.Merge, b.Suite)
				if err != nil {
					return err
				}
				if anew {
					mapped = true
					line += fmt.Sprintf(": a human waived it, but change %s defines the suite anew, and no waiver outlives that; take that one out with mulix queue remove --change %s until the test passes", c.Entry.Change, c.Entry.Change)
				}
			}
		}
		waivable = waivable || !mapped
		lines = append(lines, line)
	}
	for _, f := range blame.Broken {
		lines = append(lines, f.String())
	}
	advice := "Add a change that repairs it"
	if waivable {
		advice += ", or let a human waive a test with mulix queue waive --test SUITE:TEST --issue N --reason \"...\""
	}
	if slices.ContainsFunc(blame.Broken, func(f quality.BatchFailure) bool { return len(f.Gone) > 0 }) {
		advice += ", or let a human let an item go with mulix queue waive --missing SUITE[:ITEM] --reason \"...\""
	}
	return targetFails(fmt.Sprintf("the queue stops: %s fails by itself at %s, which is the fault of no change that waits:\n- %s\n%s; then run mulix queue run again", t.policy.Base, base, strings.Join(lines, "\n- "), advice))
}

// targetFails stops the queue because the target branch fails by itself.
type targetFails string

func (e targetFails) Error() string { return string(e) }

// openWaivers are the waivers whose Issue is still open; the others end here.
func (r *queueRun) openWaivers(ctx context.Context) ([]quality.BaselineWaiver, error) {
	q, err := r.store.Load()
	if err != nil {
		return nil, err
	}
	closed := map[string]bool{}
	for _, w := range q.Waivers {
		if _, asked := closed[w.Issue]; asked {
			continue
		}
		if closed[w.Issue], err = r.issueClosed(ctx, w.Issue); err != nil {
			return nil, fmt.Errorf("the waiver of `%s` `%s` holds only while its Issue is open: %w", w.Baseline.Suite, w.Baseline.Test, err)
		}
		if closed[w.Issue] {
			say(r.out(), "%s is closed, so `%s` `%s` is no longer waived.", w.IssueRef(), w.Baseline.Suite, w.Baseline.Test)
		}
	}
	ended := func(w quality.BaselineWaiver) bool { return closed[w.Issue] }
	if slices.ContainsFunc(q.Waivers, ended) {
		if err := r.update(ctx, func(now *queue.Queue) error { now.Waivers = slices.DeleteFunc(now.Waivers, ended); return nil }); err != nil {
			return nil, err
		}
	}
	return slices.DeleteFunc(q.Waivers, ended), nil
}

// issueClosed asks the project's tracker. The file of a local one counts as the
// batch has it, or the main checkout.
func (r *queueRun) issueClosed(ctx context.Context, issue string) (bool, error) {
	if r.untracked != nil {
		return false, r.untracked
	}
	if localIssues(r.tracker) && checkLocalIssue(r.project, issue) == nil {
		return false, nil
	}
	return queueIssueClosed(ctx, r.root, r.tracker, issue)
}

// settle forgets what a batch settled that is on the target branch now, with
// the changes that landed: the next one is compared with its lists, and what it
// passed no longer fails.
func settle(q *queue.Queue, result quality.BatchResult, landed []batchedChange) {
	over := func(l queue.LostItem) bool {
		return l.Change == "" || slices.ContainsFunc(landed, func(c batchedChange) bool { return c.Entry.Change == l.Change })
	}
	q.Lost = slices.DeleteFunc(q.Lost, over)
	q.Missing = slices.DeleteFunc(q.Missing, func(m queue.MissingWaiver) bool { return over(m.LostItem) })
	q.Base = slices.DeleteFunc(q.Base, result.Settled)
	for i, b := range q.Base {
		if slices.ContainsFunc(result.Waivers, func(w quality.BaselineWaiver) bool { return w.Baseline.Suite == b.Suite && w.Baseline.Test == b.Test }) {
			// It fails there too, and that is the target branch now.
			q.Base[i].Commit, q.Base[i].Seen = result.Commit, ""
		}
	}
	q.Waivers = slices.DeleteFunc(q.Waivers, func(w quality.BaselineWaiver) bool { return result.Settled(w.Baseline) })
}

// push checks every change once more and moves the target branch to the batch
// commit.
func (r *queueRun) push(ctx context.Context, t queueTarget, b queue.Batch, merged []batchedChange, result quality.BatchResult) error {
	// A change of the batch may have merged on the forge meanwhile: that is no
	// reason to send those away that contain it.
	var now queueTarget
	if err := r.patiently(ctx, func() (err error) { now, err = r.target(ctx); return err }); err != nil {
		return err
	}
	moved := func() error {
		say(r.out(), "%s moved to %s while the batch was tested; starting over from there.", t.policy.Base, now.tip)
		return nil
	}
	if now.tip != t.tip {
		return moved()
	}
	checked := make([]flow.State, len(merged))
	for i, c := range merged {
		var why string
		if err := r.patiently(ctx, func() (err error) { checked[i], why, err = r.holds(ctx, t, c.Entry); return err }); err != nil {
			return err
		}
		if why == "" {
			continue
		}
		if err := r.leave(ctx, c.Entry, why); err != nil {
			return err
		}
	}
	// From here on nobody can leave. Whoever changes a change's delivery takes
	// it out of the queue first, so what still waits is what was checked.
	gone := ""
	err := r.update(ctx, func(q *queue.Queue) error {
		for n, c := range merged {
			i := q.Position(c.Entry.Change)
			s, err := state.Load(c.Root, c.Entry.Change)
			if i == 0 || !q.Entries[i-1].Same(c.Entry) || err != nil || s.Archived || s.Phase != checked[n].Phase || !reflect.DeepEqual(s.Integration, checked[n].Integration) {
				gone = c.Entry.Change
				return nil
			}
		}
		b.Pushing = true
		q.Running = &b
		return nil
	})
	if err != nil {
		return err
	}
	if gone != "" {
		say(r.out(), "Change %s no longer waits as it was tested, so this batch is not pushed; what waits is tested again.", gone)
		return nil
	}
	pushErr := gitwrite.Push(ctx, r.project, t.remote, t.branch, t.tip, b.Commit)
	if err := r.patiently(ctx, func() (err error) { now, err = r.target(ctx); return err }); err != nil {
		r.unknown = true
		return errors.Join(pushErr, err)
	}
	arrived, err := gitread.IsAncestor(ctx, r.root, b.Commit, now.tip)
	switch {
	case err != nil:
		r.unknown = true
		return errors.Join(pushErr, err)
	case arrived:
		say(r.out(), "Pushed %s to %s.", b.Commit, t.policy.Base)
		return r.store.Update(context.WithoutCancel(ctx), func(q *queue.Queue) error {
			for _, c := range merged {
				q.Merged(c.Entry.Change, c.Root)
			}
			settle(q, result, merged)
			q.Running = nil
			return nil
		})
	case now.tip != t.tip:
		return moved()
	case pushErr != nil:
		return fmt.Errorf("every test passed, but the batch could not be pushed, and no change left: %w", pushErr)
	}
	return fmt.Errorf("the push of %s reported no error, but %s is still at %s: does %s push to another repository than it fetches from?", b.Commit, t.policy.Base, now.tip, t.remote)
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }
