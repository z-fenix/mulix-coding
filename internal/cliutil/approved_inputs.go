package cliutil

import (
	"fmt"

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
	case flow.EventSpecComplete, flow.EventDesignSkipped:
		p.DesignPath, p.TasksDir = "", ""
	case flow.EventDesignApproved:
		p.TasksDir = ""
	case flow.EventTasksComplete:
	case flow.EventLightReady:
		p = s.AsLight().QualityProject(root)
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
	if event == flow.EventTasksComplete || event == flow.EventLightReady {
		approved.PlanPath, approved.Tasks = current.PlanPath, current.Tasks
	}
	s.ApprovedInputs = &approved
	return nil
}

func checkApprovedAmendmentInputs(s flow.State, to flow.Phase, current quality.AmendmentInputs, remotePlanVerified bool) error {
	approved := s.ApprovedInputs
	if approved != nil {
		if len(approved.Tasks) > 0 && !quality.SameTaskSet(*approved, current) {
			return fmt.Errorf("restore the approved task set before amending the change")
		}
		if (to == flow.PhaseDesign || to == flow.PhaseTasks) && approved.Spec.Path != "" && approved.Spec != current.Spec {
			return fmt.Errorf("specification differs from the approved version; amend from specify instead")
		}
		if to == flow.PhaseTasks && approved.Design.Path != "" && approved.Design != current.Design {
			return fmt.Errorf("design differs from the approved version; amend from design or specify instead")
		}
	}
	// A single-task plan is the approved spec itself: it has no card to restore.
	if flow.IsBefore(s.Phase, flow.PhaseBuild) || remotePlanVerified || s.SingleTask || (approved != nil && len(approved.Tasks) > 0) {
		return nil
	}
	return fmt.Errorf("this change has no record of the task set that was approved; restore the approved task cards before amending it")
}
