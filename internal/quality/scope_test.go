package quality

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const wholeUnit = `{"name":"fixture#TestValue","status":"pass"}` + "\n"
const notWeb = `{"scope":"none","reason":"no change under web/"}` + "\n"

// scopeFixture is a native change on its own branch off main, with a unit
// suite that always runs whole and a web suite selected by impact. Each
// suite prints what the test gives it and keeps the variables it received.
type scopeFixture struct {
	t      *testing.T
	p      Project
	policy Policy
	dir    string
}

func newScopeFixture(t *testing.T) *scopeFixture {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("Git is required to compare a change with its base")
	}
	t.Setenv("MULIX_QUALITY_PROCESS", "1")
	f := &scopeFixture{t: t, p: nativeApprovalFixture(t), dir: t.TempDir()}
	t.Setenv("MULIX_QUALITY_PRINT", f.dir)
	f.setPolicy("main", "web/**", "shared")
	put(t, f.p.Root, ".gitignore", "/.mulix/.runtime/\nignored/\n")
	put(t, f.p.Root, "web/app.ts", "export const app = 1\n")
	put(t, f.p.Root, "web/old.ts", "export const old = 1\n")
	fixtureGit(t, f.p, "init", "-q", "-b", "main")
	fixtureGit(t, f.p, "add", "-A")
	fixtureGit(t, f.p, "commit", "-qm", "base")
	fixtureGit(t, f.p, "switch", "-q", "-c", "change")
	put(t, f.p.Root, "value.go", exactValueImplementation+"\n// changed by the change\n")
	fixtureGit(t, f.p, "commit", "-qam", "change the value")
	f.print("unit", wholeUnit)
	f.print("web", notWeb)
	return f
}

func (f *scopeFixture) setPolicy(base string, paths ...string) {
	f.t.Helper()
	exe, err := os.Executable()
	if err != nil {
		f.t.Fatal(err)
	}
	suite := func(id string) Suite {
		return Suite{ID: id, Command: []string{exe, "-test.run=^TestQualityProcess$", "--", id, "print"}, CWD: ".", Format: "json", TimeoutSeconds: 5}
	}
	web := suite("web")
	web.Impact = &Impact{Paths: paths}
	f.policy = Policy{Schema: "mulix.quality.v1", Base: base, Regression: &Regression{Workflow: "ci.yml"}, Suites: []Suite{suite("unit"), web}}
	data, err := yaml.Marshal(f.policy)
	if err != nil {
		f.t.Fatal(err)
	}
	put(f.t, f.p.Root, PolicyPath, string(data))
}

// print sets what a suite writes to stdout.
func (f *scopeFixture) print(suite, out string) {
	f.t.Helper()
	if err := os.WriteFile(filepath.Join(f.dir, suite+".out"), []byte(out), 0600); err != nil {
		f.t.Fatal(err)
	}
}

// received returns the variables a suite last ran with, then forgets them.
func (f *scopeFixture) received(suite string) string {
	f.t.Helper()
	path := filepath.Join(f.dir, suite+".env")
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	_ = os.Remove(path)
	return string(data)
}

func (f *scopeFixture) final(opts RunOptions, records []RunRecord, mapped ...AcceptanceEntry) (RunRecord, error) {
	f.t.Helper()
	if len(mapped) == 0 {
		mapped = []AcceptanceEntry{{Criterion: "AC-001", Suite: "unit", Test: "fixture#TestValue"}}
	}
	c := mustLoadQualityContract(f.t, f.p).ForFinal(records, mapped)
	return RunWith(f.t.Context(), f.p, c, f.policy, 0, "verify", f.t.TempDir(), opts)
}

func requireRunError(t *testing.T, r RunRecord, err error, want ...string) {
	t.Helper()
	if err == nil || r.Success {
		t.Fatalf("the run passed; want failure with %q", want)
	}
	for _, text := range want {
		if !strings.Contains(err.Error(), text) {
			t.Fatalf("error %q lacks %q", err, text)
		}
	}
}

func TestPolicyDeclaresImpact(t *testing.T) {
	const suites = "suites:\n  - id: web\n    command: [web-tests]\n    cwd: .\n    format: json\n"
	const head = "schema: mulix.quality.v1\nregression:\n  workflow: ci.yml\n"
	p := fixture(t)
	put(t, p.Root, PolicyPath, head+"base: origin/main\n"+suites+"    impact:\n      paths: ['web/**', shared, '**/*.css']\n")
	policy, err := LoadPolicy(p.Root)
	if err != nil || policy.Base != "origin/main" || policy.Suites[0].Impact == nil || len(policy.Suites[0].Impact.Paths) != 3 {
		t.Fatalf("impact policy = %+v, %v", policy, err)
	}
	// A base alone is allowed: it selects nothing.
	put(t, p.Root, PolicyPath, head+"base: origin/main\n"+suites)
	if _, err := LoadPolicy(p.Root); err != nil {
		t.Fatal(err)
	}

	impact := func(paths string) string { return suites + "    impact:\n      paths: " + paths + "\n" }
	for name, tc := range map[string]struct{ policy, want string }{
		"no base":          {head + impact("['web/**']"), "needs base"},
		"no regression":    {"schema: mulix.quality.v1\nbase: origin/main\n" + impact("['web/**']"), "final run need not run every test; .mulix/quality.yaml needs regression"},
		"option as base":   {head + "base: --all\n" + impact("['web/**']"), "base"},
		"spaced base":      {head + "base: origin main\n" + impact("['web/**']"), "base"},
		"go-json":          {head + "base: origin/main\n" + strings.Replace(impact("['web/**']"), "format: json", "format: go-json", 1), "only a json suite"},
		"karate":           {head + "base: origin/main\nsuites:\n  - id: api\n    format: karate-jsonl\n    karate:\n      version: " + KarateVersion + "\n      sha256: " + strings.Repeat("a", 64) + "\n    impact:\n      paths: ['api/**']\n", "only a json suite"},
		"no paths":         {head + "base: origin/main\n" + impact("[]"), "at least one path"},
		"empty path":       {head + "base: origin/main\n" + impact("['']"), "pattern"},
		"absolute path":    {head + "base: origin/main\n" + impact("['/web/**']"), "pattern"},
		"parent path":      {head + "base: origin/main\n" + impact("['../web/**']"), "pattern"},
		"trailing slash":   {head + "base: origin/main\n" + impact("['web/']"), "pattern"},
		"negated path":     {head + "base: origin/main\n" + impact("['!web/**']"), "pattern"},
		"backslash":        {head + "base: origin/main\n" + impact("['web\\**']"), "pattern"},
		"bad class":        {head + "base: origin/main\n" + impact("['web/[a']"), "pattern"},
		"partial wildcard": {head + "base: origin/main\n" + impact("['web/**.ts']"), "pattern"},
		"unknown field":    {head + "base: origin/main\n" + impact("['web/**']") + "      ignore: [docs]\n", "ignore"},
	} {
		t.Run(name, func(t *testing.T) {
			put(t, p.Root, PolicyPath, tc.policy)
			if _, err := LoadPolicy(p.Root); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("policy error = %v, want %q", err, tc.want)
			}
		})
	}
}

// A pattern that matches a directory covers everything in it, so naming a
// directory never quietly covers nothing.
func TestImpactPathsCoverChangedFiles(t *testing.T) {
	for _, tc := range []struct {
		pattern, file string
		want          bool
	}{
		{"web/**", "web/app.ts", true},
		{"web/**", "web/deep/er/app.ts", true},
		{"web/**", "website/app.ts", false},
		{"web/**", "api/web/app.ts", false},
		{"web", "web/deep/app.ts", true},
		{"web", "web", true},
		{"web/app.ts", "web/app.ts", true},
		{"web/app.ts", "web/app.tsx", false},
		{"**/*.css", "main.css", true},
		{"**/*.css", "web/deep/main.css", true},
		{"**/*.css", "web/main.css.ts", false},
		{"web/*/api", "web/a/api/x.ts", true},
		{"web/*/api", "web/a/b/api/x.ts", false},
		{"web/**/api/*.ts", "web/a/b/api/x.ts", true},
		{"*.md", "README.md", true},
		{"*.md", "docs/README.md", false},
		{"**", "anything/at/all", true},
		{"前端/**", "前端/应用.ts", true},
	} {
		i := Impact{Paths: []string{"unrelated", tc.pattern}}
		if got := len(i.touched([]string{tc.file})) == 1; got != tc.want {
			t.Errorf("%q covers %q = %v, want %v", tc.pattern, tc.file, got, tc.want)
		}
	}
}

func TestParseResultsReadsOneScopeLine(t *testing.T) {
	tests, scope, err := parseResults([]byte(`{"scope":"selected","reason":" web/\n and api/ "}`+"\n"+wholeUnit), "json")
	if err != nil || len(tests) != 1 || scope == nil || scope.Scope != ScopeSelected || scope.Reason != "web/ and api/" {
		t.Fatalf("scope = %+v, tests %+v, %v", scope, tests, err)
	}
	// A result that happens to carry a scope of its own stays a result.
	tests, scope, err = parseResults([]byte(`{"name":"a","status":"pass","scope":{"of":"its own"},"reason":7}`+"\n"), "json")
	if err != nil || len(tests) != 1 || scope != nil {
		t.Fatalf("a result's own scope field was read as the suite's: %+v, %+v, %v", scope, tests, err)
	}
	for name, tc := range map[string]struct{ out, want string }{
		"twice":            {notWeb + notWeb, "more than once"},
		"unknown":          {`{"scope":"partial","reason":"x"}`, "whole, selected or none"},
		"not a string":     {`{"scope":1}`, "invalid scope line"},
		"none unexplained": {`{"scope":"none"}`, "needs a reason"},
		"none blank":       {`{"scope":"none","reason":" \n"}`, "needs a reason"},
	} {
		t.Run(name, func(t *testing.T) {
			if _, _, err := parseResults([]byte(tc.out), "json"); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
		})
	}
}

// A suite nothing applies to is recorded and reported as such, never as a
// passing one; a suite that declares no impact runs whole as before.
func TestFinalRunRecordsEachSuitesScope(t *testing.T) {
	f := newScopeFixture(t)
	r, err := f.final(RunOptions{}, nil)
	if err != nil || !r.Success {
		t.Fatalf("final run: %v", err)
	}
	unit, web := suiteByID(t, r, "unit"), suiteByID(t, r, "web")
	if web.Scope != ScopeNone || web.ScopeReason != "no change under web/" || web.Passed != 0 || len(web.Tests) != 0 || web.Error != "" {
		t.Fatalf("web = %+v", web)
	}
	if unit.Scope != "" || unit.Passed != 1 {
		t.Fatalf("unit = %+v", unit)
	}
	base, err := exec.Command("git", "-C", f.p.Root, "rev-parse", "main").Output()
	if err != nil || r.Base != strings.TrimSpace(string(base)) {
		t.Fatalf("recorded base %q, want %s (%v)", r.Base, base, err)
	}
	summary := Summary(r)
	for _, want := range []string{"- Base: " + r.Base + "\n", "- Suite unit: exit 0; passed 1, failed 0, skipped 0\n", "- Suite web: not applicable: no change under web/\n"} {
		if !strings.Contains(summary, want) {
			t.Fatalf("summary lacks %q:\n%s", want, summary)
		}
	}
	if strings.Count(summary, "passed") != 1 {
		t.Fatalf("the summary counts the suite that tested nothing:\n%s", summary)
	}

	f.print("web", `{"scope":"selected","reason":"web/app.ts"}`+"\n"+`{"name":"web#App","status":"pass"}`+"\n")
	if r, err = f.final(RunOptions{}, nil); err != nil || suiteByID(t, r, "web").Scope != ScopeSelected {
		t.Fatalf("selected run: %v %+v", err, r)
	}
	if summary = Summary(r); !strings.Contains(summary, "- Suite web: exit 0; passed 1, failed 0, skipped 0\n  - Scope: selected: web/app.ts\n") {
		t.Fatalf("summary hides the selection:\n%s", summary)
	}
	f.print("web", `{"scope":"whole"}`+"\n"+`{"name":"web#App","status":"pass"}`+"\n")
	if r, err = f.final(RunOptions{}, nil); err != nil || !strings.Contains(Summary(r), "  - Scope: whole\n") {
		t.Fatalf("whole run: %v\n%s", err, Summary(r))
	}
}

// mulix compares the change with its base itself: a suite whose impact paths
// the change touches cannot claim that nothing applies.
func TestNotApplicableIsRefusedWhenTheChangeTouchesTheSuite(t *testing.T) {
	git := func(f *scopeFixture, args ...string) { fixtureGit(f.t, f.p, args...) }
	for name, tc := range map[string]struct {
		edit func(*scopeFixture)
		want []string
	}{
		"committed": {func(f *scopeFixture) {
			put(t, f.p.Root, "web/app.ts", "export const app = 2\n")
			git(f, "commit", "-qam", "change the app")
		}, []string{"web/app.ts"}},
		"unstaged": {func(f *scopeFixture) { put(t, f.p.Root, "web/app.ts", "export const app = 2\n") }, []string{"web/app.ts"}},
		"staged": {func(f *scopeFixture) {
			put(t, f.p.Root, "web/new.ts", "export const fresh = 1\n")
			git(f, "add", "web/new.ts")
		}, []string{"web/new.ts"}},
		"untracked, in a named directory": {func(f *scopeFixture) { put(t, f.p.Root, "shared/deep/测试 file.ts", "export {}\n") }, []string{"shared/deep/测试 file.ts"}},
		"deleted and moved away": {func(f *scopeFixture) {
			git(f, "mv", "web/old.ts", "moved.ts")
			git(f, "rm", "-q", "web/app.ts")
		}, []string{"web/app.ts", "web/old.ts"}},
	} {
		t.Run(name, func(t *testing.T) {
			f := newScopeFixture(t)
			tc.edit(f)
			r, err := f.final(RunOptions{}, nil)
			requireRunError(t, r, err, append(tc.want, "web", "not applicable")...)
			web := suiteByID(t, r, "web")
			if web.passed() || strings.Contains(web.Error, "value.go") || strings.Contains(web.Error, "moved.ts") {
				t.Fatalf("web = %+v", web)
			}
			if summary := Summary(r); strings.Contains(summary, "- Suite web: not applicable") || !strings.Contains(summary, "  - Scope: none: no change under web/\n") {
				t.Fatalf("the summary still calls the suite not applicable:\n%s", summary)
			}
		})
	}

	t.Run("what the target branch gained is not the change's", func(t *testing.T) {
		f := newScopeFixture(t)
		git(f, "switch", "-q", "main")
		put(t, f.p.Root, "web/app.ts", "export const app = 3\n")
		git(f, "commit", "-qam", "someone else's change")
		git(f, "switch", "-q", "change")
		put(t, f.p.Root, "ignored/web.ts", "build output\n")
		if r, err := f.final(RunOptions{}, nil); err != nil || !r.Success {
			t.Fatalf("before merging main: %v", err)
		}
		git(f, "merge", "-q", "--no-edit", "main")
		if r, err := f.final(RunOptions{}, nil); err != nil || !r.Success {
			t.Fatalf("after merging main: %v", err)
		}
	})
}

func TestTouchedFilesAreListedUpToALimit(t *testing.T) {
	var files []string
	for i := range 30 {
		files = append(files, "web/"+string(rune('a'+i%26))+strings.Repeat("x", i)+".ts")
	}
	got := listFiles(files)
	if !strings.Contains(got, files[19]) || strings.Contains(got, files[20]) || !strings.HasSuffix(got, "and 10 more") {
		t.Fatalf("listed %q", got)
	}
}

func TestImpactSuiteMustReportItsScope(t *testing.T) {
	const app = `{"name":"web#App","status":"pass"}` + "\n"
	for name, tc := range map[string]struct{ unit, web, want string }{
		"missing":                     {wholeUnit, app, "web declares impact but reported no scope"},
		"none with a result":          {wholeUnit, notWeb + app, "not applicable but also 1 test result"},
		"selected without a result":   {wholeUnit, `{"scope":"selected","reason":"web/"}` + "\n", "executed no non-skipped tests"},
		"whole with only a skip":      {wholeUnit, `{"scope":"whole"}` + "\n" + `{"name":"web#App","status":"skip"}` + "\n", "executed no non-skipped tests"},
		"scope without a declaration": {wholeUnit + notWeb, notWeb, "unit reports a scope but declares no impact"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newScopeFixture(t)
			f.print("unit", tc.unit)
			f.print("web", tc.web)
			r, err := f.final(RunOptions{}, nil)
			requireRunError(t, r, err, tc.want)
		})
	}
	t.Run("none with a failing exit", func(t *testing.T) {
		f := newScopeFixture(t)
		t.Setenv("MULIX_QUALITY_PRINT_EXIT", "web")
		r, err := f.final(RunOptions{}, nil)
		requireRunError(t, r, err, "suite web failed (exit 3)")
	})
}

// The final run hands a selected suite the tests the change names there, and
// each must run: a criterion mapped to an existing test needs its result.
func TestFinalRunIncludesTheChangesTests(t *testing.T) {
	const app, page = `{"name":"web#App","status":"pass"}` + "\n", `{"name":"web#Page","status":"pass"}` + "\n"
	const selected = `{"scope":"selected","reason":"named tests"}` + "\n"
	f := newScopeFixture(t)
	t.Setenv(IncludeTestsEnv, "stale\nfrom the caller")
	task := RunRecord{Task: 1, Stage: "green", Success: true, Tests: []TestRef{
		{Suite: "web", Test: "web#App", File: "web/app.ts"}, {Suite: "unit", Test: "fixture#TestValue", File: "value_test.go"}}}
	mapping := []AcceptanceEntry{{Criterion: "AC-001", Suite: "web", Test: "web#Page"}, {Criterion: "AC-001", Suite: "web", Test: "web#App"}}

	f.print("web", selected+app+page)
	r, err := f.final(RunOptions{}, []RunRecord{task}, mapping...)
	if err != nil || !r.Success {
		t.Fatalf("final run: %v", err)
	}
	if got := f.received("web"); got != "tests=false \ninclude=true web#App\nweb#Page" {
		t.Fatalf("web received %q", got)
	}
	if got := f.received("unit"); got != "tests=false \ninclude=false " {
		t.Fatalf("unit, which runs whole, received %q", got)
	}
	if len(r.Tests) != 2 || !strings.Contains(Summary(r), "- Named tests: 2 in 1 suite(s), included through MULIX_INCLUDE_TESTS\n") {
		t.Fatalf("the receipt does not name the included tests: %+v\n%s", r.Tests, Summary(r))
	}

	// Absent or skipped, whatever the criterion's other tests did.
	f.print("web", selected+page)
	r, err = f.final(RunOptions{}, []RunRecord{task}, mapping...)
	requireRunError(t, r, err, "did not run: AC-001 `web` `web#App` (absent)")
	f.print("web", selected+page+`{"name":"web#App","status":"skip"}`+"\n")
	r, err = f.final(RunOptions{}, []RunRecord{task}, mapping...)
	requireRunError(t, r, err, "`web` `web#App` (skipped)")
	f.print("web", notWeb)
	r, err = f.final(RunOptions{}, []RunRecord{task}, AcceptanceEntry{Criterion: "AC-001", Suite: "unit", Test: "fixture#TestValue"})
	requireRunError(t, r, err, "did not run: `web` `web#App` (absent)")

	// With no named test there the variable is set, and empty.
	f.received("web")
	if _, err = f.final(RunOptions{}, nil); err != nil || f.received("web") != "tests=false \ninclude=true " {
		t.Fatalf("a suite without named tests: %v", err)
	}
}

func TestTaskAndNamedRunsNeedNoScope(t *testing.T) {
	const app = `{"name":"web#App","status":"pass"}` + "\n"
	f := newScopeFixture(t)
	put(t, f.p.Root, "web/app.ts", "export const app = 2\n")
	for name, out := range map[string]string{"without a scope line": app, "with one": `{"scope":"selected","reason":"named"}` + "\n" + app} {
		t.Run(name, func(t *testing.T) {
			f.print("web", out)
			c := mustLoadQualityContract(t, f.p)
			ref := TestRef{Suite: "web", Test: "web#App", File: "web/app.ts"}
			run, err := c.ForRun(f.p, 1, "green", []TestRef{ref}, "")
			if err != nil {
				t.Fatal(err)
			}
			r, err := Run(t.Context(), f.p, run, f.policy, 1, "green", t.TempDir())
			if err != nil || suiteByID(t, r, "web").Scope != "" || r.Base != "" {
				t.Fatalf("task run: %v %+v", err, r)
			}
			if got := f.received("web"); got != "tests=true web#App\ninclude=false " {
				t.Fatalf("web received %q", got)
			}
			named, err := c.ForNamed([]RunRecord{r}, []AcceptanceEntry{{Criterion: "AC-001", Suite: "web", Test: "web#App"}})
			if err != nil {
				t.Fatal(err)
			}
			if r, err = Run(t.Context(), f.p, named, f.policy, 0, NamedStage, t.TempDir()); err != nil || suiteByID(t, r, "web").Scope != "" {
				t.Fatalf("named run: %v %+v", err, r)
			}
			if got := f.received("web"); got != "tests=true web#App\ninclude=false " {
				t.Fatalf("web received %q", got)
			}
		})
	}
}

// A retry carries a suite's scope over with its result, and runs the suite
// again when the result lacks a test the change names since.
func TestRetryReusesScopedSuites(t *testing.T) {
	const web = `{"scope":"selected","reason":"web/"}` + "\n" + `{"name":"web#App","status":"pass"}` + "\n"
	failedUnit := strings.Replace(wholeUnit, "pass", "skip", 1)
	f := newScopeFixture(t)
	f.print("unit", failedUnit)
	first, err := f.final(RunOptions{}, nil)
	requireRunError(t, first, err, "unit")
	f.received("web")
	f.print("unit", wholeUnit)
	second, err := f.final(RunOptions{Previous: &first}, nil)
	if err != nil || f.received("web") != "" {
		t.Fatalf("the retry ran web again: %v", err)
	}
	if got := ReusedSuites(second); !slices.Equal(got, []string{"web (not applicable)"}) {
		t.Fatalf("reused = %q", got)
	}
	if summary := Summary(second); !strings.Contains(summary, "- Suite web: not applicable: no change under web/ (reused from run "+first.ID) {
		t.Fatalf("summary:\n%s", summary)
	}

	f.print("unit", failedUnit)
	f.print("web", web)
	first, _ = f.final(RunOptions{}, nil)
	f.received("web")
	second, _ = f.final(RunOptions{Previous: &first}, nil)
	if f.received("web") != "" || !strings.Contains(Summary(second), "(reused from run "+first.ID) || !strings.Contains(Summary(second), "  - Scope: selected: web/\n") {
		t.Fatalf("the retry did not carry the selection over:\n%s", Summary(second))
	}
	// The mapping now names a test the earlier selection left out.
	f.print("unit", wholeUnit)
	f.print("web", web+`{"name":"web#Page","status":"pass"}`+"\n")
	third, err := f.final(RunOptions{Previous: &first}, nil, AcceptanceEntry{Criterion: "AC-001", Suite: "web", Test: "web#Page"})
	if err != nil || len(ReusedSuites(third)) != 0 || f.received("web") == "" {
		t.Fatalf("the retry reused a selection without the mapped test: %v %v", err, ReusedSuites(third))
	}
}

func TestFinalRunNeedsAReadableBase(t *testing.T) {
	f := newScopeFixture(t)
	f.setPolicy("origin/gone", "web/**")
	r, err := f.final(RunOptions{}, nil)
	requireRunError(t, r, err, `base "origin/gone"`, "fetch")
	if len(r.Suites) != 0 {
		t.Fatalf("suites ran without a base: %+v", r.Suites)
	}
	fixtureGit(t, f.p, "checkout", "-q", "--orphan", "unrelated")
	fixtureGit(t, f.p, "commit", "-qam", "unrelated")
	fixtureGit(t, f.p, "switch", "-q", "change")
	if _, err := ChangeBase(t.Context(), f.p.Root, Policy{Base: "unrelated", Suites: f.policy.Suites}); err == nil || !strings.Contains(err.Error(), "no common") {
		t.Fatalf("unrelated base: %v", err)
	}
	// Without a suite that selects by impact, nothing reads the base.
	if base, err := ChangeBase(t.Context(), f.p.Root, Policy{Base: "origin/gone", Suites: f.policy.Suites[:1]}); base != "" || err != nil {
		t.Fatalf("unused base: %q, %v", base, err)
	}
}

// A plan that declares its tests has no registered ones: its cases are what
// a selected suite must include.
func TestLegacyFinalRunIncludesDeclaredCases(t *testing.T) {
	c := Contract{Cases: []Case{{ID: "TC-001", Task: 1, Suite: "web", Test: "web#App"}, {ID: "TC-002", Task: 1, Suite: "unit", Test: "fixture#TestValue"}}}
	s := Suite{ID: "web", Format: "json", Impact: &Impact{Paths: []string{"web/**"}}}
	env, err := suiteEnv([]string{"PATH=/bin", IncludeTestsEnv + "=stale"}, c, s, 0, "verify")
	if err != nil || !slices.Equal(env, []string{"PATH=/bin", IncludeTestsEnv + "=web#App"}) {
		t.Fatalf("env = %q, %v", env, err)
	}
	if c.ForFinal(nil, nil).included != nil {
		t.Fatal("a legacy contract registered tests")
	}
}

// The receipt itself must be consistent: an edited one is not evidence.
func TestScopedReceiptsAreJudgedAgain(t *testing.T) {
	f := newScopeFixture(t)
	r, err := f.final(RunOptions{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	c := mustLoadQualityContract(t, f.p)
	if err := outcome(c, r); err != nil {
		t.Fatal(err)
	}
	for name, edit := range map[string]func(*SuiteResult){
		"no reason":    func(s *SuiteResult) { s.ScopeReason = "" },
		"with a test":  func(s *SuiteResult) { s.Tests, s.Passed = []TestResult{{Name: "web#App", Status: "pass"}}, 1 },
		"scope erased": func(s *SuiteResult) { s.Scope = "" },
		"unknown":      func(s *SuiteResult) { s.Scope = "partial" },
	} {
		t.Run(name, func(t *testing.T) {
			edited := r
			edited.Suites = slices.Clone(r.Suites)
			edit(&edited.Suites[1])
			if err := outcome(c, edited); err == nil {
				t.Fatalf("accepted %+v", edited.Suites[1])
			}
		})
	}
	// A suite with results but no scope passes judge, not the policy check.
	whole := r.Suites[1]
	whole.Scope, whole.ScopeReason = "", ""
	if err := checkScopeRecorded(f.policy.Suites[1], whole); err == nil || !strings.Contains(err.Error(), "web") {
		t.Fatalf("an impact suite without a recorded scope was accepted: %v", err)
	}
	if err := checkScopeRecorded(f.policy.Suites[0], r.Suites[0]); err != nil {
		t.Fatal(err)
	}
}
