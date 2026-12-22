package cliutil

import (
	"encoding/json"
	"fmt"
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
		ID     int    `json:"id"`
		Path   string `json:"path"`
		Status string `json:"status"`
		Commit string `json:"commit"`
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

// AC-011: with a cleared context, handoff alone tells which commit finished
// each task and which task can start now.
func TestHandoffListsFinishedTasksAndIsReadOnly(t *testing.T) {
	root := chdirTemp(t)
	initMulixRoot(t, root)
	s := setupIssueQualityCLI(t, root, "issue", flow.PhaseBuild)
	qualityCLIFile(t, root, s.TasksDir+"/02-existing.md", issueTaskText(2, "Check Existing", "verification", "TestExisting", "Implement Value"))
	if v := readHandoffFixture(t); v.NextTask != 1 || v.Tasks[0].Status != "ready" || v.Tasks[1].Status != "blocked" {
		t.Fatalf("a fresh build should start with Task 1: %+v", v)
	}
	commit := buildValue(t, root)
	qualityCLIFile(t, root, "value.go", "package fixture\nfunc Value() int {return 2}\n// subsequent working-tree change\n")
	before := trackerRead(t, state.PathFor(root, s.Change))
	v := readHandoffFixture(t)
	if v.NextTask != 2 || len(v.Tasks) != 2 || v.Tasks[0].Status != "complete" || v.Tasks[0].Commit != commit || v.Tasks[1].Status != "ready" || !strings.Contains(v.Next, "mulix task done 2") {
		t.Fatalf("handoff did not keep the finished task: %+v", v)
	}
	if trackerRead(t, state.PathFor(root, s.Change)) != before {
		t.Fatal("handoff wrote state")
	}
	if active, err := state.Active(root); err != nil || active != s.Change {
		t.Fatal("handoff changed selection")
	}

	// A commit that left the branch's history finished nothing here.
	deliveryGit(t, root, "checkout", "-q", "--orphan", "elsewhere")
	deliveryGit(t, root, "commit", "-q", "--allow-empty", "-m", "another history")
	if v = readHandoffFixture(t); v.NextTask != 0 || v.Tasks[0].Status != "inspect" || !strings.Contains(v.Next, "Find where the work of Task 1 went") {
		t.Fatalf("handoff trusted a commit outside the branch: %+v", v)
	}
}

// The approved order lists the tasks; what can start follows their blockers.
func TestHandoffKeepsTheApprovedOrder(t *testing.T) {
	root := chdirTemp(t)
	initMulixRoot(t, root)
	s := setupIssueQualityCLI(t, root, "issue", flow.PhaseTasks)
	qualityCommand(t, "state", "transition", "tasks-complete")
	confirmAmendment(t, "tasks", "--task-order", "2,1", "--reason", "reorder the existing checks")
	qualityCLIFile(t, root, s.TasksDir+"/02-existing.md", issueTaskText(2, "Check Existing", "verification", "TestExisting", "Implement Value"))
	qualityCLIFile(t, root, s.TasksDir+"/01-value.md", issueTaskText(1, "Implement Value", "code", "TestValue"))
	qualityCommand(t, "state", "transition", "tasks-complete")
	v := readHandoffFixture(t)
	if v.NextTask != 1 || len(v.Tasks) != 2 || v.Tasks[0].ID != 2 || v.Tasks[0].Status != "blocked" {
		t.Fatalf("handoff lost the approved order or the blocker: %+v", v)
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

// The ready line is the frontier parallel execution dispatches from: every
// unfinished task whose blockers are all finished, and no other.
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
	t.Run("build with every task finished", func(t *testing.T) {
		root := chdirTemp(t)
		initMulixRoot(t, root)
		setupQualityCLI(t, root, "quality")
		buildValue(t, root)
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
