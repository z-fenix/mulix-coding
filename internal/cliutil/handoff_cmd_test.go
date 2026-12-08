package cliutil

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/state"
)

type handoffFixtureView struct {
	Change    string `json:"change"`
	NextTask  int    `json:"next_task"`
	LocalOnly bool   `json:"local_only"`
	Tasks     []struct {
		ID      int    `json:"id"`
		Status  string `json:"status"`
		Receipt string `json:"receipt"`
	} `json:"tasks"`
}

func readHandoffFixture(t *testing.T, args ...string) handoffFixtureView {
	t.Helper()
	out := qualityCommand(t, append([]string{"handoff", "--json"}, args...)...)
	var v handoffFixtureView
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		t.Fatalf("handoff JSON: %v\n%s", err, out)
	}
	if !v.LocalOnly {
		t.Fatal("handoff claimed acceptance beyond local inputs")
	}
	return v
}

func TestHandoffSkipsClosedHistoricalTaskAndIsReadOnly(t *testing.T) {
	root := chdirTemp(t)
	initMulixRoot(t, root)
	s := setupIssueQualityCLI(t, root, "issue", flow.PhaseBuild)
	qualityCLIFile(t, root, s.TasksDir+"/02-existing.md", issueTaskText(2, "Check Existing", "verification", "TestExisting")+"\n**Blocked by:** Task 1\n")
	issueTaskEvidence(t, root)
	id := strings.TrimSpace(qualityCommand(t, "test", "receipt", "--task", "1", "--id-only"))
	ledger := ".mulix/.runtime/issue/sdd/issues/progress.md"
	body := fmt.Sprintf("# SDD progress — plan: %s\n- Task 1: complete (receipt %s)\n- Task 2: complete (receipt %s)\n", s.TasksDir, id, strings.Repeat("a", 32))
	qualityCLIFile(t, root, ledger, body)
	qualityCLIFile(t, root, "value.go", "package fixture\nfunc Value() int {return 2}\n// subsequent working-tree change\n")
	before := trackerRead(t, state.PathFor(root, s.Change))
	v := readHandoffFixture(t)
	if v.NextTask != 2 || len(v.Tasks) != 2 || v.Tasks[0].Status != "complete" || v.Tasks[0].Receipt != id || v.Tasks[1].Status != "ready" {
		t.Fatalf("handoff did not preserve verified work or rejected no forged closure: %+v", v)
	}
	if trackerRead(t, state.PathFor(root, s.Change)) != before || trackerRead(t, filepath.Join(root, ledger)) != body {
		t.Fatal("handoff wrote state or progress")
	}
	if active, err := state.Active(root); err != nil || active != s.Change {
		t.Fatal("handoff changed selection")
	}
}

func TestHandoffReportsBlockedPredecessorInApprovedOrder(t *testing.T) {
	root := chdirTemp(t)
	initMulixRoot(t, root)
	s := setupIssueQualityCLI(t, root, "issue", flow.PhaseTasks)
	qualityCommand(t, "state", "transition", "tasks-complete")
	confirmAmendment(t, "tasks", "--task-order", "2,1", "--reason", "reorder the existing checks")
	qualityCLIFile(t, root, s.TasksDir+"/02-existing.md", issueTaskText(2, "Check Existing", "verification", "TestExisting")+"\n**Blocked by:** Task 1\n")
	qualityCLIFile(t, root, s.TasksDir+"/01-value.md", issueTaskText(1, "Implement Value", "code", "TestValue")+"\n**Blocked by:** none\n")
	qualityCommand(t, "state", "transition", "tasks-complete")
	v := readHandoffFixture(t)
	if v.NextTask != 0 || len(v.Tasks) != 2 || v.Tasks[0].ID != 2 || v.Tasks[0].Status != "blocked" {
		t.Fatalf("handoff bypassed the first blocked task: %+v", v)
	}
}

func TestHandoffCanInspectAnotherChangeWithoutSelectingIt(t *testing.T) {
	_, store := sessionProject(t)
	selectForSession(t, store, "reader", "X")
	v := readHandoffFixture(t, "--change", "Y", "--session-id", "reader")
	if v.Change != "Y" {
		t.Fatalf("explicit handoff did not read Y: %+v", v)
	}
	v = readHandoffFixture(t, "--session-id", "reader")
	if v.Change != "X" {
		t.Fatalf("explicit handoff changed the session binding: %+v", v)
	}
}

func TestHandoffDoesNotReadRemoteTracker(t *testing.T) {
	f := newTrackerFixture(t)
	f.publishSpec()
	f.writeTwoTasks()
	s := f.load()
	s.Phase = flow.PhaseTasks
	saveStateForTest(t, f.root, s)
	f.publishTasks()
	qualityCommand(t, "state", "transition", "tasks-complete")
	calls := f.calls("calls")
	t.Setenv("MULIX_TRACKER_WORKFLOW_OFFLINE", "1")
	view := readHandoffFixture(t)
	if len(view.Tasks) != 2 || view.Tasks[0].Status != "inspect" || view.NextTask != 0 {
		t.Fatalf("old plans without explicit prerequisites claim readiness: %+v", view)
	}
	if f.calls("calls") != calls {
		t.Fatal("local projection contacted the provider")
	}
}

func TestHandoffDoesNotRecommendRecordingAgainstAnUnusableLedger(t *testing.T) {
	root := chdirTemp(t)
	s := setupSingleIssueCheck(t, root)
	qualityCLIFile(t, root, s.TasksDir+"/01-value.md", issueTaskText(1, "Check Value", "verification", "TestValue")+"\n**Blocked by:** none\n")
	qualityCommand(t, issueRunArgs(1, "check", "TestValue")...)
	for _, scenario := range []string{"missing", "wrong owner"} {
		t.Run(scenario, func(t *testing.T) {
			if scenario == "wrong owner" {
				qualityCLIFile(t, root, ".mulix/.runtime/issue/sdd/issues/progress.md", "# SDD progress — plan: other/plan\n")
			}
			v := readHandoffFixture(t)
			if v.NextTask != 0 || len(v.Tasks) != 1 || v.Tasks[0].Status == "record" || v.Tasks[0].Receipt == "" {
				t.Fatalf("unusable ledger was treated as recordable or evidence was hidden: %+v", v)
			}
		})
	}
}

func TestHandoffDoesNotTreatMissingRegisteredInputsAsReady(t *testing.T) {
	root := chdirTemp(t)
	s := setupSingleIssueCheck(t, root)
	qualityCLIFile(t, root, s.TasksDir+"/01-value.md", issueTaskText(1, "Check Value", "verification", "TestValue")+"\n**Blocked by:** none\n")
	qualityCommand(t, issueRunArgs(1, "check", "TestValue")...)
	qualityCLIFile(t, root, ".mulix/.runtime/issue/sdd/issues/progress.md", "# SDD progress — plan: "+s.TasksDir+"\n")
	// The receipt registered value_test.go; without it the task cannot be
	// judged, whatever its receipt says.
	if err := os.Remove(filepath.Join(root, "value_test.go")); err != nil {
		t.Fatal(err)
	}
	v := readHandoffFixture(t)
	if v.NextTask != 0 || len(v.Tasks) != 1 || v.Tasks[0].Status != "inspect" {
		t.Fatalf("unusable registered inputs were labelled ready: %+v", v)
	}
}

func TestHandoffUsesCurrentReceiptWithoutRecordingOrRerunning(t *testing.T) {
	root := chdirTemp(t)
	s := setupSingleIssueCheck(t, root)
	qualityCLIFile(t, root, s.TasksDir+"/01-value.md", issueTaskText(1, "Check Value", "verification", "TestValue")+"\n**Blocked by:** none\n")
	qualityCommand(t, issueRunArgs(1, "check", "TestValue")...)
	id := strings.TrimSpace(qualityCommand(t, "test", "receipt", "--task", "1", "--id-only"))
	qualityCLIFile(t, root, ".mulix/.runtime/issue/sdd/issues/progress.md", "# SDD progress — plan: "+s.TasksDir+"\n")
	before := trackerRead(t, state.PathFor(root, s.Change))
	v := readHandoffFixture(t)
	if v.NextTask != 1 || len(v.Tasks) != 1 || v.Tasks[0].Status != "record" || v.Tasks[0].Receipt != id {
		t.Fatalf("current unclosed receipt was not reusable: %+v", v)
	}
	if trackerRead(t, state.PathFor(root, s.Change)) != before {
		t.Fatal("handoff started or recorded work")
	}
}

// The ready line is the frontier parallel execution dispatches from: every
// task whose blockers have verified completion, and no other.
func TestHandoffListsTheReadyFrontier(t *testing.T) {
	root := chdirTemp(t)
	initMulixRoot(t, root)
	s := setupIssueQualityCLI(t, root, "issue", flow.PhaseBuild)
	qualityCLIFile(t, root, s.TasksDir+"/01-value.md", issueTaskText(1, "Implement Value", "code", "TestValue")+"\n**Blocked by:** none\n")
	for _, tc := range []struct {
		blockers, line string
		ready          []int
	}{
		{"none", "ready: Task 1, Task 2\n", []int{1, 2}},
		{"Task 1", "ready: Task 1\n", []int{1}},
	} {
		qualityCLIFile(t, root, s.TasksDir+"/02-existing.md", issueTaskText(2, "Check Existing", "verification", "TestExisting")+"\n**Blocked by:** "+tc.blockers+"\n")
		var v struct {
			Ready []int `json:"ready"`
		}
		if err := json.Unmarshal([]byte(qualityCommand(t, "handoff", "--json")), &v); err != nil {
			t.Fatal(err)
		}
		if fmt.Sprint(v.Ready) != fmt.Sprint(tc.ready) {
			t.Fatalf("blocked by %s: ready %v, want %v", tc.blockers, v.Ready, tc.ready)
		}
		if out := qualityCommand(t, "handoff"); !strings.Contains(out, tc.line) {
			t.Fatalf("blocked by %s: text handoff lacks %q:\n%s", tc.blockers, tc.line, out)
		}
	}
}
