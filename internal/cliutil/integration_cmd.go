package cliutil

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/gitread"
	"github.com/z-fenix/mulix-coding/internal/guard"
	"github.com/z-fenix/mulix-coding/internal/integration"
	"github.com/z-fenix/mulix-coding/internal/layout"
	"github.com/z-fenix/mulix-coding/internal/quality"
	"github.com/z-fenix/mulix-coding/internal/sessionctx"
	"github.com/z-fenix/mulix-coding/internal/state"
	"github.com/z-fenix/mulix-coding/internal/tracker"
)

var errIntegrationUnchanged = errors.New("integration record unchanged")

func newIntegrationCmd() *cobra.Command {
	var change string
	cmd := &cobra.Command{Use: "integration", Short: "Record and check the change's delivery target and candidate"}
	cmd.PersistentFlags().StringVar(&change, "change", "", "change id (defaults to effective context)")
	cmd.AddCommand(newIntegrationTargetCmd(&change), newIntegrationPrepareCmd(&change), newIntegrationLinkCmd(&change))
	return cmd
}

func newIntegrationTargetCmd(change *string) *cobra.Command {
	var host, project string
	cmd := &cobra.Command{Use: "target <local|github|gitlab> <base>", Short: "Record another integration target than the tracker's project",
		Long: "A change on a GitHub or GitLab tracker needs no target: integration prepare uses the tracker's project and the quality policy's base branch, else the project's default branch. " +
			"Record one here for a local merge, or when the human names another project or branch.",
		Args: cobra.ExactArgs(2), RunE: func(cmd *cobra.Command, args []string) error {
			return updateIntegration(cmd, *change, func(root string, s *flow.State) error {
				t, err := integration.NewTarget(cmd.Context(), root, args[0], args[1], host, project)
				if err != nil {
					return err
				}
				// Prepare reports a policy that does not load.
				if policy, err := quality.LoadPolicy(root); err == nil {
					if err := checkQueueTarget(cmd.Context(), root, policy, t); err != nil {
						return err
					}
				}
				return setIntegrationTarget(s, t)
			})
		}}
	cmd.Flags().StringVar(&host, "host", "", "explicit forge hostname")
	cmd.Flags().StringVar(&project, "project", "", "explicit forge project path")
	return cmd
}

func setIntegrationTarget(s *flow.State, t integration.Target) error {
	if s.Integration != nil && s.Integration.Target.Equal(t) {
		return errIntegrationUnchanged
	}
	s.RememberIntegrationPreparation()
	s.Integration = &integration.State{Target: t}
	s.ArchiveConfirmation = flow.ArchivePending
	return nil
}

// trackerTarget is where a change on a forge tracker merges: the tracker's
// project, into the branch the quality policy compares changes with or else
// the project's default branch.
func trackerTarget(ctx context.Context, root string, s flow.State) (integration.Target, error) {
	forge := s.Tracker.Target
	if forge.Kind == "markdown" {
		return integration.Target{}, fmt.Errorf("a local Markdown tracker names no project to merge into: record the human's choice with mulix integration target local BASE, or github or gitlab with --host and --project")
	}
	policy, err := quality.LoadPolicy(root)
	if err != nil {
		return integration.Target{}, err
	}
	branch := policy.Base
	if remotes, err := gitread.Output(ctx, root, "remote"); err == nil {
		for remote := range strings.FieldsSeq(string(remotes)) {
			if rest, ok := strings.CutPrefix(policy.Base, remote+"/"); ok {
				branch = rest
			}
		}
	}
	if branch == "" {
		if branch, err = (tracker.Client{}).DefaultBranch(ctx, forge); err != nil {
			return integration.Target{}, err
		}
	}
	return integration.NewTarget(ctx, root, forge.Kind, branch, forge.Host, forge.Project)
}

func newIntegrationPrepareCmd(change *string) *cobra.Command {
	var adopt bool
	cmd := &cobra.Command{Use: "prepare", Short: "Pin the current verified, committed candidate and print the request's Refs and Closes lines", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		ctx := cmd.Context()
		var closes, tell []string
		approve := ""
		err := updateIntegration(cmd, *change, func(root string, s *flow.State) error {
			tell = append(unrunBeforeMerge(*s), unstableBeforeMerge(*s)...)
			if s.Integration == nil {
				t, err := trackerTarget(ctx, root, *s)
				if err != nil {
					return err
				}
				if err := setIntegrationTarget(s, t); err != nil {
					return err
				}
			}
			policy, err := quality.LoadPolicy(root)
			if err == nil {
				err = checkQueueTarget(ctx, root, policy, s.Integration.Target)
			}
			if err != nil {
				return err
			}
			queued, err := queueHere(ctx, root, policy)
			if err == nil && queued != nil {
				err = checkQueueTarget(ctx, root, queued.policy, s.Integration.Target)
			}
			if err != nil {
				return err
			}
			closes = closingLines(*s)
			if adopt && s.Integration.Target.Kind != "local" {
				return fmt.Errorf("use integration link --adopt for a previously merged forge request")
			}
			// The remote tracker is checked at the archived transition, not
			// here.
			result, err := verifiedCommit(ctx, root, *s)
			head := ""
			if err == nil {
				err = requireCommittedRecord(ctx, root, *s)
			}
			if err == nil {
				// HEAD may add the change's record to the verified revision.
				head, err = gitread.Commit(ctx, root, "HEAD")
			}
			if err != nil {
				return err
			}
			snapshot := result.Snapshot
			c := integration.Candidate{OID: head, ReceiptID: result.ID, Checkout: snapshot.Project, Contract: snapshot.Contract, Tests: snapshot.Tests, Karate: snapshot.Karate, Adopted: adopt}
			var reasons []string
			if queued != nil {
				prepared := *s
				prepared.Integration = &integration.State{Target: s.Integration.Target, Candidate: &c}
				var line string
				if reasons, approve, line, err = approvalNotes(ctx, root, *queued, prepared); err != nil {
					return err
				}
				if line != "" {
					tell = append(tell, line)
				}
			}
			old := s.Integration.Candidate
			if old != nil && old.OID == c.OID && old.Checkout == c.Checkout && old.Contract == c.Contract && old.Tests == c.Tests && old.Karate == c.Karate {
				if slices.Equal(reasons, s.Integration.ApprovalReasons) {
					return errIntegrationUnchanged
				}
				updated := *s.Integration
				updated.ApprovalReasons = reasons
				s.Integration = &updated
				return nil
			}
			if s.Integration.Target.Kind == "local" {
				before, err := s.Integration.Target.LocalTip(ctx, root)
				if err != nil {
					return err
				}
				merged, err := gitread.IsAncestor(ctx, root, c.OID, before)
				if err != nil {
					return err
				}
				if adopt {
					if !merged {
						return fmt.Errorf("cannot adopt a candidate not present on the pinned target branch")
					}
				} else {
					if merged {
						return fmt.Errorf("candidate is already on the target; use --adopt with the verified commit")
					}
					c.BeforeOID = before
				}
			}
			if _, err := withdraw(ctx, root, s.Change, "it was prepared anew; add it again"); err != nil {
				return err
			}
			s.RememberIntegrationPreparation()
			s.Integration.Candidate = &c
			s.Integration.Request, s.Integration.Approval, s.Integration.ApprovalReasons = nil, nil, reasons
			s.ArchiveConfirmation = flow.ArchivePending
			return nil
		})
		if err == nil {
			printClosingLines(cmd.OutOrStdout(), closes)
			if len(tell) > 0 {
				fmt.Fprintf(cmd.OutOrStdout(), "Tell whoever merges, in the request body if there is one:\n%s\n", strings.Join(tell, "\n"))
			}
			if approve != "" {
				fmt.Fprintln(cmd.OutOrStdout(), approve)
			}
		}
		return err
	}}
	cmd.Flags().BoolVar(&adopt, "adopt", false, "check a local candidate that was already merged before preparation")
	return cmd
}

func newIntegrationLinkCmd(change *string) *cobra.Command {
	var adopt bool
	cmd := &cobra.Command{Use: "link <number>", Short: "Record a PR or MR for the verified candidate and pinned target", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		return updateIntegration(cmd, *change, func(root string, s *flow.State) error {
			if s.Integration == nil {
				return fmt.Errorf("run mulix integration prepare first: it pins the candidate the request must carry")
			}
			r, err := s.Integration.ReadRequest(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if old := s.Integration.Request; old != nil && old.ID == r.ID && old.Number == r.Number {
				return errIntegrationUnchanged
			}
			if r.State == "merged" && !adopt {
				return fmt.Errorf("use --adopt to link an already merged request")
			}
			if r.State == "closed" {
				return fmt.Errorf("request was closed without merging")
			}
			if _, err := withdraw(cmd.Context(), root, s.Change, "it has another PR by now; add it again"); err != nil {
				return err
			}
			s.RememberIntegrationPreparation()
			s.Integration.Request = &integration.Request{ID: r.ID, Number: r.Number}
			s.ArchiveConfirmation = flow.ArchivePending
			return nil
		})
	}}
	cmd.Flags().BoolVar(&adopt, "adopt", false, "verify and adopt an already merged PR or MR")
	return cmd
}

// unstableBeforeMerge are the lines that tell whoever merges which suites
// failed on the delivered content before they passed in the final run.
func unstableBeforeMerge(s flow.State) []string {
	if s.FinalRun == nil {
		return nil
	}
	var lines []string
	for _, suite := range quality.UnstableSuites(*s.FinalRun) {
		lines = append(lines, "- Unstable: "+suite)
	}
	return lines
}

// closingLines are the lines a PR or MR body carries so that merging it
// closes every active task Issue still open, and names the spec Issue, which
// only the archive closes (ADR 0019). A request on another host or provider
// cannot close them; archive does instead.
func closingLines(s flow.State) []string {
	if s.Tracker == nil || s.Tracker.Target.Kind == "markdown" || s.Integration == nil || s.Integration.Target.Forge == nil {
		return nil
	}
	issues, forge := s.Tracker.Target, *s.Integration.Target.Forge
	if forge.Kind != issues.Kind || !strings.EqualFold(forge.Host, issues.Host) {
		return nil
	}
	prefix := "#"
	if !strings.EqualFold(forge.Project, issues.Project) {
		prefix = issues.Project + "#"
	}
	set := s.TaskSet()
	var slots []int
	for slot, m := range s.Tracker.Issues {
		if set.Active(slot) && m.Published() {
			slots = append(slots, slot)
		}
	}
	slices.Sort(slots)
	var lines []string
	for _, slot := range slots {
		word := "Closes "
		if slot == 0 {
			word = "Refs "
		}
		lines = append(lines, word+prefix+s.Tracker.Issues[slot].Number)
	}
	return lines
}

func printClosingLines(out io.Writer, lines []string) {
	if len(lines) == 0 {
		return
	}
	fmt.Fprintln(out, "Put these lines in the request body. Merging it closes the task Issues; the spec's closes with the archive:")
	for _, line := range lines {
		fmt.Fprintln(out, line)
	}
}

func requireIntegrationPhase(s flow.State) error {
	if s.Phase != flow.PhaseArchive || s.Archived {
		return fmt.Errorf("integration commands require an unarchived change in the archive phase")
	}
	return nil
}

func updateIntegration(cmd *cobra.Command, change string, mutate func(string, *flow.State) error) error {
	store, r, err := resolveCommandContext(cmd, change, sessionctx.Mutate)
	if err != nil {
		return err
	}
	if err := requireChange(r); err != nil {
		return err
	}
	updated, err := state.Update(cmd.Context(), store.Root(), r.Change, func(s *flow.State) error {
		if err := requireIntegrationPhase(*s); err != nil {
			return err
		}
		return mutate(store.Root(), s)
	}, nil)
	if errors.Is(err, errIntegrationUnchanged) {
		fmt.Println("integration record unchanged")
		return nil
	}
	if err != nil {
		return err
	}
	showIntegration(updated.State.Integration)
	return nil
}

func showIntegration(s *integration.State) {
	if s == nil {
		return
	}
	fmt.Printf("integration_target: %s\n", s.Target)
	if s.Candidate != nil {
		fmt.Printf("integration_candidate: %s (final run %s)\n", s.Candidate.OID, s.Candidate.ReceiptID)
	}
	if s.Request != nil {
		fmt.Printf("integration_request: %s (ID %s)\n", s.Request.Number, s.Request.ID)
	}
	if a := s.Approval; a != nil {
		by := "a human"
		if a.By == integration.ApprovedByConstitution {
			by = "the constitution's standing approval"
		}
		fmt.Printf("integration_approval: by %s: %s\n", by, oneLine(a.Words))
	}
	if s.Evidence != nil {
		fmt.Printf("integration_result: %s (verified by final run %s)\n", s.Evidence.ResultOID, s.Evidence.ReceiptID)
	} else {
		fmt.Println("integration_result: pending")
	}
}

// requireCommittedRecord refuses a change whose record (spec, task cards,
// report, authored tests, design) under its runtime directory has changes Git
// has not committed, so the record lands with the request. state.yaml, which
// mulix keeps writing, stays local.
func requireCommittedRecord(ctx context.Context, root string, s flow.State) error {
	dir := layout.ChangeRuntimeDir(s.Change)
	changed, err := gitread.Output(ctx, root, "diff", "--no-renames", "--relative", "--name-only", "-z", "HEAD", "--", dir)
	if err == nil {
		var untracked []byte
		untracked, err = gitread.Output(ctx, root, "ls-files", "-z", "--others", "--exclude-standard", "--", dir)
		changed = append(changed, untracked...)
	}
	var pending []string
	for rel := range strings.SplitSeq(string(changed), "\x00") {
		if rel != "" && rel != dir+"/"+layout.StateFile {
			pending = append(pending, rel)
		}
	}
	if err == nil && len(pending) > 0 {
		slices.Sort(pending)
		err = fmt.Errorf("commit the change's record before preparing; not committed: %s", strings.Join(pending, ", "))
	}
	return err
}

func verifiedCommit(ctx context.Context, root string, s flow.State) (quality.RunRecord, error) {
	if err := guard.CheckAmendment(root, s); err != nil {
		return quality.RunRecord{}, err
	}
	p := s.QualityProject(root)
	c, err := quality.LoadContract(p)
	if err != nil {
		return quality.RunRecord{}, err
	}
	if err := quality.ValidateVerification(ctx, p, c, s.FinalRun); err != nil {
		return quality.RunRecord{}, err
	}
	if err := quality.ValidateContentReview(ctx, p, c, s.ReviewApproval); err != nil {
		return quality.RunRecord{}, err
	}
	r := *s.FinalRun
	if err := quality.CheckCommittedInputs(ctx, p, c, r); err != nil {
		return quality.RunRecord{}, err
	}
	return r, nil
}
