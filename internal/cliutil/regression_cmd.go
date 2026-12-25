package cliutil

import (
	"context"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/gitread"
	"github.com/z-fenix/mulix-coding/internal/quality"
	"github.com/z-fenix/mulix-coding/internal/sessionctx"
	"github.com/z-fenix/mulix-coding/internal/state"
	"github.com/z-fenix/mulix-coding/internal/tracker"
)

// newRegressionCmd runs the full backstop (全量兜底, ADR 0015, ADR 0018) on
// this machine: every test on the target branch, once a change merged.
func newRegressionCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "regression", Short: "Run every test on the target branch after a change merged, as archive needs"}
	cmd.AddCommand(newRegressionRunCmd())
	return cmd
}

func newRegressionRunCmd() *cobra.Command {
	var change, checkout string
	cmd := &cobra.Command{
		Use: "run", Short: "Run every test in a worktree of the target branch after the change merged",
		Long: `Run the full backstop in DIR, a clean worktree of this repository on no branch:
the quality policy's regression command or, without one, every suite of the
policy as the target branch has it.

It waits for this machine's other verifications first. Then it fetches the
target branch and takes a result that covers the change's merge, if this machine
has one that passed; otherwise it moves DIR to the newest commit and runs there.
When the final run ran every suite whole on exactly what merged, it says so and
runs nothing. Neither case needs DIR. Running every suite again on the same
commit runs only what has not passed there. mulix neither creates nor removes
DIR, and installs no dependencies.

The result stays in the user cache directory (or MULIX_REGRESSION_DIR), by
repository, commit and command: every change whose merge result that commit
contains may archive on it. Archive copies the one it uses into the change's
state. A failing test the target branch had before the change merged may be
waived like a final run's: mulix baseline run, then the human's mulix baseline
waive.`,
		Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
			store, r, err := resolveCommandContext(cmd, change, sessionctx.Mutate)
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
			release, err := holdVerifyLock(cmd, "mulix regression run", store.Root(), r.State.Change)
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
	store, r, err := resolveCommandContext(cmd, change, sessionctx.Mutate)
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
	ctx, p := cmd.Context(), s.QualityProject(root)
	fetchTarget(cmd, p, policy)
	proof, err := readArchiveEvidence(ctx, root, s)
	if err != nil {
		return fmt.Errorf("the full backstop needs the change's merge result: %w", err)
	}
	if queued, err := mergedUnderQueue(ctx, root, policy, proof.ResultOID); err != nil {
		return err
	} else if queued {
		return fmt.Errorf("the project has a merge queue, which runs every test: run mulix queue run. It takes this change along and archives it")
	}
	if quality.FinalRunGap(ctx, p, policy, s.FinalRun, proof.ResultOID) == "" {
		if len(owedByFinalRun(s)) == 0 {
			fmt.Printf("Full backstop of change %s %s. Run mulix state transition archived.\n", r.Change, quality.FinalRunEvidence(*s.FinalRun, proof.ResultOID))
			return nil
		}
		if policy.Regression == nil {
			return fmt.Errorf("the final run already ran the other suites whole on exactly what merged; run only the owed ones with mulix owed run --checkout DIR")
		}
	}
	covering, waivers, _, err := coveringBackstop(ctx, root, s, policy, proof.ResultOID)
	if err != nil {
		return err
	}
	if covering != nil {
		fmt.Printf("Full backstop of change %s, merged as %s, already on this machine:\n- %s\n", r.Change, proof.ResultOID, covering)
		return finishBackstop(ctx, root, s, policy, proof.ResultOID)
	}
	if strings.TrimSpace(checkout) == "" {
		return fmt.Errorf("this machine has no full backstop that covers merge result %s and passed; name a worktree of the target branch with --checkout DIR, prepared like git worktree add --detach DIR %s", proof.ResultOID, targetName(s, policy))
	}
	if err := advanceCheckout(ctx, p, policy, checkout, proof.ResultOID); err != nil {
		return err
	}
	result, err := quality.RunRegression(ctx, p, policy, checkout, proof.ResultOID, path.Join(r.ScratchDir, "verification"), cmd.ErrOrStderr())
	if err != nil {
		// The suites that passed until then are paid all the same.
		return errors.Join(err, payOwed(ctx, root, s, policy, proof.ResultOID))
	}
	fmt.Printf("Full backstop of change %s, merged as %s:\n- %s\n", r.Change, proof.ResultOID, result)
	if len(result.Suites) == 0 {
		fmt.Printf("Output: %s-regression-stdout.log and -stderr.log\n", result.Output)
	}
	if result.PassedWith(waivers) {
		return finishBackstop(ctx, root, s, policy, proof.ResultOID)
	}
	if err := payOwed(ctx, root, s, policy, proof.ResultOID); err != nil {
		return err
	}
	if why := result.Unfinished(); why != "" {
		return fmt.Errorf("the full backstop did not finish, and no test failed: %s; find out why, then run it again", why)
	}
	if why := result.Broken(); why != "" {
		return fmt.Errorf("the full backstop broke: %s; no waiver covers that, so fix the run and run it again", why)
	}
	fmt.Printf("\nA failure the change caused is fixed in a new change; once that merged, run the full backstop again and archive this one.\n"+
		"For a failure the target branch had before the merge, show the human:\nmulix baseline run --checkout DIR, with DIR a worktree at %s\n",
		quality.RegressionBaseHint(ctx, root, proof.ResultOID, beforeMerge(s)))
	return fmt.Errorf("the full backstop failed: %s", strings.Join(result.Failures(waivers), ", "))
}

// fetchTarget brings the target branch up to date, as far as it can.
func fetchTarget(cmd *cobra.Command, p quality.Project, policy quality.Policy) {
	if err := quality.FetchTarget(cmd.Context(), p, policy); err != nil {
		fmt.Fprintf(cmd.ErrOrStderr(), "note: the target branch could not be fetched, so this uses what the clone has: %v\n", err)
	}
}

// advanceCheckout moves the checkout to the target's newest commit and says so.
func advanceCheckout(ctx context.Context, p quality.Project, policy quality.Policy, checkout, merged string) error {
	from, to, err := quality.AdvanceCheckout(ctx, p, policy, checkout, merged)
	if err == nil && to != "" {
		fmt.Printf("Moved %s from %s to %s, the newest commit of the target branch. Its dependencies must fit that commit.\n", checkout, from, to)
	}
	return err
}

func finishBackstop(ctx context.Context, root string, s flow.State, policy quality.Policy, merged string) error {
	if err := payOwed(ctx, root, s, policy, merged); err != nil {
		return err
	}
	fmt.Println("Kept for every change merged into that commit. Run mulix state transition archived.")
	return nil
}

// payOwed records which owed suites have passed on this machine since the
// merge, so that nobody asks for them again.
func payOwed(ctx context.Context, root string, s flow.State, policy quality.Policy, merged string) error {
	if len(owedByFinalRun(s)) == 0 {
		return nil
	}
	payments, _, err := owedPayments(ctx, root, s, policy, merged)
	if err != nil || len(payments) == 0 {
		return err
	}
	return savePayments(ctx, root, s, payments)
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

// checkRegression requires that every test passed on merged, the change's
// merge result, or a later commit of the target branch, and returns what
// archive keeps of it: the final run itself when it left nothing to test there
// (ADR 0018), the policy's regression workflow or command (ADR 0015), or every
// suite. Any of them is enough. It returns nothing when only owed suites are
// left, which are paid on their own. Waivers it passes on need their open
// tracking Issue now: archive is the last time anyone asks.
func checkRegression(ctx context.Context, root string, s flow.State, merged string, mergedAt time.Time) (*quality.RegressionEvidence, error) {
	policy, err := quality.LoadPolicy(root)
	if err != nil {
		return nil, err
	}
	p, reg := s.QualityProject(root), policy.Regression
	if _, err := gitread.Commit(ctx, root, merged); err != nil {
		// What merged on the forge reaches this clone with a fetch. Without
		// it, the comparison below says what is missing.
		_ = quality.FetchTarget(ctx, p, policy)
	}
	if queued, err := mergedUnderQueue(ctx, root, policy, merged); err != nil {
		return nil, err
	} else if queued {
		return checkBatch(ctx, root, s, merged)
	}
	gap := quality.FinalRunGap(ctx, p, policy, s.FinalRun, merged)
	if gap == "" && len(owedByFinalRun(s)) == 0 {
		evidence := quality.FinalRunEvidence(*s.FinalRun, merged)
		return &evidence, nil
	}
	if gap == "" {
		if reg == nil {
			return nil, nil
		}
		gap = "the change owes a suite"
	}
	var seen []string
	if reg == nil || len(reg.Command) > 0 {
		evidence, notes, err := localBackstop(ctx, root, s, policy, merged)
		if evidence != nil || err != nil {
			return evidence, err
		}
		seen = append(seen, notes...)
	}
	advice := "Run every test here with mulix regression run --checkout DIR, in a worktree of the target branch"
	if reg != nil && reg.Workflow != "" {
		evidence, notes := workflowBackstop(ctx, s, reg.Workflow, merged, mergedAt)
		if evidence != nil {
			return evidence, nil
		}
		seen = append(seen, notes...)
		if len(reg.Command) > 0 {
			advice = "Wait for the workflow to finish, re-run it, or run every test here with mulix regression run --checkout DIR"
		} else {
			advice = "Wait for the workflow to finish or re-run it"
		}
	}
	return nil, fmt.Errorf("archive needs the full backstop: every test passing on merge result %s or a later commit of the target branch, because %s.\n- %s\n%s. A failure the change caused is fixed in a new change; archive this one once that fix merged and the full backstop passes", merged, gap, strings.Join(seen, "\n- "), advice)
}

// coveringBackstop finds the newest full backstop on this machine that covers
// merged and passed, on waivers in force if need be: those given for it and
// those the final run passed on. notes says what it saw instead.
func coveringBackstop(ctx context.Context, root string, s flow.State, policy quality.Policy, merged string) (result *quality.RegressionResult, waivers []quality.BaselineWaiver, notes []string, err error) {
	name := "every suite"
	if reg := policy.Regression; reg != nil {
		name = "regression command"
	}
	p := s.QualityProject(root)
	waivers = p.Waivers
	for _, w := range s.RegressionWaivers {
		waivers = quality.AddWaiver(waivers, w)
	}
	if len(waivers) > 0 {
		_, _, mapping, err := baselineInputs(root, s)
		if err != nil {
			return nil, nil, nil, err
		}
		waivers = quality.RegressionWaiversInForce(policy, mapping, waivers)
	}
	results, err := quality.LocalRegressions(ctx, p, policy, merged)
	if err != nil {
		return nil, waivers, []string{fmt.Sprintf("%s: cannot read this machine's results: %v", name, err)}, nil
	}
	if len(results) == 0 {
		return nil, waivers, []string{name + ": no result on this machine for a commit that contains the merge"}, nil
	}
	for _, r := range results {
		if r.PassedWith(waivers) {
			return &r, waivers, nil, nil
		}
		line := r.String()
		if rest := r.Failures(waivers); r.Broken() == "" && len(rest) < r.Suite.Failed {
			line += "; without a waiver: " + strings.Join(rest, ", ")
		}
		notes = append(notes, line)
	}
	return nil, waivers, notes, nil
}

// localBackstop is what archive keeps of the full backstop coveringBackstop
// finds.
func localBackstop(ctx context.Context, root string, s flow.State, policy quality.Policy, merged string) (*quality.RegressionEvidence, []string, error) {
	r, waivers, notes, err := coveringBackstop(ctx, root, s, policy, merged)
	if r == nil || err != nil {
		return nil, notes, err
	}
	evidence := quality.LocalEvidence(*r, waivers)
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
	if reg := policy.Regression; reg != nil && len(reg.Command) == 0 {
		return fmt.Errorf("in archive a baseline run repeats the local full backstop's failures, and %s declares no regression command; a final run's failure goes back through verify-fail", quality.PolicyPath)
	}
	proof, err := readArchiveEvidence(cmd.Context(), root, initial)
	if err != nil {
		return fmt.Errorf("a baseline run of the full backstop needs the change's merge result: %w", err)
	}
	results, err := quality.LocalRegressions(cmd.Context(), initial.QualityProject(root), policy, proof.ResultOID)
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
		i := slices.IndexFunc(updated.State.RegressionBaseline, func(b quality.BaselineResult) bool {
			return b.Suite == seen.Suite && b.Test == seen.Test
		})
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
	for _, skipped := range run.Skipped {
		fmt.Printf("- %s; not run, cannot be waived\n", skipped)
	}
	suite := quality.RegressionSuiteID
	if policy.Regression == nil {
		suite = "SUITE"
	}
	fmt.Printf("Output of each run there: %s-RUN-%s-stdout.log and -stderr.log\n", run.Output, suite)
	if waivable {
		fmt.Printf("\nShow this to the human. Only they decide, test by test, whether a failure is the same old one:\nmulix baseline waive --test %s:IDENTITY --issue N --reason \"...\"\n", suite)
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
