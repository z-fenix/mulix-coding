package guard

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/quality"
)

const nativeGuardPolicy = "schema: mulix.quality.v1\nsuites:\n  - id: unit\n    command: [go, test, -json, -count=1, ./...]\n    cwd: .\n    format: go-json\n"

func nativeGuardTask(id int, dependency string) string {
	return fmt.Sprintf("## Task %d: Verify the returned value\n\n**Blocked by:** %s\n\n", id, dependency) + "```mulix-tests\n" + fmt.Sprintf(`tasks:
  - number: %[1]d
    kind: verification
    reason: The behavior is already implemented.
cases:
  - id: TC-%03[1]d
    criterion: AC-001
    task: %[1]d
    point: exact result
    given: an existing value provider
    when: Value is called
    then: the result is two
    suite: unit
    test: fixture#TestGuardValue%[1]d
    file: value_test.go
`, id) + "```\n"
}

func nativeGuardTaskPath(s flow.State, id int) string {
	return fmt.Sprintf("%s/%02d-value.md", s.TasksDir, id)
}

func nativeGuardFixture(t *testing.T, dependencies ...string) (root string, s flow.State) {
	t.Helper()
	root = t.TempDir()
	s = flow.New("value", "")
	s.Phase, s.ExecutionMethod = flow.PhaseBuild, flow.ExecInline
	s.ArtifactLayout = flow.RuntimeIssuesLayout
	s.TasksDir = ".mulix/.runtime/value/issues"
	s.SpecPath = ".mulix/.runtime/value/spec.md"
	s.ReportPath = ".mulix/.runtime/value/report.md"
	writeFile(t, root, s.SpecPath, nativeAcceptanceSpec)
	writeFile(t, root, quality.PolicyPath, nativeGuardPolicy)
	writeFile(t, root, "go.mod", "module fixture\n\ngo 1.27.0\n")
	writeFile(t, root, "value.go", "package fixture\nfunc Value() int { return 2 }\n")
	var tests strings.Builder
	tests.WriteString("package fixture\nimport \"testing\"\n")
	for i, dep := range dependencies {
		id := i + 1
		writeFile(t, root, nativeGuardTaskPath(s, id), nativeGuardTask(id, dep))
		fmt.Fprintf(&tests, "func TestGuardValue%d(t *testing.T) { if Value() != 2 { t.Fatal(\"expected Value() to be two\") } }\n", id)
	}
	writeFile(t, root, "value_test.go", tests.String())
	return root, s
}

func runGuardFixtureTest(t *testing.T, root string, s flow.State, id int, stage string) quality.RunRecord {
	t.Helper()
	p := s.QualityProject(root)
	c, err := quality.LoadContract(p)
	if err != nil {
		t.Fatal(err)
	}
	policy, err := quality.LoadPolicy(root)
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := quality.Run(t.Context(), p, c, policy, id, stage, t.TempDir())
	if err != nil {
		t.Fatalf("run %s for Task %d: %v (%+v)", stage, id, err, receipt.Suites)
	}
	return receipt
}

func TestHandoffAndTaskClosureRequireTheOwningLedger(t *testing.T) {
	root, s := nativeGuardFixture(t, "none", "Task 1", "Task 19", "Task 2, Task 2")
	receipt := runGuardFixtureTest(t, root, s, 1, "check")
	s.QualityRuns = []quality.RunRecord{receipt}
	const workspace = ".mulix/.runtime/value/sdd/issues/"
	const ledgerPath = workspace + "progress.md"
	header := "# SDD progress — plan: " + s.TasksDir + "\r\n"
	closeLine := "- Task 1: complete (receipt " + receipt.ID + ")\r\n"

	for _, tt := range []struct {
		name       string
		marker     string
		ledger     string
		statuses   []string
		closureErr string
	}{
		{
			name: "same basename is not workspace ownership", marker: ".mulix/.runtime/other/issues\n", ledger: header + closeLine,
			statuses: []string{"inspect", "blocked", "inspect", "inspect"}, closureErr: "no execution workspace",
		},
		{
			name: "ledger missing", marker: s.TasksDir + "\n",
			statuses: []string{"inspect", "blocked", "inspect", "inspect"}, closureErr: "no ledger",
		},
		{
			name: "wrong ledger owner", marker: s.TasksDir + "\n", ledger: "# SDD progress — plan: .mulix/.runtime/other/issues\n" + closeLine,
			statuses: []string{"inspect", "blocked", "inspect", "inspect"}, closureErr: "does not start with",
		},
		{
			name: "forged completion does not unblock dependency", marker: s.TasksDir + "\n", ledger: header + "- Task 1: complete (receipt " + strings.Repeat("a", 32) + ")\n",
			statuses: []string{"record", "blocked", "inspect", "inspect"}, closureErr: "current receipt",
		},
		{
			name: "current receipt in matching CRLF ledger", marker: s.TasksDir + "\n", ledger: header + closeLine,
			statuses: []string{"complete", "ready", "inspect", "inspect"},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			writeFile(t, root, workspace+"plan-path", tt.marker)
			if tt.ledger != "" {
				writeFile(t, root, ledgerPath, tt.ledger)
			} else if err := os.Remove(filepath.Join(root, filepath.FromSlash(ledgerPath))); err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
			rows, path, note, err := HandoffTasks(root, s)
			if err != nil || len(rows) != 4 {
				t.Fatalf("HandoffTasks = %+v, %v", rows, err)
			}
			var statuses []string
			for i, row := range rows {
				if row.ID != i+1 || row.Path != nativeGuardTaskPath(s, i+1) {
					t.Errorf("handoff lost the task identity: %+v", row)
				}
				statuses = append(statuses, row.Status)
			}
			if !slices.Equal(statuses, tt.statuses) || rows[0].Receipt != receipt.ID || !strings.Contains(rows[2].Note, "Task 19 is not active") || !strings.Contains(rows[3].Note, "Prerequisites are not explicit") {
				t.Fatalf("expected %v and appropriate evidence/prerequisite notes; got %+v", tt.statuses, rows)
			}
			wantPath := ""
			if tt.marker == s.TasksDir+"\n" {
				wantPath = ledgerPath
			}
			if path != wantPath {
				t.Fatalf("handoff ledger path = %q, want %q", path, wantPath)
			}
			if (note != "") != (tt.statuses[0] == "inspect") {
				t.Errorf("owning ledger availability reported incorrectly: %q", note)
			}
			closed, err := ValidateTaskClosure(root, s, 1)
			if tt.closureErr == "" && (err != nil || closed.ID != receipt.ID) || tt.closureErr != "" && (err == nil || !strings.Contains(err.Error(), tt.closureErr)) {
				t.Fatalf("closure = %q, %v; want error containing %q", closed.ID, err, tt.closureErr)
			}
			if tt.ledger != "" {
				after, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(ledgerPath)))
				if err != nil || string(after) != tt.ledger {
					t.Fatalf("inspecting/revalidating the ledger wrote progress: %q, %v", after, err)
				}
			}
		})
	}

	writeFile(t, root, "value.go", "package fixture\nfunc Value() int { return 1 + 1 }\n")
	if _, err := ValidateTaskClosure(root, s, 1); err == nil || !strings.Contains(err.Error(), "stale") {
		t.Fatalf("closure accepted a receipt for different source: %v", err)
	}
	rows, _, _, err := HandoffTasks(root, s)
	if err != nil || len(rows) != 4 || rows[0].Status != "complete" || rows[1].Status != "ready" {
		t.Fatalf("previously closed and qualifying work did not survive later source changes: %+v, %v", rows, err)
	}
	writeFile(t, root, ledgerPath, header)
	rows, _, _, err = HandoffTasks(root, s)
	if err != nil || len(rows) != 4 || rows[0].Status != "ready" || !strings.Contains(rows[0].Note, "stale for closure") || rows[1].Status != "blocked" {
		t.Fatalf("unclosed historical receipt was treated as closure: %+v, %v", rows, err)
	}
	if err := os.Remove(filepath.Join(root, "value_test.go")); err != nil {
		t.Fatal(err)
	}
	rows, _, _, err = HandoffTasks(root, s)
	if err != nil || len(rows) != 4 || rows[0].Status != "inspect" || !strings.Contains(rows[0].Note, "could not be fingerprinted") {
		t.Fatalf("missing mapped test input was treated as ready: %+v, %v", rows, err)
	}
}

func TestLegacyHandoffDoesNotTreatLedgerOrRecordedREDAsCompletion(t *testing.T) {
	root := t.TempDir()
	s, ws := buildFixture(t, root, "## Task 1: Change value\n\n**Blocked by:** none\n\n## Task 2: Verify consumer\n\n**Blocked by:** Task 1\n")
	writeFile(t, root, "go.mod", "module fixture\n\ngo 1.27.0\n")
	writeFile(t, root, "value.go", "package fixture\nfunc Value() int { return 1 }\n")
	writeFile(t, root, "value_test.go", `package fixture
import "testing"
func TestValue1(t *testing.T) { if Value() != 2 { t.Fatal("expected new value of two") } }
func TestValue2(t *testing.T) { if Value() < 1 { t.Fatal("consumer requires positive value") } }
`)
	receipt := runGuardFixtureTest(t, root, s, 1, "red")
	s.QualityRuns = []quality.RunRecord{receipt}
	writeFile(t, root, ws+"/progress.md", "# SDD ledger — plan: "+s.TasksPath+"\n- Task 1: complete (commits local-only)\n")
	rows, ledger, note, err := HandoffTasks(root, s)
	if err != nil || len(rows) != 2 || ledger != ws+"/progress.md" || note != "" {
		t.Fatalf("legacy handoff did not read existing ledger: %+v, %q, %q, %v", rows, ledger, note, err)
	}
	if rows[0].Path != s.TasksPath || rows[0].Status != "ready" || rows[0].Receipt != "" || !strings.Contains(rows[0].Note, "Recorded RED "+receipt.ID) || rows[1].Status != "blocked" {
		t.Fatalf("legacy handoff lost RED context or declared task closed without GREEN: %+v", rows)
	}
}
