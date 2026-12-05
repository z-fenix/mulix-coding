package quality

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const blockedTwoAxisReview = "```mulix-review\nreviewer: independent reviewer\nresult: blocked\naxes:\n  standards: approved\n  spec: blocked\nblocking:\n  - 'AC-001: the requested value is lost (spec FR-001)'\n```\n"

// A recorded blocked review justifies verify-fail only while the delivery
// content is the one reviewed and the report still holds that verdict.
func TestBlockedReviewAppliesOnlyToItsSubjectAndVerdict(t *testing.T) {
	p := nativeApprovalFixture(t)
	c := mustLoadQualityContract(t, p)
	requireQualityError(t, ValidateBlockedReview(p, c, nil), "no blocked review recorded")
	requireQualityError(t, ValidateBlockedReview(p, c, &ReviewBlock{}), "no blocked review recorded")

	wrongReport := p
	wrongReport.ReportPath += ".alternate"
	if _, err := CurrentReviewVerdict(wrongReport); err == nil || !strings.Contains(err.Error(), "verification report must be") {
		t.Fatalf("verdict read from another report: %v", err)
	}
	if _, err := CurrentReviewVerdict(p); err == nil || !strings.Contains(err.Error(), "read review verdict") {
		t.Fatalf("verdict read without a report: %v", err)
	}

	put(t, p.Root, p.ReportPath, blockedTwoAxisReview)
	v, err := CurrentReviewVerdict(p)
	if err != nil || v.Result != ReviewBlocked || v.Reviewer != "independent reviewer" || len(v.Blocking) != 1 {
		t.Fatalf("blocked verdict = %+v, %v", v, err)
	}
	subject, err := CurrentReviewSubject(p, c)
	if err != nil {
		t.Fatal(err)
	}
	block := &ReviewBlock{Subject: subject, Reviewer: v.Reviewer, Blocking: v.Blocking, At: time.Unix(1_800_000_000, 0).UTC()}
	if err := ValidateBlockedReview(p, c, block); err != nil {
		t.Fatalf("current blocked review refused: %v", err)
	}

	t.Run("report holds another verdict", func(t *testing.T) {
		put(t, p.Root, p.ReportPath, strings.Replace(blockedTwoAxisReview, "is lost", "is dropped", 1))
		requireQualityError(t, ValidateBlockedReview(p, c, block), "the report holds a different verdict")
		put(t, p.Root, p.ReportPath, strings.Replace(blockedTwoAxisReview, "spec: blocked", "spec: pending", 1))
		requireQualityError(t, ValidateBlockedReview(p, c, block), "each approved or blocked")
		if err := os.Remove(filepath.Join(p.Root, p.ReportPath)); err != nil {
			t.Fatal(err)
		}
		requireQualityError(t, ValidateBlockedReview(p, c, block), "read review verdict")
		put(t, p.Root, p.ReportPath, blockedTwoAxisReview)
	})
	t.Run("reviewed design is unavailable", func(t *testing.T) {
		missing := p
		missing.DesignPath += ".missing"
		requireQualityError(t, ValidateBlockedReview(missing, c, block), "review design")
	})
	t.Run("delivery content changed", func(t *testing.T) {
		editQualityInput(t, p, "value.go", func(text string) string { return text + "\n// changed after the blocked review\n" })
		requireQualityError(t, ValidateBlockedReview(p, mustLoadQualityContract(t, p), block), "the blocked review no longer applies")
	})
}

func TestReviewVerdictRules(t *testing.T) {
	review := func(body string) string {
		return "```mulix-review\nreviewer: independent reviewer\n" + body + "```\n"
	}
	const approvedAxes = "axes:\n  standards: approved\n  spec: approved\n"
	const specBlocked = "axes:\n  standards: approved\n  spec: blocked\n"
	for _, tc := range []struct {
		name   string
		record string
		result string // empty: refused with reason
		reason string
	}{
		{"an approval needs both axes", review("result: approved\nblocking: []\n"), "", "standards and spec axes, each approved or blocked"},
		{"approval keeps deferred and waived findings", review("result: approved\n" + approvedAxes + "blocking: []\ndeferred:\n  - axis: standards\n    finding: 'possible Feature Envy in value.go'\n  - axis: spec\n    finding: 'AC-001 checks one literal'\n    waiver: 'accepted for this change'\n"), ReviewApproved, ""},
		{"deferred needs a known axis", review("result: approved\n" + approvedAxes + "blocking: []\ndeferred:\n  - axis: tests\n    finding: 'possible Middle Man'\n"), "", "each deferred finding"},
		{"waiver needs its reason", review("result: approved\n" + approvedAxes + "blocking: []\ndeferred:\n  - axis: spec\n    finding: 'possible Middle Man'\n    waiver: TODO\n"), "", "each deferred finding"},
		{"approval needs both axes approved", review("result: approved\n" + specBlocked + "blocking: []\n"), "", "approved standards and spec axes"},
		{"blocked verdict", review("result: blocked\n" + specBlocked + "blocking:\n  - 'AC-001: value lost'\n"), ReviewBlocked, ""},
		{"blocked needs a blocked axis", review("result: blocked\n" + approvedAxes + "blocking:\n  - 'AC-001: value lost'\n"), "", "a blocked review needs"},
		{"blocked needs cited findings", review("result: blocked\n" + specBlocked + "blocking:\n  - TBD\n"), "", "a blocked review needs"},
		{"result is approved or blocked", review("result: changes-requested\n" + specBlocked + "blocking: [x]\n"), "", "approved or blocked"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v, err := parseReviewVerdict([]byte(tc.record))
			if tc.result == "" {
				requireQualityError(t, err, tc.reason)
				return
			}
			if err != nil || v.Result != tc.result {
				t.Fatalf("verdict = %+v, %v; want %s", v, err, tc.result)
			}
			_, err = reviewReference([]byte(tc.record))
			if tc.result == ReviewApproved && err != nil {
				t.Fatalf("approved verdict has no reviewer reference: %v", err)
			}
			if tc.result == ReviewBlocked {
				requireQualityError(t, err, "approved result and no blocking findings")
			}
		})
	}
}

// A two-axis approval with blocking findings is not an approval.
func TestTwoAxisApprovalRefusesBlockingFindings(t *testing.T) {
	p := nativeApprovalFixture(t)
	put(t, p.Root, p.ReportPath, "```mulix-review\nreviewer: independent reviewer\nresult: approved\naxes:\n  standards: approved\n  spec: approved\nblocking:\n  - 'AC-001: the requested value is lost'\n```\n")
	if _, err := CurrentReviewVerdict(p); err == nil || !strings.Contains(err.Error(), "approved result and no blocking findings") {
		t.Fatalf("approval with blocking findings accepted: %v", err)
	}
	put(t, p.Root, p.ReportPath, "```mulix-review\nreviewer: TBD\nresult: blocked\naxes:\n  standards: blocked\n  spec: approved\nblocking: [x]\n```\n")
	if _, err := CurrentReviewVerdict(p); err == nil || !strings.Contains(err.Error(), "identified reviewer") {
		t.Fatalf("placeholder reviewer accepted: %v", err)
	}
}

func TestBlockedVerdictNamesItsBlockedAxes(t *testing.T) {
	v, err := parseReviewVerdict([]byte("```mulix-review\nreviewer: independent reviewer\nresult: blocked\naxes:\n  standards: blocked\n  spec: blocked\nblocking:\n  - 'CONTRIBUTING.md: exported names need doc comments'\n  - 'AC-001: value lost'\n```\n"))
	if err != nil || len(v.BlockedAxes) != 2 || v.BlockedAxes[0] != "standards" || v.BlockedAxes[1] != "spec" {
		t.Fatalf("blocked axes = %v, %v; want [standards spec]", v.BlockedAxes, err)
	}
}
