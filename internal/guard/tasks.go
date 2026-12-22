package guard

import (
	"context"
	"fmt"
	"strings"

	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/gitread"
	"github.com/z-fenix/mulix-coding/internal/quality"
)

// TaskCommit returns the commit that finished task n, which the checked-out
// branch must contain.
func TaskCommit(ctx context.Context, root string, s flow.State, n int) (string, error) {
	oid, ok := s.TaskCommits[n]
	if !ok {
		return "", fmt.Errorf("Task %d has no recorded commit; commit its work and run mulix task done %d", n, n)
	}
	return oid, InHistory(ctx, root, n, oid)
}

// InHistory requires the commit that finished task n to be on the checked-out
// branch: a rebase or an amended commit leaves the recorded one behind.
func InHistory(ctx context.Context, root string, n int, oid string) error {
	head, err := gitread.Commit(ctx, root, "HEAD")
	if err != nil {
		return fmt.Errorf("Task %d's commit needs a Git branch to be on: %w", n, err)
	}
	on, err := gitread.IsAncestor(ctx, root, oid, head)
	if err != nil {
		return fmt.Errorf("Task %d's commit %s cannot be found in this repository (%w); record the commit that holds its work with mulix task done %d --commit REV", n, oid, err, n)
	}
	if !on {
		return fmt.Errorf("Task %d's commit %s is not in this branch's history; record the commit that holds its work with mulix task done %d --commit REV", n, oid, n)
	}
	return nil
}

// checkTasksCommitted requires a commit on the change's branch for every task
// of the plan. A light change has no task to record (ADR 0016), but its spec
// must still have the light shape.
func checkTasksCommitted(root string, s flow.State) Result {
	const name = "tasks-committed"
	c, err := quality.LoadContract(s.QualityProject(root))
	if err != nil || s.Light() {
		return qualityResult(name, err)
	}
	var missing []string
	for _, n := range c.Tasks {
		if _, err := TaskCommit(context.Background(), root, s, n); err != nil {
			missing = append(missing, err.Error())
		}
	}
	if len(missing) > 0 {
		return Result{Name: name, Next: strings.Join(missing, ". ") + "."}
	}
	return Result{Name: name, Pass: true}
}
