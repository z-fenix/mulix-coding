package quality

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A bounded change with one task has no card (ADR 0010): the spec is Task 1,
// covering every criterion, and the only snapshot the tracker compares.
func TestSingleTaskPlanIsTheSpec(t *testing.T) {
	p := Project{Root: t.TempDir(), Change: "001-x", SpecPath: ".mulix/.runtime/001-x/spec.md", TasksDir: ".mulix/.runtime/001-x/issues", SingleTask: true}
	put(t, p.Root, p.SpecPath, nativeSpecFixture)
	put(t, p.Root, PolicyPath, policyFixture)

	// Git keeps no empty directory, so a missing one is the same empty plan.
	docs, err := ReadTaskDocuments(p)
	if err != nil || len(docs) != 1 {
		t.Fatalf("the spec should be the one task: %+v %v", docs, err)
	}
	if d := docs[0]; d.Number != 1 || d.Path != p.SpecPath || string(d.Markdown) != nativeSpecFixture || d.Title != "Spec: preserve the requested value" || d.Blockers != nil {
		t.Fatalf("task 1 should read the spec itself: %+v", d)
	}
	if snapshots, err := ReadTaskSnapshotInputs(p); err != nil || len(snapshots) != 0 {
		t.Fatalf("no task file is a tracker snapshot: %+v %v", snapshots, err)
	}
	c, err := LoadContract(p)
	if err != nil || len(c.Tasks) != 1 || c.Tasks[0].Number != 1 || len(c.Criteria) == 0 {
		t.Fatalf("contract should have one task and the spec's criteria: %+v %v", c, err)
	}
	if in := c.native.inputs; len(in) != 2 || in[0].Path != p.SpecPath || in[1].Path != PolicyPath {
		t.Fatalf("the contract's inputs are the spec and the policy: %+v", c.native.inputs)
	}
	if in, err := ReadAmendmentInputs(p); err != nil || len(in.Tasks) != 0 || in.PlanPath != p.TasksDir {
		t.Fatalf("an amendment sees no card to keep: %+v %v", in, err)
	}

	card := p.TasksDir + "/01-value.md"
	put(t, p.Root, card, nativeTaskCard("value: the requested value comes back unchanged"))
	for name, read := range map[string]func(Project) error{
		"contract":  func(p Project) error { _, err := LoadContract(p); return err },
		"snapshots": func(p Project) error { _, err := ReadTaskSnapshotInputs(p); return err },
	} {
		if err := read(p); err == nil || !strings.Contains(err.Error(), card+": a single-task change has no task cards") {
			t.Errorf("%s: a card is a second plan: %v", name, err)
		}
	}
	if err := os.Remove(filepath.Join(p.Root, filepath.FromSlash(card))); err != nil {
		t.Fatal(err)
	}

	p.SingleTask = false
	if _, err := LoadContract(p); err == nil || !strings.Contains(err.Error(), "tasks-complete --single-task") {
		t.Fatalf("an empty plan should name the single-task route: %v", err)
	}
}
