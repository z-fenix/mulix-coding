package quality

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func requireQualityError(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("got error %v, want one containing %q", err, want)
	}
}

func mustReadAmendmentInputs(t *testing.T, p Project) AmendmentInputs {
	t.Helper()
	in, err := ReadAmendmentInputs(p)
	if err != nil {
		t.Fatal(err)
	}
	return in
}

func TestAmendmentInputsBindApprovedBytesWithoutChangingTaskIdentity(t *testing.T) {
	p := fixture(t)
	p.DesignPath = "docs/changes/001-x/design.md"
	const design = "# Approved design\nPreserve the existing value interface.\n"
	put(t, p.Root, p.DesignPath, design)

	before := mustReadAmendmentInputs(t, p)
	want := AmendmentInputs{
		Spec:     ArtifactInput{Path: p.SpecPath, SHA256: Digest([]byte(specFixture))},
		Criteria: []Criterion{{ID: "AC-001", Requirement: "FR-001", Expected: "The requested value is returned unchanged."}},
		Design:   ArtifactInput{Path: p.DesignPath, SHA256: Digest([]byte(design))},
		Policy:   ArtifactInput{Path: PolicyPath, SHA256: Digest([]byte(policyFixture))},
		PlanPath: p.TasksPath,
		Tasks:    []TaskInput{{Number: 1, ArtifactInput: ArtifactInput{Path: p.TasksPath, SHA256: Digest([]byte(planFixture))}}},
	}
	if !reflect.DeepEqual(before, want) {
		t.Fatalf("approved inputs = %+v, want %+v", before, want)
	}

	progress := strings.Replace(planFixture, "[ ] **Step", "[X] **Step", 1)
	put(t, p.Root, p.TasksPath, strings.ReplaceAll(progress, "\n", "\r\n"))
	if after := mustReadAmendmentInputs(t, p); !reflect.DeepEqual(after, before) {
		t.Fatalf("checkbox progress and CRLF changed approved inputs: %+v", after)
	}

	put(t, p.Root, p.TasksPath, planFixture+"\nCheck preservation when the caller supplies zero.\n")
	after := mustReadAmendmentInputs(t, p)
	if !SameTaskSet(before, after) || slices.Equal(before.Tasks, after.Tasks) {
		t.Fatalf("plan revision must change the digest but preserve Task ID and path: %+v -> %+v", before.Tasks, after.Tasks)
	}
}

func TestAmendmentInputsAllowNotYetWrittenArtifactsButRejectBrokenInputs(t *testing.T) {
	// A Change can have an approved spec before its plan and policy exist.
	p := Project{Root: t.TempDir(), Change: "001-x", SpecPath: "spec.md", TasksPath: "tasks.md"}
	put(t, p.Root, p.SpecPath, specFixture)
	if in := mustReadAmendmentInputs(t, p); in.PlanPath != p.TasksPath || len(in.Tasks) != 0 || in.Policy != (ArtifactInput{}) {
		t.Fatalf("not-yet-written artifacts were treated as approved inputs: %+v", in)
	}

	for _, tc := range []struct {
		name   string
		change func(*testing.T, *Project)
		want   string
	}{
		{"missing required spec", func(_ *testing.T, p *Project) { p.SpecPath = "unwritten-spec.md" }, "read amendment spec"},
		{"missing approved design", func(_ *testing.T, p *Project) { p.DesignPath = "unwritten-design.md" }, "read amendment design"},
		{"policy is a directory", func(t *testing.T, p *Project) {
			put(t, p.Root, PolicyPath+"/notes.txt", "not a quality policy\n")
		}, "read amendment policy"},
		{"plan is a directory", func(t *testing.T, p *Project) {
			put(t, p.Root, p.TasksPath+"/notes.txt", "not a task plan\n")
		}, "read amendment task plan"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			candidate := p
			candidate.Root = t.TempDir()
			put(t, candidate.Root, candidate.SpecPath, specFixture)
			tc.change(t, &candidate)
			_, err := ReadAmendmentInputs(candidate)
			requireQualityError(t, err, tc.want)
		})
	}
}

func TestLegacyContractVersionRequiresAllAcceptanceInputs(t *testing.T) {
	for _, artifact := range []string{"specification", "task plan", "quality policy"} {
		t.Run(artifact, func(t *testing.T) {
			p := fixture(t)
			c, err := LoadContract(p)
			if err != nil {
				t.Fatal(err)
			}
			rel := map[string]string{"specification": p.SpecPath, "task plan": p.TasksPath, "quality policy": PolicyPath}[artifact]
			if err := os.Remove(filepath.Join(p.Root, filepath.FromSlash(rel))); err != nil {
				t.Fatal(err)
			}
			if version, err := ContractVersion(p, c); version != "" || !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("version with no %s = %q, %v; want no version and a missing-file error", artifact, version, err)
			}
		})
	}
}

func TestLegacyDraftAmendmentDoesNotTreatReservedIDAsApprovedPlan(t *testing.T) {
	p := fixture(t)
	before := mustReadAmendmentInputs(t, p)
	set, prefix, err := ProposeTaskSet(before.Tasks, nil, "new,1")
	if err != nil || prefix != 0 || !slices.Equal(set.Order, []int{2, 1}) {
		t.Fatalf("insert prerequisite Task 2: set %+v, prefix %d, error %v", set, prefix, err)
	}
	p.TaskSet = set
	draft, err := ReadDraftAmendmentInputs(p)
	if err != nil || !slices.Equal(draft.Tasks, []TaskInput{{Number: 2}, before.Tasks[0]}) {
		t.Fatalf("draft must list the reserved ID with no artifact, in approved order: %+v, %v", draft.Tasks, err)
	}
	_, err = LoadContract(p)
	requireQualityError(t, err, "approved task IDs")

	put(t, p.Root, p.TasksPath, planFixture+"\n## Task 7: Unapproved follow-up\n")
	_, err = ReadDraftAmendmentInputs(p)
	requireQualityError(t, err, "unapproved Task 7")
}

func TestClarificationCriteriaCanReorderButNotChangeAcceptance(t *testing.T) {
	before := []Criterion{
		{ID: "AC-002", Requirement: "FR-001", Expected: "Zero is returned unchanged."},
		{ID: "AC-001", Requirement: "FR-001", Expected: "The requested value is returned unchanged."},
	}
	reordered := []Criterion{before[1], before[0]}
	if !SameCriteria(before, reordered) || before[0].ID != "AC-002" || reordered[0].ID != "AC-001" {
		t.Fatal("criteria order alone must be immaterial without rewriting either input")
	}
	reordered[0].Expected = "Negative values are clamped to zero."
	if SameCriteria(before, reordered) || SameCriteria(before, before[:1]) || SameCriteria(nil, nil) {
		t.Fatal("changed, removed, or missing criteria must not count as unchanged acceptance")
	}
}
