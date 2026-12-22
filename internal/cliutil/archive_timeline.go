package cliutil

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/quality"
	"github.com/z-fenix/mulix-coding/internal/sessionctx"
	"github.com/z-fenix/mulix-coding/internal/tracker"
)

// TriageLabel marks the follow-up Issue for deferred review findings.
const TriageLabel = tracker.TriageLabel

// archivePlan is the archive's tracker timeline (ADR 0009), confirmed under
// one token: the follow-up Issue for deferred findings, then each task Issue
// still open, then the spec Issue's summary and closure. Issues the merged
// request already closed are left alone. Each write carries a marker, so a
// rerun plans only what is still missing.
type archivePlan struct {
	Change, Key string
	Phase       flow.Phase
	Target      tracker.Target
	Landed      string
	Triage      *archiveTriage
	Steps       []archiveStep
	// Snapshots pin the verified local and remote documents.
	Snapshots []closureView
}

// archiveTriage is the needs-triage Issue: Number is empty until created.
type archiveTriage struct {
	Number, Title, Body string
}

// archiveStep is one bound Issue's part of the timeline: a task's marked
// Landed comment or the spec's summary, unless already posted, then its
// closure unless already closed.
type archiveStep struct {
	Slot    int
	Issue   tracker.Issue
	Comment string
	Summary bool
	Close   bool
}

// runCloseAll writes an archived change's tracker timeline. It never edits
// local state: a failure leaves the archive as it was, and a fresh dry run
// plans only the writes still missing.
func runCloseAll(cmd *cobra.Command, change string, dryRun bool, expect string) error {
	if dryRun == (expect != "") {
		return fmt.Errorf("use either --dry-run or --expect TOKEN from an authorized close dry run")
	}
	if change == "" {
		return fmt.Errorf("closing every Issue requires explicit --change ID after archive")
	}
	access := sessionctx.CloseArchivedSpec
	if dryRun {
		access = sessionctx.InspectReadOnly
	}
	return withRemoteChange(cmd, change, access, func(root string, s flow.State) error {
		ctx := cmd.Context()
		plan, err := prepareArchiveTimeline(ctx, root, s)
		if err != nil {
			return err
		}
		if s.SingleTask && (plan.Triage == nil || plan.Triage.Number != "") {
			fmt.Fprint(cmd.OutOrStdout(), "Nothing to write: a single-task change has no Issue to close")
			if plan.Triage == nil {
				fmt.Fprintln(cmd.OutOrStdout(), ", and its review deferred no findings.")
			} else {
				fmt.Fprintf(cmd.OutOrStdout(), ", and follow-up Issue #%s already exists.\n", plan.Triage.Number)
			}
			return nil
		}
		intent := plan
		intent.Steps = slices.Clone(plan.Steps)
		for i := range intent.Steps {
			intent.Steps[i].Issue.Body = ""
		}
		intent.Snapshots = slices.Clone(plan.Snapshots)
		for i := range intent.Snapshots {
			intent.Snapshots[i].Issue.Body = ""
		}
		token, err := trackerToken("close-all", intent)
		if err != nil {
			return err
		}
		out := cmd.OutOrStdout()
		if dryRun {
			plan.preview(out)
			fmt.Fprintf(out, "Token: %s\n", token)
			return nil
		}
		if token != expect {
			return fmt.Errorf("closure approval is stale; review a fresh tracker close all --dry-run")
		}
		return plan.execute(ctx, out, s)
	})
}

func prepareArchiveTimeline(ctx context.Context, root string, s flow.State) (archivePlan, error) {
	if s.Phase != flow.PhaseArchive || !s.Archived {
		return archivePlan{}, fmt.Errorf("closing every Issue requires an already archived change")
	}
	if s.Integration == nil || s.Integration.Evidence == nil {
		return archivePlan{}, fmt.Errorf("the archive has no integration record to report")
	}
	if s.SingleTask {
		return prepareSingleTaskTimeline(ctx, root, s)
	}
	b, c := s.Tracker, tracker.Client{}
	if !b.Issues[0].Published() {
		return archivePlan{}, fmt.Errorf("spec has no verified Issue binding")
	}
	set := s.TaskSet()
	var slots []int
	for slot, m := range b.Issues {
		if slot != 0 && set.Active(slot) && m.Published() {
			slots = append(slots, slot)
		}
	}
	slices.Sort(slots)
	slots = append(slots, 0)
	verified, err := verifyTrackerSnapshots(ctx, root, s, len(slots) > 1)
	if err != nil {
		return archivePlan{}, err
	}
	plan := archivePlan{Change: s.Change, Key: b.RemoteKey, Phase: s.Phase, Target: b.Target, Landed: landedLine(s)}
	review, err := quality.CurrentReviewVerdict(s.QualityProject(root))
	if err != nil {
		return archivePlan{}, fmt.Errorf("reading the review's deferred findings: %w", err)
	}
	if len(review.Deferred) != 0 {
		outcome := strings.TrimPrefix(b.Issues[0].Title, "Spec: ")
		if plan.Triage, err = planTriage(ctx, c, b.Target, b.EventMarker("triage"), specReference(s), outcome, review.Deferred); err != nil {
			return archivePlan{}, err
		}
	}
	for _, slot := range slots {
		i := slices.IndexFunc(verified, func(snap verifiedTrackerSnapshot) bool { return snap.doc.Number == slot })
		if i < 0 {
			return archivePlan{}, fmt.Errorf("%s has no current snapshot", tracker.SlotName(slot))
		}
		selected := verified[i]
		issue := selected.issue
		plan.Snapshots = append(plan.Snapshots, closureView{Change: s.Change, Key: b.RemoteKey, Phase: s.Phase, Target: b.Target, Slot: slot,
			Path: selected.doc.Path, Issue: issue, LocalDigest: tracker.BodyDigest(string(selected.doc.Markdown)), RemoteDigest: b.Issues[slot].BodyDigest,
			AmendmentEpoch: len(s.Amendments)})
		// The merged request closed what it names; only the spec still gets
		// its summary then.
		step := archiveStep{Slot: slot, Issue: issue, Close: !issue.Closed}
		event := "landed"
		if slot == 0 {
			event = "summary"
		}
		if slot == 0 || step.Close {
			posted, err := c.HasComment(ctx, b.Target, issue, b.EventMarker(event))
			if err != nil {
				return archivePlan{}, err
			}
			if !posted && slot == 0 {
				// Rendered once the follow-up Issue has its number.
				step.Summary = true
			} else if !posted {
				step.Comment = b.EventMarker(event) + "\n" + plan.Landed
			}
		}
		if step.Comment != "" || step.Summary || step.Close {
			plan.Steps = append(plan.Steps, step)
		}
	}
	if err := recheckTrackerInputs(root, s, verified); err != nil {
		return archivePlan{}, err
	}
	if len(plan.Steps) == 0 && (plan.Triage == nil || plan.Triage.Number != "") {
		return archivePlan{}, fmt.Errorf("nothing left to write: every Issue is closed and the spec Issue has its summary")
	}
	return plan, nil
}

// prepareSingleTaskTimeline plans the one Issue a single-task change may
// need: the follow-up for its review's deferred findings, whose parent is the
// request that delivered it. The change has no Issue to close.
func prepareSingleTaskTimeline(ctx context.Context, root string, s flow.State) (archivePlan, error) {
	plan := archivePlan{Change: s.Change, Key: s.Tracker.RemoteKey, Phase: s.Phase, Target: s.Tracker.Target, Landed: landedLine(s)}
	review, err := quality.CurrentReviewVerdict(s.QualityProject(root))
	if err != nil {
		return archivePlan{}, fmt.Errorf("reading the review's deferred findings: %w", err)
	}
	if len(review.Deferred) == 0 {
		return plan, nil
	}
	spec, err := quality.ReadProjectFile(root, s.SpecPath)
	if err != nil {
		return archivePlan{}, err
	}
	title, _, _, _ := quality.SplitTitle(string(spec))
	outcome := strings.TrimPrefix(title, "Spec: ")
	parent := requestReference(s)
	if parent == "" {
		parent = "landed in " + s.Integration.Evidence.ResultOID
	}
	if plan.Target, err = verifiedTarget(ctx, s); err != nil {
		return archivePlan{}, err
	}
	plan.Triage, err = planTriage(ctx, tracker.Client{}, plan.Target, s.Tracker.EventMarker("triage"), outcome+", "+parent, outcome, review.Deferred)
	return plan, err
}

// planTriage finds the change's needs-triage Issue by its marker, or drafts it
// under parent.
func planTriage(ctx context.Context, c tracker.Client, target tracker.Target, marker, parent, outcome string, deferred []quality.DeferredFinding) (*archiveTriage, error) {
	found, err := c.Find(ctx, target, marker)
	if err != nil {
		return nil, err
	}
	if len(found) > 1 {
		return nil, fmt.Errorf("%d Issues carry the change's follow-up marker; keep one on the tracker before archiving its timeline", len(found))
	}
	if len(found) == 1 {
		return &archiveTriage{Number: found[0].Number}, nil
	}
	ok, err := c.HasLabel(ctx, target, TriageLabel)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("the tracker project has no %q label for the review's deferred findings; rerun setup-mulix with the user's authorization to create it", TriageLabel)
	}
	var body strings.Builder
	fmt.Fprintf(&body, "%s\n\n## %s\n\n%s\n\n## What to triage\n\nThe review approved this change with these findings deferred or waived:\n\n", marker, quality.ParentSection, parent)
	for _, d := range deferred {
		fmt.Fprintf(&body, "- **%s**: %s", d.Axis, d.Finding)
		if d.Waiver != "" {
			fmt.Fprintf(&body, " (waived: %s)", d.Waiver)
		}
		body.WriteString("\n")
	}
	return &archiveTriage{Title: "Review follow-ups: " + outcome, Body: body.String()}, nil
}

// specReference names the spec Issue by its title and number, as a task's
// generated Parent section does.
func specReference(s flow.State) string {
	m := s.Tracker.Issues[0]
	if m.Title == "" {
		return "#" + m.Number
	}
	return m.Title + " #" + m.Number
}

// landedLine records where the change landed: the merge result and, for a
// forge target, its request.
func landedLine(s flow.State) string {
	line := "Landed in " + s.Integration.Evidence.ResultOID
	if request := requestReference(s); request != "" {
		line += " (" + request + ")"
	}
	return line + "."
}

// requestReference names the change's PR or MR as its Issues refer to it, or
// is empty for a local merge.
func requestReference(s flow.State) string {
	in := s.Integration
	if in.Target.Forge == nil || in.Request == nil {
		return ""
	}
	forge, ref, kind := *in.Target.Forge, "#"+in.Request.Number, "PR"
	if forge.Kind == "gitlab" {
		ref, kind = "!"+in.Request.Number, "MR"
	}
	issues := s.Tracker.Target
	if forge.Kind != issues.Kind || !strings.EqualFold(forge.Host, issues.Host) || !strings.EqualFold(forge.Project, issues.Project) {
		ref = forge.Project + ref
	}
	return kind + " " + ref
}

// summary is the spec Issue's archive comment: where the change and each
// task landed, and where its follow-ups are.
func (p archivePlan) summary(s flow.State, triage string) string {
	var out strings.Builder
	out.WriteString(s.Tracker.EventMarker("summary") + "\n")
	set := s.TaskSet()
	var slots []int
	for slot, m := range s.Tracker.Issues {
		if slot != 0 && set.Active(slot) && m.Published() {
			slots = append(slots, slot)
		}
	}
	slices.Sort(slots)
	if len(slots) == 0 {
		out.WriteString(p.Landed + "\n")
	} else {
		fmt.Fprintf(&out, "%s, with its tasks:\n\n", strings.TrimSuffix(p.Landed, "."))
	}
	for _, slot := range slots {
		m := s.Tracker.Issues[slot]
		title := m.Title
		if title == "" {
			title = tracker.SlotName(slot)
		}
		fmt.Fprintf(&out, "- #%s %s\n", m.Number, title)
	}
	if len(s.OwedPayments) > 0 {
		out.WriteString("\nSuites that did not run before the merge and passed after it:\n\n")
		for _, paid := range s.OwedPayments {
			fmt.Fprintf(&out, "- %s\n", paid)
		}
	}
	switch {
	case p.Triage == nil:
		out.WriteString("\nFollow-ups: none; the review deferred no findings.\n")
	case triage == "":
		out.WriteString("\nFollow-ups: the needs-triage Issue created with this summary.\n")
	default:
		fmt.Fprintf(&out, "\nFollow-ups: #%s collects the findings the review deferred or waived.\n", triage)
	}
	return out.String()
}

func (p archivePlan) preview(out io.Writer) {
	printTrackerTarget(out, p.Target, p.Change)
	if t := p.Triage; t != nil && t.Number == "" {
		fmt.Fprintf(out, "Create the follow-up Issue with label %s\nTitle: %s\n", TriageLabel, t.Title)
		showTrackerBody(out, "Body", t.Body)
	} else if t != nil {
		fmt.Fprintf(out, "Follow-up Issue #%s already exists\n", t.Number)
	}
	for _, step := range p.Steps {
		name := tracker.SlotName(step.Slot)
		if step.Summary {
			fmt.Fprintf(out, "Comment the summary on spec Issue #%s\n", step.Issue.Number)
		} else if step.Comment != "" {
			fmt.Fprintf(out, "Comment %q on %s Issue #%s\n", p.Landed, name, step.Issue.Number)
		}
		if step.Close {
			fmt.Fprintf(out, "Close %s Issue #%s (ID %s)\n", name, step.Issue.Number, step.Issue.ID)
		}
	}
	if len(p.Steps) == 0 {
		fmt.Fprintln(out, "Eligibility: change already archived locally; it has no Issue to close.")
		return
	}
	fmt.Fprintln(out, "Eligibility: change already archived locally; tasks before the spec, the summary before the spec closes.")
}

func (p archivePlan) execute(ctx context.Context, out io.Writer, s flow.State) error {
	c := tracker.Client{}
	triage := ""
	if t := p.Triage; t != nil {
		triage = t.Number
		if triage == "" {
			created, err := c.Create(ctx, p.Target, t.Title, t.Body, []string{TriageLabel})
			if err != nil {
				return fmt.Errorf("creating the follow-up Issue; local change state was not modified: %w", err)
			}
			triage = created.Number
			fmt.Fprintf(out, "Created follow-up Issue #%s\n", triage)
		}
	}
	for i, step := range p.Steps {
		name := tracker.SlotName(step.Slot)
		if body := step.Comment; body != "" || step.Summary {
			if step.Summary {
				body = p.summary(s, triage)
			}
			if err := c.Comment(ctx, p.Target, step.Issue, body); err != nil {
				return fmt.Errorf("commenting on %s after %d of %d steps; local change state was not modified: %w", name, i, len(p.Steps), err)
			}
			fmt.Fprintf(out, "Commented on %s Issue #%s\n", name, step.Issue.Number)
		}
		if step.Close {
			if err := c.Close(ctx, p.Target, step.Issue); err != nil {
				return fmt.Errorf("closure not confirmed for %s after %d of %d steps; local change state was not modified: %w", name, i, len(p.Steps), err)
			}
			fmt.Fprintf(out, "Closed %s Issue #%s\n", name, step.Issue.Number)
		}
	}
	fmt.Fprintln(out, "Archive timeline written; local change state unchanged")
	return nil
}
