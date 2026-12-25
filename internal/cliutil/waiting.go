package cliutil

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/gitread"
	"github.com/z-fenix/mulix-coding/internal/quality"
	"github.com/z-fenix/mulix-coding/internal/queue"
	"github.com/z-fenix/mulix-coding/internal/state"
)

// checkoutChange is a change with its state in one checkout of the repository.
type checkoutChange struct {
	state flow.State
	// top is the checkout's top directory and root the project's in it.
	top, root string
	// linked tells a worktree from the repository's main checkout.
	linked bool
	// queue is the project's merge queue, where whoever asked has read it.
	queue queue.Queue
}

// changesEverywhere reads the changes that keep accepts, by ID and raw state,
// in every checkout of root's repository: a change lives in the state of the
// one it was made in. A state this mulix cannot read is left out; mulix status
// reports those of its own checkout.
func changesEverywhere(ctx context.Context, root string, keep func(id string, data []byte) bool) []checkoutChange {
	checkouts := []checkoutChange{{top: root, root: root}}
	if _, prefix, err := gitread.Worktree(ctx, root); err == nil {
		if tops, err := gitread.Worktrees(ctx, root); err == nil && len(tops) > 0 {
			checkouts = nil
			for i, top := range tops {
				checkouts = append(checkouts, checkoutChange{top: top, root: filepath.Join(top, prefix), linked: i > 0})
			}
		}
	}
	var out []checkoutChange
	for _, c := range checkouts {
		ids, _ := state.List(c.root)
		for _, id := range ids {
			data, err := os.ReadFile(state.PathFor(c.root, id))
			if err != nil || !keep(id, data) {
				continue
			}
			if c.state, err = state.Load(c.root, id); err == nil {
				out = append(out, c)
			}
		}
	}
	return out
}

// waitingChanges are the changes that wait for the human's merge or for what
// follows it, in every checkout of the repository: nothing else brings them to
// mind in a new session (ADR 0018).
func waitingChanges(ctx context.Context, root string) []checkoutChange {
	var out []checkoutChange
	// A project without a merge queue has none to read, and one that cannot be
	// read shows when a queue command runs.
	var q queue.Queue
	if store, err := queue.Open(ctx, root); err == nil {
		q, _ = store.Load()
		if q.Running != nil && !store.Live(ctx) {
			q.Running = nil // its run died
		}
	}
	for _, c := range changesEverywhere(ctx, root, func(_ string, data []byte) bool {
		return bytes.Contains(data, []byte("\nphase: archive"))
	}) {
		c.queue = q
		if c.state.Archived && c.unfinished() == "" {
			// Its own worktree is all that is left, if it had one.
			if on, err := gitread.Branch(ctx, c.top); !c.linked || err != nil || on == "" || on != c.state.Branch {
				continue
			}
		}
		out = append(out, c)
	}
	return out
}

// describe is the change on one line: its ID, PR, checkout and what it still
// needs. Only online does it ask the forge.
func (c checkoutChange) describe(ctx context.Context, online bool) string {
	return fmt.Sprintf("%s: %s; worktree %s; needs %s", c.state.Change, c.request(), c.top, c.needs(ctx, online))
}

// request names the change's PR.
func (c checkoutChange) request() string {
	in := c.state.Integration
	switch {
	case in == nil:
		return "no PR yet"
	case in.Target.Forge == nil:
		return "merges into the local " + strings.TrimPrefix(in.Target.BaseRef, "refs/heads/")
	case in.Request == nil:
		return "no PR yet for " + in.Target.Forge.Project
	case in.Target.Kind == "gitlab":
		return "MR !" + in.Request.Number + " of " + in.Target.Forge.Project
	}
	return "PR #" + in.Request.Number + " of " + in.Target.Forge.Project
}

// unfinished says what the merge queue could not finish for the change once it
// had merged, or returns "".
func (c checkoutChange) unfinished() string {
	for _, end := range c.queue.Closing {
		if end.Change != c.state.Change {
			continue
		}
		if end.Why == "" {
			return "mulix queue run, which archives it: it merged"
		}
		return "mulix queue run, which does what is missing: " + end.Why
	}
	return ""
}

// queued says where the change is with the merge queue, or returns "" in a
// project without one.
func (c checkoutChange) queued(policy quality.Policy) string {
	id := c.state.Change
	if i := c.queue.Position(id); i > 0 {
		if b := c.queue.Running; b != nil && slices.Contains(b.Changes, id) {
			return fmt.Sprintf("nothing: its batch %s is being tested since %s", b.Commit, b.Started.Local().Format("15:04"))
		}
		return fmt.Sprintf("mulix queue run: it waits in the merge queue, position %d of %d", i, len(c.queue.Entries))
	}
	for _, left := range c.queue.Left {
		if left.Change == id {
			return "another mulix queue add once that is settled: it left the merge queue: " + left.Reason
		}
	}
	if policy.Queue {
		return "the human's approval and mulix queue add"
	}
	return ""
}

func (c checkoutChange) needs(ctx context.Context, online bool) string {
	s, in := c.state, c.state.Integration
	if why := c.unfinished(); why != "" {
		return why
	}
	if s.Archived {
		return "only its cleanup: mulix tracker close if its Issues are open, then mulix cleanup --change " + s.Change
	}
	if in == nil || in.Candidate == nil {
		return "mulix integration prepare, then its PR and the human's merge"
	}
	if in.Target.Forge != nil && in.Request == nil {
		return "its PR, recorded with mulix integration link, and the human's merge"
	}
	var owed []string
	for _, o := range unpaidSuites(s) {
		owed = append(owed, "owed suite "+o.Suite)
	}
	merged, mergedAt, why := c.mergeResult(ctx, online)
	policy, err := quality.LoadPolicy(c.root)
	if why == waitsForMerge || why == waitsForMergeHere {
		if place := c.queued(policy); place != "" {
			why = place
		}
	}
	if why != "" {
		return strings.Join(append([]string{why}, owed...), ", then ")
	}
	var left []string
	if err != nil {
		return "a quality policy that loads: " + err.Error()
	}
	if queued, err := mergedUnderQueue(ctx, c.root, policy, merged); err == nil && queued {
		return fmt.Sprintf("mulix queue run, which tests and archives what merged past the queue: it merged as %s", merged)
	}
	if _, err := gitread.Commit(ctx, c.root, merged); err != nil {
		left = append(left, "git fetch, to compare what merged with what was tested")
	} else if backstopLeft(ctx, c.root, s, policy, merged, mergedAt, online) {
		left = append(left, "the full backstop (mulix regression run)")
	}
	left = append(append(left, owed...), "mulix state transition archived")
	return fmt.Sprintf("closing, since it merged as %s: %s", merged, strings.Join(left, ", "))
}

// What a change that has not merged waits for, online and offline.
const (
	waitsForMerge     = "the human's merge"
	waitsForMergeHere = "the human's merge, as far as this clone knows"
)

// mergeResult finds the commit the change merged as, or says what it waits
// for. Offline a squash or a rebase merge does not show.
func (c checkoutChange) mergeResult(ctx context.Context, online bool) (merged string, mergedAt time.Time, waiting string) {
	in := c.state.Integration
	if in.Target.Forge == nil {
		merged, err := in.IntegratedLocalResult(ctx, c.root)
		if err != nil {
			return "", mergedAt, "the merge, which is the human's decision (" + err.Error() + ")"
		}
		return merged, mergedAt, ""
	}
	if online {
		ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		r, err := in.ReadRequest(ctx, in.Request.Number)
		switch {
		case err != nil:
			return "", mergedAt, "a look at its PR, which mulix could not read: " + strings.Join(strings.Fields(err.Error()), " ")
		case r.State == "merged":
			return r.ResultOID, r.MergedAt, ""
		case r.State == "closed":
			return "", mergedAt, "a decision: its PR was closed without merging"
		}
		return "", mergedAt, waitsForMerge
	}
	refs, _ := gitread.Refs(ctx, c.root, in.Target.BaseRef, "refs/remotes/*/"+strings.TrimPrefix(in.Target.BaseRef, "refs/heads/"))
	for _, ref := range refs {
		if merged, err := gitread.EnteredAt(ctx, c.root, in.Candidate.OID, ref.OID); err == nil {
			return merged, mergedAt, ""
		}
	}
	return "", mergedAt, waitsForMergeHere
}

// backstopLeft reports whether the change still lacks its full backstop.
// Offline it cannot see the regression workflow's runs.
func backstopLeft(ctx context.Context, root string, s flow.State, policy quality.Policy, merged string, mergedAt time.Time, online bool) bool {
	reg := policy.Regression
	if quality.FinalRunGap(ctx, s.QualityProject(root), policy, s.FinalRun, merged) == "" && (reg == nil || len(owedByFinalRun(s)) == 0) {
		return false
	}
	if r, _, _, err := coveringBackstop(ctx, root, s, policy, merged); err == nil && r != nil {
		return false
	}
	if online && reg != nil && reg.Workflow != "" {
		evidence, _ := workflowBackstop(ctx, s, reg.Workflow, merged, mergedAt)
		return evidence == nil
	}
	return true
}
