package quality

import (
	"regexp"
	"strings"
	"testing"
	"time"
)

func reportRun(id string, success bool, suites ...SuiteResult) RunRecord {
	started := time.Date(2026, 12, 15, 1, 2, 3, 0, time.UTC)
	r := RunRecord{ID: id, Stage: "verify", Started: started, Finished: started.Add(time.Minute), Success: success, Suites: suites}
	if !success && len(suites) == 0 {
		r.Error = "execution started\nbut has not completed"
	}
	return r
}

// withoutTimes drops how long each suite took, which no two runs share.
func withoutTimes(summary string) string {
	return regexp.MustCompile(`; took [0-9]+\.[0-9]s`).ReplaceAllString(summary, "")
}

const reviewFence = "```mulix-review\nreviewer: r\nresult: approved\naxes:\n  standards: approved\n  spec: approved\nblocking: []\ndeferred: []\n```\n"

// The runner owns one section: the latest run in full, each earlier run on
// one line. Legacy appended blocks fold into lines; a review fence and text
// written after a block survive the rewrite (ADR 0013).
func TestReportKeepsTheLatestRunInFull(t *testing.T) {
	passing := SuiteResult{ID: "unit", Passed: 3, Seconds: 12.3}
	failing := SuiteResult{ID: "api", ExitCode: 1, Passed: 1, Failed: 2}
	broken := SuiteResult{ID: "db", ExitCode: -1, Error: "connection refused"}
	legacy := "# Report\n\n## Acceptance mapping\n\n- AC-001: `unit` `fixture#TestValue`\n" +
		Summary(reportRun("old1", false, passing, failing, broken)) +
		"\nA note written after the first run.\n" +
		Summary(reportRun("old2", false)) + "\n" + reviewFence

	once := string(ReportWithRun([]byte(legacy), reportRun("new1", false, passing, failing)))
	for _, want := range []string{
		"## Acceptance mapping\n\n- AC-001: `unit` `fixture#TestValue`\n",
		"A note written after the first run.\n",
		reviewFence,
		QualityRunsHeading + "\n\n" + qualityRunsIntro + "\n\n",
		"- `old1` 2026-12-15T01:02:03Z verify: fail; 3 suite(s); failed: api, db\n",
		"- `old2` 2026-12-15T01:02:03Z verify: fail; 0 suite(s); execution started but has not completed\n",
		"\n### Quality run new1\n",
	} {
		if !strings.Contains(once, want) {
			t.Fatalf("report lacks %q:\n%s", want, once)
		}
	}
	if strings.Count(once, "### Quality run ") != 1 || strings.Contains(once, "connection refused") {
		t.Fatalf("earlier runs kept their detail:\n%s", once)
	}
	if _, err := ParseAcceptanceMap([]byte(once)); err != nil {
		t.Fatalf("the mapping no longer parses: %v", err)
	}
	if _, err := parseReviewVerdict([]byte(once)); err != nil {
		t.Fatalf("the review no longer parses: %v", err)
	}

	reused := passing
	reused.ReusedFrom, reused.ReusedStarted = "new1", time.Now()
	fixed := SuiteResult{ID: "api", Passed: 3, FailedBefore: "new1"}
	twice := string(ReportWithRun([]byte(once), reportRun("new2", true, reused, fixed)))
	if !strings.Contains(twice, "- `new1` 2026-12-15T01:02:03Z verify: fail; 2 suite(s); failed: api\n") ||
		strings.Count(twice, "### Quality run ") != 1 || !strings.Contains(twice, "### Quality run new2\n") {
		t.Fatalf("the second rewrite did not fold the first:\n%s", twice)
	}
	if strings.Count(twice, QualityRunsHeading) != 1 || strings.Count(twice, "mulix-review") != 1 || strings.Count(twice, "- `old1`") != 1 {
		t.Fatalf("the section or its history was duplicated:\n%s", twice)
	}
	if !strings.Contains(twice, "- Suite unit: exit 0; passed 3, failed 0, skipped 0; took 12.3s (reused from run new1, started ") || !strings.Contains(twice, "- Suite api: exit 0; passed 3, failed 0, skipped 0\n") {
		t.Fatalf("the latest run says nothing of its suites' times:\n%s", twice)
	}
	third := string(ReportWithRun([]byte(twice), reportRun("new3", true, passing)))
	if !strings.Contains(third, "- `new2` 2026-12-15T01:02:03Z verify: pass; 2 suite(s), 1 reused; unstable: api\n") {
		t.Fatalf("the history line lost reuse or instability:\n%s", third)
	}
	// Lines come oldest first.
	if strings.Index(third, "`old1`") > strings.Index(third, "`new2`") {
		t.Fatalf("history is out of order:\n%s", third)
	}
}

// A suite that tested nothing stays apart in the history line, and a failed
// claim that nothing applies counts as a failed suite (ADR 0015).
func TestReportHistoryCountsSuitesThatDidNotApply(t *testing.T) {
	unit := SuiteResult{ID: "unit", Passed: 3}
	web := SuiteResult{ID: "web", Scope: ScopeNone, ScopeReason: "no change (reused from run x) under web/"}
	web.Seconds = 0.4
	reused := web
	reused.ID, reused.ReusedFrom, reused.ReusedStarted = "mcp", "old", time.Now()
	recovered := web
	recovered.FailedBefore = "new0"
	refused := web
	refused.Error = "suite web reports that it is not applicable, but the change touches web/app.ts"
	report := ReportWithRun(nil, reportRun("new1", true, unit, recovered, reused))
	report = ReportWithRun(report, reportRun("new2", false, unit, refused))
	third := string(ReportWithRun(report, reportRun("new3", true, unit)))
	for _, want := range []string{
		"- `new1` 2026-12-15T01:02:03Z verify: pass; 3 suite(s), 2 not applicable, 1 reused; unstable: web\n",
		"- `new2` 2026-12-15T01:02:03Z verify: fail; 2 suite(s); failed: web\n",
	} {
		if !strings.Contains(third, want) {
			t.Fatalf("history lacks %q:\n%s", want, third)
		}
	}
	if strings.Count(third, "Scope: ") != 0 || strings.Count(third, "- Suite ") != 1 {
		t.Fatalf("earlier runs kept their detail:\n%s", third)
	}
}

// A section followed by another heading keeps that heading after it.
func TestReportSectionKeepsLaterSections(t *testing.T) {
	report := "# Report\n\n" + QualityRunsHeading + "\n\n" + qualityRunsIntro + "\n" + Summary(reportRun("a", true, SuiteResult{ID: "unit", Passed: 1})) + "\n## Notes\n\nkeep me\n"
	got := string(ReportWithRun([]byte(report), reportRun("b", true, SuiteResult{ID: "unit", Passed: 1})))
	if !strings.HasSuffix(got, "\n## Notes\n\nkeep me\n") || !strings.Contains(got, "- `a` ") || strings.Contains(got, "### Quality run a") {
		t.Fatalf("later section lost or run not folded:\n%s", got)
	}
}

func TestReportStartsTheSectionInAnEmptyReport(t *testing.T) {
	got := string(ReportWithRun([]byte("# Execution evidence\n"), reportRun("a", true, SuiteResult{ID: "unit", Passed: 1})))
	if !strings.HasPrefix(got, "# Execution evidence\n\n"+QualityRunsHeading+"\n\n"+qualityRunsIntro+"\n\n### Quality run a\n") {
		t.Fatalf("unexpected report:\n%s", got)
	}
}

// Text someone wrote inside the section stays, above it; a block without a
// stage line folds to an unknown result; a long failure is shortened; a
// suite with only an error counts as failed.
func TestReportSectionKeepsForeignTextAndFoldsOddBlocks(t *testing.T) {
	long := strings.Repeat("环境未就绪 ", 60)
	report := "# Report\n\n" + QualityRunsHeading + "\n\nA note inside the section.\n\n### Quality run odd\n\n- Started: 2026-12-15T01:02:03Z\n- Suite db: exit 0; passed 1, failed 0, skipped 0\n  - Error: connection refused\n" +
		Summary(RunRecord{ID: "long", Stage: "verify", Error: long})
	got := string(ReportWithRun([]byte(report), reportRun("new", true, SuiteResult{ID: "unit", Passed: 1})))
	if !strings.Contains(got, "A note inside the section.\n\n"+QualityRunsHeading) {
		t.Fatalf("foreign text inside the section was dropped or not moved above it:\n%s", got)
	}
	if !strings.Contains(got, "- `odd` 2026-12-15T01:02:03Z ?: ?; 1 suite(s); failed: db\n") {
		t.Fatalf("the odd block did not fold:\n%s", got)
	}
	if !strings.Contains(got, "verify: fail; 0 suite(s); 环境未就绪") || !strings.Contains(got, "…\n") || strings.Contains(got, long) {
		t.Fatalf("the long failure was not shortened:\n%s", got)
	}
}
