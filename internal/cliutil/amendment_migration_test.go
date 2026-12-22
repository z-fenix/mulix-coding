package cliutil

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/state"
)

// A task set nobody approved cannot be amended: finished work does not
// establish it.
func TestAmendmentNeedsTheApprovedTaskSet(t *testing.T) {
	root := chdirTemp(t)
	initMulixRoot(t, root)
	s := setupQualityCLI(t, root, "quality")
	s.Approval = nil
	saveStateForTest(t, root, s)
	args := []string{"amend", "tasks", "--reason", "update the existing check", "--dry-run"}
	rejectDeliveryCommand(t, "no record of the task set that was approved", args...)
	buildValue(t, root)
	rejectDeliveryCommand(t, "no record of the task set that was approved", args...)
}

func TestFirstAmendmentDoesNotAdoptAnAlreadyReducedTaskSet(t *testing.T) {
	root := chdirTemp(t)
	initMulixRoot(t, root)
	s := setupIssueQualityCLI(t, root, "issue", flow.PhaseTasks)
	qualityCommand(t, "state", "transition", "tasks-complete")
	before := trackerRead(t, state.PathFor(root, s.Change))
	if err := os.Remove(filepath.Join(root, filepath.FromSlash(s.TasksDir+"/02-existing.md"))); err != nil {
		t.Fatal(err)
	}
	rejectDeliveryCommand(t, "task set", "amend", "tasks", "--reason", "update the existing check", "--dry-run")
	if trackerRead(t, state.PathFor(root, s.Change)) != before {
		t.Fatal("reduced set changed the approved record")
	}
}

func TestTaskAmendmentDoesNotAdoptAnAlreadyChangedSpecification(t *testing.T) {
	root := chdirTemp(t)
	initMulixRoot(t, root)
	s := setupIssueQualityCLI(t, root, "issue", flow.PhaseTasks)
	qualityCommand(t, "state", "transition", "tasks-complete")
	confirmAmendment(t, "tasks", "--reason", "same acceptance and task identities")
	qualityCommand(t, "approve")
	qualityCommand(t, "state", "transition", "tasks-complete")
	old := trackerRead(t, filepath.Join(root, filepath.FromSlash(s.SpecPath)))
	qualityCLIFile(t, root, s.SpecPath, strings.Replace(old, "exactly two", "exactly three", 1))
	rejectDeliveryCommand(t, "specification", "amend", "tasks", "--reason", "cannot adopt a changed criterion here", "--dry-run")
	confirmAmendment(t, "specify", "--reason", "reapprove the affected acceptance criterion")
}

func TestAmendmentKeepsArchivedHistoryReadOnly(t *testing.T) {
	root := chdirTemp(t)
	initMulixRoot(t, root)
	s := flow.New("old-archive", "")
	s.Phase, s.Archived = flow.PhaseArchive, true
	saveStateForTest(t, root, s)
	path := state.PathFor(root, s.Change)
	before := trackerRead(t, path)
	view := qualityCommand(t, "state", "show", "--change", s.Change)
	if !strings.Contains(view, "archived:      true") {
		t.Fatalf("history cannot be read:\n%s", view)
	}
	rejectDeliveryCommand(t, "archived", "review", "--change", s.Change)
	rejectDeliveryCommand(t, "archived", "amend", "specify", "--reason", "historic change", "--dry-run", "--change", s.Change)
	if trackerRead(t, path) != before {
		t.Fatal("migration rewrote a historical archive")
	}
}

func TestAmendmentReturnsToSpecify(t *testing.T) {
	root := chdirTemp(t)
	initMulixRoot(t, root)
	s := setupQualityCLI(t, root, "quality")
	s.Phase = flow.PhaseTasks
	saveStateForTest(t, root, s)
	confirmAmendment(t, "specify", "--reason", "same delivery goal, revise its approved inputs")
	loaded, err := state.Load(root, s.Change)
	if err != nil || loaded.Change != s.Change || loaded.Phase != flow.PhaseSpecify || loaded.Approval != nil || loaded.SpecPath != s.SpecPath {
		t.Fatalf("wrong amendment rollback: %v %+v", err, loaded)
	}
	rejectDeliveryCommand(t, "earlier", "amend", "tasks", "--reason", "cannot go forward", "--dry-run")
	for _, retired := range []string{"design", "clarify"} {
		rejectDeliveryCommand(t, "amend to specify or tasks", "amend", retired, "--reason", "no such phase", "--dry-run")
	}
}
