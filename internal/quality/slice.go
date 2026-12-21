package quality

import (
	"fmt"
	"slices"
	"strings"
)

// CheckSlice refuses, before anything runs, a native task run that would
// break the task's slice record (ADR 0011). A RED may not drop the tests of
// an earlier RED still waiting for its GREEN. A GREEN names every test of
// the task's latest RED and of its previous GREEN, and runs on the test files
// that RED ran. So the task's latest GREEN covers every test its REDs named.
func CheckSlice(p Project, c Contract, records []RunRecord, task int, stage string, tests []TestRef) error {
	if c.native == nil || task == 0 {
		return nil
	}
	red, hasRed := Latest(records, task, "red")
	green, hasGreen := Latest(records, task, "green")
	slicedRed := hasRed && red.Success && slicedReceipt(c, red)
	switch stage {
	case "red":
		if slicedRed && (!hasGreen || green.Started.Before(red.Finished)) {
			if missing := missingTests(tests, red.Tests); len(missing) > 0 {
				return fmt.Errorf("task %d's RED %s has no GREEN yet: name its tests again (%s), or take its GREEN first", task, red.ID, testList(missing))
			}
		}
	case "green":
		if slicedRed {
			if missing := missingTests(tests, red.Tests); len(missing) > 0 {
				return fmt.Errorf("a GREEN names every test its RED %s named: add %s", red.ID, testList(missing))
			}
			if err := redTestsUnchanged(p, c, red); err != nil {
				return err
			}
		}
		if hasGreen && slicedReceipt(c, green) {
			if missing := missingTests(tests, green.Tests); len(missing) > 0 {
				return fmt.Errorf("a GREEN keeps naming the tests of the task's earlier GREEN %s: add %s", green.ID, testList(missing))
			}
		}
	}
	return nil
}

// redTestsUnchanged refuses a GREEN once the test files its RED ran have
// changed: a test edited after its failure was seen proves nothing new.
func redTestsUnchanged(p Project, c Contract, red RunRecord) error {
	now, err := ExecutionFingerprint(p, c.forReceipt(red), red.Task)
	if err != nil {
		return err
	}
	if now.Tests != red.Snapshot.Tests {
		return fmt.Errorf("task %d's test files changed after RED %s; run RED again on the current tests", red.Task, red.ID)
	}
	return nil
}

// missingTests lists the tests of want that got does not name.
func missingTests(got, want []TestRef) []TestRef {
	var missing []TestRef
	for _, t := range want {
		if !slices.ContainsFunc(got, func(g TestRef) bool { return g.Suite == t.Suite && g.Test == t.Test }) {
			missing = append(missing, t)
		}
	}
	return missing
}

func testList(tests []TestRef) string {
	names := make([]string, len(tests))
	for i, t := range tests {
		names[i] = t.Suite + ":" + t.File + ":" + t.Test
	}
	return strings.Join(names, ", ")
}

// CheckedTask is a task that closes on a CHECK, which has no RED.
type CheckedTask struct {
	Task   int    `json:"task"`
	ID     string `json:"id"`
	Reason string `json:"reason"`
}

// CheckedTasks lists the tasks that close on a CHECK, with the reason each
// CHECK gave, for the reviewer to weigh (ADR 0011).
func CheckedTasks(c Contract, records []RunRecord) []CheckedTask {
	var out []CheckedTask
	for _, task := range c.Tasks {
		if CompletionStage(records, task) != "check" {
			continue
		}
		if r, ok := Latest(records, task.Number, "check"); ok {
			out = append(out, CheckedTask{Task: task.Number, ID: r.ID, Reason: r.Reason})
		}
	}
	return out
}
