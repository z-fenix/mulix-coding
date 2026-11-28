package quality

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// Task IDs are permanent within a change. Order contains positions, not new
// identities; retired slots retain their previous paths and cannot be reused.
type TaskSet struct {
	Order   []int       `yaml:"order" json:"order"`
	Retired []TaskInput `yaml:"retired,omitempty" json:"retired,omitempty"`
}

func (s *TaskSet) Active(id int) bool { return id == 0 || s == nil || slices.Contains(s.Order, id) }

func (s *TaskSet) RetiredTask(id int) (TaskInput, bool) {
	if s != nil {
		for _, task := range s.Retired {
			if task.Number == id {
				return task, true
			}
		}
	}
	return TaskInput{}, false
}

func (s *TaskSet) Validate() error {
	if s == nil {
		return nil
	}
	if len(s.Order) == 0 {
		return fmt.Errorf("a delivery task set must retain at least one active task")
	}
	used := map[int]bool{}
	for _, id := range s.Order {
		if id <= 0 || used[id] {
			return fmt.Errorf("invalid or duplicate active task ID %d", id)
		}
		used[id] = true
	}
	for _, task := range s.Retired {
		if task.Number <= 0 || used[task.Number] || (task.Path == "" && task.SHA256 != "") {
			return fmt.Errorf("invalid, active or duplicate retired task ID %d", task.Number)
		}
		used[task.Number] = true
	}
	return nil
}

func (s *TaskSet) CheckOrder(ids []int) error {
	if s != nil && !slices.Equal(s.Order, ids) {
		return fmt.Errorf("active task order must match the approved task IDs %v, got %v", s.Order, ids)
	}
	return nil
}

func CheckSurvivingTaskPaths(before, after AmendmentInputs, set *TaskSet) error {
	if before.PlanPath != after.PlanPath {
		return fmt.Errorf("structural amendment must keep the approved plan path")
	}
	for _, old := range before.Tasks {
		if old.Path != "" && set.Active(old.Number) && !slices.ContainsFunc(after.Tasks, func(task TaskInput) bool {
			return old.Number == task.Number && old.Path == task.Path
		}) {
			return fmt.Errorf("surviving Task %d must keep its path %s", old.Number, old.Path)
		}
	}
	return nil
}

func ProposeTaskSet(before []TaskInput, prior *TaskSet, requested string) (*TaskSet, int, error) {
	if len(before) == 0 {
		return nil, 0, fmt.Errorf("structural amendment requires an existing approved task set")
	}
	if err := prior.Validate(); err != nil {
		return nil, 0, err
	}
	next := &TaskSet{}
	var highest int
	if prior != nil {
		next.Retired = slices.Clone(prior.Retired)
		for _, task := range prior.Retired {
			highest = max(highest, task.Number)
		}
	}
	active := make(map[int]bool, len(before))
	var oldOrder []int
	for _, task := range before {
		active[task.Number] = true
		oldOrder = append(oldOrder, task.Number)
		highest = max(highest, task.Number)
	}
	if err := prior.CheckOrder(oldOrder); err != nil {
		return nil, 0, err
	}
	for part := range strings.SplitSeq(requested, ",") {
		part = strings.TrimSpace(part)
		if part == "new" {
			if highest == int(^uint(0)>>1) {
				return nil, 0, fmt.Errorf("no fresh task ID is available")
			}
			highest++
			next.Order = append(next.Order, highest)
			continue
		}
		id, err := strconv.Atoi(part)
		if err != nil || id <= 0 || strconv.Itoa(id) != part {
			return nil, 0, fmt.Errorf("task order requires a comma-separated list of active IDs or new")
		}
		if !active[id] {
			if _, ok := prior.RetiredTask(id); ok {
				return nil, 0, fmt.Errorf("retired Task %d cannot be reactivated; allocate new", id)
			}
			return nil, 0, fmt.Errorf("Task %d is not active; use new to allocate an ID", id)
		}
		next.Order = append(next.Order, id)
	}
	if slices.Equal(oldOrder, next.Order) {
		return nil, 0, fmt.Errorf("task order is unchanged; use an ordinary amendment to revise its contents")
	}
	for _, task := range before {
		if !next.Active(task.Number) {
			next.Retired = append(next.Retired, task)
		}
	}
	if err := next.Validate(); err != nil {
		return nil, 0, err
	}
	common := 0
	for common < min(len(oldOrder), len(next.Order)) && oldOrder[common] == next.Order[common] {
		common++
	}
	return next, common, nil
}
