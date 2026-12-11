package quality

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// setPolicy rewrites the fixture's policy and reloads its contract.
func (f *sliceFixture) setPolicy(edit func(*Policy)) {
	f.t.Helper()
	edit(&f.policy)
	data, err := yaml.Marshal(f.policy)
	if err != nil {
		f.t.Fatal(err)
	}
	put(f.t, f.p.Root, PolicyPath, string(data))
	f.c = mustLoadQualityContract(f.t, f.p)
}

func addOtherSuite(p *Policy) {
	other := p.Suites[0]
	other.ID, other.Command = "other", append(slices.Clone(other.Command), "other")
	p.Suites = append(p.Suites, other)
}

func reconfigureUnit(p *Policy) {
	p.Suites[0].TimeoutSeconds++
}

func requireSuiteChanged(t *testing.T, err error, suites ...string) {
	t.Helper()
	var changed *SuiteChangedError
	if !errors.As(err, &changed) || !slices.Equal(changed.Suites, suites) {
		t.Fatalf("wanted suites %v named as changed, got %v", suites, err)
	}
}

// closedTask records one RED->GREEN slice for Task 1.
func closedTask(t *testing.T) (*sliceFixture, RunRecord, RunRecord) {
	f := newSliceFixture(t)
	red := f.mustRun("red", "TestValue")
	f.implement("TestValue")
	green := f.mustRun("green", "TestValue")
	if len(green.SuiteInputs) != 1 || green.SuiteInputs[0] != (SuiteInput{ID: "unit", SHA256: suiteDigest(f.policy.Suites[0])}) {
		t.Fatalf("a task run did not bind the suite it ran: %+v", green.SuiteInputs)
	}
	return f, red, green
}

// A suite the task did not run leaves its receipt valid; the final run still
// binds the whole policy (ADR 0012).
func TestTaskReceiptOutlivesAnUnrelatedSuite(t *testing.T) {
	f, _, green := closedTask(t)
	before := slices.Clone(f.c.native.inputs)
	f.setPolicy(addOtherSuite)
	if got, err := f.close(); err != nil || got.ID != green.ID {
		t.Fatalf("an added suite stopped Task 1 from closing: %v", err)
	}
	f.setPolicy(func(p *Policy) { p.Suites[1].TimeoutSeconds++ })
	if _, err := f.close(); err != nil {
		t.Fatalf("a reconfigured unrelated suite stopped Task 1 from closing: %v", err)
	}
	final := RunRecord{ID: "final", Stage: "verify", Success: true, ArtifactInputs: before}
	requireSliceError(t, validReceipt(f.p, f.c, final), "does not match the current native contract inputs")
}

// A reconfigured suite the task ran ends its GREEN; its RED stands.
func TestReconfiguredSuiteNeedsOnlyANewGreen(t *testing.T) {
	f, red, green := closedTask(t)
	f.setPolicy(reconfigureUnit)
	_, err := f.close()
	requireSuiteChanged(t, err, "unit")
	requireSliceError(t, err, "task 1's GREEN "+green.ID+" ran suite unit")
	again := f.mustRun("green", "TestValue")
	if got, err := f.close(); err != nil || got.ID != again.ID {
		t.Fatalf("a new GREEN did not close the task with RED %s: %v", red.ID, err)
	}
}

// A new GREEN pairs with its RED only while the RED's test files stand.
func TestNewGreenAfterASuiteChangeKeepsTheTestFileRule(t *testing.T) {
	f, _, _ := closedTask(t)
	f.setPolicy(reconfigureUnit)
	test := filepath.Join(f.p.Root, "value_test.go")
	data, err := os.ReadFile(test)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(test, append(data, "\n// edited after RED\n"...), 0644); err != nil {
		t.Fatal(err)
	}
	requireSliceError(t, f.check("green", "TestValue"), "test files changed after RED")
}

// A RED recorded before slices pairs with a GREEN taken after a suite change.
func TestOldRedPairsWithAGreenAfterASuiteChange(t *testing.T) {
	f := newSliceFixture(t)
	red := f.mustRun("red", "TestValue")
	f.records[0].Schema, f.records[0].SuiteInputs = "mulix.run.v2", nil
	f.implement("TestValue")
	f.setPolicy(reconfigureUnit)
	green := f.mustRun("green", "TestValue")
	if got, err := f.close(); err != nil || got.ID != green.ID {
		t.Fatalf("v2 RED %s did not pair with a GREEN under the reconfigured suite: %v", red.ID, err)
	}
}

// gitSliceFixture is a sliceFixture whose policy is committed.
func gitSliceFixture(t *testing.T) *sliceFixture {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("Git is required for policy history")
	}
	f := newSliceFixture(t)
	fixtureGit(t, f.p, "init", "-q")
	put(t, f.p.Root, ".gitignore", "/.mulix/.runtime/\n")
	fixtureGit(t, f.p, "add", "-A")
	fixtureGit(t, f.p, "commit", "-qm", "policy")
	return f
}

// beforeSuiteBinding strips what a receipt recorded before ADR 0012 lacks.
func beforeSuiteBinding(f *sliceFixture) {
	for i := range f.records {
		f.records[i].SuiteInputs = nil
	}
}

// A receipt recorded before suite binding finds its policy in Git history.
func TestOldReceiptFindsItsPolicyInHistory(t *testing.T) {
	f := gitSliceFixture(t)
	f.mustRun("red", "TestValue")
	f.implement("TestValue")
	green := f.mustRun("green", "TestValue")
	beforeSuiteBinding(f)
	f.setPolicy(addOtherSuite)
	if got, err := f.close(); err != nil || got.ID != green.ID {
		t.Fatalf("an old receipt whose suites stand was refused: %v", err)
	}
	f.setPolicy(reconfigureUnit)
	_, err := f.close()
	requireSuiteChanged(t, err, "unit")
}

// Without the recorded policy in history, the whole-file rule applies.
func TestOldReceiptWithoutHistoryKeepsTheWholeFileRule(t *testing.T) {
	f := newSliceFixture(t)
	f.mustRun("red", "TestValue")
	f.implement("TestValue")
	f.mustRun("green", "TestValue")
	beforeSuiteBinding(f)
	if _, err := f.close(); err != nil {
		t.Fatalf("an old receipt under the current policy was refused: %v", err)
	}
	f.setPolicy(addOtherSuite)
	_, err := f.close()
	requireSliceError(t, err, "is not in the repository's history")
}

// A plan approved before ADR 0012 also covered the policy of the time.
func TestApprovedPlanSurvivesAPolicyChange(t *testing.T) {
	f := gitSliceFixture(t)
	old := f.c.native.digest
	now, err := ApprovedPlanVersion(f.p, f.c)
	if err != nil {
		t.Fatal(err)
	}
	f.setPolicy(addOtherSuite)
	for _, approved := range []string{old, now} {
		if ok, err := ApprovedPlanMatches(f.p, f.c, approved); err != nil || !ok {
			t.Fatalf("plan %s no longer matched after a policy change: %v", approved, err)
		}
	}
	other := planVersion(append(slices.Clone(f.c.native.inputs), ArtifactInput{Path: "tasks/02.md", SHA256: Digest([]byte("another task"))}))
	for _, approved := range []string{Digest([]byte("another plan")), other} {
		if ok, _ := ApprovedPlanMatches(f.p, f.c, approved); ok {
			t.Fatalf("plan %s matched another plan", approved)
		}
	}
}

// A receipt is under the approved plan when it ran that plan's spec and task
// documents, whichever way the plan was recorded.
func TestUnderApprovedPlanReadsBothPlanRecords(t *testing.T) {
	f, _, green := closedTask(t)
	now, err := ApprovedPlanVersion(f.p, f.c)
	if err != nil {
		t.Fatal(err)
	}
	if !UnderApprovedPlan(green, now) || !UnderApprovedPlan(green, green.Snapshot.Contract) {
		t.Fatal("a receipt under the approved plan was not recognized")
	}
	if UnderApprovedPlan(RunRecord{}, now) || UnderApprovedPlan(green, planVersionPrefix+"other") || UnderApprovedPlan(green, "other") {
		t.Fatal("a receipt matched another plan")
	}
	if ok, err := ApprovedPlanMatches(f.p, f.c, ""); ok || err != nil {
		t.Fatalf("an unrecorded plan matched: %v", err)
	}
	legacy := fixture(t)
	c, err := LoadContract(legacy)
	if err != nil {
		t.Fatal(err)
	}
	version, err := ApprovedPlanVersion(legacy, c)
	if ok, err2 := ApprovedPlanMatches(legacy, c, version); err != nil || err2 != nil || !ok {
		t.Fatalf("a legacy plan did not match itself: %v %v", err, err2)
	}
}

// Objects the history names but the repository lacks are skipped.
func TestPolicyHistorySkipsMissingObjects(t *testing.T) {
	f := gitSliceFixture(t)
	blobs, err := readBlobs(f.p.Root, []string{strings.Repeat("1", 40)})
	if err != nil || len(blobs) != 0 {
		t.Fatalf("a missing object was read: %v %v", blobs, err)
	}
}
