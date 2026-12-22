package cliutil

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/quality"
	"github.com/z-fenix/mulix-coding/internal/state"
	"gopkg.in/yaml.v3"
)

// When exactly what the final run tested merged and that run held every suite
// whole, archive needs no full backstop, whether the project declares one or
// not (AC-022).
func TestFinalRunStandsForTheFullBackstop(t *testing.T) {
	for name, regression := range map[string]string{"every suite": "", "a declared regression": "  workflow: ci.yml\n"} {
		t.Run(name, func(t *testing.T) {
			o := newOwingChange(t, regression, "")
			o.environment(true)
			o.legacy(legacyPasses)
			qualityCommand(t, "verify")
			o.deliver(t, o.commit)
			run := o.f.load().FinalRun.ID
			want := "not needed: final run " + run + " ran every suite whole on exactly what merged as " + o.merged
			if out := qualityCommand(t, "regression", "run"); !strings.Contains(out, want) {
				t.Fatalf("regression run printed:\n%s", out)
			}
			qualityCommand(t, "state", "transition", "archived")
			s := o.f.load()
			if s.Regression == nil || s.Regression.Source != quality.RegressionFinalRun || s.Regression.Commit != o.merged || s.Regression.Run != run {
				t.Fatalf("archive kept %+v", s.Regression)
			}
			if show := qualityCommand(t, "state", "show", "--change", s.Change); !strings.Contains(show, "regression:    "+want+"\n") {
				t.Fatalf("state show after archive:\n%s", show)
			}
		})
	}
}

// A project that declares no regression runs every suite on the target branch
// when something else merged with the change. That pays the owed suite, keeps
// what passed when an environment is missing, and serves the next change
// (AC-023, AC-024).
func TestEverySuiteBacksUpArchive(t *testing.T) {
	o := newOwingChange(t, "", "")
	o.others = true
	qualityCommand(t, acceptOwed()...)
	qualityCommand(t, "verify")
	o.deliver(t, o.commit)
	o.archiveBlocked(t, "archive needs the full backstop: every test passing on merge result "+o.merged,
		"because what merged differs from what the final run tested: others.txt.",
		"- every suite: no result on this machine for a commit that contains the merge",
		"Run every test here with mulix regression run --checkout DIR", "still owed:\n- suite legacy")
	if out := o.sessionStart(t); !strings.Contains(out, "since it merged as "+o.merged+": the full backstop (mulix regression run), owed suite legacy, mulix state transition archived") {
		t.Fatalf("session start does not say what is left:\n%s", out)
	}
	o.refused(t, []string{"regression", "run"}, "no full backstop that covers merge result "+o.merged, "git worktree add --detach DIR main")

	// The worktree of main is behind; without the environment only unit runs.
	target := filepath.Join(t.TempDir(), "main")
	deliveryGit(t, o.f.root, "worktree", "add", "-q", "--detach", target, o.before)
	t.Setenv("MULIX_FIXTURE_REGRESSION", target)
	after := setRegression(t)
	run := []string{"regression", "run", "--checkout", target}
	o.refused(t, run, "needs every suite, and the environment of some is missing: suite legacy: ", "runs only what has not passed on "+o.merged)
	if head := deliveryGit(t, target, "rev-parse", "HEAD"); head != o.merged {
		t.Fatalf("the worktree is at %s, not at the newest commit %s", head, o.merged)
	}
	o.archiveBlocked(t, "- every suite: no result")

	o.environment(true)
	after(legacyFails)
	o.refused(t, run, "the full backstop failed: legacy:old#Calendar")
	o.archiveBlocked(t, "- every suite on "+o.merged, "passed 1, failed 1, skipped 0; failed: legacy:old#Calendar", "- suite legacy: suite legacy on "+o.merged)

	after(legacyPasses)
	out := qualityCommand(t, run...)
	if !strings.Contains(out, "- every suite on "+o.merged) || !strings.Contains(out, "passed 2, failed 0, skipped 0") {
		t.Fatalf("regression run printed:\n%s", out)
	}
	paid := o.f.load()
	if len(paid.OwedPayments) != 1 || paid.OwedPayments[0].Suite != "legacy" || paid.OwedPayments[0].Commit != o.merged {
		t.Fatalf("payments = %+v", paid.OwedPayments)
	}

	// The next change this commit holds takes the result as it is.
	next := paid
	next.OwedPayments = nil
	saveStateForTest(t, o.f.root, next)
	after(legacyFails)
	if out := qualityCommand(t, "regression", "run"); !strings.Contains(out, "already on this machine:\n- every suite on "+o.merged) || len(o.f.load().OwedPayments) != 1 {
		t.Fatalf("regression run did not take the result it has:\n%s", out)
	}
	qualityCommand(t, "state", "transition", "archived")
	s := o.f.load()
	if s.Regression == nil || s.Regression.Source != quality.RegressionSuites || s.Regression.Commit != o.merged || strings.Join(s.Regression.Suites, ",") != "unit,legacy" || len(s.OwedPayments) != 1 {
		t.Fatalf("archive kept %+v and %+v", s.Regression, s.OwedPayments)
	}
	if show := qualityCommand(t, "state", "show", "--change", s.Change); !strings.Contains(show, "regression:    every suite on "+o.merged+": passed 2, failed 0, skipped 0\n") {
		t.Fatalf("state show after archive:\n%s", show)
	}
}

// A failure main had before the merge may be waived suite by suite; one of the
// change's own tests never.
func TestFailureOfEverySuiteMayBeWaived(t *testing.T) {
	m := newMergedChange(t, "")
	target := filepath.Join(t.TempDir(), "main")
	deliveryGit(t, m.f.root, "worktree", "add", "-q", "--detach", target, m.merged)
	t.Setenv("MULIX_FIXTURE_REGRESSION", target)
	m.regression(legacyFails)
	if out, err := runPresetCLI(t, "regression", "run", "--checkout", target); err == nil || !strings.Contains(out, "mulix baseline run --checkout DIR, with DIR a worktree at "+deliveryGit(t, m.f.root, "rev-parse", m.merged+"^1")) {
		t.Fatalf("regression run: %v\n%s", err, out)
	}
	m.base(legacyFails)
	if out := qualityCommand(t, "baseline", "run", "--checkout", m.checkout); !strings.Contains(out, "- `legacy` `old#Calendar`: failed 1 of 1 run(s) on base "+m.before+"\n") || !strings.Contains(out, "mulix baseline waive --test SUITE:IDENTITY") {
		t.Fatalf("baseline run of every suite:\n%s", out)
	}
	waive := func(test string) []string {
		return []string{"baseline", "waive", "--test", test, "--issue", "77", "--reason", "fails on main since the calendar change"}
	}
	rejectDeliveryCommand(t, "in archive only the full backstop's failures", waive("gone:old#Calendar")...)
	rejectDeliveryCommand(t, "maps `unit` `fixture#TestValue` to AC-001", waive("unit:fixture#TestValue")...)
	qualityCommand(t, waive("legacy:old#Calendar")...)
	m.f.setRemote(append(m.f.remote(), fakeHostedIssue{ID: 977, Number: 77, NodeID: "I_old", Repo: fakeTrackerRepoURL, Title: "Calendar test fails", Body: "It fails on main.", Status: "open"}))
	qualityCommand(t, "state", "transition", "archived")
	if s := m.f.load(); s.Regression == nil || len(s.Regression.Waivers) != 1 || strings.Join(s.Regression.Suites, ",") != "unit" {
		t.Fatalf("archive kept %+v", s.Regression)
	}
}

// Every worktree's changes that wait for their merge or for what follows it
// show in any of them, at session start and in mulix status, until one
// command removed the archived change's worktree and branch (AC-025, AC-026).
func TestMergedChangeIsShownEverywhereUntilItIsCleanedUp(t *testing.T) {
	for _, of := range []string{"worktree", "submodule"} {
		t.Run(of, func(t *testing.T) { mergedChangeIsShownUntilItIsCleanedUp(t, of) })
	}
}

func mergedChangeIsShownUntilItIsCleanedUp(t *testing.T, of string) {
	m := mergedChangeIn(t, "", of)
	tree, id := filepath.FromSlash(deliveryGit(t, m.f.root, "rev-parse", "--show-toplevel")), m.f.s.Change
	branch := deliveryGit(t, tree, "branch", "--show-current")
	first, _, _ := strings.Cut(deliveryGit(t, tree, "worktree", "list", "--porcelain"), "\n")
	root := strings.TrimPrefix(first, "worktree ")
	if of == "submodule" {
		root = deliveryGit(t, deliveryGit(t, tree, "config", "core.worktree"), "rev-parse", "--show-toplevel")
	}
	if err := os.Chdir(root); err != nil {
		t.Fatal(err)
	}
	m.f.root = root
	pull := trackerRead(t, filepath.Join(m.f.fake, "pull.json"))
	open := strings.NewReplacer(`"closed"`, `"open"`, `"merged":true`, `"merged":false`, `"2026-12-20T03:00:00Z"`, "null", m.merged, "").Replace(pull)
	line := id + ": PR #5 of team/project; worktree " + tree + "; needs "
	shown := func(want string) {
		t.Helper()
		out := qualityCommand(t, "status")
		if _, list, _ := strings.Cut(out, "waiting to merge or to be closed, in every worktree:\n"); !strings.Contains(list, "  "+line+want) {
			t.Fatalf("status lacks %q:\n%s", line+want, out)
		}
	}
	shown("closing, since it merged as " + m.merged + ": the full backstop (mulix regression run), mulix state transition archived\n")
	if out := m.sessionStart(t); !strings.Contains(out, line+"closing, since it merged as "+m.merged) || !strings.Contains(out, "Run mulix status, which asks the forge") {
		t.Fatalf("session start in the main checkout:\n%s", out)
	}

	// Before the merge, and when nobody can tell.
	deliveryGit(t, root, "update-ref", "refs/heads/main", m.before)
	deliveryGit(t, root, "reset", "-q", "--hard")
	qualityCLIFile(t, m.f.fake, "pull.json", open)
	shown("the human's merge\n")
	if out := m.sessionStart(t); !strings.Contains(out, line+"the human's merge, as far as this clone knows. Tell the user.") {
		t.Fatalf("session start before the merge:\n%s", out)
	}
	qualityCLIFile(t, m.f.fake, "pull.json", strings.Replace(open, `"open"`, `"closed"`, 1))
	shown("a decision: its PR was closed without merging\n")
	t.Setenv("MULIX_TRACKER_WORKFLOW_OFFLINE", "1")
	shown("a look at its PR, which mulix could not read: ")
	t.Setenv("MULIX_TRACKER_WORKFLOW_OFFLINE", "")
	qualityCLIFile(t, m.f.fake, "pull.json", pull)
	deliveryGit(t, root, "reset", "-q", "--hard", m.merged)

	cleanup := []string{"cleanup", "--change", id}
	rejectDeliveryCommand(t, "name the archived change", "cleanup")
	rejectDeliveryCommand(t, "no checkout of this repository holds change gone", "cleanup", "--change", "gone")
	rejectDeliveryCommand(t, "is not archived but in archive; nothing was removed", cleanup...)

	// Archive it where it was made.
	target := filepath.Join(t.TempDir(), "main")
	deliveryGit(t, root, "worktree", "add", "-q", "--detach", target, m.merged)
	t.Setenv("MULIX_FIXTURE_REGRESSION", target)
	m.regression(legacyPasses)
	if err := os.Chdir(tree); err != nil {
		t.Fatal(err)
	}
	qualityCommand(t, "regression", "run", "--change", id, "--checkout", target)
	qualityCommand(t, "state", "transition", "archived", "--change", id)
	rejectDeliveryCommand(t, "this is the worktree to remove; run it from another checkout: cd ", cleanup...)
	if err := os.Chdir(root); err != nil {
		t.Fatal(err)
	}
	shown("only its cleanup: mulix tracker close if its Issues are open, then mulix cleanup --change " + id + "\n")

	// Nothing that did not merge is lost, nor another change.
	another := filepath.Dir(state.PathFor(tree, "another"))
	unfinished, err := yaml.Marshal(flow.New("another", ""))
	if err != nil {
		t.Fatal(err)
	}
	qualityCLIFile(t, another, "state.yaml", string(unfinished))
	rejectDeliveryCommand(t, "also holds change another, in specify; nothing was removed", cleanup...)
	qualityCLIFile(t, another, "state.yaml", "schema: of another mulix\n")
	rejectDeliveryCommand(t, "also holds change another, whose state cannot be read; nothing was removed", cleanup...)
	if err := os.RemoveAll(another); err != nil {
		t.Fatal(err)
	}
	deliveryGit(t, tree, "switch", "-q", "-c", "next")
	rejectDeliveryCommand(t, "has next checked out, not "+branch+", the change's branch; nothing was removed", cleanup...)
	deliveryGit(t, tree, "switch", "-q", branch)
	deliveryGit(t, tree, "branch", "-q", "-D", "next")
	qualityCLIFile(t, tree, "notes.txt", "an idea\n")
	qualityCLIFile(t, tree, "value.go", "package fixture\nfunc Value() int { return 3 }\n")
	rejectDeliveryCommand(t, "holds uncommitted files; nothing was removed. Ask the human what to do with them:\nnotes.txt\nvalue.go", cleanup...)
	deliveryGit(t, tree, "add", "-A")
	deliveryGit(t, tree, "commit", "-q", "-m", "a late idea")
	rejectDeliveryCommand(t, "has commits that did not merge; nothing was removed. Ask the human what to do with them:\n"+deliveryGit(t, tree, "log", "-1", "--format=%h %s"), cleanup...)
	deliveryGit(t, tree, "reset", "-q", "--hard", "HEAD~1")

	out := qualityCommand(t, cleanup...)
	if !strings.Contains(out, "Removed the worktree "+tree+".\n") || !strings.Contains(out, "Deleted the local branch "+branch+", which was at "+m.candidate+".\n") {
		t.Fatalf("cleanup printed:\n%s", out)
	}
	if _, err := os.Stat(tree); !os.IsNotExist(err) {
		t.Fatalf("the worktree is still there: %v", err)
	}
	if left := deliveryGit(t, root, "branch", "--list", branch); left != "" {
		t.Fatalf("the branch is still there: %s", left)
	}
	if s, err := state.Load(root, id); err != nil || !s.Archived {
		t.Fatalf("the main checkout did not keep the state: %v", err)
	}
	if out := qualityCommand(t, "status"); strings.Contains(out, "waiting to merge") {
		t.Fatalf("a cleaned-up change still waits:\n%s", out)
	}
	if out := qualityCommand(t, cleanup...); !strings.Contains(out, "left no worktree and no local branch") {
		t.Fatalf("a second cleanup printed:\n%s", out)
	}
}

// A change made in the main checkout loses only its branch.
func TestCleanupReturnsTheMainCheckoutToTheTarget(t *testing.T) {
	o := newOwingChange(t, "", "")
	o.environment(true)
	o.legacy(legacyPasses)
	qualityCommand(t, "verify")
	o.deliver(t, o.commit)
	root := o.f.root
	branch := deliveryGit(t, root, "branch", "--show-current")
	qualityCommand(t, "state", "transition", "archived")
	out := qualityCommand(t, "cleanup", "--change", o.f.s.Change)
	if !strings.Contains(out, " is on main again.\nDeleted the local branch "+branch) {
		t.Fatalf("cleanup printed:\n%s", out)
	}
	if on := deliveryGit(t, root, "branch", "--show-current"); on != "main" || deliveryGit(t, root, "branch", "--list", branch) != "" {
		t.Fatalf("the main checkout is on %s", on)
	}
}
