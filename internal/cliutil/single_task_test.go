package cliutil

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/quality"
	"github.com/z-fenix/mulix-coding/internal/state"
	"github.com/z-fenix/mulix-coding/internal/tracker"
)

const singleTaskReport = "# Fixture review\n" + issueAcceptanceMap + "```mulix-review\nreviewer: test fixture reviewer\nresult: approved\naxes:\n  standards: approved\n  spec: approved\nblocking: []\n```\n"

// writeSingleTaskBuild writes the fixture's code and policy, then finishes
// Task 1.
func writeSingleTaskBuild(t *testing.T, root string) {
	t.Helper()
	qualityCLIFile(t, root, quality.PolicyPath, issueTaskPolicy)
	qualityCLIFile(t, root, "go.mod", "module fixture\n\ngo 1.27.0\n")
	qualityCLIFile(t, root, "value.go", "package fixture\nfunc Value() int {return 0}\n")
	qualityCLIFile(t, root, "value_test.go", `package fixture
import "testing"
func TestValue(t *testing.T) { if Value()!=2 { t.Fatal("Value must equal two") } }
func TestFinal(t *testing.T) { if Value()+1!=3 { t.Fatal("Composed result must be three") } }
`)
	buildValue(t, root)
}

// singleTask is a new change in a GitHub project, in specify,
// with its spec written and nothing built.
type singleTask struct {
	trackerFixture
	commit func(message string)
}

func newSingleTask(t *testing.T, policy string) singleTask {
	t.Helper()
	f := fakeTrackerProject(t)
	root := f.root
	qualityCLIFile(t, root, "go.mod", "module fixture\n\ngo 1.27.0\n")
	qualityCLIFile(t, root, "value.go", "package fixture\nfunc Value() int { return 0 }\n")
	deliveryGit(t, root, "init", "-q", "-b", "main")
	deliveryGit(t, root, "config", "core.autocrlf", "false")
	commit := func(message string) {
		t.Helper()
		deliveryGit(t, root, "add", "-A")
		deliveryGit(t, root, "commit", "-q", "--allow-empty", "-m", message)
	}
	qualityCommand(t, "_setup", "--host", "claude", "--tracker", "github", "--hostname", "tracker.example.test", "--project", "team/project")
	qualityCLIFile(t, root, quality.PolicyPath, policy)
	commit("base")
	qualityCommand(t, "new", "Deliver value", "--global")
	id, err := state.Active(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("MULIX_TRACKER_WORKFLOW_CHANGE", id)
	f.s.Change = id
	f.s = f.load()
	qualityCLIFile(t, root, f.s.SpecPath, fakeTrackerSpec)
	return singleTask{f, commit}
}

const singleTaskTests = `package fixture
import "testing"
func TestValue(t *testing.T) { if Value()!=2 { t.Fatal("Value must equal two") } }
func TestFinal(t *testing.T) { if Value()+1!=3 { t.Fatal("Composed result must be three") } }
`

// write delivers the change's one criterion and commits it.
func (c singleTask) write() {
	c.t.Helper()
	qualityCLIFile(c.t, c.root, "value_test.go", singleTaskTests)
	qualityCLIFile(c.t, c.root, "value.go", "package fixture\nfunc Value() int { return 2 }\n")
	c.commit("value returns two")
}

// report writes the mapping and an approved review with the deferred findings.
func (c singleTask) report(deferred string) {
	c.t.Helper()
	qualityCLIFile(c.t, c.root, c.s.ReportPath, "# Delivery review\n\n"+issueAcceptanceMap+"\n"+strings.Replace(fixtureReview, "blocking: []\n", "blocking: []\n"+deferred, 1))
}

// pull sets what the fake forge answers for PR 5 at head.
func (c singleTask) pull(status, mergedAt string) {
	c.t.Helper()
	head := deliveryGit(c.t, c.root, "rev-parse", "HEAD")
	qualityCLIFile(c.t, c.fake, "pull.json", fmt.Sprintf(`{"id":700,"number":5,"state":%q,"merged":%t,"merged_at":%s,"merge_commit_sha":%q,"head":{"sha":%q},"base":{"ref":"main","repo":{"id":42,"full_name":"team/project"}}}`, status, mergedAt != "null", mergedAt, head, head))
}

const pullMergedAt = `"2026-12-21T03:00:00Z"`

// toMerged reviews the change with the deferred findings, verifies it once
// and has its PR merged.
func (c singleTask) toMerged(deferred string) {
	t := c.t
	t.Helper()
	qualityCommand(t, "approve")
	qualityCommand(t, "state", "transition", "single-task")
	c.write()
	qualityCommand(t, "task", "done", "1")
	qualityCommand(t, "state", "transition", "build-complete")
	c.report(deferred)
	qualityCommand(t, "review")
	qualityCommand(t, "verify")
	qualityCommand(t, "state", "transition", "verify-pass")
	c.commit("the change's record")
	qualityCommand(t, "integration", "prepare")
	c.pull("open", "null")
	qualityCommand(t, "integration", "link", "5")
	c.pull("closed", pullMergedAt)
}

// A change with one task goes from its confirmed spec straight to build and
// on to archive with no card and no Issue (AC-007), waiting for the human
// twice (AC-009). The walk runs the commands the phase skills prescribe, in
// their order, and counts where a human is waited for.
func TestSingleTaskDeliversWithoutACardOrAnIssue(t *testing.T) {
	c := newSingleTask(t, issueTaskPolicy)
	var calls, stops []string
	mulix := func(args ...string) string {
		t.Helper()
		calls = append(calls, strings.Join(args, " "))
		return qualityCommand(t, args...)
	}
	human := func(stop string) { stops = append(stops, stop) }

	human("confirm the delivery")
	mulix("approve")
	mulix("state", "transition", "single-task")
	s := c.load()
	if s.Phase != flow.PhaseBuild || !s.SingleTask || s.Approval == nil || s.Approval.Inputs.Spec.Path != s.SpecPath || len(s.Approval.Inputs.Tasks) != 0 {
		t.Fatalf("single-task should reach build and record the spec it read: %+v", s)
	}
	if show := mulix("state", "show"); !strings.Contains(show, "single_task:   true") {
		t.Errorf("state show should name the single task:\n%s", show)
	}
	mulix("handoff")
	if v := readHandoffFixture(t); len(v.Tasks) != 1 || v.Tasks[0].ID != 1 || v.Tasks[0].Path != s.SpecPath || v.Plan != "" || len(v.Blockers) != 0 {
		t.Errorf("Task 1 should be the spec itself: %+v", v)
	}
	rejectDeliveryCommand(t, "publishes no Issue", "tracker", "publish")

	rejectDeliveryCommand(t, "Task 1 has no recorded commit", "state", "transition", "build-complete")
	c.write()
	mulix("task", "done", "1")
	mulix("state", "transition", "build-complete")

	mulix("handoff")
	c.report("")
	mulix("review")
	mulix("verify")
	mulix("state", "transition", "verify-pass")

	c.commit("the change's record")
	if out := mulix("integration", "prepare"); strings.Contains(out, "Closes") {
		t.Errorf("a single-task change has no Issue to close:\n%s", out)
	}
	c.pull("open", "null")
	mulix("integration", "link", "5")
	rejectDeliveryCommand(t, "not verifiably merged", "state", "transition", "archived")
	human("merge the PR")
	c.pull("closed", pullMergedAt)
	mulix("state", "transition", "archived")
	if out := mulix("tracker", "close", "--change", s.Change); !strings.Contains(out, "Nothing to write") {
		t.Errorf("close has nothing to do:\n%s", out)
	}

	if want := []string{"confirm the delivery", "merge the PR"}; !slices.Equal(stops, want) {
		t.Errorf("human stops = %q, want %q", stops, want)
	}
	if n := len(slices.DeleteFunc(slices.Clone(calls), func(call string) bool { return call != "verify" })); n != 1 {
		t.Errorf("the walk ran mulix verify %d times, want once", n)
	}
	if !c.load().Archived || len(c.remote()) != 0 {
		t.Errorf("the change should archive without an Issue: %+v", c.remote())
	}
	if cards, _ := filepath.Glob(filepath.Join(c.root, filepath.FromSlash(s.TasksDir), "*.md")); len(cards) != 0 {
		t.Errorf("the change should write no card: %v", cards)
	}
}

// The findings its review deferred still become one needs-triage Issue, whose
// parent is the PR: the change has no spec Issue to name.
func TestSingleTaskFilesItsDeferredFindingsUnderThePR(t *testing.T) {
	c := newSingleTask(t, issueTaskPolicy)
	c.toMerged("deferred:\n  - axis: standards\n    finding: 'CONTRIBUTING.md requires a doc comment; value.go:2 has none'\n")
	qualityCommand(t, "state", "transition", "archived")
	closing := []string{"close", "--change", c.s.Change}
	preview := c.success(append(closing, "--dry-run")...)
	if strings.Contains(preview, "Close ") || !strings.Contains(preview, "it has no Issue to close") {
		t.Fatalf("the timeline should only create the follow-up Issue:\n%s", preview)
	}
	c.success(closing...)
	issues := c.remote()
	if len(issues) != 1 || issues[0].Title != "Review follow-ups: value returns two" || len(issues[0].Labels) != 1 || issues[0].Labels[0] != TriageLabel ||
		!strings.Contains(issues[0].Body, "## Parent\n\nvalue returns two, PR #5\n") || !strings.Contains(issues[0].Body, "- **standards**: CONTRIBUTING.md requires a doc comment") {
		t.Fatalf("follow-up Issue: %+v", issues)
	}
	if out := c.success(append(closing, "--dry-run")...); !strings.Contains(out, fmt.Sprintf("follow-up Issue #%d already exists", issues[0].Number)) {
		t.Fatalf("a rerun should find the follow-up Issue:\n%s", out)
	}
}

// A waiver's Issue is read from the tracker project even when setup left the
// project pending: a single-task change publishes nothing that verifies it.
func TestSingleTaskChecksAWaiversIssue(t *testing.T) {
	c := newSingleTask(t, issueTaskPolicy)
	qualityCommand(t, "approve")
	qualityCommand(t, "state", "transition", "single-task")
	s := c.load()
	s.Tracker.Target.ProjectID = ""
	if err := checkIssueOpen(context.Background(), c.root, s, "77"); err == nil || !strings.Contains(err.Error(), "cannot read Issue #77") {
		t.Fatalf("a missing Issue passed: %v", err)
	}
	c.setRemote([]fakeHostedIssue{{ID: 977, Number: 77, NodeID: "I_old", Repo: fakeTrackerRepoURL, Title: "Calendar test fails", Body: "It fails on main.", Status: "open"}})
	if err := checkIssueOpen(context.Background(), c.root, s, "77"); err != nil {
		t.Fatal(err)
	}
}

// A single task doesn't replace the full backstop a project declares.
func TestSingleTaskStillNeedsTheFullBackstop(t *testing.T) {
	c := newSingleTask(t, strings.Replace(issueTaskPolicy, "suites:\n", "base: main\nregression:\n  workflow: ci.yml\nsuites:\n", 1))
	c.toMerged("")
	head := deliveryGit(t, c.root, "rev-parse", "HEAD")
	pull := trackerRead(t, filepath.Join(c.fake, "pull.json"))
	qualityCLIFile(t, c.fake, "pull.json", strings.Replace(pull, `"merge_commit_sha":"`+head, `"merge_commit_sha":"`+mergeOnMain(t, c.root, head, true), 1))
	before := c.stateBytes()
	rejectDeliveryCommand(t, "workflow ci.yml: no run on main", "state", "transition", "archived")
	if c.stateBytes() != before {
		t.Fatal("a refused archive changed state")
	}
}

// Splitting a single-task change during build is a Tasks amendment that
// plans again from the first card; the derived task is no longer finished.
func TestAmendTasksReplansASingleTaskChange(t *testing.T) {
	root := chdirTemp(t)
	initMulixRoot(t, root)
	s := setupIssueQualityCLI(t, root, "solo", flow.PhaseSpecify)
	cards, err := filepath.Glob(filepath.Join(root, filepath.FromSlash(s.TasksDir), "*.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, card := range cards {
		if err := os.Remove(card); err != nil {
			t.Fatal(err)
		}
	}
	qualityCommand(t, "approve")
	qualityCommand(t, "state", "transition", "single-task")
	writeSingleTaskBuild(t, root)

	rejectDeliveryCommand(t, "no task order to revise", "amend", "tasks", "--reason", "split the work", "--task-order", "1,new", "--dry-run")
	if out := qualityCommand(t, "amend", "tasks", "--reason", "split the work", "--dry-run"); !strings.Contains(out, "Replan: the spec was the one task") {
		t.Fatalf("the preview should say the plan is made again:\n%s", out)
	}
	confirmAmendment(t, "tasks", "--reason", "split the work")
	got, err := state.Load(root, s.Change)
	if err != nil || got.Phase != flow.PhaseTasks || got.SingleTask || len(got.TaskCommits) != 0 {
		t.Fatalf("the amendment should return to tasks without the single task or its commit: %+v %v", got, err)
	}

	qualityCLIFile(t, root, s.TasksDir+"/01-value.md", issueTaskText(1, "Implement Value", "code", "TestValue"))
	qualityCLIFile(t, root, s.TasksDir+"/02-existing.md", issueTaskText(2, "Check Existing", "verification", "TestExisting"))
	qualityCommand(t, "approve")
	qualityCommand(t, "state", "transition", "tasks-complete")
	if got, err = state.Load(root, s.Change); err != nil || got.Phase != flow.PhaseBuild || got.SingleTask || len(got.Approval.Inputs.Tasks) != 2 {
		t.Fatalf("the new plan should be approved with its two cards: %+v %v", got, err)
	}
	if v := readHandoffFixture(t); len(v.Tasks) != 2 || v.Tasks[1].ID != 2 || v.Tasks[1].Path != s.TasksDir+"/02-existing.md" {
		t.Fatalf("Task 2 should name its own card: %+v", v)
	}
}

// Only a change without a task plan can make its spec the task, --force does
// not get past that, and state never records one with a plan of its own.
func TestSingleTaskNeedsAChangeWithoutAPlan(t *testing.T) {
	root := chdirTemp(t)
	initMulixRoot(t, root)
	s := setupIssueQualityCLI(t, root, "solo", flow.PhaseSpecify)
	rejectDeliveryCommand(t, "a single-task change has no task cards", "approve")
	confirmForTest(t, root, &s)
	saveStateForTest(t, root, s)
	before := trackerRead(t, state.PathFor(root, s.Change))
	for _, args := range [][]string{nil, {"--force", "--reason", "the cards are drafts"}} {
		rejectDeliveryCommand(t, "a single-task change has no task cards", append([]string{"state", "transition", "single-task"}, args...)...)
	}
	if trackerRead(t, state.PathFor(root, s.Change)) != before {
		t.Fatal("a refused single-task changed the state")
	}

	for name, edit := range map[string]func(*flow.State){
		"published spec": func(s *flow.State) { s.Tracker = &tracker.ChangeBinding{Issues: map[int]tracker.IssueBinding{0: {}}} },
		"earlier cards": func(s *flow.State) {
			s.Amendments = []flow.Amendment{{Before: quality.AmendmentInputs{Tasks: []quality.TaskInput{{Number: 1}}}}}
		},
	} {
		solo := flow.New("solo", "")
		solo.Phase, solo.SingleTask = flow.PhaseBuild, true
		edit(&solo)
		if err := solo.CheckSingleTask(); err == nil {
			t.Errorf("%s: a single task has no plan beside its spec", name)
		}
	}
}

// A single-task change that turns out to need several tasks publishes its spec
// and cards then: it had no Issue before.
func TestAmendedSingleTaskPublishesItsNewPlan(t *testing.T) {
	c := newSingleTask(t, issueTaskPolicy)
	qualityCommand(t, "approve")
	qualityCommand(t, "state", "transition", "single-task")
	c.write()
	qualityCommand(t, "task", "done", "1")
	confirmAmendment(t, "tasks", "--reason", "existing callers are a task of their own")
	c.writeTwoTasks()
	if _, err := c.run("publish"); err == nil || !strings.Contains(err.Error(), "the human has not confirmed this delivery") {
		t.Fatalf("the confirmation of the spec alone published the new plan: %v", err)
	}
	c.publish()
	issues := c.remote()
	if len(issues) != 3 || issues[0].Title != "Spec: value returns two" || issues[1].Title != "value: Implement Value" || issues[2].Title != "value: Check Existing" {
		t.Fatalf("published %+v", issues)
	}
	qualityCommand(t, "state", "transition", "tasks-complete")
}
