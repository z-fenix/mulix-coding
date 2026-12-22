package guard

import (
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/quality"
)

func gitIn(t *testing.T, root string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", root, "-c", "user.name=Mulix Fixture", "-c", "user.email=fixture@example.invalid", "-c", "maintenance.auto=false", "-c", "core.hooksPath=" + os.DevNull}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func commitAll(t *testing.T, root, message string) string {
	t.Helper()
	gitIn(t, root, "add", "-A")
	gitIn(t, root, "commit", "-q", "--allow-empty", "-m", message)
	return gitIn(t, root, "rev-parse", "HEAD")
}

func TestBuildCompleteNeedsACommitForEveryTask(t *testing.T) {
	root, s := buildFixture(t, "none", "Task 1")
	s.TaskCommits = map[int]string{1: strings.Repeat("a", 40)}
	failure := func() string {
		t.Helper()
		if f := failureNamed(Run(root, s, flow.EventBuildComplete), "tasks-committed"); f != nil {
			return f.Next
		}
		return ""
	}
	if next := failure(); !strings.Contains(next, "Task 1's commit needs a Git branch") {
		t.Fatalf("a commit outside Git passed: %q", next)
	}
	gitIn(t, root, "init", "-q", "-b", "main")
	first := commitAll(t, root, "task 1")
	if next := failure(); !strings.Contains(next, "cannot be found") || !strings.Contains(next, "Task 2 has no recorded commit") || !strings.Contains(next, "mulix task done 2") {
		t.Fatalf("an unknown and a missing commit gave %q", next)
	}

	// Task 2's commit is on another branch until it is merged.
	gitIn(t, root, "switch", "-q", "-c", "side")
	second := commitAll(t, root, "task 2")
	gitIn(t, root, "switch", "-q", "main")
	s.TaskCommits = map[int]string{1: first, 2: second}
	if next := failure(); strings.Contains(next, "Task 1") || !strings.Contains(next, "Task 2's commit "+second+" is not in this branch's history") || !strings.Contains(next, "--commit REV") {
		t.Fatalf("a commit of another branch gave %q", next)
	}
	gitIn(t, root, "merge", "-q", "--ff-only", "side")
	if report := Run(root, s, flow.EventBuildComplete); !report.Passed() {
		t.Fatalf("a finished plan could not leave build: %+v", report.Failures())
	}

	// The plan says which tasks count: an added one is open.
	writeFile(t, root, taskPath(s, 3), taskCard(3, "none"))
	if next := failure(); !strings.Contains(next, "Task 3") {
		t.Fatalf("an added task without a commit gave %q", next)
	}
	writeFile(t, root, taskPath(s, 3), "# broken\n")
	if failure() == "" {
		t.Fatal("an unreadable plan has no task to miss")
	}
}

// A light change has no task to record, but its spec keeps the light shape:
// a sixth criterion makes it bounded or architectural (ADR 0016).
func TestALightChangeLeavesBuildWithoutTaskCommits(t *testing.T) {
	root, s := buildFixture(t)
	s = s.AsLight()
	spec := func(criteria int) string {
		var out strings.Builder
		out.WriteString("# Spec: words\n\n## Problem Statement\n\nWords are wrong.\n\n## Acceptance criteria\n\n")
		for i := range criteria {
			fmt.Fprintf(&out, "- **AC-%03d** Word %d reads right.\n", i+1, i+1)
		}
		return out.String() + "\n## Testing Decisions\n\n- **words**: reads them.\n\n## Assumptions\n\n- **Classification**: light.\n"
	}
	writeFile(t, root, s.SpecPath, spec(quality.MaxLightCriteria))
	if r := checkTasksCommitted(root, s); !r.Pass {
		t.Fatalf("a light change needs no task commit: %+v", r)
	}
	writeFile(t, root, s.SpecPath, spec(quality.MaxLightCriteria+1))
	if r := checkTasksCommitted(root, s); r.Pass || !strings.Contains(r.Next, "at most 5 acceptance criteria") {
		t.Fatalf("a spec that is no longer light left build: %+v", r)
	}
}

func TestHandoffTasksSayWhatIsFinishedAndWhatCanStart(t *testing.T) {
	root, s := buildFixture(t, "none", "Task 1", "Task 1, Task 2", "none")
	gitIn(t, root, "init", "-q", "-b", "main")
	first := commitAll(t, root, "task 1")
	read := func() []HandoffTask {
		t.Helper()
		tasks, err := HandoffTasks(t.Context(), root, s)
		if err != nil || len(tasks) != 4 {
			t.Fatalf("HandoffTasks = %+v, %v", tasks, err)
		}
		for i, task := range tasks {
			if task.ID != i+1 || task.Title != taskTitle(i+1) || task.Path != taskPath(s, i+1) {
				t.Errorf("handoff lost the task's identity: %+v", task)
			}
		}
		return tasks
	}
	expect := func(when string, want ...string) []HandoffTask {
		t.Helper()
		tasks := read()
		var got []string
		for _, task := range tasks {
			got = append(got, task.Status)
		}
		if !slices.Equal(got, want) {
			t.Fatalf("%s: statuses %v, want %v", when, got, want)
		}
		return tasks
	}
	expect("nothing done", TaskReady, TaskBlocked, TaskBlocked, TaskReady)
	s.RecordTaskCommit(1, first)
	if tasks := expect("task 1 done", TaskComplete, TaskReady, TaskBlocked, TaskReady); tasks[0].Commit != first || tasks[0].Note != "" || !strings.Contains(tasks[2].Note, "Task IDs [2]") {
		t.Fatalf("handoff = %+v", tasks)
	}
	// A rewritten history leaves the recorded commit behind. Its dependents
	// wait until the task names the commit that holds its work now.
	gitIn(t, root, "commit", "-q", "--amend", "--allow-empty", "-m", "task 1, reworded")
	if tasks := expect("commit lost", TaskInspect, TaskBlocked, TaskBlocked, TaskReady); tasks[0].Commit != first || !strings.Contains(tasks[0].Note, "not in this branch's history") {
		t.Fatalf("handoff = %+v", tasks)
	}
	// Source edited later does not reopen a finished task: verify judges the
	// delivered content.
	s.RecordTaskCommit(1, gitIn(t, root, "rev-parse", "HEAD"))
	writeFile(t, root, "value.go", "package fixture\nfunc Value() int { return 1 + 1 }\n")
	expect("source edited", TaskComplete, TaskReady, TaskBlocked, TaskReady)

	writeFile(t, root, taskPath(s, 2), "# broken\n")
	if tasks, err := HandoffTasks(t.Context(), root, s); err == nil {
		t.Fatalf("an unreadable plan gave tasks %+v", tasks)
	}
}

func TestHandoffFollowsTheAmendedOrder(t *testing.T) {
	root, s := amendedFixture(t)
	c, err := quality.LoadContract(s.QualityProject(root))
	if err != nil {
		t.Fatal(err)
	}
	s.Phase, s.LatestAmendment().ApprovedPlan = flow.PhaseBuild, c.PlanVersion()
	tasks, err := HandoffTasks(t.Context(), root, s)
	if err != nil || len(tasks) != 3 || tasks[0].ID != 1 || tasks[1].ID != 3 || tasks[2].ID != 2 {
		t.Fatalf("tasks %+v, %v; want the confirmed order 1, 3, 2", tasks, err)
	}
}
