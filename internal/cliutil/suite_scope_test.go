package cliutil

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/quality"
	"github.com/z-fenix/mulix-coding/internal/state"
)

// TestScopedSuiteProcess is the fixture's web suite: it prints what the test
// put in MULIX_FIXTURE_WEB, or in MULIX_FIXTURE_WEB.base when it runs in the
// checkout MULIX_FIXTURE_BASE names, and fails if a test does. Run as a test it does nothing, and does not skip:
// CI refuses a skip that its policy does not list.
func TestScopedSuiteProcess(t *testing.T) {
	path := os.Getenv("MULIX_FIXTURE_WEB")
	if path == "" || os.Args[len(os.Args)-1] != "web-suite" {
		return
	}
	for tree, dir := range map[string]string{".base": os.Getenv("MULIX_FIXTURE_BASE"), ".regression": os.Getenv("MULIX_FIXTURE_REGRESSION")} {
		if there, err := os.Stat(dir); err == nil {
			if here, err := os.Stat("."); err == nil && os.SameFile(here, there) {
				path += tree
			}
		}
	}
	out, err := os.ReadFile(path)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	// Executions are divided by "---"; the last one repeats.
	if now, rest, more := strings.Cut(string(out), "---\n"); more {
		out = []byte(now)
		_ = os.WriteFile(path, []byte(rest), 0600)
	}
	if want := os.Getenv(quality.IncludeTestsEnv); want != "" {
		out = []byte(strings.ReplaceAll(string(out), "$INCLUDED", want))
	}
	_, _ = os.Stdout.Write(out)
	if strings.Contains(string(out), `"status":"fail"`) {
		os.Exit(1)
	}
	os.Exit(0)
}

// scopedVerifyFixture is the native fixture change on a branch off main, in
// verify, with a web suite selected by impact. web sets what that suite
// prints.
func scopedVerifyFixture(t *testing.T) (root string, s flow.State, git func(args ...string), web func(lines ...string)) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("Git is required to compare a change with its base")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "web.out")
	t.Setenv("MULIX_FIXTURE_WEB", out)
	web = func(lines ...string) {
		t.Helper()
		if err := os.WriteFile(out, []byte(strings.Join(lines, "\n")+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	policy := strings.Replace(issueTaskPolicy, "suites:\n", "base: main\nregression:\n  workflow: ci.yml\nsuites:\n", 1)
	policy = policy[:strings.Index(policy, "  - id: final\n")] +
		fmt.Sprintf("  - id: web\n    command: [%q, '-test.run=^TestScopedSuiteProcess$', --, web-suite]\n    cwd: .\n    format: json\n    timeout_seconds: 60\n    impact:\n      paths: ['web/**']\n", exe)
	root, s = nativeVerifyFixture(t, policy, func(root string) {
		git = func(args ...string) {
			t.Helper()
			cmd := exec.Command("git", append([]string{"-C", root, "-c", "user.name=Mulix Fixture", "-c", "user.email=fixture@example.invalid", "-c", "maintenance.auto=false", "-c", "core.autocrlf=false"}, args...)...)
			cmd.Env = append(cmd.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("git %v: %v\n%s", args, err, out)
			}
		}
		qualityCLIFile(t, root, "web/app.ts", "export const app = 1\n")
		git("init", "-q", "-b", "main")
		git("add", "-A")
		git("commit", "-qm", "base")
		git("switch", "-q", "-c", "change")
	})
	return root, s, git, web
}

const (
	webNone     = `{"scope":"none","reason":"no change under web/"}`
	webSelected = `{"scope":"selected","reason":"named tests and web/app.ts"}`
	webWhole    = `{"scope":"whole","reason":"shared code changed"}`
	webApp      = `{"name":"web#App","status":"pass"}`
)

// The final run reports what each suite covered: nothing applicable is not a
// pass, and mulix checks that claim against the change's files (ADR 0015).
func TestFinalRunReportsSuiteScopes(t *testing.T) {
	root, s, _, web := scopedVerifyFixture(t)
	reportText := func() string { return trackerRead(t, filepath.Join(root, s.ReportPath)) }

	web(webApp)
	rejectDeliveryCommand(t, "suite web declares impact but reported no scope", "verify")

	web(webNone)
	out := qualityCommand(t, "verify")
	const notApplicable = "- Suite web: not applicable: no change under web/; took "
	if !strings.Contains(out, notApplicable) || !strings.Contains(reportText(), notApplicable) || strings.Count(out, "; passed ") != 1 {
		t.Fatalf("the run counts a suite that tested nothing:\n%s", out)
	}
	qualityCLIFile(t, root, s.ReportPath, reportText()+"\n"+fixtureReview)
	recordFixtureReview(t)
	qualityCommand(t, "state", "transition", "verify-pass")
	loaded, err := state.Load(root, s.Change)
	if err != nil {
		t.Fatal(err)
	}
	final := loaded.FinalRun
	if final == nil || len(final.Suites) != 2 || final.Suites[1].Scope != quality.ScopeNone || final.Suites[1].ScopeReason != "no change under web/" {
		t.Fatalf("the run lost the scope: %+v", final)
	}

	// Finishing edits a file the suite covers: the same claim is now false.
	qualityCLIFile(t, root, "web/app.ts", "export const app = 2\n")
	qualityCLIFile(t, root, "web/new.ts", "export const fresh = 1\n")
	rejectDeliveryCommand(t, "web/app.ts, web/new.ts", "verify")
	for _, tc := range []struct{ line, want string }{
		{webSelected, "  - Scope: selected: named tests and web/app.ts\n"},
		{webWhole, "  - Scope: whole: shared code changed\n"},
	} {
		web(tc.line, webApp)
		if out := qualityCommand(t, "verify"); !strings.Contains(out, "- Suite web: exit 0; passed 1, failed 0, skipped 0; took ") || !strings.Contains(out, tc.want) {
			t.Fatalf("the run lost its scope:\n%s", out)
		}
	}
	if report := reportText(); !strings.Contains(report, ": pass; 2 suite(s), 1 not applicable, 1 reused; unstable: web\n") || !strings.Contains(report, "; failed: web\n") {
		t.Fatalf("the report's history hides the scopes:\n%s", report)
	}
}

// A criterion mapped to a test of a selected suite needs that test to run in
// the final run, whatever the change touched.
func TestFinalRunHandsNamedTestsToSelectedSuites(t *testing.T) {
	root, s, _, web := scopedVerifyFixture(t)
	qualityCLIFile(t, root, s.ReportPath, "## Acceptance mapping\n\n- AC-001: `web` `web#Page`; `unit` `fixture#TestValue`\n\n")

	web(webNone)
	rejectDeliveryCommand(t, "did not run: AC-001 `web` `web#Page` (absent)", "verify")
	web(webSelected, webApp)
	rejectDeliveryCommand(t, "did not run: AC-001 `web` `web#Page` (absent)", "verify")
	// The suite runs what MULIX_INCLUDE_TESTS names.
	web(webSelected, webApp, `{"name":"$INCLUDED","status":"pass"}`)
	out := qualityCommand(t, "verify")
	for _, want := range []string{"- Named tests: 1 in 1 suite(s), included through MULIX_INCLUDE_TESTS\n", "- AC-001: pass (`web` `web#Page`; `unit` `fixture#TestValue`)\n"} {
		if !strings.Contains(out, want) {
			t.Fatalf("output lacks %q:\n%s", want, out)
		}
	}
}

// A base this clone does not have is not a test result: nothing is recorded.
func TestMissingBaseLeavesStateUntouched(t *testing.T) {
	root, s, git, web := scopedVerifyFixture(t)
	web(webNone)
	qualityCommand(t, "verify")
	before, err := state.Load(root, s.Change)
	if err != nil {
		t.Fatal(err)
	}
	git("branch", "-m", "main", "renamed")
	rejectDeliveryCommand(t, `base "main"`, "verify")
	after, err := state.Load(root, s.Change)
	if err != nil {
		t.Fatal(err)
	}
	was, is := before.FinalRun, after.FinalRun
	if !is.Success || is.ID != was.ID || after.VerifyResult != flow.VerifyPass {
		t.Fatalf("a missing base replaced the earlier result: %+v", is)
	}
}
