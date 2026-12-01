package cliutil

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/flow"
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

// A v2 task batch is published under its spec Issue with the cards'
// Blocked by lines as native blocking links. The links are part of the
// confirmed plan, and links a failure leaves undone finish on the next run.
func TestV2TaskPublicationLinksSubIssuesAndBlockers(t *testing.T) {
	for _, kind := range []string{"github", "gitlab"} {
		t.Run(kind, func(t *testing.T) {
			f := newTrackerFixtureFor(t, kind)
			s := f.load()
			s.Workflow = flow.WorkflowV2
			saveStateForTest(t, f.root, s)
			f.publishSpec()
			f.writeTwoTasks()
			second := filepath.Join(f.root, filepath.FromSlash(f.s.TasksDir), "02-existing.md")
			body := trackerRead(t, second)
			blocked := strings.Replace(body, "## Task 2: Check Existing\n\n", "## Task 2: Check Existing\n\n**Blocked by:** Task 1\n\n", 1)
			if blocked == body {
				t.Fatal("fixture cannot add a Blocked by line")
			}
			qualityCLIFile(t, f.root, f.s.TasksDir+"/02-existing.md", blocked)
			s = f.load()
			s.Phase, s.DesignTrack, s.SpecApproved = flow.PhaseTasks, flow.TrackBounded, true
			saveStateForTest(t, f.root, s)

			preview := f.success("publish", "tasks", "--dry-run")
			for _, want := range []string{"Create task-1", "Create task-2", "Link task-1 under spec\n", "Link task-2 under spec\n", "Link task-2 blocked by task-1\n"} {
				if !strings.Contains(preview, want) {
					t.Fatalf("the publication plan should include %q:\n%s", want, preview)
				}
			}
			token := trackerTestToken.FindStringSubmatch(preview)[1]
			qualityCLIFile(t, f.root, f.s.TasksDir+"/02-existing.md", body)
			if out, err := f.run("publish", "tasks", "--expect", token); err == nil {
				t.Fatalf("a changed Blocked by line must invalidate the confirmed plan: %s", out)
			}
			qualityCLIFile(t, f.root, f.s.TasksDir+"/02-existing.md", blocked)
			token = f.token("publish", "tasks", "--dry-run")

			t.Setenv("MULIX_TRACKER_WORKFLOW_LINK_FAIL", "1")
			if out, err := f.run("publish", "tasks", "--expect", token); err == nil || !strings.Contains(err.Error(), "link is pending") {
				t.Fatalf("a failed link must leave the publication pending: %v\n%s", err, out)
			}
			t.Setenv("MULIX_TRACKER_WORKFLOW_LINK_FAIL", "")
			if !f.load().Tracker.Issues[2].Published() {
				t.Fatal("the task Issues stay bound when only their links failed")
			}
			resume := f.success("publish", "tasks", "--dry-run")
			if strings.Contains(resume, "Create ") || !strings.Contains(resume, "Link task-2 blocked by task-1\n") {
				t.Fatalf("the next plan should only finish the links:\n%s", resume)
			}
			posts := f.posts()
			f.success("publish", "tasks", "--expect", trackerTestToken.FindStringSubmatch(resume)[1])
			if f.posts() != posts {
				t.Fatal("finishing links must not create Issues again")
			}
			if out, err := f.run("publish", "tasks", "--dry-run"); err == nil || !strings.Contains(err.Error(), "no unpublished") {
				t.Fatalf("nothing is left to publish or link: %v\n%s", err, out)
			}

			issues := f.remote()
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

// v1 changes publish tasks exactly as before, without links.
func TestV1TaskPublicationAddsNoLinks(t *testing.T) {
	f := newTrackerFixture(t)
	f.publishSpec()
	f.writeTwoTasks()
	s := f.load()
	s.Phase = flow.PhaseTasks
	saveStateForTest(t, f.root, s)
	if preview := f.success("publish", "tasks", "--dry-run"); strings.Contains(preview, "Link ") {
		t.Fatalf("v1 plans no links:\n%s", preview)
	}
	f.publishTasks()
	if calls := f.calls("links"); calls != "" {
		t.Fatalf("v1 publication wrote links: %s", calls)
	}
}
