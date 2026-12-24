package quality

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// autoFixRounds is how many blocked reviews in a row return to build on their
// own: the first review and two re-reviews (ADR 0019). When the third re-review
// blocks too, a human decides.
const autoFixRounds = 3

// Choices a human has once a re-review blocks (ADR 0015). The third, an
// amendment, is recorded by mulix amend.
const (
	DecideFix   = "fix"
	DecideWaive = "waive"
)

// ReviewDecision is a human's answer to the blocked review that holds it. It
// is a local record, not proof of who decided.
type ReviewDecision struct {
	Choice string `yaml:"choice" json:"choice"`
	Reason string `yaml:"reason" json:"reason"`
	// Waived are the blocking findings a waiver covers. The report moves them
	// to deferred, so the verdict no longer names them as blocking.
	Waived []string `yaml:"waived,omitempty" json:"waived,omitempty"`
	// Used marks that the change went back to build on the decision. It does
	// not answer the next blocked verdict.
	Used bool      `yaml:"used,omitempty" json:"used,omitempty"`
	At   time.Time `yaml:"at" json:"at"`
}

// NextReviewBlock records a blocked verdict after prev, the blocked review the
// change had until now, if any. Blocking other content is a new round. The
// same verdict on the same content is the same review, and keeps the human's
// decision about it until the change went back to build on it.
func NextReviewBlock(prev *ReviewBlock, subject ReviewSubject, v ReviewVerdict, revision string, committed bool, at time.Time) *ReviewBlock {
	b := &ReviewBlock{Subject: subject, Verdict: v.Digest(), Revision: revision, Committed: committed, Findings: slices.Clone(v.Blocking), Round: 1, At: at}
	if prev == nil || prev.Amended {
		return b
	}
	b.Round, b.Before = prev.Rounds(), prev.open(subject, v)
	if prev.Subject != subject {
		b.Round++
	} else if d := prev.Decision; d != nil && !d.Used && prev.Verdict == b.Verdict {
		b.Decision = d
	}
	return b
}

// open are the findings of an earlier round that v, a verdict on subject, has
// to answer: those of b, or when v only corrects b, those b answered.
func (b *ReviewBlock) open(subject ReviewSubject, v ReviewVerdict) []string {
	switch {
	case b == nil || b.Amended:
		return nil
	case v.Result == ReviewBlocked && b.Subject == subject:
		return b.Before
	}
	return b.Findings
}

// CheckReview refuses a verdict on subject that reviews too little. The first
// review of a change judges both axes; a re-review needs only the spec axis,
// and says of every blocking finding of the round before, on either axis, what
// became of it (ADR 0018).
func (b *ReviewBlock) CheckReview(subject ReviewSubject, v ReviewVerdict, rereview bool) error {
	if !rereview && len(v.Axes) != 2 {
		return errReviewAxesMissing
	}
	var missing []string
	for _, f := range b.open(subject, v) {
		if !v.answers(f) {
			missing = append(missing, "- "+oneLine(f))
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("the re-review does not say what became of these blocking findings of the round before. List each, word for word, under resolved with its result, under deferred with the human's waiver, or again under blocking:\n%s", strings.Join(missing, "\n"))
	}
	return nil
}

// answers reports whether v states a result for an earlier blocking finding.
func (v ReviewVerdict) answers(finding string) bool {
	want := oneLine(finding)
	return slices.ContainsFunc(v.Resolved, func(r ResolvedFinding) bool { return oneLine(r.Finding) == want }) ||
		slices.ContainsFunc(v.Blocking, func(f string) bool { return oneLine(f) == want }) ||
		slices.ContainsFunc(v.Deferred, func(d DeferredFinding) bool { return d.Waiver != "" && d.waives(finding, "") })
}

// Rounds counts the reviews in a row that blocked the change, up to this one:
// an approval ends the count and an amendment starts it over.
func (b *ReviewBlock) Rounds() int {
	if b == nil || b.Amended {
		return 0
	}
	return max(b.Round, 1)
}

// AwaitsDecision reports whether the change waits for a human: the rounds it
// may fix on its own are used up and nobody decided how it goes on.
func (b *ReviewBlock) AwaitsDecision() bool {
	return b.Rounds() > autoFixRounds && b.Decision == nil
}

// Waived reports whether a human accepted the findings that block.
func (b *ReviewBlock) Waived() bool {
	return b != nil && b.Decision != nil && b.Decision.Choice == DecideWaive
}

// CheckDecided refuses to go on from a blocked review that awaits a decision,
// and names the choices.
func (b *ReviewBlock) CheckDecided() error {
	if !b.AwaitsDecision() {
		return nil
	}
	return fmt.Errorf("round %d of the review still blocks, so a human decides how the change goes on. Show them the blocking findings and record their choice: "+
		"mulix review --decide fix --reason \"...\" for one more fix round, "+
		"mulix review --decide waive --reason \"...\" to accept the findings, "+
		"or mulix amend <phase> --reason \"...\" to revise the approved inputs", b.Rounds())
}

// Decide returns b with a human's choice about its findings, which are read
// from the report. They may choose from the first re-review on, before the
// change waits for them. A later choice replaces an earlier one.
func (b *ReviewBlock) Decide(p Project, choice, reason string, at time.Time) (*ReviewBlock, error) {
	if choice != DecideFix && choice != DecideWaive {
		return nil, fmt.Errorf("--decide takes fix or waive, got %q; an amendment is recorded by mulix amend", choice)
	}
	if reason = oneLine(reason); !concrete(reason) {
		return nil, fmt.Errorf("--decide %s needs --reason: why the human chose it", choice)
	}
	if b == nil {
		return nil, fmt.Errorf("no blocked review recorded, so there is nothing to decide")
	}
	if b.Rounds() < 2 {
		return nil, fmt.Errorf("only a review that blocks again needs a decision; the first round returns to build with mulix state transition verify-fail")
	}
	v, err := BlockedVerdict(p, b)
	if err != nil {
		return nil, fmt.Errorf("the decision answers the recorded blocked verdict, so the report must still hold it: %w", err)
	}
	next, d := *b, ReviewDecision{Choice: choice, Reason: reason, At: at}
	if choice == DecideWaive {
		d.Waived = slices.Clone(v.Blocking)
	}
	next.Decision = &d
	return &next, nil
}

// CheckApproval refuses an approval that passes over the human's decision
// about b, the blocked review it would replace. None is needed
// while the change may still fix on its own.
func (b *ReviewBlock) CheckApproval(subject ReviewSubject, v ReviewVerdict) error {
	if err := b.CheckDecided(); err != nil {
		return fmt.Errorf("cannot record the approval: %w", err)
	}
	if b == nil || b.Decision == nil {
		return nil
	}
	d := b.Decision
	if !b.Waived() {
		if !d.Used && subject == b.Subject {
			return fmt.Errorf("cannot record the approval: the human chose another fix round, and nothing changed since the blocked review; return to build with mulix state transition verify-fail, or record a new choice with mulix review --decide")
		}
		return nil
	}
	var missing []string
	for _, f := range d.Waived {
		if !slices.ContainsFunc(v.Deferred, func(e DeferredFinding) bool { return e.waives(f, d.Reason) }) {
			missing = append(missing, "- "+oneLine(f))
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("cannot record the approval: the human waived these blocking findings, and the report's deferred list lacks them, word for word, with a waiver that gives the reason %q:\n%s", d.Reason, strings.Join(missing, "\n"))
	}
	return nil
}

// waives reports whether d lists finding, with or without the axis it leads
// with, as waived for reason.
func (d DeferredFinding) waives(finding, reason string) bool {
	want, got := oneLine(finding), oneLine(d.Finding)
	return (got == want || d.Axis+": "+got == want) && strings.Contains(oneLine(d.Waiver), reason)
}
