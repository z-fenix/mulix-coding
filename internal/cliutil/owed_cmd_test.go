package cliutil

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/quality"
)

// TestEnvironmentProcess is a suite's preflight: it passes while the file
// MULIX_FIXTURE_ENV names exists. Run as a test it does nothing.
func TestEnvironmentProcess(t *testing.T) {
	if os.Args[len(os.Args)-1] != "environment" {
		return
	}
	if _, err := os.Stat(os.Getenv("MULIX_FIXTURE_ENV")); err != nil {
		fmt.Println("the stack is not up")
		os.Exit(3)
	}
	os.Exit(0)
}

// owingChange is a reviewed change on GitHub, in verify, whose legacy suite
// has its own preflight and no environment. environment brings it up or down.
type owingChange struct {
	mergedChange
	commit      func(string)
	legacy      func(lines ...string)
	environment func(up bool)
}

func newOwingChange(t *testing.T, regression, suite string) owingChange {
	t.Helper()
	o := owingChange{mergedChange: mergedChange{checkout: filepath.Join(t.TempDir(), "base")}}
	policy, legacy, base := legacySuite(t, o.checkout)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(t.TempDir(), "stack")
	t.Setenv("MULIX_FIXTURE_ENV", marker)
	t.Setenv(quality.RegressionDirEnv, t.TempDir())
	policy += fmt.Sprintf("    preflight:\n      command: [%q, '-test.run=^TestEnvironmentProcess$', --, environment]\n", exe) + suite
	if regression != "" {
		regression = strings.ReplaceAll(regression, "$COMMAND", fmt.Sprintf("[%q, '-test.run=^TestScopedSuiteProcess$', --, web-suite]", exe))
		policy = strings.Replace(policy, "base: main\n", "base: main\nregression:\n"+regression, 1)
	}
	o.f, o.commit = reviewedForgeChange(t, policy, o.checkout)
	o.legacy, o.base = legacy, base
	o.environment = func(up bool) {
		t.Helper()
		if up {
			qualityCLIFile(t, filepath.Dir(marker), filepath.Base(marker), "up\n")
		} else if err := os.Remove(marker); err != nil {
			t.Fatal(err)
		}
	}
	return o
}

// refused requires command to fail with each want and leave the state alone.
func (m mergedChange) refused(t *testing.T, command []string, want ...string) {
	t.Helper()
	before := m.f.stateBytes()
	out, err := runPresetCLI(t, command...)
	if err == nil {
		t.Fatalf("%v passed:\n%s", command, out)
	}
	for _, text := range want {
		if !strings.Contains(err.Error(), text) {
			t.Fatalf("%v: %v\nlacks %q", command, err, text)
		}
	}
	if m.f.stateBytes() != before {
		t.Fatalf("%v changed state", command)
	}
}

func (m mergedChange) sessionStart(t *testing.T) string {
	t.Helper()
	var out, diagnostics bytes.Buffer
	payload := fmt.Appendf(nil, `{"session_id":"A","cwd":%q}`, m.f.root)
	if err := runSessionStart(t.Context(), m.f.root, "", payload, &out, &diagnostics); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

const owedReason = "this machine has no stack"

func acceptOwed(options ...string) []string {
	return append([]string{"owed", "accept", "--suite", "legacy", "--reason", owedReason}, options...)
}

// A suite whose environment is missing stops the final run before it starts,
// until a human lets the change owe it. The change then merges without it,
// every record says so, and it archives only once the suite passed on the
// target branch (AC-007 to AC-014, AC-016, AC-017).
func TestOwedSuiteIsPaidAfterTheMerge(t *testing.T) {
	o := newOwingChange(t, "", "")
	root, id := o.f.root, o.f.s.Change
	o.refused(t, []string{"verify"}, "suite legacy: [", "exited 3", "no suite ran and the change's state is unchanged",
		"ask the human whether the change may merge before these suites ran", `mulix owed accept --suite legacy --reason "..."`)

	// What cannot be owed.
	for _, tc := range []struct {
		want    string
		command []string
	}{
		{"name the suite", []string{"owed", "accept", "--reason", owedReason}},
		{`has no suite "gone"`, []string{"owed", "accept", "--suite", "gone", "--reason", owedReason}},
		{"suite unit declares no preflight", []string{"owed", "accept", "--suite", "unit", "--reason", owedReason}},
		{"needs --reason", []string{"owed", "accept", "--suite", "legacy"}},
		{"owed suites run once the change merged", []string{"owed", "run", "--checkout", o.checkout}},
	} {
		o.refused(t, tc.command, tc.want)
	}
	o.environment(true)
	o.refused(t, acceptOwed(), "its environment is here, so mulix verify runs it")
	o.environment(false)
	report := trackerRead(t, filepath.Join(root, o.f.s.ReportPath))
	qualityCLIFile(t, root, o.f.s.ReportPath, strings.Replace(report, "- AC-001: `unit` `fixture#TestValue`", "- AC-001: `legacy` `old#Calendar`", 1))
	o.refused(t, acceptOwed(), "suite legacy cannot be owed: no other suite would prove AC-001 (`legacy` `old#Calendar`)")
	qualityCLIFile(t, root, o.f.s.ReportPath, strings.Replace(report, "## Acceptance mapping", "## Mapping", 1))
	o.refused(t, acceptOwed(), "depends on its acceptance mapping")
	qualityCLIFile(t, root, o.f.s.ReportPath, strings.Replace(report, "`fixture#TestValue`", "`fixture#TestValue`; `legacy` `old#Calendar`", 1))

	if out := qualityCommand(t, acceptOwed()...); !strings.Contains(out, "suite legacy is owed: "+owedReason+"\n") || !strings.Contains(out, "mulix owed run --checkout DIR pays it") {
		t.Fatalf("owed accept printed:\n%s", out)
	}
	out := qualityCommand(t, "verify")
	for _, want := range []string{
		"- Suite legacy: owed, not run: " + owedReason + "\n",
		"  - Preflight: [",
		"- AC-001: pass (`unit` `fixture#TestValue`; `legacy` `old#Calendar` not run, its suite is owed, not registered by a task)\n",
		"note: suite legacy did not run, so not every suite passed; the change owes it: " + owedReason,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the final run should print %q:\n%s", want, out)
		}
	}
	if text := trackerRead(t, filepath.Join(root, o.f.s.ReportPath)); !strings.Contains(text, "- Suite legacy: owed, not run: "+owedReason) {
		t.Fatalf("the report hides the owed suite:\n%s", text)
	}

	// The guard accepts the run only while the decision stands.
	verified := o.f.load()
	void := verified
	void.OwedSuites = nil
	saveStateForTest(t, root, void)
	o.refused(t, []string{"state", "transition", "verify-pass"}, "guard checks failed")
	saveStateForTest(t, root, verified)

	owedLine := "`legacy`: " + owedReason + " (accepted "
	prepared := o.deliver(t, o.commit)
	if !strings.Contains(prepared, "Tell whoever merges, in the request body if there is one:\n- Not run before the merge: suite `legacy`: "+owedReason+"\n") {
		t.Fatalf("integration prepare hides the owed suite:\n%s", prepared)
	}
	listed := func(want bool) {
		t.Helper()
		for _, command := range [][]string{{"status"}, {"state", "show"}, {"handoff"}} {
			if out := qualityCommand(t, command...); strings.Contains(out, owedLine) != want {
				t.Errorf("%v lists the owed suite = %v, want %v:\n%s", command, !want, want, out)
			}
		}
		if out := o.sessionStart(t); strings.Contains(out, id+" (phase archive) owes legacy") != want {
			t.Errorf("session start names the owed suite = %v, want %v:\n%s", !want, want, out)
		}
	}
	listed(true)

	o.archiveBlocked(t, "still owed:\n- suite legacy: no result on this machine for a commit that contains the merge",
		"mulix owed run --checkout DIR, in a worktree at "+o.merged+" or a later commit of main")
	o.refused(t, []string{"state", "transition", "archived", "--force", "--reason", "hurry"}, "--force cannot archive", "still owed: "+owedLine)

	// The suite runs only on the merge result, and only with its environment.
	merged := filepath.Join(t.TempDir(), "merged")
	deliveryGit(t, root, "worktree", "add", "-q", "--detach", merged, o.merged)
	t.Setenv("MULIX_FIXTURE_REGRESSION", merged)
	after := func(lines ...string) {
		t.Helper()
		path := os.Getenv("MULIX_FIXTURE_WEB") + ".regression"
		qualityCLIFile(t, filepath.Dir(path), filepath.Base(path), strings.Join(lines, "\n")+"\n")
	}
	run := []string{"owed", "run", "--checkout", merged}
	o.refused(t, []string{"owed", "run"}, "still owed: legacy; name a worktree")
	o.refused(t, []string{"owed", "run", "--checkout", o.checkout}, "does not contain the change's merge result "+o.merged)
	o.refused(t, run, "still owed, environment missing: legacy")
	o.archiveBlocked(t, "no result on this machine")
	qualityCLIFile(t, merged, "stray.txt", "left here\n")
	o.environment(true)
	o.refused(t, run, "uncommitted changes: stray.txt")
	if err := os.Remove(filepath.Join(merged, "stray.txt")); err != nil {
		t.Fatal(err)
	}
	after(legacyFails)
	o.refused(t, run, "still owed, failed after the merge: legacy; no waiver covers that")
	o.archiveBlocked(t, "- suite legacy: suite legacy on "+o.merged, "failed: old#Calendar")
	listed(true)

	after(legacyPasses)
	if out := qualityCommand(t, run...); !strings.Contains(out, "- suite legacy on "+o.merged) || !strings.Contains(out, "Every owed suite is paid. Run mulix state transition archived.") {
		t.Fatalf("owed run printed:\n%s", out)
	}
	listed(false)
	if status := deliveryGit(t, merged, "status", "--porcelain"); status != "" {
		t.Fatalf("the run changed the checkout: %s", status)
	}

	// Another change merged into the same history takes the result as it is:
	// without this change's own payment only the machine's result is left.
	paid := o.f.load()
	if len(paid.OwedPayments) != 1 || paid.OwedPayments[0].Commit != o.merged {
		t.Fatalf("payments = %+v", paid.OwedPayments)
	}
	other := paid
	other.OwedPayments = nil
	saveStateForTest(t, root, other)
	if out := qualityCommand(t, "owed", "run"); !strings.Contains(out, "`legacy` passed on "+o.merged+": passed 1, skipped 0 (already on this machine)") {
		t.Fatalf("owed run did not take the result it has:\n%s", out)
	}
	saveStateForTest(t, root, other)
	qualityCommand(t, "guard", "archived")
	qualityCommand(t, "state", "transition", "archived")
	s := o.f.load()
	if !s.Archived || len(s.OwedPayments) != 1 || s.OwedPayments[0].Suite != "legacy" || s.OwedPayments[0].Commit != o.merged {
		t.Fatalf("archive kept %+v", s.OwedPayments)
	}
	if out := qualityCommand(t, "status") + o.sessionStart(t); strings.Contains(out, "owed") || strings.Contains(out, "owes") {
		t.Fatalf("an archived change still owes:\n%s", out)
	}
	if show := qualityCommand(t, "state", "show", "--change", id); !strings.Contains(show, "verify_result: pass without 1 owed suite(s)") || !strings.Contains(show, "owed_paid:     `legacy` passed on "+o.merged) {
		t.Fatalf("state show after archive:\n%s", show)
	}
	preview := qualityCommand(t, "tracker", "close", "all", "--change", id, "--dry-run")
	qualityCommand(t, "tracker", "close", "all", "--change", id, "--expect", trackerTestToken.FindStringSubmatch(preview)[1])
	if notes := strings.Join(o.f.remote()[0].Notes, "\n"); !strings.Contains(notes, "Suites that did not run before the merge and passed after it:\n\n- `legacy` passed on "+o.merged+": passed 1, skipped 0\n") {
		t.Fatalf("the spec Issue's summary hides the owed suite:\n%s", notes)
	}
}

// A suite that ran ends the decision to owe it, whatever came out, and one
// that failed cannot be owed on the same content once its environment is gone
// (AC-008, AC-011).
func TestFailedSuiteCannotBeOwed(t *testing.T) {
	o := newOwingChange(t, "", "")
	qualityCommand(t, acceptOwed()...)
	qualityCommand(t, "verify")
	if s := o.f.load(); len(s.OwedSuites) != 1 || s.VerifyResult != flow.VerifyPass {
		t.Fatalf("after the final run without the suite: %+v, %s", s.OwedSuites, s.VerifyResult)
	}

	// The environment is back: the suite runs although it was owed.
	o.environment(true)
	o.legacy(legacyFails)
	rejectDeliveryCommand(t, "suite legacy failed (exit 1)", "verify")
	if s := o.f.load(); len(s.OwedSuites) != 0 {
		t.Fatalf("a suite that ran is still owed: %+v", s.OwedSuites)
	}
	o.environment(false)
	o.refused(t, []string{"verify"}, "suite legacy: [")
	o.refused(t, acceptOwed(), "suite legacy ran and failed on this very content in final run ")

	// An attempt that never finished does not wash the failure away.
	s := o.f.load()
	failed, _ := quality.Latest(s.QualityRuns, 0, "verify")
	s.SuiteFailures = quality.AddSuiteFailures(s.SuiteFailures, failed)
	replaceRun(&s, quality.RunRecord{Schema: quality.RunRecordSchema, ID: "pending-x", Stage: "verify", Started: failed.Started})
	saveStateForTest(t, o.f.root, s)
	o.refused(t, acceptOwed(), "in final run "+failed.ID)

	// Other content is another matter.
	qualityCLIFile(t, o.f.root, "notes.txt", "a fix\n")
	qualityCommand(t, acceptOwed()...)
}

// A suite that selects by impact is paid by the full backstop, which archive
// needs anyway (AC-015).
func TestFullBackstopPaysAnOwedImpactSuite(t *testing.T) {
	o := newOwingChange(t, "  command: $COMMAND\n  timeout_seconds: 60\n", "    impact:\n      paths: [legacy]\n")
	if out := qualityCommand(t, acceptOwed()...); !strings.Contains(out, "After the merge the full backstop pays it") {
		t.Fatalf("owed accept printed:\n%s", out)
	}
	qualityCommand(t, "verify")
	o.deliver(t, o.commit)
	o.archiveBlocked(t, "archive needs the full backstop", "still owed:\n- suite legacy: the full backstop pays it, once it passed")
	if out := qualityCommand(t, "owed", "run"); !strings.Contains(out, "- `legacy`: paid by the full backstop, which archive needs anyway\n") {
		t.Fatalf("owed run printed:\n%s", out)
	}

	merged := filepath.Join(t.TempDir(), "merged")
	deliveryGit(t, o.f.root, "worktree", "add", "-q", "--detach", merged, o.merged)
	t.Setenv("MULIX_FIXTURE_REGRESSION", merged)
	path := os.Getenv("MULIX_FIXTURE_WEB") + ".regression"
	qualityCLIFile(t, filepath.Dir(path), filepath.Base(path), legacyPasses+"\n")
	qualityCommand(t, "regression", "run", "--checkout", merged)
	qualityCommand(t, "state", "transition", "archived")
	s := o.f.load()
	if !s.Archived || len(s.OwedPayments) != 1 || !strings.Contains(s.OwedPayments[0].String(), "`legacy` passed on "+o.merged+" with the full backstop: regression command on ") {
		t.Fatalf("archive kept %+v", s.OwedPayments)
	}
}

// An amendment ends the decision with the plan it was made for (AC-011).
func TestAmendmentVoidsOwedSuites(t *testing.T) {
	o := newOwingChange(t, "", "")
	qualityCommand(t, acceptOwed()...)
	qualityCommand(t, "verify")
	preview, err := runPresetCLI(t, "amend", "specify", "--reason", "another goal", "--dry-run")
	if err != nil || !strings.Contains(preview, "Void: 1 decision(s) to owe a suite") {
		t.Fatalf("the amendment preview hides what it voids: %v\n%s", err, preview)
	}
	s := o.f.load()
	s.BeginAmendment(flow.Amendment{To: flow.PhaseSpecify})
	if len(s.OwedSuites) != 0 {
		t.Fatalf("an amended change still owes %+v", s.OwedSuites)
	}
}
