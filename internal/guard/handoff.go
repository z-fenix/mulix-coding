package guard

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/quality"
)

type HandoffTask struct {
	ID      int    `json:"id"`
	Path    string `json:"path"`
	Status  string `json:"status"`
	Receipt string `json:"receipt,omitempty"`
	Note    string `json:"note,omitempty"`
}

type dependencyHint struct {
	known bool
	ids   []int
}

// TaskBlockers returns the task IDs that task id's card lists under
// **Blocked by:**. A card without the line has no blockers; an unreadable
// line is an error rather than a guess.
func TaskBlockers(md string, id int) ([]int, error) {
	hint, present := taskDependencies(md)[id]
	if !present {
		return nil, nil
	}
	if !hint.known {
		return nil, fmt.Errorf("Task %d has an unreadable **Blocked by:** line; list `none` or active Task IDs such as `Task 2, Task 4`", id)
	}
	return hint.ids, nil
}

func taskDependencies(md string) map[int]dependencyHint {
	hints := map[int]dependencyHint{}
	id := 0
	for line := range strings.SplitSeq(quality.VisibleMarkdown(md), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "##") {
			if ids := TaskNumbers(line); len(ids) == 1 {
				id = ids[0]
			}
			continue
		}
		value, found := strings.CutPrefix(line, "**Blocked by:**")
		if !found || id == 0 {
			continue
		}
		if _, duplicate := hints[id]; duplicate {
			hints[id] = dependencyHint{}
			continue
		}
		value = strings.TrimSpace(value)
		hint := dependencyHint{known: true}
		if value != "none" {
			for item := range strings.SplitSeq(value, ",") {
				digits, ok := strings.CutPrefix(strings.TrimSpace(item), "Task ")
				n, err := strconv.Atoi(digits)
				if !ok || err != nil || n <= 0 || strconv.Itoa(n) != digits || n == id || slices.Contains(hint.ids, n) {
					hint = dependencyHint{}
					break
				}
				hint.ids = append(hint.ids, n)
			}
		}
		hints[id] = hint
	}
	return hints
}

// HandoffTasks inspects only local inputs. "Complete" means the owning
// ledger and qualifying task provenance agree; it does not qualify a change.
func HandoffTasks(root string, s flow.State) ([]HandoffTask, string, string, error) {
	if err := CheckAmendment(root, s); err != nil {
		return nil, "", "", err
	}
	p := s.QualityProject(root)
	c, err := quality.LoadContract(p)
	if err != nil {
		return nil, "", "", err
	}
	hints := map[int]dependencyHint{}
	paths := map[int]string{}
	if p.TasksDir != "" {
		docs, err := quality.ReadTaskSnapshotInputs(p)
		if err != nil {
			return nil, "", "", err
		}
		for _, doc := range docs {
			paths[doc.Number] = doc.Path
			hints[doc.Number] = taskDependencies(string(doc.Markdown))[doc.Number]
		}
	} else {
		data, err := quality.ReadProjectFile(root, p.TasksPath)
		if err != nil {
			return nil, "", "", err
		}
		hints = taskDependencies(string(data))
		for _, task := range c.Tasks {
			paths[task.Number] = p.TasksPath
		}
	}

	done := map[int]bool{}
	ledgerPath, ledgerNote := "", "No owned execution ledger yet; use the normal Build executor to initialize it."
	if ws, ok := FindWorkspace(root, s); ok {
		ledgerPath = slashRel(root, filepath.Join(ws, "progress.md"))
		data, err := quality.ReadProjectFile(root, ledgerPath)
		if err == nil {
			var body string
			body, err = planLedgerBody(s, ledgerPath, data)
			if err == nil {
				ledgerNote = ""
				if p.TasksDir == "" {
					done = CompletedTasks(body)
				} else {
					done = completedReceiptTasks(body, c.Tasks, s.QualityRuns)
				}
			}
		}
		if err != nil {
			ledgerNote = "No readable ledger for the approved plan; inspect the owning progress file before recording work."
		}
	}

	complete := map[int]bool{}
	var tasks []HandoffTask
	for _, task := range c.Tasks {
		row := HandoffTask{ID: task.Number, Path: paths[task.Number], Status: "ready"}
		r, current, err := quality.InspectTaskEvidence(p, c, s.QualityRuns, task)
		if err == nil {
			row.Receipt = r.ID
			switch {
			case done[task.Number]:
				row.Status = "complete"
				complete[task.Number] = true
			case current && ledgerNote == "":
				row.Status, row.Note = "record", "Current receipt is valid; record the existing receipt with the executor without rerunning."
			case current:
				row.Status, row.Note = "inspect", "Current receipt is valid; restore the owning ledger before recording it."
			default:
				row.Note = "Historical receipt was not closed and is stale for closure; inspect current task inputs."
			}
		} else {
			row.Note = err.Error()
			if errors.Is(err, quality.ErrTaskInputsIncomplete) {
				row.Status = "inspect"
			}
			if red, ok := quality.Latest(s.QualityRuns, task.Number, "red"); quality.CompletionStage(s.QualityRuns, task) == "green" && ok && red.Success && red.Error == "" {
				row.Note += fmt.Sprintf(" Recorded RED %s; confirm its task inputs and baseline before repeating it.", red.ID)
			}
		}
		tasks = append(tasks, row)
	}
	for i := range tasks {
		row := &tasks[i]
		if row.Status == "complete" || row.Status == "inspect" {
			continue
		}
		hint := hints[row.ID]
		if !hint.known {
			row.Status, row.Note = "inspect", "Prerequisites are not explicit; read the approved task before starting. "+row.Note
			continue
		}
		var waiting []int
		for _, id := range hint.ids {
			if _, active := c.Task(id); !active {
				row.Status, row.Note = "inspect", fmt.Sprintf("Prerequisite Task %d is not active; review the approved plan.", id)
				break
			}
			if !complete[id] {
				waiting = append(waiting, id)
			}
		}
		if row.Status != "inspect" && len(waiting) > 0 {
			row.Status, row.Note = "blocked", fmt.Sprintf("Waiting for verified completion of Task IDs %v. %s", waiting, row.Note)
		}
	}
	return tasks, ledgerPath, ledgerNote, nil
}
