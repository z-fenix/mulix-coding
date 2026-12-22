package quality

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/layout"
)

const exactValueImplementation = "package fixture\nfunc Value(requested int) int { return requested }\n"

func fixture(t *testing.T) Project {
	t.Helper()
	const change = "001-x"
	p := Project{
		Root:       t.TempDir(),
		Change:     change,
		SpecPath:   layout.ChangeRuntimePath(change, layout.RuntimeSpecFile),
		TasksDir:   layout.ChangeRuntimePath(change, layout.RuntimeIssuesDir),
		DesignPath: layout.ChangeRuntimePath(change, "specs/design.md"),
		ReportPath: layout.ChangeRuntimePath(change, layout.RuntimeReportFile),
	}
	put(t, p.Root, p.SpecPath, specFixture)
	put(t, p.Root, p.DesignPath, "# Approved design\nPreserve the requested value without changing the API.\n")
	put(t, p.Root, p.TasksDir+"/01-value.md", nativeTaskCard("value: the requested value comes back unchanged"))
	put(t, p.Root, PolicyPath, policyFixture)
	put(t, p.Root, "go.mod", "module fixture\n\ngo 1.27.0\n")
	put(t, p.Root, "value.go", exactValueImplementation)
	put(t, p.Root, "value_test.go", `package fixture

import "testing"

func TestValue(t *testing.T) {
	if got := Value(42); got != 42 {
		t.Errorf("Value(42) = %d, want 42", got)
	}
}

func TestZero(t *testing.T) {
	if got := Value(0); got != 0 {
		t.Errorf("Value(0) = %d, want 0", got)
	}
}

func TestNegative(t *testing.T) {
	if got := Value(-7); got != -7 {
		t.Errorf("Value(-7) = %d, want -7", got)
	}
}
`)
	return p
}

func putNativeValueCheck(t *testing.T, p Project, id int, slug, test string) string {
	t.Helper()
	rel := fmt.Sprintf("%s/%02d-%s.md", p.TasksDir, id, slug)
	behavior := strings.ReplaceAll(slug, "-", " ")
	put(t, p.Root, rel, nativeTaskCard(fmt.Sprintf("value: %s is verified by %s", behavior, test)))
	return rel
}

// nativeTaskCard is a Matt-shaped native task document that delivers the
// fixture spec's AC-001; blockers are the titles of the tasks blocking it.
func nativeTaskCard(title string, blockers ...string) string {
	return taskCardFixture(title, "- [ ] AC-001 The requested value is returned unchanged.\n", blockers...)
}

func taskCardFixture(title, criteria string, blockers ...string) string {
	blocked := NoBlockers + "\n"
	if len(blockers) > 0 {
		blocked = "- " + strings.Join(blockers, "\n- ") + "\n"
	}
	return "# " + title + "\n\n## What to build\n\nThe value path returns the caller's value.\n\n" +
		"## Acceptance criteria\n\n" + criteria + "\n## Blocked by\n\n" + blocked
}

func mustLoadQualityContract(t *testing.T, p Project) Contract {
	t.Helper()
	c, err := LoadContract(p)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func editQualityInput(t *testing.T, p Project, rel string, edit func(string) string) {
	t.Helper()
	before, err := ReadProjectFile(p.Root, rel)
	if err != nil {
		t.Fatal(err)
	}
	after := edit(string(before))
	if after == string(before) {
		t.Fatalf("fixture edit did not change %s", rel)
	}
	put(t, p.Root, rel, after)
	t.Cleanup(func() { put(t, p.Root, rel, string(before)) })
}

func TestNativeDraftAmendmentSeparatesReservedActiveAndRetiredTaskIDs(t *testing.T) {
	p := fixture(t)
	retiredPath := putNativeValueCheck(t, p, 2, "zero-value", "TestZero")
	before := mustReadAmendmentInputs(t, p)
	set, prefix, err := ProposeTaskSet(before.Tasks, nil, "new,1")
	if err != nil || prefix != 0 || !slices.Equal(set.Order, []int{3, 1}) || !slices.Equal(set.Retired, before.Tasks[1:]) {
		t.Fatalf("replacement lost the original Task ID or its artifact: set %+v, prefix %d, error %v", set, prefix, err)
	}
	p.TaskSet = set

	draft, err := ReadDraftAmendmentInputs(p)
	if err != nil || !slices.Equal(draft.Tasks, []TaskInput{{Number: 3}, before.Tasks[0]}) {
		t.Fatalf("draft must project the reservation in approved order and omit the retired task: %+v, %v", draft.Tasks, err)
	}
	_, err = ReadAmendmentInputs(p)
	requireQualityError(t, err, "approved Task 3 is missing its task document")

	activePath := putNativeValueCheck(t, p, 3, "negative-value", "TestNegative")
	after := mustReadAmendmentInputs(t, p)
	activeBytes, err := ReadProjectFile(p.Root, activePath)
	if err != nil {
		t.Fatal(err)
	}
	want := []TaskInput{{Number: 3, ArtifactInput: ArtifactInput{Path: activePath, SHA256: Digest(activeBytes)}}, before.Tasks[0]}
	if !slices.Equal(after.Tasks, want) || SameTaskSet(before, after) {
		t.Fatalf("approved inputs must follow order 3,1 and retain the surviving file: %+v", after.Tasks)
	}
	if err := CheckSurvivingTaskPaths(before, after, set); err != nil {
		t.Fatal(err)
	}
	c := mustLoadQualityContract(t, p)
	if len(c.Tasks) != 2 || c.Tasks[0] != 3 || c.Tasks[1] != 1 {
		t.Fatalf("accepted contract renumbered or sorted active tasks: %+v", c.Tasks)
	}
	retiredBytes, err := ReadProjectFile(p.Root, retiredPath)
	if err != nil || Digest(retiredBytes) != set.Retired[0].SHA256 {
		t.Fatalf("retired Task 2 lost its original document: %v", err)
	}

	movedPlan := after
	movedPlan.PlanPath = p.TasksDir + "-other"
	requireQualityError(t, CheckSurvivingTaskPaths(before, movedPlan, set), "keep the approved plan path")

	move := func(from, to string) {
		t.Helper()
		if err := os.Rename(filepath.Join(p.Root, from), filepath.Join(p.Root, to)); err != nil {
			t.Fatal(err)
		}
	}
	move(before.Tasks[0].Path, p.TasksDir+"/01-renamed.md")
	renamed := mustReadAmendmentInputs(t, p)
	requireQualityError(t, CheckSurvivingTaskPaths(before, renamed, set), "surviving Task 1 must keep its path")

	move(retiredPath, p.TasksDir+"/02-reused.md")
	_, err = ReadDraftAmendmentInputs(p)
	requireQualityError(t, err, "does not belong to the approved active or retired task set")
}

// The plan version covers the spec and the task documents in their order. A
// policy change, reviewed on its own, leaves it the same.
func TestPlanVersionBindsTheSpecAndTheTasks(t *testing.T) {
	p := fixture(t)
	predecessor := putNativeValueCheck(t, p, 4, "zero-value", "TestZero")
	p.TaskSet = &TaskSet{Order: []int{4, 1}}
	version := func() string {
		t.Helper()
		return mustLoadQualityContract(t, p).PlanVersion()
	}
	before := version()
	for rel, changes := range map[string]bool{p.SpecPath: true, predecessor: true, PolicyPath: false, "value_test.go": false} {
		t.Run(rel, func(t *testing.T) {
			editQualityInput(t, p, rel, func(text string) string {
				if rel == predecessor {
					return strings.Replace(text, "## Acceptance criteria", "Confirm the result from the public API.\n\n## Acceptance criteria", 1)
				}
				return text + "\n"
			})
			if now := version(); (now != before) != changes {
				t.Fatalf("changing %s moved the plan version: %v, want %v", rel, now != before, changes)
			}
		})
	}
	p.TaskSet = &TaskSet{Order: []int{1, 4}}
	if version() == before {
		t.Fatal("another task order kept the plan version")
	}
}
