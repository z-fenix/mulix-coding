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
	"github.com/z-fenix/mulix-coding/internal/guard"
	"github.com/z-fenix/mulix-coding/internal/quality"
	"github.com/z-fenix/mulix-coding/internal/sessionctx"
	"github.com/z-fenix/mulix-coding/internal/state"
	"github.com/z-fenix/mulix-coding/internal/tracker"
)

// newBaselineCmd groups the two steps that let a failure the change did not
// cause through the final run (ADR 0015): show it on the base commit, then
// record the human's decision.
func newBaselineCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "baseline", Short: "Show a final run's failures on the change's base commit, and record a human's waiver"}
	cmd.AddCommand(newBaselineRunCmd(), newBaselineWaiveCmd())
	return cmd
}

func newBaselineRunCmd() *cobra.Command {
	var change, checkout string
	var repeat int
	cmd := &cobra.Command{
		Use: "run", Short: "Run the latest final run's failing tests, and only those, in a checkout of the base commit",
		Long: `Run the tests that failed in the latest final run, through MULIX_TESTS, in a
checkout of the commit where the change left the quality policy's base, and
record how often each failed there.

Prepare the checkout yourself: a worktree of this repository at that commit,
with its dependencies installed and nothing uncommitted. mulix neither creates
nor removes it. Runs on the same commit add up.`,
		Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
			if strings.TrimSpace(checkout) == "" {
				return fmt.Errorf("name a worktree at the change's base commit with --checkout DIR")
			}
			_, r, err := resolveCommandContext(cmd, change, sessionctx.Mutate)
			if err != nil {
				return err
			}
			if err := requireChange(r); err != nil {
				return err
			}
			if err := requireBaselinePhase(*r.State); err != nil {
				return err
			}
			// The same tests fight over the same databases and ports as a final
			// run; a collision here would pass for an old failure (ADR 0013).
			release, err := holdVerifyLock(cmd, "mulix baseline run", r.State.Change)
			if err != nil {
				return err
			}
			defer release()
			return executeBaseline(cmd, change, checkout, repeat)
		},
	}
	cmd.Flags().StringVar(&change, "change", "", "change id (must match effective session context)")
	cmd.Flags().StringVar(&checkout, "checkout", "", "clean worktree at the change's base commit, prepared by you")
	cmd.Flags().IntVar(&repeat, "repeat", 1, fmt.Sprintf("times to run each suite, up to %d, to reproduce a failure that comes and goes", quality.MaxBaselineRepeat))
	return cmd
}

// requireBaselinePhase admits the two phases with failures to waive: verify,
// for the final run's, and archive, for the full backstop's (ADR 0015).
func requireBaselinePhase(s flow.State) error {
	if s.Phase != flow.PhaseVerify && s.Phase != flow.PhaseArchive || s.Archived {
		return fmt.Errorf("baseline runs and waivers belong to an active verify phase, for the final run, or an archive phase, for the full backstop; this change is in %s", s.Phase)
	}
	return nil
}

func executeBaseline(cmd *cobra.Command, change, checkout string, repeat int) error {
	// Read the state again: the final run this waited for may have moved it.
	store, r, err := resolveCommandContext(cmd, change, sessionctx.Mutate)
	if err != nil {
		return err
	}
	if err := requireChange(r); err != nil {
		return err
	}
	initial, root := *r.State, store.Root()
	if err := requireBaselinePhase(initial); err != nil {
		return err
	}
	if initial.Phase == flow.PhaseArchive {
		return executeRegressionBaseline(cmd, store, r, checkout, repeat)
	}
	contract, policy, mapping, err := baselineInputs(root, initial)
	if err != nil {
		return err
	}
	p := initial.QualityProject(root)
	run, err := quality.RunBaseline(cmd.Context(), p, contract, policy, initial.QualityRuns, checkout, repeat, path.Join(r.ScratchDir, "verification"), cmd.ErrOrStderr())
	if err != nil {
		return err
	}
	updated, err := state.Update(cmd.Context(), root, r.Change, func(s *flow.State) error {
		if s.Phase != flow.PhaseVerify || s.Archived {
			return fmt.Errorf("the change left verify during the baseline run; nothing was recorded")
		}
		if len(s.Amendments) != len(initial.Amendments) {
			return fmt.Errorf("the change was amended during the baseline run; nothing was recorded")
		}
		s.BaselineResults = quality.AddBaselineResults(s.BaselineResults, run.Results)
		return nil
	}, nil)
	if err != nil {
		return err
	}
	fmt.Printf("Baseline %s of change %s:\n", run.Commit, r.Change)
	waivable := false
	for _, seen := range run.Results {
		i := slices.IndexFunc(updated.State.BaselineResults, func(b quality.BaselineResult) bool {
			return b.Suite == seen.Suite && b.Test == seen.Test
		})
		b := updated.State.BaselineResults[i]
		line := fmt.Sprintf("- `%s` `%s`: %s", b.Suite, b.Test, b)
		if why := b.WaiverRefusal(contract, policy, initial.QualityRuns, mapping); why != "" {
			line += "; cannot be waived: " + why
		} else {
			waivable = true
		}
		fmt.Println(line)
	}
	for _, skipped := range run.Skipped {
		fmt.Printf("- %s; not run, cannot be waived\n", skipped)
	}
	for _, note := range run.Unusable {
		fmt.Printf("note: %s\n", note)
	}
	fmt.Printf("Output of each run there: %s-RUN-SUITE-stdout.log and -stderr.log\n", run.Output)
	if waivable {
		fmt.Println("\nShow this to the human. Only they decide, test by test, whether a failure is the same old one:\nmulix baseline waive --test SUITE:IDENTITY --issue N --reason \"...\"")
	}
	if len(run.Results) == 0 {
		return fmt.Errorf("the baseline run gave no usable result")
	}
	return nil
}

// baselineInputs reads what decides whether a failing test belongs to the
// change: its contract, quality policy and acceptance mapping.
func baselineInputs(root string, s flow.State) (c quality.Contract, policy quality.Policy, mapping []quality.AcceptanceEntry, err error) {
	if err = guard.CheckAmendment(root, s); err != nil {
		return
	}
	p := s.QualityProject(root)
	if c, err = quality.LoadContract(p); err != nil {
		return
	}
	if policy, err = quality.LoadPolicy(root); err != nil || p.TasksDir == "" {
		return
	}
	var report []byte
	if report, err = quality.ReadProjectFile(root, p.ReportPath); err == nil {
		mapping, err = quality.ParseAcceptanceMap(report)
	}
	return
}

func newBaselineWaiveCmd() *cobra.Command {
	var change, test, issue, reason string
	cmd := &cobra.Command{
		Use: "waive", Short: "Record a human's decision to let one test fail that fails on the base commit too",
		Long: `Record that a human lets one failing test through the final run. The test must
have failed in mulix baseline run. A test mapped to an acceptance criterion or
registered by a task cannot be waived.

--issue names the open Issue that tracks the failure: its number on the
change's tracker, or a project file for a local Markdown tracker. verify-pass
checks it. The waiver holds until the suite's definition changes or the change
is amended. Run mulix verify afterwards.`,
		Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
			store, r, err := resolveCommandContext(cmd, change, sessionctx.Mutate)
			if err != nil {
				return err
			}
			if err := requireChange(r); err != nil {
				return err
			}
			var waiver quality.BaselineWaiver
			_, err = state.Update(cmd.Context(), store.Root(), r.Change, func(s *flow.State) error {
				if err := requireBaselinePhase(*s); err != nil {
					return err
				}
				number, err := trackingIssue(store.Root(), *s, issue)
				if err != nil {
					return err
				}
				if s.Phase == flow.PhaseArchive {
					waiver, err = newRegressionWaiver(cmd.Context(), store.Root(), s, test, number, reason)
					return err
				}
				contract, policy, mapping, err := baselineInputs(store.Root(), *s)
				if err != nil {
					return err
				}
				base, err := quality.BaseCommit(cmd.Context(), store.Root(), policy)
				if err != nil {
					return err
				}
				waiver, err = quality.NewBaselineWaiver(contract, policy, s.QualityRuns, mapping, s.BaselineResults, base, test, number, reason)
				if err != nil {
					return err
				}
				s.BaselineWaivers = quality.AddWaiver(s.BaselineWaivers, waiver)
				return nil
			}, nil)
			if err != nil {
				return err
			}
			if waiver.Baseline.Suite == quality.RegressionSuiteID && r.Phase == flow.PhaseArchive {
				fmt.Printf("recorded waiver for %s: %s\nRun mulix state transition archived: it accepts the full backstop on the waiver and checks that %s is open.\n", r.Change, waiver, waiver.IssueRef())
				return nil
			}
			fmt.Printf("recorded waiver for %s: %s\nRun mulix verify: it passes on the waiver and reports it. verify-pass checks that %s is open.\n", r.Change, waiver, waiver.IssueRef())
			return nil
		},
	}
	cmd.Flags().StringVar(&change, "change", "", "change id (must match effective session context)")
	cmd.Flags().StringVar(&test, "test", "", "the failing test as suite:identity")
	cmd.Flags().StringVar(&issue, "issue", "", "open Issue that tracks the failure")
	cmd.Flags().StringVar(&reason, "reason", "", "why this failure is not the change's, in the human's words")
	return cmd
}

// localIssues reports whether the change has no remote tracker to ask.
func localIssues(s flow.State) bool {
	return s.Tracker == nil || s.Tracker.Target.Kind == "markdown"
}

// trackingIssue checks a waiver's --issue as far as that needs no network.
// The change's own Issues close with it, which would leave the failure
// untracked.
func trackingIssue(root string, s flow.State, issue string) (string, error) {
	issue = strings.TrimSpace(issue)
	if issue == "" {
		return "", fmt.Errorf("a waiver needs --issue: the open Issue that tracks this failure")
	}
	if localIssues(s) {
		return issue, checkLocalIssue(root, issue)
	}
	number := strings.TrimPrefix(issue, "#")
	if !quality.IsIssueNumber(number) {
		return "", fmt.Errorf("--issue %q must be an Issue number on the change's tracker", issue)
	}
	for slot, bound := range s.Tracker.Issues {
		if bound.Number == number {
			return "", fmt.Errorf("Issue #%s is this change's own %s and closes with it; name the Issue that tracks the old failure", number, tracker.SlotName(slot))
		}
	}
	return number, nil
}

// checkLocalIssue requires the project file that stands for an Issue. A local
// tracker keeps no open or closed state mulix can read.
func checkLocalIssue(root, file string) error {
	data, err := quality.ReadProjectFile(root, file)
	if err != nil {
		return fmt.Errorf("with a local tracker --issue names a project file that describes the failure: %w", err)
	}
	if strings.TrimSpace(string(data)) == "" {
		return fmt.Errorf("%s is empty; describe the failure there", file)
	}
	return nil
}

// confirmWaiverIssues requires, when verify-pass accepts the final run, that
// the tracking Issue of every waiver it passed on exists and is open, the same
// time other remote checks happen (ADR 0010). An unused waiver stays
// unconfirmed when its Issue is not open. An Issue may close once the failure
// is fixed, so nothing asks again after that: archive counts only the waivers
// confirmed here.
func confirmWaiverIssues(ctx context.Context, root string, s *flow.State, event flow.Event) error {
	if event != flow.EventVerifyPass || len(s.BaselineWaivers) == 0 {
		return nil
	}
	final, _ := quality.Latest(s.QualityRuns, 0, "verify")
	checked := map[string]error{}
	waivers := slices.Clone(s.BaselineWaivers)
	for i, w := range waivers {
		err, known := checked[w.Issue]
		if !known {
			err = checkIssueOpen(ctx, root, *s, w.Issue)
			checked[w.Issue] = err
		}
		waivers[i].IssueOpenAt = time.Time{}
		if err == nil {
			waivers[i].IssueOpenAt = time.Now().UTC()
		} else if final.Uses(w) {
			return fmt.Errorf("the waiver of `%s` `%s` needs its open tracking Issue: %w", w.Baseline.Suite, w.Baseline.Test, err)
		}
	}
	s.BaselineWaivers = waivers
	return nil
}

func checkIssueOpen(ctx context.Context, root string, s flow.State, issue string) error {
	if localIssues(s) {
		return checkLocalIssue(root, issue)
	}
	target, err := verifiedTarget(ctx, s)
	var found tracker.Issue
	if err == nil {
		found, err = (tracker.Client{}).Get(ctx, target, issue)
	}
	const replace = "waive the test again with the right --issue and run mulix verify"
	if err != nil {
		return fmt.Errorf("cannot read Issue #%s: %w; retry if the tracker was out of reach, or %s", issue, err, replace)
	}
	if found.Closed {
		return fmt.Errorf("Issue #%s is closed; reopen it if the failure remains, or %s", issue, replace)
	}
	return nil
}
