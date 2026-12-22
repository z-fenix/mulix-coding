package quality

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Only a baseline run hands a suite the tests it repeats there; in the final
// run every suite runs whole, whatever the caller's environment says. Either
// way the suite's PWD names its own directory, as exec sets it by default.
func TestOnlyABaselineRunHandsSuitesNamedTests(t *testing.T) {
	p := fixture(t)
	processPolicy(t, p, "env")
	out := filepath.Join(t.TempDir(), "env")
	t.Setenv("MULIX_QUALITY_ENV_OUT", out)
	t.Setenv(TestsEnv, "stale\nfrom the caller")
	received := func() string {
		t.Helper()
		data, err := os.ReadFile(out)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	if r, err := finalRun(t, p, RunOptions{}, provenByUnit); err != nil || !r.Success {
		t.Fatalf("final run: %v %+v", err, r)
	}
	if got := received(); got != "pwd=true\nfalse\n" {
		t.Fatalf("the final run handed the suite %q", got)
	}
	c := mustLoadQualityContract(t, p)
	c.named = []TestRef{{Suite: "unit", Test: "fixture#TestValue"}, {Suite: "web", Test: "web#App"}, {Suite: "unit", Test: "fixture#TestZero"}}
	if r := executeSuite(t.Context(), p, c, c.Policy().Suites[0], baselineStage, t.TempDir(), "named", Snapshot{}); r.Error != "" {
		t.Fatalf("baseline run: %+v", r)
	}
	if got := received(); got != "pwd=true\ntrue\nfixture#TestValue\nfixture#TestZero" {
		t.Fatalf("the suite received %q", got)
	}
}

func TestSuiteEnvRefusesAMultilineIdentity(t *testing.T) {
	c := Contract{named: []TestRef{{Suite: "unit", Test: "fixture#TestValue\nfixture#TestZero"}}}
	if _, err := suiteEnv(nil, c, Suite{ID: "unit"}, baselineStage); err == nil || !strings.Contains(err.Error(), "spans lines") {
		t.Fatalf("a multiline identity was handed on: %v", err)
	}
	env, err := suiteEnv([]string{"PATH=/bin", TestsEnv + "=stale"}, Contract{}, Suite{ID: "unit"}, finalStage)
	if err != nil || !slices.Equal(env, []string{"PATH=/bin"}) {
		t.Fatalf("final run env = %q, %v", env, err)
	}
}
