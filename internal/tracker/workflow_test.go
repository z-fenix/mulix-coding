package tracker_test

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/z-fenix/mulix-coding/internal/tracker"
)

func TestWorkflowRunsAreThoseOfTheBranch(t *testing.T) {
	log := fakeProviderCLIs(t)
	const a, b = "0123456789abcdef0123456789abcdef01234567", "fedcba9876543210fedcba9876543210fedcba98"
	gh := tracker.Target{Kind: "github", Host: "github.example.test", Project: "team/repo", ProjectID: "42"}
	route := "gh api repos/team/repo/actions/workflows/ci.yml/runs?branch=main&created=%3E%3D2026-12-20T03%3A00%3A00Z&exclude_pull_requests=true&per_page=100 --hostname github.example.test"
	run := func(id, sha, branch, event, status, conclusion, repo string) string {
		return `{"id":` + id + `,"head_sha":"` + sha + `","head_branch":"` + branch + `","event":"` + event + `","status":"` + status + `","conclusion":` + conclusion + `,"html_url":"https://ci/` + id + `","head_repository":{"id":` + repo + `}}`
	}
	runs := func(rows ...string) string { return `{"workflow_runs":[` + strings.Join(rows, ",") + `]}` }
	since := time.Date(2026, 12, 20, 11, 0, 0, 0, time.FixedZone("CST", 8*3600))
	list := func(response string) ([]tracker.WorkflowRun, error) {
		setIssueRoutes(t, map[string]issueRoute{
			"gh api repos/team/repo --hostname github.example.test": {Response: `{"id":42,"full_name":"team/repo"}`},
			route: {Response: response},
		})
		return (tracker.Client{}).WorkflowRuns(t.Context(), gh, "ci.yml", "main", since)
	}
	got, err := list(runs(
		run("9", a, "main", "push", "completed", `"success"`, "42"),
		run("8", b, "main", "workflow_dispatch", "in_progress", "null", "42"),
		run("7", a, "other", "push", "completed", `"success"`, "42"),
		run("6", a, "main", "pull_request_target", "completed", `"success"`, "42"),
		run("5", a, "main", "push", "completed", `"success"`, "43"),
	))
	want := []tracker.WorkflowRun{
		{ID: "9", SHA: a, Event: "push", Status: "completed", Conclusion: "success", URL: "https://ci/9"},
		{ID: "8", SHA: b, Event: "workflow_dispatch", Status: "in_progress", URL: "https://ci/8"},
	}
	if err != nil || len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("runs = %+v, %v", got, err)
	}
	if data, _ := os.ReadFile(log); !strings.Contains(string(data), route) {
		t.Fatalf("runs were not asked for since the time given:\n%s", data)
	}
	for name, response := range map[string]string{
		"a run ID that is no number": runs(run(`"9"`, a, "main", "push", "completed", `"success"`, "42")),
		"an abbreviated commit":      runs(run("9", a[:12], "main", "push", "completed", `"success"`, "42")),
		"no status":                  runs(run("9", a, "main", "push", "", "null", "42")),
		"completed without outcome":  runs(run("9", a, "main", "push", "completed", "null", "42")),
		"not JSON":                   "runs",
	} {
		if got, err := list(response); err == nil {
			t.Errorf("%s accepted: %+v", name, got)
		}
	}
	for name, tc := range map[string]struct {
		target           tracker.Target
		workflow, branch string
	}{
		"gitlab":         {tracker.Target{Kind: "gitlab", Host: "gitlab.com", Project: "team/repo", ProjectID: "74"}, "ci.yml", "main"},
		"unverified":     {tracker.Target{Kind: "github", Host: "github.example.test", Project: "team/repo"}, "ci.yml", "main"},
		"a path":         {gh, "../ci.yml", "main"},
		"a query":        {gh, "ci.yml?x=1", "main"},
		"no branch":      {gh, "ci.yml", ""},
		"other repo now": {tracker.Target{Kind: "github", Host: "github.example.test", Project: "team/repo", ProjectID: "41"}, "ci.yml", "main"},
	} {
		if got, err := (tracker.Client{}).WorkflowRuns(t.Context(), tc.target, tc.workflow, tc.branch, since); err == nil {
			t.Errorf("%s accepted: %+v", name, got)
		}
	}
}

func TestContainsAndRanStepsAskTheForge(t *testing.T) {
	fakeProviderCLIs(t)
	const a, b = "0123456789abcdef0123456789abcdef01234567", "fedcba9876543210fedcba9876543210fedcba98"
	gh := tracker.Target{Kind: "github", Host: "github.example.test", Project: "team/repo", ProjectID: "42"}
	compare := "gh api repos/team/repo/compare/" + a + "..." + b + "?per_page=1 --hostname github.example.test"
	jobs := "gh api repos/team/repo/actions/runs/9/jobs?per_page=100 --hostname github.example.test"
	for status, want := range map[string]bool{"ahead": true, "identical": true, "behind": false, "diverged": false} {
		setIssueRoutes(t, map[string]issueRoute{compare: {Response: `{"status":"` + status + `"}`}})
		if got, err := (tracker.Client{}).Contains(t.Context(), gh, a, b); got != want || err != nil {
			t.Errorf("%s: Contains = %v, %v", status, got, err)
		}
	}
	setIssueRoutes(t, map[string]issueRoute{compare: {Response: `{"status":"unknown"}`}})
	if _, err := (tracker.Client{}).Contains(t.Context(), gh, a, b); err == nil {
		t.Error("an unknown comparison was accepted")
	}
	setIssueRoutes(t, map[string]issueRoute{compare: {Fail: true}})
	if _, err := (tracker.Client{}).Contains(t.Context(), gh, a, b); err == nil || strings.Contains(err.Error(), "fake-auth-secret") {
		t.Errorf("a failed comparison: %v", err)
	}
	if got, err := (tracker.Client{}).Contains(t.Context(), gh, a, a); !got || err != nil {
		t.Errorf("a commit holds itself: %v, %v", got, err)
	}
	for _, pair := range [][2]string{{a[:7], b}, {a, "main"}} {
		if _, err := (tracker.Client{}).Contains(t.Context(), gh, pair[0], pair[1]); err == nil {
			t.Errorf("Contains(%q, %q) accepted", pair[0], pair[1])
		}
	}
	for response, want := range map[string]bool{
		`{"jobs":[{"steps":[]},{"steps":[{"name":"Set up job"}]}]}`: true,
		`{"jobs":[{"steps":[]},{}]}`:                                false,
		`{"jobs":[]}`:                                               false,
	} {
		setIssueRoutes(t, map[string]issueRoute{jobs: {Response: response}})
		if got, err := (tracker.Client{}).RanSteps(t.Context(), gh, "9"); got != want || err != nil {
			t.Errorf("%s: RanSteps = %v, %v", response, got, err)
		}
	}
	setIssueRoutes(t, map[string]issueRoute{jobs: {Fail: true}})
	if _, err := (tracker.Client{}).RanSteps(t.Context(), gh, "9"); err == nil {
		t.Error("a failed jobs request was accepted")
	}
	gl := tracker.Target{Kind: "gitlab", Host: "gitlab.com", Project: "team/repo", ProjectID: "74"}
	if _, err := (tracker.Client{}).RanSteps(t.Context(), gl, "9"); err == nil {
		t.Error("a GitLab run was accepted")
	}
	if _, err := (tracker.Client{}).RanSteps(t.Context(), gh, "9/../1"); err == nil {
		t.Error("a run ID that is no number was accepted")
	}
	if _, err := (tracker.Client{}).Contains(t.Context(), gl, a, b); err == nil {
		t.Error("a GitLab comparison was accepted")
	}
}
