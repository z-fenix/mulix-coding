package flow

import (
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/z-fenix/mulix-coding/internal/integration"
	"github.com/z-fenix/mulix-coding/internal/layout"
	"github.com/z-fenix/mulix-coding/internal/quality"
	"github.com/z-fenix/mulix-coding/internal/tracker"
)

// VerifyResult tracks the outcome of the most recent verify phase run.
type VerifyResult string

const (
	VerifyPending VerifyResult = "pending"
	VerifyPass    VerifyResult = "pass"
	VerifyFail    VerifyResult = "fail"
	// VerifyIncomplete is a final run that did not finish, without a failed
	// test: the next run repeats what did not pass (ADR 0013).
	VerifyIncomplete VerifyResult = "incomplete"
)

// ArchiveConfirmation tracks whether the human has explicitly confirmed
// archival. It is never inferred from silence.
type ArchiveConfirmation string

const (
	ArchiveUnset     ArchiveConfirmation = ""
	ArchivePending   ArchiveConfirmation = "pending"
	ArchiveConfirmed ArchiveConfirmation = "confirmed"
)

// State is the full persisted record for one change/feature moving through
// the mulix workflow. One State lives at
// .mulix/.runtime/<change-id>/state.yaml, next to the change's spec, task
// cards, report and authored tests. Unknown fields on disk are treated as errors by the state package's loader
// (strict decoding): the state file is data the
// tooling trusts, not free-form notes.
type State struct {
	Schema string `yaml:"schema"`
	Change string `yaml:"change"`
	Branch string `yaml:"branch,omitempty"`

	Phase    Phase    `yaml:"phase"`
	Workflow Workflow `yaml:"workflow,omitempty"`

	ArtifactLayout string                 `yaml:"artifact_layout,omitempty"`
	TasksDir       string                 `yaml:"tasks_dir,omitempty"`
	Tracker        *tracker.ChangeBinding `yaml:"tracker,omitempty"`

	SpecPath   string `yaml:"spec_path,omitempty"`
	ReportPath string `yaml:"report_path,omitempty"`

	// Approval is the human's delivery confirmation; an amendment clears it.
	Approval *Approval `yaml:"approval,omitempty"`
	// SingleTask marks a change whose one task is its spec: the task
	// directory holds no card and the tracker binds no Issue. The single-task
	// exit records it. An amendment clears it, so the plan is made again.
	SingleTask bool `yaml:"single_task,omitempty"`

	VerifyResult   VerifyResult `yaml:"verify_result,omitempty"`
	VerifyFailures int          `yaml:"verify_failures"`
	// IncompleteFailures are the final runs that did not finish because of the
	// change itself, on the agent's word.
	IncompleteFailures []IncompleteFailure      `yaml:"incomplete_failures,omitempty"`
	ReviewApproval     *quality.ReviewApproval  `yaml:"review_approval,omitempty"`
	ReviewHistory      []quality.ReviewApproval `yaml:"review_history,omitempty"`
	// ReviewBlocked is the latest two-axis review that found blocking
	// findings (ADR 0006). It lets verify-fail return to build and stays
	// through the fix until an approval replaces it. It counts its rounds,
	// and holds the human's decision from the second on (ADR 0015).
	ReviewBlocked *quality.ReviewBlock `yaml:"review_blocked,omitempty"`

	// TaskCommits names, for each finished task, the commit that finished it.
	// mulix task done writes it.
	TaskCommits map[int]string `yaml:"task_commits,omitempty"`
	// FinalRun is the latest final verification, which only mulix verify
	// writes. The report is its readable summary; this record drives the
	// readiness checks.
	FinalRun *quality.RunRecord `yaml:"final_run,omitempty"`
	// BaselineResults show how tests that failed in a final run came out on
	// the change's base commit; BaselineWaivers are the failures a human let
	// pass on them (ADR 0015). Only the baseline commands write them.
	BaselineResults []quality.BaselineResult `yaml:"baseline_results,omitempty"`
	BaselineWaivers []quality.BaselineWaiver `yaml:"baseline_waivers,omitempty"`
	// RegressionBaseline and RegressionWaivers do the same, in archive, for
	// the full backstop's failures on the target branch after the merge.
	RegressionBaseline []quality.BaselineResult `yaml:"regression_baseline,omitempty"`
	RegressionWaivers  []quality.BaselineWaiver `yaml:"regression_waivers,omitempty"`
	// OwedSuites are the suites a human let the change merge without, because
	// their environment was missing, and OwedPayments the passes after the
	// merge that archive needs of them (ADR 0017). SuiteFailures names the
	// suites that failed in a final run: those cannot be owed on that content,
	// and are unstable once they pass on it (ADR 0019).
	OwedSuites    []quality.OwedSuite    `yaml:"owed_suites,omitempty"`
	OwedPayments  []quality.OwedPayment  `yaml:"owed_payments,omitempty"`
	SuiteFailures []quality.SuiteFailure `yaml:"suite_failures,omitempty"`
	// Regression is the full backstop archive accepted, when the quality
	// policy declares one (ADR 0015).
	Regression     *quality.RegressionEvidence `yaml:"regression,omitempty"`
	GuardOverrides []GuardOverride             `yaml:"guard_overrides,omitempty"`

	ArchiveConfirmation ArchiveConfirmation `yaml:"archive_confirmation,omitempty"`
	Archived            bool                `yaml:"archived"`
	Integration         *integration.State  `yaml:"integration,omitempty"`
	ArchiveFeedback     []ArchiveFeedback   `yaml:"archive_feedback,omitempty"`
	Amendments          []Amendment         `yaml:"amendments,omitempty"`
	IntegrationHistory  []integration.State `yaml:"integration_history,omitempty"`

	CreatedAt time.Time `yaml:"created_at"`
	UpdatedAt time.Time `yaml:"updated_at"`
}

// Approval is the human's one delivery confirmation (ADR 0018), of the exact
// spec and task cards in Inputs. It covers the change's Issue writes, commits
// and worktrees, pushing its branch and opening its PR, for as long as those
// texts stay the same. Merging, waivers and owed suites are not part of it.
type Approval struct {
	At     time.Time               `yaml:"at"`
	Inputs quality.AmendmentInputs `yaml:"inputs"`
}

// GuardOverride records recovery, not successful verification.
type GuardOverride struct {
	Event  Event     `yaml:"event"`
	Phase  Phase     `yaml:"phase"`
	Reason string    `yaml:"reason"`
	Checks []string  `yaml:"checks"`
	At     time.Time `yaml:"at"`
}

// IncompleteFailure is the evidence that the change made a final run too slow
// or hang, so that it goes back to build although no test failed.
type IncompleteFailure struct {
	RunID  string    `yaml:"run_id"`
	Reason string    `yaml:"reason"`
	At     time.Time `yaml:"at"`
}

// RecordIncompleteFailure blames the change for its latest final run.
func (s *State) RecordIncompleteFailure(reason string, at time.Time) {
	if s.FinalRun != nil {
		s.IncompleteFailures = append(slices.Clone(s.IncompleteFailures), IncompleteFailure{RunID: s.FinalRun.ID, Reason: reason, At: at})
	}
}

// IncompleteReason is why the change is to blame that its latest final run did
// not finish, or "".
func (s State) IncompleteReason() string {
	if n := len(s.IncompleteFailures); n > 0 && s.FinalRun != nil && s.IncompleteFailures[n-1].RunID == s.FinalRun.ID {
		return s.IncompleteFailures[n-1].Reason
	}
	return ""
}

type ArchiveFeedback struct {
	Reason         string    `yaml:"reason"`
	At             time.Time `yaml:"at"`
	CandidateOID   string    `yaml:"candidate_oid,omitempty"`
	VerificationID string    `yaml:"verification_id,omitempty"`
}

func (s *State) RecordArchiveFeedback(reason string, at time.Time) {
	f := ArchiveFeedback{Reason: reason, At: at}
	if s.Integration != nil && s.Integration.Candidate != nil {
		f.CandidateOID = s.Integration.Candidate.OID
	}
	if s.FinalRun != nil {
		f.VerificationID = s.FinalRun.ID
	}
	s.ArchiveFeedback = append(slices.Clone(s.ArchiveFeedback), f)
}

// Reviewed reports whether the change was reviewed as a whole under its
// current spec and tasks: the next review then is a re-review. An amendment
// starts over.
func (s State) Reviewed() bool {
	return s.ReviewApproval != nil || s.ReviewBlocked != nil && !s.ReviewBlocked.Amended
}

func (s *State) RetireReviewApproval() {
	if s.ReviewApproval != nil {
		s.ReviewHistory = append(slices.Clone(s.ReviewHistory), *s.ReviewApproval)
		s.ReviewApproval = nil
	}
}

// useReviewDecision marks that the change returns to build on the human's
// decision about a blocked review, if there is one: it covers one fix round.
func (s *State) useReviewDecision() {
	if s.ReviewBlocked == nil || s.ReviewBlocked.Decision == nil {
		return
	}
	b, d := *s.ReviewBlocked, *s.ReviewBlocked.Decision
	d.Used = true
	b.Decision, s.ReviewBlocked = &d, &b
}

func (s *State) RememberIntegrationPreparation() {
	in := s.Integration
	if in != nil && in.Candidate != nil && (in.Target.Kind == "local" || in.Request != nil) {
		s.IntegrationHistory = append(slices.Clone(s.IntegrationHistory), *in)
	}
}

// invalidateVerification requires a new final run after corrective work or
// entry into a new verification cycle. It copies the record because flow.Apply
// is a pure copy operation.
func (s *State) invalidateVerification() {
	s.VerifyResult = VerifyPending
	// They concern a merge result the change will no longer have.
	s.RegressionBaseline, s.RegressionWaivers, s.OwedPayments = nil, nil, nil
	if s.Integration != nil {
		s.RememberIntegrationPreparation()
		s.Integration = &integration.State{Target: s.Integration.Target}
	}
	if s.FinalRun != nil {
		r := *s.FinalRun
		r.Success, r.Error = false, "verification invalidated by phase transition; run mulix verify again"
		s.FinalRun = &r
	}
}

// RecordTaskCommit records oid as the commit that finished task n.
func (s *State) RecordTaskCommit(n int, oid string) {
	commits := maps.Clone(s.TaskCommits)
	if commits == nil {
		commits = map[int]string{}
	}
	commits[n] = oid
	s.TaskCommits = commits
}

// RuntimeIssuesLayout is the one artifact layout: a change's spec, task cards,
// report and authored tests live in its runtime directory (ADR 0009).
// state.Load refuses changes on an earlier one.
const RuntimeIssuesLayout = "runtime-issues-v2"

// CheckSingleTask reports why the spec of s cannot be its one task: a change
// that already has a task plan or a published Issue keeps them.
func (s State) CheckSingleTask() error {
	const plan = "leave specify by spec-complete and plan the change in tasks"
	switch {
	case s.TaskSet() != nil || slices.ContainsFunc(s.Amendments, func(a Amendment) bool { return len(a.Before.Tasks) > 0 }):
		return fmt.Errorf("this change already has a task plan; %s", plan)
	case s.Tracker != nil && len(s.Tracker.Issues) != 0:
		return fmt.Errorf("a single-task change has no Issue, but this one's spec is published; %s", plan)
	}
	return nil
}

// QualityProject supplies the pinned inputs to every quality consumer.
func (s State) QualityProject(root string) quality.Project {
	p := quality.Project{Root: root, Change: s.Change, SpecPath: s.SpecPath, TasksDir: s.TasksDir, ReportPath: s.ReportPath,
		SingleTask: s.SingleTask, TaskSet: s.TaskSet(), Waivers: s.BaselineWaivers, Owed: s.OwedSuites}
	if s.Integration != nil {
		p.Target = s.Integration.Target.BaseRef
		if c := s.Integration.Candidate; c != nil {
			p.TargetBefore = c.BeforeOID
		}
	}
	if s.Phase == PhaseArchive {
		// Only verify-pass checks tracking Issues, so a final run taken after
		// it may pass on the waivers it confirmed, and on no other.
		p.Waivers = slices.DeleteFunc(slices.Clone(p.Waivers), func(w quality.BaselineWaiver) bool { return w.IssueOpenAt.IsZero() })
	}
	return p
}

// New returns a fresh State for a newly created change, starting in the
// first phase of the workflow, with a local Markdown tracker.
func New(change, branch string) State {
	now := time.Now().UTC()
	return State{
		Schema:         SchemaVersion,
		Change:         change,
		Branch:         branch,
		Phase:          PhaseSpecify,
		Workflow:       WorkflowV3,
		ArtifactLayout: RuntimeIssuesLayout,
		Tracker:        &tracker.ChangeBinding{Target: tracker.Target{Kind: "markdown"}},
		SpecPath:       layout.ChangeRuntimePath(change, layout.RuntimeSpecFile),
		TasksDir:       layout.ChangeRuntimePath(change, layout.RuntimeIssuesDir),
		ReportPath:     layout.ChangeRuntimePath(change, layout.RuntimeReportFile),
		VerifyResult:   VerifyPending,
		CreatedAt:      now,
		UpdatedAt:      now,
	}
}

// SchemaVersion is written into every state file and checked on load so a
// future incompatible layout fails loudly instead of silently.
const SchemaVersion = "mulix.state.v2"
