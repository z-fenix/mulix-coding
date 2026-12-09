package cliutil

import (
	"strings"
	"testing"
)

// An agent that reads `mulix --help` must learn that `state transition`
// runs the guard itself, so it does not call `mulix guard` first (ADR 0010).
// guard stays listed: it is the human's read-only diagnosis.
func TestGuardHelpSaysTransitionRunsTheGuard(t *testing.T) {
	help, err := runPresetCLI(t, "--help")
	if err != nil {
		t.Fatal(err)
	}
	var listing string
	for _, line := range strings.Split(help, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "guard ") {
			listing = line
		}
	}
	if !strings.Contains(listing, "state transition runs these itself") {
		t.Errorf("mulix --help guard line = %q, want it to say state transition runs these itself", listing)
	}

	help, err = runPresetCLI(t, "guard", "--help")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(help, "Not needed before a transition") {
		t.Errorf("mulix guard --help does not say it is not needed before a transition:\n%s", help)
	}
}
