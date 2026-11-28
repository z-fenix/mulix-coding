package cliutil

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/state"
)

func TestOlderChangeNeedsProofOfItsExistingTaskSet(t *testing.T) {
	root := chdirTemp(t)
	s := setupSingleIssueCheck(t, root)
	args := []string{"amend", "tasks", "--reason", "update the existing check", "--dry-run"}
	rejectDeliveryCommand(t, "original task set", args...)
	qualityCommand(t, "test", "run", "--task", "1", "--stage", "check")
	rejectDeliveryCommand(t, "original task set", args...) // a new run is not a historical approval
	before, err := state.Load(root, s.Change)
	if err != nil {
		t.Fatal(err)
	}
	before.QualityRuns[0].Schema = "" // simulate the persisted encoding of the actual pre-2A run
	saveStateForTest(t, root, before)
	confirmAmendment(t, "tasks", "--reason", "update the existing check")
	loaded, err := state.Load(root, s.Change)
	if err != nil || loaded.Phase != flow.PhaseTasks {
		t.Fatalf("proven older task set could not be amended: %v", err)
	}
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
	rejectDeliveryCommand(t, "archived", "review", "--dry-run", "--change", s.Change)
	rejectDeliveryCommand(t, "archived", "amend", "specify", "--reason", "historic change", "--dry-run", "--change", s.Change)
	if trackerRead(t, path) != before {
		t.Fatal("migration rewrote a historical archive")
	}
}

func TestAmendmentReturnsToApprovedBoundary(t *testing.T) {
	for _, phase := range []flow.Phase{flow.PhaseSpecify, flow.PhaseDesign} {
		t.Run(string(phase), func(t *testing.T) {
			root := chdirTemp(t)
			initMulixRoot(t, root)
			s := setupQualityCLI(t, root, "quality")
			s.Phase = flow.PhaseTasks
			s.DesignTrack, s.DesignApproved, s.ClarifySkipped = flow.TrackBounded, true, true
			s.DesignPath = ".mulix/.runtime/quality/specs/approved.md"
			const design = "# Existing design approval\nKeep this file as history.\n"
			qualityCLIFile(t, root, s.DesignPath, design)
			saveStateForTest(t, root, s)
			confirmAmendment(t, string(phase), "--reason", "same delivery goal, revise its approved inputs")
			loaded, err := state.Load(root, s.Change)
			if err != nil || loaded.Change != s.Change || loaded.Phase != phase || loaded.DesignApproved || loaded.DesignPath != "" || loaded.SpecPath != s.SpecPath || loaded.ClarifySkipped != (phase == flow.PhaseDesign) {
				t.Fatalf("wrong amendment rollback: %v %+v", err, loaded)
			}
			if trackerRead(t, filepath.Join(root, filepath.FromSlash(s.DesignPath))) != design {
				t.Fatal("revision erased an earlier design artifact")
			}
			rejectDeliveryCommand(t, "earlier", "amend", "tasks", "--reason", "cannot go forward", "--dry-run")
		})
	}
}
