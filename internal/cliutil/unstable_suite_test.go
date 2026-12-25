package cliutil

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/scaffold"
)

// A suite that fails and then passes in the same final run gets the change
// through, and the report and whoever merges are told. A project set up for the
// contract before this one goes all the way without an update (AC-001, AC-005,
// AC-006, AC-013).
func TestUnstableSuiteReachesWhoeverMerges(t *testing.T) {
	m := mergedChange{checkout: filepath.Join(t.TempDir(), "base")}
	policy, legacy, _ := legacySuite(t, m.checkout)
	var commit func(string)
	m.f, commit = reviewedForgeChange(t, policy, m.checkout)
	root := m.f.root
	record := filepath.Join(root, ".mulix", "install-state.json")
	now, before := fmt.Sprintf(`"cli_contract": %d`, scaffold.CLIContract), fmt.Sprintf(`"cli_contract": %d`, scaffold.CLIContract-1)
	earlier := strings.Replace(trackerRead(t, record), now, before, 1)
	if !strings.Contains(earlier, before) {
		t.Fatalf("contract %d, install state:\n%s", scaffold.CLIContract, earlier)
	}
	qualityCLIFile(t, root, ".mulix/install-state.json", earlier)

	// go.mod is the target branch's own, so it may hold an unstable test.
	const fails, passes = `{"name":"go.mod::old","status":"fail"}`, `{"name":"go.mod::old","status":"pass"}`
	legacy(fails, "---", passes)
	const unstable = "suite `legacy`: `go.mod::old` failed, then passed when the suite ran again in the same run"
	if out := qualityCommand(t, "verify"); !strings.Contains(out, "\nnote: unstable "+unstable+"\n") || !strings.Contains(out, "- Success: true\n") {
		t.Fatalf("verify does not name the unstable suite:\n%s", out)
	}
	if report := trackerRead(t, filepath.Join(root, m.f.s.ReportPath)); !strings.Contains(report, "  - Unstable: `go.mod::old` failed, then passed") {
		t.Fatalf("the report hides the unstable suite:\n%s", report)
	}
	// A run that ends before any suite runs, here on a mistyped mapping, does
	// not take the mark along: the content is still the same.
	reportPath := filepath.Join(root, m.f.s.ReportPath)
	report := trackerRead(t, reportPath)
	qualityCLIFile(t, root, m.f.s.ReportPath, strings.Replace(report, "`unit` `", "`unti` `", 1))
	if _, err := runPresetCLI(t, "verify"); err == nil || !strings.Contains(err.Error(), "unti") {
		t.Fatalf("verify with a mistyped suite = %v", err)
	}
	qualityCLIFile(t, root, m.f.s.ReportPath, strings.Replace(trackerRead(t, reportPath), "`unti` `", "`unit` `", 1))
	legacy(passes)
	run := m.f.load().SuiteFailures[0].Run
	const again = "suite `legacy`: failed in run "
	if out := qualityCommand(t, "verify"); !strings.Contains(out, "\nnote: unstable "+again+run+" on the same content and passed since\n") {
		t.Fatalf("verify lost the mark:\n%s", out)
	}
	if prepared := m.deliver(t, commit); !strings.Contains(prepared, "Tell whoever merges, in the request body if there is one:\n- Unstable: "+again+run+" on the same content and passed since\n") {
		t.Fatalf("integration prepare hides the unstable suite:\n%s", prepared)
	}
	qualityCommand(t, "state", "transition", "archived")
	if !m.f.load().Archived || trackerRead(t, record) != earlier {
		t.Fatal("the change did not archive in the project as it was")
	}
}

// A failure that stands fails the command, which says why there was no second
// attempt; a suite that did not pass is never named unstable (AC-002, AC-005).
func TestAStandingFailureSaysWhy(t *testing.T) {
	checkout := filepath.Join(t.TempDir(), "base")
	policy, legacy, _ := legacySuite(t, checkout)
	f, _ := reviewedForgeChange(t, policy, checkout)
	legacy(`{"name":"value.go::new","status":"fail"}`, "---", `{"name":"value.go::new","status":"pass"}`)
	out, err := runPresetCLI(t, "verify")
	if err == nil || !strings.Contains(err.Error(), "suite legacy failed (exit 1)") {
		t.Fatalf("verify = %v", err)
	}
	report := trackerRead(t, filepath.Join(f.root, f.s.ReportPath))
	if want := "  - Rerun: none: `value.go::new`: the change touched value.go\n"; !strings.Contains(report, want) || strings.Contains(out, "unstable") {
		t.Fatalf("report lacks %q, or verify calls the suite unstable:\n%s\n%s", want, report, out)
	}
}
