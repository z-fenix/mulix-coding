package quality

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/z-fenix/mulix-coding/internal/fileutil"
	"github.com/z-fenix/mulix-coding/internal/layout"
)

// TaskDocument is one native task's approved input. Path is slash-separated
// and relative to the Mulix root; Markdown is the complete, unchanged file.
// Title and Blockers are filled only by the validated readers: the task's H1
// and the IDs of the active tasks its Blocked by section names.
type TaskDocument struct {
	Number   int
	Path     string
	Markdown []byte
	Title    string
	Blockers []int
}

var errNoTaskDocuments = errors.New("no task documents")

var issueFilename = regexp.MustCompile(`^([0-9]{2,})-[A-Za-z0-9]+(?:[-_][A-Za-z0-9]+)*\.md$`)

// ReadTaskDocuments returns the whole validated native plan in execution order.
// It checks the same acceptance contract and suite mapping the runner uses;
// callers never receive a partial set or documents from another change. A
// single-task plan's one document is the spec, numbered 1.
func ReadTaskDocuments(p Project) ([]TaskDocument, error) {
	docs, _, err := readNativeContract(p)
	return docs, err
}

// ReadTaskSnapshotInputs reads the numbered native task files without parsing
// the acceptance contract or policy. Tracker sync compares these exact bytes
// and owning paths; local readiness and execution use ReadTaskDocuments. A
// single-task plan has none: the spec Issue is its only snapshot.
func ReadTaskSnapshotInputs(p Project) ([]TaskDocument, error) {
	return readTaskSnapshotInputs(p, false)
}

func readTaskSnapshotInputs(p Project, allowReserved bool) ([]TaskDocument, error) {
	if p.Change == "" || p.Change == "." || p.Change == ".." || p.Change == layout.Shared || strings.ContainsAny(p.Change, "/\\:\x00") {
		return nil, fmt.Errorf("invalid native change identity %q", p.Change)
	}
	want := layout.ChangeRuntimePath(p.Change, layout.RuntimeIssuesDir)
	if p.TasksDir != want || p.TasksPath != "" {
		return nil, fmt.Errorf("task directory must be the change's own %s", want)
	}
	// ControlPath expects a file as the final component. Probe the directory
	// as a parent without creating anything or following a linked component.
	probe, err := fileutil.ControlPath(p.Root, p.TasksDir+"/.probe", false)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(filepath.Dir(probe))
	if err != nil && !((allowReserved && p.TaskSet != nil || p.SingleTask) && os.IsNotExist(err)) {
		return nil, err
	}

	var docs []TaskDocument
	seen := make(map[int]bool)
	for _, entry := range entries {
		name := entry.Name()
		// Only direct, visible Markdown files are plan inputs; editor backups
		// and other non-Markdown output never enter the contract.
		if strings.HasPrefix(name, ".") || !strings.HasSuffix(strings.ToLower(name), ".md") {
			continue
		}
		m := issueFilename.FindStringSubmatch(name)
		if m == nil {
			return nil, fmt.Errorf("invalid task filename %q; use NN-short-name.md", name)
		}
		n, err := strconv.Atoi(m[1])
		if err != nil || n < 1 {
			return nil, fmt.Errorf("invalid task filename %q; number must be a positive integer", name)
		}
		if seen[n] {
			return nil, fmt.Errorf("duplicate task number %d in %s", n, p.TasksDir)
		}
		seen[n] = true
		rel := p.TasksDir + "/" + name
		if !p.TaskSet.Active(n) {
			if retired, ok := p.TaskSet.RetiredTask(n); ok && retired.Path == rel {
				continue
			}
			return nil, fmt.Errorf("task file %s does not belong to the approved active or retired task set", rel)
		}
		md, err := ReadProjectFile(p.Root, rel)
		if err != nil {
			return nil, err
		}
		docs = append(docs, TaskDocument{Number: n, Path: rel, Markdown: md})
	}
	if p.SingleTask {
		// The spec is the one task's input; a card would be a second plan.
		if len(docs) > 0 {
			return nil, fmt.Errorf("%s: a single-task change has no task cards; remove it, or plan the tasks with mulix amend tasks", docs[0].Path)
		}
		return nil, nil
	}
	if len(docs) == 0 && !(allowReserved && p.TaskSet != nil) {
		return nil, fmt.Errorf("%w in %s; write at least 01-short-name.md, or for a bounded change with one task run mulix state transition tasks-complete --single-task", errNoTaskDocuments, p.TasksDir)
	}
	if p.TaskSet != nil {
		byID := make(map[int]TaskDocument, len(docs))
		for _, doc := range docs {
			byID[doc.Number] = doc
		}
		ordered := make([]TaskDocument, 0, len(p.TaskSet.Order))
		for _, id := range p.TaskSet.Order {
			doc, ok := byID[id]
			if !ok {
				if !allowReserved {
					return nil, fmt.Errorf("approved Task %d is missing its task document", id)
				}
				doc = TaskDocument{Number: id}
			}
			ordered = append(ordered, doc)
		}
		return ordered, nil
	}
	slices.SortFunc(docs, func(a, b TaskDocument) int { return a.Number - b.Number })
	return docs, nil
}

func readNativeContract(p Project) ([]TaskDocument, Contract, error) {
	var c Contract
	docs, err := ReadTaskSnapshotInputs(p)
	if err != nil {
		return nil, c, err
	}
	if p.SpecPath != layout.ChangeRuntimePath(p.Change, layout.RuntimeSpecFile) {
		return nil, c, fmt.Errorf("acceptance spec must use the standard path for change %q", p.Change)
	}
	spec, err := ReadProjectFile(p.Root, p.SpecPath)
	if err != nil {
		return nil, c, err
	}
	c.Criteria, err = validateNativeSpec(spec)
	if err != nil {
		return nil, c, err
	}
	texts := make(map[string]string, len(c.Criteria))
	for _, a := range c.Criteria {
		texts[a.ID] = a.Expected
	}
	numbers := make([]int, 0, len(docs))
	plan := docs
	if p.SingleTask {
		// One task delivers every criterion and the spec is its card (ADR
		// 0010); the contract's inputs stay the spec and the policy.
		title, _, _, _ := SplitTitle(string(spec))
		plan = []TaskDocument{{Number: 1, Path: p.SpecPath, Markdown: spec, Title: title}}
		c.Tasks, numbers = []Task{{Number: 1}}, []int{1}
	} else {
		cards := make([]taskCard, 0, len(docs))
		for _, d := range docs {
			card, err := parseTaskCard(d.Markdown, texts)
			if err != nil {
				return nil, c, fmt.Errorf("%s: %w", d.Path, err)
			}
			cards = append(cards, card)
			// Tasks declare no tests (ADR 0009): their runs register them.
			c.Tasks = append(c.Tasks, Task{Number: d.Number})
			numbers = append(numbers, d.Number)
		}
		if err := linkTaskCards(docs, cards, c.Criteria); err != nil {
			return nil, c, err
		}
	}
	c, err = validateContract(p, c, numbers)
	if err != nil {
		return nil, c, err
	}
	policyData, err := ReadProjectFile(p.Root, PolicyPath)
	if err != nil {
		return nil, c, fmt.Errorf("quality policy: %w", err)
	}
	policy, err := parsePolicy(p.Root, policyData)
	if err != nil {
		return nil, c, err
	}
	if err := validateMapping(c, policy, true); err != nil {
		return nil, c, err
	}
	c.native = versionNativeContract(p, spec, docs, policyData, policy)
	return plan, c, nil
}
