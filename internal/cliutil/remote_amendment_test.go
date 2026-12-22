package cliutil

import (
	"fmt"
	"path/filepath"
	"strings"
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
			f.publishTwoTasks()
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
			rejectDeliveryCommand(t, "the human has not confirmed this delivery", "state", "transition", "tasks-complete")
			qualityCommand(t, "approve")
			if out := f.success("publish"); !strings.Contains(out, "Nothing to publish") {
				t.Fatalf("a revised text needs no new Issue:\n%s", out)
			}
			qualityCommand(t, "state", "transition", "tasks-complete")
			after := f.load()
			if len(after.Tracker.Issues) != len(before.Tracker.Issues) || after.Tracker.Issues[2].ID != before.Tracker.Issues[2].ID || f.posts() != 3 {
				t.Fatal("2A recreated an existing published task or changed its binding")
			}
		})
	}
}

// A published text is revised where it was written: the human confirms the
// local file, then its Issue follows, and the snapshot is reconciled without
// touching the confirmed file (AC-006).
func TestRevisedSpecIsConfirmedBeforeItsIssueChanges(t *testing.T) {
	for _, kind := range []string{"github", "gitlab"} {
		t.Run(kind, func(t *testing.T) {
			f := newTrackerFixtureFor(t, kind)
			f.publishTwoTasks()
			qualityCommand(t, "state", "transition", "tasks-complete")
			confirmAmendment(t, "specify", "--reason", "a caller also needs the reason two was chosen")
			revised := strings.Replace(fakeTrackerSpec, "Return two.", "Return two, and say why.", 1)
			card := addTaskNote(issueTaskText(1, "Implement Value", "code", "TestValue"), "Say why it is two.")
			qualityCLIFile(t, f.root, f.s.SpecPath, revised)
			qualityCommand(t, "state", "transition", "spec-complete")
			qualityCLIFile(t, f.root, f.s.TasksDir+"/01-value.md", card)
			published := f.remote()
			rejectDeliveryCommand(t, "the human has not confirmed this delivery", "tracker", "publish")
			qualityCommand(t, "approve")

			texts := []string{revised, card}
			for i, slot := range []string{"spec", "task-1"} {
				rejectDeliveryCommand(t, slot+" was revised since Issue #"+itoa(published[i].Number)+" was published", "tracker", "publish")
				heading := []string{"## Problem Statement", "## What to build"}[i]
				generated, _, _ := strings.Cut(published[i].Body, heading)
				_, text, _ := strings.Cut(texts[i], heading)
				issues := f.remote()
				issues[i].Body = generated + heading + text
				f.setRemote(issues)
				if out := f.success("preview", slot); !strings.Contains(out, "Local and remote bodies already match") {
					t.Fatalf("%s: the Issue carries the confirmed text:\n%s", slot, out)
				}
				f.success("apply", slot, "--expect", f.token("preview", slot))
			}
			if out := f.success("publish"); !strings.Contains(out, "Nothing to publish") || f.posts() != 3 {
				t.Fatalf("a revision creates no Issue:\n%s", out)
			}
			if got := trackerRead(t, filepath.Join(f.root, f.s.SpecPath)); got != revised {
				t.Fatalf("reconciling rewrote the confirmed spec:\n%s", got)
			}
			qualityCommand(t, "state", "transition", "tasks-complete")
		})
	}
}
