package cliutil

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"
	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/guard"
	"github.com/z-fenix/mulix-coding/internal/sessionctx"
)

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
	// Ready is the frontier: every task whose blockers have verified
	// completion and that has not started closing. Parallel execution
	// dispatches from it.
	Ready []int `json:"ready,omitempty"`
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
	v.Workflow = s.WorkflowVersion()
	if v.Workflow == flow.WorkflowV2 && s.Phase == flow.PhaseBuild && !s.Archived {
		authorized := s.CommitAuthorized
		v.CommitAuthorized = &authorized
	}
	v.Archived, v.Spec, v.Design, v.DesignApproved = s.Archived, s.SpecPath, s.DesignPath, s.DesignApproved
	v.Plan, v.Report = s.PlanPath(), s.ReportPath
	if s.Archived {
		v.Next = "Archived change: read historical evidence only."
		return v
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
		if !s.ExecutionMethod.Valid() {
			v.Blockers = append(v.Blockers, "No recorded executor; use the Build skill's selection rules.")
			v.Next = "Use the normal Build setup to select an executor before resuming tasks."
			return v
		}
		if note != "" {
			v.Next = "Use the Build executor to initialize or restore the owning ledger before resuming tasks."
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
		v.Next = "Active task evidence and closure agree locally. Use the normal build-complete guard."
	case flow.PhaseVerify:
		appendLocalBlockers(&v, root, s, flow.EventVerifyPass)
		v.Next = "Check current review and final test evidence through the normal Verify phase."
	case flow.PhaseArchive:
		appendLocalBlockers(&v, root, s, flow.EventArchived)
		v.Next = "Check the approved target and actual integration through the normal Archive phase."
	default:
		v.Next = fmt.Sprintf("Resume %s using the recorded inputs and its normal guard.", s.Phase)
	}
	return v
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
	for _, blocker := range v.Blockers {
		fmt.Fprintf(&out, "Note: %s\n", blocker)
	}
	fmt.Fprintf(&out, "Next: %s\n", v.Next)
	_, err := io.WriteString(w, out.String())
	return err
}
