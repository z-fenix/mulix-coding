package quality

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// timedPolicy writes a policy of suites, each an ID and its process mode. The
// slow ones may take two seconds; the others get time enough on a busy machine.
func timedPolicy(t *testing.T, p Project, suites ...[2]string) {
	t.Helper()
	t.Setenv("MULIX_QUALITY_PROCESS", "1")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	policy := Policy{Schema: "mulix.quality.v1"}
	for _, s := range suites {
		format := "json"
		if strings.HasPrefix(s[1], "go-") {
			format = "go-json"
		}
		timeout := 60
		if strings.Contains(s[1], "sleep") || strings.Contains(s[1], "slow") {
			timeout = 2
		}
		policy.Suites = append(policy.Suites, Suite{ID: s[0], Command: []string{exe, "-test.run=^TestQualityProcess$", "--", s[1]}, CWD: ".", Format: format, TimeoutSeconds: timeout})
	}
	data, err := yaml.Marshal(policy)
	if err != nil {
		t.Fatal(err)
	}
	put(t, p.Root, PolicyPath, string(data))
}

// A suite that timed out, was killed or printed too much without a failed test
// did not finish; with one it failed (AC-019, AC-021).
func TestSuiteThatWasInterruptedDidNotFinish(t *testing.T) {
	for _, tc := range []struct {
		mode, kind, why string
		passed, failed  int
		posix           bool
	}{
		{mode: "pass-then-sleep", kind: IncompleteTimeout, why: "timed out after 2s", passed: 1},
		{mode: "sleep", kind: IncompleteTimeout, why: "timed out after 2s"},
		{mode: "fail-then-sleep", why: "timed out after 2s, after it reported 1 failed test(s)", failed: 1},
		{mode: "pass-then-die", kind: IncompleteKilled, why: "killed (signal: killed)", passed: 1, posix: true},
		{mode: "pass-exit-137", kind: IncompleteKilled, why: "killed (exit 137 is signal 9)", passed: 1, posix: true},
		{mode: "fail-exit-137", why: "killed (exit 137 is signal 9), after it reported 1 failed test(s)", failed: 1, posix: true},
		{mode: "go-killed", kind: IncompleteKilled, why: "go test names the signal", passed: 1},
		{mode: "pass-overflow", kind: IncompleteOutput, why: "its result output exceeds 16777216 bytes", passed: 1},
		{mode: "overflow-stdout", why: "its result output exceeds 16777216 bytes, after it reported 1 failed test(s)", failed: 1},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			if tc.posix && runtime.GOOS == "windows" {
				t.Skip("Windows does not report signals")
			}
			p := fixture(t)
			timedPolicy(t, p, [2]string{"unit", tc.mode})
			r, err := finalRun(t, p, RunOptions{}, provenByUnit)
			requireRunError(t, r, err, tc.why)
			s := suiteByID(t, r, "unit")
			if s.Incomplete != tc.kind || r.Incomplete != (tc.kind != "") || s.Passed != tc.passed || s.Failed != tc.failed || s.passed() || s.Seconds < 0.1 {
				t.Fatalf("result = %+v, run incomplete %v", s, r.Incomplete)
			}
			report := string(ReportWithRun(nil, r))
			next := string(ReportWithRun([]byte(report), RunRecord{ID: "next", Success: true}))
			if tc.kind == "" {
				if !strings.Contains(report, "- Failure: unit: ") || !strings.Contains(next, ": fail; 1 suite(s); failed: unit\n") {
					t.Fatalf("a failed suite is not reported as failed:\n%s\n%s", report, next)
				}
				return
			}
			for _, want := range []string{"- Suite unit: did not finish: ", tc.why, "; took ", "- Did not finish, and no test failed: unit "} {
				if !strings.Contains(report, want) {
					t.Fatalf("report lacks %q:\n%s", want, report)
				}
			}
			if strings.Contains(report, "- Failure: ") || strings.Contains(report, "- Error: ") || !strings.Contains(next, ": incomplete; 1 suite(s); did not finish: unit\n") {
				t.Fatalf("an unfinished suite reads as a failure:\n%s\n%s", report, next)
			}
		})
	}
}

// Standard error is a log: beyond the limit it is dropped, with a note, and the
// results are judged as ever (AC-021).
func TestLongStandardErrorIsCutOffOnly(t *testing.T) {
	for mode, want := range map[string]string{"noisy-pass": "", "overflow-stderr": "suite unit failed (exit 1)"} {
		t.Run(mode, func(t *testing.T) {
			p := fixture(t)
			processPolicy(t, p, mode)
			r, err := finalRun(t, p, RunOptions{}, provenByUnit)
			if want != "" {
				requireRunError(t, r, err, want)
			} else if err != nil || !r.Success {
				t.Fatalf("a long log failed the run: %v", err)
			}
			if s := r.Suites[0]; s.StderrDropped == 0 || s.Incomplete != "" || s.Error != "" || !strings.Contains(Summary(r), "  - stderr cut off: ") {
				t.Fatalf("the cut is not noted: %+v\n%s", s, Summary(r))
			}
		})
	}
}

// A failure elsewhere makes the run fail, and its message names the failure.
func TestFailureOutweighsAnUnfinishedSuite(t *testing.T) {
	p := fixture(t)
	timedPolicy(t, p, [2]string{"slow", "sleep"}, [2]string{"unit", "fail"})
	r, err := finalRun(t, p, RunOptions{}, provenByUnit)
	requireRunError(t, r, err, "suite unit failed (exit 1)")
	if r.Incomplete || suiteByID(t, r, "slow").Incomplete != IncompleteTimeout {
		t.Fatalf("run = %+v", r)
	}
	if line := string(ReportWithRun([]byte(Summary(r)), RunRecord{ID: "next"})); !strings.Contains(line, ": fail; 2 suite(s); failed: unit; did not finish: slow\n") {
		t.Fatalf("history = %s", line)
	}

	// Neither is a mapped test that a finished suite lacks a matter of waiting.
	timedPolicy(t, p, [2]string{"slow", "sleep"}, [2]string{"unit", "missing"})
	r, err = finalRun(t, p, RunOptions{}, provenByUnit)
	requireRunError(t, r, err, "slow timed out after 2s", "named tests that did not run")
	if r.Incomplete {
		t.Fatal("a missing mapped test counts as an unfinished run")
	}
}

// Each retry of a run that did not finish runs only what did not pass, however
// often that takes, and does not call the suite unstable (AC-020).
func TestRetriesAfterAnUnfinishedRunKeepWhatPassed(t *testing.T) {
	p := fixture(t)
	dir := t.TempDir()
	count := filepath.Join(dir, "count")
	t.Setenv("MULIX_QUALITY_COUNT_OUT", count)
	t.Setenv("MULIX_QUALITY_FLAKY", filepath.Join(dir, "slow"))
	timedPolicy(t, p, [2]string{"steady", "counted-pass"}, [2]string{"slow", "slow-twice"})
	first, _ := finalRun(t, p, RunOptions{}, provenBySteady)
	second, _ := finalRun(t, p, RunOptions{Previous: &first}, provenBySteady)
	third, err := finalRun(t, p, RunOptions{Previous: &second}, provenBySteady)
	if err != nil || !third.Success || !first.Incomplete || !second.Incomplete || third.Incomplete {
		t.Fatalf("runs = %v %v %v, %v", first.Incomplete, second.Incomplete, third.Success, err)
	}
	ran, _ := os.ReadFile(count)
	steady, slow := suiteByID(t, third, "steady"), suiteByID(t, third, "slow")
	if string(ran) != "ran\n" || steady.ReusedFrom != first.ID || !steady.ReusedStarted.Equal(first.Started) {
		t.Fatalf("the passed suite ran again: %q, %+v", ran, steady)
	}
	if slow.ReusedFrom != "" || slow.FailedBefore != "" || strings.Contains(Summary(third), "Unstable") {
		t.Fatalf("a suite that did not finish counts as failed before: %+v", slow)
	}
}

// A suite that failed, did not finish and then passed is still unstable.
func TestAnUnfinishedRunKeepsAnEarlierFailure(t *testing.T) {
	p := fixture(t)
	t.Setenv("MULIX_QUALITY_FLAKY", filepath.Join(t.TempDir(), "runs"))
	timedPolicy(t, p, [2]string{"unit", "fail-slow-pass"})
	first, _ := finalRun(t, p, RunOptions{}, provenByUnit)
	second, _ := finalRun(t, p, RunOptions{Previous: &first}, provenByUnit)
	third, err := finalRun(t, p, RunOptions{Previous: &second, Failures: AddSuiteFailures(nil, first)}, provenByUnit)
	if err != nil || first.Incomplete || !second.Incomplete || strings.Contains(Summary(second), "Unstable") {
		t.Fatalf("runs = %v %v, %v\n%s", first.Incomplete, second.Incomplete, err, Summary(second))
	}
	if suiteByID(t, third, "unit").FailedBefore != first.ID || !strings.Contains(Summary(third), "Unstable: failed in run "+first.ID) {
		t.Fatalf("the failure before the unfinished run is lost:\n%s", Summary(third))
	}
}
