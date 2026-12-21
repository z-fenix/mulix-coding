package cliutil

import (
	"context"
	"encoding/json"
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
	var host, project, expect string
	var dryRun bool
	cmd := &cobra.Command{Use: "target <local|github|gitlab> <base>", Short: "Preview or confirm the exact integration target", Args: cobra.ExactArgs(2), RunE: func(cmd *cobra.Command, args []string) error {
		if dryRun == (expect != "") {
			return fmt.Errorf("use --dry-run to review the exact target, then --expect TOKEN to confirm it")
		}
		ctx := cmd.Context()
		pick := func(root string, s flow.State) (integration.Target, string, error) {
			t, err := integration.NewTarget(ctx, root, args[0], args[1], host, project)
			if err != nil {
				return t, "", err
			}
			var previous integration.Target
			if s.Integration != nil {
				previous = s.Integration.Target
			}
			payload, err := json.Marshal([]any{"mulix.integration.target.v1", root, s.Change, s.UpdatedAt, previous, t})
			if err != nil {
				return t, "", err
			}
			return t, quality.Digest(payload), nil
		}
		if dryRun {
			store, r, err := resolveCommandContext(cmd, *change, sessionctx.InspectReadOnly)
			if err != nil {
				return err
			}
			if err := requireChange(r); err != nil {
				return err
			}
			if err := requireIntegrationPhase(*r.State); err != nil {
				return err
			}
			t, token, err := pick(store.Root(), *r.State)
			if err != nil {
				return err
			}
			old := "(none)"
			if r.State.Integration != nil {
				old = r.State.Integration.Target.String()
			}
			fmt.Printf("change: %s\nprevious: %s\ntarget: %s\ntoken: %s\n", r.Change, old, t, token)
			return nil
		}
		return updateIntegration(cmd, *change, func(root string, s *flow.State) error {
			t, token, err := pick(root, *s)
			if err != nil {
				return err
			}
			if token != expect {
				return fmt.Errorf("integration target token changed; review a fresh --dry-run")
			}
			if s.Integration != nil && s.Integration.Target.Equal(t) {
				return errIntegrationUnchanged
			}
			s.RememberIntegrationPreparation()
			s.Integration = &integration.State{Target: t}
			s.ArchiveConfirmation = flow.ArchivePending
			return nil
		})
	}}
	cmd.Flags().StringVar(&host, "host", "", "explicit forge hostname")
	cmd.Flags().StringVar(&project, "project", "", "explicit forge project path")
	cmd.Flags().StringVar(&expect, "expect", "", "token from the reviewed preview")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "show the target without recording it")
	return cmd
}

func newIntegrationPrepareCmd(change *string) *cobra.Command {
	var adopt bool
	cmd := &cobra.Command{Use: "prepare", Short: "Pin the current verified, committed candidate and print the request's Closes lines", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		ctx := cmd.Context()
		var closes, unrun []string
		err := updateIntegration(cmd, *change, func(root string, s *flow.State) error {
			closes, unrun = closingLines(*s), unrunBeforeMerge(*s)
			if s.Integration == nil {
				return fmt.Errorf("confirm an integration target first")
			}
			if adopt && s.Integration.Target.Kind != "local" {
				return fmt.Errorf("use integration link --adopt for a previously merged forge request")
			}
			// The remote tracker is checked at the archived transition, not
			// here (ADR 0010).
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
			old := s.Integration.Candidate
			if old != nil && old.OID == c.OID && old.Checkout == c.Checkout && old.Contract == c.Contract && old.Tests == c.Tests && old.Karate == c.Karate {
				return errIntegrationUnchanged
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
			s.RememberIntegrationPreparation()
			s.Integration.Candidate = &c
			s.Integration.Request = nil
			s.ArchiveConfirmation = flow.ArchivePending
			return nil
		})
		if err == nil {
			printClosingLines(cmd.OutOrStdout(), closes)
			if len(unrun) > 0 {
				fmt.Fprintf(cmd.OutOrStdout(), "Tell whoever merges, in the request body if there is one:\n%s\n", strings.Join(unrun, "\n"))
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
				return fmt.Errorf("confirm an integration target first")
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
			s.RememberIntegrationPreparation()
			s.Integration.Request = &integration.Request{ID: r.ID, Number: r.Number}
			s.ArchiveConfirmation = flow.ArchivePending
			return nil
		})
	}}
	cmd.Flags().BoolVar(&adopt, "adopt", false, "verify and adopt an already merged PR or MR")
	return cmd
}

// closingLines are the lines a PR or MR body carries so that merging it
// closes the spec Issue and every active task Issue (ADR 0009). A request
// on another host or provider cannot close them; archive does instead.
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
		lines = append(lines, "Closes "+prefix+s.Tracker.Issues[slot].Number)
	}
	return lines
}

func printClosingLines(out io.Writer, lines []string) {
	if len(lines) == 0 {
		return
	}
	fmt.Fprintln(out, "Put these lines in the request body so merging it closes the Issues:")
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
		fmt.Printf("integration_candidate: %s (receipt %s)\n", s.Candidate.OID, s.Candidate.ReceiptID)
	}
	if s.Request != nil {
		fmt.Printf("integration_request: %s (ID %s)\n", s.Request.Number, s.Request.ID)
	}
	if s.Evidence != nil {
		fmt.Printf("integration_result: %s (verified receipt %s)\n", s.Evidence.ResultOID, s.Evidence.ReceiptID)
	} else {
		fmt.Println("integration_result: pending")
	}
}

// requireCommittedRecord refuses a native change whose record (spec, task
// cards, report, authored tests, design) under its runtime directory has
// changes Git has not committed, so the record lands with the request.
// state.yaml, which mulix keeps writing, and the sdd/ ledger stay local.
func requireCommittedRecord(ctx context.Context, root string, s flow.State) error {
	if s.ArtifactLayout != flow.RuntimeIssuesLayout {
		return nil
	}
	dir := layout.ChangeRuntimeDir(s.Change)
	changed, err := gitread.Output(ctx, root, "diff", "--no-renames", "--relative", "--name-only", "-z", "HEAD", "--", dir)
	if err == nil {
		var untracked []byte
		untracked, err = gitread.Output(ctx, root, "ls-files", "-z", "--others", "--exclude-standard", "--", dir)
		changed = append(changed, untracked...)
	}
	var pending []string
	for rel := range strings.SplitSeq(string(changed), "\x00") {
		if rel != "" && rel != dir+"/"+layout.StateFile && !strings.HasPrefix(rel, dir+"/"+layout.SddDir+"/") {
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
	if err := quality.ValidateTaskEvidence(p, c, s.QualityRuns); err != nil {
		return quality.RunRecord{}, err
	}
	if err := quality.ValidateVerification(p, c, s.QualityRuns, s.ReportPath); err != nil {
		return quality.RunRecord{}, err
	}
	if err := quality.ValidateContentReview(p, c, s.ReviewApproval); err != nil {
		return quality.RunRecord{}, err
	}
	r, _ := quality.Latest(s.QualityRuns, 0, "verify")
	if err := quality.CheckCommittedInputs(ctx, p, c, r.Snapshot); err != nil {
		return quality.RunRecord{}, err
	}
	return r, nil
}
