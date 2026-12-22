package guard

import (
	"context"
	"fmt"

	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/quality"
)

// Where a task stands in the build.
const (
	TaskComplete = "complete"
	TaskReady    = "ready"
	TaskBlocked  = "blocked"
	// TaskInspect is a finished task whose commit the branch lost.
	TaskInspect = "inspect"
)

// HandoffTask is one task of the plan for whoever takes the build over.
type HandoffTask struct {
	ID     int    `json:"id"`
	Title  string `json:"title"`
	Path   string `json:"path"`
	Status string `json:"status"`
	Commit string `json:"commit,omitempty"`
	Note   string `json:"note,omitempty"`
}

// HandoffTasks says of every active task, in the plan's order, whether it is
// finished, can start now or waits for another. A light change has no tasks to
// list.
func HandoffTasks(ctx context.Context, root string, s flow.State) ([]HandoffTask, error) {
	if err := CheckAmendment(root, s); err != nil {
		return nil, err
	}
	p := s.QualityProject(root)
	docs, err := quality.ReadTaskDocuments(p)
	if err != nil || p.Light {
		return nil, err
	}
	complete := map[int]bool{}
	tasks := make([]HandoffTask, len(docs))
	for i, doc := range docs {
		row := HandoffTask{ID: doc.Number, Title: doc.Title, Path: doc.Path, Status: TaskReady}
		if commit, recorded := s.TaskCommits[doc.Number]; recorded {
			row.Status, row.Commit = TaskComplete, commit
			if err := InHistory(ctx, root, doc.Number, commit); err != nil {
				row.Status, row.Note = TaskInspect, err.Error()
			}
		}
		complete[doc.Number] = row.Status == TaskComplete
		tasks[i] = row
	}
	for i, doc := range docs {
		if tasks[i].Status != TaskReady {
			continue
		}
		var waiting []int
		for _, id := range doc.Blockers {
			if !complete[id] {
				waiting = append(waiting, id)
			}
		}
		if len(waiting) > 0 {
			tasks[i].Status, tasks[i].Note = TaskBlocked, fmt.Sprintf("Waiting for Task IDs %v.", waiting)
		}
	}
	return tasks, nil
}
