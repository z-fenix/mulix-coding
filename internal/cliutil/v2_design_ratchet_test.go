package cliutil

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/state"
)

// A change amends to specify, design or tasks; clarify was retired. Hidden
// complexity found after a bounded change left specify makes it
// architectural; the classification never moves back down.
func TestV2AmendmentsRatchetBoundedToArchitectural(t *testing.T) {
	root := chdirTemp(t)
	qualityCommand(t, "_setup", "--dir", root, "--host", "claude", "--tracker", "markdown")
	qualityCommand(t, "new", "growing words")
	id, err := state.Active(root)
	if err != nil {
		t.Fatal(err)
	}
	s, err := state.Load(root, id)
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(root, filepath.FromSlash(s.SpecPath)), v2SpecFixture)
	qualityCommand(t, "state", "set", "design_track", "bounded")
	qualityCommand(t, "state", "set", "spec_approved", "true")
	qualityCommand(t, "state", "transition", "design-skipped")

	rejectDeliveryCommand(t, "amend to specify, design, or tasks", "amend", "clarify", "--reason", "revisit answers", "--dry-run")
	out := qualityCommand(t, "amend", "design", "--reason", "hidden complexity", "--dry-run")
	if !strings.Contains(out, "Reclassify: bounded -> architectural (the design track only moves up)") {
		t.Fatalf("the preview should show the reclassification:\n%s", out)
	}
	confirmAmendment(t, "design", "--reason", "hidden complexity")
	if s, err = state.Load(root, id); err != nil || s.Phase != flow.PhaseDesign || s.DesignTrack != flow.TrackArchitectural || !s.SpecApproved {
		t.Fatalf("a bounded change amended to design becomes architectural and keeps its spec: %+v %v", s, err)
	}
	rejectDeliveryCommand(t, "only moves up", "state", "set", "design_track", "bounded")

	out = qualityCommand(t, "amend", "specify", "--reason", "acceptance changed", "--dry-run")
	if !strings.Contains(out, "Reconfirm: the revised spec; the design track stays architectural") {
		t.Fatalf("the preview should say what returning to specify keeps:\n%s", out)
	}
	confirmAmendment(t, "specify", "--reason", "acceptance changed")
	if s, err = state.Load(root, id); err != nil || s.Phase != flow.PhaseSpecify || s.DesignTrack != flow.TrackArchitectural || s.SpecApproved {
		t.Fatalf("returning to specify withdraws the confirmation but keeps the track: %+v %v", s, err)
	}
	rejectDeliveryCommand(t, "only moves up", "state", "set", "design_track", "bounded")
	rejectDeliveryCommand(t, "design_track bounded", "state", "transition", "design-skipped")
}
