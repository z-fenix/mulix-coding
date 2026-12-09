package scaffold

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/guard"
	"github.com/z-fenix/mulix-coding/internal/quality"
	"github.com/z-fenix/mulix-coding/internal/state"
	"github.com/z-fenix/mulix-coding/internal/tracker"
)

const loopSpec = "# Spec: value returns two\n\n## Problem Statement\n\nNo value.\n\n## Solution\n\nReturn two.\n\n## User Stories\n\n1. As a caller, I want two, so that I can use it.\n\n## Acceptance criteria\n\n- **AC-001** (US 1) Value returns two.\n\n## Implementation Decisions\n\n- None.\n\n## Testing Decisions\n\n- **Value seam**: the function.\n\n## Out of Scope\n\n- None.\n\n## Further Notes\n\n- None.\n"

// loopProject writes a bounded native change in build, at root inside repo,
// with a Go suite whose tests pass.
func loopProject(t *testing.T, root, change string, cards map[string]string) flow.State {
	t.Helper()
	// The context's scratch lives under the system temp root; keep it in the test.
	temp := t.TempDir()
	for _, key := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(key, temp)
	}
	s := flow.New(change, "")
	s.Phase, s.DesignTrack = flow.PhaseBuild, flow.TrackBounded
	s.ArtifactLayout = flow.RuntimeIssuesLayout
	s.Tracker = &tracker.ChangeBinding{Target: tracker.Target{Kind: "markdown"}}
	runtime := ".mulix/.runtime/" + change
	s.SpecPath, s.TasksDir, s.ReportPath = runtime+"/spec.md", runtime+"/issues", runtime+"/report.md"
	files := map[string]string{
		s.SpecPath:            loopSpec,
		".mulix/quality.yaml": "schema: mulix.quality.v1\nsuites:\n  - id: unit\n    format: go-json\n    cwd: .\n    command: [go, test, -json, -count=1, .]\n",
		"go.mod":              "module fixture\n\ngo 1.27.0\n",
		"value.go":            "package fixture\nfunc Value() int { return 2 }\n",
		"value_test.go":       "package fixture\nimport \"testing\"\nfunc TestValue(t *testing.T) { if Value()!=2 { t.Fatal(\"wrong value\") } }\nfunc TestCaller(t *testing.T) { if Value()+1!=3 { t.Fatal(\"wrong total\") } }\n",
		"app/source.go":       "package app\n",
	}
	for name, text := range cards {
		files[s.TasksDir+"/"+name] = text
	}
	for rel, data := range files {
		writeProjectFile(t, root, rel, data)
	}
	if err := os.MkdirAll(filepath.Join(root, s.TasksDir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := state.Save(root, s); err != nil {
		t.Fatal(err)
	}
	if err := state.SetActive(root, s.Change); err != nil {
		t.Fatal(err)
	}
	return s
}

func loopCard(title, extra string) string {
	return "# value: " + title + "\n\n## What to build\n\nConfirm the documented behavior.\n" + extra +
		"\n## Acceptance criteria\n\n- [ ] AC-001 Value returns two.\n\n## Blocked by\n\n" + quality.NoBlockers + "\n"
}

func loopCheck(task, test string) []string {
	return []string{"test", "run", "--task", task, "--stage", "check", "--test", "unit:value_test.go:fixture#" + test, "--reason", "Confirm the documented behavior already works."}
}

func appendLedger(t *testing.T, root, rel, line string) {
	t.Helper()
	f, err := os.OpenFile(filepath.Join(root, filepath.FromSlash(rel)), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(line); err != nil {
		t.Fatal(err)
	}
}

// The build executor's loop needs no script (ADR 0010): a task's first
// mulix test run binds the plan's workspace and writes its ledger, the
// executor appends one completion line per task, and build-complete checks
// those lines against the receipts in state.
func TestBuildLoopLedger(t *testing.T) {
	repo := cliProject(t, HostClaude)
	// The Mulix root may sit below the repository root, and the agent may run
	// from a subdirectory of it.
	root := filepath.Join(repo, "nested project")
	first, second := loopCard("Value is documented", "\n- [ ] **Step 1: Inspect Value**\n"), loopCard("its caller is documented", "")
	s := loopProject(t, root, "native", map[string]string{"01-value.md": first, "02-caller.md": second})
	cwd := filepath.Join(root, "app")
	ws := ".mulix/.runtime/native/sdd/issues"
	ledger := ws + "/progress.md"

	handoff := cliRun(t, cwd, sessionTestBin, "handoff")
	if !strings.Contains(handoff, "Task 1: ready ("+s.TasksDir+"/01-value.md)") || strings.Contains(handoff, "Restore") {
		t.Fatalf("a fresh build should start Task 1 from its card:\n%s", handoff)
	}
	if out := cliFail(t, cwd, sessionTestBin, "guard", "build-complete"); !strings.Contains(out, "mulix test run --task N") {
		t.Fatalf("the missing workspace should name the run that creates it:\n%s", out)
	}

	cliRun(t, cwd, sessionTestBin, loopCheck("1", "TestValue")...)
	if got := readProjectFile(t, root, ws+"/plan-path"); got != s.TasksDir+"\n" {
		t.Fatalf("wrong workspace marker: %q", got)
	}
	if got := readProjectFile(t, root, ledger); got != "# SDD progress — plan: "+s.TasksDir+"\n\n" {
		t.Fatalf("the first task run should write the ledger's identity line:\n%q", got)
	}
	if got := readProjectFile(t, root, ".mulix/.runtime/native/sdd/.gitignore"); got != "*\n" {
		t.Fatalf("the workspace should ignore itself: %q", got)
	}
	cliRun(t, repo, "git", "check-ignore", "-q", filepath.ToSlash(filepath.Join("nested project", ledger)))

	appendLedger(t, root, ledger, "- Task 1: complete\n")
	if out := cliFail(t, cwd, sessionTestBin, "guard", "build-complete"); !strings.Contains(out, "2") {
		t.Fatalf("Task 2 is still open:\n%s", out)
	}
	cliRun(t, cwd, sessionTestBin, loopCheck("2", "TestCaller")...)
	history := readProjectFile(t, root, ledger)
	if !guard.CompletedTasks(history)[1] || guard.CompletedTasks(history)[2] {
		t.Fatalf("a later task run rewrote the ledger:\n%s", history)
	}
	appendLedger(t, root, ledger, "- Task 2: complete\n")
	cliRun(t, cwd, sessionTestBin, "guard", "build-complete")
	if readProjectFile(t, root, s.TasksDir+"/01-value.md") != first || readProjectFile(t, root, s.TasksDir+"/02-caller.md") != second {
		t.Fatal("the loop rewrote approved task cards")
	}

	// The marker is an exact identity, not a shell string with NULs stripped.
	check := append([]string{sessionTestBin}, loopCheck("1", "TestValue")...)
	writeProjectFile(t, root, ws+"/plan-path", s.TasksDir+"\x00\n")
	cliFail(t, cwd, check[0], check[1:]...)
	// A workspace without its marker is never adopted, and keeps its history.
	if err := os.Remove(filepath.Join(root, filepath.FromSlash(ws), "plan-path")); err != nil {
		t.Fatal(err)
	}
	cliFail(t, cwd, check[0], check[1:]...)
	if after := readProjectFile(t, root, ledger); after != history+"- Task 2: complete\n" {
		t.Fatalf("unbound workspace history was overwritten:\n%s", after)
	}
	if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(ws), "plan-path")); !os.IsNotExist(err) {
		t.Fatalf("a markerless workspace was adopted: %v", err)
	}
}

// A single-task change has no card (ADR 0010): handoff names the spec as
// Task 1, and the loop closes it like any task.
func TestSingleTaskLedger(t *testing.T) {
	root := cliProject(t, HostClaude)
	s := loopProject(t, root, "solo", nil)
	s.SingleTask = true
	if err := state.Save(root, s); err != nil {
		t.Fatal(err)
	}
	if handoff := cliRun(t, root, sessionTestBin, "handoff"); !strings.Contains(handoff, "Task 1: ready ("+s.SpecPath+")") {
		t.Fatalf("Task 1's card should be the spec:\n%s", handoff)
	}
	cliRun(t, root, sessionTestBin, loopCheck("1", "TestValue")...)
	ledger := ".mulix/.runtime/solo/sdd/issues/progress.md"
	if got := readProjectFile(t, root, ledger); !strings.HasPrefix(got, "# SDD progress — plan: "+s.TasksDir+"\n") {
		t.Fatalf("the task run should write the plan's ledger:\n%s", got)
	}
	appendLedger(t, root, ledger, "- Task 1: complete\n")
	cliRun(t, root, sessionTestBin, "guard", "build-complete")
}

// Setup and update leave earlier runtime history alone, byte for byte.
func TestRuntimeArtifactPolicy_UpdatePreservesLegacyRuntime(t *testing.T) {
	const plan = "docs/changes/001-ledger/tasks.md"
	for _, host := range []Host{HostClaude, HostCodex} {
		t.Run(string(host), func(t *testing.T) {
			root := cliProject(t, host)
			history := map[string]string{
				".mulix/active":              "001-ledger\n",
				plan:                         "# Plan\n\n## Task 1: First\n\n- [X] Verified step\n\n## Task 2: Second\n",
				".mulix/.runtime/.gitignore": "# historical ignore file\r\n*/brainstorm/\r\n/_shared/\r\n",
				".mulix/.runtime/001-ledger/brainstorm/old/.last-token":            "private-old-token\n",
				".mulix/.runtime/001-ledger/verification/old.log":                  "historical verification\n",
				".mulix/.runtime/001-ledger/migrations/manifest.json":              "{\"historical\":true}\n",
				".mulix/.runtime/_shared/diagnosing-superpowers/session/report.md": "historical diagnosis\n",
				".mulix/.runtime/001-ledger/sdd/.gitignore":                        "*\n",
				".mulix/.runtime/001-ledger/sdd/tasks/plan-path":                   plan + "\n",
				".mulix/.runtime/001-ledger/sdd/tasks/progress.md":                 "# SDD ledger — plan: " + plan + "\r\nTask 1: complete (legacy)\r\nRuling: retain original bytes",
			}
			for rel, text := range history {
				writeProjectFile(t, root, rel, text)
			}
			s := flow.New("001-ledger", "")
			s.Phase = flow.PhaseBuild
			if err := state.Save(root, s); err != nil {
				t.Fatal(err)
			}
			if _, err := Init(InitOptions{Root: root, Hosts: []Host{host}}); err != nil {
				t.Fatal(err)
			}
			result, err := Update(UpdateOptions{Root: root})
			if err != nil || result.NeedsAttention() {
				t.Fatalf("update: %+v %v", result, err)
			}
			for rel, want := range history {
				if got := readProjectFile(t, root, rel); got != want {
					t.Errorf("history changed in %s: %q != %q", rel, got, want)
				}
			}
			cliRun(t, root, "git", "check-ignore", "-q", ".mulix/.runtime/001-ledger/brainstorm/old/.last-token")
			cliRun(t, root, "git", "check-ignore", "-q", ".mulix/.runtime/_shared/diagnosing-superpowers/session/report.md")
		})
	}
}
