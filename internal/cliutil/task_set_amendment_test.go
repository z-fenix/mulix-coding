package cliutil

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/state"
)

func TestTaskSetAmendmentKeepsIDsAndRetiresReplacedReceipts(t *testing.T) {
	root := chdirTemp(t)
	initMulixRoot(t, root)
	s := setupIssueQualityCLI(t, root, "issue", flow.PhaseTasks)
	qualityCommand(t, "state", "transition", "tasks-complete")
	issueTaskEvidence(t, root)
	qualityCommand(t, issueRunArgs(2, "check", "TestExisting")...)
	one := strings.TrimSpace(qualityCommand(t, "test", "receipt", "--task", "1", "--id-only"))
	retired := strings.TrimSpace(qualityCommand(t, "test", "receipt", "--task", "2", "--id-only"))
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
	if id := strings.TrimSpace(qualityCommand(t, "test", "receipt", "--task", "1", "--id-only")); id != one {
		t.Fatalf("unchanged Task 1 lost its actual receipt: %q", id)
	}
	rejectDeliveryCommand(t, "task 2", "test", "receipt", "--task", "2")
	rejectDeliveryCommand(t, "evidence", "test", "receipt", "--task", "3")
	if trackerRead(t, oldDoc) != oldBody {
		t.Fatal("old task document was overwritten")
	}
	data := trackerRead(t, state.PathFor(root, s.Change))
	if !strings.Contains(data, retired) {
		t.Fatal("retired receipt was lost")
	}
	qualityCommand(t, issueRunArgs(3, "check", "TestExisting")...)
	qualityCommand(t, issueRunArgs(4, "check", "TestFinal")...)
	three := strings.TrimSpace(qualityCommand(t, "test", "receipt", "--task", "3", "--id-only"))
	four := strings.TrimSpace(qualityCommand(t, "test", "receipt", "--task", "4", "--id-only"))
	if three == retired || four == retired {
		t.Fatal("new task adopted the retired receipt")
	}
	ledger := fmt.Sprintf("# SDD progress — plan: %s\n- Task 1: complete (receipt %s)\n- Task 2: complete (receipt %s)\n- Task 3: complete (receipt %s)\n- Task 4: complete (receipt %s)\n", s.TasksDir, one, retired, three, four)
	qualityCLIFile(t, root, ".mulix/.runtime/issue/sdd/issues/progress.md", ledger)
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
	rejectDeliveryCommand(t, "evidence", "test", "receipt", "--task", "4")
	qualityCommand(t, issueRunArgs(4, "check", "TestFinal")...)
	prefixReceipt := strings.TrimSpace(qualityCommand(t, "test", "receipt", "--task", "4", "--id-only"))
	confirmAmendment(t, "tasks", "--from-task", "1", "--reason", "revise the second task without touching its predecessor")
	first := s.TasksDir + "/01-value.md"
	qualityCLIFile(t, root, first, issueTaskText(1, "Revised implementation notes", "code", "TestValue"))
	qualityCommand(t, "state", "transition", "tasks-complete")
	if id := strings.TrimSpace(qualityCommand(t, "test", "receipt", "--task", "4", "--id-only")); id != prefixReceipt {
		t.Fatal("a subsequent 2A amendment retained by numeric comparison instead of by position")
	}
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

func TestLegacyTaskSetUsesApprovedOrderAndDoesNotReuseRemovedIDs(t *testing.T) {
	root := chdirTemp(t)
	initMulixRoot(t, root)
	s := setupQualityCLI(t, root, "legacy")
	s.Phase = flow.PhaseTasks
	saveStateForTest(t, root, s)
	qualityCommand(t, "state", "transition", "tasks-complete")
	oldPlan := trackerRead(t, filepath.Join(root, filepath.FromSlash(s.TasksPath)))
	confirmAmendment(t, "tasks", "--task-order", "new,1", "--reason", "add a prerequisite CHECK before the existing task")
	rejectDeliveryCommand(t, "task", "guard", "tasks-complete")
	view := qualityCommand(t, "state", "show")
	if !strings.Contains(view, "task_order:    2,1") {
		t.Fatalf("position is not separate from identity:\n%s", view)
	}
	if trackerRead(t, filepath.Join(root, filepath.FromSlash(s.TasksPath))) != oldPlan {
		t.Fatal("structural approval rewrote task files")
	}
	plan := strings.Replace(oldPlan, "tasks:\n", "tasks:\n  - number: 2\n    kind: verification\n    reason: check the existing baseline\n", 1)
	plan = strings.Replace(plan, "cases:\n", "cases:\n  - id: TC-002\n    criterion: AC-001\n    task: 2\n    point: baseline availability\n    given: a configured fixture\n    when: checking its initial state\n    then: it returns the initial value\n    suite: unit\n    test: fixture#TestBaseline\n    file: value_test.go\n", 1)
	plan = strings.Replace(plan, "## Task 1:", "## Task 2: Check baseline\n\n## Task 1:", 1)
	qualityCLIFile(t, root, s.TasksPath, plan)
	qualityCommand(t, "state", "transition", "tasks-complete")
}
