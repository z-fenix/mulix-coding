package flow

import (
	"fmt"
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
	RetainedDesign bool                    `yaml:"retained_design,omitempty"`
	DesignTrack    DesignTrack             `yaml:"design_track,omitempty"`
	PriorCandidate string                  `yaml:"prior_candidate,omitempty"`
	RetiredRuns    []quality.RunRecord     `yaml:"retired_runs,omitempty"`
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
	if to == PhaseClarify && s.WorkflowVersion() == WorkflowV2 {
		return fmt.Errorf("workflow v2 has no clarify phase; amend to specify, design or tasks")
	}
	if to != PhaseSpecify && to != PhaseClarify && to != PhaseDesign && to != PhaseTasks {
		return fmt.Errorf("amend to specify, clarify, design, or tasks; use the existing build recovery for implementation-only feedback")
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
	a.RetainedDesign = s.DesignApproved && (a.To == PhaseClarify || a.To == PhaseTasks)
	a.DesignTrack = s.DesignTrack
	var live []quality.RunRecord
	prefix := a.RetainedPrefix()
	for _, r := range s.QualityRuns {
		if !r.Finished.IsZero() && slices.ContainsFunc(prefix, func(t quality.TaskInput) bool { return t.Number == r.Task }) {
			live = append(live, r)
			continue
		}
		// The original observations and digests are retained, not requalified.
		// Human-readable suite output already lives in the report and scratch.
		r.Suites = slices.Clone(r.Suites)
		for i := range r.Suites {
			r.Suites[i].Output = ""
		}
		a.RetiredRuns = append(a.RetiredRuns, r)
	}
	s.Amendments = append(s.Amendments, a)
	s.QualityRuns = live
	s.RetireReviewApproval()
	s.invalidateVerification()
	s.ArchiveConfirmation = ArchivePending
	if a.To == PhaseSpecify || a.To == PhaseClarify {
		s.ClarifySkipped = false
	}
	if a.To == PhaseSpecify || a.To == PhaseDesign {
		track := s.DesignTrack
		s.DesignTrack, s.DesignPath, s.DesignApproved = "", "", false
		// A v2 classification only moves up: returning to specify keeps it,
		// and design work makes a bounded change architectural.
		if s.WorkflowVersion() == WorkflowV2 {
			s.DesignTrack = track
			if a.To == PhaseDesign {
				s.DesignTrack = TrackArchitectural
			}
		}
	}
	if a.To == PhaseSpecify {
		s.SpecApproved = false
	}
	s.Phase = a.To
}

// CanDowngradeTrack reports whether a v2 change may still move from
// architectural to bounded: only while its first spec is unconfirmed in
// specify. v1 changes classify freely in design.
func (s State) CanDowngradeTrack() bool {
	return s.WorkflowVersion() != WorkflowV2 || s.DesignTrack != TrackArchitectural ||
		(s.Phase == PhaseSpecify && !s.SpecApproved && len(s.Amendments) == 0)
}
