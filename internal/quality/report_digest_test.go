package quality

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

const approvedReview = "```mulix-review\nreviewer: independent reviewer\nresult: approved\naxes:\n  standards: approved\n  spec: approved\nblocking: []\n```\n"

// A receipt names the rule its report digest used. Receipts without one
// predate ADR 0006 and still bind every byte of the report.
func TestVerificationReportDigestRules(t *testing.T) {
	p := fixture(t)
	c, _ := LoadContract(p)
	report := "docs/changes/001-x/report.md"
	put(t, p.Root, report, "# Execution evidence\n\n### Quality run 1\n- Suite unit: exit 0\n")
	record, err := Run(context.Background(), p, c, processPolicy(t, p, "pass"), 0, "verify", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ran, err := os.ReadFile(filepath.Join(p.Root, report))
	if err != nil {
		t.Fatal(err)
	}
	reviewed := string(ran) + "\n" + approvedReview

	legacy := record
	legacy.ReportDigest = Digest(ran)
	put(t, p.Root, report, reviewed)
	requireQualityError(t, ValidateVerification(p, c, []RunRecord{legacy}, report), "verification report changed after execution")

	current := record
	current.ReportDigestRule = ReportDigestExcludesReview
	if current.ReportDigest, err = ReportDigest(ReportDigestExcludesReview, ran); err != nil {
		t.Fatal(err)
	}
	if err := ValidateVerification(p, c, []RunRecord{current}, report); err != nil {
		t.Fatalf("review recorded after the final run staled the receipt: %v", err)
	}

	put(t, p.Root, report, string(ran)+"Edited summary line.\n\n"+approvedReview)
	requireQualityError(t, ValidateVerification(p, c, []RunRecord{current}, report), "verification report changed after execution")

	put(t, p.Root, report, reviewed)
	unknown := current
	unknown.ReportDigestRule = "excludes-everything"
	requireQualityError(t, ValidateVerification(p, c, []RunRecord{unknown}, report), "report digest rule")
}

func TestReportDigestExcludesOnlyReviewFences(t *testing.T) {
	base := "# Evidence\n\n```text\nkept\n\n```\n- Suite unit: exit 0\n"
	digest := func(text string) string {
		t.Helper()
		d, err := ReportDigest(ReportDigestExcludesReview, []byte(text))
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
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
