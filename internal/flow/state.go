package flow

import (
	"fmt"
	"slices"
	"time"

	"github.com/z-fenix/mulix-coding/internal/integration"
	"github.com/z-fenix/mulix-coding/internal/quality"
	"github.com/z-fenix/mulix-coding/internal/tracker"
)

// VerifyResult tracks the outcome of the most recent verify phase run.
type VerifyResult string

const (
	VerifyPending VerifyResult = "pending"
	VerifyPass    VerifyResult = "pass"
	VerifyFail    VerifyResult = "fail"
)

// ArchiveConfirmation tracks whether the human has explicitly confirmed
// archival. It is never inferred from silence.
type ArchiveConfirmation string

const (
	ArchiveUnset     ArchiveConfirmation = ""
	ArchivePending   ArchiveConfirmation = "pending"
	ArchiveConfirmed ArchiveConfirmation = "confirmed"
)

// DesignTrack is the impact class specify gives the change: how much design
// process it needs before tasks. There is no spike track: exploration is not
// registered as a delivery change, so its output is code that ships.
type DesignTrack string

const (
	// TrackLight is a bounded change of one task and few criteria that keeps
	// only the four floors (ADR 0016): no task receipts and no Issues.
	TrackLight         DesignTrack = "light"
	TrackBounded       DesignTrack = "bounded"
	TrackArchitectural DesignTrack = "architectural"
)

// DesignTracks lists every valid track, lowest first: a change only moves up.
var DesignTracks = []DesignTrack{TrackLight, TrackBounded, TrackArchitectural}

// Valid reports whether t is a known track.
func (t DesignTrack) Valid() bool {
	return slices.Contains(DesignTracks, t)
}

// ExecutionMethod is how the build phase executes tasks.md, chosen by the
// human at the start of the build phase.
type ExecutionMethod string

const (
	// ExecSubagentDriven: a fresh implementer subagent per plan task, a
	// task review after each, a whole-branch review at the end.
	ExecSubagentDriven ExecutionMethod = "subagent-driven"
	// ExecInline: every plan task implemented in the session itself, one
	// whole-branch review at the end.
	ExecInline ExecutionMethod = "inline"
	// ExecParallel: a fresh implementer per ready task, each in its own
	// worktree at once, integrated one at a time in the main checkout where
	// the receipts are taken. Only with commit authorization.
	ExecParallel ExecutionMethod = "parallel"
)

// Execution is the method build uses: the recorded choice, or the track's
// default (ADR 0010): inline for a light or bounded change, a fresh subagent
// per task for an architectural one. Parallel is only ever chosen explicitly.
func (s State) Execution() ExecutionMethod {
	if s.ExecutionMethod != "" {
		return s.ExecutionMethod
	}
	switch s.DesignTrack {
	case TrackLight, TrackBounded:
		return ExecInline
	case TrackArchitectural:
		return ExecSubagentDriven
	}
	return ""
}

// ExecutionMethods lists every valid execution method.
var ExecutionMethods = []ExecutionMethod{ExecSubagentDriven, ExecInline, ExecParallel}

// Valid reports whether m is a known execution method.
func (m ExecutionMethod) Valid() bool {
	return slices.Contains(ExecutionMethods, m)
}

// State is the full persisted record for one change/feature moving through
// the mulix workflow. One State lives at
// .mulix/.runtime/<change-id>/state.yaml, next to the design and execution
// artifacts the design and build phases produce for that change. Unknown
// fields on disk are treated as errors by the state package's loader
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
	TasksPath  string `yaml:"tasks_path,omitempty"`
	ReportPath string `yaml:"report_path,omitempty"`

	// SpecApproved records the human's confirmation of the spec. For a
	// bounded change it also approves the design the spec records.
	SpecApproved bool `yaml:"spec_approved,omitempty"`

	// An empty DesignPath is still readable for changes that passed Design
	// before bounded approvals required a durable short design.
	DesignTrack    DesignTrack `yaml:"design_track,omitempty"`
	DesignPath     string      `yaml:"design_path,omitempty"`
	DesignApproved bool        `yaml:"design_approved,omitempty"`
	// SingleTask marks a bounded change whose one task is its spec (ADR
	// 0010): tasks-complete --single-task records it, the task directory
	// holds no card and the tracker binds no task Issue. light-ready records
	// it for every light change. An amendment clears it, so the tasks phase
	// plans again.
	SingleTask bool `yaml:"single_task,omitempty"`

	// ExecutionMethod is the human's choice, at the start of the build
	// phase, of how tasks.md's "## Task N" sections get executed.
	ExecutionMethod ExecutionMethod `yaml:"execution_method,omitempty"`
	// CommitAuthorized records the human's one-time permission, given with
	// the task confirmation or else in build, to commit completed tasks
	// locally on the change's branch. It never covers pushing, opening a
	// request or merging.
	CommitAuthorized bool `yaml:"commit_authorized,omitempty"`
	// Autonomous is pinned by mulix new from the project's tracker setting
	// (ADR 0005): the agent publishes, synchronizes and closes this change's
	// Issues and commits locally without asking, so CommitAuthorized starts
	// true. Pushing, opening a request and merging still need the human.
	Autonomous bool `yaml:"autonomous,omitempty"`

	VerifyResult   VerifyResult             `yaml:"verify_result,omitempty"`
	VerifyFailures int                      `yaml:"verify_failures"`
	ReviewApproval *quality.ReviewApproval  `yaml:"review_approval,omitempty"`
	ReviewHistory  []quality.ReviewApproval `yaml:"review_history,omitempty"`
	// ReviewBlocked is the latest two-axis review that found blocking
	// findings (ADR 0006). It lets verify-fail return to build and stays
	// through the fix until an approval replaces it. It counts its rounds,
	// and holds the human's decision from the second on (ADR 0015).
	ReviewBlocked *quality.ReviewBlock `yaml:"review_blocked,omitempty"`

	// QualityRuns are written by the test/verify commands, never state set.
	// Reports are readable summaries; these receipts drive readiness checks.
	QualityRuns []quality.RunRecord `yaml:"quality_runs,omitempty"`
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
	// suites that failed in a final run: those cannot be owed on that content.
	OwedSuites    []quality.OwedSuite    `yaml:"owed_suites,omitempty"`
	OwedPayments  []quality.OwedPayment  `yaml:"owed_payments,omitempty"`
	SuiteFailures []quality.SuiteFailure `yaml:"suite_failures,omitempty"`
	// Regression is the full backstop archive accepted, when the quality
	// policy declares one (ADR 0015).
	Regression     *quality.RegressionEvidence `yaml:"regression,omitempty"`
	GuardOverrides []GuardOverride             `yaml:"guard_overrides,omitempty"`

	ArchiveConfirmation ArchiveConfirmation      `yaml:"archive_confirmation,omitempty"`
	Archived            bool                     `yaml:"archived"`
	Integration         *integration.State       `yaml:"integration,omitempty"`
	ArchiveFeedback     []ArchiveFeedback        `yaml:"archive_feedback,omitempty"`
	Amendments          []Amendment              `yaml:"amendments,omitempty"`
	ApprovedInputs      *quality.AmendmentInputs `yaml:"approved_inputs,omitempty"`
	IntegrationHistory  []integration.State      `yaml:"integration_history,omitempty"`

	CreatedAt time.Time `yaml:"created_at"`
	UpdatedAt time.Time `yaml:"updated_at"`
}

// GuardOverride records recovery, not successful verification.
type GuardOverride struct {
	Event  Event     `yaml:"event"`
	Phase  Phase     `yaml:"phase"`
	Reason string    `yaml:"reason"`
	Checks []string  `yaml:"checks"`
	At     time.Time `yaml:"at"`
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
	if r, ok := quality.Latest(s.QualityRuns, 0, "verify"); ok {
		f.VerificationID = r.ID
	}
	s.ArchiveFeedback = append(slices.Clone(s.ArchiveFeedback), f)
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

// invalidateVerification keeps task provenance but requires a new final run
// after corrective work or entry into a new verification cycle. Clone the
// receipt slice because flow.Apply is a pure copy operation.
func (s *State) invalidateVerification() {
	s.VerifyResult = VerifyPending
	// They concern a merge result the change will no longer have.
	s.RegressionBaseline, s.RegressionWaivers, s.OwedPayments = nil, nil, nil
	if s.Integration != nil {
		s.RememberIntegrationPreparation()
		s.Integration = &integration.State{Target: s.Integration.Target}
	}
	s.QualityRuns = slices.Clone(s.QualityRuns)
	for i := range s.QualityRuns {
		if s.QualityRuns[i].Task == 0 && s.QualityRuns[i].Stage == "verify" {
			s.QualityRuns[i].Success = false
			s.QualityRuns[i].Error = "verification invalidated by phase transition; run mulix verify again"
		}
	}
}

// RuntimeIssuesLayout identifies configured changes with per-issue artifacts.
// runtime-issues-v1 is retired (ADR 0009): state.Load refuses changes pinned to it.
const RuntimeIssuesLayout = "runtime-issues-v2"

// PlanPath returns the issue directory for configured changes and the legacy plan file otherwise.
func (s State) PlanPath() string {
	if s.ArtifactLayout == RuntimeIssuesLayout {
		return s.TasksDir
	}
	return s.TasksPath
}

// Light reports whether the change is delivered as a light one (ADR 0016). An
// amended light change is not: it keeps the track only until it leaves
// specify again as bounded or architectural.
func (s State) Light() bool {
	return s.DesignTrack == TrackLight && s.SingleTask
}

// AsLight returns s classified light, its spec being its one task.
func (s State) AsLight() State {
	s.DesignTrack, s.SingleTask = TrackLight, true
	return s
}

// CheckLight reports why s may no longer be classified light: the track only
// moves up, and a published spec or an amendment belongs to the full flow.
func (s State) CheckLight() error {
	const exits = "leave specify by design-skipped (bounded) or spec-complete (architectural)"
	switch {
	case s.ArtifactLayout != RuntimeIssuesLayout:
		return fmt.Errorf("a light change needs the %s layout; %s", RuntimeIssuesLayout, exits)
	case len(s.Amendments) != 0:
		return fmt.Errorf("an amended change is no longer light; %s", exits)
	case s.DesignTrack != "":
		return fmt.Errorf("this change is already classified %s, and the classification only moves up; %s", s.DesignTrack, exits)
	case s.Tracker != nil && len(s.Tracker.Issues) != 0:
		return fmt.Errorf("a light change has no Issue, but this one's spec is published; %s", exits)
	}
	return nil
}

// QualityProject supplies the pinned inputs to every quality consumer.
func (s State) QualityProject(root string) quality.Project {
	p := quality.Project{Root: root, Change: s.Change, SpecPath: s.SpecPath, ReportPath: s.ReportPath, DesignPath: s.DesignPath, Waivers: s.BaselineWaivers, Owed: s.OwedSuites}
	if s.Phase == PhaseArchive {
		// Only verify-pass checks tracking Issues, so a final run taken after
		// it may pass on the waivers it confirmed, and on no other.
		p.Waivers = slices.DeleteFunc(slices.Clone(p.Waivers), func(w quality.BaselineWaiver) bool { return w.IssueOpenAt.IsZero() })
	}
	if s.ArtifactLayout == RuntimeIssuesLayout {
		p.TasksDir, p.SingleTask, p.Light = s.PlanPath(), s.SingleTask, s.Light()
	} else {
		p.TasksPath = s.PlanPath()
	}
	p.TaskSet = s.TaskSet()
	if a := s.LatestAmendment(); a != nil {
		p.AmendedContract = a.ApprovedPlan
		for _, task := range a.RetainedPrefix() {
			p.RetainedTasks = append(p.RetainedTasks, task.Number)
		}
	}
	return p
}

// New returns a fresh State for a newly created change, starting in the
// first phase of the workflow.
func New(change, branch string) State {
	now := time.Now().UTC()
	return State{
		Schema:       SchemaVersion,
		Change:       change,
		Branch:       branch,
		Phase:        PhaseSpecify,
		Workflow:     WorkflowV2,
		VerifyResult: VerifyPending,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
}

// SchemaVersion is written into every state file and checked on load so a
// future incompatible layout fails loudly instead of silently.
const SchemaVersion = "mulix.state.v2"
