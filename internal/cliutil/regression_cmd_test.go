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
// commit, in archive. With others, someone else's work reached main first, so
// that what merged is not what the final run tested. regression sets
// what the regression command prints in a worktree of merged, and base what it
// prints in checkout, a worktree of before: the commit main had before.
type mergedChange struct {
	f                                   trackerFixture
	checkout, before, candidate, merged string
	others                              bool
	regression, base                    func(lines ...string)
}

// setRegression sets what the web suite of TestScopedSuiteProcess prints in
// the worktree MULIX_FIXTURE_REGRESSION names.
func setRegression(t *testing.T) func(lines ...string) {
	out := os.Getenv("MULIX_FIXTURE_WEB") + ".regression"
	return func(lines ...string) {
		t.Helper()
		qualityCLIFile(t, filepath.Dir(out), filepath.Base(out), strings.Join(lines, "\n")+"\n")
	}
}

func newMergedChange(t *testing.T, regression string) mergedChange {
	t.Helper()
	return mergedChangeIn(t, regression, false)
}

// mergedChangeIn makes the change in a worktree of its own if linked says so.
func mergedChangeIn(t *testing.T, regression string, linked bool) mergedChange {
	t.Helper()
	m := mergedChange{checkout: filepath.Join(t.TempDir(), "base"), others: true}
	policy, change, base := legacySuite(t, m.checkout)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if regression != "" {
		regression = strings.ReplaceAll(regression, "$COMMAND", fmt.Sprintf("[%q, '-test.run=^TestScopedSuiteProcess$', --, web-suite]", exe))
		policy = strings.Replace(policy, "base: main\n", "base: main\nregression:\n"+regression, 1)
	}
	t.Setenv(quality.RegressionDirEnv, t.TempDir())
	f, commit := reviewedForgeChangeIn(t, policy, m.checkout, linked)
	change(legacyPasses)
	qualityCommand(t, "verify")
	m.f, m.base = f, base
	m.deliver(t, commit)
	m.regression = setRegression(t)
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
	m.merged = mergeOnMain(t, root, m.candidate, m.others)
	pull("closed", true, `"2026-12-20T03:00:00Z"`, m.merged)
	return prepared
}

// mergeOnMain merges candidate into main with a merge commit, as a forge does,
// after someone else's work if others says so, and returns the merge.
func mergeOnMain(t *testing.T, root, candidate string, others bool) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "main")
	deliveryGit(t, root, "worktree", "add", "-q", "--detach", dir, "main")
	if others {
		qualityCLIFile(t, dir, "others.txt", "someone else's work\n")
		deliveryGit(t, dir, "add", "others.txt")
		deliveryGit(t, dir, "commit", "-q", "-m", "someone else's work")
	}
	deliveryGit(t, dir, "merge", "-q", "--no-ff", "-m", "Merge pull request #5", candidate)
	merged := deliveryGit(t, dir, "rev-parse", "HEAD")
	deliveryGit(t, root, "update-ref", "refs/heads/main", merged)
	deliveryGit(t, root, "worktree", "remove", dir)
	return merged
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
	deliveryGit(t, m.f.root, "worktree", "add", "-q", "--detach", merged, m.before)
	t.Setenv("MULIX_FIXTURE_REGRESSION", merged)
	m.archiveBlocked(t, "because what merged differs from what the final run tested: others.txt.", "- regression command: no result on this machine for a commit that contains the merge",
		"- workflow ci.yml: no run on main", "Wait for the workflow to finish, re-run it, or run every test here with mulix regression run --checkout DIR")
	rejectDeliveryCommand(t, "--checkout DIR", "regression", "run")
	// A checkout on a branch is not mulix's to move.
	deliveryGit(t, m.checkout, "switch", "-q", "-c", "old")
	rejectDeliveryCommand(t, "does not contain the change's merge result "+m.merged, "regression", "run", "--checkout", m.checkout)
	deliveryGit(t, m.checkout, "switch", "-q", "--detach")
	rejectDeliveryCommand(t, "no full backstop on this machine covers merge result", "baseline", "run", "--checkout", m.checkout)

	// The full backstop finds a failure main had before the merge.
	m.regression(legacyFails, `{"name":"old#Fine","status":"pass"}`)
	out, err := runPresetCLI(t, "regression", "run", "--checkout", merged)
	if err == nil || !strings.Contains(err.Error(), "the full backstop failed: old#Calendar") ||
		!strings.Contains(out, "from "+m.before+" to "+m.merged+", the newest commit of the target branch") ||
		!strings.Contains(out, "- regression command on "+m.merged) || !strings.Contains(out, "passed 1, failed 1, skipped 0; failed: old#Calendar") ||
		!strings.Contains(out, "mulix baseline run --checkout DIR, with DIR a worktree at "+deliveryGit(t, m.f.root, "rev-parse", m.merged+"^1")) {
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
	if out := qualityCommand(t, "regression", "run"); !strings.Contains(out, "already on this machine:\n- regression command on "+m.merged) {
		t.Fatalf("a waived full backstop ran again:\n%s", out)
	}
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
