package cliutil

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/quality"
	"github.com/z-fenix/mulix-coding/internal/sessionctx"
	"github.com/z-fenix/mulix-coding/internal/state"
)

func newAmendmentCmd() *cobra.Command {
	var change, expect, reason, order string
	var dryRun bool
	var first int
	cmd := &cobra.Command{Use: "amend <specify|design|tasks>", Short: "Confirm a same-goal amendment to an earlier phase", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		if dryRun == (expect != "") {
			return fmt.Errorf("use --dry-run to review the amendment and --expect TOKEN to confirm it")
		}
		if strings.TrimSpace(reason) == "" {
			return fmt.Errorf("amend requires a reason explaining what changed and why the delivery goal is unchanged")
		}
		to := flow.Phase(args[0])
		if cmd.Flags().Changed("from-task") && (first < 1 || to != flow.PhaseTasks) {
			return fmt.Errorf("--from-task must be a positive task ID and is only for a Tasks amendment")
		}
		if cmd.Flags().Changed("task-order") && (to != flow.PhaseTasks || strings.TrimSpace(order) == "") {
			return fmt.Errorf("--task-order requires a nonempty list and a Tasks amendment")
		}
		mode := sessionctx.Mutate
		if dryRun {
			mode = sessionctx.InspectReadOnly
		}
		store, r, err := resolveCommandContext(cmd, change, mode)
		if err != nil {
			return err
		}
		if err := requireChange(r); err != nil {
			return err
		}
		root, ctx := store.Root(), cmd.Context()
		suggested := flow.Amendment{To: to, Reason: strings.TrimSpace(reason), FirstAffected: first}
		if dryRun {
			a, token, err := amendmentPreview(ctx, root, *r.State, suggested, order)
			if err != nil {
				return err
			}
			printAmendment(r.Change, *r.State, a, token)
			return nil
		}
		_, err = state.Update(ctx, root, r.Change, func(s *flow.State) error {
			a, token, err := amendmentPreview(ctx, root, *s, suggested, order)
			if err != nil {
				return err
			}
			if token != expect {
				return fmt.Errorf("amendment token is stale; preview the exact current inputs and impact again")
			}
			a.At = time.Now().UTC()
			s.BeginAmendment(a)
			return nil
		}, nil)
		if err != nil {
			return err
		}
		fmt.Printf("recorded amendment for %s; resume in %s\n", r.Change, to)
		return nil
	}}
	cmd.Flags().StringVar(&change, "change", "", "change id (defaults to effective context)")
	cmd.Flags().StringVar(&reason, "reason", "", "reason for revising the same delivery goal")
	cmd.Flags().IntVar(&first, "from-task", 0, "earliest affected task ID; retain only independently unchanged predecessors")
	cmd.Flags().StringVar(&order, "task-order", "", "desired active task IDs in order, using new for each fresh task")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "preview without changing state")
	cmd.Flags().StringVar(&expect, "expect", "", "token for the reviewed amendment")
	return cmd
}

func amendmentPreview(ctx context.Context, root string, s flow.State, a flow.Amendment, order string) (flow.Amendment, string, error) {
	prior := s.LatestAmendment()
	reopenedTasks := !s.Archived && order != "" && a.To == flow.PhaseTasks && s.Phase == flow.PhaseTasks &&
		prior != nil && prior.ApprovedPlan == "" && len(prior.Before.Tasks) > 0
	if err := s.CheckAmendmentTarget(a.To); err != nil && !reopenedTasks {
		return a, "", err
	}
	if err := checkArchiveFeedbackPending(ctx, root, s); err != nil {
		return a, "", err
	}
	if s.SingleTask && (a.FirstAffected > 0 || order != "") {
		return a, "", fmt.Errorf("a single-task change has no task order to revise; mulix amend tasks plans its tasks again")
	}
	superseding := reopenedTasks && prior.TaskSet != nil
	var in quality.AmendmentInputs
	var remotePlanVerified bool
	if superseding {
		var err error
		in, err = readSupersedingDraft(ctx, root, s, prior)
		if err != nil {
			return a, "", fmt.Errorf("recheck open task-set amendment: %w", err)
		}
		if s.ApprovedInputs != nil {
			// The confirmed draft order replaces the former active inventory,
			// not the already-approved specification or design.
			approved := *s.ApprovedInputs
			approved.Tasks = nil
			s.ApprovedInputs = &approved
		}
	} else {
		event := flow.EventSpecComplete
		if !flow.IsBefore(s.Phase, flow.PhaseBuild) || (s.Tracker != nil && len(s.Tracker.Issues) > 1) {
			event = flow.EventTasksComplete
		}
		verified, err := checkTrackerSync(ctx, root, s, event)
		if err != nil {
			return a, "", fmt.Errorf("tracker sync for amendment: %w", err)
		}
		in, err = quality.ReadAmendmentInputs(s.QualityProject(root))
		if err != nil {
			return a, "", err
		}
		if err := recheckTrackerInputs(root, s, verified); err != nil {
			return a, "", fmt.Errorf("tracker sync for amendment: %w", err)
		}
		remotePlanVerified = len(verified) > 1
	}
	if err := checkApprovedAmendmentInputs(root, s, a.To, in, remotePlanVerified); err != nil {
		return a, "", err
	}
	if prior := s.LatestAmendment(); prior != nil && prior.TaskSet == nil && len(prior.Before.Tasks) > 0 && !quality.SameTaskSet(prior.Before, in) {
		return a, "", fmt.Errorf("restore the original task set before amending it again")
	}
	if !flow.IsBefore(s.Phase, flow.PhaseBuild) && len(in.Tasks) == 0 && !s.SingleTask {
		return a, "", fmt.Errorf("restore the existing task set before beginning this amendment")
	}
	a.From, a.Before = s.Phase, in
	bound := len(in.Tasks)
	if a.FirstAffected > 0 {
		bound = slices.IndexFunc(in.Tasks, func(t quality.TaskInput) bool { return t.Number == a.FirstAffected })
		if bound < 0 {
			return a, "", fmt.Errorf("earliest affected task ID must be in the existing active plan")
		}
		if bound > 0 && (s.ArtifactLayout != flow.RuntimeIssuesLayout || in.Policy.Path == "") {
			return a, "", fmt.Errorf("retaining predecessors requires an existing native task set and a current quality policy")
		}
	}
	if order != "" {
		set, common, err := quality.ProposeTaskSet(in.Tasks, s.TaskSet(), order)
		if err != nil {
			return a, "", err
		}
		a.TaskSet = set
		if reopenedTasks {
			bound = min(bound, len(prior.RetainedPrefix()))
		}
		if s.ArtifactLayout == flow.RuntimeIssuesLayout && in.Policy.Path != "" {
			a.KeepPrefix = min(common, bound)
		}
	}
	payload, err := json.Marshal([]any{"mulix.amendment.v2", root, s.Change, s.UpdatedAt, a.From, a.To, a.Reason, a.FirstAffected, a.TaskSet, a.KeepPrefix, in, s.Tracker, s.Integration})
	if err != nil {
		return a, "", err
	}
	return a, quality.Digest(payload), nil
}

func printAmendment(change string, s flow.State, a flow.Amendment, token string) {
	fmt.Printf("change: %s\nreturn: %s -> %s\nreason: %s\n", change, a.From, a.To, a.Reason)
	fmt.Println("Preserve: change identity, delivery target and existing Issue bindings.")
	if a.TaskSet != nil {
		var added, retired []int
		for _, id := range a.TaskSet.Order {
			if !slices.ContainsFunc(a.Before.Tasks, func(t quality.TaskInput) bool { return t.Number == id }) {
				added = append(added, id)
			}
		}
		for _, old := range a.Before.Tasks {
			if !a.TaskSet.Active(old.Number) {
				retired = append(retired, old.Number)
			}
		}
		keep := "keep old bindings and history"
		if s.Tracker != nil && s.Tracker.Target.Kind != "markdown" && len(retired) != 0 {
			keep += "; tracker publish tasks then closes their Issues as not planned"
		}
		fmt.Printf("Active task order: %s\nNew task IDs: %v\nRetire task IDs: %v (%s)\n", formatTaskOrder(a.TaskSet.Order), added, retired, keep)
	} else if s.Light() {
		fmt.Println("Upgrade: write the full spec for the human to confirm, then plan its tasks; behavior already written closes by CHECK.")
	} else if s.SingleTask {
		fmt.Println("Replan: the spec was the one task; write the task cards, numbered from 1.")
	} else {
		fmt.Println("Preserve: the existing task set and order.")
	}
	if a.To == flow.PhaseDesign && s.DesignTrack == flow.TrackBounded {
		fmt.Println("Reclassify: bounded -> architectural (the design track only moves up)")
	}
	if s.Light() {
		fmt.Println("Reclassify: light -> bounded or architectural (the design track only moves up)")
	} else if a.To == flow.PhaseSpecify && s.DesignTrack != "" {
		fmt.Printf("Reconfirm: the revised spec; the design track stays %s\n", s.DesignTrack)
	}
	if a.To == flow.PhaseSpecify || a.To == flow.PhaseDesign {
		fmt.Println("Reapprove: revised design and affected specification/plan.")
	} else if s.DesignApproved {
		fmt.Println("Preserve: the unchanged design approval; review the revised plan before execution.")
	}
	if prefix := a.RetainedPrefix(); len(prefix) > 0 {
		var ids []int
		for _, task := range prefix {
			ids = append(ids, task.Number)
		}
		fmt.Printf("Eligible to retain: Task IDs %s, only if their inputs and dependencies are unchanged. Retest all other active tasks.\n", formatTaskOrder(ids))
	} else {
		fmt.Println("Retest: every active task against the revised inputs.")
	}
	if n := len(s.BaselineWaivers); n > 0 {
		fmt.Printf("Void: %d baseline waiver(s); a failure that remains needs a new decision.\n", n)
	}
	if n := len(s.OwedSuites); n > 0 {
		fmt.Printf("Void: %d decision(s) to owe a suite; a suite whose environment is still missing needs a new one.\n", n)
	}
	fmt.Printf("Retire: final verification, whole-change review and prepared integration.\ntoken: %s\n", token)
}

func formatTaskOrder(ids []int) string {
	order := make([]string, len(ids))
	for i, id := range ids {
		order[i] = strconv.Itoa(id)
	}
	return strings.Join(order, ",")
}
