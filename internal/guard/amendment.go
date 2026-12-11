package guard

import (
	"fmt"

	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/quality"
)

// CheckAmendment is shared by phase exits and operations that publish drafts or
// record new evidence. Only an approved structural amendment may change order
// or membership, and it never changes a surviving task's path.
func CheckAmendment(root string, s flow.State) error {
	a := s.LatestAmendment()
	if a == nil {
		return nil
	}
	p := s.QualityProject(root)
	in, err := quality.ReadAmendmentInputs(p)
	if err != nil {
		return err
	}
	before := a.Before
	if a.TaskSet == nil && len(before.Tasks) > 0 && !quality.SameTaskSet(before, in) {
		return fmt.Errorf("amendment cannot change the task set (numbers, files or bindings) without an approved task order")
	}
	if a.TaskSet != nil {
		var ids []int
		for _, task := range in.Tasks {
			ids = append(ids, task.Number)
		}
		if err := a.TaskSet.CheckOrder(ids); err != nil {
			return err
		}
		if err := quality.CheckSurvivingTaskPaths(before, in, a.TaskSet); err != nil {
			return err
		}
	}
	if in.Spec.Path != before.Spec.Path {
		return fmt.Errorf("amendment must keep the original specification path")
	}
	if (a.To == flow.PhaseDesign || a.To == flow.PhaseTasks) && in.Spec != before.Spec {
		return fmt.Errorf("specification changed outside this amendment; return to specify")
	}
	if a.RetainedDesign && (!s.DesignApproved || s.DesignTrack != a.DesignTrack || in.Design != before.Design) {
		return fmt.Errorf("retained design changed outside this amendment; return to design")
	}
	// A retained task's receipt is checked against the suites it ran, so
	// a policy change alone does not end the retention (ADR 0012).
	if prefix := a.RetainedPrefix(); len(prefix) > 0 {
		for i, prior := range prefix {
			if i >= len(in.Tasks) || prior != in.Tasks[i] {
				return fmt.Errorf("Task %d is outside the approved amendment; restore it or revise from that task", prior.Number)
			}
		}
	}
	if !flow.IsBefore(s.Phase, flow.PhaseBuild) {
		c, err := quality.LoadContract(p)
		if err != nil {
			return err
		}
		approved, err := quality.ApprovedPlanMatches(p, c, a.ApprovedPlan)
		if err != nil {
			return err
		}
		if !approved {
			return fmt.Errorf("amended plan is not the approved revision; return to the earliest affected phase")
		}
	}
	return nil
}

func checkAmendmentReadiness(root string, s flow.State) Result {
	r := qualityResult("amendment-current", CheckAmendment(root, s))
	r.BlocksRecovery = !r.Pass
	return r
}
