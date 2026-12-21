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
	Change    string   `json:"change"`
	NextTask  int      `json:"next_task"`
	LocalOnly bool     `json:"local_only"`
	Light     bool     `json:"light"`
	Plan      string   `json:"plan"`
	Next      string   `json:"next"`
	Blockers  []string `json:"blockers"`
	Tasks     []struct {
		ID      int    `json:"id"`
		Path    string `json:"path"`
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
	qualityCLIFile(t, root, s.TasksDir+"/02-existing.md", issueTaskText(2, "Check Existing", "verification", "TestExisting", "Implement Value"))
	issueTaskEvidence(t, root)
	id := mustTaskReceipt(t, 1)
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
	qualityCLIFile(t, root, s.TasksDir+"/02-existing.md", issueTaskText(2, "Check Existing", "verification", "TestExisting", "Implement Value"))
	qualityCLIFile(t, root, s.TasksDir+"/01-value.md", issueTaskText(1, "Implement Value", "code", "TestValue"))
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
	// The blockers come from the local titles; no executor is recorded yet.
	if len(view.Tasks) != 2 || view.Tasks[0].Status != "ready" || view.Tasks[1].Status != "ready" || view.NextTask != 0 {
		t.Fatalf("published tasks nothing blocks are not ready: %+v", view)
	}
	if f.calls("calls") != calls {
		t.Fatal("local projection contacted the provider")
	}
}

func TestHandoffDoesNotRecommendRecordingAgainstAnUnusableLedger(t *testing.T) {
	root := chdirTemp(t)
	s := setupSingleIssueCheck(t, root)
	qualityCLIFile(t, root, s.TasksDir+"/01-value.md", issueTaskText(1, "Check Value", "verification", "TestValue"))
	qualityCommand(t, issueRunArgs(1, "check", "TestValue")...)
	for _, scenario := range []string{"missing", "wrong owner"} {
		t.Run(scenario, func(t *testing.T) {
			ledger := ".mulix/.runtime/issue/sdd/issues/progress.md"
			if scenario == "wrong owner" {
				qualityCLIFile(t, root, ledger, "# SDD progress — plan: other/plan\n")
			} else if err := os.Remove(filepath.Join(root, filepath.FromSlash(ledger))); err != nil {
				t.Fatal(err) // the first task run wrote it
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
	qualityCLIFile(t, root, s.TasksDir+"/01-value.md", issueTaskText(1, "Check Value", "verification", "TestValue"))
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
	qualityCLIFile(t, root, s.TasksDir+"/01-value.md", issueTaskText(1, "Check Value", "verification", "TestValue"))
	qualityCommand(t, issueRunArgs(1, "check", "TestValue")...)
	id := mustTaskReceipt(t, 1)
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
	qualityCLIFile(t, root, s.TasksDir+"/01-value.md", issueTaskText(1, "Implement Value", "code", "TestValue"))
	for _, tc := range []struct {
		blockers []string
		line     string
		ready    []int
	}{
		{nil, "ready: Task 1, Task 2\n", []int{1, 2}},
		{[]string{"Implement Value"}, "ready: Task 1\n", []int{1}},
	} {
		qualityCLIFile(t, root, s.TasksDir+"/02-existing.md", issueTaskText(2, "Check Existing", "verification", "TestExisting", tc.blockers...))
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

// ADR 0010: handoff's next action names the transition, which runs the guard
// itself, so an agent resuming work does not call `mulix guard` first.
func TestHandoffNextActionNamesTheTransitionNotGuard(t *testing.T) {
	t.Run("build with every task closed", func(t *testing.T) {
		root := chdirTemp(t)
		initMulixRoot(t, root)
		setupQualityCLI(t, root, "quality")
		realTaskEvidence(t, root)
		closeFixtureTask(t, root)
		next := readHandoffBlocked(t).Next
		if !strings.Contains(next, "mulix state transition build-complete") || strings.Contains(next, "normal build-complete guard") {
			t.Fatalf("build handoff does not name the build-complete transition: %s", next)
		}
	})
	t.Run("phase without task rows", func(t *testing.T) {
		root := chdirTemp(t)
		initMulixRoot(t, root)
		setupIssueQualityCLI(t, root, "issue", flow.PhaseTasks)
		next := readHandoffBlocked(t).Next
		if !strings.Contains(next, "mulix state transition") || strings.Contains(next, "normal guard") {
			t.Fatalf("tasks handoff does not name the transition: %s", next)
		}
	})
}
