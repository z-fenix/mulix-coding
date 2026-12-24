package flow

import (
	"github.com/z-fenix/mulix-coding/internal/quality"
	"testing"
)

func TestApplyNewVerificationCycleInvalidatesTheFinalRun(t *testing.T) {
	for _, tc := range []struct {
		phase Phase
		event Event
	}{{PhaseBuild, EventBuildComplete}, {PhaseVerify, EventVerifyFail}, {PhaseArchive, EventVerifyFail}, {PhaseArchive, EventArchiveFeedback}} {
		t.Run(string(tc.phase)+"/"+string(tc.event), func(t *testing.T) {
			s := New("x", "")
			s.Phase = tc.phase
			s.RecordTaskCommit(1, "finished")
			s.FinalRun = &quality.RunRecord{ID: "old-final", Success: true}
			next, err := Apply(s, tc.event)
			if err != nil {
				t.Fatal(err)
			}
			if next.FinalRun.Success || next.FinalRun.Error == "" {
				t.Fatal("old final verification remained reusable")
			}
			if next.TaskCommits[1] != "finished" {
				t.Fatal("a new cycle forgot a finished task")
			}
			if !s.FinalRun.Success || s.FinalRun.Error != "" {
				t.Fatal("Apply mutated its input's final run")
			}
			if next.VerifyResult != VerifyPending {
				t.Fatal("new cycle did not reset result")
			}
		})
	}
}

// Recording a commit leaves the state it copied alone, and a task finished
// again names its latest commit.
func TestRecordTaskCommitCopiesTheRecord(t *testing.T) {
	first := New("x", "")
	first.RecordTaskCommit(1, "a")
	second := first
	second.RecordTaskCommit(1, "b")
	second.RecordTaskCommit(2, "c")
	if first.TaskCommits[1] != "a" || len(first.TaskCommits) != 1 || second.TaskCommits[1] != "b" || second.TaskCommits[2] != "c" {
		t.Fatalf("commits = %v, then %v", first.TaskCommits, second.TaskCommits)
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

// An amendment that leaves the content alone leaves its suites unstable.
func TestAmendmentKeepsWhichSuitesFailed(t *testing.T) {
	failed := quality.RunRecord{ID: "one", Snapshot: quality.Snapshot{Source: "a"}, Suites: []quality.SuiteResult{{ID: "unit", ExitCode: 1, Failed: 1}}}
	s := State{Phase: PhaseVerify, FinalRun: &failed}
	s.BeginAmendment(Amendment{From: PhaseVerify, To: PhaseTasks})
	if s.FinalRun != nil || len(s.SuiteFailures) != 1 || s.SuiteFailures[0].Suite != "unit" || s.SuiteFailures[0].Run != "one" {
		t.Fatalf("suite failures after the amendment = %+v", s.SuiteFailures)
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
