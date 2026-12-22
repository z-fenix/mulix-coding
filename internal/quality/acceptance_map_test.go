package quality

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestParseAcceptanceMap(t *testing.T) {
	report := "# Delivery\n\n## Acceptance mapping\n\nEach criterion and the tests that prove it.\n\n" +
		"- AC-001: `unit` `fixture#TestValue`; `karate` `tests/final/a.feature#Get; then check`\n" +
		"- AC-002: `unit` `fixture#TestOther`\n\n```text\n## Acceptance mapping\n- AC-009: nothing\n```\n\n### Quality run x\n\n- Stage: verify\n"
	got, err := ParseAcceptanceMap([]byte(report))
	want := []AcceptanceEntry{
		{Criterion: "AC-001", Suite: "unit", Test: "fixture#TestValue"},
		{Criterion: "AC-001", Suite: "karate", Test: "tests/final/a.feature#Get; then check"},
		{Criterion: "AC-002", Suite: "unit", Test: "fixture#TestOther"},
	}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("ParseAcceptanceMap = %+v, %v", got, err)
	}
	section := "## Acceptance mapping\n\n"
	for _, tc := range []struct{ name, report, want string }{
		{"no section", "# Delivery\n", "exactly one"},
		{"two sections", section + section, "exactly one"},
		{"malformed line", section + "- AC-001 `unit` `x#T`\n", "- AC-NNN"},
		{"no tests", section + "- AC-001: none\n", "pairs"},
		{"bad separator", section + "- AC-001: `unit` `x#T`, `unit` `x#U`\n", "separate tests"},
		{"criterion twice", section + "- AC-001: `unit` `x#T`\n- AC-001: `unit` `x#U`\n", "twice"},
		{"test twice", section + "- AC-001: `unit` `x#T`; `unit` `x#T`\n", "twice"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseAcceptanceMap([]byte(tc.report))
			requireQualityError(t, err, tc.want)
		})
	}
}

func TestCheckAcceptanceMap(t *testing.T) {
	p := fixture(t)
	spec := strings.Replace(specFixture, "returned unchanged.\n", "returned unchanged.\n- **AC-002** (US 1) Negative values are preserved too.\n", 1)
	put(t, p.Root, p.SpecPath, spec)
	put(t, p.Root, p.TasksDir+"/01-value.md", taskCardFixture("value: values come back unchanged",
		"- [ ] AC-001 The requested value is returned unchanged.\n- [ ] AC-002 Negative values are preserved too.\n"))
	put(t, p.Root, PolicyPath, policyFixture+"  - id: karate\n    format: karate-jsonl\n    karate:\n      version: 2.1.5.RC1\n      sha256: "+strings.Repeat("a", 64)+"\n")
	final := ".mulix/.runtime/001-x/tests/features/final/api.feature"
	put(t, p.Root, final, "Feature: API\n")
	c := mustLoadQualityContract(t, p)
	value := AcceptanceEntry{Criterion: "AC-001", Suite: "unit", Test: "fixture#TestValue"}
	scenario := AcceptanceEntry{Criterion: "AC-002", Suite: "karate", Test: final + "#Negative"}
	if err := CheckAcceptanceMap(c, []AcceptanceEntry{value, scenario}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name    string
		entries []AcceptanceEntry
		want    string
	}{
		{"unmapped criteria", nil, "without a mapped test: AC-001, AC-002"},
		{"one unmapped", []AcceptanceEntry{value}, "without a mapped test: AC-002"},
		{"unknown criterion", []AcceptanceEntry{value, scenario, {Criterion: "AC-003", Suite: "unit", Test: "fixture#TestValue"}}, "AC-003, which is not"},
		{"unknown suite", []AcceptanceEntry{{Criterion: "AC-001", Suite: "e2e", Test: "fixture#TestValue"}, scenario}, "unknown suite e2e"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requireQualityError(t, CheckAcceptanceMap(c, tc.entries), tc.want)
		})
	}
}

// Every mapped test must run, and the failure names the one that did not (ADR
// 0017).
func TestFinalRunRunsEveryMappedTest(t *testing.T) {
	p := fixture(t)
	final := func(mode string, mapping ...AcceptanceEntry) (RunRecord, error) {
		t.Helper()
		processPolicy(t, p, mode)
		return finalRun(t, p, RunOptions{}, mapping...)
	}
	entry := func(test string) AcceptanceEntry {
		return AcceptanceEntry{Criterion: "AC-001", Suite: "unit", Test: test}
	}
	t.Setenv("MULIX_QUALITY_ENV_OUT", filepath.Join(t.TempDir(), "env"))

	r, err := final("env", entry("fixture#TestOther"))
	if err != nil || !r.Success {
		t.Fatalf("a mapped test did not prove its criterion: %v", err)
	}
	if summary := Summary(r); !strings.Contains(summary, "- AC-001: pass (`unit` `fixture#TestOther`)\n") {
		t.Fatalf("the report does not name the mapped test:\n%s", summary)
	}

	// One wrong name fails the run even when another mapped test passed, and
	// the failure names the closest test the suite has.
	r, err = final("env", entry("fixture#TestOther"), entry("fixture#TestVlaue"))
	requireQualityError(t, err, "did not run: AC-001 `unit` `fixture#TestVlaue` (absent), closest: `fixture#TestValue`")
	if r.Success || strings.Contains(err.Error(), "fixture#TestOther") {
		t.Fatalf("the failure should name only the absent test: %v", err)
	}
	if _, err = final("env", entry("fixture#TestSomethingElseEntirely")); err == nil || strings.Contains(err.Error(), "closest") {
		t.Fatalf("a test the suite has nothing like was explained away: %v", err)
	}
	// A suite that ran nothing still names the test it was asked for.
	r, err = final("empty", entry("fixture#TestGone"))
	requireQualityError(t, err, "did not run: AC-001 `unit` `fixture#TestGone` (absent)")
	if !strings.Contains(Summary(r), "- AC-001: no passing mapped test (`unit` `fixture#TestGone` absent)\n") {
		t.Fatalf("the report hides the absent test:\n%s", Summary(r))
	}
	_, err = final("skip", entry("fixture#TestValue"))
	requireQualityError(t, err, "did not run: AC-001 `unit` `fixture#TestValue` (skipped)")
	// A suite that failed for its own reasons says nothing about the names.
	_, err = final("malformed", entry("fixture#TestValue"))
	requireQualityError(t, err, "invalid test JSON")
	if strings.Contains(err.Error(), "did not run") {
		t.Fatalf("a broken suite blamed the mapping: %v", err)
	}
	_, err = final("fail", entry("fixture#TestValue"))
	requireQualityError(t, err, "suite unit failed")
}

// The final run judges each acceptance criterion by its mapped tests and
// keeps the mapping in its receipt (ADR 0009).
func TestFinalRunJudgesEachCriterionByItsMapping(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOPROXY", "off")
	t.Setenv("GOTOOLCHAIN", "local")
	t.Setenv("GOFLAGS", "")
	p := fixture(t)
	c := mustLoadQualityContract(t, p)
	value := AcceptanceEntry{Criterion: "AC-001", Suite: "unit", Test: "fixture#TestValue"}
	gone := AcceptanceEntry{Criterion: "AC-001", Suite: "unit", Test: "fixture#TestGone"}
	r, err := finalRun(t, p, RunOptions{}, value)
	if err != nil || !r.Success || len(r.Acceptance) != 1 {
		t.Fatalf("final run with a passing mapped test: %v %+v", err, r)
	}
	if summary := Summary(r); !strings.Contains(summary, "#### Acceptance mapping results\n\n- AC-001: pass (`unit` `fixture#TestValue`)\n") {
		t.Fatalf("summary lacks the acceptance results:\n%s", summary)
	}
	if err := outcome(c, r); err != nil {
		t.Fatalf("the receipt does not carry its own judgement: %v", err)
	}
	// An earlier mulix passed a final run although one of a criterion's mapped
	// tests never ran; that receipt keeps its judgement (ADR 0017).
	earlier := r
	earlier.Acceptance = []AcceptanceEntry{gone, value}
	if err := outcome(c, earlier); err != nil {
		t.Fatalf("an earlier receipt was judged by the new rule: %v", err)
	}
	r, err = finalRun(t, p, RunOptions{}, gone)
	requireQualityError(t, err, "acceptance criteria without a passing mapped test: AC-001")
	if r.Success || !strings.Contains(Summary(r), "- AC-001: no passing mapped test (`unit` `fixture#TestGone` absent)\n") {
		t.Fatalf("failed judgement was not reported: %+v", r)
	}
	_, err = finalRun(t, p, RunOptions{})
	requireQualityError(t, err, "without a passing mapped test: AC-001")
}
