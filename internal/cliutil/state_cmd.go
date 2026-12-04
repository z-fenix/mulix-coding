package cliutil

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/guard"
	"github.com/z-fenix/mulix-coding/internal/layout"
	"github.com/z-fenix/mulix-coding/internal/quality"
	"github.com/z-fenix/mulix-coding/internal/sessionctx"
	"github.com/z-fenix/mulix-coding/internal/state"
)

func newStateCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "state", Short: "Inspect and transition a change's phase state"}
	cmd.AddCommand(newStateShowCmd(), newStateTransitionCmd(), newStateSelectCmd(), newStateSetFieldCmd())
	return cmd
}

func newStateShowCmd() *cobra.Command {
	var change string
	cmd := &cobra.Command{Use: "show", Short: "Print state for the effective or explicitly requested change", RunE: func(cmd *cobra.Command, args []string) error {
		_, r, err := resolveCommandContext(cmd, change, sessionctx.Inspect)
		if err != nil {
			return err
		}
		if err := requireChange(r); err != nil {
			return err
		}
		s := *r.State
		printContextSummary(r)
		fmt.Printf("change:        %s\n", s.Change)
		fmt.Printf("phase:         %s\n", s.Phase)
		fmt.Printf("workflow:      %s\n", s.WorkflowVersion())
		fmt.Printf("branch:        %s\n", s.Branch)
		fmt.Printf("runtime_dir:   %s\n", layout.ChangeRuntimeDir(s.Change))
		fmt.Printf("artifact_layout: %s\n", s.ArtifactLayout)
		kind := "legacy"
		if s.Tracker != nil {
			kind = s.Tracker.Target.Kind
		}
		fmt.Printf("tracker:       %s\n", kind)
		fmt.Printf("tasks_dir:     %s\n", s.TasksDir)
		fmt.Printf("spec_path:     %s\n", s.SpecPath)
		fmt.Printf("tasks_path:    %s\n", s.TasksPath)
		fmt.Printf("design:        track=%s approved=%v path=%s\n", s.DesignTrack, s.DesignApproved, s.DesignPath)
		if s.WorkflowVersion() == flow.WorkflowV2 {
			fmt.Printf("spec_approved: %v\n", s.SpecApproved)
		}
		fmt.Printf("execution:     %s\n", s.ExecutionMethod)
		if s.WorkflowVersion() == flow.WorkflowV2 {
			fmt.Printf("commit_authorized: %v\n", s.CommitAuthorized)
			fmt.Printf("autonomous:    %v\n", s.Autonomous)
		}
		fmt.Printf("report_path:   %s\n", s.ReportPath)
		fmt.Printf("verify_result: %s (failures: %d)\n", s.VerifyResult, s.VerifyFailures)
		fmt.Printf("archived:      %v\n", s.Archived)
		showIntegration(s.Integration)
		if s.ReviewApproval != nil {
			fmt.Printf("review_approval: recorded by %q (contract %s; validity checked at the guard)\n", s.ReviewApproval.Reviewer, s.ReviewApproval.Subject.Contract)
		} else if !s.Archived {
			fmt.Println("review_approval: not recorded")
		}
		if b := s.ReviewBlocked; b != nil && !s.Archived {
			fmt.Printf("review_blocked: %d blocking findings by %q (validity checked at the guard)\n", len(b.Blocking), b.Reviewer)
		}
		if a := s.LatestAmendment(); a != nil {
			fmt.Printf("amendments:    %d (latest %s -> %s; reason: %q; retired runs: %d)\n", len(s.Amendments), a.From, a.To, a.Reason, len(a.RetiredRuns))
		}
		if set := s.TaskSet(); set != nil {
			fmt.Printf("task_order:    %s\n", formatTaskOrder(set.Order))
			for _, task := range set.Retired {
				if task.Path == "" {
					fmt.Printf("retired_task:  %d (unpublished reservation)\n", task.Number)
					continue
				}
				fmt.Printf("retired_task:  %d (%s)", task.Number, task.Path)
				if s.Tracker != nil {
					if issue := s.Tracker.Issues[task.Number]; issue.Published() {
						fmt.Printf(" Issue #%s (ID %s)", issue.Number, issue.ID)
					}
				}
				fmt.Println()
			}
		}
		fmt.Printf("quality_runs:  %d (latest task/stage attempts)\n", len(s.QualityRuns))
		fmt.Printf("guard_overrides: %d (recovery bypasses, not acceptance)\n", len(s.GuardOverrides))
		printNextEvents(s.WorkflowVersion(), s.Phase)
		return nil
	}}
	cmd.Flags().StringVar(&change, "change", "", "change id (defaults to effective context)")
	return cmd
}

func writableState(r sessionctx.Resolved, current flow.State) error {
	if current.Archived {
		if r.Mode == sessionctx.Session && r.Source != sessionctx.ExplicitChange {
			return fmt.Errorf("change %q is archived; select another change or unbind", current.Change)
		}
		return fmt.Errorf("archived change %q is read-only", current.Change)
	}
	return nil
}

func newStateTransitionCmd() *cobra.Command {
	var change string
	var force bool
	var reason string
	cmd := &cobra.Command{Use: "transition <event>", Short: "Check guards and advance state under the change lock", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		store, r, err := resolveCommandContext(cmd, change, sessionctx.Mutate)
		if err != nil {
			return err
		}
		if err := requireChange(r); err != nil {
			return err
		}
		from := r.Phase
		result, err := state.Update(cmd.Context(), store.Root(), r.Change, func(s *flow.State) error {
			if err := writableState(r, *s); err != nil {
				return err
			}
			from = s.Phase
			event := flow.Event(args[0])
			if _, ok := flow.Find(s.WorkflowVersion(), s.Phase, event); !ok {
				return fmt.Errorf("event %q is not legal from phase %q", event, s.Phase)
			}
			// Remote synchronization is an invariant, not recovery readiness.
			// Check it on the locked state before reporting or auditing any override.
			verified, err := checkTrackerSync(cmd.Context(), store.Root(), *s, event)
			if err != nil {
				return fmt.Errorf("tracker sync for %s: %w", event, err)
			}
			if err := recheckTrackerInputs(store.Root(), *s, verified); err != nil {
				return fmt.Errorf("tracker sync for %s: %w", event, err)
			}
			if event == flow.EventArchived && force {
				return fmt.Errorf("--force cannot archive a change; current verification and integration evidence are required")
			}
			if event == flow.EventArchiveFeedback {
				if force {
					return fmt.Errorf("--force cannot record implementation feedback")
				}
				if strings.TrimSpace(reason) == "" {
					return fmt.Errorf("archive-feedback requires an explicit --reason for implementation feedback")
				}
			}
			report := guard.Run(store.Root(), *s, event)
			if err := recheckTrackerInputs(store.Root(), *s, verified); err != nil {
				return fmt.Errorf("tracker sync for %s: %w", event, err)
			}
			if report.Passed() && event == flow.EventArchiveFeedback {
				if err := checkArchiveFeedbackPending(cmd.Context(), store.Root(), *s); err != nil {
					return err
				}
			}
			if event == flow.EventArchived && report.Passed() {
				proof, err := readArchiveEvidence(cmd.Context(), store.Root(), *s)
				if err != nil {
					return err
				}
				if err := recheckTrackerInputs(store.Root(), *s, verified); err != nil {
					return fmt.Errorf("tracker sync for %s: %w", event, err)
				}
				updated := *s.Integration
				updated.Evidence = proof
				s.Integration = &updated
			}
			printGuardReport(report)
			if !report.Passed() && !force {
				if event == flow.EventArchived {
					return fmt.Errorf("archive readiness checks failed; resolve the missing approval or verification")
				}
				return fmt.Errorf("guard checks failed for event %q (use --force with --reason for recovery; not verification)", event)
			}
			if !report.Passed() && force {
				for _, failure := range report.Failures() {
					if failure.BlocksRecovery {
						return fmt.Errorf("cannot force %q: %s", event, failure.Next)
					}
				}
				if strings.TrimSpace(reason) == "" {
					return fmt.Errorf("recovery --force requires an explicit --reason")
				}
				var checks []string
				for _, failure := range report.Failures() {
					checks = append(checks, failure.Name)
				}
				s.GuardOverrides = append(s.GuardOverrides, flow.GuardOverride{Event: event, Phase: s.Phase, Reason: strings.TrimSpace(reason), Checks: checks, At: time.Now().UTC()})
				fmt.Println("WARNING: readiness overridden for recovery; no test evidence or release qualification was created")
			}
			if event == flow.EventTasksComplete && s.LatestAmendment() != nil {
				p := s.QualityProject(store.Root())
				c, err := quality.LoadContract(p)
				if err != nil {
					return err
				}
				version, err := quality.ContractVersion(p, c)
				if err != nil {
					return err
				}
				s.LatestAmendment().ApprovedPlan = version
				build := *s
				build.Phase = flow.PhaseBuild
				if err := guard.CheckAmendment(store.Root(), build); err != nil {
					return err
				}
				if err := recheckTrackerInputs(store.Root(), *s, verified); err != nil {
					return fmt.Errorf("tracker sync for %s: %w", event, err)
				}
			}
			if report.Passed() {
				if err := recordApprovedInputs(store.Root(), s, event); err != nil {
					return err
				}
				if err := recheckTrackerInputs(store.Root(), *s, verified); err != nil {
					return fmt.Errorf("tracker sync for %s: %w", event, err)
				}
			}
			if event == flow.EventArchiveFeedback {
				s.RecordArchiveFeedback(strings.TrimSpace(reason), time.Now().UTC())
			}
			next, err := flow.Apply(*s, event)
			if err == nil {
				*s = next
			}
			return err
		}, func(next flow.State) error {
			if next.Phase != flow.PhaseArchive || !next.Archived {
				return nil
			}
			cleared, err := store.ClearActiveIf(cmd.Context(), next.Change)
			if cleared {
				fmt.Printf("cleared active change (was %q; now archived)\n", next.Change)
			}
			return err
		})
		if result.Saved {
			printContextSummary(r)
			fmt.Printf("transitioned %q: %s -> %s\n", r.Change, from, result.State.Phase)
			printNextEvents(result.State.WorkflowVersion(), result.State.Phase)
		}
		if err != nil && result.Saved {
			return fmt.Errorf("state saved; post-save cleanup failed: %w", err)
		}
		return err
	}}
	cmd.Flags().StringVar(&change, "change", "", "change id (must match a session's effective context)")
	cmd.Flags().BoolVar(&force, "force", false, "skip readiness guards for a legal transition (recovery only)")
	cmd.Flags().StringVar(&reason, "reason", "", "required explanation when --force bypasses failed readiness")
	return cmd
}

func newStateSelectCmd() *cobra.Command {
	var global bool
	cmd := &cobra.Command{Use: "select <change>", Short: "Select for this session, or global active with --global", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		store, err := sessionctx.Open(".")
		if err != nil {
			return err
		}
		id, err := sessionIdentity(cmd, os.LookupEnv)
		if err != nil {
			return err
		}
		target, err := store.PrepareSelection(cmd.Context(), id, global)
		if err != nil {
			return err
		}
		selected, err := store.Select(cmd.Context(), target, args[0])
		if err != nil {
			return err
		}
		printSelection(selected)
		return nil
	}}
	cmd.Flags().BoolVar(&global, "global", false, "update global active without changing session bindings")
	return cmd
}

func newStateSetFieldCmd() *cobra.Command {
	var change string
	cmd := &cobra.Command{
		Use: "set <field> <value>", Short: "Set an allowed artifact-path or flag field without changing phase",
		Long: "Set spec_path, tasks_path, report_path, clarify_skipped, design_track, design_path, design_approved, execution_method, spec_approved (workflow v2 specify only), commit_authorized (workflow v2 tasks or build only), verify_result or archive_confirmation. Use transition to advance phases.",
		Args: cobra.ExactArgs(2), RunE: func(cmd *cobra.Command, args []string) error {
			store, r, err := resolveCommandContext(cmd, change, sessionctx.Mutate)
			if err != nil {
				return err
			}
			if err := requireChange(r); err != nil {
				return err
			}
			_, err = state.Update(cmd.Context(), store.Root(), r.Change, func(s *flow.State) error {
				if err := writableState(r, *s); err != nil {
					return err
				}
				return setField(s, args[0], args[1])
			}, nil)
			if err != nil {
				return err
			}
			printContextSummary(r)
			fmt.Printf("set %s=%s on %q\n", args[0], args[1], r.Change)
			return nil
		},
	}
	cmd.Flags().StringVar(&change, "change", "", "change id (must match a session's effective context)")
	return cmd
}

func setField(s *flow.State, field, value string) error {
	if s.ArtifactLayout == flow.RuntimeIssuesLayout && (field == "spec_path" || field == "tasks_path" || field == "report_path") {
		return fmt.Errorf("%s is pinned for runtime-issues-v1 changes", field)
	}
	switch field {
	case "spec_path":
		s.SpecPath = value
	case "tasks_path":
		s.TasksPath = value
	case "report_path":
		s.ReportPath = value
	case "clarify_skipped":
		b, err := parseBool(value)
		if err != nil {
			return err
		}
		s.ClarifySkipped = b
	case "design_track":
		if !flow.DesignTrack(value).Valid() {
			return fmt.Errorf("design_track must be one of %v, got %q", flow.DesignTracks, value)
		}
		if flow.DesignTrack(value) == flow.TrackBounded && !s.CanDowngradeTrack() {
			return fmt.Errorf("the design track only moves up: a confirmed or amended architectural change stays architectural")
		}
		s.DesignTrack = flow.DesignTrack(value)
	case "design_path":
		s.DesignPath = value
	case "spec_approved":
		if s.WorkflowVersion() != flow.WorkflowV2 {
			return fmt.Errorf("spec_approved applies only to workflow v2 changes; v1 changes approve their design")
		}
		if s.Phase != flow.PhaseSpecify {
			return fmt.Errorf("record spec confirmation in specify, not %s", s.Phase)
		}
		b, err := parseBool(value)
		if err != nil {
			return err
		}
		s.SpecApproved = b
	case "commit_authorized":
		if s.WorkflowVersion() != flow.WorkflowV2 {
			return fmt.Errorf("commit_authorized applies only to workflow v2 changes; v1 changes authorize each commit")
		}
		// Tasks takes it with the task confirmation; build asks when that
		// confirmation did not happen (a bounded local change has none).
		if s.Phase != flow.PhaseTasks && s.Phase != flow.PhaseBuild {
			return fmt.Errorf("record commit authorization with the task confirmation or in build, not %s", s.Phase)
		}
		b, err := parseBool(value)
		if err != nil {
			return err
		}
		s.CommitAuthorized = b
	case "design_approved":
		b, err := parseBool(value)
		if err != nil {
			return err
		}
		s.DesignApproved = b
	case "execution_method":
		if !flow.ExecutionMethod(value).Valid() {
			return fmt.Errorf("execution_method must be one of %v, got %q", flow.ExecutionMethods, value)
		}
		// Parallel integrates each task as commits on the change's branch.
		if flow.ExecutionMethod(value) == flow.ExecParallel && (s.WorkflowVersion() != flow.WorkflowV2 || !s.CommitAuthorized) {
			return fmt.Errorf("parallel execution needs a workflow v2 change with commit_authorized: true, because each task is integrated as commits")
		}
		s.ExecutionMethod = flow.ExecutionMethod(value)
	case "verify_result":
		switch value {
		case string(flow.VerifyPending), string(flow.VerifyPass), string(flow.VerifyFail):
			s.VerifyResult = flow.VerifyResult(value)
		default:
			return fmt.Errorf("verify_result must be one of pending|pass|fail, got %q", value)
		}
	case "archive_confirmation":
		switch value {
		case string(flow.ArchivePending), string(flow.ArchiveConfirmed):
			s.ArchiveConfirmation = flow.ArchiveConfirmation(value)
		default:
			return fmt.Errorf("archive_confirmation must be one of pending|confirmed, got %q", value)
		}
	default:
		return fmt.Errorf("unknown or unsettable field %q", field)
	}
	return nil
}

func parseBool(value string) (bool, error) {
	switch value {
	case "true":
		return true, nil
	case "false":
		return false, nil
	default:
		return false, fmt.Errorf("expected true|false, got %q", value)
	}
}
