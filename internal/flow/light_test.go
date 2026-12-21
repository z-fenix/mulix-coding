package flow

import (
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/tracker"
)

func unclassified() State {
	s := New("words", "")
	s.ArtifactLayout, s.TasksDir = RuntimeIssuesLayout, ".mulix/.runtime/words/issues"
	return s
}

// light-ready takes a change straight to build with its spec as the one task,
// and asks for no confirmation (ADR 0016).
func TestLightReadyLeadsToBuild(t *testing.T) {
	s := unclassified()
	if s.Light() || s.QualityProject("root").Light {
		t.Fatal("a change is not light before light-ready")
	}
	next, err := Apply(s, EventLightReady)
	if err != nil || next.Phase != PhaseBuild || !next.Light() || next.DesignTrack != TrackLight || next.SpecApproved {
		t.Fatalf("light-ready: %+v (%v)", next, err)
	}
	if p := next.QualityProject("root"); !p.Light || !p.SingleTask {
		t.Fatalf("a light change's spec is its one task: %+v", p)
	}
}

// A classification only moves up, so light-ready is for a change nothing has
// classified, published or amended yet.
func TestOnlyAFreshChangeMayBeLight(t *testing.T) {
	if err := unclassified().CheckLight(); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, want string
		mutate     func(*State)
	}{
		{"legacy layout", "needs the runtime-issues-v2 layout", func(s *State) { s.ArtifactLayout = "" }},
		{"bounded", "already classified bounded", func(s *State) { s.DesignTrack = TrackBounded }},
		{"architectural", "already classified architectural", func(s *State) { s.DesignTrack = TrackArchitectural }},
		{"amended", "an amended change is no longer light", func(s *State) { s.DesignTrack = TrackLight; s.Amendments = []Amendment{{}} }},
		{"published", "this one's spec is published", func(s *State) {
			s.Tracker = &tracker.ChangeBinding{Issues: map[int]tracker.IssueBinding{0: {}}}
		}},
	} {
		s := unclassified()
		tc.mutate(&s)
		if err := s.CheckLight(); err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "design-skipped") {
			t.Errorf("%s: CheckLight() = %v, want %q and the other exits", tc.name, err, tc.want)
		}
	}
}

// Outgrowing the light track returns to specify, whose full spec the human has
// not confirmed yet; no other phase has anything to resume from.
func TestALightChangeAmendsOnlyToSpecify(t *testing.T) {
	s := unclassified().AsLight()
	s.Phase = PhaseVerify
	for _, to := range []Phase{PhaseDesign, PhaseTasks} {
		if err := s.CheckAmendmentTarget(to); err == nil || !strings.Contains(err.Error(), "amend to specify") {
			t.Errorf("amend to %s: %v", to, err)
		}
	}
	if err := s.CheckAmendmentTarget(PhaseSpecify); err != nil {
		t.Fatal(err)
	}
	s.BeginAmendment(Amendment{From: PhaseVerify, To: PhaseSpecify, Reason: "it changes the public interface"})
	if s.Phase != PhaseSpecify || s.Light() || s.SingleTask || s.SpecApproved || s.QualityProject("root").Light {
		t.Fatalf("an amended light change needs the full spec and its confirmation: %+v", s)
	}
	for event, want := range map[Event]DesignTrack{EventDesignSkipped: TrackBounded, EventSpecComplete: TrackArchitectural} {
		if next, err := Apply(s, event); err != nil || next.DesignTrack != want {
			t.Errorf("%s records %q (%v), want %q", event, next.DesignTrack, err, want)
		}
	}
}
