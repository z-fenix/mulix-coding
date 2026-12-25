// Package guard implements the phase-exit readiness checks that gate
// flow.Apply calls. Each check inspects the filesystem/state for concrete
// evidence (artifacts are non-empty, every approved task has its commit, a
// final run passed on the current content) rather than trusting the agent's
// say-so. Guards never mutate state; Run only reports pass/fail plus a
// remediation hint.
package guard

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/z-fenix/mulix-coding/internal/fileutil"
	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/quality"
)

// Result is the outcome of one named check.
type Result struct {
	Name           string
	Pass           bool
	BlocksRecovery bool
	// Next is a short remediation hint shown when Pass is false.
	Next string
}

// Report is the full set of check results for one phase-exit attempt.
type Report struct {
	Event   flow.Event
	Results []Result
}

// Passed reports whether every check in the report passed.
func (r Report) Passed() bool {
	for _, res := range r.Results {
		if !res.Pass {
			return false
		}
	}
	return true
}

// Failures returns only the failed results, in order.
func (r Report) Failures() []Result {
	var out []Result
	for _, res := range r.Results {
		if !res.Pass {
			out = append(out, res)
		}
	}
	return out
}

// checkFunc runs one guard check against project root + state.
type checkFunc func(ctx context.Context, root string, s flow.State) Result

// checksByName supplies the implementations; flow.Table alone decides
// which checks a transition needs and in what order.
var checksByName = map[string]checkFunc{
	"tasks-have-task-sections":      checkTasksHaveSections,
	"tasks-committed":               checkTasksCommitted,
	"verification-failed":           checkVerifyResultFail,
	"archive-confirmed":             checkArchiveConfirmed,
	"blocked-review-decided":        checkReviewDecided,
	"acceptance-criteria-present":   checkAcceptanceCriteria,
	"acceptance-matrix-complete":    checkAcceptanceMatrix,
	"verification-evidence-current": checkVerificationEvidence,
	"review-approval-current":       checkReviewApproval,
	"amendment-current":             checkAmendmentReadiness,
	DeliveryApproved:                checkDeliveryApproved,
	"spec-is-the-task":              checkSpecIsTheTask,
}

// Run executes the legal transition's declared checks. Illegal events and
// unregistered references fail closed rather than silently omitting checks.
func Run(ctx context.Context, root string, s flow.State, event flow.Event) Report {
	report := Report{Event: event}
	transition, ok := flow.Find(s.Phase, event)
	if !ok {
		report.Results = append(report.Results, Result{
			Name: "legal-transition",
			Next: fmt.Sprintf("Event %q is not legal from phase %q.", event, s.Phase),
		})
		return report
	}
	for _, name := range transition.GuardRefs {
		check, ok := checksByName[name]
		if !ok {
			report.Results = append(report.Results, Result{
				Name: name,
				Next: fmt.Sprintf("Guard %q is not registered; fix the guard registry before transitioning.", name),
			})
			continue
		}
		report.Results = append(report.Results, check(ctx, root, s))
	}
	return report
}

// --- individual checks ---

// checkTasksHaveSections requires the change's own task directory to hold a
// valid plan: numbered cards, each with its sections and known blockers.
func checkTasksHaveSections(_ context.Context, root string, s flow.State) Result {
	const name = "tasks-have-task-sections"
	probe, err := fileutil.ControlPath(root, s.TasksDir+"/.probe", false)
	if err == nil {
		// An existing non-directory component was rejected by ControlPath.
		_, err = os.Stat(filepath.Dir(probe))
	}
	if err == nil {
		_, err = quality.ReadTaskDocuments(s.QualityProject(root))
	}
	return qualityResult(name, err)
}

// RetryIncomplete is how a change goes on from a final run that did not
// finish (ADR 0013).
const RetryIncomplete = "The final run did not finish, and no test failed: find out why, then run mulix verify again; it runs only the suites that did not pass. If the change itself made them slow or hang, say what shows it: mulix state transition verify-fail --reason \"<evidence>\"."

// checkVerifyResultFail accepts a failed final run, one that did not finish
// with evidence that the change is to blame, or, for a two-axis review (ADR
// 0006), a recorded blocked review of the current delivery content.
func checkVerifyResultFail(ctx context.Context, root string, s flow.State) Result {
	if s.VerifyResult == flow.VerifyFail || s.VerifyResult == flow.VerifyIncomplete && s.IncompleteReason() != "" {
		return Result{Name: "verification-failed", Pass: true}
	}
	next := fmt.Sprintf("verify_result is %q, not %q, and no blocked review of the current content is recorded; verify-fail should only be used when verification actually failed.", s.VerifyResult, flow.VerifyFail)
	if s.VerifyResult == flow.VerifyIncomplete {
		next = RetryIncomplete
	}
	if s.ReviewBlocked != nil {
		p := s.QualityProject(root)
		c, err := quality.LoadContract(p)
		if err == nil {
			err = quality.ValidateBlockedReview(ctx, p, c, s.ReviewBlocked)
		}
		if err == nil && s.ReviewBlocked.Waived() {
			err = fmt.Errorf("the human waived the blocking findings (%q): move them to deferred and record the approval with mulix review, or record the human's new choice with mulix review --decide fix", s.ReviewBlocked.Decision.Reason)
		}
		if err == nil {
			return Result{Name: "verification-failed", Pass: true}
		}
		next = err.Error()
	}
	return Result{Name: "verification-failed", Pass: false, Next: next}
}

// checkReviewDecided keeps a change whose third re-review still blocks out of
// build until a human decided how it goes on (ADR 0019). Forcing recovery cannot
// stand in for that decision, which one command records.
func checkReviewDecided(_ context.Context, _ string, s flow.State) Result {
	r := qualityResult("blocked-review-decided", s.ReviewBlocked.CheckDecided())
	r.BlocksRecovery = !r.Pass
	return r
}

// checkArchiveConfirmed asks for the human's archive choice only where no
// forge records one: a linked PR or MR that the forge reports merged is that
// choice (ADR 0018), and the transition's archive evidence requires the merge.
// A local merge still needs the explicit confirmation.
func checkArchiveConfirmed(_ context.Context, _ string, s flow.State) Result {
	if s.ArchiveConfirmation == flow.ArchiveConfirmed {
		return Result{Name: "archive-confirmed", Pass: true}
	}
	if in := s.Integration; in != nil && in.Target.Kind != "local" && in.Request != nil {
		return Result{Name: "archive-confirmed", Pass: true}
	}
	return Result{
		Name: "archive-confirmed",
		Pass: false,
		Next: "A local merge needs the human's explicit archive choice: present the merge/PR/keep menu, then run mulix state set archive_confirmation confirmed. A forge route needs its linked PR or MR instead.",
	}
}

// checkSpecIsTheTask admits a change to the single-task exit: its spec is the
// whole plan, so it has no task card, no approved task set and no Issue, and
// the quality policy must hold already. Whether one task really delivers it is
// the agent's and the review's to judge. A refused change is planned in tasks,
// so recovery cannot force this exit.
func checkSpecIsTheTask(_ context.Context, root string, s flow.State) Result {
	err := s.CheckSingleTask()
	if err == nil {
		s.SingleTask = true
		_, err = quality.LoadContract(s.QualityProject(root))
	}
	r := qualityResult("spec-is-the-task", err)
	r.BlocksRecovery = !r.Pass
	return r
}
