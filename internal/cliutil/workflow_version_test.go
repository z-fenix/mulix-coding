package cliutil

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/state"
)

// A change records its workflow version when it is registered: new changes
// follow v2. State that records v1, or no version (written before versions
// existed), follows the retired v1 flow and no longer loads.
func TestWorkflowVersionIsPinnedAtRegistration(t *testing.T) {
	root := chdirTemp(t)
	initTrackedMulixRoot(t, root)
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

	expectWorkflow("v3")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`(?m)^workflow: v3$`).Match(data) {
		t.Fatalf("state file should pin workflow v3:\n%s", data)
	}

	if out, err := runPresetCLI(t, "state", "set", "workflow", "v1"); err == nil {
		t.Fatalf("state set workflow must be rejected, got: %s", out)
	}
	if after, _ := os.ReadFile(path); string(after) != string(data) {
		t.Fatal("rejected workflow change rewrote the state file")
	}

	for _, retired := range [][]byte{
		regexp.MustCompile(`(?m)^workflow: v3\n`).ReplaceAll(data, nil),
		regexp.MustCompile(`(?m)^workflow: v3$`).ReplaceAll(data, []byte("workflow: v1")),
		// v1-only fields must not hide the reason behind a strict decode error.
		regexp.MustCompile(`(?m)^workflow: v3\n`).ReplaceAll(data, []byte("clarify_skipped: true\n")),
	} {
		if err := os.WriteFile(path, retired, 0o644); err != nil {
			t.Fatal(err)
		}
		out, err := runPresetCLI(t, "state", "show")
		if err == nil || !strings.Contains(err.Error(), "follows workflow v1, which this mulix no longer supports") || !strings.Contains(err.Error(), "finish the change with an earlier mulix release") {
			t.Fatalf("a retired v1 change must fail to load with the reason, got err=%v out=%s", err, out)
		}
	}

	unknown := regexp.MustCompile(`(?m)^workflow: v3$`).ReplaceAll(data, []byte("workflow: v9"))
	if err := os.WriteFile(path, unknown, 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := runPresetCLI(t, "state", "show")
	if err == nil || !strings.Contains(err.Error(), "workflow") {
		t.Fatalf("an unknown workflow version must fail to load, got err=%v out=%s", err, out)
	}
}
