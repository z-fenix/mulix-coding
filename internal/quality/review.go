package quality

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
)

// ReviewSubject contains content and scope, not the Git commit or the final run.
type ReviewSubject struct {
	Project  string `yaml:"project" json:"project"`
	Change   string `yaml:"change" json:"change"`
	Contract string `yaml:"contract" json:"contract"`
	Source   string `yaml:"source" json:"source"`
	Tests    string `yaml:"tests" json:"tests"`
}

// ReviewApproval binds the report's approved verdict to the content it
// reviewed. The verdict itself lives in the report: Verdict is its digest.
type ReviewApproval struct {
	Subject ReviewSubject `yaml:"subject" json:"subject"`
	Verdict string        `yaml:"verdict" json:"verdict"`
	// Revision is the commit checked out when the approval was recorded, and
	// Committed marks that it held exactly the reviewed content: only that can
	// be told from what a later merge brings in (ADR 0018).
	Revision  string    `yaml:"revision,omitempty" json:"revision,omitempty"`
	Committed bool      `yaml:"committed,omitempty" json:"committed,omitempty"`
	At        time.Time `yaml:"at" json:"at"`
}

// Digest identifies a verdict's content: reviewer, result, axes and
// findings, resolved and deferred ones included.
func (v ReviewVerdict) Digest() string {
	data, _ := json.Marshal([]any{"mulix.review-verdict.v2", v.Reviewer, v.Result, v.Axes, v.BlockedAxes, v.Blocking, v.Resolved, v.Deferred})
	return Digest(data)
}

func CurrentReviewSubject(ctx context.Context, p Project, c Contract) (ReviewSubject, error) {
	s, err := fingerprint(ctx, p, c, false)
	if err != nil {
		return ReviewSubject{}, err
	}
	return ReviewSubject{Project: s.Project, Change: s.Change, Contract: s.Contract, Source: s.Source, Tests: s.Tests}, nil
}

// ProvenBy notes the commit that holds the approved content once a final run
// on that content shows it: a review may come before its content's commit.
func (a *ReviewApproval) ProvenBy(ctx context.Context, p Project, c Contract, r RunRecord) *ReviewApproval {
	if a == nil || !r.Committed || a.Committed {
		return a
	}
	if now, err := CurrentReviewSubject(ctx, p, c); err != nil || now != a.Subject {
		return a
	}
	proven := *a
	proven.Revision, proven.Committed = r.Snapshot.Revision, true
	return &proven
}

// ReviewBlock is a recorded two-axis review that found blocking findings in
// its subject. It justifies returning to build while that subject is current.
// Like an approval it binds the report's verdict by digest.
type ReviewBlock struct {
	Subject ReviewSubject `yaml:"subject" json:"subject"`
	Verdict string        `yaml:"verdict" json:"verdict"`
	// Revision is the Git commit checked out when the verdict was recorded,
	// the starting point of the incremental re-review. Empty outside Git.
	// Committed marks that it held exactly the reviewed content.
	Revision  string `yaml:"revision,omitempty" json:"revision,omitempty"`
	Committed bool   `yaml:"committed,omitempty" json:"committed,omitempty"`
	// Findings are the blocking findings: the re-review says what became of
	// each. Before are those of the round before, which this one answered.
	Findings []string `yaml:"findings,omitempty" json:"findings,omitempty"`
	Before   []string `yaml:"before,omitempty" json:"before,omitempty"`
	// Round counts the reviews in a row that blocked the change; read it with
	// Rounds. From the second on it may hold the human's Decision (ADR 0015).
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
func ValidateBlockedReview(ctx context.Context, p Project, c Contract, block *ReviewBlock) error {
	if block == nil || block.At.IsZero() {
		return fmt.Errorf("no blocked review recorded; record the actual verdict with mulix review")
	}
	if err := block.CheckContent(ctx, p, c); err != nil {
		return err
	}
	_, err := BlockedVerdict(p, block)
	return err
}

// CheckContent checks that the content b reviewed is still the current one.
func (b *ReviewBlock) CheckContent(ctx context.Context, p Project, c Contract) error {
	if err := checkReviewed(ctx, p, c, b.Subject, b.Revision, b.Committed); err != nil {
		return fmt.Errorf("the blocked review no longer applies: reviewed content or acceptance inputs changed (%w)", err)
	}
	return nil
}

func ValidateContentReview(ctx context.Context, p Project, c Contract, approval *ReviewApproval) error {
	if approval == nil || approval.At.IsZero() {
		return fmt.Errorf("no content-bound approval; obtain an actual review and record it with mulix review")
	}
	if err := checkReviewed(ctx, p, c, approval.Subject, approval.Revision, approval.Committed); err != nil {
		return fmt.Errorf("reviewed content or acceptance inputs changed; obtain a new review (%w)", err)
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
