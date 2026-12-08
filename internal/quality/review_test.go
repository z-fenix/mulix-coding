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
	ref, err := CurrentReviewReference(p)
	if err != nil || ref != "independent reviewer" {
		t.Fatalf("reviewer = %q, %v; want the recorded reviewer without extra whitespace", ref, err)
	}
	return ReviewApproval{Subject: subject, Reviewer: ref, At: time.Unix(1_800_000_000, 0).UTC()}
}

func TestContentReviewBindsDeliveryInputsNotVerificationReportProse(t *testing.T) {
	p := nativeApprovalFixture(t)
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
	p := nativeApprovalFixture(t)
	put(t, p.Root, p.ReportPath, approvedReviewFixture)
	c := mustLoadQualityContract(t, p)
	approval := reviewApprovalFixture(t, p, c)

	requireQualityError(t, ValidateContentReview(p, c, nil), "no content-bound approval")
	undated := approval
	undated.At = time.Time{}
	requireQualityError(t, ValidateContentReview(p, c, &undated), "no content-bound approval")

	wrongReport := p
	wrongReport.ReportPath = p.ReportPath + ".alternate"
	put(t, p.Root, wrongReport.ReportPath, approvedReviewFixture)
	requireQualityError(t, ValidateContentReview(wrongReport, c, &approval), "verification report must be "+p.ReportPath)

	t.Run("reviewed design is unavailable", func(t *testing.T) {
		missing := p
		missing.DesignPath += ".missing"
		requireQualityError(t, ValidateContentReview(missing, c, &approval), "review design")
	})
	t.Run("cached contract no longer matches disk", func(t *testing.T) {
		editQualityInput(t, p, p.SpecPath, func(text string) string { return text + "\nThe input is supplied by the caller.\n" })
		requireQualityError(t, ValidateContentReview(p, c, &approval), "native acceptance contract changed after it was read")
	})

	put(t, p.Root, p.ReportPath, strings.Replace(approvedReviewFixture, "independent reviewer", "another reviewer", 1))
	requireQualityError(t, ValidateContentReview(p, c, &approval), "reviewer no longer matches")
	// A fresh blocking verdict invalidates approval even if its reviewer is unchanged.
	put(t, p.Root, p.ReportPath, strings.Replace(approvedReviewFixture, "blocking: []", "blocking: [value lost]", 1))
	requireQualityError(t, ValidateContentReview(p, c, &approval), "approved result and no blocking findings")

	if err := os.Remove(filepath.Join(p.Root, p.ReportPath)); err != nil {
		t.Fatal(err)
	}
	requireQualityError(t, ValidateContentReview(p, c, &approval), "read review verdict")
}

// State binds the report's verdict by digest (ADR 0010); approvals recorded
// before that keep their reviewer comparison.
func TestReviewBindingsFollowTheReportVerdict(t *testing.T) {
	p := nativeApprovalFixture(t)
	put(t, p.Root, p.ReportPath, approvedReviewFixture)
	c := mustLoadQualityContract(t, p)
	legacy := reviewApprovalFixture(t, p, c)
	v, err := CurrentReviewVerdict(p)
	if err != nil {
		t.Fatal(err)
	}
	bound := ReviewApproval{Subject: legacy.Subject, Verdict: v.Digest(), At: legacy.At}
	if err := ValidateContentReview(p, c, &bound); err != nil {
		t.Fatalf("bound approval: %v", err)
	}
	if err := ValidateContentReview(p, c, &legacy); err != nil {
		t.Fatalf("legacy approval: %v", err)
	}
	deferred := strings.Replace(approvedReviewFixture, "blocking: []", "blocking: []\ndeferred:\n  - axis: standards\n    finding: 'rename later'", 1)
	put(t, p.Root, p.ReportPath, deferred)
	requireQualityError(t, ValidateContentReview(p, c, &bound), "verdict changed since it was recorded")
	if err := ValidateContentReview(p, c, &legacy); err != nil {
		t.Fatalf("a legacy approval compares only its reviewer: %v", err)
	}

	blocked := strings.NewReplacer("result: approved", "result: blocked", "spec: approved", "spec: blocked", "blocking: []", "blocking:\n  - 'spec: AC-001 misses a case'").Replace(approvedReviewFixture)
	put(t, p.Root, p.ReportPath, blocked)
	requireQualityError(t, ValidateContentReview(p, c, &bound), "verdict changed since it was recorded")
	bv, err := CurrentReviewVerdict(p)
	if err != nil || bv.Result != ReviewBlocked {
		t.Fatalf("blocked fixture: %+v %v", bv, err)
	}
	block := ReviewBlock{Subject: legacy.Subject, Verdict: bv.Digest(), At: legacy.At}
	oldBlock := ReviewBlock{Subject: legacy.Subject, Reviewer: bv.Reviewer, Blocking: bv.Blocking, At: legacy.At}
	for name, b := range map[string]*ReviewBlock{"bound": &block, "legacy": &oldBlock} {
		if err := ValidateBlockedReview(p, c, b); err != nil {
			t.Errorf("%s block: %v", name, err)
		}
	}
	if got, err := BlockedVerdict(p, &block); err != nil || got.Reviewer != "independent reviewer" || len(got.Blocking) != 1 {
		t.Fatalf("the findings come from the report: %+v %v", got, err)
	}
	put(t, p.Root, p.ReportPath, strings.Replace(blocked, "misses a case", "misses two cases", 1))
	for _, b := range []*ReviewBlock{&block, &oldBlock} {
		requireQualityError(t, ValidateBlockedReview(p, c, b), "different verdict")
	}
	requireQualityError(t, ValidateBlockedReview(p, c, nil), "no blocked review recorded")
}
