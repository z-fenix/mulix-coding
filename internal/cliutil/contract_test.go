package cliutil

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/scaffold"
	"github.com/z-fenix/mulix-coding/internal/sessionctx"
)

func writeContractRecord(t *testing.T, root string, contract int) {
	t.Helper()
	body := fmt.Sprintf(`{"schema":"mulix.install.v1","cli_contract":%d,"hosts":[],"files":{}}`, contract)
	if err := os.WriteFile(filepath.Join(root, ".mulix", "install-state.json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestContractCLI_ContextShowPrintsContract(t *testing.T) {
	root, _ := sessionProject(t)
	writeContractRecord(t, root, scaffold.CLIContract)
	out, err := runPresetCLI(t, "context", "show")
	if err != nil {
		t.Fatal(err)
	}
	if want := fmt.Sprintf("cli_contract:  %d\n", scaffold.CLIContract); !strings.HasPrefix(out, want) {
		t.Fatalf("context show does not start with %q: %q", want, out)
	}
}

func TestContractCLI_OlderBinaryRefusesProject(t *testing.T) {
	root, _ := sessionProject(t)
	writeContractRecord(t, root, scaffold.CLIContract+1)
	for _, args := range [][]string{{"context", "show"}, {"context", "show", "--json"}, {"state", "show"}} {
		out, err := runPresetCLI(t, args...)
		if err == nil {
			t.Fatalf("%v ran against a later contract: %q", args, out)
		}
		for _, want := range []string{fmt.Sprintf("CLI contract %d", scaffold.CLIContract+1), "version " + Version, "first on PATH"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("%v error lacks %q: %v", args, want, err)
			}
		}
	}
}

func TestContractHook_OlderBinaryDeniesWritesOnBothHosts(t *testing.T) {
	root, s := sessionProject(t)
	// Legacy mode fails open on context errors; a contract mismatch must not.
	if err := s.SetMode(context.Background(), sessionctx.Legacy); err != nil {
		t.Fatal(err)
	}
	writeContractRecord(t, root, scaffold.CLIContract+1)
	claude := func() []byte { return hookPayload(t, root, "", "Write", filepath.Join(root, "src", "code.go")) }
	payloads := map[string][]byte{
		"claude": claude(),
		"codex":  codexPayload(t, "A", root, codexPatch("*** Add File: src/code.go", "+package code")),
	}
	for name, payload := range payloads {
		out := evaluatePreToolUse(context.Background(), root, payload)
		if out.Decision.Allow || !strings.Contains(out.Decision.Reason, "CLI contract") || out.Decision.Next != contractFix || out.Cause == nil {
			t.Errorf("%s: older binary allowed the write or hid why: %+v", name, out.Decision)
		}
	}
	writeContractRecord(t, root, scaffold.CLIContract)
	if out := evaluatePreToolUse(context.Background(), root, claude()); strings.Contains(out.Decision.Reason, "CLI contract") {
		t.Fatalf("matching contract was refused: %+v", out.Decision)
	}
}

func TestContractSessionStart_OlderBinaryWarns(t *testing.T) {
	root, _ := sessionProject(t)
	writeContractRecord(t, root, scaffold.CLIContract+1)
	payload, _ := json.Marshal(map[string]string{"hook_event_name": "SessionStart", "session_id": "A", "cwd": root})
	var stdout, stderr bytes.Buffer
	if err := runSessionStart(context.Background(), root, "", payload, &stdout, &stderr); err != nil {
		t.Fatal(err)
	}
	if text := stdout.String(); !strings.Contains(text, "CLI contract") || !strings.Contains(text, "read-only") {
		t.Fatalf("session start hid the contract mismatch: %s", text)
	}
}

func TestContractCLI_UnreadableRecordOnlyWarns(t *testing.T) {
	root, _ := sessionProject(t)
	if err := os.WriteFile(filepath.Join(root, ".mulix", "install-state.json"), []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	var diagnostics bytes.Buffer
	if err := requireCLIContract(root, &diagnostics); err != nil || !strings.Contains(diagnostics.String(), "not checked") {
		t.Fatalf("unreadable record: %v %q", err, diagnostics.String())
	}
	if _, err := runPresetCLI(t, "context", "show"); err != nil {
		t.Fatalf("unreadable record blocked context show: %v", err)
	}
}
