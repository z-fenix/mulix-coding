package cliutil

import (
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
	// "awaiting-re-review" once it changed, and "unknown" when the current
	// content cannot be read for comparison.
	Status string `json:"status"`
	Note   string `json:"note,omitempty"`
	// Round counts the reviews in a row that blocked the change. From the
	// second on a human decides how it goes on; AwaitsDecision holds until
	// Decision records it (ADR 0015).
	Round          int                     `json:"round"`
	AwaitsDecision bool                    `json:"awaits_decision,omitempty"`
	Decision       *quality.ReviewDecision `json:"decision,omitempty"`

	record *quality.ReviewBlock
}

type handoffView struct {
	Change   string        `json:"change,omitempty"`
	Phase    flow.Phase    `json:"phase,omitempty"`
	Workflow flow.Workflow `json:"workflow,omitempty"`
	// CommitAuthorized is reported for v2 changes in build only.
	CommitAuthorized *bool               `json:"commit_authorized,omitempty"`
	Source           sessionctx.Source   `json:"source"`
	LocalOnly        bool                `json:"local_only"`
	Archived         bool                `json:"archived"`
	Spec             string              `json:"spec,omitempty"`
	Design           string              `json:"design,omitempty"`
	DesignApproved   bool                `json:"design_approved"`
	Plan             string              `json:"plan,omitempty"`
	Ledger           string              `json:"ledger,omitempty"`
	Report           string              `json:"report,omitempty"`
	Next             string              `json:"next"`
	NextTask         int                 `json:"next_task,omitempty"`
	Blockers         []string            `json:"blockers,omitempty"`
	Tasks            []guard.HandoffTask `json:"tasks,omitempty"`
	// Light marks a light change: the spec is its whole plan, so it lists no
	// tasks, ledger or receipts (ADR 0016).
	Light bool `json:"light,omitempty"`
	// Ready is the frontier: every task whose blockers have verified
	// completion and that has not started closing. Parallel execution
	// dispatches from it.
	Ready []int `json:"ready,omitempty"`
	// ReviewBlocked is listed until an approval replaces it or the change
	// is archived.
	ReviewBlocked *handoffBlockedReview `json:"review_blocked,omitempty"`
	// Owed lists the suites the change has to pass after its merge.
	Owed []string `json:"owed,omitempty"`
	// Acceptance and CheckedTasks are the Spec axis's input in verify: the
	// report's acceptance mapping, with the tests no task registered marked,
	// and the tasks that closed without a RED (ADR 0017). No test ran for it.
	Acceptance   []quality.AcceptanceEntry `json:"acceptance,omitempty"`
	CheckedTasks []quality.CheckedTask     `json:"checked_tasks,omitempty"`
}

func newHandoffCmd() *cobra.Command {
	var change string
	var jsonOutput bool
	cmd := &cobra.Command{Use: "handoff", Short: "Summarize local task evidence and the next action without advancing", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			store, r, err := resolveCommandContext(cmd, change, sessionctx.InspectReadOnly)
			if err != nil {
				return err
			}
			v := readHandoff(store.Root(), r)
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

func readHandoff(root string, r sessionctx.Resolved) handoffView {
	v := handoffView{Change: r.Change, Phase: r.Phase, Source: r.Source, LocalOnly: true}
	if r.State == nil {
		v.Next = "No current change. Identify the intended change before resuming delivery."
		return v
	}
	s := *r.State
	v.Workflow = s.Workflow
	if s.Phase == flow.PhaseBuild && !s.Archived {
		authorized := s.CommitAuthorized
		v.CommitAuthorized = &authorized
	}
	v.Archived, v.Spec, v.Design, v.DesignApproved = s.Archived, s.SpecPath, s.DesignPath, s.DesignApproved
	v.Plan, v.Report = s.PlanPath(), s.ReportPath
	if s.Light() {
		v.Light, v.Plan = true, ""
	}
	if s.Archived {
		v.Next = "Archived change: read historical evidence only."
		return v
	}
	v.ReviewBlocked = readBlockedReview(root, s)
	for _, o := range unpaidSuites(s) {
		v.Owed = append(v.Owed, describeOwed(root, s, o))
	}
	switch s.Phase {
	case flow.PhaseBuild:
		rows, ledger, note, err := guard.HandoffTasks(root, s)
		if err != nil {
			v.Blockers = append(v.Blockers, err.Error())
			v.Next = "Restore or clarify the approved task inputs before resuming Build."
			return v
		}
		v.Tasks, v.Ledger = rows, ledger
		for _, task := range rows {
			if task.Status == "ready" {
				v.Ready = append(v.Ready, task.ID)
			}
		}
		if note != "" {
			v.Blockers = append(v.Blockers, note)
		}
		if !s.Execution().Valid() {
			v.Blockers = append(v.Blockers, "No recorded executor; use the Build skill's selection rules.")
			v.Next = "Use the normal Build setup to select an executor before resuming tasks."
			return v
		}
		if note != "" {
			v.Next = "Restore the owning ledger before resuming tasks."
			return v
		}
		for _, task := range rows {
			switch task.Status {
			case "complete":
				continue
			case "ready":
				v.NextTask = task.ID
				v.Next = fmt.Sprintf("Resume Task %d from its first verification and recorded evidence.", task.ID)
			case "record":
				v.NextTask = task.ID
				v.Next = fmt.Sprintf("Record Task %d's current receipt through the executor; do not rerun it for handoff.", task.ID)
			default:
				v.Next = fmt.Sprintf("Resolve Task %d's prerequisites or input diagnostics before starting later tasks.", task.ID)
			}
			return v
		}
		v.Next = "Active task evidence and closure agree locally. Advance with mulix state transition build-complete; it runs the guard itself."
		fix := "under the tasks that own them, and take their receipts before build-complete"
		if v.Light {
			v.Next = "Build the spec's criteria test-first with the project's own test commands, then run mulix state transition build-complete."
			fix = "test-first, then run mulix state transition build-complete"
		}
		if b := v.ReviewBlocked; b != nil && b.Status == "unfixed" && !b.record.Waived() {
			v.Next = fmt.Sprintf("Fix the %s from the blocked review in one batch, %s.", blockingCount(b), fix)
		}
	case flow.PhaseVerify:
		appendLocalBlockers(&v, root, s, flow.EventVerifyPass)
		if err := readAcceptance(&v, root, s); err != nil {
			v.Blockers = append(v.Blockers, "report: "+err.Error())
		}
		v.Next = "Check current review and final test evidence through the normal Verify phase."
		nextAfterBlockedReview(&v)
	case flow.PhaseArchive:
		appendLocalBlockers(&v, root, s, flow.EventArchived)
		v.Next = "Check the approved target and actual integration through the normal Archive phase."
		nextAfterBlockedReview(&v)
	default:
		v.Next = fmt.Sprintf("Resume %s from the recorded inputs; mulix state transition runs the phase's guard itself.", s.Phase)
	}
	return v
}

// readAcceptance lists what the review weighs before any final run. A change
// whose plan declares its tests has no mapping.
func readAcceptance(v *handoffView, root string, s flow.State) error {
	p := s.QualityProject(root)
	if p.TasksDir == "" {
		return nil
	}
	c, err := quality.LoadContract(p)
	if err != nil {
		return err
	}
	v.CheckedTasks = quality.CheckedTasks(c, s.QualityRuns)
	report, err := quality.ReadProjectFile(root, s.ReportPath)
	if err != nil {
		return fmt.Errorf("the report cannot be read yet: %w", err)
	}
	mapping, err := quality.ParseAcceptanceMap(report)
	if err != nil {
		return err
	}
	v.Acceptance = c.MarkUnregistered(s.QualityRuns, mapping)
	return quality.CheckAcceptanceMap(p, c, mapping)
}

func readBlockedReview(root string, s flow.State) *handoffBlockedReview {
	b := s.ReviewBlocked
	if b == nil {
		return nil
	}
	view := &handoffBlockedReview{Reviewer: b.Reviewer, Revision: b.Revision, Axes: b.Axes, Blocking: b.Blocking, Status: "unfixed",
		Round: b.Rounds(), AwaitsDecision: b.AwaitsDecision(), Decision: b.Decision, record: b}
	p := s.QualityProject(root)
	// The findings live in the report; state binds them by digest.
	if v, err := quality.BlockedVerdict(p, b); err == nil {
		view.Reviewer, view.Axes, view.Blocking = v.Reviewer, v.BlockedAxes, v.Blocking
	} else if b.Verdict != "" {
		view.Status, view.Note = "unknown", err.Error()
		return view
	}
	c, err := quality.LoadContract(p)
	var subject quality.ReviewSubject
	if err == nil {
		subject, err = quality.CurrentReviewSubject(p, c)
	}
	switch {
	case err != nil:
		view.Status, view.Note = "unknown", "the current content could not be compared with the reviewed content: "+err.Error()
	case subject != b.Subject:
		view.Status = "awaiting-re-review"
	}
	return view
}

func blockingCount(b *handoffBlockedReview) string {
	if len(b.Blocking) == 1 {
		return "1 blocking finding"
	}
	return fmt.Sprintf("%d blocking findings", len(b.Blocking))
}

// nextAfterBlockedReview points Verify and Archive at the blocked review:
// back to build while it is unfixed, otherwise at the incremental re-review.
func nextAfterBlockedReview(v *handoffView) {
	b := v.ReviewBlocked
	if b == nil {
		return
	}
	if b.AwaitsDecision {
		v.Next = "Stop: " + b.record.CheckDecided().Error() + "."
		return
	}
	if b.record.Waived() {
		v.Next = nextOnDecision(b.record)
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
	v.Next = fmt.Sprintf("Re-review incrementally %s: confirm each listed finding is resolved, review only the changes since, then record the verdict.", since)
}

func appendLocalBlockers(v *handoffView, root string, s flow.State, event flow.Event) {
	for _, f := range guard.Run(root, s, event).Failures() {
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
		if v.CommitAuthorized != nil {
			if *v.CommitAuthorized {
				fmt.Fprintln(&out, "commits: authorized on this change's branch; push, PR and merge need their own approval")
			} else {
				fmt.Fprintln(&out, "commits: not authorized; ask once before committing task work")
			}
		}
		if v.Light {
			fmt.Fprintln(&out, "light change: the spec is the whole plan; no Issue, task receipts or ledger")
		}
		for _, field := range []struct{ name, path string }{{"spec", v.Spec}, {"design", v.Design}, {"plan", v.Plan}, {"ledger", v.Ledger}, {"report", v.Report}} {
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
			fmt.Fprintf(&out, "blocked review: %s by %q", blockingCount(b), b.Reviewer)
			if b.Revision != "" {
				fmt.Fprintf(&out, " at revision %s", b.Revision)
			}
			switch b.Status {
			case "unfixed":
				fmt.Fprintln(&out, " (unfixed: the content is the one reviewed)")
			case "awaiting-re-review":
				fmt.Fprintln(&out, " (awaiting re-review: the content changed since)")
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
			findings := b.Blocking
			if len(findings) == 0 && b.Decision != nil {
				findings = b.Decision.Waived // the report already moved them
			}
			for _, finding := range findings {
				fmt.Fprintf(&out, "  - %s\n", finding)
			}
			if b.Note != "" {
				fmt.Fprintf(&out, "  note: %s\n", b.Note)
			}
		}
		var changed []string
		for _, task := range v.Tasks {
			if len(task.ChangedSuites) > 0 {
				changed = append(changed, fmt.Sprintf("Task %d (%s)", task.ID, strings.Join(task.ChangedSuites, ", ")))
			}
		}
		if len(changed) > 0 {
			fmt.Fprintf(&out, "suites changed since their receipts: %s\n", strings.Join(changed, "; "))
		}
		for _, task := range v.Tasks {
			fmt.Fprintf(&out, "Task %d: %s (%s)", task.ID, task.Status, task.Path)
			if task.Receipt != "" {
				fmt.Fprintf(&out, " receipt %s", task.Receipt)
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
			fmt.Fprintf(&out, "  - %s: `%s` `%s`", e.Criterion, e.Suite, e.Test)
			if e.Unregistered {
				fmt.Fprint(&out, " (not registered by a task)")
			}
			fmt.Fprintln(&out)
		}
	}
	if len(v.CheckedTasks) > 0 {
		fmt.Fprintln(&out, "tasks closed by CHECK, without a RED; weigh each reason:")
		for _, c := range v.CheckedTasks {
			fmt.Fprintf(&out, "  - Task %d: CHECK %s: %s\n", c.Task, c.ID, c.Reason)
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
