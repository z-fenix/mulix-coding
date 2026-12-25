package quality

import "testing"

const approvedReview = "```mulix-review\nreviewer: independent reviewer\nresult: approved\naxes:\n  standards: approved\n  spec: approved\nblocking: []\n```\n"

// A review recorded after the final run keeps the run current; any other edit
// of the report does not (ADR 0006).
func TestReviewAfterTheRunKeepsItCurrent(t *testing.T) {
	p := fixture(t)
	processPolicy(t, p, "pass")
	const ran = "# Execution evidence\n\n### Quality run 1\n- Suite unit: exit 0\n"
	put(t, p.Root, p.ReportPath, ran)
	record, err := finalRun(t, p, RunOptions{}, provenByUnit)
	if err != nil {
		t.Fatal(err)
	}
	c := mustLoadQualityContract(t, p)
	put(t, p.Root, p.ReportPath, ran+"\n"+approvedReview)
	requireQualityError(t, ValidateVerification(t.Context(), p, c, &record), "verification report changed after execution")
	record.ReportDigest = ReportDigest([]byte(ran))
	if err := ValidateVerification(t.Context(), p, c, &record); err != nil {
		t.Fatalf("review recorded after the final run staled it: %v", err)
	}
	put(t, p.Root, p.ReportPath, ran+"Edited summary line.\n\n"+approvedReview)
	requireQualityError(t, ValidateVerification(t.Context(), p, c, &record), "verification report changed after execution")
}

func TestReportDigestExcludesOnlyReviewFences(t *testing.T) {
	base := "# Evidence\n\n```text\nkept\n\n```\n- Suite unit: exit 0\n"
	digest := func(text string) string { return ReportDigest([]byte(text)) }
	want := digest(base)
	if got := digest(base + "\n" + approvedReview + "\n"); got != want {
		t.Fatal("an appended review fence changed the digest")
	}
	if got := digest("# Evidence\n\n" + approvedReview + "\n```text\nkept\n\n```\n- Suite unit: exit 0\n"); got != want {
		t.Fatal("a review fence placed between sections changed the digest")
	}
	for _, edited := range []string{
		"# Evidence\n\n```text\nkept\n```\n- Suite unit: exit 0\n",
		"# Evidence\n\n```text\nkept\n\n```\n- Suite unit: exit 1\n",
		base + "\n```mulix-review-notes\nnot a review fence\n```\n",
	} {
		if digest(edited) == want {
			t.Fatalf("an edit outside review fences kept the digest:\n%s", edited)
		}
	}
}
