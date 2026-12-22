package cliutil

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/tracker"
)

type fakeLinks struct {
	Children map[string][]string `json:"children"`
	Blockers map[string][]string `json:"blockers"`
}

func (f trackerFixture) links() fakeLinks {
	f.t.Helper()
	var l fakeLinks
	data, err := os.ReadFile(filepath.Join(f.fake, "links.json"))
	if os.IsNotExist(err) {
		return l
	}
	if err != nil || json.Unmarshal(data, &l) != nil {
		f.t.Fatalf("links.json: %v", err)
	}
	return l
}

// The fake identifies GitHub Issues by node ID and GitLab ones by WorkItem
// global ID, as the provider writes do.
func fakeLinkID(kind string, issue fakeHostedIssue) string {
	if kind == "gitlab" {
		return "gid://gitlab/WorkItem/" + itoa(issue.ID)
	}
	return issue.NodeID
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

// Every task is published under its spec Issue with the cards' Blocked by
// lines as native blocking links, and links a failure leaves undone finish on
// the next run.
func TestTaskPublicationLinksSubIssuesAndBlockers(t *testing.T) {
	for _, kind := range []string{"github", "gitlab"} {
		t.Run(kind, func(t *testing.T) {
			f := newTrackerFixtureFor(t, kind)
			f.writeTwoTasks()
			qualityCLIFile(t, f.root, f.s.TasksDir+"/02-existing.md", issueTaskText(2, "Check Existing", "verification", "TestExisting", "Implement Value"))
			f.toTasks()

			preview := f.success("publish", "--dry-run")
			for _, want := range []string{"Create spec", "Create task-1", "Create task-2", "Labels: ready-for-agent\n", "Link task-1 under spec\n", "Link task-2 under spec\n", "Link task-2 blocked by task-1\n"} {
				if !strings.Contains(preview, want) {
					t.Fatalf("the publication plan should include %q:\n%s", want, preview)
				}
			}
			qualityCommand(t, "approve")
			t.Setenv("MULIX_TRACKER_WORKFLOW_LINK_FAIL", "1")
			if out, err := f.run("publish"); err == nil || !strings.Contains(err.Error(), "link is pending") {
				t.Fatalf("a failed link must leave the publication pending: %v\n%s", err, out)
			}
			t.Setenv("MULIX_TRACKER_WORKFLOW_LINK_FAIL", "")
			if !f.load().Tracker.Issues[2].Published() {
				t.Fatal("the task Issues stay bound when only their links failed")
			}
			resume := f.success("publish", "--dry-run")
			if strings.Contains(resume, "Create ") || !strings.Contains(resume, "Link task-2 blocked by task-1\n") {
				t.Fatalf("the next plan should only finish the links:\n%s", resume)
			}
			posts := f.posts()
			f.success("publish")
			if f.posts() != posts {
				t.Fatal("finishing links must not create Issues again")
			}
			links := f.calls("links")
			if out := f.success("publish"); !strings.Contains(out, "Nothing to publish") || f.calls("links") != links {
				t.Fatalf("nothing is left to publish or link:\n%s", out)
			}

			issues := f.remote()
			for _, issue := range issues {
				if !slices.Equal(issue.Labels, []string{tracker.ReadyLabel}) {
					t.Fatalf("Issue #%d was not created ready for an agent: %v", issue.Number, issue.Labels)
				}
			}
			id := func(n int) string { return fakeLinkID(kind, issues[n]) }
			l := f.links()
			if got := l.Children[id(0)]; !slices.Equal(got, []string{id(1), id(2)}) {
				t.Errorf("spec children = %v, want both tasks", got)
			}
			if got := l.Blockers[id(2)]; !slices.Equal(got, []string{id(1)}) {
				t.Errorf("task-2 blockers = %v, want task-1", got)
			}
		})
	}
}

// Publication generates each task's Parent section (ADR 0009), so a draft
// that already carries one is refused before anything is created.
func TestTaskPublicationRefusesADraftedParentSection(t *testing.T) {
	f := newTrackerFixtureFor(t, "github")
	f.writeTwoTasks()
	f.toTasks()
	body := issueTaskText(2, "Check Existing", "verification", "TestExisting")
	qualityCLIFile(t, f.root, f.s.TasksDir+"/02-existing.md", strings.Replace(body, "## What to build", "## Parent\n\nSpec: value returns two #1\n\n## What to build", 1))
	if out, err := f.run("publish", "--dry-run"); err == nil || !strings.Contains(err.Error(), "mulix generates it when publishing") {
		t.Fatalf("a drafted Parent section was accepted: %v\n%s", err, out)
	}
	f.confirm()
	if _, err := f.run("publish"); err == nil || f.posts() != 0 {
		t.Fatal("a refused task draft created an Issue")
	}
}
