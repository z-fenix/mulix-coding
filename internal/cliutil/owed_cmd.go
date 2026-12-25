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
	"github.com/z-fenix/mulix-coding/internal/integration"
	"github.com/z-fenix/mulix-coding/internal/quality"
	"github.com/z-fenix/mulix-coding/internal/sessionctx"
	"github.com/z-fenix/mulix-coding/internal/state"
)

// newOwedCmd groups the two ends of an owed suite (套件欠账, ADR 0017): the
// human's decision to merge before it ran, and the run that pays it.
func newOwedCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "owed", Short: "Let a change merge before a suite whose environment is missing ran, and run that suite after the merge"}
	cmd.AddCommand(newOwedAcceptCmd(), newOwedRunCmd())
	return cmd
}

func newOwedAcceptCmd() *cobra.Command {
	var change, suite, reason string
	cmd := &cobra.Command{
		Use: "accept", Short: "Record a human's decision to let the change owe one suite whose environment is missing",
		Long: `Record that a human lets the change merge before one suite ran, because this
machine lacks the suite's environment. The suite must declare its own preflight
in the quality policy, and that preflight must fail now. A suite that ran and
failed on the same content cannot be owed, and neither can one that alone would
prove an acceptance criterion.

The decision holds until the suite's definition or its preflight changes, the
change is amended or the suite runs. Run mulix verify afterwards. After the
merge the change archives only once the suite passed: mulix owed run.`,
		Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
			store, r, err := resolveCommandContext(cmd, change, sessionctx.Mutate)
			if err != nil {
				return err
			}
			if err := requireChange(r); err != nil {
				return err
			}
			if strings.TrimSpace(suite) == "" {
				return fmt.Errorf("name the suite with --suite ID")
			}
			root := store.Root()
			// The preflight may take minutes, so refuse on everything else first.
			if _, _, err := newOwedSuite(cmd.Context(), root, *r.State, suite, reason); err != nil {
				return err
			}
			policy, err := quality.LoadPolicy(root)
			if err != nil {
				return err
			}
			missing, err := quality.RunSuitePreflights(cmd.Context(), r.State.QualityProject(root), policy, []string{suite}, cmd.ErrOrStderr())
			if err != nil {
				return err
			}
			if len(missing) == 0 {
				return fmt.Errorf("the preflight of suite %s passes: its environment is here, so mulix verify runs it", suite)
			}
			var owed quality.OwedSuite
			_, err = state.Update(cmd.Context(), root, r.Change, func(s *flow.State) error {
				var failures []quality.SuiteFailure
				var err error
				if owed, failures, err = newOwedSuite(cmd.Context(), root, *s, suite, reason); err != nil {
					return err
				}
				owed.Preflight = missing[0].Err.Error()
				s.OwedSuites, s.SuiteFailures = quality.AddOwed(s.OwedSuites, owed), failures
				return nil
			}, nil)
			if err != nil {
				return err
			}
			fmt.Printf("recorded for %s: suite %s is owed: %s\nRun mulix verify: it leaves the suite out if its preflight still fails, and reports it as not run. %s\n", r.Change, suite, owed.Reason, owedPayoff(policy, suite))
			return nil
		},
	}
	cmd.Flags().StringVar(&change, "change", "", "change id (must match effective session context)")
	cmd.Flags().StringVar(&suite, "suite", "", "the suite whose environment is missing")
	cmd.Flags().StringVar(&reason, "reason", "", "why it cannot run before the merge, in the human's words")
	return cmd
}

// newOwedSuite checks a decision against the change as it is now, and returns
// it with the suite failures it was weighed against.
func newOwedSuite(ctx context.Context, root string, s flow.State, suite, reason string) (quality.OwedSuite, []quality.SuiteFailure, error) {
	if s.Phase != flow.PhaseVerify || s.Archived {
		return quality.OwedSuite{}, nil, fmt.Errorf("a suite is owed for the final run, in an active verify phase; this change is in %s", s.Phase)
	}
	c, policy, mapping, err := baselineInputs(root, s)
	if err == nil {
		err = quality.CheckAcceptanceMap(c, mapping)
	}
	if err != nil {
		return quality.OwedSuite{}, nil, fmt.Errorf("whether the change can owe a suite depends on its acceptance mapping: %w", err)
	}
	now, err := quality.ExecutionFingerprint(ctx, s.QualityProject(root), c)
	if err != nil {
		return quality.OwedSuite{}, nil, err
	}
	failures := suiteFailures(s)
	owed, err := quality.NewOwedSuite(c, policy, mapping, s.OwedSuites, failures, now.Source, suite, reason)
	return owed, failures, err
}

// owedPayoff says how an owed suite is paid.
func owedPayoff(policy quality.Policy, suite string) string {
	if quality.PaidByBackstop(policy, suite) {
		return "After the merge the full backstop pays it, which archive needs anyway."
	}
	return "After the merge, mulix owed run --checkout DIR pays it; archive waits for that."
}

// missingSuitesAdvice completes a refused final run with what can be done.
func missingSuitesAdvice(err error, s flow.State) error {
	var missing *quality.MissingSuitesError
	if !errors.As(err, &missing) {
		return err
	}
	if s.Phase != flow.PhaseVerify {
		return fmt.Errorf("%w. Fix the environment and run again; a new decision to owe a suite needs the verify phase", err)
	}
	var commands []string
	for _, m := range missing.Suites {
		commands = append(commands, fmt.Sprintf("mulix owed accept --suite %s --reason \"...\"", m.Suite))
	}
	return fmt.Errorf("%w. Fix the environment and run again, or ask the human whether the change may merge before these suites ran and owe them until then; only they decide:\n%s", err, strings.Join(commands, "\n"))
}

func newOwedRunCmd() *cobra.Command {
	var change, checkout string
	cmd := &cobra.Command{
		Use: "run", Short: "Run the change's owed suites in a worktree of the target branch after the merge",
		Long: `Run the suites the change still owes, whole and nothing else, in DIR: a clean
worktree of this repository on no branch, with its dependencies installed. mulix
fetches the target branch and moves DIR to its newest commit, but neither
creates nor removes DIR.

The project's preflight and each suite's own run there first; a suite whose
preflight fails stays owed and records nothing. Results stay in the user cache
directory (or MULIX_REGRESSION_DIR), so every change whose merge result that
commit contains may use them. Only a pass pays: no waiver covers a failure here.
A suite that selects by impact is paid by the full backstop instead.`,
		Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
			store, r, err := resolveCommandContext(cmd, change, sessionctx.Mutate)
			if err != nil {
				return err
			}
			if err := requireChange(r); err != nil {
				return err
			}
			if err := requireOwedPhase(*r.State); err != nil {
				return err
			}
			// It fights over databases and ports like a final run (ADR 0013).
			release, err := holdVerifyLock(cmd, "mulix owed run", store.Root(), r.State.Change)
			if err != nil {
				return err
			}
			defer release()
			return executeOwed(cmd, change, checkout)
		},
	}
	cmd.Flags().StringVar(&change, "change", "", "change id (must match effective session context)")
	cmd.Flags().StringVar(&checkout, "checkout", "", "clean worktree at the merge result or a later commit of the target branch, prepared by you")
	return cmd
}

func requireOwedPhase(s flow.State) error {
	if s.Phase != flow.PhaseArchive || s.Archived {
		return fmt.Errorf("owed suites run once the change merged, in its archive phase; this change is in %s", s.Phase)
	}
	return nil
}

func executeOwed(cmd *cobra.Command, change, checkout string) error {
	// Read the state again: the run this waited for may have paid some.
	store, r, err := resolveCommandContext(cmd, change, sessionctx.Mutate)
	if err != nil {
		return err
	}
	if err := requireChange(r); err != nil {
		return err
	}
	initial, root := *r.State, store.Root()
	if err := requireOwedPhase(initial); err != nil {
		return err
	}
	if len(owedByFinalRun(initial)) == 0 {
		fmt.Printf("change %s owes no suite\n", r.Change)
		return nil
	}
	policy, err := quality.LoadPolicy(root)
	if err != nil {
		return err
	}
	fetchTarget(cmd, initial.QualityProject(root), policy)
	proof, err := readArchiveEvidence(cmd.Context(), root, initial)
	if err != nil {
		return fmt.Errorf("an owed suite runs on the change's merge result: %w", err)
	}
	payments, unpaid, err := owedPayments(cmd.Context(), root, initial, policy, proof.ResultOID)
	if err != nil {
		return err
	}
	var open, backstop []string
	for _, u := range unpaid {
		if quality.PaidByBackstop(policy, u.suite) {
			backstop = append(backstop, u.suite)
		} else {
			open = append(open, u.suite)
		}
	}
	fmt.Printf("Owed suites of change %s, merged as %s:\n", r.Change, proof.ResultOID)
	for _, p := range payments {
		fmt.Printf("- %s (already on this machine)\n", p)
	}
	for _, suite := range backstop {
		fmt.Printf("- `%s`: paid by the full backstop, which archive needs anyway\n", suite)
	}
	var run quality.OwedRun
	var runErr error
	if len(open) > 0 {
		if strings.TrimSpace(checkout) == "" {
			return fmt.Errorf("still owed: %s; name a worktree of the target branch after the merge with --checkout DIR", strings.Join(open, ", "))
		}
		if err := advanceCheckout(cmd.Context(), initial.QualityProject(root), policy, checkout, proof.ResultOID); err != nil {
			return err
		}
		run, runErr = quality.RunOwed(cmd.Context(), initial.QualityProject(root), policy, open, checkout, proof.ResultOID, path.Join(r.ScratchDir, "verification"), cmd.ErrOrStderr())
	}
	var failed []string
	for _, result := range run.Results {
		fmt.Printf("- %s\n  Output: %s\n", result, result.Files())
		if p, ok := result.Payment(); ok {
			payments = quality.AddPayment(payments, p)
		} else {
			failed = append(failed, result.Suite.ID)
		}
	}
	for _, m := range run.Missing {
		fmt.Printf("- suite %s: its preflight failed: %v; not run, nothing recorded\n", m.Suite, m.Err)
	}
	// What passed is paid, also when a later suite could not finish.
	if len(payments) > 0 {
		if err := savePayments(cmd.Context(), root, initial, payments); err != nil {
			return errors.Join(runErr, err)
		}
	}
	if runErr != nil {
		return runErr
	}
	if len(failed) > 0 {
		return fmt.Errorf("still owed, failed after the merge: %s; no waiver covers that. Fix it in a new change; once that merged, run mulix owed run in a worktree at the new commit and archive this one", strings.Join(failed, ", "))
	}
	if len(run.Missing) > 0 {
		var names []string
		for _, m := range run.Missing {
			names = append(names, m.Suite)
		}
		return fmt.Errorf("still owed, environment missing: %s; prepare it and run mulix owed run again", strings.Join(names, ", "))
	}
	if len(backstop) > 0 {
		fmt.Println("Every other owed suite is paid. Run mulix state transition archived once the full backstop passed.")
		return nil
	}
	fmt.Println("Every owed suite is paid. Run mulix state transition archived.")
	return nil
}

func savePayments(ctx context.Context, root string, initial flow.State, payments []quality.OwedPayment) error {
	_, err := state.Update(context.WithoutCancel(ctx), root, initial.Change, func(s *flow.State) error {
		if err := requireOwedPhase(*s); err != nil {
			return err
		}
		if s.Integration == nil || s.Integration.Candidate == nil || s.Integration.Candidate.OID != initial.Integration.Candidate.OID {
			return fmt.Errorf("the change's integration moved during the run; the results stay on this machine, so run mulix owed run again")
		}
		s.OwedPayments = payments
		return nil
	}, nil)
	return err
}

// owedByFinalRun are the suites the change's final run left out.
func owedByFinalRun(s flow.State) []quality.OwedSuite {
	if s.FinalRun == nil {
		return nil
	}
	return s.FinalRun.OwedSuites()
}

type unpaidSuite struct{ suite, seen string }

// owedPayments finds what pays each owed suite: a payment in the change's
// state, or a pass on this machine, on a commit that contains merged. Suites
// the full backstop pays are always unpaid here.
func owedPayments(ctx context.Context, root string, s flow.State, policy quality.Policy, merged string) (paid []quality.OwedPayment, unpaid []unpaidSuite, err error) {
	for _, o := range owedByFinalRun(s) {
		if quality.PaidByBackstop(policy, o.Suite) {
			unpaid = append(unpaid, unpaidSuite{o.Suite, "paid by the full backstop"})
			continue
		}
		i := slices.IndexFunc(s.OwedPayments, func(p quality.OwedPayment) bool {
			if !p.Pays(policy, s.Change, o.Suite) {
				return false
			}
			covers, err := quality.Covers(ctx, root, merged, p.Commit)
			return err == nil && covers
		})
		if i >= 0 {
			paid = append(paid, s.OwedPayments[i])
			continue
		}
		results, err := quality.SuiteResults(ctx, s.QualityProject(root), policy, o.Suite, merged)
		if err != nil {
			return nil, nil, fmt.Errorf("read this machine's results of owed suite %s: %w", o.Suite, err)
		}
		seen := "no result on this machine for a commit that contains the merge"
		found := false
		for _, r := range results {
			if p, ok := r.Payment(); ok {
				paid, found = append(paid, p), true
				break
			}
		}
		if !found {
			if len(results) > 0 {
				seen = results[0].String()
			}
			unpaid = append(unpaid, unpaidSuite{o.Suite, seen})
		}
	}
	return paid, unpaid, nil
}

// checkAfterMerge requires what archive needs of the merge result: the full
// backstop, unless the final run stands for it (ADR 0018), and a pass of every
// owed suite (ADR 0017). It returns what archive keeps of both.
func checkAfterMerge(ctx context.Context, root string, s flow.State, proof *integration.Evidence) (*quality.RegressionEvidence, []quality.OwedPayment, error) {
	backstop, backstopErr := checkRegression(ctx, root, s, proof.ResultOID, proof.MergedAt)
	if len(owedByFinalRun(s)) == 0 {
		return backstop, nil, backstopErr
	}
	policy, err := quality.LoadPolicy(root)
	if err != nil {
		return nil, nil, err
	}
	payments, unpaid, err := owedPayments(ctx, root, s, policy, proof.ResultOID)
	if err != nil {
		return nil, nil, errors.Join(backstopErr, err)
	}
	var lines []string
	run := false
	for _, u := range unpaid {
		switch {
		case backstop != nil && slices.Contains(backstop.Suites, u.suite):
			payments = append(payments, quality.BackstopPayment(u.suite, *backstop))
		case !quality.PaidByBackstop(policy, u.suite):
			run = true
			lines = append(lines, fmt.Sprintf("- suite %s: %s", u.suite, u.seen))
		case backstop != nil:
			payments = append(payments, quality.BackstopPayment(u.suite, *backstop))
		default:
			lines = append(lines, fmt.Sprintf("- suite %s: the full backstop pays it, once it passed", u.suite))
		}
	}
	if len(lines) == 0 {
		return backstop, payments, backstopErr
	}
	advice := ""
	if run {
		advice = fmt.Sprintf("\nRun them with mulix owed run --checkout DIR, in a worktree at %s or a later commit of %s. A failure the change caused is fixed in a new change; archive this one once that fix merged and the suites pass", proof.ResultOID, targetName(s, policy))
	}
	owedErr := fmt.Errorf("archive needs every owed suite passing on merge result %s or a later commit of the target branch; still owed:\n%s%s", proof.ResultOID, strings.Join(lines, "\n"), advice)
	return nil, nil, errors.Join(backstopErr, owedErr)
}

// targetName is the target branch as messages name it.
func targetName(s flow.State, policy quality.Policy) string {
	if policy.Base == "" && s.Integration != nil {
		return strings.TrimPrefix(s.Integration.Target.BaseRef, "refs/heads/")
	}
	return policy.Base
}

// unpaidSuites are the suites a change owes and has not paid as far as its
// own state tells: neither the forge nor this machine's results are read.
func unpaidSuites(s flow.State) []quality.OwedSuite {
	if s.Archived {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(s.OwedSuites), func(o quality.OwedSuite) bool {
		return slices.ContainsFunc(s.OwedPayments, func(p quality.OwedPayment) bool { return p.Suite == o.Suite })
	})
}

// describeOwed is one unpaid suite on one line, with what is due next.
func describeOwed(root string, s flow.State, o quality.OwedSuite) string {
	next := "mulix owed run --checkout DIR once merged"
	policy, err := quality.LoadPolicy(root)
	if err == nil && quality.PaidByBackstop(policy, o.Suite) {
		next = "the full backstop pays it once merged"
	}
	if err == nil && len(quality.OwedInForce(policy, []quality.OwedSuite{o})) == 0 {
		next = "void: the suite's definition changed; mulix verify runs it or asks again"
	}
	return fmt.Sprintf("`%s`: %s (accepted %s); %s", o.Suite, o.Reason, o.At.Format(time.DateOnly), next)
}

// unrunBeforeMerge are the lines that tell whoever merges which suites the
// final run left out, and which tests and criteria it left to the merge queue.
func unrunBeforeMerge(s flow.State) []string {
	var lines []string
	if s.FinalRun != nil {
		for _, note := range s.FinalRun.QueueNotes() {
			lines = append(lines, "- "+note)
		}
	}
	for _, o := range owedByFinalRun(s) {
		lines = append(lines, fmt.Sprintf("- Not run before the merge: suite `%s`: %s", o.Suite, o.Reason))
	}
	return lines
}

// suiteFailures are the suites that failed in the change's final runs so far.
func suiteFailures(s flow.State) []quality.SuiteFailure {
	if s.FinalRun == nil {
		return s.SuiteFailures
	}
	return quality.AddSuiteFailures(s.SuiteFailures, *s.FinalRun)
}
