package quality

import (
	"slices"
	"strings"
	"testing"
)

func TestParseTestRef(t *testing.T) {
	got, err := ParseTestRef("karate:tests/a.feature:tests/a.feature#Scenario: with colons")
	if err != nil || got != (TestRef{Suite: "karate", File: "tests/a.feature", Test: "tests/a.feature#Scenario: with colons"}) {
		t.Fatalf("ParseTestRef = %+v, %v", got, err)
	}
	for _, arg := range []string{"", "unit", "unit:value_test.go", "unit:value_test.go:", ":value_test.go:x#T", "unit::x#T", "unit:value_test.go: x#T"} {
		if _, err := ParseTestRef(arg); err == nil {
			t.Errorf("ParseTestRef(%q) accepted a malformed test", arg)
		}
	}
}

func TestCompletionStage(t *testing.T) {
	records := []RunRecord{{Task: 1, Stage: "check"}, {Task: 1, Stage: "red"}, {Task: 1, Stage: "green"}, {Task: 2, Stage: "green"}, {Task: 2, Stage: "check"}}
	for _, tc := range []struct {
		task Task
		want string
	}{
		{Task{Number: 1, Kind: "code"}, "green"},
		{Task{Number: 2, Kind: "verification"}, "check"},
		{Task{Number: 1}, "green"}, // native: the latest of GREEN and CHECK
		{Task{Number: 2}, "check"},
		{Task{Number: 3}, "green"},
	} {
		if got := CompletionStage(records, tc.task); got != tc.want {
			t.Errorf("CompletionStage(%+v) = %s, want %s", tc.task, got, tc.want)
		}
	}
}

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
	p := nativeApprovalFixture(t)
	spec := strings.Replace(nativeSpecFixture, "returned unchanged.\n", "returned unchanged.\n- **AC-002** (US 1) Negative values are preserved too.\n", 1)
	put(t, p.Root, p.SpecPath, spec)
	put(t, p.Root, p.TasksDir+"/01-value.md", taskCardFixture("value: values come back unchanged",
		"- [ ] AC-001 The requested value is returned unchanged.\n- [ ] AC-002 Negative values are preserved too.\n"))
	put(t, p.Root, PolicyPath, policyFixture+"  - id: karate\n    format: karate-jsonl\n    karate:\n      version: 2.1.5.RC1\n      sha256: "+strings.Repeat("a", 64)+"\n")
	final := ".mulix/.runtime/001-x/tests/features/final/api.feature"
	put(t, p.Root, final, "Feature: API\n")
	c := mustLoadQualityContract(t, p)
	records := []RunRecord{
		{Task: 1, Stage: "red", Success: true, Tests: []TestRef{{Suite: "unit", Test: "fixture#TestRed"}}},
		{Task: 1, Stage: "green", Success: true, Tests: []TestRef{{Suite: "unit", Test: "fixture#TestValue", File: "value_test.go"}}},
	}
	value := AcceptanceEntry{Criterion: "AC-001", Suite: "unit", Test: "fixture#TestValue"}
	scenario := AcceptanceEntry{Criterion: "AC-002", Suite: "karate", Test: final + "#Negative"}
	if err := CheckAcceptanceMap(p, c, records, []AcceptanceEntry{value, scenario}); err != nil {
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
		{"RED-only test", []AcceptanceEntry{{Criterion: "AC-001", Suite: "unit", Test: "fixture#TestRed"}, scenario}, "no task registered"},
		{"task Karate feature", []AcceptanceEntry{value, {Criterion: "AC-002", Suite: "karate", Test: ".mulix/.runtime/001-x/tests/features/task-1/a.feature#X"}}, "not a final Karate scenario"},
		{"missing final feature", []AcceptanceEntry{value, {Criterion: "AC-002", Suite: "karate", Test: ".mulix/.runtime/001-x/tests/features/final/gone.feature#X"}}, "not a final Karate scenario"},
		{"final scenario in a Go suite", []AcceptanceEntry{value, {Criterion: "AC-002", Suite: "unit", Test: scenario.Test}}, "no task registered"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requireQualityError(t, CheckAcceptanceMap(p, c, records, tc.entries), tc.want)
		})
	}
	failed := slices.Clone(records)
	failed[1].Success = false
	requireQualityError(t, CheckAcceptanceMap(p, c, failed, []AcceptanceEntry{value, scenario}), "no task registered")
}

// The final run judges each acceptance criterion by its mapped tests and
// keeps the mapping in its receipt (ADR 0009).
func TestFinalRunJudgesEachCriterionByItsMapping(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOPROXY", "off")
	t.Setenv("GOTOOLCHAIN", "local")
	t.Setenv("GOFLAGS", "")
	p := nativeApprovalFixture(t)
	c := mustLoadQualityContract(t, p)
	policy, err := LoadPolicy(p.Root)
	if err != nil {
		t.Fatal(err)
	}
	value := AcceptanceEntry{Criterion: "AC-001", Suite: "unit", Test: "fixture#TestValue"}
	r, err := Run(t.Context(), p, c.WithAcceptance([]AcceptanceEntry{{Criterion: "AC-001", Suite: "unit", Test: "fixture#TestGone"}, value}), policy, 0, "verify", t.TempDir())
	if err != nil || !r.Success || len(r.Acceptance) != 2 {
		t.Fatalf("final run with a passing mapped test: %v %+v", err, r)
	}
	if summary := Summary(r); !strings.Contains(summary, "#### Acceptance mapping results\n\n- AC-001: pass (`unit` `fixture#TestValue`)\n") {
		t.Fatalf("summary lacks the acceptance results:\n%s", summary)
	}
	if err := outcome(c, r); err != nil {
		t.Fatalf("the receipt does not carry its own judgement: %v", err)
	}
	r, err = Run(t.Context(), p, c.WithAcceptance([]AcceptanceEntry{{Criterion: "AC-001", Suite: "unit", Test: "fixture#TestGone"}}), policy, 0, "verify", t.TempDir())
	requireQualityError(t, err, "acceptance criteria without a passing mapped test: AC-001")
	if r.Success || !strings.Contains(Summary(r), "- AC-001: no passing mapped test\n") {
		t.Fatalf("failed judgement was not reported: %+v", r)
	}
	_, err = Run(t.Context(), p, c, policy, 0, "verify", t.TempDir())
	requireQualityError(t, err, "without a passing mapped test: AC-001")
}

func TestNativeTaskRunNamesItsTests(t *testing.T) {
	p := nativeApprovalFixture(t)
	c := mustLoadQualityContract(t, p)
	value := TestRef{Suite: "unit", Test: "fixture#TestValue", File: "value_test.go"}
	run, err := c.ForRun(p, 1, "check", []TestRef{value}, "the value path already exists")
	if err != nil {
		t.Fatal(err)
	}
	if got := run.runTests(1); !slices.Equal(got, []TestRef{value}) || run.runReason != "the value path already exists" {
		t.Fatalf("run contract = %+v / %q", got, run.runReason)
	}
	if d := run.declared(); len(d.Cases) != 0 || d.runReason != "" {
		t.Fatalf("declared() kept run additions: %+v", d)
	}
	for _, tc := range []struct {
		name   string
		task   int
		stage  string
		tests  []TestRef
		reason string
		want   string
	}{
		{"unknown task", 9, "red", []TestRef{value}, "", "unknown task 9"},
		{"no tests", 1, "red", nil, "", "--test"},
		{"check without reason", 1, "check", []TestRef{value}, "TBD", "--reason"},
		{"reason on green", 1, "green", []TestRef{value}, "why", "only to a CHECK"},
		{"named twice", 1, "red", []TestRef{value, value}, "", "named twice"},
		{"workflow output", 1, "red", []TestRef{{Suite: "unit", Test: "fixture#TestValue", File: p.ReportPath}}, "", "ordinary project test file"},
		{"escaping path", 1, "red", []TestRef{{Suite: "unit", Test: "fixture#TestValue", File: "../value_test.go"}}, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := c.ForRun(p, tc.task, tc.stage, tc.tests, tc.reason)
			requireQualityError(t, err, tc.want)
		})
	}
	legacy := Project{Root: p.Root, Change: "001-x", SpecPath: "spec.md", TasksPath: "tasks.md"}
	_, err = Contract{}.ForRun(legacy, 1, "red", []TestRef{value}, "")
	requireQualityError(t, err, "declares its tests in the plan")
	policy, err := LoadPolicy(p.Root)
	if err != nil {
		t.Fatal(err)
	}
	_, err = Run(t.Context(), p, c, policy, 1, "red", t.TempDir())
	requireQualityError(t, err, "names its tests")
}
