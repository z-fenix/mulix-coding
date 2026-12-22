package cliutil

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/quality"
	"github.com/z-fenix/mulix-coding/internal/state"
	"github.com/z-fenix/mulix-coding/internal/tracker"
)

const (
	legacyFails  = `{"name":"old#Calendar","status":"fail"}`
	legacyPasses = `{"name":"old#Calendar","status":"pass"}`
)

// legacySuite is a policy whose legacy suite prints what the test prepares:
// in the change through change, in the base checkout through base.
func legacySuite(t *testing.T, checkout string) (policy string, change, base func(lines ...string)) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("Git is required for a checkout of the base commit")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "legacy.out")
	t.Setenv("MULIX_FIXTURE_WEB", out)
	t.Setenv("MULIX_FIXTURE_BASE", checkout)
	print := func(path string) func(lines ...string) {
		return func(lines ...string) {
			t.Helper()
			if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	policy = strings.Replace(issueTaskPolicy, "suites:\n", "base: main\nsuites:\n", 1)
	policy = policy[:strings.Index(policy, "  - id: final\n")] +
		fmt.Sprintf("  - id: legacy\n    command: [%q, '-test.run=^TestScopedSuiteProcess$', --, web-suite]\n    cwd: .\n    format: json\n    timeout_seconds: 60\n", exe)
	return policy, print(out), print(out + ".base")
}

// reviewedForgeChange is a change on a GitHub tracker under policy, in
// verify with its review recorded, on a branch off main. Main holds one commit
// and a worktree of it, checkout.
func reviewedForgeChange(t *testing.T, policy, checkout string) (f trackerFixture, commit func(message string)) {
	t.Helper()
	return reviewedForgeChangeIn(t, policy, checkout, "")
}

// reviewedForgeChangeIn makes the change in a worktree of its own, which
// becomes the fixture's root, if linked says so.
func reviewedForgeChangeIn(t *testing.T, policy, checkout, linked string) (f trackerFixture, commit func(message string)) {
	t.Helper()
	f = fakeTrackerProject(t)
	root := f.root
	qualityCLIFile(t, root, "go.mod", "module fixture\n\ngo 1.27.0\n")
	qualityCLIFile(t, root, "value.go", "package fixture\nfunc Value() int { return 0 }\n")
	qualityCLIFile(t, root, "value_test.go", "package fixture\nimport \"testing\"\nfunc TestValue(t *testing.T) { if Value()!=2 { t.Fatal(\"Value must equal two\") } }\n")
	deliveryGit(t, root, "init", "-q", "-b", "main")
	deliveryGit(t, root, "config", "core.autocrlf", "false")
	qualityCLIFile(t, root, ".git/info/exclude", "/.mulix/active\n")
	commit = func(message string) {
		t.Helper()
		deliveryGit(t, root, "add", "-A")
		deliveryGit(t, root, "commit", "-q", "--allow-empty", "-m", message)
	}
	qualityCommand(t, "_setup", "--host", "claude", "--tracker", "github", "--hostname", "tracker.example.test", "--project", "team/project")
	qualityCLIFile(t, root, quality.PolicyPath, policy)
	commit("base")
	if linked == "submodule" {
		asSubmodule(t, root)
	}
	deliveryGit(t, root, "worktree", "add", "-q", "--detach", checkout)
	if linked != "" {
		tree := filepath.Join(t.TempDir(), "tree")
		deliveryGit(t, root, "worktree", "add", "-q", "--detach", tree)
		if err := os.Chdir(tree); err != nil {
			t.Fatal(err)
		}
		f.root, root = tree, tree
	}

	qualityCommand(t, "new", "Deliver value", "--global")
	id, err := state.Active(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("MULIX_TRACKER_WORKFLOW_CHANGE", id)
	f.s.Change = id
	f.s = f.load()
	qualityCLIFile(t, root, f.s.SpecPath, fakeTrackerSpec)
	qualityCommand(t, "approve")
	qualityCommand(t, "state", "transition", "single-task")
	rejectDeliveryCommand(t, "belong to an active verify phase", "baseline", "run", "--checkout", checkout)
	rejectDeliveryCommand(t, "the full backstop runs once the change merged", "regression", "run", "--checkout", checkout)
	buildValue(t, root)
	commit("the finished task's record")
	qualityCommand(t, "state", "transition", "build-complete")
	qualityCLIFile(t, root, f.s.ReportPath, "# Delivery review\n\n"+issueAcceptanceMap+"\n"+fixtureReview)
	qualityCommand(t, "review")
	return f, commit
}

// A failure the base has too, waived by a human with an open tracking Issue,
// gets the change through verify-pass, the PR and archive, and every record
// on the way names it (AC-009, AC-010, AC-012).
func TestWaivedBaselineFailureReachesArchive(t *testing.T) {
	checkout := filepath.Join(t.TempDir(), "base")
	policy, change, base := legacySuite(t, checkout)
	f, commit := reviewedForgeChange(t, policy, checkout)
	root := f.root
	baseCommit := deliveryGit(t, root, "rev-parse", "main")
	reportText := func() string { return trackerRead(t, filepath.Join(root, f.s.ReportPath)) }

	waive := func(issue string) []string {
		return []string{"baseline", "waive", "--test", "legacy:old#Calendar", "--issue", issue, "--reason", "fails on main since the calendar change"}
	}
	change(legacyFails, `{"name":"old#Fine","status":"pass"}`)
	rejectDeliveryCommand(t, "suite legacy failed (exit 1)", "verify")
	rejectDeliveryCommand(t, "verification", "state", "transition", "verify-pass")
	rejectDeliveryCommand(t, "has no baseline record", waive("77")...)

	// On the base it passes first: nothing to waive. Repeated, it fails too.
	base(legacyPasses)
	rejectDeliveryCommand(t, "--checkout DIR", "baseline", "run")
	if out := qualityCommand(t, "baseline", "run", "--checkout", checkout); !strings.Contains(out, "- `legacy` `old#Calendar`: failed 0 of 1 run(s) on base "+baseCommit+"; cannot be waived: it failed 0 of 1") || strings.Contains(out, "Show this to the human") {
		t.Fatalf("a test that passes on the base was offered for a waiver:\n%s", out)
	}
	rejectDeliveryCommand(t, "it failed 0 of 1 run(s) on base", waive("77")...)
	base(legacyFails)
	seen := "`legacy` `old#Calendar`: failed 2 of 3 run(s) on base " + baseCommit
	if out := qualityCommand(t, "baseline", "run", "--checkout", checkout, "--repeat", "2"); !strings.Contains(out, "- "+seen+"\n") || !strings.Contains(out, "Show this to the human") || strings.Contains(out, "old#Fine") {
		t.Fatalf("the baseline run did not report the old failure:\n%s", out)
	}
	if status := deliveryGit(t, checkout, "status", "--porcelain"); status != "" {
		t.Fatalf("the baseline run changed the checkout: %s", status)
	}

	// The change's own tests and half-made decisions.
	for _, tc := range []struct{ want, test, issue, reason string }{
		{"mapped to AC-001", "unit:fixture#TestValue", "77", "known"},
		{"needs --issue", "legacy:old#Calendar", "", "known"},
		{"must be an Issue number", "legacy:old#Calendar", "soon", "known"},
		{"needs --reason", "legacy:old#Calendar", "77", ""},
	} {
		rejectDeliveryCommand(t, tc.want, "baseline", "waive", "--test", tc.test, "--issue", tc.issue, "--reason", tc.reason)
	}
	if s := f.load(); len(s.BaselineWaivers) != 0 {
		t.Fatalf("a refused waiver was recorded: %+v", s.BaselineWaivers)
	}

	// The Issue is checked where the result is accepted: by verify-pass, also
	// when forced. A missing or closed one does not let the failure through.
	qualityCommand(t, waive("77")...)
	out := qualityCommand(t, "verify")
	if !strings.Contains(out, "- Suite legacy: exit 1; passed 1, failed 1, skipped 0; failures waived; took ") || !strings.Contains(out, "s (reused from run ") {
		t.Fatalf("the run hides its failure:\n%s", out)
	}
	blocked := func(want string, command ...string) {
		t.Helper()
		before := f.stateBytes()
		rejectDeliveryCommand(t, want, command...)
		if f.stateBytes() != before {
			t.Fatalf("%v changed state", command)
		}
	}
	blocked("cannot read Issue #77", "state", "transition", "verify-pass")
	blocked("cannot read Issue #77", "state", "transition", "verify-pass", "--force", "--reason", "hurry")
	blocked("cannot read Issue #77", "guard", "verify-pass")
	old := fakeHostedIssue{ID: 977, Number: 77, NodeID: "I_old", Repo: fakeTrackerRepoURL, Title: "Calendar test fails", Body: "It fails on main.", Status: "closed"}
	f.setRemote(append(f.remote(), old))
	blocked("Issue #77 is closed", "state", "transition", "verify-pass")
	issues := f.remote()
	issues[len(issues)-1].Status = "open"
	f.setRemote(issues)
	qualityCommand(t, "guard", "verify-pass")

	// A waiver recorded again needs a run on it.
	qualityCommand(t, waive("#77")...)
	blocked("no longer holds", "state", "transition", "verify-pass")
	qualityCommand(t, "verify")
	qualityCommand(t, "state", "transition", "verify-pass")
	if s := f.load(); s.Phase != flow.PhaseArchive || s.BaselineWaivers[0].IssueOpenAt.IsZero() {
		t.Fatalf("verify-pass did not record the open Issue: %+v", s.BaselineWaivers)
	}

	const reason = "; Issue #77; fails on main since the calendar change"
	if report := reportText(); !strings.Contains(report, "- Waived failures: 1; not every test passed") || !strings.Contains(report, "  - "+seen+reason+"\n") {
		t.Fatalf("the report does not list the waiver:\n%s", report)
	}
	if show := qualityCommand(t, "state", "show"); !strings.Contains(show, "verify_result: pass with 1 waived failure(s) (failures: 0)\nbaseline_waivers: 1\n  - "+seen+reason+" (used by final run ") {
		t.Fatalf("state show does not list the waiver:\n%s", show)
	}
	rejectDeliveryCommand(t, "has no baseline record", waive("77")...)
	rejectDeliveryCommand(t, "needs the change's merge result: archive requires a candidate", "baseline", "run", "--checkout", checkout)

	// The PR and archive work as usual, also once the old failure's Issue is
	// closed.
	issues[len(issues)-1].Status = "closed"
	f.setRemote(issues)
	recordDeliveryTarget(t, "github", "main", "--host", "tracker.example.test", "--project", "team/project")
	commit("the change's record")
	qualityCommand(t, "integration", "prepare")
	head := deliveryGit(t, root, "rev-parse", "HEAD")
	pull := func(status string, merged bool, mergedAt string) {
		qualityCLIFile(t, f.fake, "pull.json", fmt.Sprintf(`{"id":700,"number":5,"state":%q,"merged":%t,"merged_at":%s,"merge_commit_sha":%q,"head":{"sha":%q},"base":{"ref":"main","repo":{"id":42,"full_name":"team/project"}}}`, status, merged, mergedAt, head, head))
	}
	pull("open", false, "null")
	qualityCommand(t, "integration", "link", "5")
	pull("closed", true, `"2026-12-20T03:00:00Z"`)
	qualityCommand(t, "state", "transition", "archived")
	if !f.load().Archived {
		t.Fatal("the change did not archive")
	}
}

// waiverInVerify is a local change in verify whose final run failed on a test
// that fails on its base too.
func waiverInVerify(t *testing.T) (root string, s flow.State, checkout string, base func(lines ...string)) {
	t.Helper()
	checkout = filepath.Join(t.TempDir(), "base")
	policy, change, base := legacySuite(t, checkout)
	root, s = nativeVerifyFixture(t, policy, func(root string) {
		deliveryGit(t, root, "init", "-q", "-b", "main")
		deliveryGit(t, root, "config", "core.autocrlf", "false")
		deliveryGit(t, root, "add", "--", "go.mod", "value.go", "value_test.go", quality.PolicyPath)
		deliveryGit(t, root, "commit", "-qm", "base")
		deliveryGit(t, root, "worktree", "add", "-q", "--detach", checkout)
		deliveryGit(t, root, "switch", "-qc", "change")
	})
	change(legacyFails)
	base(legacyFails)
	qualityCLIFile(t, root, s.ReportPath, issueAcceptanceMap+"\n"+fixtureReview)
	rejectDeliveryCommand(t, "suite legacy failed", "verify")
	return root, s, checkout, base
}

// A local change tracks the failure in a project file, and an amendment
// voids its waivers.
func TestLocalWaiverNeedsItsFileAndEndsWithAnAmendment(t *testing.T) {
	root, s, checkout, base := waiverInVerify(t)
	load := func() flow.State {
		t.Helper()
		loaded, err := state.Load(root, s.Change)
		if err != nil {
			t.Fatal(err)
		}
		return loaded
	}
	base("not a result")
	rejectDeliveryCommand(t, "suite legacy gave no usable result in 1 of 1 run(s)", "baseline", "run", "--checkout", checkout)
	if got := load(); len(got.BaselineResults) != 0 {
		t.Fatalf("an unusable run was recorded: %+v", got.BaselineResults)
	}
	base(legacyFails)
	rejectDeliveryCommand(t, "not at the change's base commit", "baseline", "run", "--checkout", unrelatedCommit(t, root))
	qualityCommand(t, "baseline", "run", "--checkout", checkout)
	waive := []string{"baseline", "waive", "--test", "legacy:old#Calendar", "--issue", "docs/calendar.md", "--reason", "known"}
	rejectDeliveryCommand(t, "names a project file that describes the failure", waive...)
	qualityCLIFile(t, root, "docs/calendar.md", "\n")
	rejectDeliveryCommand(t, "docs/calendar.md is empty", waive...)
	qualityCLIFile(t, root, "docs/calendar.md", "# The calendar test fails\n")
	qualityCommand(t, waive...)
	qualityCommand(t, "verify")
	recordFixtureReview(t)

	if out := qualityCommand(t, "amend", "tasks", "--reason", "split the work", "--dry-run"); !strings.Contains(out, "Void: 1 baseline waiver(s)") {
		t.Fatalf("the amendment preview hides the waivers it voids:\n%s", out)
	}
	before := load()
	qualityCommand(t, "state", "transition", "verify-pass")
	if got := load(); got.Phase != flow.PhaseArchive || got.BaselineWaivers[0].IssueOpenAt.IsZero() {
		t.Fatalf("verify-pass with a local waiver: %s, %+v", got.Phase, got.BaselineWaivers)
	}
	saveStateForTest(t, root, before)
	confirmAmendment(t, "tasks", "--reason", "split the work")
	if got := load(); len(got.BaselineWaivers) != 0 || got.Phase != flow.PhaseTasks {
		t.Fatalf("the amendment kept the waiver: %+v", got.BaselineWaivers)
	}
}

// unrelatedCommit is a worktree of the repository at another commit.
func unrelatedCommit(t *testing.T, root string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "other")
	deliveryGit(t, root, "worktree", "add", "-q", "--detach", dir)
	deliveryGit(t, dir, "commit", "-q", "--allow-empty", "-m", "later")
	return dir
}

// verify-pass asks once about each Issue. A waiver the final run did not use
// does not stop it, but counts in archive only if its Issue was open, so no
// failure reaches a PR on an Issue nobody checked.
func TestVerifyPassConfirmsWaiverIssues(t *testing.T) {
	f := newTrackerFixture(t)
	s := f.load()
	s.Tracker.Target.ProjectID = "42"
	waiver := func(test, issue string) quality.BaselineWaiver {
		return quality.BaselineWaiver{Baseline: quality.BaselineResult{Suite: "legacy", Test: test}, Issue: issue, Reason: "known"}
	}
	s.BaselineWaivers = []quality.BaselineWaiver{waiver("old#Calendar", "77"), waiver("old#Clock", "77"), waiver("old#Flaky", "78")}
	s.FinalRun = &quality.RunRecord{ID: "final", Success: true, Waivers: s.BaselineWaivers,
		Suites: []quality.SuiteResult{{ID: "legacy", ExitCode: 1, Failed: 1, Passed: 2, Tests: []quality.TestResult{
			{Name: "old#Calendar", Status: "fail"}, {Name: "old#Clock", Status: "pass"}, {Name: "old#Flaky", Status: "pass"}}}}}
	confirm := func(event flow.Event) error { return confirmWaiverIssues(t.Context(), f.root, &s, event) }
	if err := confirm(flow.EventArchived); err != nil || f.calls("calls") != "" {
		t.Fatalf("archived asked for an Issue: %v", err)
	}
	if err := confirm(flow.EventVerifyPass); err == nil || !strings.Contains(err.Error(), "cannot read Issue #77") || !strings.Contains(err.Error(), "retry if the tracker was out of reach") {
		t.Fatalf("a used waiver without its Issue passed: %v", err)
	}
	issue := fakeHostedIssue{ID: 977, Number: 77, NodeID: "I_old", Repo: fakeTrackerRepoURL, Title: "Old", Body: "Old.", Status: "open"}
	f.setRemote([]fakeHostedIssue{issue})
	recorded, before := s.BaselineWaivers, strings.Count(f.calls("calls"), "issues/77 ")
	if err := confirm(flow.EventVerifyPass); err != nil || !recorded[0].IssueOpenAt.IsZero() {
		t.Fatalf("an unused waiver without an Issue stopped verify-pass: %v", err)
	}
	if got := strings.Count(f.calls("calls"), "issues/77 ") - before; got != 1 {
		t.Fatalf("Issue #77 was read %d times", got)
	}
	if got := s.QualityProject(f.root).Waivers; len(got) != 3 {
		t.Fatalf("verify counts %d waivers", len(got))
	}
	s.Phase = flow.PhaseArchive
	if got := s.QualityProject(f.root).Waivers; len(got) != 2 || got[0].Issue != "77" || got[1].Issue != "77" || len(s.BaselineWaivers) != 3 {
		t.Fatalf("archive counts a waiver whose Issue was not open: %+v", got)
	}
	// Each verify-pass asks anew.
	issue.Status = "closed"
	f.setRemote([]fakeHostedIssue{issue})
	if err := confirm(flow.EventVerifyPass); err == nil || !strings.Contains(err.Error(), "Issue #77 is closed; reopen it") {
		t.Fatalf("verify-pass trusted an earlier confirmation: %v", err)
	}
}

func TestTrackingIssueForms(t *testing.T) {
	root := t.TempDir()
	qualityCLIFile(t, root, "docs/calendar.md", "Fails on main.\n")
	remote := flow.State{Tracker: &tracker.ChangeBinding{Target: tracker.Target{Kind: "github"}, Issues: map[int]tracker.IssueBinding{0: {Number: "11"}, 2: {Number: "12"}}}}
	for _, tc := range []struct {
		s                 flow.State
		issue, want, fail string
	}{
		{remote, " #77 ", "77", ""},
		{remote, "77", "77", ""},
		{remote, "077", "", "Issue number"},
		{remote, "#", "", "Issue number"},
		{remote, "#11", "", "this change's own spec"},
		{remote, "12", "", "this change's own task-2"},
		{flow.State{}, "docs/calendar.md", "docs/calendar.md", ""},
		{flow.State{}, "docs/missing.md", "docs/missing.md", "names a project file"},
		{flow.State{}, " ", "", "needs --issue"},
	} {
		got, err := trackingIssue(root, tc.s, tc.issue)
		if got != tc.want || (err == nil) != (tc.fail == "") || err != nil && !strings.Contains(err.Error(), tc.fail) {
			t.Errorf("trackingIssue(%q) = %q, %v", tc.issue, got, err)
		}
	}
}
