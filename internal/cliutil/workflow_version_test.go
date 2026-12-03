package cliutil

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/state"
)

// A change records its workflow version when it is registered: new changes
// follow v2, while state written before versions existed reads as v1.
func TestWorkflowVersionIsPinnedAtRegistration(t *testing.T) {
	root := chdirTemp(t)
	initMulixRoot(t, root)
	if out, err := runPresetCLI(t, "new", "pinned flow"); err != nil {
		t.Fatalf("new: %v %s", err, out)
	}
	id, err := state.Active(root)
	if err != nil {
		t.Fatal(err)
	}
	path := state.PathFor(root, id)
	expectWorkflow := func(want string) {
		t.Helper()
		out, err := runPresetCLI(t, "state", "show")
		if err != nil {
			t.Fatalf("state show: %v %s", err, out)
		}
		if !regexp.MustCompile(`(?m)^workflow:\s+` + want + `$`).MatchString(out) {
			t.Errorf("state show should report workflow %s, got:\n%s", want, out)
		}
		out, err = runPresetCLI(t, "handoff")
		if err != nil {
			t.Fatalf("handoff: %v %s", err, out)
		}
		if !strings.Contains(out, "workflow: "+want+"\n") {
			t.Errorf("handoff should report workflow %s, got:\n%s", want, out)
		}
	}

	expectWorkflow("v2")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`(?m)^workflow: v2$`).Match(data) {
		t.Fatalf("state file should pin workflow v2:\n%s", data)
	}

	if out, err := runPresetCLI(t, "state", "set", "workflow", "v1"); err == nil {
		t.Fatalf("state set workflow must be rejected, got: %s", out)
	}
	if after, _ := os.ReadFile(path); string(after) != string(data) {
		t.Fatal("rejected workflow change rewrote the state file")
	}

	legacy := regexp.MustCompile(`(?m)^workflow: v2\n`).ReplaceAll(data, nil)
	if err := os.WriteFile(path, legacy, 0o644); err != nil {
		t.Fatal(err)
	}
	expectWorkflow("v1")

	unknown := regexp.MustCompile(`(?m)^workflow: v2$`).ReplaceAll(data, []byte("workflow: v9"))
	if err := os.WriteFile(path, unknown, 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := runPresetCLI(t, "state", "show")
	if err == nil || !strings.Contains(err.Error(), "workflow") {
		t.Fatalf("an unknown workflow version must fail to load, got err=%v out=%s", err, out)
	}
}
