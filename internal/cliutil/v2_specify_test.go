package cliutil

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/state"
)

const v2SpecFixture = "# Spec\n\n## Requirements\n\n- FR-001: Value returns two.\n\n## Acceptance\n\n```mulix-acceptance\ncriteria:\n  - id: AC-001\n    requirement: FR-001\n    expected: Value returns exactly two.\n```\n"

// A v2 change asks before it writes, then leaves specify only with a
// recorded classification and spec confirmation. A bounded change goes
// straight to tasks; clarify no longer exists for it.
func TestV2BoundedSpecifyGoesStraightToTasks(t *testing.T) {
	root := chdirTemp(t)
	if out, err := runPresetCLI(t, "_setup", "--dir", root, "--host", "claude", "--tracker", "markdown"); err != nil {
		t.Fatalf("setup: %v %s", err, out)
	}
	if out, err := runPresetCLI(t, "new", "bounded words"); err != nil {
		t.Fatalf("new: %v %s", err, out)
	}
	id, err := state.Active(root)
	if err != nil {
		t.Fatal(err)
	}
	s, err := state.Load(root, id)
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(root, filepath.FromSlash(s.SpecPath)), v2SpecFixture)

	out, err := runPresetCLI(t, "state", "show")
	if err != nil || !strings.Contains(out, "  - spec-complete\n  - design-skipped\n") || strings.Contains(out, "clarify") {
		t.Fatalf("v2 specify offers spec-complete and design-skipped only: %v\n%s", err, out)
	}
	rejectDeliveryCommand(t, "mulix state set design_track bounded", "state", "transition", "design-skipped")
	rejectDeliveryCommand(t, "mulix state set spec_approved true", "state", "transition", "design-skipped")
	rejectDeliveryCommand(t, "is not legal", "state", "transition", "clarify-complete")
	rejectDeliveryCommand(t, "is not legal", "state", "transition", "clarify-skipped")

	if out, err := runPresetCLI(t, "state", "set", "design_track", "bounded"); err != nil {
		t.Fatalf("classify: %v %s", err, out)
	}
	rejectDeliveryCommand(t, "mulix state set spec_approved true", "guard", "design-skipped")
	if out, err := runPresetCLI(t, "state", "set", "spec_approved", "maybe"); err == nil {
		t.Fatalf("spec approval needs an explicit boolean: %s", out)
	}
	if out, err := runPresetCLI(t, "state", "set", "spec_approved", "true"); err != nil {
		t.Fatalf("confirm spec: %v %s", err, out)
	}
	if out, err := runPresetCLI(t, "state", "show"); err != nil || !regexp.MustCompile(`(?m)^spec_approved: true$`).MatchString(out) {
		t.Fatalf("state show reports the spec confirmation: %v\n%s", err, out)
	}
	// An architectural change takes the design exit, not the bounded one.
	if out, err := runPresetCLI(t, "state", "set", "design_track", "architectural"); err != nil {
		t.Fatalf("reclassify: %v %s", err, out)
	}
	rejectDeliveryCommand(t, "design_track bounded", "state", "transition", "design-skipped")
	if out, err := runPresetCLI(t, "state", "set", "design_track", "bounded"); err != nil {
		t.Fatalf("classify: %v %s", err, out)
	}
	rejectDeliveryCommand(t, "design_track architectural", "guard", "spec-complete")
	if out, err := runPresetCLI(t, "state", "transition", "design-skipped"); err != nil {
		t.Fatalf("bounded exit: %v %s", err, out)
	}
	if s, err = state.Load(root, id); err != nil || s.Phase != "tasks" || !s.SpecApproved {
		t.Fatalf("bounded v2 change should reach tasks with its spec confirmation: %+v %v", s, err)
	}
	if out, err := runPresetCLI(t, "state", "set", "spec_approved", "false"); err == nil {
		t.Fatalf("spec confirmation belongs to specify: %s", out)
	}

	// v1 changes keep clarify and cannot record a spec confirmation.
	if out, err := runPresetCLI(t, "new", "older words"); err != nil {
		t.Fatalf("new: %v %s", err, out)
	}
	v1, err := state.Active(root)
	if err != nil {
		t.Fatal(err)
	}
	path := state.PathFor(root, v1)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, regexp.MustCompile(`(?m)^workflow: v2\n`).ReplaceAll(data, nil), 0o644); err != nil {
		t.Fatal(err)
	}
	rejectDeliveryCommand(t, "workflow v2", "state", "set", "spec_approved", "true")
	if out, err := runPresetCLI(t, "state", "show"); err != nil || !strings.Contains(out, "  - spec-complete\n") || strings.Contains(out, "design-skipped") {
		t.Fatalf("v1 specify keeps its single exit: %v\n%s", err, out)
	}
}
