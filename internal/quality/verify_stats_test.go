package quality

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// scripts/verify_stats.py reads the reports this package writes. Its test
// counts this file, and this test keeps the file what mulix writes: when the
// report's format changes, change the script too.
func TestVerifyStatsReadsTheCurrentReportFormat(t *testing.T) {
	owed := OwedSuite{Suite: "stack", Reason: "no stack here", Preflight: "exited 3"}
	unit := SuiteResult{ID: "unit", Passed: 3, Seconds: 12.3, FirstAttempt: &FirstAttempt{Failed: []string{"tests/test_a.py::test_b"}, Seconds: 9}}
	broken := SuiteResult{ID: "api", ExitCode: 1, Passed: 1, Failed: 1, Seconds: 30}
	left := SuiteResult{ID: "stack", ExitCode: -1, Owed: &owed}
	reused := unit
	reused.ReusedFrom, reused.ReusedStarted = "run2", time.Date(2026, 12, 15, 1, 2, 3, 0, time.UTC)
	slow := SuiteResult{ID: "api", ExitCode: -1, Incomplete: IncompleteTimeout, Error: "timed out after 90s", Passed: 1, Seconds: 90}
	fixed := SuiteResult{ID: "api", Passed: 2, Seconds: 61.5, FailedBefore: "run2"}
	settled := unit
	settled.FirstAttempt, settled.FailedBefore, settled.PassedSince = nil, "run2", true
	none := SuiteResult{ID: "web", Scope: ScopeNone, ScopeReason: "no change under web/", Seconds: 0.4}

	report := []byte("# Report\n\n## Final run failures\n\n- `run1`: environment: the database was down\n- `run2`: api: change: AC-002 broke\n\n" + reviewFence)
	for i, r := range []RunRecord{
		reportRun("run1", false),
		reportRun("run2", false, unit, broken, left),
		reportRun("run3", false, reused, slow, left),
		reportRun("run4", true, settled, fixed, left, none),
	} {
		r.Started = r.Started.Add(time.Duration(i) * time.Hour)
		r.Finished = r.Started.Add(90 * time.Second)
		if r.ID == "run3" {
			r.Incomplete, r.Error = true, "api timed out after 90s, 90.0s in"
		}
		r.Snapshot = Snapshot{Source: "source", Contract: "contract"}
		for i := range r.Suites {
			r.Suites[i].StdoutDigest, r.Suites[i].StderrDigest = "stdout", "stderr"
		}
		report = ReportWithRun(report, r)
	}
	path := filepath.Join("..", "..", "scripts", "tests", "verify_stats_report.md")
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// Git may check the file out with CRLF.
	if got := string(report); got != strings.ReplaceAll(string(want), "\r\n", "\n") {
		t.Fatalf("%s is not what mulix writes now; make scripts/verify_stats.py read this and save it there:\n%s", path, got)
	}
}
