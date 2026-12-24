package cliutil

import (
	"slices"
	"strings"
	"testing"
)

// A task's Issue closes once its work is on the change's branch, with a comment
// that says where; the spec's waits for the archive (ADR 0019).
func TestFinishedTaskClosesItsIssueBeforeTheMerge(t *testing.T) {
	for _, kind := range []string{"github", "gitlab"} {
		t.Run(kind, func(t *testing.T) {
			f := newTrackerFixtureFor(t, kind)
			f.publishTwoTasks()
			writes := func() string { return f.calls("posts") + f.calls("comments") + f.calls("closes") }
			published := writes()
			refused := func(want string, args ...string) {
				t.Helper()
				if out, err := f.run(append([]string{"close"}, args...)...); err == nil || !strings.Contains(err.Error(), want) || writes() != published {
					t.Fatalf("close %v: %v, want %q and no write\n%s", args, err, want, out)
				}
			}
			refused("from build on", "--task", "1")
			qualityCommand(t, "state", "transition", "tasks-complete")
			refused("Task 1 has no recorded commit", "--task", "1")
			commit := buildValue(t, f.root)
			refused("Task 2 has no recorded commit", "--task", "2")
			refused("Task 9 is not an active task", "--task", "9")
			refused("name the task by its number", "--task", "0")

			issues := f.remote()
			issues[1].Body += "\nEdited on the tracker.\n"
			f.setRemote(issues)
			refused("task-1", "--task", "1")
			issues[1].Body = strings.TrimSuffix(issues[1].Body, "\nEdited on the tracker.\n")
			f.setRemote(issues)
			deliveryGit(t, f.root, "commit", "-q", "--amend", "-m", "reworded")
			refused("is not in this branch's history", "--task", "1")
			deliveryGit(t, f.root, "reset", "-q", "--soft", commit)

			before := f.stateBytes()
			comment := "Finished by " + commit + " on the change's branch. It lands with the change's PR, once the whole change of #10 is accepted."
			if out := f.success("close", "--task", "1", "--dry-run"); !strings.Contains(out, comment) || !strings.Contains(out, "Close task-1 Issue #11") || writes() != published {
				t.Fatalf("preview:\n%s", out)
			}
			t.Setenv("MULIX_TRACKER_WORKFLOW_CLOSE_FAIL", "1")
			if out, err := f.run("close", "--task", "1"); err == nil || !strings.Contains(err.Error(), "run it again") {
				t.Fatalf("a failed close must say how to go on: %v\n%s", err, out)
			}
			t.Setenv("MULIX_TRACKER_WORKFLOW_CLOSE_FAIL", "")
			if out := f.success("close", "--task", "1"); !strings.Contains(out, "Closed task-1 Issue #11") {
				t.Fatalf("close:\n%s", out)
			}
			issues = f.remote()
			marker := f.load().Tracker.EventMarker("task-1-" + commit)
			if issues[1].Status != "closed" || issues[1].Reason != "" || !slices.Equal(issues[1].Notes, []string{marker + "\n" + comment}) {
				t.Fatalf("task-1 needs one comment and a completed closure: %+v", issues[1])
			}
			if issues[0].Status != "open" || issues[2].Status != "open" || len(issues) != 3 {
				t.Fatalf("closing one task touched other Issues: %+v", issues)
			}
			done := writes()
			if out := f.success("close", "--task", "1"); !strings.Contains(out, "already closed") || writes() != done {
				t.Fatalf("a second close writes nothing:\n%s", out)
			}
			if f.stateBytes() != before {
				t.Fatal("closing a task's Issue changed the change's state")
			}
			// Another commit finished it after all: the Issue names that one too.
			redone := finishTask(t, f.root, 1)
			if out := f.success("close", "--task", "1", "--dry-run"); !strings.Contains(out, redone) || strings.Contains(out, "Close task-1") {
				t.Fatalf("preview of a closed Issue with a new commit:\n%s", out)
			}
			f.success("close", "--task", "1")
			if issue := f.remote()[1]; issue.Status != "closed" || len(issue.Notes) != 2 || !strings.Contains(issue.Notes[1], redone) {
				t.Fatalf("a closed Issue must name the commit that now finishes the task: %+v", issue)
			}

			// A closed Issue is still current for the phases that follow.
			finishTask(t, f.root, 2)
			f.success("close", "--task", "2")
			qualityCommand(t, "state", "transition", "build-complete")
		})
	}
}

// An amendment that opens a finished task again reopens its Issue with the
// next publication; a task that keeps its commit stays closed.
func TestPublishReopensTheIssueOfAnAmendedTask(t *testing.T) {
	for _, kind := range []string{"github", "gitlab"} {
		t.Run(kind, func(t *testing.T) {
			f := newTrackerFixtureFor(t, kind)
			f.publishTwoTasks()
			// Without an amendment no finished task opened again: whoever closed
			// this Issue meant to.
			byHand := f.remote()
			byHand[2].Status = "closed"
			f.setRemote(byHand)
			if out := f.success("publish"); !strings.Contains(out, "Nothing to publish") || f.remote()[2].Status != "closed" {
				t.Fatalf("publish reopened an Issue closed by hand:\n%s", out)
			}
			byHand[2].Status = "open"
			f.setRemote(byHand)

			qualityCommand(t, "state", "transition", "tasks-complete")
			buildValue(t, f.root)
			finishTask(t, f.root, 2)
			f.success("close", "--task", "1")
			f.success("close", "--task", "2")

			confirmAmendment(t, "tasks", "--from-task", "2", "--reason", "the second task needs another check")
			qualityCommand(t, "approve")
			if out := f.success("publish", "--dry-run"); !strings.Contains(out, "Reopen task-2 Issue #12") || strings.Contains(out, "task-1") {
				t.Fatalf("preview:\n%s", out)
			}
			if out := f.success("publish"); !strings.Contains(out, "Reopened task-2 Issue #12") {
				t.Fatalf("publish:\n%s", out)
			}
			if issues := f.remote(); issues[1].Status != "closed" || issues[2].Status != "open" {
				t.Fatalf("only the amended task opens again: %+v", issues)
			}
			if out := f.success("publish"); !strings.Contains(out, "Nothing to publish") {
				t.Fatalf("a second publication:\n%s", out)
			}

			// Its new commit is a new comment.
			qualityCommand(t, "state", "transition", "tasks-complete")
			commit := finishTask(t, f.root, 2)
			f.success("close", "--task", "2")
			if issue := f.remote()[2]; issue.Status != "closed" || len(issue.Notes) != 2 || !strings.Contains(issue.Notes[1], commit) {
				t.Fatalf("task-2 after its second close: %+v", issue)
			}
		})
	}
}
