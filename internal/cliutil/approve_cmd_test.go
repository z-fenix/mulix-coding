package cliutil

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/quality"
	"github.com/z-fenix/mulix-coding/internal/state"
)

// One command records the human's one confirmation, bound to the exact spec
// (AC-005). A changed spec ends it, --force does not replace it, and the
// confirmed text put back is confirmed still (AC-006).
func TestApproveBindsTheSpecOfASingleTask(t *testing.T) {
	root := chdirTemp(t)
	initMulixRoot(t, root)
	s := flow.New("solo", "")
	saveStateForTest(t, root, s)
	if err := state.SetActive(root, s.Change); err != nil {
		t.Fatal(err)
	}
	rejectDeliveryCommand(t, "cannot be confirmed as the change's one task yet", "approve")
	qualityCLIFile(t, root, s.SpecPath, valueSpec)
	rejectDeliveryCommand(t, filepath.FromSlash(quality.PolicyPath), "approve")
	qualityCLIFile(t, root, quality.PolicyPath, issueTaskPolicy)

	out := qualityCommand(t, "approve")
	for _, want := range []string{"(" + s.SpecPath + "), the change's one task\n", "Merging, waivers and owed suites still need the human.", "next: mulix state transition single-task\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("approve should say %q:\n%s", want, out)
		}
	}
	for _, view := range []string{qualityCommand(t, "state", "show"), qualityCommand(t, "handoff")} {
		if !strings.Contains(view, "approval:") || !strings.Contains(view, " (current)\n") {
			t.Errorf("the confirmation is not shown:\n%s", view)
		}
	}
	spec := trackerRead(t, filepath.Join(root, s.SpecPath))
	qualityCLIFile(t, root, s.SpecPath, strings.Replace(spec, "exactly two", "exactly three", 1))
	if show := qualityCommand(t, "state", "show"); !strings.Contains(show, "(no longer holds; changed since: "+s.SpecPath+")") {
		t.Errorf("state show should name what changed:\n%s", show)
	}
	before := trackerRead(t, state.PathFor(root, s.Change))
	for _, args := range [][]string{nil, {"--force", "--reason", "the human will agree"}} {
		rejectDeliveryCommand(t, "run mulix approve again", append([]string{"state", "transition", "single-task"}, args...)...)
	}
	if trackerRead(t, state.PathFor(root, s.Change)) != before {
		t.Fatal("a refused transition changed the state")
	}
	qualityCLIFile(t, root, s.SpecPath, spec)
	qualityCommand(t, "state", "transition", "single-task")
	rejectDeliveryCommand(t, "before build, not in build", "approve")
}

// With several tasks the confirmation covers the spec and every card, and a
// plan that could not start build cannot be confirmed.
func TestApproveBindsTheSpecAndEveryCard(t *testing.T) {
	root := chdirTemp(t)
	initMulixRoot(t, root)
	s := setupIssueQualityCLI(t, root, "issue", flow.PhaseTasks)
	s.Approval = nil
	saveStateForTest(t, root, s)
	first, second := s.TasksDir+"/01-value.md", s.TasksDir+"/02-existing.md"
	qualityCLIFile(t, root, first, issueTaskText(1, "Implement Value", "code", "TestValue", "Check Existing"))
	qualityCLIFile(t, root, second, issueTaskText(2, "Check Existing", "verification", "TestExisting", "Implement Value"))
	rejectDeliveryCommand(t, "wait for each other", "approve")
	qualityCLIFile(t, root, first, issueTaskText(1, "Implement Value", "code", "TestValue"))
	rejectDeliveryCommand(t, "the human has not confirmed this delivery", "state", "transition", "tasks-complete")

	out := qualityCommand(t, "approve")
	if !strings.Contains(out, "  spec: "+s.SpecPath+"\n  Task 1: value: Implement Value\n  Task 2: value: Check Existing, blocked by Task 1\n") ||
		!strings.Contains(out, "next: mulix state transition tasks-complete\n") {
		t.Errorf("approve should list what was confirmed and the next step:\n%s", out)
	}
	for _, rel := range []string{s.SpecPath, second} {
		text := trackerRead(t, filepath.Join(root, rel))
		qualityCLIFile(t, root, rel, text+"\n")
		rejectDeliveryCommand(t, "changed since the human confirmed this delivery: "+rel, "state", "transition", "tasks-complete", "--force", "--reason", "a small edit")
		qualityCLIFile(t, root, rel, text)
	}
	qualityCommand(t, "state", "transition", "tasks-complete")

	// The confirmed texts hold until the change verifies: verify-pass checks
	// them again.
	buildValue(t, root)
	finishTask(t, root, 2)
	qualityCommand(t, "state", "transition", "build-complete")
	qualityCLIFile(t, root, s.ReportPath, approvedReport)
	qualityCommand(t, "verify")
	recordFixtureReview(t)
	card := trackerRead(t, filepath.Join(root, second))
	qualityCLIFile(t, root, second, addTaskNote(card, "And one more promise."))
	rejectDeliveryCommand(t, "amend the change with mulix amend", "state", "transition", "verify-pass", "--force", "--reason", "a small edit")
	qualityCLIFile(t, root, second, card)
	qualityCommand(t, "state", "transition", "verify-pass")
}

// Where the change goes follows from its tracker: the branch the quality
// policy compares with, or else the project's default branch. A local tracker
// names no project, so the human chooses.
func TestTrackerNamesTheIntegrationTarget(t *testing.T) {
	for _, kind := range []string{"github", "gitlab"} {
		t.Run(kind, func(t *testing.T) {
			f := newTrackerFixtureFor(t, kind)
			deliveryGit(t, f.root, "init", "-q", "-b", "main")
			deliveryGit(t, f.root, "remote", "add", "origin", f.fake)
			for base, want := range map[string]string{"": "main", "develop": "develop", "origin/release/2": "release/2"} {
				policy := issueTaskPolicy
				if base != "" {
					policy = strings.Replace(policy, "suites:\n", "base: "+base+"\nsuites:\n", 1)
				}
				qualityCLIFile(t, f.root, quality.PolicyPath, policy)
				target, err := trackerTarget(t.Context(), f.root, f.load())
				if err != nil || target.Kind != kind || target.BaseRef != "refs/heads/"+want || target.Forge == nil || target.Forge.Project != "team/project" {
					t.Errorf("policy base %q: %+v %v, want %s", base, target, err, want)
				}
			}
		})
	}
	deliveryInArchive(t)
	rejectDeliveryCommand(t, "mulix integration target local BASE", "integration", "prepare")
	rejectDeliveryCommand(t, "run mulix integration prepare first", "integration", "link", "5")
}
