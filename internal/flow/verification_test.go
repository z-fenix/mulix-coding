package flow

import (
	"github.com/z-fenix/mulix-coding/internal/quality"
	"testing"
)

func TestApplyNewVerificationCycleInvalidatesOnlyFinalEvidence(t *testing.T) {
	for _, tc := range []struct {
		phase Phase
		event Event
	}{{PhaseBuild, EventBuildComplete}, {PhaseVerify, EventVerifyFail}, {PhaseArchive, EventVerifyFail}, {PhaseArchive, EventArchiveFeedback}} {
		t.Run(string(tc.phase)+"/"+string(tc.event), func(t *testing.T) {
			s := New("x", "")
			s.Phase = tc.phase
			// Flow fixtures are not runner receipts; only the invalidation effect and
			// Apply's copy semantics are under test here.
			s.QualityRuns = []quality.RunRecord{{ID: "task-history", Task: 1, Stage: "green", Success: true}, {ID: "old-final", Stage: "verify", Success: true}}
			next, err := Apply(s, tc.event)
			if err != nil {
				t.Fatal(err)
			}
			if next.QualityRuns[1].Success || next.QualityRuns[1].Error == "" {
				t.Fatal("old final verification remained reusable")
			}
			if !next.QualityRuns[0].Success {
				t.Fatal("historical task provenance was invalidated")
			}
			if !s.QualityRuns[1].Success || s.QualityRuns[1].Error != "" {
				t.Fatal("Apply mutated its input's receipt slice")
			}
			if next.VerifyResult != VerifyPending {
				t.Fatal("new cycle did not reset result")
			}
		})
	}
}

// A human's decision about a blocked review covers one return to build, and
// Apply leaves the state it was given alone.
func TestReturnToBuildUsesTheReviewDecision(t *testing.T) {
	for _, tc := range []struct {
		phase Phase
		event Event
	}{{PhaseVerify, EventVerifyFail}, {PhaseArchive, EventVerifyFail}, {PhaseArchive, EventArchiveFeedback}} {
		s := State{Change: "c", Phase: tc.phase, ReviewBlocked: &quality.ReviewBlock{Round: 2, Decision: &quality.ReviewDecision{Choice: quality.DecideFix, Reason: "known"}}}
		next, err := Apply(s, tc.event)
		if err != nil {
			t.Fatal(err)
		}
		if b := next.ReviewBlocked; b == nil || b.Round != 2 || b.Decision == nil || !b.Decision.Used || b.Decision.Reason != "known" {
			t.Fatalf("%s from %s: block %+v", tc.event, tc.phase, next.ReviewBlocked)
		}
		if s.ReviewBlocked.Decision.Used {
			t.Fatalf("%s from %s changed its input", tc.event, tc.phase)
		}
		s.ReviewBlocked = &quality.ReviewBlock{Round: 1}
		if next, err = Apply(s, tc.event); err != nil || next.ReviewBlocked != s.ReviewBlocked {
			t.Fatalf("%s from %s touched an undecided block: %+v, %v", tc.event, tc.phase, next.ReviewBlocked, err)
		}
	}
}

// An amendment answers a blocked review: its findings stay for the work to
// come, and the rounds start over.
func TestAmendmentRestartsTheReviewRounds(t *testing.T) {
	block := &quality.ReviewBlock{Verdict: "v", Revision: "r", Round: 3, Decision: &quality.ReviewDecision{Choice: quality.DecideFix, Reason: "known"}}
	s := State{Phase: PhaseVerify, ReviewBlocked: block}
	s.BeginAmendment(Amendment{From: PhaseVerify, To: PhaseTasks})
	if b := s.ReviewBlocked; b == nil || !b.Amended || b.Rounds() != 0 || b.Decision != nil || b.AwaitsDecision() || b.Verdict != "v" || b.Revision != "r" {
		t.Fatalf("block after the amendment = %+v", s.ReviewBlocked)
	}
	if block.Round != 3 || block.Decision == nil {
		t.Fatalf("the amendment changed the earlier record: %+v", block)
	}
}
