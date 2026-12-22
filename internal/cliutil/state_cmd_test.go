package cliutil

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/quality"
	"github.com/z-fenix/mulix-coding/internal/state"
)

// saveStateForTest writes s directly via the state package, bypassing the
// CLI's own guard-gated transitions, so tests can jump straight to the
// phase they want to exercise.
func saveStateForTest(t *testing.T, root string, s flow.State) {
	t.Helper()
	if err := state.Save(root, s); err != nil {
		t.Fatalf("state.Save: %v", err)
	}
}

// confirmForTest records the human's delivery confirmation of the change's
// files as they are now, without the checks mulix approve runs first.
func confirmForTest(t *testing.T, root string, s *flow.State) {
	t.Helper()
	inputs, err := quality.ReadAmendmentInputs(s.QualityProject(root))
	if err != nil {
		t.Fatalf("read the texts to confirm: %v", err)
	}
	s.Approval = &flow.Approval{At: time.Now().UTC(), Inputs: inputs}
}

func TestStateSet_RefusesRetiredFields(t *testing.T) {
	dir := chdirTemp(t)
	initMulixRoot(t, dir)
	saveStateForTest(t, dir, flow.New("add-login", ""))
	if err := state.SetActive(dir, "add-login"); err != nil {
		t.Fatalf("SetActive: %v", err)
	}
	for _, field := range []string{"design_track", "design_path", "design_approved", "execution_method", "autonomous", "single_task", "spec_approved", "commit_authorized", "approval"} {
		rejectDeliveryCommand(t, field, "state", "set", field, "true")
	}
}
func TestTransition_ArchivingActiveChangeClearsActiveMarker(t *testing.T) {
	dir := chdirTemp(t)
	initMulixRoot(t, dir)

	readyArchiveFixture(t, dir, "add-login")
	qualityCommand(t, "state", "transition", "archived")

	if _, err := os.Stat(filepath.Join(dir, ".mulix", "active")); !os.IsNotExist(err) {
		t.Fatalf("expected .mulix/active to be removed after archiving the active change, stat err = %v", err)
	}
	if _, err := state.Active(dir); err == nil {
		t.Fatal("expected no active change after archiving it")
	}
}

func TestTransition_ArchivingNonActiveChangeLeavesActiveMarkerAlone(t *testing.T) {
	dir := chdirTemp(t)
	initMulixRoot(t, dir)

	readyArchiveFixture(t, dir, "add-login")

	other := flow.New("other-change", "")
	saveStateForTest(t, dir, other)
	if err := state.SetActive(dir, "other-change"); err != nil {
		t.Fatalf("SetActive: %v", err)
	}

	qualityCommand(t, "state", "transition", "archived", "--change", "add-login")

	active, err := state.Active(dir)
	if err != nil {
		t.Fatalf("Active: %v", err)
	}
	if active != "other-change" {
		t.Fatalf("expected active change to remain %q, got %q", "other-change", active)
	}
}
