package cliutil

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/integration"
	"github.com/z-fenix/mulix-coding/internal/quality"
)

// standingHeadings name the section of the constitution as messages do.
var standingHeadings = strings.Join(quality.StandingApprovalHeadings, " or ")

// approval is what lets a change's candidate merge through the queue, or what
// is missing for that.
type approval struct {
	// given is the approval that holds now; it may not be recorded yet.
	given *integration.Approval
	// reasons are those for an approval of the change's own, and fresh those
	// among them that nobody has listed for the human yet.
	reasons, fresh []string
	// why says what is missing when given is nil.
	why string
}

// findApproval reads who approves the merge of the change's candidate into the
// target branch as it is now (ADR 0020). words are the human's own, if they
// were given now.
func (t queueTarget) findApproval(ctx context.Context, root string, s flow.State, words string) (approval, error) {
	in := s.Integration
	var a approval
	var err error
	if a.reasons, err = quality.ApprovalReasons(ctx, root, t.policy, t.tip, in.Candidate.OID, s.FinalRun); err != nil {
		return a, err
	}
	a.fresh = without(a.reasons, in.ApprovalReasons)
	standing, err := quality.StandingApproval(ctx, root, t.tip)
	if err != nil {
		return a, err
	}
	now := time.Now().UTC()
	switch words = strings.TrimSpace(words); {
	case words != "" && len(a.fresh) > 0:
		a.why = "a human's word on what nobody had listed for them yet; show it to them, and pass on what they say then with --approved \"...\"" + reasonLines(a.fresh)
	case words != "":
		a.given = &integration.Approval{By: integration.ApprovedByHuman, Words: words, Reasons: a.reasons, At: now}
	case in.Approval != nil && in.Approval.By == integration.ApprovedByHuman && len(without(a.reasons, in.Approval.Reasons)) == 0:
		a.given = in.Approval
	case in.Approval != nil && in.Approval.By == integration.ApprovedByConstitution && len(a.reasons) == 0 && in.Approval.Words == standing:
		a.given = in.Approval
	case len(a.reasons) > 0:
		a.why = "a human's approval of this very change, which no standing approval covers; show them the PR and the reasons, and pass on what they say with --approved \"...\"" + reasonLines(a.reasons)
	case standing != "":
		a.given = &integration.Approval{By: integration.ApprovedByConstitution, Words: standing, At: now}
	default:
		a.why = fmt.Sprintf("a human's approval of the merge: show them the PR, and pass on what they say with --approved \"...\" (the constitution on %s has no section %s with an approval for every change)", t.policy.Base, standingHeadings)
	}
	return a, nil
}

func without(all, known []string) []string {
	return slices.DeleteFunc(slices.Clone(all), func(s string) bool { return slices.Contains(known, s) })
}

func reasonLines(reasons []string) string {
	return "\n  - " + strings.Join(quality.DescribeReasons(reasons), "\n  - ")
}

// approvalNotes are what integration prepare says of the approval, and the
// reasons for one of the change's own. They go by the target branch as this
// clone knows it; mulix queue add looks again.
func approvalNotes(ctx context.Context, root string, policy quality.Policy, s flow.State) (reasons []string, note, request string, err error) {
	t := queueTarget{}
	if t.queueBranch, err = findQueueBranch(ctx, root, policy); err != nil {
		return nil, "", "", err
	}
	if err := t.read(ctx, root, policy.Base); err != nil {
		return nil, "", "", err
	}
	s.Integration = &integration.State{Target: s.Integration.Target, Candidate: s.Integration.Candidate}
	a, err := t.findApproval(ctx, root, s, "")
	if err != nil {
		return nil, "", "", err
	}
	switch {
	case len(a.reasons) > 0:
		note = "This change needs a human's own approval before mulix queue add, for these reasons:" + strings.ReplaceAll(reasonLines(a.reasons), "\n  - ", "\n- ")
	case a.given != nil:
		note = "The constitution's standing approval covers this change: mulix queue add needs no other."
		request = "- 按宪法授权合入 (merged on the constitution's standing approval): " + oneLine(a.given.Words)
	default:
		note = "This change needs a human's approval of the merge before mulix queue add."
	}
	return a.reasons, note, request, nil
}
