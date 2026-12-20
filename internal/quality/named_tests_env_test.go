package quality

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// A task run hands each suite the tests it names there, so the suite can run
// only those; final verification hands none, so every suite runs whole. Either
// way the suite's PWD names its own directory, as exec sets it by default.
func TestTaskRunHandsSuitesTheirNamedTests(t *testing.T) {
	p := nativeApprovalFixture(t)
	policy := processPolicy(t, p, "env")
	out := filepath.Join(t.TempDir(), "env")
	t.Setenv("MULIX_QUALITY_ENV_OUT", out)
	t.Setenv(TestsEnv, "stale\nfrom the caller")
	c := mustLoadQualityContract(t, p)
	received := func() string {
		t.Helper()
		data, err := os.ReadFile(out)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}

	value := TestRef{Suite: "unit", Test: "fixture#TestValue", File: "value_test.go"}
	zero := TestRef{Suite: "unit", Test: "fixture#TestZero", File: "value_test.go"}
	run, err := c.ForRun(p, 1, "green", []TestRef{value, zero}, "")
	if err != nil {
		t.Fatal(err)
	}
	r, err := Run(t.Context(), p, run, policy, 1, "green", t.TempDir())
	if err != nil || !r.Success {
		t.Fatalf("task run: %v %+v", err, r)
	}
	if got := received(); got != "pwd=true\ntrue\nfixture#TestValue\nfixture#TestZero" {
		t.Fatalf("the suite received %q", got)
	}
	if got := SuitesBeyondNamed(r); !slices.Equal(got, []SuiteBreadth{{Suite: "unit", Named: 2, Extra: 1}}) {
		t.Fatalf("breadth = %+v", got)
	}

	verify := c.WithAcceptance([]AcceptanceEntry{{Criterion: "AC-001", Suite: "unit", Test: value.Test}})
	if r, err = Run(t.Context(), p, verify, policy, 0, "verify", t.TempDir()); err != nil || !r.Success {
		t.Fatalf("final run: %v %+v", err, r)
	}
	if got := received(); got != "pwd=true\nfalse\n" {
		t.Fatalf("final verification handed the suite %q", got)
	}
	if got := SuitesBeyondNamed(r); got != nil {
		t.Fatalf("final verification reported breadth %+v", got)
	}
}

func TestSuiteEnvRefusesAMultilineIdentity(t *testing.T) {
	c := Contract{Cases: []Case{{ID: "TC-001", Task: 1, Suite: "unit", Test: "fixture#TestValue\nfixture#TestZero"}}}
	if _, err := suiteEnv(nil, c, Suite{ID: "unit"}, 1, "green"); err == nil || !strings.Contains(err.Error(), "spans lines") {
		t.Fatalf("a multiline identity was handed on: %v", err)
	}
	if _, err := ParseTestRef("unit:value_test.go:fixture#TestValue\nfixture#TestZero"); err == nil || !strings.Contains(err.Error(), "spans lines") {
		t.Fatalf("a multiline --test was accepted: %v", err)
	}
	env, err := suiteEnv([]string{"PATH=/bin", TestsEnv + "=stale"}, Contract{}, Suite{ID: "unit"}, 0, "verify")
	if err != nil || !slices.Equal(env, []string{"PATH=/bin"}) {
		t.Fatalf("final verification env = %q, %v", env, err)
	}
}

func TestSuitesBeyondNamedSkipsKarateAndExactSuites(t *testing.T) {
	r := RunRecord{Task: 1, Tests: []TestRef{{Suite: "unit", Test: "a"}, {Suite: "api", Test: "s"}}, Suites: []SuiteResult{
		{ID: "unit", Tests: []TestResult{{Name: "a"}}},
		{ID: "api", Format: KarateFormat, Tests: []TestResult{{Name: "s"}, {Name: "other"}}},
	}}
	if got := SuitesBeyondNamed(r); got != nil {
		t.Fatalf("breadth = %+v", got)
	}
}
