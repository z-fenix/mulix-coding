package quality

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"time"
)

// ReviewSubject contains content and scope, not the Git commit or the final run.
type ReviewSubject struct {
	Project  string `yaml:"project" json:"project"`
	Change   string `yaml:"change" json:"change"`
	Contract string `yaml:"contract" json:"contract"`
	Source   string `yaml:"source" json:"source"`
	Tests    string `yaml:"tests" json:"tests"`
	Design   string `yaml:"design,omitempty" json:"design,omitempty"`
}

// ReviewApproval binds the report's approved verdict to the content it
// reviewed. The verdict itself lives only in the report (ADR 0010): Verdict
// is its digest.
type ReviewApproval struct {
	Subject ReviewSubject `yaml:"subject" json:"subject"`
	Verdict string        `yaml:"verdict" json:"verdict"`
	At      time.Time     `yaml:"at" json:"at"`
}

// Digest identifies a verdict's content: reviewer, result, axes and
// findings, deferred ones included.
func (v ReviewVerdict) Digest() string {
	data, _ := json.Marshal([]any{"mulix.review-verdict.v1", v.Reviewer, v.Result, v.BlockedAxes, v.Blocking, v.Deferred})
	return Digest(data)
}

func CurrentReviewSubject(p Project, c Contract) (ReviewSubject, error) {
	s, err := fingerprint(p, c, false)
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
// Like an approval it binds the report's verdict by digest.
type ReviewBlock struct {
	Subject ReviewSubject `yaml:"subject" json:"subject"`
	Verdict string        `yaml:"verdict" json:"verdict"`
	// Revision is the Git commit checked out when the verdict was recorded,
	// the starting point of the incremental re-review. Empty outside Git.
	Revision string `yaml:"revision,omitempty" json:"revision,omitempty"`
	// Round counts the reviews in a row that blocked the change; read it with
	// Rounds. From the second on, Decision is the human's (ADR 0015).
	Round    int             `yaml:"round,omitempty" json:"round,omitempty"`
	Decision *ReviewDecision `yaml:"decision,omitempty" json:"decision,omitempty"`
	// Amended marks that an amendment answered the block: the findings stay
	// for the work to come, and the count starts over.
	Amended bool      `yaml:"amended,omitempty" json:"amended,omitempty"`
	At      time.Time `yaml:"at" json:"at"`
}

// BlockedVerdict reads the report's blocked verdict that block records. It
// fails once the report holds a different verdict.
func BlockedVerdict(p Project, block *ReviewBlock) (ReviewVerdict, error) {
	v, err := CurrentReviewVerdict(p)
	if err != nil {
		return v, err
	}
	if v.Result != ReviewBlocked || v.Digest() != block.Verdict {
		return v, fmt.Errorf("the blocked review no longer applies: the report holds a different verdict")
	}
	return v, nil
}

// CurrentReviewVerdict reads the approved or blocked review record in the
// verification report.
func CurrentReviewVerdict(p Project) (ReviewVerdict, error) {
	data, err := ReadProjectFile(p.Root, p.ReportPath)
	if err != nil {
		return ReviewVerdict{}, fmt.Errorf("read review verdict: %w", err)
	}
	return parseReviewVerdict(data)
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
	_, err = BlockedVerdict(p, block)
	return err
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
	v, err := CurrentReviewVerdict(p)
	if err != nil {
		return err
	}
	if v.Result != ReviewApproved || v.Digest() != approval.Verdict {
		return fmt.Errorf("the report's review verdict changed since it was recorded; record it again with mulix review")
	}
	return nil
}
