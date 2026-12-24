package cliutil

import (
	"slices"
	"strings"
	"testing"
)

func TestTaskSetCanWithdrawAnUnpublishedReservationWithoutPublishing(t *testing.T) {
	f := newTrackerFixture(t)
	f.publishTwoTasks()
	qualityCommand(t, "state", "transition", "tasks-complete")
	confirmAmendment(t, "tasks", "--task-order", "1,new", "--reason", "try replacing the later check")
	// Task 3 has no document and was never published.
	confirmAmendment(t, "tasks", "--task-order", "1", "--reason", "Task 1 already covers the behavior; cancel the unpublished reservation")
	if f.posts() != 3 || f.calls("closes") != "" {
		t.Fatal("withdrawal touched the provider")
	}
	qualityCommand(t, "approve")
	qualityCommand(t, "state", "transition", "tasks-complete")
	confirmAmendment(t, "tasks", "--task-order", "1,new", "--reason", "add another check later")
	view := qualityCommand(t, "state", "show")
	if !strings.Contains(view, "task_order:    1,4") {
		t.Fatalf("a withdrawn reservation was recycled:\n%s", view)
	}
}

func TestTaskSetPublicationRecoversFreshSlotsWithoutReplacingBindings(t *testing.T) {
	for _, provider := range []string{"github", "gitlab"} {
		t.Run(provider, func(t *testing.T) {
			f := newTrackerFixtureFor(t, provider)
			f.publishTwoTasks()
			qualityCommand(t, "state", "transition", "tasks-complete")
			old := f.load()
			confirmAmendment(t, "tasks", "--task-order", "2,new,new", "--reason", "retire the old implementation slot, keep the check, and add two revised tasks")
			if f.posts() != 3 || f.calls("closes") != "" {
				t.Fatal("task-set approval mutated the remote tracker")
			}
			qualityCLIFile(t, f.root, old.TasksDir+"/03-new.md", issueTaskText(3, "New coverage", "verification", "TestValue"))
			qualityCLIFile(t, f.root, old.TasksDir+"/04-new.md", issueTaskText(4, "Final coverage", "verification", "TestFinal"))
			qualityCommand(t, "approve")
			t.Setenv("MULIX_TRACKER_WORKFLOW_LOST_NUMBER", "13")
			if _, err := f.run("publish"); err == nil || f.posts() != 4 {
				t.Fatalf("interrupted create must leave exactly one remote POST: %v, %d", err, f.posts())
			}
			pending := f.load().Tracker.Issues[3]
			if pending.Published() || pending.PublishDigest == "" {
				t.Fatalf("missing durable intent for new Task 3: %+v", pending)
			}
			rejectDeliveryCommand(t, "reconcile", "amend", "tasks", "--task-order", "2", "--reason", "do not discard an uncertain creation", "--dry-run")
			t.Setenv("MULIX_TRACKER_WORKFLOW_LOST_NUMBER", "")
			f.success("publish")
			if f.posts() != 5 || f.load().Tracker.Issues[3].Number != "13" {
				t.Fatalf("reconciliation duplicated or misbound the interrupted task, or left the other new one: %d POSTs", f.posts())
			}
			issues := f.remote()
			issues[1].Body += "\nRetired Issue may be discussed without changing the active scope.\n"
			f.setRemote(issues)
			qualityCommand(t, "guard", "tasks-complete")
			qualityCommand(t, "state", "transition", "tasks-complete")
			after := f.load()
			for _, id := range []int{1, 2} {
				if after.Tracker.Issues[id].ID != old.Tracker.Issues[id].ID || after.Tracker.Issues[id].Path != old.Tracker.Issues[id].Path {
					t.Fatalf("historical or surviving slot %d changed identity", id)
				}
			}
			if after.Tracker.Issues[4].Number != "14" || !strings.Contains(qualityCommand(t, "state", "show"), "task_order:    2,3,4") {
				t.Fatal("task ordering and new slot numbers are not independent of Issue numbering")
			}
			if _, err := f.run("preview", "task-1"); err == nil || !strings.Contains(err.Error(), "retired") {
				t.Fatalf("retired Issue can be synchronized as an active task: %v", err)
			}
		})
	}
}

// After an amendment retires a task, publishing the revised batch closes the
// retired task's Issue as not planned, after a comment naming the tasks that
// supersede it (ADR 0009). A rerun finds the comment and only closes.
func TestRetiredTaskIssueClosesAsNotPlanned(t *testing.T) {
	for _, kind := range []string{"github", "gitlab"} {
		t.Run(kind, func(t *testing.T) {
			f := newTrackerFixtureFor(t, kind)
			f.publishTwoTasks()
			qualityCommand(t, "state", "transition", "tasks-complete")
			confirmAmendment(t, "tasks", "--task-order", "2,new", "--reason", "split the value work differently")
			if f.calls("comments")+f.calls("closes") != "" {
				t.Fatal("confirming the amendment wrote to the tracker")
			}
			qualityCLIFile(t, f.root, f.s.TasksDir+"/03-revised.md", issueTaskText(3, "Revised value", "code", "TestValue"))

			preview := f.success("publish", "--dry-run")
			retired := f.remote()[1]
			if !strings.Contains(preview, "Comment on and close retired task-1 Issue #"+itoa(retired.Number)+" as not planned, superseded by task-3") {
				t.Fatalf("the plan must retire task-1 after creating task-3:\n%s", preview)
			}
			qualityCommand(t, "approve")
			t.Setenv("MULIX_TRACKER_WORKFLOW_CLOSE_FAIL", "1")
			if out, err := f.run("publish"); err == nil || !strings.Contains(err.Error(), "retiring task-1 is pending") {
				t.Fatalf("a failed closure must leave the retirement pending: %v\n%s", err, out)
			}
			t.Setenv("MULIX_TRACKER_WORKFLOW_CLOSE_FAIL", "")
			retry := f.success("publish", "--dry-run")
			if strings.Contains(retry, "Create") || !strings.Contains(retry, "Close (comment already posted) retired task-1") {
				t.Fatalf("a rerun must only close:\n%s", retry)
			}
			f.success("publish")

			issues := f.remote()
			b := f.load().Tracker
			comment := b.EventMarker("retired-task-1") + "\nNot planned: an amendment retired this task.\n\nSuperseded by:\n\n- #" + itoa(issues[3].Number) +
				" value: Revised value\n\nReason: split the value work differently\n"
			reason := "not_planned"
			if kind == "gitlab" {
				reason = "" // GitLab has no close reason; the comment carries it.
			}
			if got := issues[1]; got.Status != "closed" || got.Reason != reason || !slices.Equal(got.Notes, []string{comment}) {
				t.Fatalf("retired Issue: %+v\nwant comment:\n%s", got, comment)
			}
			if issues[2].Status != "open" || issues[3].Status != "open" {
				t.Fatal("retirement closed an active task Issue")
			}
			if out := f.success("publish", "--dry-run"); !strings.Contains(out, "Nothing to publish") {
				t.Fatalf("a finished retirement plans nothing:\n%s", out)
			}
		})
	}
}

// A retire-only amendment publishes no Issue; publish still retires,
// and says no task supersedes it. One already closed, as a finished task's is,
// stays as it is and gets the comment.
func TestRetireOnlyAmendmentClosesWithoutReplacement(t *testing.T) {
	f := newTrackerFixture(t)
	f.publishTwoTasks()
	qualityCommand(t, "state", "transition", "tasks-complete")
	confirmAmendment(t, "tasks", "--task-order", "1", "--reason", "Task 1 already covers the check")
	posts := f.posts()
	f.publish()
	issues := f.remote()
	if f.posts() != posts || issues[2].Status != "closed" || len(issues[2].Notes) != 1 || !strings.Contains(issues[2].Notes[0], "\nNo task supersedes it.\n") {
		t.Fatalf("expected task-2 closed with a comment and no new Issue: %+v", issues[2])
	}

	f = newTrackerFixture(t)
	f.publishTwoTasks()
	qualityCommand(t, "state", "transition", "tasks-complete")
	confirmAmendment(t, "tasks", "--task-order", "1", "--reason", "Task 1 already covers the check")
	issues = f.remote()
	issues[2].Status = "closed"
	f.setRemote(issues)
	if out := f.success("publish", "--dry-run"); !strings.Contains(out, "Comment on closed retired task-2 Issue #12, superseded by no task") {
		t.Fatalf("a closed Issue must say that its task was retired:\n%s", out)
	}
	f.publish()
	if issue := f.remote()[2]; issue.Status != "closed" || issue.Reason != "" || len(issue.Notes) != 1 || f.calls("closes") != "" {
		t.Fatalf("a closed Issue gets the comment only: %+v", issue)
	}
	if out := f.success("publish"); !strings.Contains(out, "Nothing to publish") {
		t.Fatalf("a finished retirement plans nothing:\n%s", out)
	}
}
