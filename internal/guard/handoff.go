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
	// ChangedSuites names the suites whose definitions changed since the
	// task's receipt ran them (ADR 0012).
	ChangedSuites []string `json:"changed_suites,omitempty"`
}

type dependencyHint struct {
	known bool
	ids   []int
}

// taskDependencies reads a legacy plan's **Blocked by:** lines. Native task
// documents name their blockers by title, resolved by quality's reader.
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
// ledger and qualifying task provenance agree; it does not qualify a change. A
// light change has no tasks to list.
func HandoffTasks(root string, s flow.State) ([]HandoffTask, string, string, error) {
	if err := CheckAmendment(root, s); err != nil {
		return nil, "", "", err
	}
	p := s.QualityProject(root)
	c, err := quality.LoadContract(p)
	if err != nil {
		return nil, "", "", err
	}
	if p.Light {
		// The spec is the whole plan, and no receipt or ledger tracks it.
		return nil, "", "", nil
	}
	hints := map[int]dependencyHint{}
	paths := map[int]string{}
	if p.TasksDir != "" {
		docs, err := quality.ReadTaskDocuments(p)
		if err != nil {
			return nil, "", "", err
		}
		for _, doc := range docs {
			paths[doc.Number] = doc.Path
			hints[doc.Number] = dependencyHint{known: true, ids: doc.Blockers}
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
	// A build that has run no task has no ledger yet: the first task run
	// writes it (ADR 0010). Task runs without one mean it was lost.
	ledgerPath, ledgerNote := "", ""
	ws, ok := FindWorkspace(root, s)
	if !ok && slices.ContainsFunc(s.QualityRuns, func(r quality.RunRecord) bool { return r.Task > 0 }) {
		ledgerNote = "No execution ledger for the recorded task runs; restore the change's sdd/ workspace before recording work."
	}
	if ok {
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
				row.Status, row.Note = "record", "Current receipt is valid; close the task in the ledger without rerunning."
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
			var changed *quality.SuiteChangedError
			if errors.As(err, &changed) {
				row.ChangedSuites = changed.Suites
			} else if red, ok := quality.Latest(s.QualityRuns, task.Number, "red"); quality.CompletionStage(s.QualityRuns, task) == "green" && ok && red.Success && red.Error == "" {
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
