package cliutil

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/spf13/cobra"
	"github.com/z-fenix/mulix-coding/internal/fileutil"
	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/guard"
	"github.com/z-fenix/mulix-coding/internal/layout"
	"github.com/z-fenix/mulix-coding/internal/lockfile"
	"github.com/z-fenix/mulix-coding/internal/quality"
	"github.com/z-fenix/mulix-coding/internal/sessionctx"
	"github.com/z-fenix/mulix-coding/internal/state"
	"github.com/z-fenix/mulix-coding/internal/tracker"
)

func newTrackerCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "tracker", Short: "Publish, synchronize and close the change's Issues"}
	cmd.AddCommand(newTrackerPublishCmd(), newTrackerSnapshotCmd(false), newTrackerSnapshotCmd(true), newTrackerCloseCmd())
	return cmd
}

func newTrackerPublishCmd() *cobra.Command {
	var change string
	var dryRun bool
	cmd := &cobra.Command{
		Use: "publish", Short: "Publish the confirmed spec and tasks as Issues, blockers first",
		Long: "In tasks, publish exactly what the human confirmed with mulix approve: the spec Issue, then each task's in dependency order, then their links. " +
			"After an amendment it publishes the new tasks, reopens the Issue of a task to be built again and closes the retired ones as not planned. " +
			"Run it again after a failure: it reconciles a creation left pending, never repeats one, and writes only what is missing. " +
			"--dry-run previews without writing.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return withTrackerChange(cmd, change, dryRun, func(root string, s flow.State) error {
				if dryRun {
					return previewPublication(cmd.Context(), cmd.OutOrStdout(), root, s)
				}
				return publishDelivery(cmd.Context(), cmd.OutOrStdout(), root, s, state.SaveTrackerCheckpoint)
			})
		},
	}
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "show the complete publication plan without writing")
	cmd.Flags().StringVar(&change, "change", "", "change ID (defaults to effective session context)")
	return cmd
}

func withTrackerChange(cmd *cobra.Command, change string, readOnly bool, use func(string, flow.State) error) error {
	access := sessionctx.Mutate
	if readOnly {
		access = sessionctx.InspectReadOnly
	}
	return withRemoteChange(cmd, change, access, func(root string, s flow.State) error {
		if !readOnly && s.Archived {
			return fmt.Errorf("archived changes cannot be published or synchronized")
		}
		return use(root, s)
	})
}

func withRemoteChange(cmd *cobra.Command, change string, access sessionctx.Access, use func(string, flow.State) error) error {
	store, r, err := resolveCommandContext(cmd, change, access)
	if err != nil {
		return err
	}
	if err := requireChange(r); err != nil {
		return err
	}
	root := store.Root()
	check := func(s flow.State) error {
		if s.Change != r.Change || s.Tracker == nil || s.Tracker.Target.Kind == "markdown" {
			return fmt.Errorf("tracker commands require a change with a pinned remote tracker")
		}
		return use(root, s)
	}
	if access == sessionctx.InspectReadOnly {
		return check(*r.State)
	}
	// Publication, snapshot writes, and closure share the owning change
	// lock. Do not reenter it through state.Update or a CLI child process.
	return lockfile.With(cmd.Context(), root, lockfile.ChangeKey(r.Change), func() error {
		if _, err := fileutil.ControlPath(root, layout.ChangeRuntimePath(r.Change, layout.StateFile), false); err != nil {
			return err
		}
		s, err := state.Load(root, r.Change)
		if err != nil {
			return err
		}
		return check(s)
	})
}

func trackerToken(operation string, v any) (string, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(append([]byte("mulix/tracker/v1/"+operation+"\x00"), data...))), nil
}

func printTrackerTarget(w io.Writer, target tracker.Target, change string) {
	fmt.Fprintf(w, "Tracker: %s %s/%s (project ID %s)\nChange: %s\n", target.Kind, target.Host, target.Project, target.ProjectID, change)
}

func showTrackerBody(w io.Writer, heading, body string) {
	fmt.Fprintln(w, heading+":")
	for line := range strings.SplitSeq(tracker.NormalizeBody(body), "\n") {
		// Remote text is data, not terminal control sequences or token lines.
		var safe strings.Builder
		safe.WriteString("  ")
		for _, r := range line {
			if r != '\t' && (unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp)) {
				safe.WriteString(strconv.QuoteRuneToASCII(r))
			} else {
				safe.WriteRune(r)
			}
		}
		fmt.Fprintln(w, safe.String())
	}
}

type publicationDraft struct {
	Slot     int
	Path     string
	Digest   string
	Markdown string `json:"-"`
	// Blockers are the task IDs the draft's Blocked by section names.
	Blockers []int `json:"-"`
}

// publicationPlan is what publishing still has to write. Create is in
// dependency order: the spec, then each task after the tasks that block it.
type publicationPlan struct {
	Target      tracker.Target
	Spec        publicationDraft
	Create      []publicationDraft
	Links       []publicationLink
	Reopen      []publicationReopening
	Retirements []publicationRetirement
}

func (p publicationPlan) empty() bool {
	return len(p.Create) == 0 && len(p.Links) == 0 && len(p.Reopen) == 0 && len(p.Retirements) == 0
}

// publicationReopening opens the closed Issue of a task that has to be built:
// an amendment opened the task again after its Issue closed (ADR 0019).
type publicationReopening struct {
	Slot  int
	Issue tracker.Issue
}

// publicationLink is one native relationship a publication records after
// its Issues are bound: the task under the spec (Blocker 0), or the task
// blocked by another task.
type publicationLink struct {
	Slot    int
	Blocker int
}

// publicationRetirement closes a retired task's Issue as not planned, after
// a marked comment naming the tasks that supersede it (ADR 0009). Comment is
// false once a rerun finds that comment already posted. An Issue already closed,
// as a finished task's is, only gets the comment.
type publicationRetirement struct {
	Slot         int
	Issue        tracker.Issue
	Reason       string
	Replacements []int
	Comment      bool
}

func boundIssue(b tracker.ChangeBinding, slot int) tracker.Issue {
	m := b.Issues[slot]
	return tracker.Issue{ID: m.ID, Number: m.Number, NodeID: m.NodeID}
}

// plannedLinks lists the sub-issue and blocked-by links the active task
// cards call for and the tracker does not record yet. Unpublished tasks have
// none, so all of theirs are planned; links happen after every create.
func plannedLinks(ctx context.Context, c tracker.Client, b tracker.ChangeBinding, drafts []publicationDraft) ([]publicationLink, error) {
	active := map[int]bool{}
	for _, d := range drafts {
		active[d.Slot] = true
	}
	var parent *tracker.Links
	var out []publicationLink
	for _, d := range drafts {
		blockers := d.Blockers
		for _, id := range blockers {
			if !active[id] {
				return nil, fmt.Errorf("Task %d is blocked by Task %d, which is not an active task", d.Slot, id)
			}
		}
		var existing tracker.Links
		if b.Issues[d.Slot].Published() {
			if parent == nil {
				links, err := c.Links(ctx, b.Target, boundIssue(b, 0))
				if err != nil {
					return nil, err
				}
				parent = &links
			}
			var err error
			if existing, err = c.Links(ctx, b.Target, boundIssue(b, d.Slot)); err != nil {
				return nil, err
			}
		}
		if !linked(b, parent, d.Slot, true) {
			out = append(out, publicationLink{Slot: d.Slot})
		}
		for _, id := range blockers {
			if !b.Issues[d.Slot].Published() || !linked(b, &existing, id, false) {
				out = append(out, publicationLink{Slot: d.Slot, Blocker: id})
			}
		}
	}
	return out, nil
}

func linked(b tracker.ChangeBinding, links *tracker.Links, slot int, child bool) bool {
	if links == nil || !b.Issues[slot].Published() {
		return false
	}
	id, err := tracker.LinkID(b.Target, boundIssue(b, slot))
	if err != nil {
		return false
	}
	if child {
		return links.Children[id]
	}
	return links.Blockers[id]
}

func describeLink(l publicationLink) string {
	if l.Blocker == 0 {
		return tracker.SlotName(l.Slot) + " under spec"
	}
	return tracker.SlotName(l.Slot) + " blocked by " + tracker.SlotName(l.Blocker)
}

// readPublicationDrafts reads the spec and the task cards, blockers first.
func readPublicationDrafts(root string, s flow.State) (spec publicationDraft, tasks []publicationDraft, err error) {
	if err := guard.CheckAmendment(root, s); err != nil {
		return spec, nil, err
	}
	p := s.QualityProject(root)
	draft := func(slot int, path string, md []byte) (publicationDraft, error) {
		if !utf8.Valid(md) || strings.TrimSpace(string(md)) == "" {
			return publicationDraft{}, fmt.Errorf("%s draft needs nonempty UTF-8 Markdown", tracker.SlotName(slot))
		}
		return publicationDraft{Slot: slot, Path: path, Digest: tracker.BodyDigest(string(md)), Markdown: string(md)}, nil
	}
	md, err := quality.ReadProjectFile(root, p.SpecPath)
	if err != nil {
		return spec, nil, err
	}
	if spec, err = draft(0, p.SpecPath, md); err != nil {
		return spec, nil, err
	}
	docs, err := quality.ReadTaskDocuments(p)
	if err != nil {
		return spec, nil, err
	}
	for _, doc := range quality.BlockersFirst(docs) {
		d, err := draft(doc.Number, doc.Path, doc.Markdown)
		if err != nil {
			return spec, nil, err
		}
		d.Blockers = doc.Blockers
		tasks = append(tasks, d)
	}
	return spec, tasks, nil
}

// publicationPrefix is what mulix adds in front of a published body: the
// binding marker and, for a task, the generated Parent section naming the
// spec Issue by its title and number (ADR 0009).
func publicationPrefix(b tracker.ChangeBinding, slot int) string {
	prefix := b.Marker(slot) + "\n\n"
	if slot != 0 {
		// Both providers render #N as an Issue link within the same project.
		// A native reference also works for self-hosted web URLs with prefixes.
		parent := "#" + b.Issues[0].Number
		if title, _, _, ok := quality.SplitTitle(b.Issues[0].Baseline); ok {
			parent = title + " " + parent
		}
		prefix += "## " + quality.ParentSection + "\n\n" + parent + "\n\n"
	}
	return prefix
}

// draftPart is the part of a published body the local file holds: everything
// after the marker and the Parent section mulix adds when publishing.
func draftPart(b tracker.ChangeBinding, slot int, body string) string {
	marker, rest, ok := strings.Cut(body, "\n")
	if !ok || strings.TrimSuffix(marker, "\r") != b.Marker(slot) {
		return body
	}
	rest = strings.TrimLeft(rest, "\r\n")
	if slot == 0 {
		return rest
	}
	heading, parent, _ := strings.Cut(rest, "\n")
	if strings.TrimRight(heading, " \r") != "## "+quality.ParentSection {
		return rest
	}
	if _, draft, ok := strings.Cut(parent, "\n## "); ok {
		return "## " + draft
	}
	return rest
}

// publishedDraft splits a draft into the Issue title and the part published
// as the body. A draft that opens with an H1 (ADR 0009) is titled by it;
// any other keeps the generated title and is published whole.
func publishedDraft(change string, slot int, md string) (title, header, body string) {
	if title, header, body, ok := quality.SplitTitle(md); ok {
		return title, header, body
	}
	return "Mulix " + tracker.SlotName(slot) + ": " + change, "", md
}

// localDraftHeader reads the H1 block of a slot's local draft, for
// reconciling a pending publication without re-planning it.
func localDraftHeader(root, path string) string {
	md, err := quality.ReadProjectFile(root, path)
	if err != nil {
		return ""
	}
	_, header, _, _ := quality.SplitTitle(string(md))
	return header
}

func readApprovedDraft(b tracker.ChangeBinding, slot int, issue tracker.Issue, header string) (string, error) {
	// Strip only the exact generated prefix, accepting either line ending.
	// Keep the raw original draft bytes for the accepted local baseline: the
	// H1 block went into the title, so it is restored in front.
	draft := issue.Body
	for want := range strings.SplitSeq(strings.TrimSuffix(publicationPrefix(b, slot), "\n"), "\n") {
		line, rest, ok := strings.Cut(draft, "\n")
		if !ok || strings.TrimSuffix(line, "\r") != want {
			return "", fmt.Errorf("%s Issue is missing its approved publication prefix", tracker.SlotName(slot))
		}
		draft = rest
	}
	draft = header + draft
	if tracker.BodyDigest(draft) != b.Issues[slot].DraftDigest {
		return "", fmt.Errorf("%s readback does not match the original draft digest", tracker.SlotName(slot))
	}
	return draft, nil
}

// checkPublishing refuses a change that has no Issues to publish.
func checkPublishing(s flow.State) error {
	if s.Archived {
		return fmt.Errorf("archived changes cannot be published")
	}
	if s.SingleTask {
		return fmt.Errorf("a single-task change publishes no Issue: its PR lists the acceptance criteria")
	}
	return nil
}

// pendingPublications are the slots whose creation was started and not yet
// confirmed by reading the Issue back.
func pendingPublications(s flow.State) []int {
	var pending []int
	set := s.TaskSet()
	for slot, m := range s.Tracker.Issues {
		if set.Active(slot) && !m.Published() {
			pending = append(pending, slot)
		}
	}
	slices.Sort(pending)
	return pending
}

// publishDelivery first reconciles what an earlier run left pending, then
// writes what the confirmed plan still lacks. Every step is checkpointed, so
// running it again continues where it stopped.
func publishDelivery(ctx context.Context, w io.Writer, root string, s flow.State, checkpoint func(string, flow.State) error) error {
	if err := checkPublishing(s); err != nil {
		return err
	}
	if pending := pendingPublications(s); len(pending) > 0 {
		if err := checkWorkflowTarget(ctx, tracker.Client{}, s.Tracker.Target); err != nil {
			return err
		}
		for _, slot := range pending {
			// Adopt only the content approved before the POST. A draft that
			// changed since is not a new authorization.
			if err := bindCreated(ctx, w, root, s, slot, checkpoint); err != nil {
				return err
			}
		}
		if s.Phase != flow.PhaseTasks {
			return nil
		}
	}
	if s.Phase == flow.PhaseTasks {
		if err := guard.CheckApproval(root, s); err != nil {
			return err
		}
	}
	p, err := planPublication(ctx, root, s)
	if err != nil {
		return err
	}
	if p.empty() {
		fmt.Fprintln(w, "Nothing to publish: every Issue and link of the confirmed plan exists.")
		return nil
	}
	return executePublication(ctx, w, root, s, p, checkpoint)
}

// bindCreated reads back the Issue a creation made for slot and binds it.
func bindCreated(ctx context.Context, w io.Writer, root string, s flow.State, slot int, checkpoint func(string, flow.State) error) error {
	b := s.Tracker
	m := b.Issues[slot]
	header := localDraftHeader(root, m.Path)
	issue, err := b.RecoverCreate(ctx, tracker.Client{}, slot)
	if err != nil {
		return fmt.Errorf("%s publication is pending; run mulix tracker publish again to reconcile it without another POST: %w", tracker.SlotName(slot), err)
	}
	baseline, err := readApprovedDraft(*b, slot, issue, header)
	if err != nil {
		return err
	}
	m.ID, m.Number, m.NodeID, m.Baseline, m.BodyDigest = issue.ID, issue.Number, issue.NodeID, baseline, tracker.BodyDigest(issue.Body)
	// The accepted title is the approved draft's, not what the tracker
	// shows now: a retitle before recovery reads as drift.
	m.Title, _, _ = publishedDraft(s.Change, slot, baseline)
	b.Issues[slot] = m
	if err := checkpoint(root, s); err != nil {
		return fmt.Errorf("could not durably checkpoint the verified Issue mapping; inspect the binding before proceeding: %w", err)
	}
	fmt.Fprintf(w, "Bound %s to Issue #%s (ID %s); local draft left unchanged\n", tracker.SlotName(slot), issue.Number, issue.ID)
	return nil
}

// planPublication reads the tracker and lists what the current plan still
// lacks there. It does not ask whether the human confirmed that plan.
func planPublication(ctx context.Context, root string, s flow.State) (publicationPlan, error) {
	var p publicationPlan
	if s.Phase != flow.PhaseTasks {
		return p, fmt.Errorf("Issues are published from tasks, not %s, once the human confirmed the spec and its tasks", s.Phase)
	}
	b, c := *s.Tracker, tracker.Client{}
	target, err := c.Probe(ctx, b.Target)
	if err != nil {
		return p, err
	}
	b.Target, p.Target = target, target
	var tasks []publicationDraft
	if p.Spec, tasks, err = readPublicationDrafts(root, s); err != nil {
		return p, err
	}
	drafts := append([]publicationDraft{p.Spec}, tasks...)
	for slot, m := range b.Issues {
		if s.TaskSet().Active(slot) && !slices.ContainsFunc(drafts, func(d publicationDraft) bool { return d.Slot == slot && d.Path == m.Path }) {
			return p, fmt.Errorf("%s no longer has its pinned draft path %s", tracker.SlotName(slot), m.Path)
		}
	}
	for _, d := range drafts {
		if _, exists := b.Issues[d.Slot]; exists {
			if d.Digest != tracker.BodyDigest(b.Issues[d.Slot].Baseline) {
				name := tracker.SlotName(d.Slot)
				return p, fmt.Errorf("%s was revised since Issue #%s was published: once the human confirmed it, edit that Issue to the confirmed text, below its Mulix marker and any Parent section, then run mulix tracker preview %s and apply", name, b.Issues[d.Slot].Number, name)
			}
			issue, err := b.VerifySnapshot(ctx, c, d.Slot, d.Path, []byte(d.Markdown))
			if err != nil {
				return p, err
			}
			// Before any amendment no finished task can have opened again: an
			// Issue closed then was closed by hand, and stays so.
			if _, finished := s.TaskCommits[d.Slot]; d.Slot != 0 && issue.Closed && !finished && s.LatestAmendment() != nil {
				p.Reopen = append(p.Reopen, publicationReopening{Slot: d.Slot, Issue: issue})
			}
			continue
		}
		if err := requireUnusedMarker(ctx, c, b, d.Slot); err != nil {
			return p, err
		}
		marker := b.Marker(d.Slot)
		for line := range strings.SplitSeq(tracker.NormalizeBody(d.Markdown), "\n") {
			if line == marker {
				return p, fmt.Errorf("%s draft already contains its reserved Issue marker", tracker.SlotName(d.Slot))
			}
		}
		if d.Slot != 0 && quality.HasParentSection(d.Markdown) {
			return p, fmt.Errorf("%s draft already has a Parent section; mulix generates it when publishing", tracker.SlotName(d.Slot))
		}
		p.Create = append(p.Create, d)
	}
	// Every spec and task Issue is created ready for an agent (ADR 0009);
	// a missing label stops the plan before any intent is recorded.
	if len(p.Create) != 0 {
		ok, err := c.HasLabel(ctx, target, tracker.ReadyLabel)
		if err != nil {
			return p, err
		}
		if !ok {
			return p, fmt.Errorf("the tracker project has no %q label, which mulix creates spec and task Issues with; rerun setup-mulix with the user's authorization to create it", tracker.ReadyLabel)
		}
	}
	if p.Links, err = plannedLinks(ctx, c, b, tasks); err != nil {
		return p, err
	}
	p.Retirements, err = plannedRetirements(ctx, c, b, s)
	return p, err
}

// previewPublication shows what publishing would write. It needs no
// confirmation, so the human can read the Issues before giving one.
func previewPublication(ctx context.Context, out io.Writer, root string, s flow.State) error {
	if err := checkPublishing(s); err != nil {
		return err
	}
	if pending := pendingPublications(s); len(pending) > 0 {
		for _, slot := range pending {
			issue, err := s.Tracker.RecoverCreate(ctx, tracker.Client{}, slot)
			if err != nil {
				return err
			}
			fmt.Fprintf(out, "Recover %s as Issue #%s (no POST)\n", tracker.SlotName(slot), issue.Number)
		}
		fmt.Fprintln(out, "The rest is planned once these are bound: run mulix tracker publish.")
		return nil
	}
	p, err := planPublication(ctx, root, s)
	if err != nil {
		return err
	}
	b := *s.Tracker
	if !b.Issues[0].Published() {
		b.Issues = map[int]tracker.IssueBinding{0: {Number: "(new)", Baseline: p.Spec.Markdown}}
	}
	printTrackerTarget(out, p.Target, s.Change)
	for _, d := range p.Create {
		title, _, body := publishedDraft(s.Change, d.Slot, d.Markdown)
		fmt.Fprintf(out, "Create %s at %s\nTitle: %s\nLabels: %s\n", tracker.SlotName(d.Slot), d.Path, title, tracker.ReadyLabel)
		showTrackerBody(out, "Body", publicationPrefix(b, d.Slot)+body)
	}
	for _, l := range p.Links {
		fmt.Fprintf(out, "Link %s\n", describeLink(l))
	}
	for _, r := range p.Reopen {
		fmt.Fprintf(out, "Reopen %s Issue #%s: the task is to be built again\n", tracker.SlotName(r.Slot), r.Issue.Number)
	}
	for _, r := range p.Retirements {
		fmt.Fprintln(out, describeRetirement(r))
	}
	if p.empty() {
		fmt.Fprintln(out, "Nothing to publish: every Issue and link of the current plan exists.")
	} else if err := guard.CheckApproval(root, s); err != nil {
		fmt.Fprintf(out, "Not publishable yet: %v\n", err)
	}
	return nil
}

func requireUnusedMarker(ctx context.Context, c tracker.Client, b tracker.ChangeBinding, slot int) error {
	found, err := c.Find(ctx, b.Target, b.Marker(slot))
	if err != nil {
		return err
	}
	if len(found) != 0 {
		return fmt.Errorf("%s already has %d remote marker matches without a pending intent; refusing creation", tracker.SlotName(slot), len(found))
	}
	return nil
}

func executePublication(ctx context.Context, w io.Writer, root string, s flow.State, p publicationPlan, checkpoint func(string, flow.State) error) error {
	b, c := s.Tracker, tracker.Client{}
	b.Target = p.Target
	if b.Issues == nil {
		b.Issues = make(map[int]tracker.IssueBinding)
	}
	for i, d := range p.Create {
		if i != 0 {
			if err := requireUnusedMarker(ctx, c, *b, d.Slot); err != nil {
				return err
			}
			if _, err := b.VerifySnapshot(ctx, c, 0, p.Spec.Path, []byte(p.Spec.Markdown)); err != nil {
				return err
			}
		}
		// The confirmed files may change while the network is slow.
		if err := guard.CheckApproval(root, s); err != nil {
			return err
		}
		title, _, published := publishedDraft(s.Change, d.Slot, d.Markdown)
		body := publicationPrefix(*b, d.Slot) + published
		b.Issues[d.Slot] = tracker.IssueBinding{Path: d.Path, DraftDigest: d.Digest, PublishDigest: tracker.BodyDigest(body)}
		if err := checkpoint(root, s); err != nil {
			return fmt.Errorf("checkpointing project pin and publication intent before POST: %w", err)
		}
		created, err := c.Create(ctx, b.Target, title, body, []string{tracker.ReadyLabel})
		if err != nil {
			return fmt.Errorf("%s publication is pending; run mulix tracker publish again to reconcile it without another POST: %w", tracker.SlotName(d.Slot), err)
		}
		intent := b.Issues[d.Slot]
		intent.Receipt = &created
		b.Issues[d.Slot] = intent
		if err := checkpoint(root, s); err != nil {
			return fmt.Errorf("could not checkpoint the positive %s create receipt for Issue #%s; inspect this Issue before recovery: %w", tracker.SlotName(d.Slot), created.Number, err)
		}
		if err := bindCreated(ctx, w, root, s, d.Slot, checkpoint); err != nil {
			return err
		}
	}
	for _, l := range p.Links {
		var err error
		if l.Blocker == 0 {
			err = c.AddChild(ctx, b.Target, boundIssue(*b, 0), boundIssue(*b, l.Slot))
		} else {
			err = c.AddBlocker(ctx, b.Target, boundIssue(*b, l.Slot), boundIssue(*b, l.Blocker))
		}
		if err != nil {
			return fmt.Errorf("%s link is pending; run mulix tracker publish again to finish the remaining links: %w", tracker.SlotName(l.Slot), err)
		}
		fmt.Fprintf(w, "Linked %s\n", describeLink(l))
	}
	for _, r := range p.Reopen {
		name := tracker.SlotName(r.Slot)
		if err := c.Reopen(ctx, b.Target, r.Issue); err != nil {
			return fmt.Errorf("reopening %s is pending; run mulix tracker publish again to finish it: %w", name, err)
		}
		fmt.Fprintf(w, "Reopened %s Issue #%s\n", name, r.Issue.Number)
	}
	for _, r := range p.Retirements {
		name := tracker.SlotName(r.Slot)
		if r.Comment {
			if err := c.Comment(ctx, b.Target, r.Issue, retirementComment(*b, r)); err != nil {
				return fmt.Errorf("retiring %s is pending; run mulix tracker publish again to finish it: %w", name, err)
			}
			fmt.Fprintf(w, "Commented on retired %s Issue #%s\n", name, r.Issue.Number)
		}
		if r.Issue.Closed {
			continue
		}
		if err := c.CloseNotPlanned(ctx, b.Target, r.Issue); err != nil {
			return fmt.Errorf("retiring %s is pending; run mulix tracker publish again to finish it: %w", name, err)
		}
		fmt.Fprintf(w, "Closed retired %s Issue #%s as not planned\n", name, r.Issue.Number)
	}
	return nil
}

// plannedRetirements lists the bound Issues of retired tasks that are still
// open, or closed without the comment that says the task was retired.
func plannedRetirements(ctx context.Context, c tracker.Client, b tracker.ChangeBinding, s flow.State) ([]publicationRetirement, error) {
	set := s.TaskSet()
	if set == nil {
		return nil, nil
	}
	var out []publicationRetirement
	for _, task := range set.Retired {
		m := b.Issues[task.Number]
		if !m.Published() {
			continue
		}
		issue, err := c.Get(ctx, b.Target, m.Number)
		if err != nil {
			return nil, err
		}
		if issue.ID != m.ID || issue.NodeID != m.NodeID {
			return nil, fmt.Errorf("retired %s Issue #%s no longer has its bound identity", tracker.SlotName(task.Number), m.Number)
		}
		posted, err := c.HasComment(ctx, b.Target, issue, retirementMarker(b, task.Number))
		if err != nil {
			return nil, err
		}
		if issue.Closed && posted {
			continue
		}
		reason, replacements := supersession(s, task.Number)
		out = append(out, publicationRetirement{Slot: task.Number, Issue: issue, Reason: reason, Replacements: replacements, Comment: !posted})
	}
	slices.SortFunc(out, func(a, b publicationRetirement) int { return a.Slot - b.Slot })
	return out, nil
}

func retirementMarker(b tracker.ChangeBinding, slot int) string {
	return b.EventMarker("retired-" + tracker.SlotName(slot))
}

// supersession reads the amendment that retired a task: its reason and the
// tasks it added, which take over the retired task's work.
func supersession(s flow.State, slot int) (string, []int) {
	for _, a := range s.Amendments {
		if _, retired := a.TaskSet.RetiredTask(slot); !retired {
			continue
		}
		var added []int
		for _, id := range a.TaskSet.Order {
			if !slices.ContainsFunc(a.Before.Tasks, func(t quality.TaskInput) bool { return t.Number == id }) {
				added = append(added, id)
			}
		}
		return a.Reason, added
	}
	return "", nil
}

// retirementComment is rendered after the batch's creates, so replacement
// tasks published in the same run are named by their Issue numbers.
func retirementComment(b tracker.ChangeBinding, r publicationRetirement) string {
	var out strings.Builder
	out.WriteString(retirementMarker(b, r.Slot) + "\nNot planned: an amendment retired this task.\n\n")
	if len(r.Replacements) == 0 {
		out.WriteString("No task supersedes it.\n")
	} else {
		out.WriteString("Superseded by:\n\n")
		for _, slot := range r.Replacements {
			m := b.Issues[slot]
			switch {
			case m.Published() && m.Title != "":
				fmt.Fprintf(&out, "- #%s %s\n", m.Number, m.Title)
			case m.Published():
				fmt.Fprintf(&out, "- #%s\n", m.Number)
			default:
				fmt.Fprintf(&out, "- %s, not yet published\n", tracker.SlotName(slot))
			}
		}
	}
	if r.Reason != "" {
		fmt.Fprintf(&out, "\nReason: %s\n", r.Reason)
	}
	return out.String()
}

func describeRetirement(r publicationRetirement) string {
	var names []string
	for _, slot := range r.Replacements {
		names = append(names, tracker.SlotName(slot))
	}
	by := "no task"
	if len(names) != 0 {
		by = strings.Join(names, ", ")
	}
	if r.Issue.Closed {
		return fmt.Sprintf("Comment on closed retired %s Issue #%s, superseded by %s", tracker.SlotName(r.Slot), r.Issue.Number, by)
	}
	action := "Comment on and close"
	if !r.Comment {
		action = "Close (comment already posted)"
	}
	return fmt.Sprintf("%s retired %s Issue #%s as not planned, superseded by %s", action, tracker.SlotName(r.Slot), r.Issue.Number, by)
}

// GitHub's bound Issue read re-probes the project's slug. GitLab reads by
// numeric project ID, so the workflow rechecks the pinned selector explicitly.
func checkWorkflowTarget(ctx context.Context, c tracker.Client, target tracker.Target) error {
	if target.ProjectID == "" {
		return fmt.Errorf("remote tracker project is not verified; run mulix tracker publish from tasks")
	}
	if target.Kind == "gitlab" {
		_, err := c.Probe(ctx, target)
		return err
	}
	return nil
}

// verifiedTarget is the change's tracker project with its verified ID. A
// publication verifies a project setup left pending; a single-task change
// publishes nothing, so it is verified when first needed.
func verifiedTarget(ctx context.Context, s flow.State) (tracker.Target, error) {
	if s.Tracker.Target.ProjectID != "" || !s.SingleTask {
		return s.Tracker.Target, nil
	}
	return (tracker.Client{}).Probe(ctx, s.Tracker.Target)
}

// checkTrackerSync is the same read-only check used by guard and by a
// transition holding the owning change lock. It cannot be overridden.
func checkTrackerSync(ctx context.Context, root string, s flow.State, event flow.Event) ([]verifiedTrackerSnapshot, error) {
	if s.SingleTask {
		// It has no Issue to compare.
		return nil, nil
	}
	switch event {
	case flow.EventTasksComplete, flow.EventBuildComplete, flow.EventVerifyPass, flow.EventArchived:
		return syncTracker(ctx, root, s, true)
	default:
		// The Issues follow the delivery confirmation in tasks, and verify-fail
		// returns to Build for local correction; it qualifies nothing.
		return nil, nil
	}
}

// syncTracker compares the bound Issues with their local files: the spec's
// and, with requireTasks, every active task's.
func syncTracker(ctx context.Context, root string, s flow.State, requireTasks bool) ([]verifiedTrackerSnapshot, error) {
	if s.SingleTask {
		return nil, nil
	}
	if s.Tracker == nil {
		return nil, fmt.Errorf("native change is missing its pinned tracker")
	}
	if s.Tracker.Target.Kind == "markdown" {
		return nil, nil
	}
	return verifyTrackerSnapshots(ctx, root, s, requireTasks)
}

// recheckTrackerInputs compares point-in-time local observations, not an
// editor or filesystem transaction. It performs no additional remote reads.
func recheckTrackerInputs(root string, s flow.State, verified []verifiedTrackerSnapshot) error {
	if len(verified) == 0 {
		return nil
	}
	spec, err := quality.ReadProjectFile(root, s.SpecPath)
	if err != nil {
		return err
	}
	docs := []quality.TaskDocument{{Path: s.SpecPath, Markdown: spec}}
	if len(verified) > 1 {
		tasks, err := quality.ReadTaskSnapshotInputs(s.QualityProject(root))
		if err != nil {
			return err
		}
		docs = append(docs, tasks...)
	}
	if len(docs) != len(verified) {
		return fmt.Errorf("local snapshot set changed during tracker check; retry")
	}
	for i, doc := range docs {
		old := verified[i].doc
		if doc.Number != old.Number || doc.Path != old.Path || !bytes.Equal(doc.Markdown, old.Markdown) {
			return fmt.Errorf("local snapshot %s changed during tracker check; retry", old.Path)
		}
	}
	return nil
}

type verifiedTrackerSnapshot struct {
	doc   quality.TaskDocument // slot 0 represents the spec
	issue tracker.Issue
}

// verifyTrackerSnapshots compares the complete owning path/Issue set without
// interpreting local acceptance or suite policy. Callers check those separately.
func verifyTrackerSnapshots(ctx context.Context, root string, s flow.State, requireTasks bool) ([]verifiedTrackerSnapshot, error) {
	b, c := s.Tracker, tracker.Client{}
	if err := checkWorkflowTarget(ctx, c, b.Target); err != nil {
		return nil, err
	}
	spec, err := quality.ReadProjectFile(root, s.SpecPath)
	if err != nil {
		return nil, err
	}
	docs := []quality.TaskDocument{{Path: s.SpecPath, Markdown: spec}}
	if requireTasks {
		tasks, err := quality.ReadTaskSnapshotInputs(s.QualityProject(root))
		if err != nil {
			return nil, err
		}
		docs = append(docs, tasks...)
		active := 0
		set := s.TaskSet()
		for slot := range b.Issues {
			if set.Active(slot) {
				active++
			}
		}
		if active != len(docs) {
			return nil, fmt.Errorf("bound active Issue slots must match the spec and every active task exactly; restore published paths or run mulix tracker publish")
		}
	}
	verified := make([]verifiedTrackerSnapshot, 0, len(docs))
	for _, doc := range docs {
		issue, err := b.VerifySnapshot(ctx, c, doc.Number, doc.Path, doc.Markdown)
		if err != nil {
			return nil, err
		}
		verified = append(verified, verifiedTrackerSnapshot{doc: doc, issue: issue})
	}
	return verified, nil
}

func newTrackerCloseCmd() *cobra.Command {
	var change string
	var task int
	var dryRun bool
	cmd := &cobra.Command{
		Use: "close", Short: "Close a finished task's Issue, or what is left open once the change is archived",
		Long: "With --task N, from build on: comment on the task's Issue which commit finished it, and close it. Run it once the task is on the change's branch and its review is settled, which mulix does not check. " +
			"The spec's Issue stays open until the whole change is accepted, merged and archived.\n\n" +
			"With --change ID alone, after archive: a needs-triage Issue for the review's deferred findings, a Landed comment and closure for each task Issue still open, then the spec Issue's summary and closure. " +
			"Run it again after a failure: it writes only what is missing. --dry-run previews without writing. " +
			"Closing an Issue does not run tests, authenticate review, or verify integration.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if cmd.Flags().Changed("task") {
				return runCloseTask(cmd, change, task, dryRun)
			}
			return runCloseAll(cmd, change, dryRun)
		},
	}
	cmd.Flags().IntVar(&task, "task", 0, "the finished task whose Issue to close, before the change is archived")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "show the comments and closures without writing")
	cmd.Flags().StringVar(&change, "change", "", "the archived change's ID (required without --task)")
	return cmd
}

func newTrackerSnapshotCmd(apply bool) *cobra.Command {
	var change, expect string
	var backup bool
	cmd := &cobra.Command{
		Use: "preview <spec|task-N>", Short: "Read the baseline, local and remote document for one bound Issue without writing",
		Long: "Preview shows the last accepted local baseline, current local Markdown, and the current remote Issue as a document: its title as the H1, then its body. " +
			"To replace conflicting local edits, preview with --backup-local and use its token with the same flag on apply.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			slot, err := trackerSlot(args[0])
			if err != nil {
				return err
			}
			if apply && expect == "" {
				return fmt.Errorf("apply requires --expect TOKEN from tracker preview")
			}
			return withTrackerChange(cmd, change, !apply, func(root string, s flow.State) error {
				v, err := readSnapshotView(cmd.Context(), root, s, slot, backup)
				if err != nil {
					return err
				}
				token, err := trackerToken("snapshot", v)
				if err != nil {
					return err
				}
				out := cmd.OutOrStdout()
				if !apply {
					v.preview(out, token)
					return nil
				}
				if token != expect {
					return fmt.Errorf("snapshot approval is stale; run tracker preview %s again", tracker.SlotName(slot))
				}
				return v.apply(out, root, s, os.Rename)
			})
		},
	}
	if apply {
		cmd.Use, cmd.Short = "apply <spec|task-N>", "Apply an approved remote Issue title and body to its one local snapshot"
		cmd.Long = "Recheck the exact preview under the change lock before writing. Local edits are protected by default; resolving a conflict requires the --backup-local preview token and --backup-local on apply. No remote writes."
		cmd.Flags().StringVar(&expect, "expect", "", "required token from tracker preview")
	}
	cmd.Flags().BoolVar(&backup, "backup-local", false, "allow replacement of conflicting local edits only after a durable local backup")
	cmd.Flags().StringVar(&change, "change", "", "change ID (defaults to effective session context)")
	return cmd
}

func trackerSlot(selector string) (int, error) {
	if selector == "spec" {
		return 0, nil
	}
	digits, ok := strings.CutPrefix(selector, "task-")
	if n, err := strconv.Atoi(digits); ok && err == nil && n > 0 && strconv.Itoa(n) == digits {
		return n, nil
	}
	return 0, fmt.Errorf("select spec or task-N, e.g. task-1")
}

type snapshotView struct {
	Change, Key string
	Phase       flow.Phase
	Target      tracker.Target
	Slot        int
	Binding     tracker.IssueBinding
	LocalDigest string
	// NextDigest is the local document apply would install: the remote
	// title as the baseline's H1, then the remote body. RemoteDigest is the
	// body alone.
	NextDigest   string
	RemoteDigest string
	RemoteTitle  string
	Backup       bool
	local        string
	remote       string
}

func requireActiveTrackerSlot(s flow.State, slot int) error {
	set := s.TaskSet()
	if !set.Active(slot) {
		if _, ok := set.RetiredTask(slot); ok {
			return fmt.Errorf("%s is retired; its Issue binding is historical", tracker.SlotName(slot))
		}
		return fmt.Errorf("%s is not an approved active task", tracker.SlotName(slot))
	}
	return nil
}

func readSnapshotView(ctx context.Context, root string, s flow.State, slot int, backup bool) (snapshotView, error) {
	if err := requireActiveTrackerSlot(s, slot); err != nil {
		return snapshotView{}, err
	}
	issue, err := s.Tracker.ReadBoundIssue(ctx, tracker.Client{}, slot)
	if err != nil {
		return snapshotView{}, err
	}
	m := s.Tracker.Issues[slot]
	local, err := quality.ReadProjectFile(root, m.Path)
	if err != nil {
		return snapshotView{}, err
	}
	if strings.TrimSpace(issue.Title) == "" || strings.ContainsAny(issue.Title, "\r\n") {
		return snapshotView{}, fmt.Errorf("%s Issue has no single-line title to synchronize", tracker.SlotName(slot))
	}
	_, header, _, _ := quality.SplitTitle(m.Baseline)
	next := retitle(header, issue.Title) + draftPart(*s.Tracker, slot, issue.Body)
	return snapshotView{
		Change: s.Change, Key: s.Tracker.RemoteKey, Phase: s.Phase, Target: s.Tracker.Target,
		Slot: slot, Binding: m, LocalDigest: tracker.BodyDigest(string(local)), NextDigest: tracker.BodyDigest(next),
		RemoteDigest: tracker.BodyDigest(issue.Body), RemoteTitle: issue.Title, Backup: backup, local: string(local), remote: next,
	}, nil
}

// retitle puts title in an H1 block, keeping its line ending and the blank
// lines after it. A baseline without an H1 has no place for the title.
func retitle(header, title string) string {
	if header == "" {
		return ""
	}
	line, _, _ := strings.Cut(header, "\n")
	return "# " + title + header[len(strings.TrimSuffix(line, "\r")):]
}

func (v snapshotView) conflict() bool {
	return v.LocalDigest != tracker.BodyDigest(v.Binding.Baseline) && v.LocalDigest != v.NextDigest
}

func (v snapshotView) unchanged() bool {
	return v.LocalDigest == tracker.BodyDigest(v.Binding.Baseline) && v.RemoteDigest == v.Binding.BodyDigest && v.RemoteTitle == v.Binding.Title
}

func (v snapshotView) preview(out io.Writer, token string) {
	printTrackerTarget(out, v.Target, v.Change)
	fmt.Fprintf(out, "%s: Issue #%s (ID %s) -> %s\n", tracker.SlotName(v.Slot), v.Binding.Number, v.Binding.ID, v.Binding.Path)
	showTrackerBody(out, "Last accepted local baseline", v.Binding.Baseline)
	showTrackerBody(out, "Current local body", v.local)
	showTrackerBody(out, "Current remote body", v.remote)
	if v.RemoteTitle != v.Binding.Title {
		showTrackerBody(out, "Remote title changed from", v.Binding.Title)
	}
	switch {
	case v.unchanged():
		fmt.Fprintln(out, "The bound bodies are unchanged.")
	case v.conflict() && !v.Backup:
		fmt.Fprintln(out, "Local changes protected. To accept the remote body, preview again with --backup-local; review all three bodies before applying.")
	case v.conflict():
		fmt.Fprintln(out, "Apply with --backup-local to save an exact local backup before replacing the snapshot.")
	case v.LocalDigest == v.NextDigest:
		fmt.Fprintln(out, "Local and remote bodies already match; apply will only reconcile snapshot metadata.")
	}
	fmt.Fprintf(out, "Token: %s\n", token)
}

func (v snapshotView) apply(out io.Writer, root string, s flow.State, move func(string, string) error) error {
	if v.unchanged() {
		fmt.Fprintln(out, "The bound bodies are unchanged.")
		return nil
	}
	if v.conflict() && !v.Backup {
		return fmt.Errorf("local changes protected; use a fresh tracker preview %s --backup-local to approve a backed-up replacement", tracker.SlotName(v.Slot))
	}
	if v.LocalDigest != v.NextDigest {
		if err := v.replaceLocal(out, root, move); err != nil {
			return err
		}
	}
	// Interruption after installing the snapshot can leave a file equal to the
	// bound Issue but old metadata. Only a fresh preview/readback of equality
	// may reconcile metadata without replacing a file again.
	m := v.Binding
	m.Baseline, m.BodyDigest, m.Title = v.remote, v.RemoteDigest, v.RemoteTitle
	s.Tracker.Issues[v.Slot] = m
	if err := state.Save(root, s); err != nil {
		return fmt.Errorf("snapshot matches the reviewed Issue body, but metadata save failed; preview again to reconcile: %w", err)
	}
	fmt.Fprintf(out, "Synchronized %s from Issue #%s\n", m.Path, m.Number)
	return nil
}

// replaceLocal never overwrites a file at the active path. The old inode
// remains reachable for editor writes, separate from the durable exact-byte
// copy. A new editor save at the active path wins.
func (v snapshotView) replaceLocal(out io.Writer, root string, move func(string, string) error) error {
	full, err := fileutil.ControlPath(root, v.Binding.Path, false)
	if err != nil {
		return err
	}
	staged, err := stageTrackerBody(full, []byte(v.remote))
	if err != nil {
		return err
	}
	defer os.Remove(staged)

	backupDir := layout.ChangeRuntimePath(v.Change, "tracker-backups")
	probe, err := fileutil.ControlPath(root, backupDir+"/.probe", true)
	if err != nil {
		return err
	}
	placeholder, err := os.CreateTemp(filepath.Dir(probe), tracker.SlotName(v.Slot)+"-*.md")
	if err != nil {
		return err
	}
	backup := placeholder.Name()
	backupRel := backupDir + "/" + filepath.Base(backup)
	reserved, statErr := placeholder.Stat()
	closeErr := placeholder.Close()
	if statErr != nil || closeErr != nil {
		_ = os.Remove(backup)
		return fmt.Errorf("could not reserve local backup %s", backupRel)
	}
	if err := move(full, backup); err != nil {
		// A failed/uncertain rename is not permission to remove a displaced
		// file. Clean up only our empty, still-identical placeholder.
		if info, statErr := os.Lstat(backup); statErr == nil && info.Size() == 0 && os.SameFile(info, reserved) {
			_ = os.Remove(backup)
		}
		return fmt.Errorf("could not displace local file; inspect %s and %s before retrying: %w", v.Binding.Path, backupRel, err)
	}

	info, err := os.Lstat(backup)
	if err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("displaced path is no longer a regular file; inspect %s (nothing installed)", backupRel)
	}
	restore := func(cause error) error {
		if err := os.Link(backup, full); err == nil {
			return fmt.Errorf("%w; restored local path without overwriting and kept %s", cause, backupRel)
		}
		return fmt.Errorf("%w; did not overwrite the active path; displaced file retained at %s", cause, backupRel)
	}
	displaced, err := os.ReadFile(backup)
	if err != nil {
		return restore(fmt.Errorf("could not inspect displaced local file: %w", err))
	}
	if string(displaced) != v.local {
		return restore(fmt.Errorf("local body changed during apply; preview again"))
	}
	if err := os.Chmod(staged, info.Mode().Perm()); err != nil {
		return restore(err)
	}
	// A held-open editor descriptor can still change the displaced inode.
	// Copy the bytes we actually verified into a unique, private directory
	// before installing anything, without replacing any previous backup.
	approvedDir, err := os.MkdirTemp(filepath.Dir(probe), tracker.SlotName(v.Slot)+"-approved-")
	if err != nil {
		return restore(fmt.Errorf("could not reserve an exact approved backup: %w", err))
	}
	approvedRel := backupDir + "/" + filepath.Base(approvedDir) + "/local.md"
	approvedPath, err := fileutil.ControlPath(root, approvedRel, false)
	if err == nil {
		err = fileutil.WriteFileDurable(root, approvedPath, displaced, 0600)
	}
	if err != nil {
		_ = os.Remove(approvedDir) // empty only; retain any already written bytes
		return restore(fmt.Errorf("could not durably write exact backup at %s; no snapshot installed: %w", approvedRel, err))
	}
	fmt.Fprintf(out, "Kept exact approved backup at %s\n", approvedRel)
	// Link installs the prepared inode only if the name is unoccupied; unlike
	// rename it cannot trample an editor's recreated path.
	if err := os.Link(staged, full); err != nil {
		return restore(fmt.Errorf("could not install snapshot without overwriting a local file: %w", err))
	}
	current, err := quality.ReadProjectFile(root, v.Binding.Path)
	if err != nil || string(current) != v.remote {
		return fmt.Errorf("local path changed after snapshot installation; no metadata saved; displaced file retained at %s", backupRel)
	}
	fmt.Fprintf(out, "Retained displaced editing file at %s\n", backupRel)
	return nil
}

func stageTrackerBody(target string, body []byte) (string, error) {
	f, err := os.CreateTemp(filepath.Dir(target), ".mulix-snapshot-*")
	if err != nil {
		return "", err
	}
	path := f.Name()
	if err := f.Close(); err != nil {
		_ = os.Remove(path)
		return "", err
	}
	if err := fileutil.WriteFile(path, body, 0600); err != nil {
		_ = os.Remove(path)
		return "", err
	}
	return path, nil
}
