package cliutil

import (
	"context"
	"fmt"
	"reflect"

	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/quality"
	"github.com/z-fenix/mulix-coding/internal/tracker"
)

func readSupersedingDraft(ctx context.Context, root string, s flow.State, prior *flow.Amendment) (quality.AmendmentInputs, error) {
	p := s.QualityProject(root)
	inputs, err := quality.ReadDraftAmendmentInputs(p)
	if err != nil {
		return inputs, err
	}
	if err := quality.CheckSurvivingTaskPaths(prior.Before, inputs, prior.TaskSet); err != nil {
		return inputs, err
	}
	if s.Tracker == nil || s.Tracker.Target.Kind == "markdown" {
		return inputs, nil
	}

	b, client := s.Tracker, tracker.Client{}
	for slot, binding := range b.Issues {
		if prior.TaskSet.Active(slot) && !binding.Published() {
			return inputs, fmt.Errorf("reconcile pending %s publication before superseding the amendment", tracker.SlotName(slot))
		}
	}
	if err := checkWorkflowTarget(ctx, client, b.Target); err != nil {
		return inputs, err
	}
	verify := func(id int, input quality.ArtifactInput) error {
		if input.Path == "" {
			return fmt.Errorf("%s lost its bound snapshot", tracker.SlotName(id))
		}
		md, err := quality.ReadProjectFile(root, input.Path)
		if err != nil {
			return err
		}
		if quality.Digest(md) != input.SHA256 {
			return fmt.Errorf("draft changed during tracker verification; preview again")
		}
		_, err = b.VerifySnapshot(ctx, client, id, input.Path, md)
		return err
	}
	if err := verify(0, inputs.Spec); err != nil {
		return inputs, err
	}
	for _, task := range inputs.Tasks {
		if _, bound := b.Issues[task.Number]; bound {
			if err := verify(task.Number, task.ArtifactInput); err != nil {
				return inputs, err
			}
		}
	}
	current, err := quality.ReadDraftAmendmentInputs(p)
	if err != nil {
		return inputs, err
	}
	if !reflect.DeepEqual(inputs, current) {
		return inputs, fmt.Errorf("draft changed during tracker verification; preview again")
	}
	return inputs, nil
}
