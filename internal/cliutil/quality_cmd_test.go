package cliutil

import (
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

func qualityCLIFile(t *testing.T, root, rel, text string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0644); err != nil {
		t.Fatal(err)
	}
}

// valueSpec is the fixtures' spec: one criterion a test can map.
const valueSpec = nativeSpecHead + "Value returns exactly two." + nativeSpecTail

// setupQualityCLI is a change in build with one task card, one suite and its
// acceptance mapping written.
func setupQualityCLI(t *testing.T, root, change string) flow.State {
	t.Helper()
	s := flow.New(change, "")
	s.Phase = flow.PhaseBuild
	qualityCLIFile(t, root, s.SpecPath, valueSpec)
	qualityCLIFile(t, root, s.TasksDir+"/01-value.md", issueTaskText(1, "Implement Value", "code", "TestValue"))
	qualityCLIFile(t, root, s.ReportPath, issueAcceptanceMap)
	qualityCLIFile(t, root, quality.PolicyPath, "schema: mulix.quality.v1\nsuites:\n  - id: unit\n    command: [go, test, -json, -count=1, ./...]\n    cwd: .\n    format: go-json\n    timeout_seconds: 30\n")
	qualityCLIFile(t, root, "go.mod", "module fixture\n\ngo 1.27.0\n")
	qualityCLIFile(t, root, "value.go", "package fixture\nfunc Value() int {return 0}\n")
	qualityCLIFile(t, root, "value_test.go", "package fixture\nimport \"testing\"\nfunc TestValue(t *testing.T){if Value()!=2 {t.Fatal(\"Value must equal two\")}}\n")
	confirmForTest(t, root, &s)
	saveStateForTest(t, root, s)
	if err := state.SetActive(root, change); err != nil {
		t.Fatal(err)
	}
	return s
}
func qualityCommand(t *testing.T, args ...string) string {
	t.Helper()
	out, err := runPresetCLI(t, args...)
	if err != nil {
		t.Fatalf("%v: %v\n%s", args, err, out)
	}
	return out
}
func TestQualityCLIBuildVerifyAndStaleEvidence(t *testing.T) {
	root := chdirTemp(t)
	initMulixRoot(t, root)
	s := setupQualityCLI(t, root, "quality")
	rejectDeliveryCommand(t, "Task 1 has no recorded commit", "state", "transition", "build-complete")
	commit := buildValue(t, root)
	qualityCommand(t, "state", "transition", "build-complete")
	qualityCLIFile(t, root, s.ReportPath, approvedReport)
	// The verdict is verification evidence alone; there is no flag to set.
	rejectDeliveryCommand(t, "unknown or unsettable field", "state", "set", "verify_result", "pass")
	rejectDeliveryCommand(t, "verification-evidence-current", "state", "transition", "verify-pass")
	qualityCommand(t, "verify")
	loaded, err := state.Load(root, s.Change)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.VerifyResult != flow.VerifyPass || loaded.FinalRun == nil || !loaded.FinalRun.Success || loaded.TaskCommits[1] != commit {
		t.Fatalf("missing execution evidence: %+v", loaded)
	}
	recordFixtureReview(t)
	qualityCommand(t, "state", "transition", "verify-pass")
	qualityCommand(t, "state", "set", "archive_confirmation", "confirmed")
	qualityCLIFile(t, root, "untracked.go", "package fixture\n// changed after verification\n")
	if _, err := runPresetCLI(t, "state", "transition", "archived"); err == nil {
		t.Fatal("changed source accepted for archive")
	}
	// Revalidation in not-yet-archived archive phase avoids an unrecoverable
	// stale run after authorized finishing changes or a new Git revision.
	qualityCommand(t, "verify")
	for _, args := range [][]string{
		{"guard", "archived"},
		{"state", "transition", "archived"},
		{"state", "transition", "archived", "--force", "--reason", "only a recovery flag"},
	} {
		if out, err := runPresetCLI(t, args...); err == nil {
			t.Errorf("%v accepted current tests as integration proof: %s", args, out)
		}
	}
	final, err := state.Load(root, s.Change)
	if err != nil || final.Archived {
		t.Fatalf("unmerged change lost its active archive phase: %+v %v", final, err)
	}
	if active, err := state.Active(root); err != nil || active != s.Change {
		t.Fatalf("failed archive cleared active: %q (%v)", active, err)
	}
}
func TestQualityCLIArchiveFailureReturnsToBuild(t *testing.T) {
	root := chdirTemp(t)
	prepareQualityVerification(t, root)
	qualityCommand(t, "verify")
	recordFixtureReview(t)
	qualityCommand(t, "state", "transition", "verify-pass")
	qualityCLIFile(t, root, "value.go", "package fixture\nfunc Value() int { return 9 }\n")
	if _, err := runPresetCLI(t, "verify"); err == nil {
		t.Fatal("broken finishing change accepted")
	}
	if loaded, err := state.Load(root, "quality"); err != nil || loaded.FinalRun == nil || loaded.FinalRun.Success {
		t.Fatalf("the earlier passing run outlived the failed one: %+v %v", loaded.FinalRun, err)
	}
	qualityCommand(t, "state", "transition", "verify-fail")
	loaded, err := state.Load(root, "quality")
	if err != nil || loaded.Phase != flow.PhaseBuild || loaded.VerifyFailures != 1 {
		t.Fatalf("failed archive revalidation cannot recover: %+v %v", loaded, err)
	}
}

func TestQualityCLIReviewBlockerAndRecordFields(t *testing.T) {
	root := chdirTemp(t)
	prepareQualityVerification(t, root)
	qualityCLIFile(t, root, qualityReportPath, strings.Replace(approvedReport, "blocking: []", "blocking: [data loss]", 1))
	// The final suite runs before the review (ADR 0006); the review itself
	// refuses an approval that still lists a blocking finding.
	qualityCommand(t, "verify")
	rejectDeliveryCommand(t, "no blocking findings", "review")
	for _, field := range []string{"final_run", "task_commits", "guard_overrides"} {
		if _, err := runPresetCLI(t, "state", "set", field, "pass"); err == nil {
			t.Fatal("CLI allowed the fabricated record", field)
		}
	}
}
func TestQualityCLIForceIsAuditedNotEvidence(t *testing.T) {
	root := chdirTemp(t)
	initMulixRoot(t, root)
	s := setupQualityCLI(t, root, "quality")
	if _, err := runPresetCLI(t, "state", "transition", "build-complete", "--force"); err == nil {
		t.Fatal("force without an explicit reason accepted")
	}
	qualityCommand(t, "state", "transition", "build-complete", "--force", "--reason", "recover interrupted fixture")
	loaded, err := state.Load(root, s.Change)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.GuardOverrides) != 1 || !strings.Contains(loaded.GuardOverrides[0].Reason, "recover") || loaded.FinalRun != nil || len(loaded.TaskCommits) != 0 {
		t.Fatalf("force manufactured evidence or lost audit: %+v", loaded)
	}
	if out := qualityCommand(t, "state", "show"); !strings.Contains(out, "guard_overrides: 1") {
		t.Fatalf("recovery audit is hidden from state inspection: %s", out)
	}
	if _, err := runPresetCLI(t, "state", "transition", "verify-pass"); err == nil {
		t.Fatal("force granted normal delivery eligibility")
	}
}
func TestQualityCLIRespectsSessionSelection(t *testing.T) {
	root, store := sessionProject(t)
	setupQualityCLI(t, root, "X")
	setupQualityCLI(t, root, "Y")
	selectForSession(t, store, "A", "X")
	buildValue(t, root, "--session-id", "A")
	x, _ := state.Load(root, "X")
	y, _ := state.Load(root, "Y")
	if len(x.TaskCommits) != 1 || len(y.TaskCommits) != 0 {
		t.Fatal("task done recorded in another session's change")
	}
	if _, err := runPresetCLI(t, "task", "done", "1", "--change", "Y", "--session-id", "A"); err == nil {
		t.Fatal("task done bypassed the session binding")
	}
}

const issueTaskPolicy = `schema: mulix.quality.v1
suites:
  - id: unit
    command: [go, test, -json, -count=1, .]
    cwd: .
    format: go-json
    timeout_seconds: 60
  - id: final
    command: [go, test, -json, -count=1, -run, '^TestFinal$', .]
    cwd: .
    format: go-json
    timeout_seconds: 60
`

// issueTaskText is a Matt-shaped native task document (ADR 0009): titled
// `value: <title>`, delivering the fixture spec's AC-001 and blocked by the
// tasks titled blockedBy. The task number lives in its filename.
func issueTaskText(_ int, title, kind, test string, blockedBy ...string) string {
	blocked := quality.NoBlockers + "\n"
	if len(blockedBy) > 0 {
		blocked = ""
		for _, b := range blockedBy {
			blocked += "- " + issueTaskTitle(b) + "\n"
		}
	}
	return fmt.Sprintf("# %s\n\n## What to build\n\nA %s task, proved by fixture#%s.\n\n## Acceptance criteria\n\n- [ ] AC-001 Value returns exactly two.\n\n## Blocked by\n\n%s",
		issueTaskTitle(title), kind, test, blocked)
}

func issueTaskTitle(title string) string { return "value: " + title }

// addTaskNote adds a line to a task document's What to build section.
func addTaskNote(body, note string) string {
	return strings.Replace(body, "\n## Acceptance criteria", "\n"+note+"\n\n## Acceptance criteria", 1)
}

// issueAcceptanceMap is a native report's acceptance mapping for the fixture
// spec's one criterion, written before mulix verify (ADR 0009).
const issueAcceptanceMap = "## Acceptance mapping\n\n- AC-001: `unit` `fixture#TestValue`\n\n"

func setupIssueQualityCLI(t *testing.T, root, change string, phase flow.Phase) flow.State {
	t.Helper()
	s := flow.New(change, "")
	s.Phase = phase
	qualityCLIFile(t, root, s.SpecPath, valueSpec)
	qualityCLIFile(t, root, s.TasksDir+"/01-value.md", issueTaskText(1, "Implement Value", "code", "TestValue"))
	qualityCLIFile(t, root, s.TasksDir+"/02-existing.md", issueTaskText(2, "Check Existing", "verification", "TestExisting"))
	qualityCLIFile(t, root, quality.PolicyPath, issueTaskPolicy)
	qualityCLIFile(t, root, "go.mod", "module fixture\n\ngo 1.27.0\n")
	qualityCLIFile(t, root, "value.go", "package fixture\nfunc Value() int {return 0}\n")
	qualityCLIFile(t, root, "value_test.go", `package fixture
import "testing"
func TestValue(t *testing.T) { if Value()!=2 { t.Fatal("Value must equal two") } }
func TestExisting(t *testing.T) { if Value()!=2 { t.Fatal("Existing caller requires two") } }
func TestFinal(t *testing.T) { if Value()+1!=3 { t.Fatal("Composed result must be three") } }
`)
	if phase != flow.PhaseSpecify {
		confirmForTest(t, root, &s)
	}
	saveStateForTest(t, root, s)
	if err := state.SetActive(root, change); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestIssueTaskContract(t *testing.T) {
	t.Run("two tasks and a final-only Karate feature", func(t *testing.T) {
		root := chdirTemp(t)
		initMulixRoot(t, root)
		s := setupIssueQualityCLI(t, root, "issue", flow.PhaseTasks)
		final := ".mulix/.runtime/issue/tests/features/final/delivery.feature"
		qualityCLIFile(t, root, final, "Feature: Delivery\nScenario: Join\n  * match 2 + 1 == 3\n")
		qualityCLIFile(t, root, quality.PolicyPath, issueTaskPolicy+"  - id: karate\n    format: karate-jsonl\n    karate:\n      version: 2.1.5.RC1\n      sha256: "+strings.Repeat("a", 64)+"\n")
		qualityCommand(t, "state", "transition", "tasks-complete")
		if v := readHandoffFixture(t); len(v.Tasks) != 2 || v.Tasks[1].ID != 2 || v.Tasks[1].Path != s.TasksDir+"/02-existing.md" {
			t.Fatalf("handoff should name task 2's card: %+v", v)
		}
	})

	for _, tc := range []struct{ name, file, old, replacement, diagnostic string }{
		{"missing file number", "existing.md", "", "", "task filename"},
		{"numbering gap", "03-existing.md", "2", "3", "numbered 1..n"},
		{"duplicate number", "01-existing.md", "", "", "duplicate task number"},
		{"old task heading", "02-existing.md", "# value: Check Existing", "## Task 2: Check Existing", "H1 title"},
		{"numbered title", "02-existing.md", "# value: Check Existing", "# value: Task 2 checks Existing", "filename carries the task number"},
		{"extra section", "02-existing.md", "## Blocked by", "## Test cases\n\n- fixture#TestExisting\n\n## Blocked by", "task sections must be"},
		{"test block", "02-existing.md", "", "\n```mulix-tests\ncases: []\n```\n", "does not belong in a task"},
		{"unknown criterion", "02-existing.md", "AC-001", "AC-002", "not an acceptance criterion of the spec"},
		{"criterion text drift", "02-existing.md", "AC-001 Value returns exactly two.", "AC-001 Value returns two.", "must quote the spec"},
		{"uncovered criterion", "02-existing.md", "", "", "no active task delivers: AC-002"},
		{"duplicate title", "02-existing.md", "value: Check Existing", "value: Implement Value", "share the title"},
		{"unknown blocker", "02-existing.md", quality.NoBlockers, "- value: Missing task", "not the title of an active task"},
		{"self blocker", "02-existing.md", quality.NoBlockers, "- value: Check Existing", "cannot block itself"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := chdirTemp(t)
			initMulixRoot(t, root)
			s := setupIssueQualityCLI(t, root, "issue", flow.PhaseTasks)
			body := issueTaskText(2, "Check Existing", "verification", "TestExisting")
			switch tc.name {
			case "duplicate number":
				body = issueTaskText(1, "Duplicate task", "verification", "TestExisting")
			case "numbering gap":
				body = issueTaskText(3, "Check Existing", "verification", "TestExisting")
			case "uncovered criterion":
				qualityCLIFile(t, root, s.SpecPath, strings.Replace(valueSpec, "Value returns exactly two.\n", "Value returns exactly two.\n- **AC-002** (US 1) Value is never negative.\n", 1))
			default:
				if tc.old == "" {
					body += tc.replacement
				} else {
					body = strings.Replace(body, tc.old, tc.replacement, 1)
				}
			}
			if err := os.Remove(filepath.Join(root, s.TasksDir, "02-existing.md")); err != nil {
				t.Fatal(err)
			}
			qualityCLIFile(t, root, s.TasksDir+"/"+tc.file, body)
			if out, err := runPresetCLI(t, "state", "transition", "tasks-complete"); err == nil || !strings.Contains(out, tc.diagnostic) {
				t.Fatalf("wanted %q diagnostic, got %v:\n%s", tc.diagnostic, err, out)
			}
			s.Phase = flow.PhaseBuild // exercise the reader, not just its phase check
			saveStateForTest(t, root, s)
			if out, err := runPresetCLI(t, "handoff"); err != nil || !strings.Contains(out, tc.diagnostic) || !strings.Contains(out, "Next: Restore or clarify the approved task inputs") {
				t.Fatalf("handoff should stop on the invalid task set with %q: %v\n%s", tc.diagnostic, err, out)
			}
		})
	}
}

// Handoff reads the session's change in the nearest Mulix root, not an
// outer project's change of the same name or the global selection.
func TestHandoffUsesSessionAndNestedRoot(t *testing.T) {
	outer, _ := sessionProject(t)
	setupIssueQualityCLI(t, outer, "selected", flow.PhaseBuild)
	inner := filepath.Join(outer, "nested project")
	initMulixRoot(t, inner)
	t.Chdir(inner)
	qualityCommand(t, "context", "mode", "session")
	s := setupIssueQualityCLI(t, inner, "selected", flow.PhaseBuild)
	setupIssueQualityCLI(t, inner, "global", flow.PhaseBuild)
	qualityCommand(t, "state", "select", s.Change, "--session-id", "A")
	// Only the nested change's Task 2 waits on Task 1.
	qualityCLIFile(t, inner, s.TasksDir+"/02-existing.md", issueTaskText(2, "Check Existing", "verification", "TestExisting", "Implement Value"))
	before, err := os.ReadFile(state.PathFor(inner, s.Change))
	if err != nil {
		t.Fatal(err)
	}
	qualityCLIFile(t, inner, "app/main.go", "package app\n")
	t.Chdir(filepath.Join(inner, "app"))
	if v := readHandoffFixture(t, "--session-id", "A"); v.Change != s.Change || len(v.Tasks) != 2 || v.Tasks[1].Status != "blocked" {
		t.Fatalf("handoff did not read the nested session change: %+v", v)
	}
	after, err := os.ReadFile(state.PathFor(inner, s.Change))
	if err != nil || string(before) != string(after) {
		t.Fatalf("handoff changed state: %v", err)
	}
}

// The final run binds the spec, the task cards, the mapping and the report it
// was judged by; a change to one of them stales it.
func TestFinalRunBindsThePlanAndItsReport(t *testing.T) {
	root := chdirTemp(t)
	initMulixRoot(t, root)
	s := setupIssueQualityCLI(t, root, "issue", flow.PhaseBuild)
	buildValue(t, root)
	finishTask(t, root, 2)
	read := func(rel string) string {
		t.Helper()
		return trackerRead(t, filepath.Join(root, filepath.FromSlash(rel)))
	}
	qualityCLIFile(t, root, s.TasksDir+"/.draft.md", "temporary draft\n")
	qualityCLIFile(t, root, s.TasksDir+"/01-value.md.bak", "editor backup\n")

	first, second, third := s.TasksDir+"/01-value.md", s.TasksDir+"/02-existing.md", s.TasksDir+"/03-final.md"
	firstBody := read(first)
	secondBody := read(second)
	remove := func(rel string) {
		t.Helper()
		if err := os.Remove(filepath.Join(root, rel)); err != nil {
			t.Fatal(err)
		}
	}
	rename := func(from, to string) {
		t.Helper()
		if err := os.Rename(filepath.Join(root, from), filepath.Join(root, to)); err != nil {
			t.Fatal(err)
		}
	}
	mutations := []struct {
		name          string
		mutate, reset func()
	}{
		{"add", func() {
			qualityCLIFile(t, root, third, issueTaskText(3, "Add another task", "verification", "TestFinal"))
		}, func() { remove(third) }},
		{"delete", func() { remove(second) }, func() { qualityCLIFile(t, root, second, secondBody) }},
		{"rename", func() { rename(second, s.TasksDir+"/02-renamed.md") }, func() { rename(s.TasksDir+"/02-renamed.md", second) }},
		{"edit", func() { qualityCLIFile(t, root, second, addTaskNote(secondBody, "A different approved input.")) }, func() { qualityCLIFile(t, root, second, secondBody) }},
	}
	qualityCommand(t, "state", "transition", "build-complete")
	review := func(blocking string) string {
		return "```mulix-review\nreviewer: review fixture reference\nresult: approved\naxes:\n  standards: approved\n  spec: approved\nblocking: " + blocking + "\n```\n"
	}
	// The acceptance mapping is required and may name only the spec's
	// criteria and the policy's suites.
	for _, tc := range []struct{ mapping, diagnostic string }{
		{"", "## Acceptance mapping"},
		{"## Acceptance mapping\n\n- AC-001: `e2e` `fixture#TestFinal`\n\n", "unknown suite e2e"},
		{"## Acceptance mapping\n\n- AC-001: `unit` `fixture#TestValue`\n- AC-002: `unit` `fixture#TestValue`\n\n", "not an acceptance criterion"},
		{"## Acceptance mapping\n\n- AC-001 fixture#TestValue\n\n", "- AC-NNN"},
	} {
		qualityCLIFile(t, root, s.ReportPath, tc.mapping+review("[]"))
		if out, err := runPresetCLI(t, "verify"); err == nil || !strings.Contains(err.Error(), tc.diagnostic) {
			t.Fatalf("verify with mapping %q: wanted %q, got %v\n%s", tc.mapping, tc.diagnostic, err, out)
		}
	}
	qualityCLIFile(t, root, s.ReportPath, issueAcceptanceMap+review("[remaining defect]"))
	qualityCommand(t, "verify")
	rejectDeliveryCommand(t, "no blocking findings", "review")
	qualityCLIFile(t, root, s.ReportPath, issueAcceptanceMap+review("[]"))
	qualityCommand(t, "verify")
	if report := trackerRead(t, filepath.Join(root, s.ReportPath)); !strings.Contains(report, "#### Acceptance mapping results\n\n- AC-001: pass (`unit` `fixture#TestValue`)\n") {
		t.Fatalf("verify did not append the acceptance results:\n%s", report)
	}
	loaded, err := state.Load(root, s.Change)
	if err != nil {
		t.Fatal(err)
	}
	run := loaded.FinalRun
	if run == nil || !run.Success || loaded.ReportPath != s.ReportPath || len(run.Suites) != 2 || run.Suites[1].ID != "final" || run.Suites[1].Passed != 1 {
		t.Fatalf("missing final suite or pinned report: %+v, report %s", run, loaded.ReportPath)
	}
	report := read(s.ReportPath)
	for _, input := range []struct{ path, body string }{{s.SpecPath, read(s.SpecPath)}, {first, firstBody}, {second, secondBody}} {
		if !strings.Contains(report, input.path) || !strings.Contains(report, quality.Digest([]byte(input.body))) {
			t.Errorf("report lacks verified input path or digest for %s:\n%s", input.path, report)
		}
	}
	if !strings.Contains(report, run.ID) {
		t.Errorf("the report does not name its run %s", run.ID)
	}
	recordFixtureReview(t)
	qualityCommand(t, "state", "transition", "verify-pass")
	qualityCommand(t, "state", "set", "archive_confirmation", "confirmed")
	p := loaded.QualityProject(root)
	for _, m := range mutations {
		t.Run(m.name, func(t *testing.T) {
			m.mutate()
			defer m.reset()
			c, err := quality.LoadContract(p)
			if err != nil {
				t.Fatalf("fixture mutation must leave a valid contract: %v", err)
			}
			current, err := quality.Fingerprint(t.Context(), p, c)
			if err != nil || current.Contract == run.Snapshot.Contract || current.Source != run.Snapshot.Source {
				t.Fatalf("task mutation did not change only the contract inputs: %+v %v", current, err)
			}
			if err := quality.ValidateVerification(t.Context(), p, c, run); err == nil {
				t.Fatal("the old final run was accepted")
			}
			if out, err := runPresetCLI(t, "state", "transition", "archived"); err == nil || !strings.Contains(out, "verification-evidence-current") {
				t.Fatalf("old final report after %s: %v\n%s", m.name, err, out)
			}
		})
	}
	// The mapping is judged by the run; remapping afterwards stales it.
	remapped := strings.Replace(report, "- AC-001: `unit` `fixture#TestValue`\n", "- AC-001: `unit` `fixture#TestExisting`\n", 1)
	if remapped == report {
		t.Fatal("fixture report lacks its acceptance mapping")
	}
	qualityCLIFile(t, root, s.ReportPath, remapped)
	if out, err := runPresetCLI(t, "state", "transition", "archived"); err == nil || !strings.Contains(out, "verification report changed after execution") {
		t.Fatalf("a remapped acceptance criterion kept the final run: %v\n%s", err, out)
	}
	qualityCLIFile(t, root, s.ReportPath, report+"\nModified after execution.\n")
	if out, err := runPresetCLI(t, "state", "transition", "archived"); err == nil || !strings.Contains(out, "verification report changed after execution") {
		t.Fatalf("edited report accepted: %v\n%s", err, out)
	}
	qualityCLIFile(t, root, s.ReportPath, report)
	prepareLocalArchiveFixture(t, root)
	qualityCommand(t, "state", "transition", "archived")
	for _, rel := range []string{"docs/changes/issue", ".mulix/.runtime/issue/sdd"} {
		if _, err := os.Stat(filepath.Join(root, rel)); !os.IsNotExist(err) {
			t.Errorf("the walk created a retired artifact %s: %v", rel, err)
		}
	}
}

// A suite in .mulix/quality.d runs in the final verification like one in
// quality.yaml.
func TestQualityDirSuitesRunInTheFinalRun(t *testing.T) {
	root := chdirTemp(t)
	initMulixRoot(t, root)
	s := setupIssueQualityCLI(t, root, "issue", flow.PhaseBuild)
	head, rest, _ := strings.Cut(issueTaskPolicy, "  - id: unit\n")
	unit, final, ok := strings.Cut(rest, "  - id: final\n")
	if !ok {
		t.Fatal("fixture policy changed shape")
	}
	qualityCLIFile(t, root, quality.PolicyPath, head+"  - id: final\n"+final)
	qualityCLIFile(t, root, quality.PolicyDir+"/unit.yaml", "suites:\n  - id: unit\n"+unit)
	buildValue(t, root)
	finishTask(t, root, 2)
	qualityCommand(t, "state", "transition", "build-complete")
	review := "```mulix-review\nreviewer: review fixture reference\nresult: approved\naxes:\n  standards: approved\n  spec: approved\nblocking: []\n```\n"
	qualityCLIFile(t, root, s.ReportPath, issueAcceptanceMap+review)
	qualityCommand(t, "verify")
	if report := trackerRead(t, filepath.Join(root, s.ReportPath)); !strings.Contains(report, "- AC-001: pass (`unit` `fixture#TestValue`)\n") {
		t.Fatalf("verify did not judge the quality.d suite's test:\n%s", report)
	}
	loaded, err := state.Load(root, s.Change)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(loaded.FinalRun.ArtifactInputs, func(in quality.ArtifactInput) bool { return in.Path == quality.PolicyDir+"/unit.yaml" }) {
		t.Fatalf("the final run did not bind the quality.d file: %+v", loaded.FinalRun.ArtifactInputs)
	}
}
