package cliutil

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/quality"
	"github.com/z-fenix/mulix-coding/internal/state"
	"github.com/z-fenix/mulix-coding/internal/tracker"
)

const singleTaskReport = "# Fixture review\n" + issueAcceptanceMap + "```mulix-review\nreviewer: test fixture reviewer\nresult: approved\naxes:\n  standards: approved\n  spec: approved\nblocking: []\n```\n"

// writeSingleTaskBuild writes the fixture's code and policy, then records
// Task 1's RED and GREEN and its ledger line.
func writeSingleTaskBuild(t *testing.T, root string, s flow.State) {
	t.Helper()
	qualityCLIFile(t, root, quality.PolicyPath, issueTaskPolicy)
	qualityCLIFile(t, root, "go.mod", "module fixture\n\ngo 1.27.0\n")
	qualityCLIFile(t, root, "value.go", "package fixture\nfunc Value() int {return 0}\n")
	qualityCLIFile(t, root, "value_test.go", `package fixture
import "testing"
func TestValue(t *testing.T) { if Value()!=2 { t.Fatal("Value must equal two") } }
func TestFinal(t *testing.T) { if Value()+1!=3 { t.Fatal("Composed result must be three") } }
`)
	issueTaskEvidence(t, root)
	qualityCLIFile(t, root, ".mulix/.runtime/"+s.Change+"/sdd/issues/progress.md", "# SDD progress — plan: "+s.TasksDir+"\n- Task 1: complete\n")
}

// A bounded change with one task publishes only its spec Issue (ADR 0010):
// tasks-complete --single-task writes no card and publishes no task Issue,
// and Task 1 runs from build to archive against the spec, which every
// transition still compares with its Issue.
func TestSingleTaskPublishesOnlyTheSpecIssue(t *testing.T) {
	f := newTrackerFixture(t)
	f.publishSpec()
	qualityCommand(t, "state", "set", "spec_approved", "true")
	qualityCommand(t, "state", "transition", "design-skipped")
	if err := os.MkdirAll(filepath.Join(f.root, filepath.FromSlash(f.s.TasksDir)), 0o755); err != nil {
		t.Fatal(err)
	}
	qualityCLIFile(t, f.root, quality.PolicyPath, issueTaskPolicy)

	rejectDeliveryCommand(t, "tasks-complete --single-task", "state", "transition", "tasks-complete")
	card := f.s.TasksDir + "/01-value.md"
	qualityCLIFile(t, f.root, card, issueTaskText(1, "Implement Value", "code", "TestValue"))
	rejectDeliveryCommand(t, card+": a single-task change has no task cards", "state", "transition", "tasks-complete", "--single-task")
	if err := os.Remove(filepath.Join(f.root, filepath.FromSlash(card))); err != nil {
		t.Fatal(err)
	}

	qualityCommand(t, "state", "transition", "tasks-complete", "--single-task")
	s := f.load()
	if s.Phase != flow.PhaseBuild || !s.SingleTask || len(s.Tracker.Issues) != 1 || f.posts() != 1 {
		t.Fatalf("the change should reach build with only its spec Issue: %+v (posts %d)", s, f.posts())
	}
	if out := qualityCommand(t, "state", "show"); !strings.Contains(out, "single_task:   true") || !strings.Contains(out, "execution:     inline (default for the bounded track)") {
		t.Fatalf("state show should name the single task and the inline default:\n%s", out)
	}
	bound, binding := s, *s.Tracker
	// An unpublished intent is enough: no task slot belongs to this change.
	task := tracker.IssueBinding{Path: s.TasksDir + "/01-value.md", DraftDigest: strings.Repeat("a", 64), PublishDigest: strings.Repeat("b", 64)}
	binding.Issues = map[int]tracker.IssueBinding{0: binding.Issues[0], 1: task}
	bound.Tracker = &binding
	if err := state.Save(f.root, bound); err == nil || !strings.Contains(err.Error(), "binds only its spec Issue") {
		t.Fatalf("a single-task change must not bind a task Issue: %v", err)
	}
	if out := qualityCommand(t, "_task-input", "1", "--plan-path", s.TasksDir); out != trackerRead(t, filepath.Join(f.root, filepath.FromSlash(s.SpecPath))) {
		t.Fatalf("Task 1's brief should be the spec itself:\n%s", out)
	}
	if out, err := f.run("publish", "tasks", "--dry-run"); err == nil || !strings.Contains(err.Error(), "its spec Issue is the ticket") {
		t.Fatalf("there is no task Issue to publish: %v\n%s", err, out)
	}

	writeSingleTaskBuild(t, f.root, s)
	issues := f.remote()
	changed := append([]fakeHostedIssue(nil), issues...)
	changed[0].Body += "\nEdited after approval.\n"
	f.setRemote(changed)
	f.assertSyncBlocked("build-complete")
	f.setRemote(issues)
	qualityCommand(t, "state", "transition", "build-complete")

	qualityCLIFile(t, f.root, s.ReportPath, singleTaskReport)
	qualityCommand(t, "verify")
	recordFixtureReview(t)
	qualityCommand(t, "state", "transition", "verify-pass")
	prepareLocalArchiveFixture(t, f.root)
	qualityCommand(t, "state", "transition", "archived")
	if !f.load().Archived || f.posts() != 1 {
		t.Fatalf("archive should need nothing but the spec Issue (posts %d)", f.posts())
	}
	// The archive timeline comments and closes the spec Issue alone.
	closeAll := []string{"close", "all", "--change", s.Change}
	preview := f.success(append(closeAll, "--dry-run")...)
	if strings.Contains(preview, "task-") || !strings.Contains(preview, "Close spec Issue #") {
		t.Fatalf("the timeline should close only the spec Issue:\n%s", preview)
	}
	f.success(append(closeAll, "--expect", trackerTestToken.FindStringSubmatch(preview)[1])...)
	if spec := f.remote()[0]; len(f.remote()) != 1 || spec.Status != "closed" || len(spec.Notes) != 1 || !strings.Contains(spec.Notes[0], "Landed in ") || strings.Contains(spec.Notes[0], "with its tasks") {
		t.Fatalf("the spec Issue needs its Landed summary and closure: %+v", f.remote())
	}
}

// Splitting a single-task change during build is a Tasks amendment that
// plans again from the first card; the derived task's receipts retire.
func TestAmendTasksReplansASingleTaskChange(t *testing.T) {
	root := chdirTemp(t)
	initMulixRoot(t, root)
	s := setupIssueQualityCLI(t, root, "solo", flow.PhaseTasks)
	cards, err := filepath.Glob(filepath.Join(root, filepath.FromSlash(s.TasksDir), "*.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, card := range cards {
		if err := os.Remove(card); err != nil {
			t.Fatal(err)
		}
	}
	s.ExecutionMethod, s.DesignTrack, s.SpecApproved = "", flow.TrackBounded, true
	saveStateForTest(t, root, s)
	qualityCommand(t, "state", "transition", "tasks-complete", "--single-task")
	writeSingleTaskBuild(t, root, s)

	rejectDeliveryCommand(t, "no task order to revise", "amend", "tasks", "--reason", "split the work", "--task-order", "1,new", "--dry-run")
	if out := qualityCommand(t, "amend", "tasks", "--reason", "split the work", "--dry-run"); !strings.Contains(out, "Replan: the spec was the one task") {
		t.Fatalf("the preview should say the plan is made again:\n%s", out)
	}
	confirmAmendment(t, "tasks", "--reason", "split the work")
	got, err := state.Load(root, s.Change)
	if err != nil || got.Phase != flow.PhaseTasks || got.SingleTask || len(got.QualityRuns) != 0 {
		t.Fatalf("the amendment should return to tasks without the single task or its receipts: %+v %v", got, err)
	}

	qualityCLIFile(t, root, s.TasksDir+"/01-value.md", issueTaskText(1, "Implement Value", "code", "TestValue"))
	qualityCLIFile(t, root, s.TasksDir+"/02-existing.md", issueTaskText(2, "Check Existing", "verification", "TestExisting"))
	qualityCommand(t, "state", "transition", "tasks-complete")
	if got, err = state.Load(root, s.Change); err != nil || got.Phase != flow.PhaseBuild || got.SingleTask || len(got.ApprovedInputs.Tasks) != 2 {
		t.Fatalf("the new plan should be approved with its two cards: %+v %v", got, err)
	}
	if out := qualityCommand(t, "_task-input", "2", "--plan-path", s.TasksDir); !strings.Contains(out, "# value: Check Existing") {
		t.Fatalf("Task 2 should read its own card:\n%s", out)
	}
}

// Only a bounded change without a task plan can make its spec the task, and
// state never records one with a task order or a task Issue.
func TestSingleTaskNeedsABoundedChangeWithoutAPlan(t *testing.T) {
	bounded := func() flow.State {
		s := flow.New("solo", "")
		s.Phase, s.ArtifactLayout, s.DesignTrack = flow.PhaseTasks, flow.RuntimeIssuesLayout, flow.TrackBounded
		s.Tracker = &tracker.ChangeBinding{Target: tracker.Target{Kind: "markdown"}}
		return s
	}
	for _, tc := range []struct {
		name  string
		event flow.Event
		edit  func(*flow.State)
		want  string
	}{
		{"another event", flow.EventBuildComplete, func(*flow.State) {}, "only for tasks-complete"},
		{"legacy plan", flow.EventTasksComplete, func(s *flow.State) { s.ArtifactLayout, s.TasksPath = "", "docs/changes/solo/tasks.md" }, "needs a task directory"},
		{"architectural", flow.EventTasksComplete, func(s *flow.State) { s.DesignTrack = flow.TrackArchitectural }, "the architectural track writes its task cards"},
		{"task Issue", flow.EventTasksComplete, func(s *flow.State) { s.Tracker.Issues = map[int]tracker.IssueBinding{0: {}, 1: {}} }, "already has a task plan"},
		{"approved cards", flow.EventTasksComplete, func(s *flow.State) {
			s.ApprovedInputs = &quality.AmendmentInputs{Tasks: []quality.TaskInput{{Number: 1}}}
		}, "already has a task plan"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := bounded()
			tc.edit(&s)
			if err := planSingleTask(&s, tc.event); err == nil || !strings.Contains(err.Error(), tc.want) || s.SingleTask {
				t.Fatalf("want %q, got %v (single_task %v)", tc.want, err, s.SingleTask)
			}
		})
	}

	root := chdirTemp(t)
	initMulixRoot(t, root)
	s := setupIssueQualityCLI(t, root, "solo", flow.PhaseBuild)
	s.SingleTask, s.DesignTrack = true, flow.TrackArchitectural
	err := state.Save(root, s)
	if err == nil || !strings.Contains(err.Error(), "single_task needs a bounded") {
		t.Fatalf("an architectural single task must not be saved: %v", err)
	}
}
