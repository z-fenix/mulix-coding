package cliutil

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/quality"
)

// mergedChange is a change on GitHub whose PR merged into main with a merge
// commit, in archive, under a policy that declares regression. regression sets
// what the regression command prints in a worktree of merged, and base what it
// prints in checkout, a worktree of before: the commit main had before.
type mergedChange struct {
	f                                   trackerFixture
	checkout, before, candidate, merged string
	regression, base                    func(lines ...string)
}

func newMergedChange(t *testing.T, regression string) mergedChange {
	t.Helper()
	m := mergedChange{checkout: filepath.Join(t.TempDir(), "base")}
	policy, change, base := legacySuite(t, m.checkout)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	regression = strings.ReplaceAll(regression, "$COMMAND", fmt.Sprintf("[%q, '-test.run=^TestScopedSuiteProcess$', --, web-suite]", exe))
	policy = strings.Replace(policy, "base: main\n", "base: main\nregression:\n"+regression, 1)
	t.Setenv(quality.RegressionDirEnv, t.TempDir())
	f, commit := reviewedForgeChange(t, policy, m.checkout)
	change(legacyPasses)
	qualityCommand(t, "verify")
	m.f, m.base = f, base
	m.deliver(t, commit)
	out := os.Getenv("MULIX_FIXTURE_WEB") + ".regression"
	m.regression = func(lines ...string) {
		t.Helper()
		qualityCLIFile(t, filepath.Dir(out), filepath.Base(out), strings.Join(lines, "\n")+"\n")
	}
	return m
}

// deliver takes the verified change through its PR and the merge, and returns
// what integration prepare printed.
func (m *mergedChange) deliver(t *testing.T, commit func(string)) string {
	t.Helper()
	f, root := m.f, m.f.root
	qualityCommand(t, "state", "transition", "verify-pass")
	recordDeliveryTarget(t, "github", "main", "--host", "tracker.example.test", "--project", "team/project")
	commit("the change's record")
	prepared := qualityCommand(t, "integration", "prepare")
	m.candidate, m.before = deliveryGit(t, root, "rev-parse", "HEAD"), deliveryGit(t, root, "rev-parse", "main")
	pull := func(status string, merged bool, mergedAt, result string) {
		qualityCLIFile(t, f.fake, "pull.json", fmt.Sprintf(`{"id":700,"number":5,"state":%q,"merged":%t,"merged_at":%s,"merge_commit_sha":%q,"head":{"sha":%q},"base":{"ref":"main","repo":{"id":42,"full_name":"team/project"}}}`, status, merged, mergedAt, result, m.candidate))
	}
	pull("open", false, "null", "")
	qualityCommand(t, "integration", "link", "5")
	// GitHub merges with a merge commit on main; this clone fetched it.
	m.merged = deliveryGit(t, root, "commit-tree", m.candidate+"^{tree}", "-p", m.before, "-p", m.candidate, "-m", "Merge pull request #5")
	deliveryGit(t, root, "update-ref", "refs/heads/main", m.merged)
	pull("closed", true, `"2026-12-20T03:00:00Z"`, m.merged)
	return prepared
}

// archiveBlocked requires archive to refuse, naming each want, and to leave
// the state alone; guard archived says the same.
func (m mergedChange) archiveBlocked(t *testing.T, want ...string) {
	t.Helper()
	before := m.f.stateBytes()
	for _, command := range [][]string{{"guard", "archived"}, {"state", "transition", "archived"}} {
		out, err := runPresetCLI(t, command...)
		if err == nil {
			t.Fatalf("%v passed:\n%s", command, out)
		}
		for _, text := range want {
			if !strings.Contains(err.Error(), text) {
				t.Fatalf("%v: %v\nlacks %q", command, err, text)
			}
		}
	}
	if m.f.stateBytes() != before {
		t.Fatal("a refused archive changed state")
	}
}

// Archive waits for a successful run of the regression workflow on the merge
// result or a later commit of main, and says what it saw instead (AC-014,
// AC-015).
func TestArchiveWaitsForTheRegressionWorkflow(t *testing.T) {
	m := newMergedChange(t, "  workflow: ci.yml\n")
	later := deliveryGit(t, m.f.root, "commit-tree", m.merged+"^{tree}", "-p", m.merged, "-m", "later")
	beside := deliveryGit(t, m.f.root, "commit-tree", m.merged+"^{tree}", "-p", m.before, "-m", "beside")
	m.archiveBlocked(t, "archive needs the full backstop: every test passing on merge result "+m.merged,
		"- workflow ci.yml: no run on main at the merge result or a later commit since it merged",
		"Wait for the workflow to finish or re-run it")
	if calls := m.f.calls("calls"); !strings.Contains(calls, "actions/workflows/ci.yml/runs?branch=main&created=%3E%3D2026-12-20T02%3A59%3A00Z&exclude_pull_requests=true&per_page=100") {
		t.Fatalf("the runs were not asked for since the merge:\n%s", calls)
	}

	run := func(id int, sha, event, status, conclusion string, repo int) string {
		c := "null"
		if conclusion != "" {
			c = fmt.Sprintf("%q", conclusion)
		}
		return fmt.Sprintf(`{"id":%d,"head_sha":%q,"head_branch":"main","event":%q,"status":%q,"conclusion":%s,"html_url":"https://ci.example.test/%d","head_repository":{"id":%d}}`, id, sha, event, status, c, id, repo)
	}
	runs := func(rows ...string) {
		qualityCLIFile(t, m.f.fake, "runs.json", `{"total_count":1,"workflow_runs":[`+strings.Join(rows, ",")+`]}`)
	}
	qualityCLIFile(t, m.f.fake, "compare.json", fmt.Sprintf(`{%q:"ahead",%q:"diverged"}`, later, beside))
	qualityCLIFile(t, m.f.fake, "jobs-14.json", `{"jobs":[{"steps":[]},{"steps":[]}]}`)
	failing := []string{
		run(11, later, "push", "completed", "failure", 42),
		run(12, m.merged, "push", "completed", "cancelled", 42),
		run(13, later, "workflow_dispatch", "in_progress", "", 42),
		run(14, m.merged, "push", "completed", "failure", 42),
		run(15, m.merged, "push", "completed", "startup_failure", 42),
		run(16, m.merged, "schedule", "completed", "timed_out", 42),
		// None of these is a full backstop of the merge.
		run(17, beside, "push", "completed", "success", 42),
		run(18, m.merged, "pull_request", "completed", "success", 42),
		run(19, m.merged, "push", "completed", "success", 43),
	}
	runs(failing...)
	m.archiveBlocked(t,
		"workflow ci.yml run 11 on "+later+" failed (https://ci.example.test/11)",
		"run 12 on "+m.merged+" was cancelled",
		"run 13 on "+later+" is still running (in_progress)",
		"run 14 on "+m.merged+" did not start: no job ran a step",
		"run 15 on "+m.merged+" did not start: the workflow could not start",
		"run 16 on "+m.merged+" ended timed_out")
	for _, id := range []string{"17", "18", "19"} {
		if out, _ := runPresetCLI(t, "guard", "archived"); strings.Contains(out, "run "+id+" ") {
			t.Fatalf("run %s counted:\n%s", id, out)
		}
	}

	// A success on a later commit holds the merge too.
	runs(append([]string{run(20, later, "push", "completed", "success", 42)}, failing...)...)
	qualityCommand(t, "state", "transition", "archived")
	s := m.f.load()
	if !s.Archived || s.Regression == nil || s.Regression.Source != quality.RegressionWorkflow || s.Regression.Run != "20" || s.Regression.Commit != later {
		t.Fatalf("archive kept %+v", s.Regression)
	}
	if show := qualityCommand(t, "state", "show", "--change", s.Change); !strings.Contains(show, "regression:    workflow ci.yml run 20 passed on "+later+" (https://ci.example.test/20)\n") {
		t.Fatalf("state show does not name the full backstop:\n%s", show)
	}
}

// Without a passing workflow run, every test run on this machine on the
// merged target backs the change up, and a failure main had before the merge
// may be waived by a human (AC-016, AC-018).
func TestRegressionRunBacksUpArchive(t *testing.T) {
	m := newMergedChange(t, "  workflow: ci.yml\n  command: $COMMAND\n  timeout_seconds: 60\n")
	merged := filepath.Join(t.TempDir(), "merged")
	deliveryGit(t, m.f.root, "worktree", "add", "-q", "--detach", merged, m.merged)
	t.Setenv("MULIX_FIXTURE_REGRESSION", merged)
	m.archiveBlocked(t, "- regression command: no result on this machine for a commit that contains the merge",
		"- workflow ci.yml: no run on main", "Wait for the workflow to finish, re-run it, or run every test here with mulix regression run --checkout DIR")
	rejectDeliveryCommand(t, "--checkout DIR", "regression", "run")
	rejectDeliveryCommand(t, "does not contain the change's merge result "+m.merged, "regression", "run", "--checkout", m.checkout)
	rejectDeliveryCommand(t, "no full backstop on this machine covers merge result", "baseline", "run", "--checkout", m.checkout)

	// The full backstop finds a failure main had before the merge.
	m.regression(legacyFails, `{"name":"old#Fine","status":"pass"}`)
	out, err := runPresetCLI(t, "regression", "run", "--checkout", merged)
	if err == nil || !strings.Contains(err.Error(), "the full backstop failed: old#Calendar") ||
		!strings.Contains(out, "- regression command on "+m.merged) || !strings.Contains(out, "passed 1, failed 1, skipped 0; failed: old#Calendar") ||
		!strings.Contains(out, "mulix baseline run --checkout DIR, with DIR a worktree at "+m.before) {
		t.Fatalf("regression run: %v\n%s", err, out)
	}
	m.archiveBlocked(t, "- regression command on "+m.merged)
	waive := []string{"baseline", "waive", "--test", "regression:old#Calendar", "--issue", "77", "--reason", "fails on main since the calendar change"}
	rejectDeliveryCommand(t, "has no baseline record", waive...)
	rejectDeliveryCommand(t, "is not a commit the target branch had", "baseline", "run", "--checkout", merged)
	m.base(legacyFails)
	if out := qualityCommand(t, "baseline", "run", "--checkout", m.checkout); !strings.Contains(out, "- `regression` `old#Calendar`: failed 1 of 1 run(s) on base "+m.before+"\n") || !strings.Contains(out, "mulix baseline waive --test regression:IDENTITY") {
		t.Fatalf("baseline run of the full backstop:\n%s", out)
	}
	rejectDeliveryCommand(t, "in archive only the full backstop's failures", "baseline", "waive", "--test", "legacy:old#Calendar", "--issue", "77", "--reason", "known")
	qualityCommand(t, waive...)
	if show := qualityCommand(t, "state", "show"); !strings.Contains(show, "regression_waivers: 1 (of the full backstop's failures; archive checks them)\n  - `regression` `old#Calendar`: failed 1 of 1 run(s) on base "+m.before+"; Issue #77;") {
		t.Fatalf("state show does not list the waiver:\n%s", show)
	}

	// Archive checks the Issue of a waiver it passes on: the last time anyone
	// does.
	m.archiveBlocked(t, "the waiver of `regression` `old#Calendar` needs its open tracking Issue: cannot read Issue #77")
	m.f.setRemote(append(m.f.remote(), fakeHostedIssue{ID: 977, Number: 77, NodeID: "I_old", Repo: fakeTrackerRepoURL, Title: "Calendar test fails", Body: "It fails on main.", Status: "open"}))
	qualityCommand(t, "state", "transition", "archived")
	s := m.f.load()
	if s.Regression == nil || s.Regression.Source != quality.RegressionCommand || s.Regression.Commit != m.merged || len(s.Regression.Waivers) != 1 {
		t.Fatalf("archive kept %+v", s.Regression)
	}
	show := qualityCommand(t, "state", "show", "--change", s.Change)
	if !strings.Contains(show, "regression:    regression command on "+m.merged+": passed 1, failed 1, skipped 0; 1 failure(s) waived, not every test passed\n  - waived: `regression` `old#Calendar`") || strings.Contains(show, "regression_waivers") {
		t.Fatalf("state show after archive:\n%s", show)
	}
}
