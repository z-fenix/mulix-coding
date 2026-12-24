package quality

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func TestReviewRoundsCountBlockedContent(t *testing.T) {
	at := time.Unix(1_800_000_000, 0).UTC()
	a, b := ReviewSubject{Source: "a"}, ReviewSubject{Source: "b"}
	fix := func(used bool) *ReviewDecision {
		return &ReviewDecision{Choice: DecideFix, Reason: "known", Used: used, At: at}
	}
	verdict := func(finding string) ReviewVerdict {
		return ReviewVerdict{Reviewer: "r", Result: ReviewBlocked, Axes: []string{"spec"}, BlockedAxes: []string{"spec"}, Blocking: []string{finding}}
	}
	v := verdict("v").Digest()
	for _, tc := range []struct {
		name    string
		prev    *ReviewBlock
		subject ReviewSubject
		verdict string
		rounds  int
		decided bool
	}{
		{"the first", nil, a, "v", 1, false},
		{"other content", &ReviewBlock{Subject: a, Verdict: v, Round: 1, At: at}, b, "v", 2, false},
		{"the same review again", &ReviewBlock{Subject: a, Verdict: v, Round: 1, At: at}, a, "v", 1, false},
		{"another verdict on the same content", &ReviewBlock{Subject: a, Verdict: v, Round: 2, Decision: fix(false), At: at}, a, "w", 2, false},
		{"the same decided review again", &ReviewBlock{Subject: a, Verdict: v, Round: 2, Decision: fix(false), At: at}, a, "v", 2, true},
		{"unchanged after its fix round", &ReviewBlock{Subject: a, Verdict: v, Round: 4, Decision: fix(true), At: at}, a, "v", 4, false},
		{"the second re-review", &ReviewBlock{Subject: a, Verdict: v, Round: 2, At: at}, b, "w", 3, false},
		{"the third re-review", &ReviewBlock{Subject: a, Verdict: v, Round: 3, At: at}, b, "w", 4, false},
		{"the third after an early decision", &ReviewBlock{Subject: a, Verdict: v, Round: 3, Decision: fix(true), At: at}, b, "w", 4, false},
		{"still blocked after its fix round", &ReviewBlock{Subject: a, Verdict: v, Round: 4, Decision: fix(true), At: at}, b, "w", 5, false},
		{"after an amendment", &ReviewBlock{Subject: a, Verdict: v, Amended: true, At: at}, b, "w", 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := NextReviewBlock(tc.prev, tc.subject, verdict(tc.verdict), "rev", true, at)
			if got.Rounds() != tc.rounds || (got.Decision != nil) != tc.decided || got.Amended || got.Subject != tc.subject || got.Verdict != verdict(tc.verdict).Digest() || got.Revision != "rev" || !got.Committed || !slices.Equal(got.Findings, []string{tc.verdict}) {
				t.Fatalf("block = %+v, want round %d, decided %v", got, tc.rounds, tc.decided)
			}
			if wait := tc.rounds > 3 && !tc.decided; got.AwaitsDecision() != wait || (got.CheckDecided() != nil) != wait {
				t.Fatalf("awaits a decision: %v, want %v", got.AwaitsDecision(), wait)
			}
		})
	}
	var none *ReviewBlock
	if none.Rounds() != 0 || none.AwaitsDecision() || none.Waived() || none.CheckApproval(a, ReviewVerdict{}) != nil {
		t.Fatal("a change without a blocked review waits for a decision")
	}
	if amended := (&ReviewBlock{Amended: true, Round: 3}); amended.Rounds() != 0 || amended.AwaitsDecision() {
		t.Fatalf("an amended block still counts: %+v", amended)
	}
}

func TestReviewDecisionAnswersTheRecordedVerdict(t *testing.T) {
	p := fixture(t)
	at := time.Unix(1_800_000_000, 0).UTC()
	put(t, p.Root, p.ReportPath, blockedTwoAxisReview)
	v, err := CurrentReviewVerdict(p)
	if err != nil {
		t.Fatal(err)
	}
	subject := ReviewSubject{Source: "second"}
	block := NextReviewBlock(&ReviewBlock{Subject: ReviewSubject{Source: "first"}, Round: 1, At: at}, subject, v, "", false, at)
	for name, tc := range map[string]struct {
		block                *ReviewBlock
		choice, reason, want string
	}{
		"unknown choice": {block, "amend", "known", "takes fix or waive"},
		"no reason":      {block, DecideFix, " \n", "needs --reason"},
		"placeholder":    {block, DecideWaive, "TODO", "needs --reason"},
		"no block":       {nil, DecideFix, "known", "nothing to decide"},
		"first round":    {&ReviewBlock{Subject: subject, Verdict: v.Digest(), Round: 1, At: at}, DecideWaive, "known", "only a review that blocks again"},
		"other verdict":  {&ReviewBlock{Subject: subject, Verdict: "other", Round: 2, At: at}, DecideFix, "known", "the report must still hold it"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := tc.block.Decide(p, tc.choice, tc.reason, at)
			requireQualityError(t, err, tc.want)
		})
	}

	approved := func(deferred ...DeferredFinding) ReviewVerdict {
		return ReviewVerdict{Reviewer: "r", Result: ReviewApproved, Deferred: deferred}
	}
	changed := ReviewSubject{Source: "third"}
	// Undecided, the third re-review lets no approval pass, whatever changed.
	stopped := NextReviewBlock(&ReviewBlock{Subject: ReviewSubject{Source: "first"}, Round: 3, At: at}, subject, v, "", false, at)
	for _, s := range []ReviewSubject{subject, changed} {
		requireQualityError(t, stopped.CheckApproval(s, approved()), "a human decides")
		if err := block.CheckApproval(s, approved()); err != nil {
			t.Fatalf("an earlier round waits for a human: %v", err)
		}
	}

	fix, err := block.Decide(p, DecideFix, "one more\nround", at)
	if err != nil || fix.Decision.Reason != "one more round" || len(fix.Decision.Waived) != 0 || fix.AwaitsDecision() || block.Decision != nil {
		t.Fatalf("fix = %+v, %v; the original %+v", fix, err, block)
	}
	requireQualityError(t, fix.CheckApproval(subject, approved()), "chose another fix round, and nothing changed")
	if err := fix.CheckApproval(changed, approved()); err != nil {
		t.Fatalf("approval of the fix refused: %v", err)
	}
	// A fix may lie outside the reviewed content, such as a new receipt.
	used := *fix
	used.Decision = &ReviewDecision{Choice: DecideFix, Reason: "one more round", Used: true, At: at}
	if err := used.CheckApproval(subject, approved()); err != nil {
		t.Fatalf("approval after the fix round refused: %v", err)
	}

	// The human may choose anew.
	waive, err := fix.Decide(p, DecideWaive, "no caller passes it", at)
	if err != nil || !waive.Waived() || !slices.Equal(waive.Decision.Waived, v.Blocking) {
		t.Fatalf("waive = %+v, %v", waive, err)
	}
	finding, reason := v.Blocking[0], "no caller passes it"
	for name, d := range map[string]DeferredFinding{
		"no waiver":        {Axis: "spec", Finding: finding},
		"another reason":   {Axis: "spec", Finding: finding, Waiver: "it is fine"},
		"reworded finding": {Axis: "spec", Finding: "AC-001: minor", Waiver: reason},
	} {
		if err := waive.CheckApproval(subject, approved(d)); err == nil || !strings.Contains(err.Error(), "- "+finding) || !strings.Contains(err.Error(), reason) {
			t.Fatalf("%s: %v", name, err)
		}
	}
	requireQualityError(t, waive.CheckApproval(changed, approved()), "the human waived these blocking findings")
	if err := waive.CheckApproval(subject, approved(DeferredFinding{Axis: "standards", Finding: "smell"}, DeferredFinding{Axis: "spec", Finding: finding, Waiver: "Decided 12-21: no caller\n passes it"})); err != nil {
		t.Fatalf("approval with the waived finding refused: %v", err)
	}
	if d := (DeferredFinding{Axis: "spec", Finding: "AC-002 exits 1", Waiver: reason}); !d.waives("spec: AC-002 exits 1", reason) || d.waives("standards: AC-002 exits 1", reason) {
		t.Fatal("a finding's leading axis is not matched with the deferred entry's")
	}
}

// The first review of a change judges both axes; a re-review needs only the
// spec axis, but answers every blocking finding of the round before, whichever
// axis found it (AC-014, AC-015).
func TestReReviewAnswersEveryEarlierFinding(t *testing.T) {
	const standards, spec = "standards: SECURITY.md forbids it; run.go:3", "spec: AC-001 exits 1"
	both, one := []string{"standards", "spec"}, []string{"spec"}
	first, second := ReviewSubject{Source: "first"}, ReviewSubject{Source: "second"}
	blocked := func(axes []string, resolved []ResolvedFinding, findings ...string) ReviewVerdict {
		return ReviewVerdict{Reviewer: "r", Result: ReviewBlocked, Axes: axes, BlockedAxes: one, Blocking: findings, Resolved: resolved}
	}
	approved := func(axes []string, resolved ...ResolvedFinding) ReviewVerdict {
		return ReviewVerdict{Reviewer: "r", Result: ReviewApproved, Axes: axes, Resolved: resolved}
	}
	fixed := func(finding string) ResolvedFinding {
		return ResolvedFinding{Finding: finding, Result: "fixed in run.go"}
	}
	var none *ReviewBlock
	if err := none.CheckReview(first, approved(both), false); err != nil {
		t.Fatalf("a first review on both axes: %v", err)
	}
	for name, v := range map[string]ReviewVerdict{"approval": approved(one), "block": blocked(one, nil, spec)} {
		if err := none.CheckReview(first, v, false); err == nil || !strings.Contains(err.Error(), "standards and spec axes") {
			t.Errorf("first %s without the standards axis: %v", name, err)
		}
	}
	if err := none.CheckReview(second, approved(one), true); err != nil {
		t.Errorf("a re-review after an approval: %v", err)
	}

	round1 := NextReviewBlock(nil, first, blocked(both, nil, standards, spec), "", false, time.Unix(1, 0))
	waived := approved(one, fixed(standards))
	waived.Deferred = []DeferredFinding{{Axis: "spec", Finding: "AC-001 exits 1", Waiver: "nobody calls it"}}
	downgraded := waived
	downgraded.Deferred = []DeferredFinding{{Axis: "spec", Finding: "AC-001 exits 1"}}
	for _, tc := range []struct {
		name    string
		v       ReviewVerdict
		missing []string
	}{
		{"both resolved", approved(one, fixed(standards), fixed("spec:  AC-001\nexits 1")), nil},
		{"one waived by the human", waived, nil},
		{"one deferred without a word", downgraded, []string{spec}},
		{"only the spec axis answered", approved(one, fixed(spec)), []string{standards}},
		{"reworded", approved(one, fixed("spec: exit code"), fixed(standards)), []string{spec}},
		{"nothing answered", approved(both), []string{standards, spec}},
		{"still blocking", blocked(one, []ResolvedFinding{fixed(standards)}, spec), nil},
		{"blocked on something new", blocked(one, []ResolvedFinding{fixed(spec)}, "spec: AC-002"), []string{standards}},
	} {
		err := round1.CheckReview(second, tc.v, true)
		if (err != nil) != (len(tc.missing) != 0) {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		for _, f := range []string{standards, spec} {
			if err != nil && strings.Contains(err.Error(), "\n- "+f) != slices.Contains(tc.missing, f) {
				t.Errorf("%s: %v, want %q", tc.name, err, tc.missing)
			}
		}
	}

	// Correcting a verdict on the same content still answers the round before
	// it, not itself; an amendment starts over.
	round2 := NextReviewBlock(round1, second, blocked(one, []ResolvedFinding{fixed(standards), fixed(spec)}, "spec: AC-002"), "", false, time.Unix(2, 0))
	if err := round2.CheckReview(second, blocked(one, []ResolvedFinding{fixed(standards), fixed(spec)}, "spec: AC-002 exits 3"), true); err != nil {
		t.Errorf("a corrected verdict: %v", err)
	}
	if err := round2.CheckReview(second, blocked(one, nil, "spec: AC-002 exits 3"), true); err == nil || !strings.Contains(err.Error(), standards) {
		t.Errorf("a corrected verdict forgot round 1: %v", err)
	}
	if err := round2.CheckReview(ReviewSubject{Source: "third"}, approved(one, fixed("spec: AC-002")), true); err != nil {
		t.Errorf("round 3 answers round 2 only: %v", err)
	}
	amended := *round2
	amended.Amended = true
	if err := amended.CheckReview(second, approved(both), false); err != nil {
		t.Errorf("after an amendment: %v", err)
	}
}
