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
)

const lightSpec = "# Spec: value returns two\n\n## Problem Statement\n\nCallers cannot get two.\n\n## Acceptance criteria\n\n- **AC-001** Value returns exactly two.\n\n## Testing Decisions\n\n- **Value seam**: the public function.\n\n## Assumptions\n\n- **Classification**: light; one function, one task, one criterion.\n"

const lightFailingTests = `package fixture
import "testing"
func TestValue(t *testing.T) { if Value()!=2 { t.Fatal("Value must equal two") } }
func TestFinal(t *testing.T) { if Value()+1!=3 { t.Fatal("Composed result must be three") } }
`

// lightChange is a new change in an autonomous GitHub project, in specify,
// with its light spec written and nothing built.
type lightChange struct {
	trackerFixture
	commit func(message string)
}

func newLightChange(t *testing.T, policy string) lightChange {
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
	qualityCLIFile(t, root, f.s.SpecPath, lightSpec)
	return lightChange{f, commit}
}

// build delivers the change's one criterion test-first, taking no receipt.
func (c lightChange) build() {
	c.t.Helper()
	qualityCLIFile(c.t, c.root, "value_test.go", lightFailingTests)
	qualityCLIFile(c.t, c.root, "value.go", "package fixture\nfunc Value() int { return 2 }\n")
	c.commit("value returns two")
}

// pull sets what the fake forge answers for PR 5 at head.
func (c lightChange) pull(status, mergedAt string) {
	c.t.Helper()
	head := deliveryGit(c.t, c.root, "rev-parse", "HEAD")
	qualityCLIFile(c.t, c.fake, "pull.json", fmt.Sprintf(`{"id":700,"number":5,"state":%q,"merged":%t,"merged_at":%s,"merge_commit_sha":%q,"head":{"sha":%q},"base":{"ref":"main","repo":{"id":42,"full_name":"team/project"}}}`, status, mergedAt != "null", mergedAt, head, head))
}

// toMerged reviews the change with the deferred findings, verifies it once
// and has its PR merged.
func (c lightChange) toMerged(deferred string) {
	t := c.t
	t.Helper()
	qualityCommand(t, "state", "transition", "light-ready")
	c.build()
	qualityCommand(t, "state", "transition", "build-complete")
	qualityCLIFile(t, c.root, c.s.ReportPath, "# Delivery review\n\n"+issueAcceptanceMap+"\n"+strings.Replace(fixtureReview, "blocking: []\n", "blocking: []\n"+deferred, 1))
	qualityCommand(t, "review")
	qualityCommand(t, "verify")
	qualityCommand(t, "state", "transition", "verify-pass")
	recordDeliveryTarget(t, "github", "main", "--host", "tracker.example.test", "--project", "team/project")
	c.commit("the change's record")
	qualityCommand(t, "integration", "prepare")
	c.pull("open", "null")
	qualityCommand(t, "integration", "link", "5")
	c.pull("closed", `"2026-12-21T03:00:00Z"`)
}

// A light change goes from its short spec to archive with no confirmation, no
// Issue and no task receipt. What it keeps are the floors: a passing mapped
// test per criterion, an independent review and a merge by a human.
func TestLightChangeDeliversWithoutReceiptsOrIssues(t *testing.T) {
	c := newLightChange(t, issueTaskPolicy)
	qualityCommand(t, "state", "transition", "light-ready")
	s := c.load()
	if s.Phase != flow.PhaseBuild || !s.Light() || s.SpecApproved || s.ApprovedInputs == nil || s.ApprovedInputs.Spec.Path != s.SpecPath {
		t.Fatalf("light-ready should reach build and record the spec it read: %+v", s)
	}
	show := qualityCommand(t, "state", "show")
	for _, want := range []string{"design:        track=light", "light:         true (the spec is the whole plan", "execution:     inline (default for the light track)"} {
		if !strings.Contains(show, want) {
			t.Errorf("state show lacks %q:\n%s", want, show)
		}
	}
	handoff := qualityCommand(t, "handoff")
	if v := readHandoffFixture(t); !v.Light || len(v.Tasks) != 0 || v.Plan != "" || len(v.Blockers) != 0 || !strings.Contains(v.Next, "test-first with the project's own test commands") {
		t.Errorf("a light change's handoff lists no task work: %+v\n%s", v, handoff)
	}
	rejectDeliveryCommand(t, "a light change publishes no Issue", "tracker", "publish", "spec", "--dry-run")
	rejectDeliveryCommand(t, "light-ready records the light track", "state", "set", "design_track", "light")
	rejectDeliveryCommand(t, "moves up through mulix amend specify", "state", "set", "design_track", "bounded")

	qualityCLIFile(t, c.root, "value_test.go", lightFailingTests)
	qualityCommand(t, "state", "transition", "build-complete")
	rejectDeliveryCommand(t, "verification-evidence-current", "state", "transition", "verify-pass")

	// A criterion without a passing mapped test fails the final run.
	qualityCLIFile(t, c.root, s.ReportPath, "# Delivery review\n\n"+issueAcceptanceMap)
	rejectDeliveryCommand(t, "suite unit failed", "verify")
	qualityCommand(t, "state", "transition", "verify-fail")
	c.build()
	qualityCommand(t, "state", "transition", "build-complete")
	qualityCLIFile(t, c.root, s.ReportPath, "# Delivery review\n\n## Acceptance mapping\n\n")
	rejectDeliveryCommand(t, "acceptance criteria without a mapped test: AC-001", "verify")

	// A green run alone is not enough: the review is still required.
	qualityCLIFile(t, c.root, s.ReportPath, "# Delivery review\n\n"+issueAcceptanceMap+"\n"+fixtureReview)
	if out := qualityCommand(t, "verify"); !strings.Contains(out, "- AC-001: pass (`unit` `fixture#TestValue`)\n") || strings.Contains(out, "not registered") {
		t.Fatalf("a light change's tests need no registration mark:\n%s", out)
	}
	rejectDeliveryCommand(t, "review-approval-current", "state", "transition", "verify-pass")
	qualityCommand(t, "review")
	qualityCommand(t, "state", "transition", "verify-pass")

	recordDeliveryTarget(t, "github", "main", "--host", "tracker.example.test", "--project", "team/project")
	c.commit("the change's record")
	if out := qualityCommand(t, "integration", "prepare"); strings.Contains(out, "Closes") {
		t.Fatalf("a light change has no Issue to close:\n%s", out)
	}
	c.pull("open", "null")
	qualityCommand(t, "integration", "link", "5")
	rejectDeliveryCommand(t, "not verifiably merged", "state", "transition", "archived")
	c.pull("closed", `"2026-12-21T03:00:00Z"`)
	qualityCommand(t, "state", "transition", "archived")
	closeAll := []string{"close", "all", "--change", s.Change, "--dry-run"}
	if out := c.success(closeAll...); !strings.Contains(out, "Nothing to write: a light change has no Issue to close, and its review deferred no findings.") {
		t.Fatalf("close all:\n%s", out)
	}
	if !c.load().Archived || len(c.remote()) != 0 {
		t.Fatalf("a light change should archive without an Issue: %+v", c.remote())
	}
}

// An autonomous light change with no product question waits for the human only
// to push and open the PR, and to merge it (AC-016). The walk runs the
// commands the skills' light path prescribes, in their order, and counts them.
func TestLightAutonomousChangeWaitsForTheHumanTwice(t *testing.T) {
	c := newLightChange(t, issueTaskPolicy)
	root := c.root
	var calls, stops []string
	mulix := func(args ...string) string {
		t.Helper()
		calls = append(calls, strings.Join(args, " "))
		return qualityCommand(t, args...)
	}
	human := func(stop string) { stops = append(stops, stop) }

	// Specify wrote the short spec; it leaves for build at once.
	if show := mulix("state", "show"); !strings.Contains(show, "autonomous:    true") {
		t.Fatalf("a GitHub project's new change should be autonomous:\n%s", show)
	}
	mulix("state", "transition", "light-ready")

	// Build: tdd with the project's own test command.
	mulix("handoff")
	c.build()
	mulix("state", "transition", "build-complete")

	// Verify: map, review, run once.
	mulix("handoff")
	qualityCLIFile(t, root, c.s.ReportPath, "# Delivery review\n\n"+issueAcceptanceMap+"\n"+fixtureReview)
	mulix("review")
	mulix("verify")
	mulix("state", "transition", "verify-pass")

	// Archive: one question covers the target, the push and the PR.
	target := []string{"integration", "target", "github", "main", "--host", "tracker.example.test", "--project", "team/project"}
	preview := mulix(append(target, "--dry-run")...)
	human("push and open the PR")
	mulix(append(target, "--expect", flowToken.FindStringSubmatch(preview)[1])...)
	c.commit("the change's record")
	mulix("integration", "prepare")
	c.pull("open", "null")
	mulix("integration", "link", "5")
	human("merge the PR")
	c.pull("closed", `"2026-12-21T03:00:00Z"`)
	mulix("state", "transition", "archived")
	mulix("tracker", "close", "all", "--change", c.s.Change, "--dry-run")

	if want := []string{"push and open the PR", "merge the PR"}; !slices.Equal(stops, want) {
		t.Errorf("human stops = %q, want %q", stops, want)
	}
	if n := len(slices.DeleteFunc(slices.Clone(calls), func(call string) bool { return call != "verify" })); n != 1 {
		t.Errorf("the walk ran mulix verify %d times, want once", n)
	}
	for _, call := range calls {
		for _, dropped := range []string{"tracker publish", "state set", "test run", "verify --named"} {
			if strings.HasPrefix(call, dropped) {
				t.Errorf("a light change should not need %q", call)
			}
		}
	}
	if !c.load().Archived || len(c.remote()) != 0 {
		t.Errorf("the change should archive without an Issue: %+v", c.remote())
	}
	t.Logf("AC-016 walk: %d human stops, %d mulix calls", len(stops), len(calls))
}

// Only a small change nothing has classified yet leaves specify as light, and
// a refusal names the reason and the exits that remain. --force can't skip it.
func TestLightReadyRefusesAChangeThatIsNotSmall(t *testing.T) {
	c := newLightChange(t, issueTaskPolicy)
	var many strings.Builder
	for i := range quality.MaxLightCriteria + 1 {
		fmt.Fprintf(&many, "- **AC-%03d** Value returns exactly two.\n", i+1)
	}
	before := c.stateBytes()
	refused := func(want, spec string) {
		t.Helper()
		if spec == "" {
			if err := os.Remove(filepath.Join(c.root, filepath.FromSlash(c.s.SpecPath))); err != nil {
				t.Fatal(err)
			}
		} else {
			qualityCLIFile(t, c.root, c.s.SpecPath, spec)
		}
		for _, args := range [][]string{{"state", "transition", "light-ready"}, {"state", "transition", "light-ready", "--force", "--reason", "it is small"}} {
			rejectDeliveryCommand(t, want, args...)
		}
	}
	refused("at most 5 acceptance criteria, this spec has 6", strings.Replace(lightSpec, "- **AC-001** Value returns exactly two.\n", many.String(), 1))
	refused("without a user story", fakeTrackerSpec)
	refused("Write the spec at "+c.s.SpecPath+" first", "")
	if c.stateBytes() != before {
		t.Fatal("a refused light-ready changed the state")
	}

	// The short spec doesn't pass for the full one either: it can't be
	// published, which both other exits need.
	qualityCLIFile(t, c.root, c.s.SpecPath, lightSpec)
	rejectDeliveryCommand(t, "(US n)", "tracker", "publish", "spec", "--dry-run")
	for _, event := range []string{"design-skipped", "spec-complete"} {
		rejectDeliveryCommand(t, "spec is unpublished", "guard", event)
	}

	qualityCommand(t, "state", "set", "design_track", "bounded")
	rejectDeliveryCommand(t, "already classified bounded", "state", "transition", "light-ready")
}

// A change that outgrows the light track returns to specify and goes on as a
// bounded one: the human confirms its full spec, the behavior already written
// closes by CHECK, and what comes after takes RED and GREEN.
func TestLightChangeUpgradesWithoutRewritingItsCode(t *testing.T) {
	c := newLightChange(t, issueTaskPolicy)
	qualityCommand(t, "state", "transition", "light-ready")
	c.build()
	rejectDeliveryCommand(t, "a light change has no confirmed spec to plan from", "amend", "tasks", "--reason", "two tasks", "--dry-run")
	// The spec may already hold what broke the condition: a sixth criterion
	// stops the build, not the way out.
	var six strings.Builder
	for i := range quality.MaxLightCriteria + 1 {
		fmt.Fprintf(&six, "- **AC-%03d** Value returns exactly two.\n", i+1)
	}
	qualityCLIFile(t, c.root, c.s.SpecPath, strings.Replace(lightSpec, "- **AC-001** Value returns exactly two.\n", six.String(), 1))
	rejectDeliveryCommand(t, "at most 5 acceptance criteria, this spec has 6", "state", "transition", "build-complete")
	amend := []string{"amend", "specify", "--reason", "another caller depends on it"}
	preview := qualityCommand(t, append(amend, "--dry-run")...)
	for _, want := range []string{"Reclassify: light -> bounded or architectural", "Upgrade: write the full spec for the human to confirm"} {
		if !strings.Contains(preview, want) {
			t.Errorf("the amendment preview lacks %q:\n%s", want, preview)
		}
	}
	qualityCommand(t, append(amend, "--expect", flowToken.FindStringSubmatch(preview)[1])...)
	rejectDeliveryCommand(t, "an amended change is no longer light", "state", "transition", "light-ready")

	qualityCLIFile(t, c.root, c.s.SpecPath, fakeTrackerSpec)
	c.publishSpec()
	rejectDeliveryCommand(t, "spec-approved", "state", "transition", "design-skipped")
	qualityCommand(t, "state", "set", "spec_approved", "true")
	qualityCommand(t, "state", "transition", "design-skipped")
	c.writeTwoTasks()
	c.publishTasks()
	qualityCommand(t, "state", "transition", "tasks-complete")
	if s := c.load(); s.Light() || s.DesignTrack != flow.TrackBounded || len(s.Tracker.Issues) != 3 {
		t.Fatalf("the upgraded change should be bounded with its Issues: %+v", s)
	}
	rejectDeliveryCommand(t, "tdd-evidence-present", "state", "transition", "build-complete")

	// Task 1 was written while the change was light.
	check := issueRunArgs(1, "check", "TestValue")
	check[len(check)-1] = "delivered while the change was light"
	qualityCommand(t, check...)
	tests := strings.TrimSuffix(lightFailingTests, "\n")
	qualityCLIFile(t, c.root, "value_test.go", tests+"\nfunc TestExisting(t *testing.T) { if Twice()!=4 { t.Fatal(\"Twice must equal four\") } }\n")
	qualityCLIFile(t, c.root, "twice.go", "package fixture\nfunc Twice() int { return 0 }\n")
	qualityCommand(t, issueRunArgs(2, "red", "TestExisting")...)
	qualityCLIFile(t, c.root, "twice.go", "package fixture\nfunc Twice() int { return 2*Value() }\n")
	qualityCommand(t, issueRunArgs(2, "green", "TestExisting")...)
	qualityCLIFile(t, c.root, ".mulix/.runtime/"+c.s.Change+"/sdd/issues/progress.md", "# SDD progress — plan: "+c.s.TasksDir+"\n- Task 1: complete\n- Task 2: complete\n")
	qualityCommand(t, "state", "transition", "build-complete")
}

// The findings a light change's review deferred still become one needs-triage
// Issue, whose parent is the PR: the change has no spec Issue to name.
func TestLightChangeFilesItsDeferredFindingsUnderThePR(t *testing.T) {
	c := newLightChange(t, issueTaskPolicy)
	c.toMerged("deferred:\n  - axis: standards\n    finding: 'CONTRIBUTING.md requires a doc comment; value.go:2 has none'\n")
	qualityCommand(t, "state", "transition", "archived")
	closeAll := []string{"close", "all", "--change", c.s.Change}
	preview := c.success(append(closeAll, "--dry-run")...)
	if strings.Contains(preview, "Close ") || !strings.Contains(preview, "it has no Issue to close") {
		t.Fatalf("the timeline should only create the follow-up Issue:\n%s", preview)
	}
	c.success(append(closeAll, "--expect", trackerTestToken.FindStringSubmatch(preview)[1])...)
	issues := c.remote()
	if len(issues) != 1 || issues[0].Title != "Review follow-ups: value returns two" || len(issues[0].Labels) != 1 || issues[0].Labels[0] != TriageLabel ||
		!strings.Contains(issues[0].Body, "## Parent\n\nvalue returns two, PR #5\n") || !strings.Contains(issues[0].Body, "- **standards**: CONTRIBUTING.md requires a doc comment") {
		t.Fatalf("follow-up Issue: %+v", issues)
	}
	if out := c.success(append(closeAll, "--dry-run")...); !strings.Contains(out, fmt.Sprintf("follow-up Issue #%d already exists", issues[0].Number)) {
		t.Fatalf("a rerun should find the follow-up Issue:\n%s", out)
	}
}

// A waiver's Issue is read from the tracker project even when setup left the
// project pending: a light change publishes nothing that would verify it.
func TestLightChangeChecksAWaiversIssue(t *testing.T) {
	c := newLightChange(t, issueTaskPolicy)
	qualityCommand(t, "state", "transition", "light-ready")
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

// The light track doesn't replace the full backstop a project declares.
func TestLightChangeStillNeedsTheFullBackstop(t *testing.T) {
	policy := strings.Replace(issueTaskPolicy, "suites:\n", "base: main\nregression:\n  workflow: ci.yml\nsuites:\n", 1)
	c := newLightChange(t, policy)
	c.toMerged("")
	before := c.stateBytes()
	rejectDeliveryCommand(t, "workflow ci.yml: no run on main", "state", "transition", "archived")
	if c.stateBytes() != before {
		t.Fatal("a refused archive changed state")
	}
}
