package quality

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const approvedReviewFixture = "# Delivery review\n\n```mulix-review\nreviewer: '  independent reviewer  '\nresult: approved\naxes:\n  standards: approved\n  spec: approved\nblocking: []\n```\n"

func reviewApprovalFixture(t *testing.T, p Project, c Contract) ReviewApproval {
	t.Helper()
	subject, err := CurrentReviewSubject(p, c)
	if err != nil {
		t.Fatal(err)
	}
	v, err := CurrentReviewVerdict(p)
	if err != nil || v.Reviewer != "independent reviewer" {
		t.Fatalf("verdict = %+v, %v; want the recorded reviewer without extra whitespace", v, err)
	}
	return ReviewApproval{Subject: subject, Verdict: v.Digest(), At: time.Unix(1_800_000_000, 0).UTC()}
}

func TestContentReviewBindsDeliveryInputsNotVerificationReportProse(t *testing.T) {
	p := fixture(t)
	put(t, p.Root, p.ReportPath, approvedReviewFixture)
	c := mustLoadQualityContract(t, p)
	approval := reviewApprovalFixture(t, p, c)
	if err := ValidateContentReview(p, c, &approval); err != nil {
		t.Fatal(err)
	}

	put(t, p.Root, p.ReportPath, approvedReviewFixture+"\n## Verification\nNew test-run details, unchanged review verdict.\n")
	if err := ValidateContentReview(p, c, &approval); err != nil {
		t.Fatalf("verification report prose invalidated matching reviewed content: %v", err)
	}

	for _, tc := range []struct {
		name, path string
		edit       func(string) string
		changed    func(ReviewSubject) string
	}{
		{
			"implementation", "value.go",
			func(text string) string { return strings.Replace(text, "return requested", "return requested + 1", 1) },
			func(s ReviewSubject) string { return s.Source },
		},
		{
			"test assertion", "value_test.go",
			func(text string) string { return strings.ReplaceAll(text, "42", "43") },
			// Project test files are source; tasks declare no test inputs.
			func(s ReviewSubject) string { return s.Source },
		},
		{
			"task acceptance mapping", p.TasksDir + "/01-value.md",
			func(text string) string {
				return strings.Replace(text, "The value path returns the caller's value.", "The value path returns every signed value unchanged.", 1)
			},
			func(s ReviewSubject) string { return s.Contract },
		},
		{
			"approved design", p.DesignPath,
			func(text string) string { return text + "Check negative as well as nonnegative inputs.\n" },
			func(s ReviewSubject) string { return s.Design },
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			editQualityInput(t, p, tc.path, tc.edit)
			live := mustLoadQualityContract(t, p)
			subject, err := CurrentReviewSubject(p, live)
			if err != nil || tc.changed(subject) == tc.changed(approval.Subject) || tc.changed(subject) == "" {
				t.Fatalf("%s was not bound in the current review subject: %+v, %v", tc.name, subject, err)
			}
			requireQualityError(t, ValidateContentReview(p, live, &approval), "reviewed content or acceptance inputs changed")
		})
	}
}

func TestContentReviewRequiresCurrentRecordedVerdictAndReviewer(t *testing.T) {
	p := fixture(t)
	put(t, p.Root, p.ReportPath, approvedReviewFixture)
	c := mustLoadQualityContract(t, p)
	approval := reviewApprovalFixture(t, p, c)

	requireQualityError(t, ValidateContentReview(p, c, nil), "no content-bound approval")
	undated := approval
	undated.At = time.Time{}
	requireQualityError(t, ValidateContentReview(p, c, &undated), "no content-bound approval")

	t.Run("reviewed design is unavailable", func(t *testing.T) {
		missing := p
		missing.DesignPath += ".missing"
		requireQualityError(t, ValidateContentReview(missing, c, &approval), "review design")
	})
	t.Run("cached contract no longer matches disk", func(t *testing.T) {
		editQualityInput(t, p, p.SpecPath, func(text string) string { return text + "\nThe input is supplied by the caller.\n" })
		requireQualityError(t, ValidateContentReview(p, c, &approval), "acceptance contract changed after it was read")
	})

	put(t, p.Root, p.ReportPath, strings.Replace(approvedReviewFixture, "independent reviewer", "another reviewer", 1))
	requireQualityError(t, ValidateContentReview(p, c, &approval), "verdict changed since it was recorded")
	// A fresh blocking verdict invalidates approval even if its reviewer is unchanged.
	put(t, p.Root, p.ReportPath, strings.Replace(approvedReviewFixture, "blocking: []", "blocking: [value lost]", 1))
	requireQualityError(t, ValidateContentReview(p, c, &approval), "approved result and no blocking findings")

	if err := os.Remove(filepath.Join(p.Root, p.ReportPath)); err != nil {
		t.Fatal(err)
	}
	requireQualityError(t, ValidateContentReview(p, c, &approval), "read review verdict")
}

// State binds the report's verdict by digest (ADR 0010).
func TestReviewBindingsFollowTheReportVerdict(t *testing.T) {
	p := fixture(t)
	put(t, p.Root, p.ReportPath, approvedReviewFixture)
	c := mustLoadQualityContract(t, p)
	approval := reviewApprovalFixture(t, p, c)
	deferred := strings.Replace(approvedReviewFixture, "blocking: []", "blocking: []\ndeferred:\n  - axis: standards\n    finding: 'rename later'", 1)
	put(t, p.Root, p.ReportPath, deferred)
	requireQualityError(t, ValidateContentReview(p, c, &approval), "verdict changed since it was recorded")

	blocked := strings.NewReplacer("result: approved", "result: blocked", "spec: approved", "spec: blocked", "blocking: []", "blocking:\n  - 'spec: AC-001 misses a case'").Replace(approvedReviewFixture)
	put(t, p.Root, p.ReportPath, blocked)
	requireQualityError(t, ValidateContentReview(p, c, &approval), "verdict changed since it was recorded")
	v, err := CurrentReviewVerdict(p)
	if err != nil || v.Result != ReviewBlocked {
		t.Fatalf("blocked fixture: %+v %v", v, err)
	}
	block := ReviewBlock{Subject: approval.Subject, Verdict: v.Digest(), At: approval.At}
	if err := ValidateBlockedReview(p, c, &block); err != nil {
		t.Fatal(err)
	}
	if got, err := BlockedVerdict(p, &block); err != nil || got.Reviewer != "independent reviewer" || len(got.Blocking) != 1 {
		t.Fatalf("the findings come from the report: %+v %v", got, err)
	}
	put(t, p.Root, p.ReportPath, strings.Replace(blocked, "misses a case", "misses two cases", 1))
	requireQualityError(t, ValidateBlockedReview(p, c, &block), "different verdict")
	requireQualityError(t, ValidateBlockedReview(p, c, nil), "no blocked review recorded")
}
