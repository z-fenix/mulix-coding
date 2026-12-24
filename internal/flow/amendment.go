package flow

import (
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/z-fenix/mulix-coding/internal/quality"
)

type Amendment struct {
	From           Phase                   `yaml:"from"`
	To             Phase                   `yaml:"to"`
	Reason         string                  `yaml:"reason"`
	At             time.Time               `yaml:"at"`
	FirstAffected  int                     `yaml:"first_affected_task"`
	Before         quality.AmendmentInputs `yaml:"before"`
	PriorCandidate string                  `yaml:"prior_candidate,omitempty"`
	RetiredRun     *quality.RunRecord      `yaml:"retired_run,omitempty"`
	ApprovedPlan   string                  `yaml:"approved_plan,omitempty"`
	TaskSet        *quality.TaskSet        `yaml:"task_set,omitempty"`
	KeepPrefix     int                     `yaml:"keep_prefix,omitempty"`
}

func (s State) LatestAmendment() *Amendment {
	if n := len(s.Amendments); n != 0 {
		return &s.Amendments[n-1]
	}
	return nil
}

func IsBefore(a, b Phase) bool {
	i, j := slices.Index(Phases, a), slices.Index(Phases, b)
	return i >= 0 && j >= 0 && i < j
}

func (s State) CheckAmendmentTarget(to Phase) error {
	if s.Archived {
		return fmt.Errorf("archived change %q is read-only; create a new change", s.Change)
	}
	if to != PhaseSpecify && to != PhaseTasks {
		return fmt.Errorf("amend to specify or tasks; use the existing build recovery for implementation-only feedback")
	}
	if !IsBefore(to, s.Phase) {
		return fmt.Errorf("an amendment must return to an earlier phase (current %s, requested %s)", s.Phase, to)
	}
	return nil
}

func (s *State) BeginAmendment(a Amendment) {
	if s.Integration != nil && s.Integration.Candidate != nil {
		a.PriorCandidate = s.Integration.Candidate.OID
	}
	if s.FinalRun != nil {
		// The original observations and digests are retained, not requalified.
		// Human-readable suite output already lives in the report and scratch.
		r := *s.FinalRun
		r.Suites = slices.Clone(r.Suites)
		for i := range r.Suites {
			r.Suites[i].Output = ""
		}
		a.RetiredRun = &r
		// What failed did so on the content, whatever the plan says next.
		s.SuiteFailures = quality.AddSuiteFailures(s.SuiteFailures, *s.FinalRun)
	}
	// Only the tasks before the first affected one stay finished.
	prefix := a.RetainedPrefix()
	commits := maps.Clone(s.TaskCommits)
	maps.DeleteFunc(commits, func(n int, _ string) bool {
		return !slices.ContainsFunc(prefix, func(t quality.TaskInput) bool { return t.Number == n })
	})
	s.Amendments = append(s.Amendments, a)
	s.TaskCommits, s.FinalRun = commits, nil
	// A human waived failures and let suites be owed for the plan this
	// replaces. The retired final run keeps the decisions it used.
	s.BaselineWaivers = nil
	s.OwedSuites = nil
	// Every amendment returns to where the plan is made again.
	s.SingleTask = false
	s.RetireReviewApproval()
	if s.ReviewBlocked != nil {
		b := *s.ReviewBlocked
		b.Round, b.Decision, b.Amended = 0, nil, true
		s.ReviewBlocked = &b
	}
	s.invalidateVerification()
	s.ArchiveConfirmation = ArchivePending
	s.Approval = nil
	s.Phase = a.To
}
