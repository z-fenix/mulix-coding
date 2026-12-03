package cliutil

import (
	"fmt"
	"path/filepath"
	"slices"

	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/quality"
)

func recordApprovedInputs(root string, s *flow.State, event flow.Event) error {
	p := s.QualityProject(root)
	var approved quality.AmendmentInputs
	if s.ApprovedInputs != nil {
		approved = *s.ApprovedInputs
	}
	switch event {
	case flow.EventSpecComplete, flow.EventClarifyComplete, flow.EventClarifySkipped, flow.EventDesignSkipped:
		p.DesignPath = ""
		p.TasksPath, p.TasksDir = "", ""
	case flow.EventDesignApproved:
		p.TasksPath, p.TasksDir = "", ""
	case flow.EventTasksComplete:
	default:
		return nil
	}
	current, err := quality.ReadAmendmentInputs(p)
	if err != nil {
		return fmt.Errorf("record approved inputs: %w", err)
	}
	if (event == flow.EventDesignApproved || event == flow.EventTasksComplete) && approved.Spec.Path != "" && current.Spec != approved.Spec {
		return fmt.Errorf("specification changed after approval; return to the earliest affected phase")
	}
	if event == flow.EventTasksComplete && approved.Design.Path != "" && current.Design != approved.Design {
		return fmt.Errorf("design changed after approval; return to design")
	}
	approved.Spec, approved.Criteria = current.Spec, current.Criteria
	if event == flow.EventDesignApproved || event == flow.EventTasksComplete {
		approved.Design = current.Design
	}
	if event == flow.EventTasksComplete {
		approved.PlanPath, approved.Tasks, approved.Policy = current.PlanPath, current.Tasks, current.Policy
	}
	s.ApprovedInputs = &approved
	return nil
}

func checkApprovedAmendmentInputs(root string, s flow.State, to flow.Phase, current quality.AmendmentInputs, remotePlanVerified bool) error {
	approved := s.ApprovedInputs
	if approved != nil {
		if len(approved.Tasks) > 0 && !quality.SameTaskSet(*approved, current) {
			return fmt.Errorf("restore the approved task set before amending the change")
		}
		if (to == flow.PhaseDesign || to == flow.PhaseTasks) && approved.Spec.Path != "" && approved.Spec != current.Spec {
			return fmt.Errorf("specification differs from the approved version; amend from specify instead")
		}
		if to == flow.PhaseClarify && len(approved.Criteria) > 0 && !quality.SameCriteria(approved.Criteria, current.Criteria) {
			return fmt.Errorf("acceptance criteria differ from the approved version; amend from specify instead")
		}
		if (to == flow.PhaseClarify || to == flow.PhaseTasks) && approved.Design.Path != "" && approved.Design != current.Design {
			return fmt.Errorf("design differs from the approved version; amend from design or specify instead")
		}
	}
	if flow.IsBefore(s.Phase, flow.PhaseBuild) || remotePlanVerified || (approved != nil && len(approved.Tasks) > 0) {
		return nil
	}
	// Before 2A there was no plan checkpoint. A genuine receipt at the exact
	// current contract can establish its task identities; a live draft cannot.
	p := s.QualityProject(root)
	c, err := quality.LoadContract(p)
	if err == nil {
		version, versionErr := quality.ContractVersion(p, c)
		physical, rootErr := filepath.EvalSymlinks(root)
		if versionErr == nil && rootErr == nil && slices.ContainsFunc(s.QualityRuns, func(r quality.RunRecord) bool {
			return r.Schema == "" && r.Success && !r.Finished.IsZero() && r.Snapshot.Change == s.Change && r.Snapshot.Project == quality.Digest([]byte(physical)) && r.Snapshot.Contract == version
		}) {
			return nil
		}
	}
	return fmt.Errorf("cannot establish the original task set for this older change; use the unchanged plan with an existing execution receipt or verified bindings")
}
