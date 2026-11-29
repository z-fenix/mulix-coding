package flow

import (
	"slices"

	"github.com/z-fenix/mulix-coding/internal/quality"
)

func (s State) TaskSet() *quality.TaskSet {
	for i := len(s.Amendments) - 1; i >= 0; i-- {
		if current := s.Amendments[i].TaskSet; current != nil {
			return current
		}
	}
	return nil
}

func (a Amendment) RetainedPrefix() []quality.TaskInput {
	if a.TaskSet != nil {
		return a.Before.Tasks[:max(0, min(a.KeepPrefix, len(a.Before.Tasks)))]
	}
	i := slices.IndexFunc(a.Before.Tasks, func(t quality.TaskInput) bool { return t.Number == a.FirstAffected })
	if i <= 0 {
		return nil
	}
	return a.Before.Tasks[:i]
}
