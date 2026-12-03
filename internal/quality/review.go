package quality

import (
	"fmt"
	"path/filepath"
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

func CurrentReviewReference(p Project) (string, error) {
	report, err := VerificationReportPath(p)
	if err != nil {
		return "", err
	}
	data, err := ReadProjectFile(p.Root, report)
	if err != nil {
		return "", fmt.Errorf("read review verdict: %w", err)
	}
	return reviewReference(data, p.TwoAxisReview)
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
