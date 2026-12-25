package cliutil

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/gitread"
	"github.com/z-fenix/mulix-coding/internal/gitwrite"
	"github.com/z-fenix/mulix-coding/internal/integration"
	"github.com/z-fenix/mulix-coding/internal/lockfile"
	"github.com/z-fenix/mulix-coding/internal/quality"
	"github.com/z-fenix/mulix-coding/internal/queue"
	"github.com/z-fenix/mulix-coding/internal/sessionctx"
	"github.com/z-fenix/mulix-coding/internal/state"
	"github.com/z-fenix/mulix-coding/internal/tracker"
)

// newQueueCmd is the merge queue (合入队列, ADR 0020) of a project whose
// quality policy says queue: true.
func newQueueCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "queue", Short: "Merge changes that are ready in batches, each tested as a whole before it is pushed"}
	cmd.AddCommand(newQueueAddCmd(), newQueueRemoveCmd(), newQueueRunCmd(), newQueueWaiveCmd())
	return cmd
}

func newQueueAddCmd() *cobra.Command {
	var change, approved string
	cmd := &cobra.Command{
		Use: "add", Short: "Put a change that is ready to merge into the merge queue",
		Long: `Put the change into the project's merge queue on this machine. It has to be in
its archive phase, with a review and a final run that still hold, its prepared
candidate (mulix integration prepare), its linked PR (mulix integration link)
and an approval of the merge. The command names everything that is missing.

The approval is the constitution's standing one, the section
"` + quality.StandingApprovalHeadings[0] + `" or "` + quality.StandingApprovalHeadings[1] + `" as it is on the target branch, or a human's own
for this very candidate. A change needs its own when it touches a path that the
quality policy calls sensitive or what the project is judged by, passed on a
waived failure or holds a provisional ruling; mulix integration prepare lists
the reasons. --approved records the human's own words. Only a human approves a
merge.`,
		Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
			store, r, err := resolveCommandContext(cmd, change, sessionctx.Mutate)
			if err != nil {
				return err
			}
			if err := requireChange(r); err != nil {
				return err
			}
			return addToQueue(cmd, store.Root(), r.Change, approved)
		},
	}
	cmd.Flags().StringVar(&change, "change", "", "change id (must match effective session context)")
	cmd.Flags().StringVar(&approved, "approved", "", "the words with which the human approved the merge of this candidate")
	return cmd
}

func addToQueue(cmd *cobra.Command, root, change, approved string) error {
	ctx := cmd.Context()
	s, err := state.Load(root, change)
	if err != nil {
		return err
	}
	if err := requireIntegrationPhase(s); err != nil {
		return fmt.Errorf("only a change in its archive phase, unarchived, can join the merge queue; this one is in %s", s.Phase)
	}
	t, err := findQueueTarget(cmd, root)
	if err != nil {
		return err
	}
	store, err := queue.Open(ctx, root)
	if err != nil {
		return err
	}
	q, err := store.Load()
	if err != nil {
		return err
	}
	c := checkoutChange{state: s, top: root, root: root}
	missing, err := t.missing(ctx, c, q)
	if err != nil {
		return err
	}
	in := s.Integration
	var a approval
	if in != nil && in.Candidate != nil {
		if a, err = t.findApproval(ctx, root, s, approved); err != nil {
			return err
		}
	} else {
		a.why = "an approval of the merge, once there is a candidate"
	}
	if a.why != "" {
		missing = append(missing, a.why)
	}
	within, err := t.within(ctx, c)
	if err != nil {
		return err
	}
	joins := len(missing) == 0
	// What the refusal lists for the human counts as listed the next time.
	if joins && a.given != in.Approval || len(a.fresh) > 0 {
		if _, err := state.Update(ctx, root, change, func(now *flow.State) error {
			if now.Integration == nil || now.Integration.Candidate == nil || *now.Integration.Candidate != *in.Candidate {
				return fmt.Errorf("the change's candidate moved while it was checked; run mulix queue add again")
			}
			updated := *now.Integration
			updated.ApprovalReasons = a.reasons
			if joins {
				updated.Approval = a.given
			}
			now.Integration = &updated
			return nil
		}, nil); err != nil {
			return err
		}
	}
	if !joins {
		return fmt.Errorf("change %s cannot join the merge queue yet:\n- %s", change, strings.Join(missing, "\n- "))
	}
	position := 0
	err = store.Update(ctx, func(q *queue.Queue) error {
		e := queue.Entry{Change: change, Root: root, Candidate: in.Candidate.OID, Request: in.Request.Number, Added: time.Now().UTC(), Contains: within}
		if i := q.Position(change); i > 0 && q.Entries[i-1].Same(e) {
			position = i
			return nil
		}
		if beingMerged(ctx, store, q, change) {
			return fmt.Errorf("change %s is being merged right now", change)
		}
		q.Add(e)
		position = len(q.Entries)
		return nil
	})
	if err != nil {
		return err
	}
	fmt.Printf("Change %s waits in the merge queue of %s, position %d: candidate %s, PR #%s.\n", change, t.policy.Base, position, in.Candidate.OID, in.Request.Number)
	if a.given.By == integration.ApprovedByConstitution {
		fmt.Printf("Approved by the constitution's standing approval: %s\n", oneLine(a.given.Words))
	}
	if q.Running != nil && store.Live(ctx) {
		fmt.Println("A batch is running; this change goes with the next one.")
	} else {
		fmt.Println("mulix queue run tests and merges what waits.")
	}
	return nil
}

func newQueueRemoveCmd() *cobra.Command {
	var change, reason string
	cmd := &cobra.Command{Use: "remove", Short: "Take a change out of the merge queue, also while its batch is tested", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		root, r, err := resolveCommandContext(cmd, change, sessionctx.Mutate)
		if err != nil {
			return err
		}
		if err := requireChange(r); err != nil {
			return err
		}
		why := "it was taken out"
		if reason = strings.TrimSpace(reason); reason != "" {
			why += ": " + reason
		}
		left, err := withdraw(cmd.Context(), root.Root(), r.Change, why)
		if err == nil && !left {
			err = fmt.Errorf("change %s does not wait in the merge queue", r.Change)
		}
		return err
	}}
	cmd.Flags().StringVar(&change, "change", "", "change id (must match effective session context)")
	cmd.Flags().StringVar(&reason, "reason", "", "why, for mulix status")
	return cmd
}

// withdraw takes a change out of the queue, if it waits there, before anything
// is done to it that the queue does not expect, and prints who left. It refuses
// when the change is on its way to the target branch or there already.
func withdraw(ctx context.Context, root, change, why string) (bool, error) {
	store, err := queue.Open(ctx, root)
	if err != nil {
		return false, nil // no repository, so no queue
	}
	q, err := store.Load()
	i := q.Position(change)
	if err != nil || i == 0 {
		return false, err
	}
	e := q.Entries[i-1]
	policy, err := quality.LoadPolicy(root)
	if err != nil {
		// Whoever is editing the policy may take the change out all the same.
		if policy, err = quality.PolicyAt(ctx, root, "HEAD"); err != nil {
			return false, err
		}
	}
	if b := q.Running; b != nil && b.Pushing && slices.Contains(b.Changes, change) && !store.Live(ctx) {
		// A run died while it pushed.
		b, err := findQueueBranch(ctx, root, policy)
		if err != nil {
			return false, err
		}
		if err := gitwrite.Fetch(ctx, root, b.remote, b.branch); err != nil {
			return false, fmt.Errorf("a batch with change %s was being pushed when its run ended, and whether it arrived cannot be seen: %w", change, err)
		}
		tip, err := gitread.Commit(ctx, root, b.ref)
		if err != nil {
			return false, err
		}
		if merged, err := gitread.IsAncestor(ctx, root, e.Candidate, tip); err != nil {
			return false, err
		} else if merged {
			return false, fmt.Errorf("change %s has merged; mulix queue run archives it", change)
		}
	}
	lines, err := leaveQueue(ctx, store, root, policy.Base, e, why)
	for _, line := range lines {
		fmt.Println(line)
	}
	return len(lines) > 0, err
}

// beingMerged reports whether a run that is alive has begun to push the change.
func beingMerged(ctx context.Context, store *queue.Store, q *queue.Queue, change string) bool {
	b := q.Running
	return b != nil && b.Pushing && slices.Contains(b.Changes, change) && store.Live(ctx)
}

// leaveQueue takes an entry out of the queue, with every change that waits and
// contains its commits, and says so in lines. It does nothing when the entry is
// gone, or another one of the same change has taken its place. base is the
// target branch, by the name it has in this clone.
func leaveQueue(ctx context.Context, store *queue.Store, root, base string, leaving queue.Entry, reason string) ([]string, error) {
	change := leaving.Change
	q, err := store.Load()
	if err != nil {
		return nil, err
	}
	tip, err := gitread.Commit(ctx, root, base)
	if err != nil {
		return nil, err
	}
	// Reading Git for the dependents takes a while: not under the lock.
	reasons := map[string]string{change: reason}
	order := []string{change}
	open := openChanges(ctx, root)
	candidates := map[string]string{change: leaving.Candidate}
	for i := 0; i < len(order); i++ {
		for _, e := range q.Entries {
			if _, known := reasons[e.Change]; known {
				continue
			}
			needs, err := changesWithin(ctx, root, tip, e.Candidate, e.Change, open)
			if err != nil {
				return nil, err
			}
			// The state of the one that leaves may be gone.
			whole, err := gitread.IsAncestor(ctx, root, candidates[order[i]], e.Candidate)
			if err != nil {
				return nil, err
			}
			if whole || slices.Contains(needs, order[i]) || slices.Contains(e.Contains, order[i]) {
				reasons[e.Change] = fmt.Sprintf("it contains commits of %s, which left the queue; it can join again once that change waits or has merged", order[i])
				order = append(order, e.Change)
				candidates[e.Change] = e.Candidate
			}
		}
	}
	var lines []string
	err = store.Update(ctx, func(q *queue.Queue) error {
		if i := q.Position(change); i == 0 || !q.Entries[i-1].Same(leaving) {
			return nil
		}
		if beingMerged(ctx, store, q, change) {
			return fmt.Errorf("change %s is being merged right now: every test passed and the batch is on its way to the target branch", change)
		}
		for _, id := range order {
			if q.Position(id) > 0 {
				q.Leave(id, reasons[id], time.Now().UTC())
				lines = append(lines, fmt.Sprintf("Change %s left the merge queue: %s", id, reasons[id]))
			}
		}
		return nil
	})
	return lines, err
}

// openChanges are the changes in every checkout that are not archived.
func openChanges(ctx context.Context, root string) []checkoutChange {
	return slices.DeleteFunc(changesEverywhere(ctx, root, func(string, []byte) bool { return true }), func(c checkoutChange) bool { return c.state.Archived })
}

// changesWithin are the open changes whose commits candidate, the commit of
// change, would bring into the target branch at tip along with its own.
func changesWithin(ctx context.Context, root, tip, candidate, change string, open []checkoutChange) ([]string, error) {
	i := slices.IndexFunc(open, func(c checkoutChange) bool { return c.state.Change == change })
	if i < 0 {
		return nil, nil
	}
	own := open[i].state
	unmerged := func(from ...string) (map[string]bool, error) {
		out, err := gitread.Output(ctx, root, append([]string{"rev-list", "--ignore-missing", "^" + tip}, from...)...)
		commits := map[string]bool{}
		for commit := range strings.FieldsSeq(string(out)) {
			commits[commit] = true
		}
		return commits, err
	}
	mine, err := unmerged(candidate)
	if err != nil || len(mine) == 0 {
		return nil, err
	}
	var within []string
	for _, c := range open {
		other := c.state
		if other.Change == change || slices.Contains(within, other.Change) {
			continue
		}
		of := commitsOf(ctx, root, other)
		if len(of) == 0 {
			continue
		}
		theirs, err := unmerged(of...)
		if err != nil {
			return nil, err
		}
		shared := 0
		for commit := range theirs {
			if mine[commit] {
				shared++
			}
		}
		if shared > 0 && ownsShared(other, own, mine, theirs, shared) {
			within = append(within, other.Change)
		}
	}
	return within, nil
}

// commitsOf are the commits a change's state names as its own, and the tip of
// its branch.
func commitsOf(ctx context.Context, root string, s flow.State) []string {
	var out []string
	if s.Integration != nil && s.Integration.Candidate != nil {
		out = append(out, s.Integration.Candidate.OID)
	}
	for _, commit := range s.TaskCommits {
		out = append(out, commit)
	}
	if s.Branch != "" {
		if tip, err := gitread.BranchTip(ctx, root, "refs/heads/"+s.Branch); err == nil {
			out = append(out, tip)
		}
	}
	return out
}

// ownsShared decides whose commits two changes share: those of the one that
// finished a task with one of them, else of the one that the other contains
// whole, else of the older one.
func ownsShared(other, own flow.State, mine, theirs map[string]bool, shared int) bool {
	finished := func(s flow.State, in map[string]bool) bool {
		for _, commit := range s.TaskCommits {
			if in[commit] {
				return true
			}
		}
		return false
	}
	if a, b := finished(other, mine), finished(own, theirs); a != b {
		return a
	}
	if a, b := shared == len(theirs), shared == len(mine); a != b {
		return a
	}
	return other.CreatedAt.Before(own.CreatedAt)
}

// queueTarget is the branch the queue pushes to, as it is on the forge now.
type queueTarget struct {
	queueBranch
	tip string
	// policy is the quality policy as the target branch has it, with the base
	// that this checkout's names.
	policy quality.Policy
}

func findQueueTarget(cmd *cobra.Command, root string) (queueTarget, error) {
	var t queueTarget
	ctx := cmd.Context()
	here, err := quality.LoadPolicy(root)
	if err != nil {
		return t, err
	}
	if t.queueBranch, err = findQueueBranch(ctx, root, here); err != nil {
		return t, err
	}
	return t, t.fetch(ctx, root, here.Base)
}

// noAnswer is the error of a forge that could not be asked, which says nothing
// about the project or a change.
type noAnswer struct{ error }

func (e noAnswer) Unwrap() error { return e.error }

// fetch takes in the target branch as it is on the forge now, which base names.
func (t *queueTarget) fetch(ctx context.Context, root, base string) error {
	if err := gitwrite.Fetch(ctx, root, t.remote, t.branch); err != nil {
		return noAnswer{fmt.Errorf("the target branch could not be fetched: %w", err)}
	}
	if err := t.read(ctx, root, base); err != nil {
		return err
	}
	if !t.policy.Queue {
		return fmt.Errorf("%s on %s does not say queue: true, so the project has no merge queue: a human merges the PR", quality.PolicyPath, base)
	}
	return nil
}

// queueHere is the target branch as this clone knows it, or nil when that has
// no merge queue. What decides is the target branch and not policy, which is the
// checkout's: that may be older, or be what brings the queue.
func queueHere(ctx context.Context, root string, policy quality.Policy) (*queueTarget, error) {
	var t queueTarget
	var err error
	if policy.Base != "" {
		if t.queueBranch, err = findQueueBranch(ctx, root, policy); err == nil {
			err = t.read(ctx, root, policy.Base)
		}
	}
	if err != nil && policy.Queue {
		return nil, err
	}
	if err != nil || !t.policy.Queue {
		return nil, nil
	}
	return &t, nil
}

// read takes in the target branch as this clone knows it, which base names.
func (t *queueTarget) read(ctx context.Context, root, base string) error {
	var err error
	if t.tip, err = gitread.Commit(ctx, root, t.ref); err != nil {
		return err
	}
	t.policy, err = quality.PolicyAt(ctx, root, t.tip)
	t.policy.Base = base
	return err
}

// missing names all that keeps the change from the queue, but the approval.
func (t queueTarget) missing(ctx context.Context, c checkoutChange, q queue.Queue) ([]string, error) {
	s, in := c.state, c.state.Integration
	if in == nil || in.Candidate == nil {
		out := []string{"its candidate: run mulix integration prepare", "its PR, recorded with mulix integration link"}
		if _, err := verifiedCommit(ctx, c.root, s); err != nil {
			out = append([]string{"a review and a final run that hold: " + err.Error()}, out...)
		}
		return out, nil
	}
	var out []string
	if err := checkQueueTarget(ctx, c.root, t.policy, in.Target); err != nil {
		out = append(out, err.Error())
	}
	if why := heldEvidence(ctx, c.root, s); why != "" {
		out = append(out, why)
	}
	if err := requireCommittedRecord(ctx, c.root, s); err != nil {
		out = append(out, err.Error())
	}
	if merged, err := gitread.IsAncestor(ctx, c.root, in.Candidate.OID, t.tip); err != nil {
		return nil, err
	} else if merged {
		return []string{fmt.Sprintf("nothing: its candidate %s is on %s already. mulix queue run takes it along, tests it there and archives it", in.Candidate.OID, t.policy.Base)}, nil
	}
	if in.Request == nil {
		out = append(out, "its PR, recorded with mulix integration link")
	} else if in.Target.Forge != nil {
		why, err := t.openRequest(ctx, in, in.Request.Number)
		if err != nil {
			return nil, err
		}
		if why != "" {
			out = append(out, why)
		}
	}
	within, err := t.within(ctx, c)
	if err != nil {
		return nil, err
	}
	for _, id := range within {
		if q.Position(id) == 0 {
			out = append(out, fmt.Sprintf("change %s first: this one contains commits of it, and it does not wait in the queue", id))
		}
	}
	return out, nil
}

// within are the open changes whose commits the change would bring along.
func (t queueTarget) within(ctx context.Context, c checkoutChange) ([]string, error) {
	if in := c.state.Integration; in != nil && in.Candidate != nil {
		return changesWithin(ctx, c.root, t.tip, in.Candidate.OID, c.state.Change, openChanges(ctx, c.root))
	}
	return nil, nil
}

// heldEvidence says why the change's review and final run do not cover the
// prepared candidate any more, or returns "".
func heldEvidence(ctx context.Context, root string, s flow.State) string {
	r, err := verifiedCommit(ctx, root, s)
	if err != nil {
		return "a review and a final run that hold: " + err.Error()
	}
	c, now := s.Integration.Candidate, r.Snapshot
	head, err := gitread.Commit(ctx, root, "HEAD")
	if err != nil {
		return err.Error()
	}
	if head != c.OID || now.Project != c.Checkout || now.Contract != c.Contract || now.Tests != c.Tests || now.Karate != c.Karate {
		return fmt.Sprintf("a candidate that is current: %s was prepared, but the branch is at %s by now; run mulix integration prepare again, push the branch and link the PR", c.OID, head)
	}
	return ""
}

// openRequest says why the change's PR cannot merge as it is, or returns "".
// The error is the forge's silence, which says nothing about the change.
func (t queueTarget) openRequest(ctx context.Context, in *integration.State, number string) (string, error) {
	r, err := (tracker.Client{}).ReadIntegrationRequest(ctx, *in.Target.Forge, number)
	if err != nil {
		return "", noAnswer{fmt.Errorf("PR #%s could not be read: %w", number, err)}
	}
	switch {
	case r.State != "open":
		return fmt.Sprintf("an open PR: #%s is %s", number, r.State), nil
	case r.Base != t.branch:
		return fmt.Sprintf("a PR into %s: #%s goes into %s", t.branch, number, r.Base), nil
	case r.HeadOID != in.Candidate.OID:
		return fmt.Sprintf("a PR at the candidate %s: #%s is at %s; push the branch, or prepare it again", in.Candidate.OID, number, r.HeadOID), nil
	}
	return "", nil
}

func newQueueRunCmd() *cobra.Command {
	var place string
	cmd := &cobra.Command{
		Use: "run", Short: "Test and merge what waits in the merge queue, batch after batch, until it is empty",
		Long: `Merge every change that waits into the newest commit of the target branch, in a
worktree of the queue's own, and run every test of every suite on the result.
When all pass and every change still holds, push that very commit to the target
branch, archive the changes and close their Issues. Then take what came since.

Changes that merged without the queue go along: they are archived once a batch
has run and passed their tests. A run that was interrupted is simply repeated:
what was pushed is only closed, and what was not is tested again.

The suites run on this machine, or at a place that quality.yaml names, with
--place. mulix never goes to another one by itself. Another run of the same
queue is waited for.`,
		Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
			sessions, err := sessionctx.Open(".")
			if err != nil {
				return err
			}
			if err := requireCLIContract(sessions.Root(), os.Stderr); err != nil {
				return err
			}
			return runQueue(cmd, sessions.Root(), place)
		},
	}
	cmd.Flags().StringVar(&place, "place", "", "where to run the suites: a place of quality.yaml (default: this machine)")
	return cmd
}

// queueReads is how long each read of Git may take in a run of the queue: one
// that gave up as early as other commands do would throw a full run away on a
// busy machine. Tests shorten it.
var queueReads = 10 * time.Minute

func runQueue(cmd *cobra.Command, root, place string) (err error) {
	ctx, done := gitread.Patient(cmd.Context(), queueReads)
	defer done()
	defer func() {
		if slow := context.Cause(ctx); errors.Is(slow, gitread.ErrTooSlow) {
			err = fmt.Errorf("the queue stops, and no change left: %w; run mulix queue run again when the machine is less busy", slow)
		}
	}()
	store, err := queue.Open(ctx, root)
	if err != nil {
		return err
	}
	r := queueRun{cmd: cmd, place: place, store: store, log: cmd.ErrOrStderr(), tried: map[string]bool{}}
	if err := r.settleIn(ctx, root); err != nil {
		return err
	}
	if here, err := os.Getwd(); err == nil && os.Chdir(r.root) == nil {
		defer func() { _ = os.Chdir(here) }()
	}
	holder := fmt.Sprintf("mulix queue run in %s (pid %d, since %s)", root, os.Getpid(), time.Now().UTC().Format(time.RFC3339))
	lock, err := lockfile.AcquireMachine(ctx, store.RunKey(), holder, func(current string) {
		fmt.Fprintf(cmd.ErrOrStderr(), "waiting for this project's merge queue, run by %s; Ctrl-C stops waiting\n", current)
	})
	if errors.Is(err, lockfile.ErrUnsupported) {
		return fmt.Errorf("the merge queue needs file locks, which this platform does not have")
	}
	if err != nil {
		return fmt.Errorf("the merge queue's lock: %w", err)
	}
	defer func() { _ = lock.Release() }()
	return r.all(ctx)
}

// say prints a line of the run's own result.
func say(out io.Writer, format string, args ...any) { fmt.Fprintf(out, format+"\n", args...) }
