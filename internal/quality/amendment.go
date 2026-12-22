package quality

import (
	"errors"
	"fmt"
	"os"
	"slices"
)

type TaskInput struct {
	Number        int `yaml:"number" json:"number"`
	ArtifactInput `yaml:",inline"`
}

type AmendmentInputs struct {
	Spec     ArtifactInput `yaml:"spec" json:"spec"`
	Criteria []Criterion   `yaml:"criteria,omitempty" json:"criteria,omitempty"`
	PlanPath string        `yaml:"plan_path,omitempty" json:"plan_path,omitempty"`
	Tasks    []TaskInput   `yaml:"tasks,omitempty" json:"tasks,omitempty"`
}

func ReadAmendmentInputs(p Project) (AmendmentInputs, error) {
	return readAmendmentInputs(p, false)
}

// ReadDraftAmendmentInputs includes not-yet-materialized IDs when reviewing a
// replacement for an open structural amendment. Forward gates use the strict reader.
func ReadDraftAmendmentInputs(p Project) (AmendmentInputs, error) {
	return readAmendmentInputs(p, true)
}

func readAmendmentInputs(p Project, allowReserved bool) (AmendmentInputs, error) {
	var in AmendmentInputs
	spec, err := ReadProjectFile(p.Root, p.SpecPath)
	if err != nil {
		return in, fmt.Errorf("read amendment spec: %w", err)
	}
	in.Spec = ArtifactInput{Path: p.SpecPath, SHA256: Digest(spec)}
	in.Criteria, _ = validateNativeSpec(spec)
	in.PlanPath = p.TasksDir
	if in.PlanPath == "" {
		return in, nil
	}
	docs, err := readTaskSnapshotInputs(p, allowReserved)
	if err != nil && !os.IsNotExist(err) && !errors.Is(err, errNoTaskDocuments) {
		return in, err
	}
	for _, doc := range docs {
		input := TaskInput{Number: doc.Number}
		if doc.Path != "" {
			input.ArtifactInput = ArtifactInput{Path: doc.Path, SHA256: Digest(doc.Markdown)}
		}
		in.Tasks = append(in.Tasks, input)
	}
	return in, nil
}

// ChangedInputs lists the files whose text differs between two readings: the
// spec and every task card added, removed or edited.
func ChangedInputs(before, after AmendmentInputs) []string {
	files := func(in AmendmentInputs) map[string]string {
		out := map[string]string{in.Spec.Path: in.Spec.SHA256}
		for _, task := range in.Tasks {
			out[task.Path] = task.SHA256
		}
		return out
	}
	old, current := files(before), files(after)
	var changed []string
	for path, sum := range old {
		if now, ok := current[path]; !ok || now != sum {
			changed = append(changed, path)
		}
	}
	for path := range current {
		if _, ok := old[path]; !ok {
			changed = append(changed, path)
		}
	}
	slices.Sort(changed)
	return changed
}

func SameTaskSet(before, after AmendmentInputs) bool {
	return before.PlanPath == after.PlanPath && slices.EqualFunc(before.Tasks, after.Tasks, func(a, b TaskInput) bool {
		return a.Number == b.Number && a.Path == b.Path
	})
}

// PlanVersion identifies the approved plan: the spec and the task documents,
// without the quality policy, so a policy change alone leaves it the same.
func (c Contract) PlanVersion() string {
	if c.version == nil {
		return ""
	}
	return c.version.plan
}
