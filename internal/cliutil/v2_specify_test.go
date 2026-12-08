package cliutil

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/state"
)

const v2SpecFixture = nativeSpecHead + "Value returns exactly two." + nativeSpecTail

// legacySpecFixture is the pre-ADR-0009 spec that single-file layouts still read.
const legacySpecFixture = "# Spec\nFR-001: Return the specified value.\n\n```mulix-acceptance\ncriteria:\n  - id: AC-001\n    requirement: FR-001\n    expected: Value returns exactly two.\n```\n"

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
	rejectDeliveryCommand(t, "mulix state set spec_approved true", "state", "transition", "design-skipped")
	rejectDeliveryCommand(t, "is not legal", "state", "transition", "clarify-complete")
	rejectDeliveryCommand(t, "is not legal", "state", "transition", "clarify-skipped")

	// The exit records the track (ADR 0010). A track recorded as
	// architectural only moves up once the spec is confirmed.
	if out, err := runPresetCLI(t, "state", "set", "design_track", "architectural"); err != nil {
		t.Fatalf("classify: %v %s", err, out)
	}
	qualityCommand(t, "state", "set", "spec_approved", "true")
	rejectDeliveryCommand(t, "only moves up", "guard", "design-skipped")
	qualityCommand(t, "state", "set", "spec_approved", "false")
	if out, err := runPresetCLI(t, "state", "set", "design_track", "bounded"); err != nil {
		t.Fatalf("reclassify before confirmation: %v %s", err, out)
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
	if out, err := runPresetCLI(t, "state", "transition", "design-skipped"); err != nil {
		t.Fatalf("bounded exit: %v %s", err, out)
	}
	if s, err = state.Load(root, id); err != nil || s.Phase != "tasks" || !s.SpecApproved || s.DesignTrack != flow.TrackBounded {
		t.Fatalf("bounded v2 change should reach tasks with its spec confirmation: %+v %v", s, err)
	}
	if out, err := runPresetCLI(t, "state", "set", "spec_approved", "false"); err == nil {
		t.Fatalf("spec confirmation belongs to specify: %s", out)
	}

	// A change registered under the retired v1 flow no longer loads.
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
	rejectDeliveryCommand(t, "follows workflow v1", "state", "show")
	if err := os.WriteFile(path, regexp.MustCompile(`(?m)^workflow: v2$`).ReplaceAll(data, []byte("workflow: v1")), 0o644); err != nil {
		t.Fatal(err)
	}
	rejectDeliveryCommand(t, "follows workflow v1", "state", "set", "spec_approved", "true")
}
