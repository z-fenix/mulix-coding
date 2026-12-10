package quality

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// sliceFixture is a native task whose suite runs only the tests a run names;
// each passes once value.go carries its marker.
type sliceFixture struct {
	t       *testing.T
	p       Project
	c       Contract
	policy  Policy
	records []RunRecord
}

func newSliceFixture(t *testing.T) *sliceFixture {
	p := nativeApprovalFixture(t)
	policy := processPolicy(t, p, "slices")
	return &sliceFixture{t: t, p: p, c: mustLoadQualityContract(t, p), policy: policy}
}

func sliceRefs(tests ...string) []TestRef {
	var refs []TestRef
	for _, name := range tests {
		refs = append(refs, TestRef{Suite: "unit", Test: "fixture#" + name, File: "value_test.go"})
	}
	return refs
}

// check runs the CLI's pre-run slice check for a run naming tests.
func (f *sliceFixture) check(stage string, tests ...string) error {
	f.t.Helper()
	run, err := f.c.ForRun(f.p, 1, stage, sliceRefs(tests...), "")
	if err != nil {
		f.t.Fatal(err)
	}
	return CheckSlice(f.p, run, f.records, 1, stage, sliceRefs(tests...))
}

// run records a task run naming tests, as the CLI keeps one per stage.
func (f *sliceFixture) run(stage string, tests ...string) (RunRecord, error) {
	f.t.Helper()
	run, err := f.c.ForRun(f.p, 1, stage, sliceRefs(tests...), "")
	if err != nil {
		f.t.Fatal(err)
	}
	r, err := Run(f.t.Context(), f.p, run, f.policy, 1, stage, f.t.TempDir())
	kept := f.records[:0:0]
	for _, old := range f.records {
		if old.Stage != stage {
			kept = append(kept, old)
		}
	}
	f.records = append(kept, r)
	return r, err
}

func (f *sliceFixture) mustRun(stage string, tests ...string) RunRecord {
	f.t.Helper()
	if err := f.check(stage, tests...); err != nil {
		f.t.Fatalf("%s %v refused before running: %v", stage, tests, err)
	}
	r, err := f.run(stage, tests...)
	if err != nil || !r.Success {
		f.t.Fatalf("%s %v: %v %+v", stage, tests, err, r)
	}
	return r
}

// implement makes the named tests pass.
func (f *sliceFixture) implement(tests ...string) {
	f.t.Helper()
	path := filepath.Join(f.p.Root, "value.go")
	data, err := os.ReadFile(path)
	if err != nil {
		f.t.Fatal(err)
	}
	for _, name := range tests {
		data = append(data, "\n// done:fixture#"+name+"\n"...)
	}
	if err := os.WriteFile(path, data, 0644); err != nil {
		f.t.Fatal(err)
	}
}

func (f *sliceFixture) close() (RunRecord, error) {
	return ValidateTaskReceipt(f.p, f.c, f.records, 1)
}

func requireSliceError(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("wanted an error containing %q, got %v", want, err)
	}
}

// A task records one RED->GREEN per slice and closes on a GREEN that covers
// every test its REDs named (ADR 0011).
func TestTaskClosesOnTwoSlices(t *testing.T) {
	f := newSliceFixture(t)
	f.mustRun("red", "TestValue")
	f.implement("TestValue")
	f.mustRun("green", "TestValue")

	f.mustRun("red", "TestZero")
	f.implement("TestZero")
	requireSliceError(t, f.check("green", "TestZero"), "keeps naming the tests of the task's earlier GREEN")
	green := f.mustRun("green", "TestValue", "TestZero")
	if got, err := f.close(); err != nil || got.ID != green.ID {
		t.Fatalf("the task did not close on its last GREEN: %v %+v", err, got)
	}
	if got := CheckedTasks(f.c, f.records); got != nil {
		t.Fatalf("a RED->GREEN task was listed as CHECK-closed: %+v", got)
	}
}

// A test that passes before the implementation tests existing behavior.
func TestRedRefusesANamedTestThatPasses(t *testing.T) {
	f := newSliceFixture(t)
	f.implement("TestValue")
	r, err := f.run("red", "TestValue", "TestZero")
	requireSliceError(t, err, "RED requires every named test to fail, but fixture#TestValue passed")
	if r.Success {
		t.Fatal("a partly passing RED was recorded as successful")
	}
}

// A new slice may not drop a RED still waiting for its GREEN.
func TestRedKeepsAnUnfinishedSlice(t *testing.T) {
	f := newSliceFixture(t)
	f.mustRun("red", "TestValue")
	requireSliceError(t, f.check("red", "TestZero"), "has no GREEN yet: name its tests again (unit:value_test.go:fixture#TestValue)")
	f.mustRun("red", "TestValue", "TestZero")
}

// A GREEN names every test of its RED, before it runs and when the task closes.
func TestGreenNamesEveryTestOfItsRed(t *testing.T) {
	f := newSliceFixture(t)
	f.mustRun("red", "TestValue", "TestZero")
	f.implement("TestValue", "TestZero")
	requireSliceError(t, f.check("green", "TestZero"), "a GREEN names every test its RED")
	if _, err := f.run("green", "TestZero"); err != nil {
		t.Fatal(err)
	}
	_, err := f.close()
	requireSliceError(t, err, "does not name every test its RED")
}

// A test edited after its failure was seen proves nothing new.
func TestGreenRefusesTestsEditedAfterRed(t *testing.T) {
	f := newSliceFixture(t)
	f.mustRun("red", "TestValue")
	f.implement("TestValue")
	test := filepath.Join(f.p.Root, "value_test.go")
	data, err := os.ReadFile(test)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(test, append(data, "\n// weakened after RED\n"...), 0644); err != nil {
		t.Fatal(err)
	}
	requireSliceError(t, f.check("green", "TestValue"), "test files changed after RED")
	if _, err := f.run("green", "TestValue"); err != nil {
		t.Fatal(err)
	}
	_, err = f.close()
	requireSliceError(t, err, "test files changed after RED")
}

// Receipts recorded before slices keep the rules they were recorded under.
func TestReceiptsBeforeSlicesKeepTheirRules(t *testing.T) {
	f := newSliceFixture(t)
	f.implement("TestValue")
	red, _ := f.run("red", "TestValue", "TestZero")
	red.Schema, red.Success, red.Error = "mulix.run.v2", true, ""
	if err := outcome(f.c.forReceipt(red), red); err != nil {
		t.Fatalf("a v2 RED with one failing test was refused: %v", err)
	}

	f = newSliceFixture(t)
	f.mustRun("red", "TestValue")
	f.implement("TestValue", "TestZero")
	f.mustRun("green", "TestValue", "TestZero")
	if _, err := f.close(); err != nil {
		t.Fatalf("a v3 GREEN wider than its RED was refused: %v", err)
	}
	for i := range f.records {
		f.records[i].Schema = "mulix.run.v2"
	}
	_, err := f.close()
	requireSliceError(t, err, "ran different tests for RED and GREEN")
	if err := CheckSlice(f.p, f.c, f.records, 1, "green", sliceRefs("TestZero")); err != nil {
		t.Fatalf("v2 receipts constrained a new GREEN: %v", err)
	}
}

func TestCheckedTasksListsCheckClosures(t *testing.T) {
	f := newSliceFixture(t)
	run, err := f.c.ForRun(f.p, 1, "check", sliceRefs("TestValue"), "delivered by change 2026-12-09-3 before this change was registered")
	if err != nil {
		t.Fatal(err)
	}
	f.implement("TestValue")
	r, err := Run(t.Context(), f.p, run, f.policy, 1, "check", t.TempDir())
	if err != nil || !r.Success {
		t.Fatalf("check: %v %+v", err, r)
	}
	got := CheckedTasks(f.c, []RunRecord{r})
	if len(got) != 1 || got[0] != (CheckedTask{Task: 1, ID: r.ID, Reason: "delivered by change 2026-12-09-3 before this change was registered"}) {
		t.Fatalf("checked tasks = %+v", got)
	}
}
