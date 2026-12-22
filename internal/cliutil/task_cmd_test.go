package cliutil

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/quality"
	"github.com/z-fenix/mulix-coding/internal/state"
)

// approvedReport is a report whose mapping covers the fixture spec's one
// criterion and whose review approved the change.
const approvedReport = issueAcceptanceMap + fixtureReview

// commitFixture commits root's project files, in a repository of its own if
// it is in none, and returns the commit. The change's record stays out of it.
func commitFixture(t *testing.T, root, message string) string {
	t.Helper()
	if _, err := os.Stat(filepath.Join(root, ".git")); os.IsNotExist(err) {
		deliveryGit(t, root, "init", "-q", "-b", "main")
		deliveryGit(t, root, "config", "core.autocrlf", "false")
	}
	deliveryGit(t, root, "add", "-A", "--", ".", ":(exclude).mulix")
	for _, rel := range []string{quality.PolicyPath, quality.PolicyDir} {
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel))); err == nil {
			deliveryGit(t, root, "add", "-A", "--", rel)
		}
	}
	deliveryGit(t, root, "commit", "-q", "--allow-empty", "-m", message)
	return deliveryGit(t, root, "rev-parse", "HEAD")
}

// finishTask commits the fixture's work and records the commit as task n's.
func finishTask(t *testing.T, root string, n int, options ...string) string {
	t.Helper()
	commit := commitFixture(t, root, "task "+strconv.Itoa(n))
	qualityCommand(t, append([]string{"task", "done", strconv.Itoa(n)}, options...)...)
	return commit
}

// buildValue delivers the fixture's Value and finishes Task 1 with it.
func buildValue(t *testing.T, root string, options ...string) string {
	t.Helper()
	qualityCLIFile(t, root, "value.go", "package fixture\nfunc Value() int {return 2}\n")
	return finishTask(t, root, 1, options...)
}

func taskCommits(t *testing.T, root, change string) map[int]string {
	t.Helper()
	s, err := state.Load(root, change)
	if err != nil {
		t.Fatal(err)
	}
	return s.TaskCommits
}

// AC-010: build-complete needs each task's commit, and task done records only
// one the change's branch contains.
func TestTaskDoneRecordsTheCommitThatFinishedATask(t *testing.T) {
	root := chdirTemp(t)
	initMulixRoot(t, root)
	s := setupIssueQualityCLI(t, root, "issue", flow.PhaseBuild)
	base := commitFixture(t, root, "base")
	first := buildValue(t, root)

	// Setup's ignore rules keep mulix's local files out of git status.
	qualityCLIFile(t, root, ".git/info/exclude", ".mulix/.locks/\n.mulix/active\n")

	path := state.PathFor(root, s.Change)
	refuse := func(reason string, args ...string) {
		t.Helper()
		before := trackerRead(t, path)
		rejectDeliveryCommand(t, reason, append([]string{"task", "done"}, args...)...)
		if trackerRead(t, path) != before {
			t.Fatalf("a refused task done %v changed state", args)
		}
	}
	refuse("name the task by its number", "two")
	refuse("name the task by its number", "0")
	refuse("Task 3 is not an active task of this change; its tasks are 1,2", "3")
	refuse("a finished task needs its commit", "2", "--commit", "no-such-revision")
	deliveryGit(t, root, "switch", "-q", "--detach", base)
	other := commitFixture(t, root, "work on another branch")
	deliveryGit(t, root, "switch", "-q", "main")
	refuse("Task 2", "2", "--commit", other)
	rejectDeliveryCommand(t, "Task 2 has no recorded commit", "state", "transition", "build-complete")

	// HEAD already moved on: --commit names the one that finished it. What is
	// not committed belongs to no task.
	qualityCLIFile(t, root, "notes.txt", "later work\n")
	second := commitFixture(t, root, "existing callers keep two")
	qualityCLIFile(t, root, "draft.txt", "not committed\n")
	out := qualityCommand(t, "task", "done", "2", "--commit", first)
	if !strings.Contains(out, "Task 2 of issue is finished by "+first+" task 1\n") || !strings.Contains(out, "note: 1 file(s) here are not committed, so they belong to no finished task: draft.txt\n") {
		t.Fatalf("task done printed:\n%s", out)
	}
	qualityCommand(t, "task", "done", "2") // replaces the first record
	if got := taskCommits(t, root, s.Change); len(got) != 2 || got[1] != first || got[2] != second {
		t.Fatalf("recorded commits = %v, want 1: %s, 2: %s", got, first, second)
	}
	if out := qualityCommand(t, "state", "show"); !strings.Contains(out, "task_done:     1 by "+first+"\n") || !strings.Contains(out, "task_done:     2 by "+second+"\n") {
		t.Fatalf("state show hides the finished tasks:\n%s", out)
	}
	qualityCommand(t, "state", "transition", "build-complete")
	refuse("tasks are finished in an active build phase; this change is in verify", "1")
}

// The runner's task stages and its ledger are gone (AC-010).
func TestTaskRunsAndTheirLedgerAreGone(t *testing.T) {
	root := chdirTemp(t)
	initMulixRoot(t, root)
	setupQualityCLI(t, root, "quality")
	rejectDeliveryCommand(t, "unknown command", "test", "run", "--task", "1", "--stage", "red")
	buildValue(t, root)
	if _, err := os.Stat(filepath.Join(root, ".mulix", ".runtime", "quality", "sdd")); !os.IsNotExist(err) {
		t.Fatalf("a finished task left an execution workspace: %v", err)
	}
}

func TestTaskDoneNeedsARepository(t *testing.T) {
	root := chdirTemp(t)
	initMulixRoot(t, root)
	setupQualityCLI(t, root, "quality")
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(root))
	rejectDeliveryCommand(t, "a finished task needs its commit", "task", "done", "1")
}
