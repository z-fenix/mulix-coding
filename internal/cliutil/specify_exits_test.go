package cliutil

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/quality"
	"github.com/z-fenix/mulix-coding/internal/state"
)

// Every change follows workflow v3 (AC-001): five phases, no class to record,
// and specify leaves only with a confirmed spec, to tasks or, with a single
// task, straight to build.
func TestEveryChangeFollowsOneFlow(t *testing.T) {
	root := chdirTemp(t)
	qualityCommand(t, "_setup", "--dir", root, "--host", "claude", "--tracker", "markdown")
	register := func(words string) flow.State {
		t.Helper()
		qualityCommand(t, "new", words)
		id, err := state.Active(root)
		if err != nil {
			t.Fatal(err)
		}
		s, err := state.Load(root, id)
		if err != nil {
			t.Fatal(err)
		}
		writeTestFile(t, filepath.Join(root, filepath.FromSlash(s.SpecPath)), valueSpec)
		return s
	}
	load := func(s flow.State) flow.State {
		t.Helper()
		loaded, err := state.Load(root, s.Change)
		if err != nil {
			t.Fatal(err)
		}
		return loaded
	}

	several := register("several tasks")
	if data := trackerRead(t, state.PathFor(root, several.Change)); !strings.Contains(data, "\nworkflow: v3\n") {
		t.Errorf("a new change should follow workflow v3:\n%s", data)
	}
	show := qualityCommand(t, "state", "show")
	if !strings.Contains(show, "  - spec-complete\n  - single-task\n") {
		t.Errorf("specify should offer its two exits:\n%s", show)
	}
	if m := regexp.MustCompile(`(?m)^\s*(design|light|design_track|autonomous|execution|execution_method):.*$`).FindString(show); m != "" {
		t.Errorf("state show still prints %q", m)
	}
	for _, event := range []string{"spec-complete", "single-task"} {
		rejectDeliveryCommand(t, "mulix state set spec_approved true", "state", "transition", event)
	}
	for _, retired := range []string{"design-skipped", "design-approved", "light-ready", "clarify-complete"} {
		rejectDeliveryCommand(t, "is not legal", "state", "transition", retired)
	}
	rejectDeliveryCommand(t, "true|false", "state", "set", "spec_approved", "maybe")
	qualityCommand(t, "state", "set", "spec_approved", "true")
	if show = qualityCommand(t, "state", "show"); !strings.Contains(show, "\nspec_approved: true\n") {
		t.Errorf("state show should report the confirmation:\n%s", show)
	}
	qualityCommand(t, "state", "transition", "spec-complete")
	if s := load(several); s.Phase != flow.PhaseTasks || s.SingleTask || !s.SpecApproved {
		t.Errorf("several tasks go through the tasks phase: %+v", s)
	}
	rejectDeliveryCommand(t, "record spec confirmation in specify", "state", "set", "spec_approved", "false")

	single := register("one task")
	qualityCommand(t, "state", "set", "spec_approved", "true")
	qualityCLIFile(t, root, quality.PolicyPath, issueTaskPolicy)
	qualityCommand(t, "state", "transition", "single-task")
	if s := load(single); s.Phase != flow.PhaseBuild || !s.SingleTask {
		t.Errorf("one task goes straight to build: %+v", s)
	}
}

// v0.9.0 reads no unfinished change of workflow v2 (AC-002): each command
// that would open one names v0.8.0. An archived one stays history that
// mulix status lists by name.
func TestWorkflowV2ChangesAreHistoryOrRefused(t *testing.T) {
	root := chdirTemp(t)
	initMulixRoot(t, root)
	const record = "schema: mulix.state.v2\nworkflow: v2\nchange: %s\nphase: %s\ndesign_track: light\n"
	write := func(change, phase, extra string) string {
		t.Helper()
		path := state.PathFor(root, change)
		writeTestFile(t, path, strings.Replace(strings.Replace(record, "%s", change, 1), "%s", phase, 1)+extra)
		return trackerRead(t, path)
	}
	done := write("002-done", "archive", "archived: true\n")
	if out := qualityCommand(t, "status"); !regexp.MustCompile(`(?m)002-done +archived on workflow v2$`).MatchString(out) {
		t.Errorf("status should name the archived change:\n%s", out)
	}
	open := write("001-open", "design", "")
	if err := state.SetActive(root, "001-open"); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"state", "show"}, {"state", "set", "spec_approved", "true"}, {"state", "transition", "design-approved"},
		{"handoff", "--change", "001-open"}, {"amend", "specify", "--reason", "restart", "--dry-run"},
	} {
		rejectDeliveryCommand(t, "v0.8.0", args...)
	}
	if err := state.ClearActive(root); err != nil {
		t.Fatal(err)
	}
	if out, err := runPresetCLI(t, "status"); err == nil || !strings.Contains(out, "001-open") || !strings.Contains(out, "v0.8.0") || !strings.Contains(out, "archived on workflow v2") {
		t.Errorf("status should say how to finish the open one: %v\n%s", err, out)
	}
	if trackerRead(t, state.PathFor(root, "001-open")) != open || trackerRead(t, state.PathFor(root, "002-done")) != done {
		t.Error("reading a v2 change rewrote it")
	}
	if _, err := os.Stat(filepath.Join(root, ".mulix", "active")); !os.IsNotExist(err) {
		t.Errorf("status selected a change: %v", err)
	}
}
