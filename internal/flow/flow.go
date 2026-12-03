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

// Workflow is the phase-rule version a change was registered under. A
// change keeps it until archived; a tool upgrade never switches it.
type Workflow string

const (
	// WorkflowV1 is the seven-phase flow. State written before versions
	// existed records no workflow and reads as v1.
	WorkflowV1 Workflow = "v1"
	// WorkflowV2 is the flow every newly registered change follows (ADR 0003).
	WorkflowV2 Workflow = "v2"
)

// Workflows lists every known workflow version.
var Workflows = []Workflow{WorkflowV1, WorkflowV2}

// Valid reports whether w is a known workflow version.
func (w Workflow) Valid() bool {
	return slices.Contains(Workflows, w)
}

// Phase is one step of the mulix workflow.
type Phase string

const (
	PhaseSpecify Phase = "specify"
	PhaseClarify Phase = "clarify"
	// PhaseDesign runs the brainstorming skill: classify the change,
	// design it, get explicit approval.
	PhaseDesign Phase = "design"
	// PhaseTasks runs the writing-plans skill: the approved design becomes
	// tasks.md, an executable "## Task N" plan.
	PhaseTasks Phase = "tasks"
	// PhaseBuild executes tasks.md under test-driven-development, through
	// subagent-driven-development or executing-plans.
	PhaseBuild   Phase = "build"
	PhaseVerify  Phase = "verify"
	PhaseArchive Phase = "archive"
)

// Phases lists every phase in workflow order. Order matters: it's used for
// validation and for rendering progress.
var Phases = []Phase{
	PhaseSpecify,
	PhaseClarify,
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
	EventSpecComplete    Event = "spec-complete"
	EventClarifyComplete Event = "clarify-complete"
	EventClarifySkipped  Event = "clarify-skipped"
	// EventDesignSkipped leaves a v2 specify for tasks: a bounded change's
	// confirmed spec is its short design.
	EventDesignSkipped   Event = "design-skipped"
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

// Table is the full set of legal v1 transitions.
var Table = []Transition{
	{
		Event:     EventSpecComplete,
		From:      PhaseSpecify,
		To:        PhaseClarify,
		GuardRefs: []string{"spec-artifact-present", "acceptance-criteria-present", "amendment-current"},
	},
	{
		Event:     EventClarifyComplete,
		From:      PhaseClarify,
		To:        PhaseDesign,
		GuardRefs: []string{"clarify-recorded", "amendment-current"},
	},
	{
		Event:     EventClarifySkipped,
		From:      PhaseClarify,
		To:        PhaseDesign,
		GuardRefs: []string{"clarify-skip-acknowledged", "amendment-current"},
	},
	{
		// There is no skip event: every brainstorming path ends in an
		// explicit approval.
		Event:     EventDesignApproved,
		From:      PhaseDesign,
		To:        PhaseTasks,
		GuardRefs: []string{"design-approved", "amendment-current"},
	},
	{
		Event:     EventTasksComplete,
		From:      PhaseTasks,
		To:        PhaseBuild,
		GuardRefs: []string{"tasks-artifact-present", "tasks-have-task-sections", "acceptance-matrix-complete", "amendment-current"},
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
		GuardRefs: []string{"verification-report-present", "verify-result-pass", "verification-evidence-current", "review-approval-current", "amendment-current"},
		Effect: func(s *State) {
			s.ArchiveConfirmation = ArchivePending
		},
	},
	{
		Event:     EventVerifyFail,
		From:      PhaseVerify,
		To:        PhaseBuild,
		GuardRefs: []string{"verification-failed"},
		Effect: func(s *State) {
			s.VerifyFailures++
			s.invalidateVerification()
		},
	},
	{
		Event:     EventVerifyFail,
		From:      PhaseArchive,
		To:        PhaseBuild,
		GuardRefs: []string{"verification-failed"},
		Effect: func(s *State) {
			s.VerifyFailures++
			s.invalidateVerification()
			s.ArchiveConfirmation = ArchivePending
		},
	},
	{
		Event:     EventArchiveFeedback,
		From:      PhaseArchive,
		To:        PhaseBuild,
		GuardRefs: []string{"feedback-target-confirmed"},
		Effect: func(s *State) {
			s.invalidateVerification()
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

// TableV2 is the full set of legal v2 transitions. Specify asks before it
// writes, so there is no clarify phase; a confirmed spec leaves for design
// (architectural) or straight for tasks (bounded). Later phases match v1.
var TableV2 = tableV2()

func tableV2() []Transition {
	exit := func(event Event, to Phase, track string) Transition {
		return Transition{Event: event, From: PhaseSpecify, To: to,
			GuardRefs: []string{"spec-artifact-present", "acceptance-criteria-present", "spec-approved", track, "amendment-current"}}
	}
	out := []Transition{
		exit(EventSpecComplete, PhaseDesign, "design-track-architectural"),
		exit(EventDesignSkipped, PhaseTasks, "design-track-bounded"),
	}
	for _, t := range Table {
		if t.From != PhaseSpecify && t.From != PhaseClarify {
			out = append(out, t)
		}
	}
	return out
}

// TableFor returns the transition table workflow w follows.
func TableFor(w Workflow) []Transition {
	if w == WorkflowV2 {
		return TableV2
	}
	return Table
}

// Find returns the transition matching the workflow, current phase and
// event, or false if no such transition exists.
func Find(w Workflow, from Phase, event Event) (Transition, bool) {
	for _, t := range TableFor(w) {
		if t.From == from && t.Event == event {
			return t, true
		}
	}
	return Transition{}, false
}

// NextEvents returns every event that is legal from phase under workflow w,
// in table order. CLI commands use this to tell the user (or agent) what
// they can do next without hardcoding phase-specific logic outside this
// package.
func NextEvents(w Workflow, phase Phase) []Event {
	var events []Event
	for _, t := range TableFor(w) {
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
	t, ok := Find(s.WorkflowVersion(), s.Phase, event)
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
