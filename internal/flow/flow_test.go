package flow

import (
	"slices"
	"testing"
)

func TestApply_LegalTransitionAdvancesPhase(t *testing.T) {
	s := New("add-login", "feat/add-login")
	s.SpecPath = "specs/add-login/spec.md"

	next, err := Apply(s, EventSpecComplete)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if next.Phase != PhaseDesign {
		t.Fatalf("expected phase %q, got %q", PhaseDesign, next.Phase)
	}
	// Apply must not mutate the original.
	if s.Phase != PhaseSpecify {
		t.Fatalf("Apply mutated the original state's phase: %q", s.Phase)
	}
}

func TestApply_IllegalEventFromPhaseErrors(t *testing.T) {
	s := New("add-login", "feat/add-login")

	// Can't jump straight to verify-pass from specify.
	_, err := Apply(s, EventVerifyPass)
	if err == nil {
		t.Fatal("expected error for illegal transition, got nil")
	}
}

func TestApply_VerifyFailReturnsToBuildAndIncrementsCounter(t *testing.T) {
	s := New("add-login", "feat/add-login")
	s.Phase = PhaseVerify
	s.VerifyFailures = 2

	next, err := Apply(s, EventVerifyFail)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if next.Phase != PhaseBuild {
		t.Fatalf("expected phase %q, got %q", PhaseBuild, next.Phase)
	}
	if next.VerifyFailures != 3 {
		t.Fatalf("expected verify_failures=3, got %d", next.VerifyFailures)
	}
	if next.VerifyResult != VerifyPending {
		t.Fatalf("expected verify_result reset to pending, got %q", next.VerifyResult)
	}
}

func TestApply_VerifyPassSetsArchivePending(t *testing.T) {
	s := New("add-login", "feat/add-login")
	s.Phase = PhaseVerify

	next, err := Apply(s, EventVerifyPass)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if next.Phase != PhaseArchive {
		t.Fatalf("expected phase %q, got %q", PhaseArchive, next.Phase)
	}
	if next.ArchiveConfirmation != ArchivePending {
		t.Fatalf("expected archive_confirmation=pending, got %q", next.ArchiveConfirmation)
	}
}

func TestApply_BuildCompleteResetsVerifyResultToPending(t *testing.T) {
	s := New("add-login", "feat/add-login")
	s.Phase = PhaseBuild
	s.VerifyResult = VerifyFail

	next, err := Apply(s, EventBuildComplete)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if next.Phase != PhaseVerify {
		t.Fatalf("expected phase %q, got %q", PhaseVerify, next.Phase)
	}
	if next.VerifyResult != VerifyPending {
		t.Fatalf("expected verify_result reset to pending, got %q", next.VerifyResult)
	}
}

func TestNew_RecordsWorkflowV2(t *testing.T) {
	if s := New("x", ""); s.Workflow != WorkflowV2 || !s.Workflow.Valid() {
		t.Fatalf("new change workflow = %q, want %q", s.Workflow, WorkflowV2)
	}
	for _, w := range []Workflow{"", "v1", "v3"} {
		if w.Valid() {
			t.Fatalf("workflow %q must not be valid", w)
		}
	}
}

func TestFind_UnknownEventFromPhase(t *testing.T) {
	if _, ok := Find(PhaseArchive, EventSpecComplete); ok {
		t.Fatal("expected no transition, got one")
	}
}

func TestNextEvents_SpecifyLeadsToDesignTasksOrBuild(t *testing.T) {
	if events := NextEvents(PhaseSpecify); !slices.Equal(events, []Event{EventSpecComplete, EventDesignSkipped, EventLightReady}) {
		t.Fatalf("expected [spec-complete design-skipped light-ready] from specify, got %v", events)
	}
}

func TestNextEvents_ArchiveSupportsRevalidationFailureRecovery(t *testing.T) {
	events := NextEvents(PhaseArchive)
	if len(events) != 3 || events[0] != EventVerifyFail || events[1] != EventArchiveFeedback || events[2] != EventArchived {
		t.Fatalf("expected [verify-fail archive-feedback archived], got %v", events)
	}
}

func TestApply_ArchivedChangeCannotReturnToBuild(t *testing.T) {
	s := New("x", "")
	s.Phase = PhaseArchive
	s.Archived = true
	for _, event := range []Event{EventVerifyFail, EventArchiveFeedback, EventArchived} {
		if _, err := Apply(s, event); err == nil {
			t.Fatalf("already archived change accepted %s", event)
		}
	}
}

func TestPhaseValid(t *testing.T) {
	if !PhaseBuild.Valid() {
		t.Fatal("expected PhaseBuild to be valid")
	}
	if Phase("bogus").Valid() {
		t.Fatal("expected bogus phase to be invalid")
	}
}

func TestTable_WalksSixPhasesInOrder(t *testing.T) {
	s := New("x", "")
	path := []Event{EventSpecComplete, EventDesignApproved, EventTasksComplete, EventBuildComplete, EventVerifyPass}
	want := []Phase{PhaseDesign, PhaseTasks, PhaseBuild, PhaseVerify, PhaseArchive}
	for i, e := range path {
		var err error
		s, err = Apply(s, e)
		if err != nil {
			t.Fatalf("Apply(%s): %v", e, err)
		}
		if s.Phase != want[i] {
			t.Fatalf("after %s: phase %q, want %q", e, s.Phase, want[i])
		}
	}
	if len(Phases) != 6 || Phase("clarify").Valid() {
		t.Fatalf("expected 6 phases without clarify, got %v", Phases)
	}
}

func TestNextEvents_DesignHasNoSkip(t *testing.T) {
	events := NextEvents(PhaseDesign)
	if len(events) != 1 || events[0] != EventDesignApproved {
		t.Fatalf("expected only [design-approved] from design, got %v", events)
	}
}

func TestDesignSkippedLeadsToTasks(t *testing.T) {
	next, err := Apply(New("x", ""), EventDesignSkipped)
	if err != nil || next.Phase != PhaseTasks {
		t.Fatalf("expected design-skipped to reach tasks, got %q (%v)", next.Phase, err)
	}
}

// The track picks the executor unless one is recorded (ADR 0010); parallel
// is only ever an explicit choice.
func TestExecutionDefaultsFromTheTrack(t *testing.T) {
	for _, tc := range []struct {
		track    DesignTrack
		recorded ExecutionMethod
		want     ExecutionMethod
	}{
		{"", "", ""},
		{TrackLight, "", ExecInline},
		{TrackBounded, "", ExecInline},
		{TrackArchitectural, "", ExecSubagentDriven},
		{TrackBounded, ExecParallel, ExecParallel},
		{TrackArchitectural, ExecInline, ExecInline},
	} {
		s := New("x", "")
		s.DesignTrack, s.ExecutionMethod = tc.track, tc.recorded
		if got := s.Execution(); got != tc.want {
			t.Errorf("track %q recorded %q: Execution() = %q, want %q", tc.track, tc.recorded, got, tc.want)
		}
	}
}
