// Package flow implements the mulix phase state machine: a small, strict
// finite-state machine that governs a single change's progress through the
// spec-driven workflow. Phases and transitions are data, not convention, so
// both the guard CLI and the Claude Code PreToolUse hook can make the same
// allow/block decision from the same source of truth.
package flow

import (
	"fmt"
	"slices"
)

// Workflow is the phase-rule version a change was registered under. v2 is
// the only one left: the seven-phase v1 flow was retired (ADR 0007), and
// the state loader refuses a change that records v1 or no workflow.
type Workflow string

// WorkflowV2 is the flow every change follows (ADR 0003).
const WorkflowV2 Workflow = "v2"

// Valid reports whether w is the supported workflow version.
func (w Workflow) Valid() bool {
	return w == WorkflowV2
}

// Phase is one step of the mulix workflow.
type Phase string

const (
	// PhaseSpecify asks before it writes, then classifies the change as
	// bounded or architectural.
	PhaseSpecify Phase = "specify"
	// PhaseDesign gives an architectural change its full design and
	// explicit approval; a bounded change skips it.
	PhaseDesign Phase = "design"
	// PhaseTasks slices the approved scope into "## Task N" task cards.
	PhaseTasks Phase = "tasks"
	// PhaseBuild executes the tasks under tdd, inline, subagent-driven or
	// in parallel.
	PhaseBuild   Phase = "build"
	PhaseVerify  Phase = "verify"
	PhaseArchive Phase = "archive"
)

// Phases lists every phase in workflow order. Order matters: it's used for
// validation and for rendering progress.
var Phases = []Phase{
	PhaseSpecify,
	PhaseDesign,
	PhaseTasks,
	PhaseBuild,
	PhaseVerify,
	PhaseArchive,
}

// Valid reports whether p is a known phase.
func (p Phase) Valid() bool {
	return slices.Contains(Phases, p)
}

// Event is a named transition trigger. Events are the only way state may
// move between phases; there is no implicit "advance" operation.
type Event string

const (
	// EventSpecComplete leaves specify for design: an architectural change.
	EventSpecComplete Event = "spec-complete"
	// EventDesignSkipped leaves specify for tasks: a bounded change's
	// confirmed spec is its short design.
	EventDesignSkipped Event = "design-skipped"
	// EventLightReady leaves specify for build: a light change, whose spec is
	// its one task and needs no confirmation of its own (ADR 0016).
	EventLightReady      Event = "light-ready"
	EventDesignApproved  Event = "design-approved"
	EventTasksComplete   Event = "tasks-complete"
	EventBuildComplete   Event = "build-complete"
	EventVerifyPass      Event = "verify-pass"
	EventVerifyFail      Event = "verify-fail"
	EventArchiveFeedback Event = "archive-feedback"
	EventArchived        Event = "archived"
)

// Transition describes one legal (from-phase, event) -> to-phase move, plus
// the guard references that must all pass before the transition may be
// applied with --apply. Guards themselves live in the guard package; this
// table only names them so guard and flow stay decoupled.
type Transition struct {
	Event     Event
	From      Phase
	To        Phase
	GuardRefs []string
	// Effect mutates state fields beyond the phase change itself (e.g.
	// bumping a failure counter). Nil means no extra effect.
	Effect func(s *State)
}

// Table is the full set of legal transitions. Specify asks before it
// writes, so a confirmed spec leaves for design (architectural) or straight
// for tasks (bounded); a light change's leaves for build.
var Table = []Transition{
	{
		Event:     EventSpecComplete,
		From:      PhaseSpecify,
		To:        PhaseDesign,
		GuardRefs: []string{"acceptance-criteria-present", "spec-approved", "amendment-current"},
		// The exit records the classification (ADR 0010); the track only
		// moves up, so this exit is always open.
		Effect: func(s *State) {
			s.DesignTrack = TrackArchitectural
		},
	},
	{
		Event:     EventDesignSkipped,
		From:      PhaseSpecify,
		To:        PhaseTasks,
		GuardRefs: []string{"acceptance-criteria-present", "spec-approved", "design-track-bounded", "amendment-current"},
		Effect: func(s *State) {
			s.DesignTrack = TrackBounded
		},
	},
	{
		Event:     EventLightReady,
		From:      PhaseSpecify,
		To:        PhaseBuild,
		GuardRefs: []string{"light-change-allowed"},
		Effect: func(s *State) {
			*s = s.AsLight()
		},
	},
	{
		// Design has no skip event: it ends in an explicit approval.
		Event:     EventDesignApproved,
		From:      PhaseDesign,
		To:        PhaseTasks,
		GuardRefs: []string{"design-approved", "amendment-current"},
	},
	{
		Event:     EventTasksComplete,
		From:      PhaseTasks,
		To:        PhaseBuild,
		GuardRefs: []string{"tasks-have-task-sections", "acceptance-matrix-complete", "amendment-current"},
	},
	{
		Event:     EventBuildComplete,
		From:      PhaseBuild,
		To:        PhaseVerify,
		GuardRefs: []string{"execution-method-chosen", "plan-tasks-complete", "tdd-evidence-present", "amendment-current"},
		Effect: func(s *State) {
			s.invalidateVerification()
		},
	},
	{
		Event:     EventVerifyPass,
		From:      PhaseVerify,
		To:        PhaseArchive,
		GuardRefs: []string{"verification-evidence-current", "review-approval-current", "amendment-current"},
		Effect: func(s *State) {
			s.ArchiveConfirmation = ArchivePending
		},
	},
	{
		Event:     EventVerifyFail,
		From:      PhaseVerify,
		To:        PhaseBuild,
		GuardRefs: []string{"verification-failed", "blocked-review-decided"},
		Effect: func(s *State) {
			s.VerifyFailures++
			s.invalidateVerification()
			s.useReviewDecision()
		},
	},
	{
		Event:     EventVerifyFail,
		From:      PhaseArchive,
		To:        PhaseBuild,
		GuardRefs: []string{"verification-failed", "blocked-review-decided"},
		Effect: func(s *State) {
			s.VerifyFailures++
			s.invalidateVerification()
			s.useReviewDecision()
			s.ArchiveConfirmation = ArchivePending
		},
	},
	{
		Event:     EventArchiveFeedback,
		From:      PhaseArchive,
		To:        PhaseBuild,
		GuardRefs: []string{"feedback-target-confirmed", "blocked-review-decided"},
		Effect: func(s *State) {
			s.invalidateVerification()
			s.useReviewDecision()
			s.ArchiveConfirmation = ArchivePending
		},
	},
	{
		Event:     EventArchived,
		From:      PhaseArchive,
		To:        PhaseArchive,
		GuardRefs: []string{"archive-confirmed", "verification-evidence-current", "review-approval-current", "amendment-current"},
		Effect: func(s *State) {
			s.Archived = true
		},
	},
}

// Find returns the transition matching the current phase and event, or
// false if no such transition exists.
func Find(from Phase, event Event) (Transition, bool) {
	for _, t := range Table {
		if t.From == from && t.Event == event {
			return t, true
		}
	}
	return Transition{}, false
}

// NextEvents returns every event that is legal from phase, in table order.
// CLI commands use this to tell the user (or agent) what they can do next
// without hardcoding phase-specific logic outside this package.
func NextEvents(phase Phase) []Event {
	var events []Event
	for _, t := range Table {
		if t.From == phase {
			events = append(events, t.Event)
		}
	}
	return events
}

// Apply is a pure function: given a state and an event, it returns the new
// state (a copy) or an error if the event is not legal from the current
// phase. It does not check guards — the CLI transition command runs the
// declared guards before Apply (unless --force skips readiness). This
// mirrors comet's applyClassicTransition: the transition table enforces
// *structure* (what moves are legal at all), guards enforce *readiness*
// (whether the artifacts/evidence justify the move right now).
func Apply(s State, event Event) (State, error) {
	t, ok := Find(s.Phase, event)
	if !ok {
		return State{}, fmt.Errorf("flow: no transition for event %q from phase %q", event, s.Phase)
	}
	if s.Archived {
		return State{}, fmt.Errorf("flow: archived change %q cannot transition", s.Change)
	}
	next := s
	next.Phase = t.To
	if t.Effect != nil {
		t.Effect(&next)
	}
	return next, nil
}
