package scaffold

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The contract covers what the installed skills say: an older binary lacks it,
// and must refuse the project instead of failing halfway.
func TestCLIContract_CoversWhatTheSkillsRelyOn(t *testing.T) {
	texts := mulixSkillTexts(t)
	for _, tc := range []struct {
		rel, relies string
		since       int
	}{
		{"skills/mulix-build/SKILL.md", "mulix task done", 11},
		{"skills/mulix-build/references/task-review.md", "mulix tracker close --task", 12},
		{"skills/mulix-verify/SKILL.md", "Blocked on the third re-review", 12},
		{"skills/mulix-verify/references/runs.md", "runs once more by itself", 13},
		{"skills/mulix-archive/references/queue.md", "mulix queue add", 14},
		{"skills/mulix-lead/SKILL.md", "mulix queue run", 14},
	} {
		requireSkillText(t, tc.rel, texts[tc.rel], tc.relies)
		if CLIContract < tc.since {
			t.Errorf("%s relies on %q, which binaries before contract %d lack; the contract is %d", tc.rel, tc.relies, tc.since, CLIContract)
		}
	}
}

func TestCLIContract_SetupRecordsIt(t *testing.T) {
	root := t.TempDir()
	if got, err := ProjectCLIContract(root); err != nil || got != 0 {
		t.Fatalf("no install state: contract %d, %v", got, err)
	}
	if _, err := Init(InitOptions{Root: root}); err != nil {
		t.Fatal(err)
	}
	if got, err := ProjectCLIContract(root); err != nil || got != CLIContract {
		t.Fatalf("after setup: contract %d, %v; want %d", got, err, CLIContract)
	}
	if err := CheckCLIContract(root); err != nil {
		t.Fatal(err)
	}
	if _, err := Update(UpdateOptions{Root: root}); err != nil {
		t.Fatal(err)
	}
	if got, err := ProjectCLIContract(root); err != nil || got != CLIContract {
		t.Fatalf("after update: contract %d, %v; want %d", got, err, CLIContract)
	}
}

func TestCLIContract_PreContractRecordLoadsAndGainsContract(t *testing.T) {
	root := t.TempDir()
	writeProjectFile(t, root, installStateRel, `{"schema":"mulix.install.v1","hosts":[],"files":{}}`)
	if got, err := ProjectCLIContract(root); err != nil || got != 0 {
		t.Fatalf("pre-contract record: contract %d, %v", got, err)
	}
	st, err := loadInstallState(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := saveInstallState(root, st); err != nil {
		t.Fatal(err)
	}
	if got, err := ProjectCLIContract(root); err != nil || got != CLIContract {
		t.Fatalf("saved record: contract %d, %v; want %d", got, err, CLIContract)
	}
}

// Updating a project of an earlier contract raises its record, so the earlier
// mulix refuses it instead of misreading states it does not know.
func TestCLIContract_UpdateRaisesAnEarlierProject(t *testing.T) {
	root := t.TempDir()
	if _, err := Init(InitOptions{Root: root}); err != nil {
		t.Fatal(err)
	}
	rel := filepath.Join(root, filepath.FromSlash(installStateRel))
	body, err := os.ReadFile(rel)
	if err != nil {
		t.Fatal(err)
	}
	current := fmt.Sprintf(`"cli_contract": %d`, CLIContract)
	earlier := strings.Replace(string(body), current, fmt.Sprintf(`"cli_contract": %d`, CLIContract-1), 1)
	if !strings.Contains(string(body), current) {
		t.Fatalf("install state does not record the contract as %s:\n%s", current, body)
	}
	writeProjectFile(t, root, installStateRel, earlier)
	if _, err := Update(UpdateOptions{Root: root}); err != nil {
		t.Fatal(err)
	}
	if got, err := ProjectCLIContract(root); err != nil || got != CLIContract {
		t.Fatalf("after update: contract %d, %v; want %d", got, err, CLIContract)
	}
}

func TestCLIContract_LaterProjectIsRefusedUnchanged(t *testing.T) {
	root := t.TempDir()
	later := CLIContract + 1
	full := writeProjectFile(t, root, installStateRel, fmt.Sprintf(`{"schema":"mulix.install.v1","cli_contract":%d,"hosts":["claude"],"files":{}}`, later))
	before, err := os.ReadFile(full)
	if err != nil {
		t.Fatal(err)
	}
	var contract *ContractError
	if err := CheckCLIContract(root); !errors.As(err, &contract) || contract.Project != later || contract.Binary != CLIContract {
		t.Fatalf("check: %v", err)
	}
	for name, run := range map[string]func() error{
		"load":   func() error { _, err := loadInstallState(root); return err },
		"setup":  func() error { _, err := Init(InitOptions{Root: root}); return err },
		"update": func() error { _, err := Update(UpdateOptions{Root: root}); return err },
	} {
		if err := run(); !errors.As(err, &contract) {
			t.Errorf("%s accepted a later contract: %v", name, err)
		}
	}
	after, err := os.ReadFile(full)
	if err != nil || string(after) != string(before) {
		t.Fatalf("refused project's install state changed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, ".claude")); !os.IsNotExist(err) {
		t.Fatalf("refused setup wrote host files: %v", err)
	}
}

func TestCLIContract_InvalidRecords(t *testing.T) {
	root := t.TempDir()
	writeProjectFile(t, root, installStateRel, `{"schema":"mulix.install.v1","cli_contract":-1,"hosts":[],"files":{}}`)
	if _, err := loadInstallState(root); err == nil {
		t.Fatal("negative contract was accepted")
	}
	writeProjectFile(t, root, installStateRel, "{")
	if _, err := ProjectCLIContract(root); err == nil {
		t.Fatal("malformed record read as no contract")
	}
	var contract *ContractError
	if err := CheckCLIContract(root); err == nil || errors.As(err, &contract) {
		t.Fatalf("malformed record: %v", err)
	}
}
