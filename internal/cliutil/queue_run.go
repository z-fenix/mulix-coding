package cliutil

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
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
	cmd         *cobra.Command
	root, place string
	store       *queue.Store
	log         io.Writer
	// tried are the changes whose end this run has tried to write.
	tried map[string]bool
	// project is the project's directory in the queue's own worktree, whose
	// top is store.Checkout(), once there is one.
	project string
	bench   *quality.Bench
}

func (r *queueRun) out() io.Writer { return r.cmd.OutOrStdout() }

// all runs batch after batch until nothing waits.
func (r *queueRun) all(ctx context.Context) (err error) {
	defer func() { err = errors.Join(err, r.leaveCheckout(ctx)) }()
	r.clearLogs()
	// What an interrupted run was at says nothing: whether it had pushed shows
	// in the target branch.
	if err := r.store.Update(ctx, func(q *queue.Queue) error { q.Running = nil; return nil }); err != nil {
		return err
	}
	for {
		t, err := findQueueTarget(r.cmd, r.root)
		if err != nil {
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
		if err := r.batch(ctx, t, waiting, before); err != nil {
			return err
		}
	}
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
		if err := r.store.Update(ctx, func(q *queue.Queue) error { q.Merged(c.state.Change, c.root); return nil }); err != nil {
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
	say(r.out(), "Change %s is archived.%s", id, note)
	return r.closeIssues(ctx, c.root, id)
}

func (r *queueRun) closeIssues(ctx context.Context, root, id string) error {
	if err := writeTimeline(ctx, r.log, root, id); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return r.stuck(ctx, id, "it is archived, but its Issues could not all be closed: "+err.Error())
	}
	return r.store.Update(ctx, func(q *queue.Queue) error { q.Closed(id); return nil })
}

func (r *queueRun) stuck(ctx context.Context, id, why string) error {
	fmt.Fprintf(r.log, "queue: change %s: %s\n", id, why)
	return r.store.Update(ctx, func(q *queue.Queue) error { q.Stuck(id, oneLine(why)); return nil })
}

// closeArchived closes the Issues of the changes that were archived, here or by
// hand, before that was done.
func (r *queueRun) closeArchived(ctx context.Context) error {
	q, err := r.store.Load()
	if err != nil {
		return err
	}
	for _, c := range q.Closing {
		found := changesEverywhere(ctx, r.root, func(id string, _ []byte) bool { return id == c.Change })
		switch {
		case len(found) == 0:
			err = r.store.Update(ctx, func(q *queue.Queue) error { q.Closed(c.Change); return nil })
		case found[0].state.Archived && !r.tried[c.Change]:
			r.tried[c.Change] = true
			err = r.closeIssues(ctx, found[0].root, c.Change)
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
			if err := r.leave(ctx, e.Change, why); err != nil {
				return nil, err
			}
			continue
		}
		within, err := changesWithin(ctx, r.root, t.tip, e.Candidate, e.Change, open)
		if err != nil {
			return nil, err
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
				if err := r.leave(ctx, w.Change, fmt.Sprintf("it contains commits of %s, which does not wait in the queue", id)); err != nil {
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
	if why := mergeApproval(s, ""); why != "" {
		return s, "it lacks " + why, nil
	}
	why, err := t.openRequest(ctx, in, e.Request)
	if why != "" {
		why = "it lacks " + why
	}
	return s, why, err
}

func (r *queueRun) leave(ctx context.Context, change, why string) error {
	lines, err := leaveQueue(ctx, r.store, r.root, change, oneLine(why))
	for _, line := range lines {
		say(r.out(), "%s", line)
	}
	return err
}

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
			Merge: c.result, Before: true, Tests: quality.MappedTests(c.state.FinalRun.Acceptance)})
	}
	if err := r.store.Update(ctx, func(q *queue.Queue) error { q.Running = &running; return nil }); err != nil {
		return err
	}
	defer func() {
		_ = r.store.Update(context.WithoutCancel(ctx), func(q *queue.Queue) error { q.Running = nil; return nil })
	}()
	r.announce(t, running, in.Changes)
	passed, err := r.test(ctx, t, in, merged)
	if err != nil || !passed || len(merged) == 0 {
		return err
	}
	return r.push(ctx, t, running, merged)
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
			with := t.policy.Base
			if len(merged) > 0 {
				with += " and the changes before it"
			}
			why = fmt.Sprintf("it conflicts with %s in %s; merge %s into its branch, resolve that, and have it reviewed and verified again", with, strings.Join(conflicts, ", "), t.policy.Base)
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
			if err := r.leave(ctx, w.Change, why); err != nil {
				return nil, err
			}
			continue
		}
		if at, err = gitread.Commit(ctx, r.project, "HEAD"); err != nil {
			return nil, err
		}
		merged = append(merged, batchedChange{w, quality.BatchChange{Change: w.Change, Request: w.Request, Candidate: w.Candidate, Merge: at, Tests: quality.MappedTests(w.state.FinalRun.Acceptance)}})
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

// test runs the batch and says whether it may be pushed.
func (r *queueRun) test(ctx context.Context, t queueTarget, in quality.BatchRun, merged []batchedChange) (bool, error) {
	commit, err := gitread.Commit(ctx, r.project, "HEAD")
	if err != nil {
		return false, err
	}
	if err := r.bench.Ready(ctx, commit); err != nil {
		return false, fmt.Errorf("the batch could not start, and no change left: %w", err)
	}
	q, err := r.store.Load()
	if err != nil {
		return false, err
	}
	for _, m := range q.Missing {
		in.Allowed = append(in.Allowed, m.Item)
	}
	if in.Before, err = quality.LastBatch(ctx, r.project, t.tip); err != nil {
		return false, err
	}
	result, failures, err := r.bench.RunEvery(ctx, in)
	if err != nil {
		return false, fmt.Errorf("the batch stopped, and no change left: %w", err)
	}
	if len(failures) > 0 {
		lines := make([]string, len(failures))
		for i, f := range failures {
			lines[i] = f.String()
		}
		return false, fmt.Errorf("the batch failed:\n- %s\nOutput: %s", strings.Join(lines, "\n- "), result.Output)
	}
	if err := quality.SaveBatch(result); err != nil {
		return false, err
	}
	say(r.out(), "Every suite passed on %s.", commit)
	for _, s := range result.Suites {
		if s.FirstAttempt != nil {
			say(r.out(), "Unstable: suite %s failed, then passed when it ran again: %s", s.ID, strings.Join(s.FirstAttempt.Failed, ", "))
		}
	}
	if len(result.Allowed) > 0 {
		say(r.out(), "Gone from the lists, as a human agreed: %s", strings.Join(result.Allowed, ", "))
	}
	if len(result.Unlisted) > 0 {
		say(r.out(), "No longer listed, and mulix cannot tell which file held them: %s", strings.Join(result.Unlisted, ", "))
	}
	return true, r.store.Update(ctx, func(q *queue.Queue) error {
		// The next batch is compared with the lists of this one.
		q.Missing = slices.DeleteFunc(q.Missing, func(m queue.MissingWaiver) bool {
			return slices.ContainsFunc(result.Allowed, func(item string) bool { return item == m.Item || strings.HasPrefix(item, m.Item+":") })
		})
		return nil
	})
}

// push checks every change once more and moves the target branch to the batch
// commit.
func (r *queueRun) push(ctx context.Context, t queueTarget, b queue.Batch, merged []batchedChange) error {
	for _, c := range merged {
		_, why, err := r.holds(ctx, t, c.Entry)
		if err != nil {
			return err
		}
		if why == "" {
			continue
		}
		if q, err := r.store.Load(); err != nil {
			return err
		} else if q.Position(c.Change) > 0 {
			if err := r.leave(ctx, c.Change, why); err != nil {
				return err
			}
		}
	}
	// From here on nobody can leave.
	gone := ""
	err := r.store.Update(ctx, func(q *queue.Queue) error {
		for _, c := range merged {
			if i := q.Position(c.Change); i == 0 || q.Entries[i-1].Candidate != c.Candidate || q.Entries[i-1].Request != c.Request {
				gone = c.Change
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
		say(r.out(), "Change %s no longer waits, so this batch is not pushed; the others are tested again without it.", gone)
		return nil
	}
	pushErr := gitwrite.Push(ctx, r.project, t.remote, t.branch, t.tip, b.Commit)
	now, err := findQueueTarget(r.cmd, r.root)
	if err != nil {
		// The next run finds out whether it arrived.
		return errors.Join(pushErr, err)
	}
	arrived, err := gitread.IsAncestor(ctx, r.root, b.Commit, now.tip)
	switch {
	case err != nil:
		return errors.Join(pushErr, err)
	case arrived:
		say(r.out(), "Pushed %s to %s.", b.Commit, t.policy.Base)
		return r.store.Update(ctx, func(q *queue.Queue) error {
			for _, c := range merged {
				q.Merged(c.Change, c.Root)
			}
			q.Running = nil
			return nil
		})
	case now.tip != t.tip:
		say(r.out(), "%s moved to %s while the batch was tested; starting over from there.", t.policy.Base, now.tip)
		return nil
	case pushErr != nil:
		return fmt.Errorf("every test passed, but the batch could not be pushed, and no change left: %w", pushErr)
	}
	return fmt.Errorf("the push of %s reported no error, but %s is still at %s: does %s push to another repository than it fetches from?", b.Commit, t.policy.Base, now.tip, t.remote)
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }
