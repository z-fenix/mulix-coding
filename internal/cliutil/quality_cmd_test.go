package cliutil

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/quality"
	"github.com/z-fenix/mulix-coding/internal/state"
	"github.com/z-fenix/mulix-coding/internal/tracker"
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
func setupQualityCLI(t *testing.T, root, change string) flow.State {
	t.Helper()
	s := flow.New(change, "")
	s.Phase = flow.PhaseBuild
	s.ExecutionMethod = flow.ExecInline
	s.SpecPath = "docs/specs/" + change + "/spec.md"
	s.TasksPath = "docs/changes/" + change + "/tasks.md"
	qualityCLIFile(t, root, s.SpecPath, legacySpecFixture)
	qualityCLIFile(t, root, s.TasksPath, "# Plan\n```mulix-tests\ntasks:\n  - number: 1\n    kind: code\ncases:\n  - id: TC-001\n    criterion: AC-001\n    task: 1\n    point: literal return value\n    given: an initialized module\n    when: Value is called\n    then: the result equals two\n    suite: unit\n    test: fixture#TestValue\n    file: value_test.go\n```\n\n## Task 1: Implement Value\n- [ ] **Step 1: Test**\n")
	qualityCLIFile(t, root, ".mulix/quality.yaml", "schema: mulix.quality.v1\nsuites:\n  - id: unit\n    command: [go, test, -json, -count=1, ./...]\n    cwd: .\n    format: go-json\n    timeout_seconds: 30\n")
	qualityCLIFile(t, root, "go.mod", "module fixture\n\ngo 1.27.0\n")
	qualityCLIFile(t, root, "value.go", "package fixture\nfunc Value() int {return 0}\n")
	qualityCLIFile(t, root, "value_test.go", "package fixture\nimport \"testing\"\nfunc TestValue(t *testing.T){if Value()!=2 {t.Fatal(\"Value must equal two\")}}\n")
	ws := ".mulix/.runtime/" + change + "/sdd/tasks"
	qualityCLIFile(t, root, ws+"/plan-path", s.TasksPath+"\n")
	qualityCLIFile(t, root, ws+"/progress.md", "# SDD progress — plan: "+s.TasksPath+"\n- Task 1: complete\n")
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
func realTaskEvidence(t *testing.T, root string, options ...string) {
	t.Helper()
	qualityCommand(t, append([]string{"test", "run", "--task", "1", "--stage", "red"}, options...)...)
	qualityCLIFile(t, root, "value.go", "package fixture\nfunc Value() int {return 2}\n")
	qualityCommand(t, append([]string{"test", "run", "--task", "1", "--stage", "green"}, options...)...)
}
func TestQualityCLIRealRedGreenVerifyAndStaleEvidence(t *testing.T) {
	root := chdirTemp(t)
	initMulixRoot(t, root)
	s := setupQualityCLI(t, root, "quality")
	if _, err := runPresetCLI(t, "state", "transition", "build-complete"); err == nil {
		t.Fatal("unexecuted build accepted")
	}
	realTaskEvidence(t, root)
	qualityCommand(t, "state", "transition", "build-complete")
	report := "docs/changes/quality/report.md"
	qualityCLIFile(t, root, report, "# Delivery review\n```mulix-review\nreviewer: independent test reviewer\nresult: approved\naxes:\n  standards: approved\n  spec: approved\nblocking: []\n```\n")
	qualityCommand(t, "state", "set", "report_path", report)
	// The verdict is verification evidence alone; there is no flag to set.
	rejectDeliveryCommand(t, "unknown or unsettable field", "state", "set", "verify_result", "pass")
	rejectDeliveryCommand(t, "verification-evidence-current", "state", "transition", "verify-pass")
	qualityCommand(t, "verify")
	loaded, err := state.Load(root, s.Change)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.VerifyResult != flow.VerifyPass || len(loaded.QualityRuns) != 3 {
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
	// stale receipt after authorized finishing changes or a new Git revision.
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
func TestQualityCLITaskReceiptLivesInStateAndRequiresCurrentInputs(t *testing.T) {
	root := chdirTemp(t)
	initMulixRoot(t, root)
	setupQualityCLI(t, root, "quality")
	rejectTaskReceipt(t, 1, "lacks runner-generated green evidence")
	realTaskEvidence(t, root)
	mustTaskReceipt(t, 1)
	// The per-task receipt command is gone (ADR 0010); the guards read state.
	if out, err := runPresetCLI(t, "test", "receipt", "--task", "1"); err == nil {
		t.Fatalf("the retired receipt command still runs:\n%s", out)
	}
	qualityCLIFile(t, root, "value.go", "package fixture\nfunc Value() int {return 5}\n")
	rejectTaskReceipt(t, 1, "stale")
}

func TestQualityCLIArchiveFailureReturnsToBuild(t *testing.T) {
	root := chdirTemp(t)
	initMulixRoot(t, root)
	setupQualityCLI(t, root, "quality")
	realTaskEvidence(t, root)
	qualityCommand(t, "state", "transition", "build-complete")
	qualityCLIFile(t, root, "docs/changes/quality/report.md", "```mulix-review\nreviewer: independent test reviewer\nresult: approved\naxes:\n  standards: approved\n  spec: approved\nblocking: []\n```\n")
	qualityCommand(t, "verify")
	recordFixtureReview(t)
	qualityCommand(t, "state", "transition", "verify-pass")
	qualityCLIFile(t, root, "value.go", "package fixture\nfunc Value() int { return 9 }\n")
	if _, err := runPresetCLI(t, "verify"); err == nil {
		t.Fatal("broken finishing change accepted")
	}
	qualityCommand(t, "state", "transition", "verify-fail")
	loaded, err := state.Load(root, "quality")
	if err != nil || loaded.Phase != flow.PhaseBuild || loaded.VerifyFailures != 1 {
		t.Fatalf("failed archive revalidation cannot recover: %+v %v", loaded, err)
	}
}

func TestQualityCLIFailedRetryInvalidatesPreviousGreen(t *testing.T) {
	root := chdirTemp(t)
	initMulixRoot(t, root)
	s := setupQualityCLI(t, root, "quality")
	realTaskEvidence(t, root)
	qualityCLIFile(t, root, "value.go", "package fixture\nfunc Value() int {return 9}\n")
	if _, err := runPresetCLI(t, "test", "run", "--task", "1", "--stage", "green"); err == nil {
		t.Fatal("failed retry accepted")
	}
	loaded, err := state.Load(root, s.Change)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.QualityRuns[len(loaded.QualityRuns)-1].Success {
		t.Fatal("failure left a passing latest receipt")
	}
	if _, err := runPresetCLI(t, "state", "transition", "build-complete"); err == nil {
		t.Fatal("older green reused after failed retry")
	}
}
func TestQualityCLIReviewBlockerAndReceiptFields(t *testing.T) {
	root := chdirTemp(t)
	initMulixRoot(t, root)
	setupQualityCLI(t, root, "quality")
	realTaskEvidence(t, root)
	qualityCommand(t, "state", "transition", "build-complete")
	report := "docs/changes/quality/report.md"
	qualityCLIFile(t, root, report, "```mulix-review\nreviewer: independent reviewer\nresult: approved\naxes:\n  standards: approved\n  spec: approved\nblocking: [data loss]\n```\n")
	// The final suite runs before the review (ADR 0006); the review itself
	// refuses an approval that still lists a blocking finding.
	qualityCommand(t, "verify")
	rejectDeliveryCommand(t, "no blocking findings", "review")
	for _, field := range []string{"quality_runs", "guard_overrides"} {
		if _, err := runPresetCLI(t, "state", "set", field, "pass"); err == nil {
			t.Fatal("CLI allowed fabricated receipt field", field)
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
	if len(loaded.GuardOverrides) != 1 || !strings.Contains(loaded.GuardOverrides[0].Reason, "recover") || len(loaded.QualityRuns) != 0 {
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
	qualityCommand(t, "test", "run", "--task", "1", "--stage", "red", "--session-id", "A")
	x, _ := state.Load(root, "X")
	y, _ := state.Load(root, "Y")
	if len(x.QualityRuns) != 1 || len(y.QualityRuns) != 0 {
		t.Fatal("runner mutated another session's change")
	}
	if _, err := runPresetCLI(t, "test", "run", "--task", "1", "--stage", "red", "--change", "Y", "--session-id", "A"); err == nil {
		t.Fatal("runner bypassed session binding")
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
// tasks titled blockedBy. It declares no tests; its runs name them, as
// issueRunArgs does. The task number lives in its filename.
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

const issueCheckReason = "Check the already implemented behavior."

// issueAcceptanceMap is a native report's acceptance mapping for the fixture
// spec's one criterion, written before mulix verify (ADR 0009).
const issueAcceptanceMap = "## Acceptance mapping\n\n- AC-001: `unit` `fixture#TestValue`\n\n"

// issueRunArgs runs a native task stage registering the fixture test it
// proves; a CHECK also gives its reason.
func issueRunArgs(task int, stage, test string) []string {
	args := []string{"test", "run", "--task", strconv.Itoa(task), "--stage", stage, "--test", "unit:value_test.go:fixture#" + test}
	if stage == "check" {
		args = append(args, "--reason", issueCheckReason)
	}
	return args
}

// issueTaskEvidence records a real RED and GREEN for native Task 1.
func issueTaskEvidence(t *testing.T, root string, options ...string) {
	t.Helper()
	qualityCommand(t, append(issueRunArgs(1, "red", "TestValue"), options...)...)
	qualityCLIFile(t, root, "value.go", "package fixture\nfunc Value() int {return 2}\n")
	qualityCommand(t, append(issueRunArgs(1, "green", "TestValue"), options...)...)
}

func setupIssueQualityCLI(t *testing.T, root, change string, phase flow.Phase) flow.State {
	t.Helper()
	s := flow.New(change, "")
	s.Phase, s.ExecutionMethod = phase, flow.ExecInline
	s.ArtifactLayout = flow.RuntimeIssuesLayout
	s.Tracker = &tracker.ChangeBinding{Target: tracker.Target{Kind: "markdown"}}
	base := ".mulix/.runtime/" + change
	s.SpecPath, s.TasksDir, s.ReportPath = base+"/spec.md", base+"/issues", base+"/report.md"
	qualityCLIFile(t, root, s.SpecPath, v2SpecFixture)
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
				qualityCLIFile(t, root, s.SpecPath, strings.Replace(v2SpecFixture, "Value returns exactly two.\n", "Value returns exactly two.\n- **AC-002** (US 1) Value is never negative.\n", 1))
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

// A native task run names the tests it proves; the receipt keeps them and,
// for a CHECK, the reason (ADR 0009).
func TestIssueTaskRunRegistersItsTests(t *testing.T) {
	root := chdirTemp(t)
	initMulixRoot(t, root)
	s := setupIssueQualityCLI(t, root, "issue", flow.PhaseBuild)
	qualityCLIFile(t, root, ".mulix/.runtime/issue/tests/features/task-2/value.feature", "Feature: Value\n")
	run := func(task, stage string, extra ...string) error {
		t.Helper()
		out, err := runPresetCLI(t, append([]string{"test", "run", "--task", task, "--stage", stage}, extra...)...)
		if err != nil {
			return fmt.Errorf("%w\n%s", err, out)
		}
		return nil
	}
	value := "unit:value_test.go:fixture#TestValue"
	for _, tc := range []struct {
		name       string
		task       string
		stage      string
		args       []string
		diagnostic string
	}{
		{"no tests", "1", "red", nil, "--test suite:file:identity"},
		{"malformed test", "1", "red", []string{"--test", "unit:fixture#TestValue"}, "suite:file:identity"},
		{"check without reason", "2", "check", []string{"--test", value}, "--reason"},
		{"reason on red", "1", "red", []string{"--test", value, "--reason", "why"}, "only to a CHECK"},
		{"unknown suite", "1", "red", []string{"--test", "e2e:value_test.go:fixture#TestValue"}, "unknown suite"},
		{"inexact Go identity", "1", "red", []string{"--test", "unit:value_test.go:TestValue"}, "exact Package#Test"},
		{"another task's Karate feature", "1", "red", []string{"--test", "unit:.mulix/.runtime/issue/tests/features/task-2/value.feature:x#y"}, "own Karate feature"},
		{"test named twice", "1", "red", []string{"--test", value, "--test", value}, "named twice"},
		{"unknown task", "9", "red", []string{"--test", value}, "unknown task 9"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := run(tc.task, tc.stage, tc.args...); err == nil || !strings.Contains(err.Error(), tc.diagnostic) {
				t.Fatalf("wanted %q, got %v", tc.diagnostic, err)
			}
		})
	}
	issueTaskEvidence(t, root)
	qualityCommand(t, issueRunArgs(2, "check", "TestExisting")...)
	loaded, err := state.Load(root, s.Change)
	if err != nil {
		t.Fatal(err)
	}
	want := []quality.TestRef{{Suite: "unit", Test: "fixture#TestValue", File: "value_test.go"}}
	red, _ := quality.Latest(loaded.QualityRuns, 1, "red")
	green, _ := quality.Latest(loaded.QualityRuns, 1, "green")
	check, _ := quality.Latest(loaded.QualityRuns, 2, "check")
	if !red.Success || !green.Success || !slices.Equal(red.Tests, want) || !slices.Equal(green.Tests, want) || green.Reason != "" {
		t.Fatalf("RED/GREEN receipts lost their tests: %+v / %+v", red, green)
	}
	if !check.Success || check.Reason != issueCheckReason || len(check.Tests) != 1 || check.Tests[0].Test != "fixture#TestExisting" {
		t.Fatalf("CHECK receipt lost its test or reason: %+v", check)
	}
	if got := mustTaskReceipt(t, 1); got != green.ID {
		t.Fatalf("Task 1 closes with %q, want GREEN %s", got, green.ID)
	}
	// A GREEN may name more tests than its RED, never fewer (ADR 0011).
	qualityCommand(t, "test", "run", "--task", "1", "--stage", "green", "--test", value, "--test", "unit:value_test.go:fixture#TestExisting")
	loaded, err = state.Load(root, s.Change)
	if err != nil {
		t.Fatal(err)
	}
	wider, _ := quality.Latest(loaded.QualityRuns, 1, "green")
	if got := mustTaskReceipt(t, 1); got != wider.ID {
		t.Fatalf("Task 1 closes with %q, want the wider GREEN %s", got, wider.ID)
	}
	if out, err := runPresetCLI(t, "test", "run", "--task", "1", "--stage", "green", "--test", "unit:value_test.go:fixture#TestExisting"); err == nil || !strings.Contains(err.Error(), "names every test its RED") {
		t.Fatalf("a GREEN without its RED's test ran: %v\n%s", err, out)
	}
	if got := mustTaskReceipt(t, 1); got != wider.ID {
		t.Fatalf("a refused GREEN replaced the receipt: %q", got)
	}
}

// A suite that ignores MULIX_TESTS still runs whole: the receipt is judged
// the same, and the run names the suite so its command can be narrowed.
func TestIssueTaskRunNotesSuitesBeyondItsNamedTests(t *testing.T) {
	root := chdirTemp(t)
	initMulixRoot(t, root)
	setupIssueQualityCLI(t, root, "issue", flow.PhaseBuild)
	out := qualityCommand(t, issueRunArgs(1, "red", "TestValue")...)
	if !strings.Contains(out, "note: suite unit ran ") || !strings.Contains(out, " beyond the 1 this run names; its command can read MULIX_TESTS to run only the named tests\n") {
		t.Fatalf("the run did not name the whole suite:\n%s", out)
	}
	if out, err := runPresetCLI(t, "test", "run", "--task", "1", "--stage", "red", "--test", "unit:value_test.go:fixture#TestValue\nfixture#TestExisting"); err == nil || !strings.Contains(err.Error(), "spans lines") {
		t.Fatalf("a multiline identity was accepted: %v\n%s", err, out)
	}
}

func TestLegacyTaskRunRefusesRuntimeTests(t *testing.T) {
	root := chdirTemp(t)
	initMulixRoot(t, root)
	setupQualityCLI(t, root, "quality")
	if out, err := runPresetCLI(t, "test", "run", "--task", "1", "--stage", "red", "--test", "unit:value_test.go:fixture#TestValue"); err == nil || !strings.Contains(err.Error(), "declares its tests in the plan") {
		t.Fatalf("a legacy change took runtime tests: %v\n%s", err, out)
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

func setupSingleIssueCheck(t *testing.T, root string) flow.State {
	t.Helper()
	initMulixRoot(t, root)
	s := setupIssueQualityCLI(t, root, "issue", flow.PhaseBuild)
	if err := os.Remove(filepath.Join(root, s.TasksDir, "02-existing.md")); err != nil {
		t.Fatal(err)
	}
	qualityCLIFile(t, root, s.TasksDir+"/01-value.md", issueTaskText(1, "Check Value", "verification", "TestValue"))
	qualityCLIFile(t, root, "value.go", "package fixture\nfunc Value() int {return 2}\n")
	return s
}

func latestIssueCheck(t *testing.T, root string, s flow.State) quality.RunRecord {
	t.Helper()
	loaded, err := state.Load(root, s.Change)
	if err != nil {
		t.Fatal(err)
	}
	run, ok := quality.Latest(loaded.QualityRuns, 1, "check")
	if !ok || !run.Success {
		t.Fatalf("fixture lacks a successful CHECK: %+v", run)
	}
	return run
}

func TestIssueTaskClosureRequiresLatestReceipt(t *testing.T) {
	root := chdirTemp(t)
	s := setupSingleIssueCheck(t, root)
	const ledger = ".mulix/.runtime/issue/sdd/issues/progress.md"
	writeClosure := func(line string) {
		t.Helper()
		qualityCLIFile(t, root, ledger, "# SDD progress — plan: "+s.TasksDir+"\n"+line+"\n")
	}
	qualityCommand(t, issueRunArgs(1, "check", "TestValue")...)
	old := latestIssueCheck(t, root, s)
	writeClosure("- Task 1: complete (receipt " + old.ID + ")")

	// A valid revised plan with fresh execution evidence is still unclosed.
	qualityCLIFile(t, root, s.TasksDir+"/01-value.md", issueTaskText(1, "Revised Check", "verification", "TestValue"))
	qualityCommand(t, issueRunArgs(1, "check", "TestValue")...)
	fresh := latestIssueCheck(t, root, s)
	// A line that names a receipt must name the latest one.
	if out, err := runPresetCLI(t, "state", "transition", "build-complete"); err == nil || !strings.Contains(out, "plan-tasks-complete") || strings.Contains(out, "tdd-evidence-present") {
		t.Fatalf("fresh CHECK %s reused closure for %s: %v\n%s", fresh.ID, old.ID, err, out)
	}
	writeClosure("- Task 1: complete (receipt " + fresh.ID + ")")
	qualityCommand(t, "guard", "build-complete")
	// The plain line names none: the guards take the latest receipt from state
	// (ADR 0010), so a later successful attempt keeps the task closed.
	writeClosure("- Task 1: complete")
	qualityCommand(t, issueRunArgs(1, "check", "TestValue")...)
	if current := latestIssueCheck(t, root, s); mustTaskReceipt(t, 1) != current.ID || current.ID == fresh.ID {
		t.Fatalf("the latest CHECK %s is not the task's receipt", current.ID)
	}
	qualityCommand(t, "state", "transition", "build-complete")
}

func TestIssueTaskSetInvalidatesReceipt(t *testing.T) {
	root := chdirTemp(t)
	initMulixRoot(t, root)
	s := setupIssueQualityCLI(t, root, "issue", flow.PhaseBuild)
	issueTaskEvidence(t, root)
	qualityCommand(t, issueRunArgs(2, "check", "TestExisting")...)
	green := mustTaskReceipt(t, 1)
	check := mustTaskReceipt(t, 2)
	closures := fmt.Sprintf("\n- Task 1: complete\n- Task 2: complete (receipt %s)\n", check)
	workspace := ".mulix/.runtime/issue/sdd/issues"
	read := func(rel string) string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	if got := read(workspace + "/plan-path"); got != s.TasksDir+"\n" {
		t.Fatalf("task reports and ledger disagree on plan identity: %q", got)
	}
	if green == "" {
		t.Fatal("no GREEN receipt")
	}
	if _, err := os.Stat(filepath.Join(root, workspace, "task-1-report.md")); !os.IsNotExist(err) {
		t.Fatalf("a task run wrote a runtime report; its receipt lives only in state: %v", err)
	}
	ledger := workspace + "/progress.md"
	wrongPlan := filepath.Join(root, "outside", s.TasksDir)
	qualityCLIFile(t, root, ledger, "# SDD progress — plan: "+filepath.ToSlash(wrongPlan)+closures)
	if out, err := runPresetCLI(t, "state", "transition", "build-complete"); err == nil || !strings.Contains(out, "plan-tasks-complete") {
		t.Fatalf("another directory's ledger was accepted: %v %s", err, out)
	}
	qualityCLIFile(t, root, ledger, "# SDD progress — plan: "+s.TasksDir+closures)
	qualityCLIFile(t, root, s.TasksDir+"/.draft.md", "temporary draft\n")
	qualityCLIFile(t, root, s.TasksDir+"/01-value.md.bak", "editor backup\n")
	qualityCLIFile(t, root, workspace+"/task-1-tests.log", "temporary execution noise\n")
	mustTaskReceipt(t, 1)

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
	for _, m := range mutations {
		t.Run("task receipt "+m.name, func(t *testing.T) {
			m.mutate()
			defer m.reset()
			rejectTaskReceipt(t, 1, "contract")
			if _, err := taskReceipt(t, 2); err == nil {
				t.Fatalf("old CHECK after %s", m.name)
			}
		})
	}
	qualityCommand(t, "state", "transition", "build-complete")
	review := func(blocking string) string {
		return "```mulix-review\nreviewer: review fixture reference\nresult: approved\naxes:\n  standards: approved\n  spec: approved\nblocking: " + blocking + "\n```\n"
	}
	// The acceptance mapping is required and may name only tests a task
	// registered, or final-only Karate scenarios.
	for _, tc := range []struct{ mapping, diagnostic string }{
		{"", "## Acceptance mapping"},
		{"## Acceptance mapping\n\n- AC-001: `final` `fixture#TestFinal`\n\n", "no task registered"},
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
	// Verify names the tasks that close without a RED (ADR 0011).
	if out := qualityCommand(t, "verify"); !strings.Contains(out, "Tasks closed by CHECK, without a RED; weigh each reason:\n- Task 2: CHECK "+check+": "+issueCheckReason+"\n") || strings.Contains(out, "- Task 1: CHECK") {
		t.Fatalf("verify did not list the CHECK-closed tasks:\n%s", out)
	}
	if report := trackerRead(t, filepath.Join(root, s.ReportPath)); !strings.Contains(report, "#### Acceptance mapping results\n\n- AC-001: pass (`unit` `fixture#TestValue`)\n") {
		t.Fatalf("verify did not append the acceptance results:\n%s", report)
	}
	loaded, err := state.Load(root, s.Change)
	if err != nil {
		t.Fatal(err)
	}
	run, ok := quality.Latest(loaded.QualityRuns, 0, "verify")
	if !ok || !run.Success || loaded.ReportPath != s.ReportPath || len(run.Suites) != 2 || run.Suites[1].ID != "final" || run.Suites[1].Passed != 1 {
		t.Fatalf("missing final suite or pinned report: %+v, report %s", run, loaded.ReportPath)
	}
	report := read(s.ReportPath)
	for _, input := range []struct{ path, body string }{{s.SpecPath, read(s.SpecPath)}, {first, firstBody}, {second, secondBody}} {
		if !strings.Contains(report, input.path) || !strings.Contains(report, quality.Digest([]byte(input.body))) {
			t.Errorf("report lacks verified input path or digest for %s:\n%s", input.path, report)
		}
	}
	// The report keeps the verify summary; task receipts live only in state.
	for _, receipt := range loaded.QualityRuns {
		if strings.Contains(report, receipt.ID) != (receipt.Task == 0) {
			t.Errorf("report and receipt %s (task %d) disagree", receipt.ID, receipt.Task)
		}
	}
	recordFixtureReview(t)
	qualityCommand(t, "state", "transition", "verify-pass")
	qualityCommand(t, "state", "set", "archive_confirmation", "confirmed")
	p := loaded.QualityProject(root)
	for _, m := range mutations {
		t.Run("final receipt "+m.name, func(t *testing.T) {
			m.mutate()
			defer m.reset()
			c, err := quality.LoadContract(p)
			if err != nil {
				t.Fatalf("fixture mutation must leave a valid contract: %v", err)
			}
			current, err := quality.Fingerprint(p, c, 0)
			if err != nil || current.Contract == run.Snapshot.Contract || current.Source != run.Snapshot.Source {
				t.Fatalf("task mutation did not change only the contract inputs: %+v %v", current, err)
			}
			if err := quality.ValidateVerification(p, c, loaded.QualityRuns, s.ReportPath); err == nil {
				t.Fatal("old final receipt accepted independently of task receipt checks")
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
		t.Fatalf("a remapped acceptance criterion kept the final receipt: %v\n%s", err, out)
	}
	qualityCLIFile(t, root, s.ReportPath, report+"\nModified after execution.\n")
	if out, err := runPresetCLI(t, "state", "transition", "archived"); err == nil || !strings.Contains(out, "verification report changed after execution") {
		t.Fatalf("edited report accepted: %v\n%s", err, out)
	}
	qualityCLIFile(t, root, s.ReportPath, report)
	prepareLocalArchiveFixture(t, root)
	qualityCLIFile(t, root, ledger, read(ledger)+"\nA progress note unrelated to the verified inputs.\n")
	qualityCommand(t, "state", "transition", "archived")
	for _, rel := range []string{"docs/changes/issue", ".mulix/.runtime/issue/tasks.md", s.TasksDir + "/tasks.md"} {
		if _, err := os.Stat(filepath.Join(root, rel)); !os.IsNotExist(err) {
			t.Errorf("native execution created a legacy artifact %s: %v", rel, err)
		}
	}
}

// Handoff names the tasks whose receipts ran a suite that has changed since;
// a suite another change adds leaves them alone (ADR 0012).
func TestHandoffListsTasksWhoseSuitesChanged(t *testing.T) {
	root := chdirTemp(t)
	initMulixRoot(t, root)
	setupIssueQualityCLI(t, root, "issue", flow.PhaseBuild)
	issueTaskEvidence(t, root)
	other := "  - id: other\n    command: [go, test, -json, -count=1, ./other]\n    cwd: .\n    format: go-json\n    timeout_seconds: 30\n"
	qualityCLIFile(t, root, quality.PolicyPath, issueTaskPolicy+other)
	if out := qualityCommand(t, "handoff"); strings.Contains(out, "suites changed") || !strings.Contains(out, "Task 1: record") {
		t.Fatalf("an added suite disturbed Task 1's receipt:\n%s", out)
	}
	qualityCLIFile(t, root, quality.PolicyPath, strings.Replace(issueTaskPolicy, "-count=1", "-count=2", 1)+other)
	out := qualityCommand(t, "handoff")
	for _, want := range []string{"suites changed since their receipts: Task 1 (unit)\n", "ran suite unit, whose definition in the quality policy has changed since; take GREEN; its RED stands while the task's test files are unchanged"} {
		if !strings.Contains(out, want) {
			t.Fatalf("handoff did not name the changed suite (%q):\n%s", want, out)
		}
	}
	if strings.Contains(out, "before repeating it") {
		t.Fatalf("handoff asked to repeat the RED:\n%s", out)
	}
}

// A suite in .mulix/quality.d runs task evidence and final verification like
// one in quality.yaml.
func TestQualityDirSuitesRunTaskAndFinalRuns(t *testing.T) {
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
	issueTaskEvidence(t, root)
	qualityCommand(t, issueRunArgs(2, "check", "TestExisting")...)
	check := mustTaskReceipt(t, 2)
	closures := fmt.Sprintf("\n- Task 1: complete\n- Task 2: complete (receipt %s)\n", check)
	qualityCLIFile(t, root, ".mulix/.runtime/issue/sdd/issues/progress.md", "# SDD progress — plan: "+s.TasksDir+closures)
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
	final0, _ := quality.Latest(loaded.QualityRuns, 0, "verify")
	if !slices.ContainsFunc(final0.ArtifactInputs, func(in quality.ArtifactInput) bool { return in.Path == quality.PolicyDir+"/unit.yaml" }) {
		t.Fatalf("the final run did not bind the quality.d file: %+v", final0.ArtifactInputs)
	}
}
