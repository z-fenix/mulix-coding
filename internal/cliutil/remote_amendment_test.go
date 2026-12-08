package cliutil

import (
	"fmt"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/flow"
)

func TestAmendmentRejectsRequestThatMergedAfterFeedback(t *testing.T) {
	root := deliveryInArchive(t)
	f := fakeTrackerForRoot(t, root)
	recordDeliveryTarget(t, "github", "main", "--host", "tracker.example.test", "--project", "team/project")
	commitAndPrepareDelivery(t, root)
	head := deliveryGit(t, root, "rev-parse", "HEAD")
	request := func(status string, merged bool, at string) {
		qualityCLIFile(t, f.fake, "pull.json", fmt.Sprintf(`{"id":700,"number":5,"state":%q,"merged":%t,"merged_at":%s,"merge_commit_sha":%q,"head":{"sha":%q},"base":{"ref":"main","repo":{"id":42,"full_name":"team/project"}}}`, status, merged, at, head, head))
	}
	request("open", false, "null")
	qualityCommand(t, "integration", "link", "5")
	qualityCommand(t, "state", "transition", "archive-feedback", "--reason", "review requested a correction")
	request("closed", true, `"2026-11-28T03:00:00Z"`)
	rejectDeliveryCommand(t, "already integrated", "amend", "tasks", "--reason", "the plan got feedback too", "--dry-run")
}

func TestRemoteAmendmentReusesExistingIssuesAndRejectsDrift(t *testing.T) {
	for _, kind := range []string{"github", "gitlab"} {
		t.Run(kind, func(t *testing.T) {
			f := newTrackerFixtureFor(t, kind)
			f.publishSpec()
			f.writeTwoTasks()
			s := f.load()
			s.Phase = flow.PhaseTasks
			saveStateForTest(t, f.root, s)
			f.publishTasks()
			qualityCommand(t, "state", "transition", "tasks-complete")
			before := f.load()
			original := f.stateBytes()
			args := []string{"tasks", "--reason", "check the same expected result through a revised dependency"}
			token := amendmentToken(t, args...)
			t.Setenv("MULIX_TRACKER_WORKFLOW_OFFLINE", "1")
			rejectDeliveryCommand(t, "tracker sync", append(append([]string{"amend"}, args...), "--expect", token)...)
			t.Setenv("MULIX_TRACKER_WORKFLOW_OFFLINE", "")
			issues := f.remote()
			priorBody := issues[2].Body
			issues[2].Body += "\nOut-of-band draft.\n"
			f.setRemote(issues)
			rejectDeliveryCommand(t, "tracker sync", append(append([]string{"amend"}, args...), "--expect", token)...)
			if f.stateBytes() != original {
				t.Fatal("rejected remote amendment wrote state")
			}
			issues[2].Body = priorBody
			f.setRemote(issues)
			qualityCommand(t, append(append([]string{"amend"}, args...), "--expect", token)...)
			if f.load().Phase != flow.PhaseTasks {
				t.Fatal("amendment did not return to tasks")
			}
			issues[2].Body = addTaskNote(issues[2].Body, "Use the existing Task 1 outcome before checking.")
			f.setRemote(issues)
			rejectDeliveryCommand(t, "tracker sync", "guard", "tasks-complete")
			f.success("apply", "task-2", "--expect", f.token("preview", "task-2"))
			qualityCommand(t, "state", "transition", "tasks-complete")
			after := f.load()
			if len(after.Tracker.Issues) != len(before.Tracker.Issues) || after.Tracker.Issues[2].ID != before.Tracker.Issues[2].ID || f.posts() != 3 {
				t.Fatal("2A recreated an existing published task or changed its binding")
			}
		})
	}
}
