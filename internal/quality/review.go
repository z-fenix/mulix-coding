package quality

import (
	"fmt"
	"path/filepath"
	"slices"
	"time"
)

// ReviewSubject contains content and scope, not the Git commit or runtime receipt.
type ReviewSubject struct {
	Project  string `yaml:"project" json:"project"`
	Change   string `yaml:"change" json:"change"`
	Contract string `yaml:"contract" json:"contract"`
	Source   string `yaml:"source" json:"source"`
	Tests    string `yaml:"tests" json:"tests"`
	Design   string `yaml:"design,omitempty" json:"design,omitempty"`
}

type ReviewApproval struct {
	Subject  ReviewSubject `yaml:"subject" json:"subject"`
	Reviewer string        `yaml:"reviewer" json:"reviewer"`
	At       time.Time     `yaml:"at" json:"at"`
}

func CurrentReviewSubject(p Project, c Contract) (ReviewSubject, error) {
	s, err := fingerprint(p, c, 0, false)
	if err != nil {
		return ReviewSubject{}, err
	}
	subject := ReviewSubject{Project: s.Project, Change: s.Change, Contract: s.Contract, Source: s.Source, Tests: s.Tests}
	if p.DesignPath != "" {
		rel := filepath.ToSlash(p.DesignPath)
		design, err := ReadProjectFile(p.Root, rel)
		if err != nil {
			return ReviewSubject{}, fmt.Errorf("review design: %w", err)
		}
		subject.Design = Digest(append([]byte(rel+"\x00"), design...))
	}
	return subject, nil
}

// ReviewBlock is a recorded two-axis review that found blocking findings in
// its subject. It justifies returning to build while that subject is current.
type ReviewBlock struct {
	Subject  ReviewSubject `yaml:"subject" json:"subject"`
	Reviewer string        `yaml:"reviewer" json:"reviewer"`
	// Revision is the Git commit checked out when the verdict was recorded,
	// the starting point of the incremental re-review. Empty outside Git.
	Revision string    `yaml:"revision,omitempty" json:"revision,omitempty"`
	Axes     []string  `yaml:"axes,omitempty" json:"axes,omitempty"`
	Blocking []string  `yaml:"blocking" json:"blocking"`
	At       time.Time `yaml:"at" json:"at"`
}

func currentReviewReport(p Project) ([]byte, error) {
	report, err := VerificationReportPath(p)
	if err != nil {
		return nil, err
	}
	data, err := ReadProjectFile(p.Root, report)
	if err != nil {
		return nil, fmt.Errorf("read review verdict: %w", err)
	}
	return data, nil
}

func CurrentReviewReference(p Project) (string, error) {
	data, err := currentReviewReport(p)
	if err != nil {
		return "", err
	}
	return reviewReference(data, p.TwoAxisReview)
}

// CurrentReviewVerdict reads the approved or blocked review record in the
// verification report.
func CurrentReviewVerdict(p Project) (ReviewVerdict, error) {
	data, err := currentReviewReport(p)
	if err != nil {
		return ReviewVerdict{}, err
	}
	return parseReviewVerdict(data, p.TwoAxisReview)
}

// ValidateBlockedReview checks that a recorded blocked review still applies:
// the delivery content is the one reviewed and the report still holds that
// verdict.
func ValidateBlockedReview(p Project, c Contract, block *ReviewBlock) error {
	if block == nil || block.At.IsZero() {
		return fmt.Errorf("no blocked review recorded; record the actual verdict with mulix review")
	}
	subject, err := CurrentReviewSubject(p, c)
	if err != nil {
		return err
	}
	if block.Subject != subject {
		return fmt.Errorf("the blocked review no longer applies: reviewed content or acceptance inputs changed")
	}
	v, err := CurrentReviewVerdict(p)
	if err != nil {
		return err
	}
	if v.Result != ReviewBlocked || v.Reviewer != block.Reviewer || !slices.Equal(v.Blocking, block.Blocking) {
		return fmt.Errorf("the blocked review no longer applies: the report holds a different verdict")
	}
	return nil
}

func ValidateContentReview(p Project, c Contract, approval *ReviewApproval) error {
	if approval == nil || approval.At.IsZero() {
		return fmt.Errorf("no content-bound approval; obtain an actual review and record it with mulix review")
	}
	subject, err := CurrentReviewSubject(p, c)
	if err != nil {
		return err
	}
	if approval.Subject != subject {
		return fmt.Errorf("reviewed content or acceptance inputs changed; obtain a new review")
	}
	ref, err := CurrentReviewReference(p)
	if err != nil {
		return err
	}
	if ref != approval.Reviewer {
		return fmt.Errorf("reviewer no longer matches the recorded approval")
	}
	return nil
}
