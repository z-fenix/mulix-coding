package quality

import (
	"strings"
	"testing"
	"time"
)

// The retained report summary names the artifact inputs, each suite's
// identity and digests, and any failure, so a reader can match it to state.
func TestSummaryRecordsInputsSuitesAndFailures(t *testing.T) {
	at := time.Date(2026, 12, 5, 3, 50, 0, 0, time.UTC)
	got := Summary(RunRecord{
		ID: "run-1", Stage: "final", Started: at, Finished: at.Add(time.Minute),
		Snapshot:       Snapshot{Source: "src-digest", Contract: "contract-digest", Tests: "tests-digest", Revision: "abc123"},
		ArtifactInputs: []ArtifactInput{{Path: "bin/mulix", SHA256: "input-digest"}},
		Suites: []SuiteResult{
			{ID: "unit", Command: []string{"go", "test", "./..."}, CWD: ".", ExitCode: 1, Passed: 3, Failed: 1, StdoutDigest: "out", StderrDigest: "err", Error: "1 test failed"},
			{ID: "api", Format: KarateFormat, FeatureFiles: []string{"tests/a.feature"}, EventDigest: "events", StdoutDigest: "out2", StderrDigest: "err2"},
		},
		Error: "mandatory suite failed",
	})
	for _, want := range []string{
		"### Quality run run-1",
		"- Stage: final; task: 0; success: false",
		"- Revision: abc123",
		"- Test inputs: tests-digest",
		`- Input "bin/mulix": SHA-256 input-digest`,
		"- Suite unit: exit 1; passed 3, failed 1, skipped 0",
		`  - Command: ["go" "test" "./..."] (cwd .)`,
		"  - Error: 1 test failed",
		`  - Karate features: ["tests/a.feature"]`,
		"  - events SHA-256: events",
		"  - stdout SHA-256: out2",
		"- Failure: mandatory suite failed",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("summary is missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(Summary(RunRecord{ID: "run-2"}), "- Revision:") {
		t.Error("a run without artifact inputs names no revision")
	}
}
