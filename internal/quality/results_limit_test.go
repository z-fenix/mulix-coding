package quality

import (
	"fmt"
	"strings"
	"testing"
)

// One suite may hold far more tests than the 20000 it once was held to: a real
// project outgrew that and could record no full run any more. The bound stays,
// so that a runaway command still ends with an error of its own.
func TestASuiteReportsUpToTheLimitOfResults(t *testing.T) {
	var lines strings.Builder
	for i := range maxSuiteResults {
		fmt.Fprintf(&lines, "{\"name\":\"t%d\",\"status\":\"pass\"}\n", i)
	}
	out, err := parseResults([]byte(lines.String()), "json")
	if err != nil || len(out.tests) != 100000 {
		t.Fatalf("%d results read, %v; want all 100000", len(out.tests), err)
	}
	lines.WriteString(`{"name":"one more","status":"pass"}` + "\n")
	if _, err := parseResults([]byte(lines.String()), "json"); err == nil || !strings.Contains(err.Error(), "too many test results in one suite") {
		t.Fatalf("one result over the limit: %v", err)
	}
}

func TestAKarateSuiteReportsUpToTheLimitOfScenarios(t *testing.T) {
	const enter = `{"type":"SCENARIO_ENTER","data":{"feature":"a.feature","name":"s%d","refId":"r%d","executionIndex":1,"callDepth":0}}` + "\n"
	var lines strings.Builder
	lines.WriteString(`{"type":"SUITE_ENTER","data":{}}` + "\n")
	for i := range maxSuiteResults {
		fmt.Fprintf(&lines, enter, i, i)
	}
	// No scenario was refused: what is wrong is only that none of them ended.
	if _, err := parseKarateEvents([]byte(lines.String()), "/r", []string{"/r/a.feature"}); err == nil || !strings.Contains(err.Error(), "did not complete") {
		t.Fatalf("at the limit: %v", err)
	}
	fmt.Fprintf(&lines, enter, maxSuiteResults, maxSuiteResults)
	if _, err := parseKarateEvents([]byte(lines.String()), "/r", []string{"/r/a.feature"}); err == nil || !strings.Contains(err.Error(), "too many Karate scenarios") {
		t.Fatalf("one scenario over the limit: %v", err)
	}
}
