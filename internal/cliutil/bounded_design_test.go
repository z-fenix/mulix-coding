package cliutil

import (
	"os"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/state"
)

func TestBoundedDesignRestoresInAnotherSessionWithoutMigratingOlderDesign(t *testing.T) {
	root, store := sessionProject(t)
	s := flow.New("X", "")
	s.Phase, s.DesignTrack, s.DesignApproved = flow.PhaseDesign, flow.TrackBounded, true
	s.SpecPath = "docs/specs/X/spec.md"
	qualityCLIFile(t, root, s.SpecPath, fakeTrackerSpec)
	saveStateForTest(t, root, s)
	selectForSession(t, store, "writer", "X")
	before := trackerRead(t, state.PathFor(root, "X"))
	rejectDeliveryCommand(t, "design-approved", "state", "transition", "design-approved", "--session-id", "writer")
	if trackerRead(t, state.PathFor(root, "X")) != before {
		t.Fatal("missing short design advanced state")
	}
	path := ".mulix/.runtime/X/specs/bounded.md"
	qualityCLIFile(t, root, path, "# Short design\nAccepted behavior: preserve exact return value.\n")
	qualityCommand(t, "state", "set", "design_path", path, "--session-id", "writer")
	qualityCommand(t, "state", "transition", "design-approved", "--session-id", "writer")
	selectForSession(t, store, "reader", "X")
	view := qualityCommand(t, "state", "show", "--session-id", "reader")
	if !strings.Contains(view, "phase:         tasks") || !strings.Contains(view, "approved=true path="+path) {
		t.Fatalf("new session lost approved design:\n%s", view)
	}
	data, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(data), "preserve exact return value") {
		t.Fatalf("new session cannot inspect acceptance scope: %v", err)
	}
	old := flow.New("Y", "")
	old.Phase, old.DesignTrack, old.DesignApproved = flow.PhaseBuild, flow.TrackBounded, true
	saveStateForTest(t, root, old)
	selectForSession(t, store, "older", "Y")
	view = qualityCommand(t, "state", "show", "--session-id", "older")
	if !strings.Contains(view, "phase:         build") || !strings.Contains(view, "track=bounded approved=true path=\n") {
		t.Fatalf("an older change already past Design needs a new approval:\n%s", view)
	}
}
