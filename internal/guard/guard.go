// Package guard implements the phase-exit readiness checks that gate
// flow.Apply calls. Each check inspects the filesystem/state for concrete
// evidence (artifacts are non-empty, every approved task has its commit, a
// final run passed on the current content) rather than trusting the agent's
// say-so. Guards never mutate state; Run only reports pass/fail plus a
// remediation hint.
package guard

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/z-fenix/mulix-coding/internal/fileutil"
	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/layout"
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
type checkFunc func(root string, s flow.State) Result

// checksByName supplies the implementations; flow.Table alone decides
// which checks a transition needs and in what order.
var checksByName = map[string]checkFunc{
	"design-approved":          checkDesignApproved,
	"tasks-have-task-sections": checkTasksHaveSections,
	"execution-method-chosen":  checkExecutionMethodChosen,
	"tasks-committed":          checkTasksCommitted,
	"verification-failed":      checkVerifyResultFail,
	"archive-confirmed":        checkArchiveConfirmed,
	"feedback-target-confirmed": func(_ string, s flow.State) Result {
		return qualityResult("feedback-target-confirmed", checkFeedbackTarget(s))
	},
	"blocked-review-decided":        checkReviewDecided,
	"acceptance-criteria-present":   checkAcceptanceCriteria,
	"acceptance-matrix-complete":    checkAcceptanceMatrix,
	"verification-evidence-current": checkVerificationEvidence,
	"review-approval-current":       checkReviewApproval,
	"amendment-current":             checkAmendmentReadiness,
	"spec-approved":                 checkSpecApproved,
	"design-track-bounded":          checkBoundedTrack,
	"light-change-allowed":          checkLightChange,
}

// Run executes the legal transition's declared checks. Illegal events and
// unregistered references fail closed rather than silently omitting checks.
func Run(root string, s flow.State, event flow.Event) Report {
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
		report.Results = append(report.Results, check(root, s))
	}
	return report
}

// --- individual checks ---

// checkTasksHaveSections requires the change's own task directory to hold a
// valid plan: numbered cards, each with its sections and known blockers.
func checkTasksHaveSections(root string, s flow.State) Result {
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

func checkDesignApproved(root string, s flow.State) Result {
	const name = "design-approved"
	if !s.DesignTrack.Valid() {
		return Result{Name: name, Next: fmt.Sprintf("design_track is %q; spec-complete records the architectural track that leads to design.", s.DesignTrack)}
	}
	want := layout.ChangeRuntimePath(s.Change, layout.DesignDir)
	rel := filepath.ToSlash(s.DesignPath)
	if rel == "" || !isUnder(path.Clean(rel), want) {
		return Result{Name: name, Next: fmt.Sprintf("The %s track needs a written design under %s/, recorded with `mulix state set design_path <path>`.", s.DesignTrack, want)}
	}
	data, err := quality.ReadProjectFile(root, rel)
	if err != nil || strings.TrimSpace(string(data)) == "" {
		return Result{Name: name, Next: fmt.Sprintf("Use a nonblank, regular design file owned by this change: %s.", rel)}
	}
	if !s.DesignApproved {
		return Result{Name: name, Next: "Present the exact written design, wait for explicit approval, then `mulix state set design_approved true`."}
	}
	return Result{Name: name, Pass: true}
}

func checkExecutionMethodChosen(_ string, s flow.State) Result {
	const name = "execution-method-chosen"
	if !s.Execution().Valid() {
		return Result{Name: name, Pass: false, Next: fmt.Sprintf("execution_method is %q and design_track %q gives no default; record one with `mulix state set execution_method <method>`.", s.ExecutionMethod, s.DesignTrack)}
	}
	return Result{Name: name, Pass: true}
}

// checkVerifyResultFail accepts a failed final run or, for a two-axis review
// (ADR 0006), a recorded blocked review of the current delivery content.
func checkVerifyResultFail(root string, s flow.State) Result {
	if s.VerifyResult == flow.VerifyFail {
		return Result{Name: "verification-failed", Pass: true}
	}
	next := fmt.Sprintf("verify_result is %q, not %q, and no blocked review of the current content is recorded; verify-fail should only be used when verification actually failed.", s.VerifyResult, flow.VerifyFail)
	if s.ReviewBlocked != nil {
		p := s.QualityProject(root)
		c, err := quality.LoadContract(p)
		if err == nil {
			err = quality.ValidateBlockedReview(p, c, s.ReviewBlocked)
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

// checkReviewDecided keeps a change whose re-review still blocks out of build
// until a human decided how it goes on (ADR 0015). Forcing recovery cannot
// stand in for that decision, which one command records.
func checkReviewDecided(_ string, s flow.State) Result {
	r := qualityResult("blocked-review-decided", s.ReviewBlocked.CheckDecided())
	r.BlocksRecovery = !r.Pass
	return r
}

// checkArchiveConfirmed asks for the human's archive choice only where no
// forge records one: a linked PR or MR that the forge reports merged is that
// choice (ADR 0010), and the transition's archive evidence requires the merge.
// A local merge still needs the explicit confirmation.
func checkArchiveConfirmed(_ string, s flow.State) Result {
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

// isUnder reports whether rel is exactly prefix or nested under it,
// segment-aware.
func isUnder(rel, prefix string) bool {
	prefix = strings.TrimSuffix(prefix, "/")
	return rel == prefix || strings.HasPrefix(rel, prefix+"/")
}

// checkSpecApproved requires the human's confirmation of the exact v2 spec.
func checkSpecApproved(_ string, s flow.State) Result {
	const name = "spec-approved"
	if s.SpecApproved {
		return Result{Name: name, Pass: true}
	}
	return Result{Name: name, Next: "Present the spec (on a remote tracker, the exact `mulix tracker publish spec --dry-run` content). Once the human confirms it, run `mulix state set spec_approved true`."}
}

// checkBoundedTrack keeps design-skipped, which records the bounded track,
// from moving a change down: a confirmed or amended architectural change
// stays architectural and goes through design.
func checkBoundedTrack(_ string, s flow.State) Result {
	const name = "design-track-bounded"
	if s.CanDowngradeTrack() {
		return Result{Name: name, Pass: true}
	}
	return Result{Name: name, Next: "This change is architectural and the design track only moves up; take spec-complete to design."}
}

// checkLightChange admits a change to light-ready (ADR 0016): it was never
// classified, published or amended, its spec has the light shape with few
// criteria, and the quality policy holds. Whether its impact is really
// bounded is the review's to judge. A refused change takes another exit, so
// recovery cannot force this one.
func checkLightChange(root string, s flow.State) Result {
	const name = "light-change-allowed"
	r := qualityResult(name, s.CheckLight())
	if r.Pass {
		r = checkAcceptanceCriteria(root, s.AsLight())
		r.Name = name
	}
	if r.Pass {
		_, err := quality.LoadContract(s.AsLight().QualityProject(root))
		r = qualityResult(name, err)
	}
	r.BlocksRecovery = !r.Pass
	return r
}
