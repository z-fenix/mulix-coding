package flow

import (
	"slices"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/quality"
	"github.com/z-fenix/mulix-coding/internal/tracker"
)

func TestApply_LegalTransitionAdvancesPhase(t *testing.T) {
	s := New("add-login", "feat/add-login")
	s.SpecPath = "specs/add-login/spec.md"

	next, err := Apply(s, EventSpecComplete)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if next.Phase != PhaseTasks {
		t.Fatalf("expected phase %q, got %q", PhaseTasks, next.Phase)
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

func TestNew_RecordsWorkflowV3(t *testing.T) {
	if s := New("x", ""); s.Workflow != WorkflowV3 || !s.Workflow.Valid() {
		t.Fatalf("new change workflow = %q, want %q", s.Workflow, WorkflowV3)
	}
	for _, w := range []Workflow{"", "v1", "v2", "v4"} {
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

func TestNextEvents_SpecifyLeadsToTasksOrBuild(t *testing.T) {
	if events := NextEvents(PhaseSpecify); !slices.Equal(events, []Event{EventSpecComplete, EventSingleTask}) {
		t.Fatalf("expected [spec-complete single-task] from specify, got %v", events)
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

func TestTable_WalksFivePhasesInOrder(t *testing.T) {
	s := New("x", "")
	path := []Event{EventSpecComplete, EventTasksComplete, EventBuildComplete, EventVerifyPass}
	want := []Phase{PhaseTasks, PhaseBuild, PhaseVerify, PhaseArchive}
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
	if s.SingleTask || s.QualityProject("root").SingleTask {
		t.Fatal("a change with task cards is not a single task")
	}
	if len(Phases) != 5 || Phase("clarify").Valid() || Phase("design").Valid() {
		t.Fatalf("expected 5 phases without clarify and design, got %v", Phases)
	}
}

// single-task takes a change straight to build with its spec as the one task.
func TestSingleTaskLeadsToBuild(t *testing.T) {
	next, err := Apply(New("words", ""), EventSingleTask)
	if err != nil || next.Phase != PhaseBuild || !next.SingleTask || !next.QualityProject("root").SingleTask {
		t.Fatalf("single-task: %+v (%v)", next, err)
	}
}

// A spec is its change's one task only while nothing else holds the plan.
func TestOnlyAChangeWithoutAPlanIsASingleTask(t *testing.T) {
	if err := New("words", "").CheckSingleTask(); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, want string
		mutate     func(*State)
	}{
		{"task order", "already has a task plan", func(s *State) {
			s.Amendments = []Amendment{{TaskSet: &quality.TaskSet{Order: []int{1, 2}}}}
		}},
		{"cards before an amendment", "already has a task plan", func(s *State) {
			s.Amendments = []Amendment{{Before: quality.AmendmentInputs{Tasks: []quality.TaskInput{{Number: 1}}}}}
		}},
		{"published", "this one's spec is published", func(s *State) {
			s.Tracker = &tracker.ChangeBinding{Issues: map[int]tracker.IssueBinding{0: {}}}
		}},
	} {
		s := New("words", "")
		tc.mutate(&s)
		if err := s.CheckSingleTask(); err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "spec-complete") {
			t.Errorf("%s: CheckSingleTask() = %v, want %q and the other exit", tc.name, err, tc.want)
		}
	}
	// An amendment by itself leaves the spec free to be the task again.
	s := New("words", "")
	s.Phase, s.SingleTask, s.Approval = PhaseBuild, true, &Approval{}
	s.BeginAmendment(Amendment{From: PhaseBuild, To: PhaseSpecify, Reason: "acceptance changed"})
	if err := s.CheckSingleTask(); err != nil || s.SingleTask || s.Approval != nil {
		t.Fatalf("an amended single task needs only its confirmation again: %+v (%v)", s, err)
	}
}
