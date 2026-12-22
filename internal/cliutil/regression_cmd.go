package cliutil

import (
	"context"
	"fmt"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/quality"
	"github.com/z-fenix/mulix-coding/internal/sessionctx"
	"github.com/z-fenix/mulix-coding/internal/state"
	"github.com/z-fenix/mulix-coding/internal/tracker"
)

// newRegressionCmd runs the full backstop (全量兜底, ADR 0015) on this machine,
// for a project whose final run need not run every test.
func newRegressionCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "regression", Short: "Run every test on the target branch after a change merged, as archive needs"}
	cmd.AddCommand(newRegressionRunCmd())
	return cmd
}

func newRegressionRunCmd() *cobra.Command {
	var change, checkout string
	cmd := &cobra.Command{
		Use: "run", Short: "Run the quality policy's regression command in a worktree of the target branch",
		Long: `Run the quality policy's regression command in DIR: a clean worktree of this
repository at the change's merge result or a later commit of the policy's base,
with its dependencies installed. mulix neither creates nor removes it, and never
fetches.

The result stays in the user cache directory (or MULIX_REGRESSION_DIR), by
repository, commit and command: every change whose merge result that commit
contains may archive on it. Archive copies the one it uses into the change's
state. A failing test the target branch had before the change merged may be
waived like a final run's: mulix baseline run, then the human's mulix baseline
waive.`,
		Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
			if strings.TrimSpace(checkout) == "" {
				return fmt.Errorf("name a worktree of the target branch after the merge with --checkout DIR")
			}
			_, r, err := resolveCommandContext(cmd, change, sessionctx.Inspect)
			if err != nil {
				return err
			}
			if err := requireChange(r); err != nil {
				return err
			}
			if err := requireRegressionPhase(*r.State); err != nil {
				return err
			}
			// It fights over databases and ports like a final run (ADR 0013).
			release, err := holdVerifyLock(cmd, "mulix regression run", r.State.Change)
			if err != nil {
				return err
			}
			defer release()
			return executeRegression(cmd, change, checkout)
		},
	}
	cmd.Flags().StringVar(&change, "change", "", "change id (must match effective session context)")
	cmd.Flags().StringVar(&checkout, "checkout", "", "clean worktree at the merge result or a later commit of the target branch, prepared by you")
	return cmd
}

func requireRegressionPhase(s flow.State) error {
	if s.Phase != flow.PhaseArchive || s.Archived {
		return fmt.Errorf("the full backstop runs once the change merged, in its archive phase; this change is in %s", s.Phase)
	}
	return nil
}

func executeRegression(cmd *cobra.Command, change, checkout string) error {
	store, r, err := resolveCommandContext(cmd, change, sessionctx.Inspect)
	if err != nil {
		return err
	}
	if err := requireChange(r); err != nil {
		return err
	}
	s, root := *r.State, store.Root()
	if err := requireRegressionPhase(s); err != nil {
		return err
	}
	policy, err := quality.LoadPolicy(root)
	if err != nil {
		return err
	}
	proof, err := readArchiveEvidence(cmd.Context(), root, s)
	if err != nil {
		return fmt.Errorf("the full backstop needs the change's merge result: %w", err)
	}
	result, err := quality.RunRegression(cmd.Context(), s.QualityProject(root), policy, checkout, proof.ResultOID, path.Join(r.ScratchDir, "verification"), cmd.ErrOrStderr())
	if err != nil {
		return err
	}
	fmt.Printf("Full backstop of change %s, merged as %s:\n- %s\n", r.Change, proof.ResultOID, result)
	fmt.Printf("Output: %s-regression-stdout.log and -stderr.log\n", result.Output)
	if result.Passed() {
		fmt.Println("Kept for every change merged into that commit. Run mulix state transition archived.")
		return nil
	}
	if result.Suite.Incomplete != "" {
		return fmt.Errorf("the full backstop did not finish, and no test failed: %s; find out why, then run it again", strings.Join(strings.Fields(result.Suite.Error), " "))
	}
	if why := result.Broken(); why != "" {
		return fmt.Errorf("the full backstop broke: %s; no waiver covers that, so fix the run and run it again", strings.Join(strings.Fields(why), " "))
	}
	fmt.Printf("\nA failure the change caused is fixed in a new change; once that merged, run the full backstop again and archive this one.\n"+
		"For a failure the target branch had before the merge, show the human:\nmulix baseline run --checkout DIR, with DIR a worktree at %s\n",
		quality.RegressionBaseHint(cmd.Context(), root, proof.ResultOID, beforeMerge(s)))
	return fmt.Errorf("the full backstop failed: %s", strings.Join(result.Failures(nil), ", "))
}

// beforeMerge is the target's commit before the change merged, when a local
// target recorded it.
func beforeMerge(s flow.State) string {
	if s.Integration == nil || s.Integration.Candidate == nil {
		return ""
	}
	return s.Integration.Candidate.BeforeOID
}

// regressionBase checks a commit for a baseline run of the full backstop's
// failures: one the target branch had before the change merged as merged.
func regressionBase(ctx context.Context, root string, s flow.State, merged string) func(string) error {
	return func(commit string) error {
		return quality.CheckRegressionBase(ctx, root, commit, merged, s.Integration.Candidate.OID, beforeMerge(s))
	}
}

// checkRegression requires, when the quality policy declares a full
// backstop, that every test passed on merged, the change's merge result, or a
// later commit of the target branch, and returns what archive keeps of it
// (ADR 0015). Either source is enough. Waivers it passes on need their open
// tracking Issue now: archive is the last time anyone asks.
func checkRegression(ctx context.Context, root string, s flow.State, merged string, mergedAt time.Time) (*quality.RegressionEvidence, error) {
	policy, err := quality.LoadPolicy(root)
	if err != nil {
		return nil, err
	}
	reg := policy.Regression
	if reg == nil {
		return nil, nil
	}
	var seen []string
	if len(reg.Command) > 0 {
		evidence, notes, err := localBackstop(ctx, root, s, policy, merged)
		if evidence != nil || err != nil {
			return evidence, err
		}
		seen = append(seen, notes...)
	}
	if reg.Workflow != "" {
		evidence, notes := workflowBackstop(ctx, s, reg.Workflow, merged, mergedAt)
		if evidence != nil {
			return evidence, nil
		}
		seen = append(seen, notes...)
	}
	advice := "Wait for the workflow to finish or re-run it"
	if len(reg.Command) > 0 {
		advice = fmt.Sprintf("Run every test here with mulix regression run --checkout DIR, in a worktree at %s or a later commit of %s", merged, policy.Base)
		if reg.Workflow != "" {
			advice = "Wait for the workflow to finish, re-run it, or run every test here with mulix regression run --checkout DIR"
		}
	}
	return nil, fmt.Errorf("archive needs the full backstop: every test passing on merge result %s or a later commit of the target branch.\n- %s\n%s. A failure the change caused is fixed in a new change; archive this one once that fix merged and the full backstop passes", merged, strings.Join(seen, "\n- "), advice)
}

// localBackstop takes the newest result of the regression command on this
// machine that covers merged and passed, on waivers in force if need be.
func localBackstop(ctx context.Context, root string, s flow.State, policy quality.Policy, merged string) (*quality.RegressionEvidence, []string, error) {
	results, err := quality.LocalRegressions(ctx, root, policy, merged)
	if err != nil {
		return nil, []string{fmt.Sprintf("regression command: cannot read this machine's results: %v", err)}, nil
	}
	if len(results) == 0 {
		return nil, []string{"regression command: no result on this machine for a commit that contains the merge"}, nil
	}
	var waivers []quality.BaselineWaiver
	if len(s.RegressionWaivers) > 0 {
		_, _, mapping, err := baselineInputs(root, s)
		if err != nil {
			return nil, nil, err
		}
		waivers = quality.RegressionWaiversInForce(policy, mapping, s.RegressionWaivers)
	}
	var notes []string
	for _, r := range results {
		if !r.PassedWith(waivers) {
			line := r.String()
			if rest := r.Failures(waivers); r.Broken() == "" && len(rest) < r.Suite.Failed {
				line += "; without a waiver: " + strings.Join(rest, ", ")
			}
			notes = append(notes, line)
			continue
		}
		evidence := quality.LocalEvidence(r, waivers)
		checked := map[string]error{}
		for _, w := range evidence.Waivers {
			if _, known := checked[w.Issue]; !known {
				checked[w.Issue] = checkIssueOpen(ctx, root, s, w.Issue)
			}
			if err := checked[w.Issue]; err != nil {
				return nil, nil, fmt.Errorf("the waiver of `%s` `%s` needs its open tracking Issue: %w", w.Baseline.Suite, w.Baseline.Test, err)
			}
		}
		return &evidence, nil, nil
	}
	return nil, notes, nil
}

// maxWorkflowRuns bounds how many runs archive weighs.
const maxWorkflowRuns = 20

// workflowBackstop looks for a successful run of workflow on the target
// branch at merged or a later commit, and says what it saw otherwise.
func workflowBackstop(ctx context.Context, s flow.State, workflow, merged string, mergedAt time.Time) (*quality.RegressionEvidence, []string) {
	name := "workflow " + workflow
	in := s.Integration
	if in == nil || in.Target.Forge == nil || in.Target.Kind != "github" {
		return nil, []string{name + ": mulix reads workflow runs only from GitHub, and this change merged into a target of another kind"}
	}
	target, branch := *in.Target.Forge, strings.TrimPrefix(in.Target.BaseRef, "refs/heads/")
	client := tracker.Client{}
	// GitHub dates both; a run created before the merge cannot hold it.
	runs, err := client.WorkflowRuns(ctx, target, workflow, branch, mergedAt.Add(-time.Minute))
	if err != nil {
		return nil, []string{fmt.Sprintf("%s: cannot read its runs: %v", name, err)}
	}
	contains := map[string]bool{}
	var notes []string
	for _, run := range runs[:min(len(runs), maxWorkflowRuns)] {
		covers, known := contains[run.SHA]
		if !known {
			if covers, err = client.Contains(ctx, target, merged, run.SHA); err != nil {
				notes = append(notes, fmt.Sprintf("%s run %s on %s: cannot tell whether it contains the merge: %v", name, run.ID, run.SHA, err))
				continue
			}
			contains[run.SHA] = covers
		}
		if !covers {
			continue
		}
		if run.Status == "completed" && run.Conclusion == "success" {
			return &quality.RegressionEvidence{Source: quality.RegressionWorkflow, Commit: run.SHA, Workflow: workflow, Run: run.ID, URL: run.URL, At: time.Now().UTC()}, nil
		}
		notes = append(notes, fmt.Sprintf("%s run %s on %s %s (%s)", name, run.ID, run.SHA, runOutcome(ctx, client, target, run), run.URL))
	}
	if len(notes) == 0 {
		notes = append(notes, fmt.Sprintf("%s: no run on %s at the merge result or a later commit since it merged", name, branch))
	}
	return nil, notes
}

// runOutcome says why a run is no full backstop.
func runOutcome(ctx context.Context, client tracker.Client, target tracker.Target, run tracker.WorkflowRun) string {
	switch {
	case run.Status != "completed":
		return "is still running (" + run.Status + ")"
	case run.Conclusion == "cancelled":
		return "was cancelled"
	case run.Conclusion == "startup_failure":
		return "did not start: the workflow could not start"
	case run.Conclusion == "failure":
		if ran, err := client.RanSteps(ctx, target, run.ID); err == nil && !ran {
			return "did not start: no job ran a step, as when runners are not available or paid for"
		}
		return "failed"
	}
	return "ended " + run.Conclusion
}

// executeRegressionBaseline runs the latest local full backstop's failures
// on a commit the target branch had before the change merged.
func executeRegressionBaseline(cmd *cobra.Command, store *sessionctx.Store, r sessionctx.Resolved, checkout string, repeat int) error {
	initial, root := *r.State, store.Root()
	_, policy, mapping, err := baselineInputs(root, initial)
	if err != nil {
		return err
	}
	if reg := policy.Regression; reg == nil || len(reg.Command) == 0 {
		return fmt.Errorf("in archive a baseline run repeats the local full backstop's failures, and %s declares no regression command; a final run's failure goes back through verify-fail", quality.PolicyPath)
	}
	proof, err := readArchiveEvidence(cmd.Context(), root, initial)
	if err != nil {
		return fmt.Errorf("a baseline run of the full backstop needs the change's merge result: %w", err)
	}
	results, err := quality.LocalRegressions(cmd.Context(), root, policy, proof.ResultOID)
	if err != nil {
		return err
	}
	if len(results) == 0 {
		return fmt.Errorf("no full backstop on this machine covers merge result %s; run mulix regression run --checkout DIR first", proof.ResultOID)
	}
	latest := results[0]
	if latest.Passed() {
		return fmt.Errorf("the latest full backstop, on %s, passed: nothing to waive; run mulix state transition archived", latest.Commit)
	}
	base := regressionBase(cmd.Context(), root, initial, proof.ResultOID)
	run, err := quality.RunRegressionBaseline(cmd.Context(), initial.QualityProject(root), policy, latest, checkout, repeat, path.Join(r.ScratchDir, "verification"), cmd.ErrOrStderr(), base)
	if err != nil {
		return err
	}
	updated, err := state.Update(cmd.Context(), root, r.Change, func(s *flow.State) error {
		if err := requireRegressionPhase(*s); err != nil {
			return err
		}
		if s.Integration == nil || s.Integration.Candidate == nil || s.Integration.Candidate.OID != initial.Integration.Candidate.OID {
			return fmt.Errorf("the change's integration moved during the baseline run; nothing was recorded")
		}
		s.RegressionBaseline = quality.AddBaselineResults(s.RegressionBaseline, run.Results)
		return nil
	}, nil)
	if err != nil {
		return err
	}
	fmt.Printf("Baseline %s of the full backstop on %s, for change %s:\n", run.Commit, latest.Commit, r.Change)
	waivable := false
	for _, seen := range run.Results {
		i := slices.IndexFunc(updated.State.RegressionBaseline, func(b quality.BaselineResult) bool { return b.Test == seen.Test })
		b := updated.State.RegressionBaseline[i]
		line := fmt.Sprintf("- `%s` `%s`: %s", b.Suite, b.Test, b)
		if why := quality.RegressionWaiverRefusal(mapping, b); why != "" {
			line += "; cannot be waived: " + why
		} else {
			waivable = true
		}
		fmt.Println(line)
	}
	for _, note := range run.Unusable {
		fmt.Printf("note: %s\n", note)
	}
	fmt.Printf("Output of each run there: %s-RUN-regression-stdout.log and -stderr.log\n", run.Output)
	if waivable {
		fmt.Println("\nShow this to the human. Only they decide, test by test, whether a failure is the same old one:\nmulix baseline waive --test regression:IDENTITY --issue N --reason \"...\"")
	}
	if len(run.Results) == 0 {
		return fmt.Errorf("the baseline run gave no usable result")
	}
	return nil
}

// newRegressionWaiver records a human's waiver of the full backstop's
// failure, in archive.
func newRegressionWaiver(ctx context.Context, root string, s *flow.State, test, issue, reason string) (quality.BaselineWaiver, error) {
	_, policy, mapping, err := baselineInputs(root, *s)
	if err != nil {
		return quality.BaselineWaiver{}, err
	}
	// Reading the merge result may need the forge: only once all else holds.
	base := func(commit string) error {
		proof, err := readArchiveEvidence(ctx, root, *s)
		if err != nil {
			return fmt.Errorf("it needs the change's merge result: %w", err)
		}
		return regressionBase(ctx, root, *s, proof.ResultOID)(commit)
	}
	w, err := quality.NewRegressionWaiver(policy, mapping, s.RegressionBaseline, test, issue, reason, base)
	if err != nil {
		return w, err
	}
	s.RegressionWaivers = quality.AddWaiver(s.RegressionWaivers, w)
	return w, nil
}
