package cliutil

import (
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/state"
)

var flowToken = regexp.MustCompile(`(?mi)^token: ([0-9a-f]{16,})$`)

// AC-011: a bounded, autonomous GitHub change with two tasks waits for the
// human only to confirm the spec, confirm the tasks, push and open the PR,
// and merge it. The walk runs the commands the phase skills prescribe, in
// their order, against the fake forge, and counts them (ADR 0010).
func TestBoundedAutonomousChangeWaitsForTheHumanFourTimes(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("Git is required for the delivery walk")
	}
	f := fakeTrackerProject(t)
	root := f.root
	qualityCLIFile(t, root, "go.mod", "module fixture\n\ngo 1.27.0\n")
	qualityCLIFile(t, root, "value.go", "package fixture\nfunc Value() int { return 0 }\n")
	qualityCLIFile(t, root, "value_test.go", `package fixture
import "testing"
func TestValue(t *testing.T) { if Value()!=2 { t.Fatal("Value must equal two") } }
func TestExisting(t *testing.T) { if Value()!=2 { t.Fatal("Existing caller requires two") } }
func TestFinal(t *testing.T) { if Value()+1!=3 { t.Fatal("Composed result must be three") } }
`)
	deliveryGit(t, root, "init", "-q", "-b", "main")
	deliveryGit(t, root, "config", "core.autocrlf", "false")
	commit := func(message string) {
		t.Helper()
		deliveryGit(t, root, "add", "-A")
		deliveryGit(t, root, "commit", "-q", "--allow-empty", "-m", message)
	}
	// Setup happens once per project, before any change.
	qualityCommand(t, "_setup", "--host", "claude", "--tracker", "github", "--hostname", "tracker.example.test", "--project", "team/project")
	commit("baseline with mulix installed")

	var calls, stops []string
	mulix := func(args ...string) string {
		t.Helper()
		calls = append(calls, strings.Join(args, " "))
		return qualityCommand(t, args...)
	}
	human := func(stop string) { stops = append(stops, stop) }
	token := func(preview string) string {
		t.Helper()
		m := flowToken.FindStringSubmatch(preview)
		if m == nil {
			t.Fatalf("preview shows no token:\n%s", preview)
		}
		return m[1]
	}
	appendLedger := func(line string) {
		t.Helper()
		ledger := filepath.Join(root, ".mulix", ".runtime", f.s.Change, "sdd", "issues", "progress.md")
		file, err := os.OpenFile(ledger, os.O_APPEND|os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		if _, err := file.WriteString(line); err != nil {
			t.Fatal(err)
		}
	}

	// Specify: register, write the spec, confirm its publication once.
	mulix("new", "Deliver value", "--global")
	id, err := state.Active(root)
	if err != nil || id == "" {
		t.Fatalf("new change not selected: %q %v", id, err)
	}
	t.Setenv("MULIX_TRACKER_WORKFLOW_CHANGE", id)
	f.s.Change = id
	f.s = f.load()
	if show := mulix("state", "show"); !regexp.MustCompile(`(?m)^autonomous:\s+true$`).MatchString(show) || !regexp.MustCompile(`(?m)^commit_authorized:\s+true$`).MatchString(show) {
		t.Fatalf("a GitHub project's new change should be autonomous:\n%s", show)
	}
	if branch := deliveryGit(t, root, "branch", "--show-current"); branch != "feat/"+id {
		t.Fatalf("new should create the change's branch, on %q", branch)
	}
	qualityCLIFile(t, root, f.s.SpecPath, fakeTrackerSpec)
	preview := mulix("tracker", "publish", "spec", "--dry-run")
	human("confirm the spec")
	mulix("tracker", "publish", "spec", "--expect", token(preview))
	mulix("state", "set", "spec_approved", "true")
	mulix("state", "transition", "design-skipped")

	// Tasks: write the cards, confirm their publication once.
	f.writeTwoTasks()
	preview = mulix("tracker", "publish", "tasks", "--dry-run")
	human("confirm the tasks")
	mulix("tracker", "publish", "tasks", "--expect", token(preview))
	mulix("state", "transition", "tasks-complete")

	// Build: one loop per task, committed without asking.
	mulix("handoff")
	mulix(issueRunArgs(1, "red", "TestValue")...)
	qualityCLIFile(t, root, "value.go", "package fixture\nfunc Value() int { return 2 }\n")
	mulix(issueRunArgs(1, "green", "TestValue")...)
	appendLedger("- Task 1: complete\n")
	commit("value returns two")
	mulix("handoff")
	mulix(issueRunArgs(2, "check", "TestExisting")...)
	appendLedger("- Task 2: complete\n")
	commit("existing callers keep two")
	mulix("state", "transition", "build-complete")

	// Verify: map, run, review once, advance.
	qualityCLIFile(t, root, f.s.ReportPath, "# Delivery review\n\n"+issueAcceptanceMap)
	mulix("verify")
	report := trackerRead(t, filepath.Join(root, filepath.FromSlash(f.s.ReportPath)))
	qualityCLIFile(t, root, f.s.ReportPath, report+"\n```mulix-review\nreviewer: walk reviewer\nresult: approved\naxes:\n  standards: approved\n  spec: approved\nblocking: []\ndeferred: []\n```\n")
	mulix("review")
	mulix("state", "transition", "verify-pass")

	// Archive: one question covers the target, the push and the PR.
	target := []string{"integration", "target", "github", "main", "--host", "tracker.example.test", "--project", "team/project"}
	preview = mulix(append(target, "--dry-run")...)
	human("push and open the PR")
	mulix(append(target, "--expect", token(preview))...)
	commit("the change's record") // a record-only commit keeps the verification current
	if prepared := mulix("integration", "prepare"); !strings.Contains(prepared, "Closes #") {
		t.Fatalf("prepare should print the Closes lines:\n%s", prepared)
	}
	head := deliveryGit(t, root, "rev-parse", "HEAD")
	tracked := deliveryGit(t, root, "ls-tree", "-r", "--name-only", head, "--", path.Dir(f.s.SpecPath))
	for _, rel := range []string{f.s.SpecPath, f.s.ReportPath, f.s.TasksDir + "/01-value.md", f.s.TasksDir + "/02-existing.md"} {
		if !slices.Contains(strings.Split(tracked, "\n"), rel) {
			t.Errorf("the request lacks the change's record %s:\n%s", rel, tracked)
		}
	}
	if strings.Contains(tracked, "state.yaml") {
		t.Errorf("state.yaml, which mulix keeps writing, was committed:\n%s", tracked)
	}
	pull := func(status string, merged bool, mergedAt string) {
		qualityCLIFile(t, f.fake, "pull.json", fmt.Sprintf(`{"id":700,"number":5,"state":%q,"merged":%t,"merged_at":%s,"merge_commit_sha":%q,"head":{"sha":%q},"base":{"ref":"main","repo":{"id":42,"full_name":"team/project"}}}`, status, merged, mergedAt, head, head))
	}
	pull("open", false, "null") // the agent pushed and opened it
	mulix("integration", "link", "5")
	human("merge the PR")
	pull("closed", true, `"2026-12-09T03:00:00Z"`)
	mulix("state", "transition", "archived")
	preview = mulix("tracker", "close", "all", "--change", id, "--dry-run")
	mulix("tracker", "close", "all", "--change", id, "--expect", token(preview))
	for _, issue := range f.remote() {
		if issue.Status != "closed" {
			t.Errorf("Issue #%d is still %s after archive", issue.Number, issue.Status)
		}
	}

	if want := []string{"confirm the spec", "confirm the tasks", "push and open the PR", "merge the PR"}; !slices.Equal(stops, want) {
		t.Errorf("human stops = %q, want %q", stops, want)
	}
	for _, call := range calls {
		for _, retired := range []string{"guard", "test receipt", "state set execution_method"} {
			if strings.HasPrefix(call, retired) {
				t.Errorf("the walk called %q", call)
			}
		}
	}
	t.Logf("AC-011 walk: %d human stops, %d mulix calls", len(stops), len(calls))
}
