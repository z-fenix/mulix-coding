package cliutil

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"
	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/guard"
	"github.com/z-fenix/mulix-coding/internal/quality"
	"github.com/z-fenix/mulix-coding/internal/sessionctx"
)

// handoffBlockedReview is the latest blocked two-axis review (ADR 0006):
// what the fix must address and where the incremental re-review starts.
type handoffBlockedReview struct {
	Reviewer string   `json:"reviewer"`
	Revision string   `json:"revision,omitempty"`
	Axes     []string `json:"axes,omitempty"`
	Blocking []string `json:"blocking"`
	// Status is "unfixed" while the delivery content is the one reviewed,
	// "awaiting-re-review" once it changed, "amended" once an amendment
	// answered it, and "unknown" when the current content cannot be read for
	// comparison.
	Status string `json:"status"`
	Note   string `json:"note,omitempty"`
	// Round counts the reviews in a row that blocked the change. Once the
	// third re-review blocks, a human decides how it goes on (ADR 0019);
	// AwaitsDecision holds until Decision records it.
	Round          int                     `json:"round"`
	AwaitsDecision bool                    `json:"awaits_decision,omitempty"`
	Decision       *quality.ReviewDecision `json:"decision,omitempty"`

	record *quality.ReviewBlock
}

type handoffView struct {
	Change   string        `json:"change,omitempty"`
	Phase    flow.Phase    `json:"phase,omitempty"`
	Workflow flow.Workflow `json:"workflow,omitempty"`
	// Approval says whether the human's delivery confirmation covers the
	// current spec and tasks.
	Approval  string              `json:"approval,omitempty"`
	Source    sessionctx.Source   `json:"source"`
	LocalOnly bool                `json:"local_only"`
	Archived  bool                `json:"archived"`
	Spec      string              `json:"spec,omitempty"`
	Plan      string              `json:"plan,omitempty"`
	Report    string              `json:"report,omitempty"`
	Next      string              `json:"next"`
	NextTask  int                 `json:"next_task,omitempty"`
	Blockers  []string            `json:"blockers,omitempty"`
	Tasks     []guard.HandoffTask `json:"tasks,omitempty"`
	// Ready is the frontier: every unfinished task whose blockers are all
	// finished.
	Ready []int `json:"ready,omitempty"`
	// ReviewBlocked is listed until an approval replaces it or the change
	// is archived.
	ReviewBlocked *handoffBlockedReview `json:"review_blocked,omitempty"`
	// ReReview is what a re-review reads, in verify and archive: the change's
	// own work since the last review.
	ReReview *handoffReReview `json:"re_review,omitempty"`
	// Owed lists the suites the change has to pass after its merge.
	Owed []string `json:"owed,omitempty"`
	// Acceptance is the Spec axis's input in verify: the report's acceptance
	// mapping (ADR 0017). No test ran for it.
	Acceptance []quality.AcceptanceEntry `json:"acceptance,omitempty"`
}

// handoffReReview scopes a re-review. What clean merges of the target branch
// brought in and the change's record are left out (ADR 0018).
type handoffReReview struct {
	Since string   `json:"since"`
	Files []string `json:"files"`
	Notes []string `json:"notes,omitempty"`
}

func newHandoffCmd() *cobra.Command {
	var change string
	var jsonOutput bool
	cmd := &cobra.Command{Use: "handoff", Short: "Summarize finished tasks, what can start and the next action without advancing", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			store, r, err := resolveCommandContext(cmd, change, sessionctx.InspectReadOnly)
			if err != nil {
				return err
			}
			v := readHandoff(cmd.Context(), store.Root(), r)
			if jsonOutput {
				return json.NewEncoder(cmd.OutOrStdout()).Encode(v)
			}
			return printHandoff(cmd.OutOrStdout(), v)
		},
	}
	cmd.Flags().StringVar(&change, "change", "", "inspect this change without selecting it")
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "print the local handoff as JSON")
	return cmd
}

func readHandoff(ctx context.Context, root string, r sessionctx.Resolved) handoffView {
	v := handoffView{Change: r.Change, Phase: r.Phase, Source: r.Source, LocalOnly: true}
	if r.State == nil {
		v.Next = "No current change. Identify the intended change before resuming delivery."
		return v
	}
	s := *r.State
	v.Workflow = s.Workflow
	v.Approval = describeApproval(root, s)
	v.Archived, v.Spec, v.Report = s.Archived, s.SpecPath, s.ReportPath
	if !s.SingleTask {
		v.Plan = s.TasksDir
	}
	if s.Archived {
		v.Next = "Archived change: read historical evidence only."
		return v
	}
	v.ReviewBlocked = readBlockedReview(ctx, root, s)
	for _, o := range unpaidSuites(s) {
		v.Owed = append(v.Owed, describeOwed(root, s, o))
	}
	switch s.Phase {
	case flow.PhaseBuild:
		rows, err := guard.HandoffTasks(ctx, root, s)
		if err != nil {
			v.Blockers = append(v.Blockers, err.Error())
			v.Next = "Restore or clarify the approved task inputs before resuming Build."
			return v
		}
		v.Tasks = rows
		var lost []string
		for _, task := range rows {
			switch task.Status {
			case guard.TaskReady:
				v.Ready = append(v.Ready, task.ID)
			case guard.TaskInspect:
				lost = append(lost, fmt.Sprintf("Task %d", task.ID))
			}
		}
		if len(lost) > 0 {
			v.Next = fmt.Sprintf("Find where the work of %s went before starting other tasks.", strings.Join(lost, ", "))
			return v
		}
		if len(v.Ready) > 0 {
			v.NextTask = v.Ready[0]
			v.Next = fmt.Sprintf("Start Task %d. Once its work is committed, record it with mulix task done %d.", v.NextTask, v.NextTask)
			return v
		}
		v.Next = "Every task is finished. Settle the findings of their reviews, update the documents and, before the first review, merge the target branch, as mulix-build says. Then advance with mulix state transition build-complete; it runs the guard itself."
		fix := "test-first, commit it, then run mulix state transition build-complete"
		if b := v.ReviewBlocked; b != nil && b.Status == "unfixed" && !b.record.Waived() {
			v.Next = fmt.Sprintf("Fix the %s from the blocked review in one batch, %s.", blockingCount(b), fix)
		}
	case flow.PhaseVerify:
		appendLocalBlockers(ctx, &v, root, s, flow.EventVerifyPass)
		if err := readAcceptance(&v, root, s); err != nil {
			v.Blockers = append(v.Blockers, "report: "+err.Error())
		}
		v.Next = "Check current review and final test evidence through the normal Verify phase."
		if s.VerifyResult == flow.VerifyIncomplete {
			v.Next = guard.RetryIncomplete
		}
		nextAfterReview(ctx, &v, root, s)
	case flow.PhaseArchive:
		appendLocalBlockers(ctx, &v, root, s, flow.EventArchived)
		v.Next = "Check the approved target and actual integration through the normal Archive phase."
		nextAfterReview(ctx, &v, root, s)
	default:
		v.Next = fmt.Sprintf("Resume %s from the recorded inputs; mulix state transition runs the phase's guard itself.", s.Phase)
	}
	return v
}

// readAcceptance lists what the review weighs before any final run.
func readAcceptance(v *handoffView, root string, s flow.State) error {
	c, err := quality.LoadContract(s.QualityProject(root))
	if err != nil {
		return err
	}
	report, err := quality.ReadProjectFile(root, s.ReportPath)
	if err != nil {
		return fmt.Errorf("the report cannot be read yet: %w", err)
	}
	mapping, err := quality.ParseAcceptanceMap(report)
	if err != nil {
		return err
	}
	v.Acceptance = mapping
	return quality.CheckAcceptanceMap(c, mapping)
}

func readBlockedReview(ctx context.Context, root string, s flow.State) *handoffBlockedReview {
	b := s.ReviewBlocked
	if b == nil {
		return nil
	}
	view := &handoffBlockedReview{Revision: b.Revision, Blocking: b.Findings, Status: "unfixed",
		Round: b.Rounds(), AwaitsDecision: b.AwaitsDecision(), Decision: b.Decision, record: b}
	p := s.QualityProject(root)
	// Who reviewed is in the report, until the next verdict replaces it.
	if v, err := quality.BlockedVerdict(p, b); err == nil {
		view.Reviewer, view.Axes = v.Reviewer, v.BlockedAxes
	}
	if b.Amended {
		view.Status = "amended"
		return view
	}
	c, err := quality.LoadContract(p)
	if err == nil {
		_, err = quality.CurrentReviewSubject(ctx, p, c)
	}
	if err != nil {
		view.Status, view.Note = "unknown", "the current content could not be compared with the reviewed content: "+err.Error()
	} else if b.CheckContent(ctx, p, c) != nil {
		view.Status = "awaiting-re-review"
	}
	return view
}

// readReReview lists what changed since the last review that no longer covers
// the content, nil when there is none.
func readReReview(ctx context.Context, root string, s flow.State) *handoffReReview {
	p := s.QualityProject(root)
	c, err := quality.LoadContract(p)
	if err != nil {
		return nil
	}
	since := ""
	switch {
	case s.ReviewApproval != nil:
		if quality.ValidateContentReview(ctx, p, c, s.ReviewApproval) == nil {
			return nil
		}
		since = s.ReviewApproval.Revision
	case s.Reviewed():
		if s.ReviewBlocked.CheckContent(ctx, p, c) == nil {
			return nil
		}
		since = s.ReviewBlocked.Revision
	}
	if since == "" {
		return nil
	}
	changes, err := quality.ChangesSince(ctx, p, c.Policy().Base, since)
	if err != nil {
		changes.Notes = append(changes.Notes, err.Error())
	}
	if len(changes.Files) == 0 && len(changes.Notes) == 0 {
		return nil
	}
	return &handoffReReview{Since: since, Files: changes.Files, Notes: changes.Notes}
}

func blockingCount(b *handoffBlockedReview) string {
	if len(b.Blocking) == 1 {
		return "1 blocking finding"
	}
	return fmt.Sprintf("%d blocking findings", len(b.Blocking))
}

// nextAfterReview points Verify and Archive at the last review: back to build
// while its findings are unfixed, otherwise at the re-review of what changed.
func nextAfterReview(ctx context.Context, v *handoffView, root string, s flow.State) {
	v.ReReview = readReReview(ctx, root, s)
	b := v.ReviewBlocked
	if b == nil || b.Status == "amended" {
		if r := v.ReReview; r != nil {
			scope := "only what the change itself did since the approved review of revision " + r.Since + ": the listed files"
			if len(r.Files) == 0 {
				scope = "the whole change: what it did since the approved review of revision " + r.Since + " cannot be told"
			}
			v.Next = fmt.Sprintf("Re-review on the Spec axis %s. Record the verdict with mulix review, then run mulix verify.", scope)
		}
		return
	}
	if b.AwaitsDecision {
		v.Next = "Stop: " + b.record.CheckDecided().Error() + "."
		return
	}
	if b.record.Waived() {
		v.Next = nextOnDecision(b.record, s.Phase)
		return
	}
	if b.Status == "unfixed" {
		v.Next = fmt.Sprintf("Return to build with mulix state transition verify-fail to fix the %s.", blockingCount(b))
		return
	}
	since := "since the blocked review"
	if b.Revision != "" {
		since = "since revision " + b.Revision
	}
	v.Next = fmt.Sprintf("Re-review incrementally %s, on the Spec axis: state what became of each listed finding, review only the changes since, then record the verdict.", since)
}

func appendLocalBlockers(ctx context.Context, v *handoffView, root string, s flow.State, event flow.Event) {
	for _, f := range guard.Run(ctx, root, s, event).Failures() {
		v.Blockers = append(v.Blockers, f.Name+": "+f.Next)
	}
}

func printHandoff(w io.Writer, v handoffView) error {
	var out strings.Builder
	fmt.Fprintln(&out, "Local handoff only: remote snapshots and integration were not checked.")
	if v.Change != "" {
		fmt.Fprintf(&out, "change: %s\nphase: %s\n", v.Change, v.Phase)
		if v.Workflow != "" {
			fmt.Fprintf(&out, "workflow: %s\n", v.Workflow)
		}
		fmt.Fprintf(&out, "context: %s\n", v.Source)
		fmt.Fprintf(&out, "approval: %s\n", v.Approval)
		for _, field := range []struct{ name, path string }{{"spec", v.Spec}, {"plan", v.Plan}, {"report", v.Report}} {
			if field.path != "" {
				fmt.Fprintf(&out, "%s: %s\n", field.name, field.path)
			}
		}
		if len(v.Ready) > 0 {
			ready := make([]string, len(v.Ready))
			for i, id := range v.Ready {
				ready[i] = fmt.Sprintf("Task %d", id)
			}
			fmt.Fprintf(&out, "ready: %s\n", strings.Join(ready, ", "))
		}
		if b := v.ReviewBlocked; b != nil {
			fmt.Fprintf(&out, "blocked review: %s", blockingCount(b))
			if b.Reviewer != "" {
				fmt.Fprintf(&out, " by %q", b.Reviewer)
			}
			if b.Revision != "" {
				fmt.Fprintf(&out, " at revision %s", b.Revision)
			}
			switch b.Status {
			case "unfixed":
				fmt.Fprintln(&out, " (unfixed: the content is the one reviewed)")
			case "awaiting-re-review":
				fmt.Fprintln(&out, " (awaiting re-review: the content changed since)")
			case "amended":
				fmt.Fprintln(&out, " (amended since: the next review covers the whole change, on both axes)")
			default:
				fmt.Fprintf(&out, " (%s)\n", b.Status)
			}
			fmt.Fprintf(&out, "  round: %s\n", describeRounds(b.record))
			if b.Decision != nil {
				fmt.Fprintf(&out, "  decision: %s\n", describeDecision(*b.Decision))
			}
			if len(b.Axes) > 0 {
				fmt.Fprintf(&out, "  axes: %s\n", strings.Join(b.Axes, ", "))
			}
			for _, finding := range b.Blocking {
				fmt.Fprintf(&out, "  - %s\n", finding)
			}
			if b.Note != "" {
				fmt.Fprintf(&out, "  note: %s\n", b.Note)
			}
		}
		if r := v.ReReview; r != nil {
			fmt.Fprintf(&out, "re-review: what the change itself did since revision %s\n", r.Since)
			for _, file := range r.Files {
				fmt.Fprintf(&out, "  - %s\n", file)
			}
			for _, note := range r.Notes {
				fmt.Fprintf(&out, "  note: %s\n", note)
			}
		}
		for _, task := range v.Tasks {
			fmt.Fprintf(&out, "Task %d: %s, %s (%s)", task.ID, task.Status, task.Title, task.Path)
			if task.Commit != "" {
				fmt.Fprintf(&out, " commit %s", task.Commit)
			}
			fmt.Fprintln(&out)
			if task.Note != "" {
				fmt.Fprintf(&out, "  %s\n", task.Note)
			}
		}
	}
	if len(v.Acceptance) > 0 {
		fmt.Fprintln(&out, "acceptance mapping, as the report has it; no test was run for this list:")
		for _, e := range v.Acceptance {
			fmt.Fprintf(&out, "  - %s: `%s` `%s`\n", e.Criterion, e.Suite, e.Test)
		}
	}
	if len(v.Owed) > 0 {
		fmt.Fprintln(&out, "owed suites; the change archives once they passed after its merge:")
		for _, o := range v.Owed {
			fmt.Fprintf(&out, "  - %s\n", o)
		}
	}
	for _, blocker := range v.Blockers {
		fmt.Fprintf(&out, "Note: %s\n", blocker)
	}
	fmt.Fprintf(&out, "Next: %s\n", v.Next)
	_, err := io.WriteString(w, out.String())
	return err
}
