package cliutil

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/state"
)

func amendmentToken(t *testing.T, args ...string) string {
	t.Helper()
	out := qualityCommand(t, append(append([]string{"amend"}, args...), "--dry-run")...)
	for line := range strings.SplitSeq(out, "\n") {
		if token, ok := strings.CutPrefix(line, "token: "); ok && token != "" {
			return token
		}
	}
	t.Fatalf("amendment did not show a token: %s", out)
	return ""
}

func confirmAmendment(t *testing.T, args ...string) {
	t.Helper()
	token := amendmentToken(t, args...)
	qualityCommand(t, append(append([]string{"amend"}, args...), "--expect", token)...)
}

func TestTaskAmendmentKeepsUnaffectedCommitAndRejectsTaskSetEdits(t *testing.T) {
	root := chdirTemp(t)
	initMulixRoot(t, root)
	s := setupIssueQualityCLI(t, root, "issue", flow.PhaseTasks)
	s.DesignTrack, s.DesignApproved = flow.TrackBounded, true
	s.DesignPath = ".mulix/.runtime/issue/specs/design.md"
	qualityCLIFile(t, root, s.DesignPath, "# Approved design\nKeep the interface unchanged.\n")
	saveStateForTest(t, root, s)
	qualityCommand(t, "state", "transition", "tasks-complete")
	first := buildValue(t, root)
	finishTask(t, root, 2)
	qualityCommand(t, "state", "transition", "build-complete")
	qualityCLIFile(t, root, s.ReportPath, approvedReport)
	recordFixtureReview(t)
	qualityCommand(t, "verify")
	qualityCommand(t, "state", "transition", "verify-pass")
	recordDeliveryTarget(t, "local", "main")
	path := state.PathFor(root, s.Change)
	verified, err := state.Load(root, s.Change)
	if err != nil {
		t.Fatal(err)
	}
	oldState := trackerRead(t, path)
	args := []string{"tasks", "--from-task", "2", "--reason", "task 2 dependency moved; the earlier task is unaffected"}
	token := amendmentToken(t, args...)
	if trackerRead(t, path) != oldState {
		t.Fatal("amendment preview wrote state")
	}
	second := s.TasksDir + "/02-existing.md"
	body := trackerRead(t, filepath.Join(root, filepath.FromSlash(second)))
	qualityCLIFile(t, root, second, addTaskNote(body, "Edit before approval."))
	rejectDeliveryCommand(t, "token", append(append([]string{"amend"}, args...), "--expect", token)...)
	qualityCLIFile(t, root, second, body)
	qualityCommand(t, append(append([]string{"amend"}, args...), "--expect", token)...)
	changed, err := state.Load(root, s.Change)
	if err != nil || changed.Change != s.Change || changed.Phase != flow.PhaseTasks || changed.DesignPath != s.DesignPath || !changed.DesignApproved || changed.VerifyFailures != s.VerifyFailures || changed.ReviewApproval != nil || changed.Integration == nil || changed.Integration.Target.BaseRef != "refs/heads/main" {
		t.Fatalf("amended state did not preserve identity, target and unaffected design: %v %+v", err, changed)
	}
	third := s.TasksDir + "/03-extra.md"
	qualityCLIFile(t, root, third, issueTaskText(3, "Extra task", "verification", "TestFinal"))
	rejectDeliveryCommand(t, "task set", "state", "transition", "tasks-complete", "--force", "--reason", "recovery cannot add tasks")
	if err := os.Remove(filepath.Join(root, filepath.FromSlash(third))); err != nil {
		t.Fatal(err)
	}
	qualityCLIFile(t, root, second, addTaskNote(body, "Check after the approved Task 1 result."))
	qualityCommand(t, "state", "transition", "tasks-complete")
	if got := taskCommits(t, root, s.Change); len(got) != 1 || got[1] != first {
		t.Fatalf("after the amendment the finished tasks are %v, want only Task 1 by %s", got, first)
	}
	rejectDeliveryCommand(t, "Task 2 has no recorded commit", "guard", "build-complete")
	finishTask(t, root, 2)
	qualityCommand(t, "state", "transition", "build-complete")
	qualityCommand(t, "verify")
	rejectDeliveryCommand(t, "review-approval-current", "guard", "verify-pass")
	recordFixtureReview(t)
	qualityCommand(t, "state", "transition", "verify-pass")
	if got := trackerRead(t, path); !strings.Contains(got, verified.FinalRun.ID) || !strings.Contains(got, args[4]) {
		t.Fatal("state lost the retired final run or the recorded reason")
	}
}
