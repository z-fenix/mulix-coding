package cliutil

import (
	"fmt"
	"maps"
	"path/filepath"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/state"
)

func TestTaskSetAmendmentKeepsIDsAndReopensReplacedTasks(t *testing.T) {
	root := chdirTemp(t)
	initMulixRoot(t, root)
	s := setupIssueQualityCLI(t, root, "issue", flow.PhaseTasks)
	qualityCommand(t, "state", "transition", "tasks-complete")
	one := buildValue(t, root)
	finishTask(t, root, 2)
	oldDoc := filepath.Join(root, filepath.FromSlash(s.TasksDir+"/02-existing.md"))
	oldBody := trackerRead(t, oldDoc)
	args := []string{"tasks", "--task-order", "1,new,new", "--reason", "split the old check into two checks of the same behavior"}
	before := trackerRead(t, state.PathFor(root, s.Change))
	token := amendmentToken(t, args...)
	if trackerRead(t, state.PathFor(root, s.Change)) != before {
		t.Fatal("preview changed state")
	}
	qualityCommand(t, append(append([]string{"amend"}, args...), "--expect", token)...)
	payload := fmt.Appendf(nil, `{"tool_name":"Edit","tool_input":{"file_path":%q}}`, s.TasksDir+"/02-existing.md")
	if got := evaluatePreToolUse(t.Context(), root, payload).Decision; got.Allow {
		t.Fatal("retired local history remained editable through the host hook")
	}
	rejectDeliveryCommand(t, "task", "guard", "tasks-complete")
	qualityCLIFile(t, root, s.TasksDir+"/03-new.md", issueTaskText(3, "Check client", "verification", "TestExisting"))
	qualityCLIFile(t, root, s.TasksDir+"/04-new.md", issueTaskText(4, "Check composed behavior", "verification", "TestFinal"))
	qualityCommand(t, "state", "transition", "tasks-complete")
	finished := func(want map[int]string) {
		t.Helper()
		if got := taskCommits(t, root, s.Change); !maps.Equal(got, want) {
			t.Fatalf("finished tasks = %v, want %v", got, want)
		}
	}
	finished(map[int]string{1: one})
	rejectDeliveryCommand(t, "Task 2 is not an active task", "task", "done", "2")
	if trackerRead(t, oldDoc) != oldBody {
		t.Fatal("old task document was overwritten")
	}
	finishTask(t, root, 3)
	finishTask(t, root, 4)
	qualityCommand(t, "state", "transition", "build-complete")
	qualityCLIFile(t, root, s.ReportPath, issueAcceptanceMap+"```mulix-review\nreviewer: new scope fixture\nresult: approved\naxes:\n  standards: approved\n  spec: approved\nblocking: []\n```\n")
	recordFixtureReview(t)
	qualityCommand(t, "verify")
	qualityCommand(t, "state", "transition", "verify-pass")
	rejectDeliveryCommand(t, "retired", "amend", "tasks", "--task-order", "1,2,4", "--reason", "old identity cannot return", "--dry-run")

	confirmAmendment(t, "tasks", "--task-order", "4,1,3", "--reason", "check the composed behavior first")
	qualityCommand(t, "state", "transition", "tasks-complete")
	if view := qualityCommand(t, "state", "show"); !strings.Contains(view, "task_order:    4,1,3") {
		t.Fatalf("execution order was sorted by ID:\n%s", view)
	}
	finished(nil)
	prefix := finishTask(t, root, 4)
	confirmAmendment(t, "tasks", "--from-task", "1", "--reason", "revise the second task without touching its predecessor")
	first := s.TasksDir + "/01-value.md"
	qualityCLIFile(t, root, first, issueTaskText(1, "Revised implementation notes", "code", "TestValue"))
	qualityCommand(t, "state", "transition", "tasks-complete")
	finished(map[int]string{4: prefix}) // kept by position, not by number
}

func TestTaskSetCanChangeInTasksAfterAnEarlierAmendment(t *testing.T) {
	root := chdirTemp(t)
	initMulixRoot(t, root)
	s := setupIssueQualityCLI(t, root, "issue", flow.PhaseTasks)
	qualityCommand(t, "state", "transition", "tasks-complete")
	confirmAmendment(t, "specify", "--reason", "clarify the same requirement and then replace its task")
	spec := trackerRead(t, filepath.Join(root, filepath.FromSlash(s.SpecPath)))
	qualityCLIFile(t, root, s.SpecPath, spec+"\nPreserve this behavior for every caller.\n")
	qualityCommand(t, "state", "set", "spec_approved", "true")
	qualityCommand(t, "state", "set", "design_track", "architectural")
	qualityCommand(t, "state", "transition", "spec-complete")
	design := ".mulix/.runtime/issue/specs/revised.md"
	qualityCLIFile(t, root, design, "# Revised design\nKeep the public interface.\n")
	qualityCommand(t, "state", "set", "design_path", design)
	qualityCommand(t, "state", "set", "design_approved", "true")
	qualityCommand(t, "state", "transition", "design-approved")
	confirmAmendment(t, "tasks", "--task-order", "2,new", "--reason", "replace Task 1 under the approved design")
	qualityCLIFile(t, root, s.TasksDir+"/03-replacement.md", issueTaskText(3, "Replacement", "code", "TestValue"))
	qualityCommand(t, "state", "transition", "tasks-complete")
	if view := qualityCommand(t, "state", "show"); !strings.Contains(view, "task_order:    2,3") || !strings.Contains(view, "approved=true path="+design) {
		t.Fatalf("structural follow-up lost the accepted inputs:\n%s", view)
	}
}
