package quality

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/layout"
)

const exactValueImplementation = "package fixture\nfunc Value(requested int) int { return requested }\n"

func nativeApprovalFixture(t *testing.T) Project {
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
	put(t, p.Root, p.SpecPath, nativeSpecFixture)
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

func mustContractVersion(t *testing.T, p Project, c Contract) string {
	t.Helper()
	version, err := ContractVersion(p, c)
	if err != nil {
		t.Fatal(err)
	}
	return version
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
	p := nativeApprovalFixture(t)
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
	if len(c.Tasks) != 2 || c.Tasks[0].Number != 3 || c.Tasks[1].Number != 1 {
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

func TestAmendmentRetainsReceiptsOnlyForUnchangedDependencyPrefix(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOPROXY", "off")
	t.Setenv("GOTOOLCHAIN", "local")
	t.Setenv("GOFLAGS", "")
	p := nativeApprovalFixture(t)
	predecessor := putNativeValueCheck(t, p, 4, "zero-value", "TestZero")
	putNativeValueCheck(t, p, 2, "negative-value", "TestNegative")
	p.TaskSet = &TaskSet{Order: []int{4, 1, 2}}
	before := mustReadAmendmentInputs(t, p)
	original := mustLoadQualityContract(t, p)
	policy, err := LoadPolicy(p.Root)
	if err != nil {
		t.Fatal(err)
	}
	scratch := t.TempDir()
	run := func(task int, stage string) RunRecord {
		t.Helper()
		test, reason := "fixture#TestValue", ""
		if stage == "check" {
			test, reason = "fixture#TestNegative", "verify an existing value path without implementing it"
		}
		c, err := original.ForRun(p, task, stage, []TestRef{{Suite: "unit", Test: test, File: "value_test.go"}}, reason)
		if err != nil {
			t.Fatal(err)
		}
		r, err := Run(t.Context(), p, c, policy, task, stage, scratch)
		if err != nil {
			t.Fatalf("Task %d %s: %v", task, stage, err)
		}
		return r
	}
	put(t, p.Root, "value.go", strings.Replace(exactValueImplementation, "return requested", "return 0", 1))
	red := run(1, "red")
	put(t, p.Root, "value.go", exactValueImplementation)
	green := run(1, "green")
	retiredCheck := run(2, "check")
	records := []RunRecord{red, green, retiredCheck}
	wantInputs := []ArtifactInput{before.Spec, before.Tasks[0].ArtifactInput, before.Tasks[1].ArtifactInput, before.Tasks[2].ArtifactInput, before.Policy}
	if !slices.Equal(red.ArtifactInputs, wantInputs) || !slices.Equal(green.ArtifactInputs, wantInputs) {
		t.Fatalf("RED/GREEN lost the approved execution order or original inputs: %+v / %+v", red.ArtifactInputs, green.ArtifactInputs)
	}

	set, prefix, err := ProposeTaskSet(before.Tasks, p.TaskSet, "4,1,new")
	if err != nil || prefix != 2 || !slices.Equal(set.Order, []int{4, 1, 5}) {
		t.Fatalf("replace Task 2 without touching its predecessors: set %+v, prefix %d, error %v", set, prefix, err)
	}
	p.TaskSet = set
	putNativeValueCheck(t, p, 5, "negative-value", "TestNegative")
	amended := mustLoadQualityContract(t, p)
	p.AmendedContract = mustContractVersion(t, p, amended)
	p.RetainedTasks = set.Order[:prefix]
	if p.AmendedContract == green.Snapshot.Contract {
		t.Fatal("a different task set did not get a new contract version")
	}
	if got, err := ValidateTaskReceipt(p, amended, records, 1); err != nil || !reflect.DeepEqual(got, green) {
		t.Fatalf("unchanged Task 1 must keep its original receipt %s, got %s (%v)", green.ID, got.ID, err)
	}
	_, err = ValidateTaskReceipt(p, amended, records, 2)
	requireQualityError(t, err, "unknown task 2")
	_, err = ValidateTaskReceipt(p, amended, records, 5)
	requireQualityError(t, err, "task 5 lacks runner-generated green or check evidence")

	t.Run("amended version was not approved", func(t *testing.T) {
		unapproved := p
		unapproved.AmendedContract = green.Snapshot.Contract
		_, err := ValidateTaskReceipt(unapproved, amended, records, 1)
		requireQualityError(t, err, "does not match the current native contract inputs")
	})
	for _, tc := range []struct{ name, path, added string }{
		{"predecessor changed", predecessor, "\nConfirm the result from the public API rather than a fixture value.\n"},
		{"spec changed", p.SpecPath, "\nThe returned value must also remain portable.\n"},
		{"test input changed", "value_test.go", "\nfunc TestAnotherValue(t *testing.T) { if Value(17) != 17 { t.Fail() } }\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			editQualityInput(t, p, tc.path, func(text string) string {
				if tc.path == predecessor {
					return strings.Replace(text, "## Acceptance criteria", strings.TrimPrefix(tc.added, "\n")+"\n## Acceptance criteria", 1)
				}
				return text + tc.added
			})
			live := mustLoadQualityContract(t, p)
			changed := p
			changed.AmendedContract = mustContractVersion(t, p, live)
			_, err := ValidateTaskReceipt(changed, live, records, 1)
			requireQualityError(t, err, "does not match the current native contract inputs")
		})
	}

	// A retained receipt binds the suites it ran, not the whole policy, and
	// an amendment approved now records its plan without the policy (ADR 0012).
	planned := p
	if planned.AmendedContract, err = ApprovedPlanVersion(p, amended); err != nil {
		t.Fatal(err)
	}
	t.Run("a policy edit outside its suites keeps the retention", func(t *testing.T) {
		editQualityInput(t, p, PolicyPath, func(text string) string {
			return text + "  - id: other\n    command: [go, test, -json, ./other/...]\n    cwd: .\n    format: go-json\n    timeout_seconds: 30\n"
		})
		live := mustLoadQualityContract(t, p)
		if got, err := ValidateTaskReceipt(planned, live, records, 1); err != nil || got.ID != green.ID {
			t.Fatalf("an added suite ended Task 1's retention: %v", err)
		}
	})
	t.Run("a reconfigured suite it ran ends the receipt, not the retention", func(t *testing.T) {
		editQualityInput(t, p, PolicyPath, func(text string) string { return strings.Replace(text, "-count=1", "-count=2", 1) })
		live := mustLoadQualityContract(t, p)
		_, err := ValidateTaskReceipt(planned, live, records, 1)
		var changed *SuiteChangedError
		if !errors.As(err, &changed) || !slices.Equal(changed.Suites, []string{"unit"}) {
			t.Fatalf("a reconfigured suite did not name the change: %v", err)
		}
		requireQualityError(t, err, "take GREEN; its RED stands while the task's test files are unchanged")
	})

	t.Run("later source changes preserve history but cannot close the task", func(t *testing.T) {
		editQualityInput(t, p, "value.go", func(text string) string { return text + "func DefaultValue() int { return Value(42) }\n" })
		task, ok := amended.Task(1)
		if !ok {
			t.Fatal("surviving task missing from amended contract")
		}
		got, current, err := InspectTaskEvidence(p, amended, records, task)
		if err != nil || current || !reflect.DeepEqual(got, green) {
			t.Fatalf("historical evidence = %s, current %v, error %v; want historical %s only", got.ID, current, err, green.ID)
		}
		_, err = ValidateTaskReceipt(p, amended, records, 1)
		requireQualityError(t, err, "receipt is stale")
	})
}
