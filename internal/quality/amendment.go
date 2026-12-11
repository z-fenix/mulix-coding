package quality

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
)

type TaskInput struct {
	Number        int `yaml:"number" json:"number"`
	ArtifactInput `yaml:",inline"`
}

type AmendmentInputs struct {
	Spec     ArtifactInput `yaml:"spec" json:"spec"`
	Criteria []Criterion   `yaml:"criteria,omitempty" json:"criteria,omitempty"`
	Design   ArtifactInput `yaml:"design,omitempty" json:"design,omitempty"`
	Policy   ArtifactInput `yaml:"policy,omitempty" json:"policy,omitempty"`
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
	in.Criteria, _ = validateSpecFor(p, spec)
	if p.DesignPath != "" {
		design, err := ReadProjectFile(p.Root, p.DesignPath)
		if err != nil {
			return in, fmt.Errorf("read amendment design: %w", err)
		}
		in.Design = ArtifactInput{Path: p.DesignPath, SHA256: Digest(design)}
	}
	if policy, err := ReadProjectFile(p.Root, PolicyPath); err == nil {
		in.Policy = ArtifactInput{Path: PolicyPath, SHA256: Digest(policy)}
	} else if !os.IsNotExist(err) {
		return in, fmt.Errorf("read amendment policy: %w", err)
	}
	if p.TasksDir != "" {
		in.PlanPath = p.TasksDir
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
	} else if p.TasksPath != "" {
		in.PlanPath = p.TasksPath
		md, err := ReadProjectFile(p.Root, p.TasksPath)
		if err != nil && !os.IsNotExist(err) {
			return in, fmt.Errorf("read amendment task plan: %w", err)
		}
		digest := Digest(normalizedPlan(md))
		numbers := TaskNumbers(string(md))
		if allowReserved && p.TaskSet != nil {
			for _, n := range numbers {
				if _, retired := p.TaskSet.RetiredTask(n); !p.TaskSet.Active(n) && !retired {
					return in, fmt.Errorf("draft has unapproved Task %d", n)
				}
			}
			for _, n := range p.TaskSet.Order {
				input := TaskInput{Number: n}
				if slices.Contains(numbers, n) {
					input.ArtifactInput = ArtifactInput{Path: p.TasksPath, SHA256: digest}
				}
				in.Tasks = append(in.Tasks, input)
			}
			return in, nil
		}
		for _, n := range numbers {
			in.Tasks = append(in.Tasks, TaskInput{Number: n, ArtifactInput: ArtifactInput{Path: p.TasksPath, SHA256: digest}})
		}
	}
	return in, nil
}

func SameTaskSet(before, after AmendmentInputs) bool {
	return before.PlanPath == after.PlanPath && slices.EqualFunc(before.Tasks, after.Tasks, func(a, b TaskInput) bool {
		return a.Number == b.Number && a.Path == b.Path
	})
}

func SameCriteria(a, b []Criterion) bool {
	byID := func(a, b Criterion) int { return strings.Compare(a.ID, b.ID) }
	a, b = slices.Clone(a), slices.Clone(b)
	slices.SortFunc(a, byID)
	slices.SortFunc(b, byID)
	return len(a) > 0 && slices.Equal(a, b)
}

func ContractVersion(p Project, c Contract) (string, error) {
	if c.native != nil {
		return c.native.digest, nil
	}
	spec, err := ReadProjectFile(p.Root, p.SpecPath)
	if err != nil {
		return "", err
	}
	plan, err := ReadProjectFile(p.Root, p.TasksPath)
	if err != nil {
		return "", err
	}
	policy, err := readPolicyFiles(p.Root)
	if err != nil {
		return "", err
	}
	version := p.SpecPath + "\x00" + string(spec) + "\x00" + p.TasksPath + "\x00" + string(normalizedPlan(plan)) + "\x00" + string(policy[0].Data)
	// Without a PolicyDir file the digest is the one recorded before it.
	for _, f := range policy[1:] {
		version += "\x00" + f.Path + "\x00" + string(f.Data)
	}
	return Digest([]byte(version)), nil
}

// Only the earlier dependency-ordered prefix can survive a confirmed Tasks
// revision. The receipt still identifies its original, complete input set.
// The suites a retained receipt ran are checked with every task receipt's.
func equivalentNativeTaskInputs(p Project, c Contract, r RunRecord, current Snapshot) bool {
	if c.native == nil || p.AmendedContract == "" || !slices.Contains(p.RetainedTasks, r.Task) || r.Snapshot.Tests != current.Tests {
		return false
	}
	if approved, err := ApprovedPlanMatches(p, c, p.AmendedContract); err != nil || !approved {
		return false
	}
	i := slices.IndexFunc(c.Tasks, func(task Task) bool { return task.Number == r.Task })
	if i < 0 {
		return false
	}
	live, recorded := planInputs(c.native.inputs), planInputs(r.ArtifactInputs)
	end := i + 2 // spec plus the exact predecessor-and-task prefix
	return end <= len(live) && end <= len(recorded) && slices.Equal(recorded[:end], live[:end])
}

// samePlan reports whether a RED and its GREEN ran under the same spec and
// task documents. Their suite definitions may differ (ADR 0012).
func samePlan(c Contract, red, green RunRecord) bool {
	if c.native == nil {
		return red.Snapshot.Contract == green.Snapshot.Contract
	}
	return slices.Equal(planInputs(red.ArtifactInputs), planInputs(green.ArtifactInputs))
}
