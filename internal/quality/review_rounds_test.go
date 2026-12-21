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
	for _, tc := range []struct {
		name    string
		prev    *ReviewBlock
		subject ReviewSubject
		verdict string
		rounds  int
		decided bool
	}{
		{"the first", nil, a, "v", 1, false},
		{"other content", &ReviewBlock{Subject: a, Verdict: "v", Round: 1, At: at}, b, "v", 2, false},
		{"the same review again", &ReviewBlock{Subject: a, Verdict: "v", Round: 1, At: at}, a, "v", 1, false},
		{"another verdict on the same content", &ReviewBlock{Subject: a, Verdict: "v", Round: 2, Decision: fix(false), At: at}, a, "w", 2, false},
		{"the same decided review again", &ReviewBlock{Subject: a, Verdict: "v", Round: 2, Decision: fix(false), At: at}, a, "v", 2, true},
		{"unchanged after its fix round", &ReviewBlock{Subject: a, Verdict: "v", Round: 2, Decision: fix(true), At: at}, a, "v", 2, false},
		{"still blocked after its fix round", &ReviewBlock{Subject: a, Verdict: "v", Round: 2, Decision: fix(true), At: at}, b, "w", 3, false},
		{"a record from before mulix counted", &ReviewBlock{Subject: a, Verdict: "v", At: at}, b, "w", 2, false},
		{"after an amendment", &ReviewBlock{Subject: a, Verdict: "v", Amended: true, At: at}, b, "w", 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := NextReviewBlock(tc.prev, tc.subject, tc.verdict, "rev", at)
			if got.Rounds() != tc.rounds || (got.Decision != nil) != tc.decided || got.Amended || got.Subject != tc.subject || got.Verdict != tc.verdict || got.Revision != "rev" {
				t.Fatalf("block = %+v, want round %d, decided %v", got, tc.rounds, tc.decided)
			}
			if wait := tc.rounds > 1 && !tc.decided; got.AwaitsDecision() != wait || (got.CheckDecided() != nil) != wait {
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
	p := nativeApprovalFixture(t)
	at := time.Unix(1_800_000_000, 0).UTC()
	put(t, p.Root, p.ReportPath, blockedTwoAxisReview)
	v, err := CurrentReviewVerdict(p)
	if err != nil {
		t.Fatal(err)
	}
	subject := ReviewSubject{Source: "second"}
	block := NextReviewBlock(&ReviewBlock{Subject: ReviewSubject{Source: "first"}, Round: 1, At: at}, subject, v.Digest(), "", at)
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
	// Undecided, no approval passes, whatever changed.
	for _, s := range []ReviewSubject{subject, changed} {
		requireQualityError(t, block.CheckApproval(s, approved()), "a human decides")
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
