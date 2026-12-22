package scaffold

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/quality"
	"github.com/z-fenix/mulix-coding/internal/state"
)

const loopSpec = "# Spec: value returns two\n\n## Problem Statement\n\nNo value.\n\n## Solution\n\nReturn two.\n\n## User Stories\n\n1. As a caller, I want two, so that I can use it.\n\n## Acceptance criteria\n\n- **AC-001** (US 1) Value returns two.\n\n## Implementation Decisions\n\n- None.\n\n## Testing Decisions\n\n- **Value seam**: the function.\n\n## Out of Scope\n\n- None.\n\n## Further Notes\n\n- None.\n"

// loopProject writes a change in build, at root inside repo,
// with a Go suite whose tests pass.
func loopProject(t *testing.T, root, change string, cards map[string]string) flow.State {
	t.Helper()
	// The context's scratch lives under the system temp root; keep it in the test.
	temp := t.TempDir()
	for _, key := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(key, temp)
	}
	s := flow.New(change, "")
	if s.SingleTask = cards == nil; !s.SingleTask {
		s.Phase = flow.PhaseTasks
	}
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
	cliRun(t, root, sessionTestBin, "approve")
	s, err := state.Load(root, s.Change)
	if err != nil {
		t.Fatal(err)
	}
	s.Phase = flow.PhaseBuild
	if err := state.Save(root, s); err != nil {
		t.Fatal(err)
	}
	return s
}

func loopCard(title, extra string) string {
	return "# value: " + title + "\n\n## What to build\n\nConfirm the documented behavior.\n" + extra +
		"\n## Acceptance criteria\n\n- [ ] AC-001 Value returns two.\n\n## Blocked by\n\n" + quality.NoBlockers + "\n"
}

// commitWork commits what the fixture changed, as an implementer does.
func commitWork(t *testing.T, repo, message string) string {
	t.Helper()
	cliRun(t, repo, "git", "add", "-A")
	cliRun(t, repo, "git", "-c", "user.name=loop", "-c", "user.email=loop@example.com", "-c", "maintenance.auto=false", "commit", "-q", "--allow-empty", "-m", message)
	return cliRun(t, repo, "git", "rev-parse", "HEAD")
}

// The build executor's loop needs no script or progress file: it commits each
// task, records that commit with mulix task done, and reads where the build
// stands from mulix handoff, also with a cleared context.
func TestBuildLoopRecordsCommits(t *testing.T) {
	repo := cliProject(t, HostClaude)
	// The Mulix root may sit below the repository root, and the agent may run
	// from a subdirectory of it.
	root := filepath.Join(repo, "nested project")
	first, second := loopCard("Value is documented", "\n- [ ] **Step 1: Inspect Value**\n"), loopCard("its caller is documented", "")
	s := loopProject(t, root, "native", map[string]string{"01-value.md": first, "02-caller.md": second})
	cwd := filepath.Join(root, "app")

	if handoff := cliRun(t, cwd, sessionTestBin, "handoff"); !strings.Contains(handoff, "ready: Task 1, Task 2") || !strings.Contains(handoff, s.TasksDir+"/01-value.md") {
		t.Fatalf("a fresh build should start from its cards:\n%s", handoff)
	}
	if out := cliFail(t, cwd, sessionTestBin, "guard", "build-complete"); !strings.Contains(out, "mulix task done 1") || !strings.Contains(out, "mulix task done 2") {
		t.Fatalf("an open plan should name what records its tasks:\n%s", out)
	}

	commit := commitWork(t, repo, "value: documented")
	writeProjectFile(t, root, "app/draft.go", "package app\n")
	if out := cliRun(t, cwd, sessionTestBin, "task", "done", "1"); !strings.Contains(out, commit+" value: documented") || !strings.Contains(out, "app/draft.go") {
		t.Fatalf("task done should name the commit and what it leaves out:\n%s", out)
	}
	if handoff := cliRun(t, cwd, sessionTestBin, "handoff"); !strings.Contains(handoff, "Task 1: complete") || !strings.Contains(handoff, "commit "+commit) || !strings.Contains(handoff, "ready: Task 2\n") {
		t.Fatalf("handoff lost the finished task:\n%s", handoff)
	}
	if out := cliFail(t, cwd, sessionTestBin, "guard", "build-complete"); strings.Contains(out, "Task 1") || !strings.Contains(out, "Task 2 has no recorded commit") {
		t.Fatalf("only Task 2 is still open:\n%s", out)
	}
	commitWork(t, repo, "caller: documented")
	cliRun(t, cwd, sessionTestBin, "task", "done", "2")
	cliRun(t, cwd, sessionTestBin, "guard", "build-complete")
	if readProjectFile(t, root, s.TasksDir+"/01-value.md") != first || readProjectFile(t, root, s.TasksDir+"/02-caller.md") != second {
		t.Fatal("the loop rewrote approved task cards")
	}
	if _, err := os.Stat(filepath.Join(root, ".mulix", ".runtime", "native", "sdd")); !os.IsNotExist(err) {
		t.Fatalf("the loop left an execution workspace: %v", err)
	}
}

// A single-task change has no card: handoff names the spec as
// Task 1, and the loop records it like any task.
func TestSingleTaskIsRecordedLikeAny(t *testing.T) {
	root := cliProject(t, HostClaude)
	s := loopProject(t, root, "solo", nil)
	if handoff := cliRun(t, root, sessionTestBin, "handoff"); !strings.Contains(handoff, "Task 1: ready") || !strings.Contains(handoff, "("+s.SpecPath+")") {
		t.Fatalf("Task 1's card should be the spec:\n%s", handoff)
	}
	commitWork(t, root, "value: done")
	cliRun(t, root, sessionTestBin, "task", "done", "1")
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
