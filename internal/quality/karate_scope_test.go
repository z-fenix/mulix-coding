package quality

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const (
	karateA      = ".mulix/.runtime/001-x/tests/features/task-1/First check.feature"
	karateB      = ".mulix/.runtime/001-x/tests/features/task-2/second.feature"
	karateFinal  = ".mulix/.runtime/001-x/tests/features/final/integration.feature"
	karateHelper = ".mulix/.runtime/001-x/tests/helpers/math.js"
)

func karateFixture(t *testing.T) Project {
	t.Helper()
	p := fixture(t)
	putNativeValueCheck(t, p, 2, "second-value", "second")
	put(t, p.Root, PolicyPath, "schema: mulix.quality.v1\nsuites:\n  - id: karate\n    format: karate-jsonl\n    karate:\n      version: 2.1.5.RC1\n      sha256: "+strings.Repeat("a", 64)+"\n")
	for _, rel := range []string{karateA, karateB, karateFinal, karateHelper} {
		put(t, p.Root, rel, "fixture\n")
	}
	return p
}

func TestKarateRunsEveryActiveFeature(t *testing.T) {
	p := karateFixture(t)
	suite := mustLoadQualityContract(t, p).Policy().Suites[0]
	in, err := karateInputs(p, suite)
	if err != nil || !slices.Equal(in.Features, []string{karateFinal, karateA, karateB}) || !slices.Equal(in.Helpers, []string{karateHelper}) {
		t.Fatalf("scope: %+v %v", in, err)
	}
	// A retired task's feature stays on disk and out of the run.
	p.TaskSet = &TaskSet{Order: []int{2}, Retired: []TaskInput{{Number: 1}}}
	in, err = karateInputs(p, suite)
	if err != nil || !slices.Equal(in.Features, []string{karateFinal, karateB}) {
		t.Fatalf("retired feature changed the scope: %+v %v", in, err)
	}
	put(t, p.Root, ".mulix/.runtime/001-x/tests/features/task-3/unapproved.feature", "fixture\n")
	if _, err := karateInputs(p, suite); err == nil {
		t.Fatal("unapproved task files cannot silently enter the suite")
	}
}

func TestKarateFingerprintSeparatesTestsFromSource(t *testing.T) {
	p := karateFixture(t)
	c := mustLoadQualityContract(t, p)
	snapshot := func() Snapshot {
		t.Helper()
		s, err := Fingerprint(t.Context(), p, c)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	before := snapshot()
	for _, rel := range []string{karateA, karateFinal, karateHelper} {
		editQualityInput(t, p, rel, func(text string) string { return text + "changed\n" })
		after := snapshot()
		if after.Tests == before.Tests || after.KarateSources == before.KarateSources || after.Source != before.Source {
			t.Fatalf("%s is not bound separately from the implementation", rel)
		}
		before = after
	}
}

func TestKarateInputsRejectFilesOutsideTheirGroups(t *testing.T) {
	const tests = ".mulix/.runtime/001-x/tests/"
	for name, rel := range map[string]string{
		"feature without a group": tests + "features/case.feature",
		"unknown group":           tests + "features/task-01/case.feature",
		"other output":            tests + "features/task-1/error.log",
	} {
		t.Run(name, func(t *testing.T) {
			p := karateFixture(t)
			put(t, p.Root, rel, "fixture\n")
			if _, err := karateInputs(p, mustLoadQualityContract(t, p).Policy().Suites[0]); err == nil || !strings.Contains(err.Error(), rel) {
				t.Fatalf("accepted %s: %v", rel, err)
			}
		})
	}
}

func TestTaskDocumentsAreReadInNumberOrder(t *testing.T) {
	p := Project{Root: t.TempDir(), Change: "001-x", SpecPath: ".mulix/.runtime/001-x/spec.md", TasksDir: ".mulix/.runtime/001-x/issues"}
	spec := strings.Replace(specFixture, "returned unchanged.\n", "returned unchanged.\n- **AC-002** (US 1) The persisted value can still be retrieved.\n", 1)
	put(t, p.Root, p.SpecPath, spec)
	put(t, p.Root, PolicyPath, "schema: mulix.quality.v1\nsuites:\n  - id: karate\n    format: karate-jsonl\n    karate:\n      version: 2.1.5.RC1\n      sha256: "+strings.Repeat("a", 64)+"\n")
	file1, file2 := p.TasksDir+"/01-value.md", p.TasksDir+"/002-read.md"
	body1 := taskCardFixture("value: a saved value is kept", "- [ ] AC-001 The requested value is returned unchanged.\n")
	body2 := taskCardFixture("value: a saved value reads back", "- [ ] AC-002 The persisted value can still be retrieved.\n", "value: a saved value is kept")
	put(t, p.Root, file1, body1)
	put(t, p.Root, file2, body2)

	docs, err := ReadTaskDocuments(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(docs) != 2 || docs[0].Number != 1 || docs[0].Path != file1 || string(docs[0].Markdown) != body1 || docs[1].Number != 2 || docs[1].Path != file2 || string(docs[1].Markdown) != body2 {
		t.Fatalf("expected complete task documents in numeric, not lexical, order: %+v", docs)
	}

	t.Run("another change directory", func(t *testing.T) {
		borrowed := p
		borrowed.TasksDir = ".mulix/.runtime/other/issues"
		put(t, p.Root, borrowed.TasksDir+"/01-value.md", body1)
		put(t, p.Root, borrowed.TasksDir+"/002-read.md", body2)
		if docs, err := ReadTaskDocuments(borrowed); err == nil || len(docs) != 0 {
			t.Fatalf("accepted another change's task documents: %+v %v", docs, err)
		}
	})
	t.Run("linked task", func(t *testing.T) {
		outside := filepath.Join(t.TempDir(), "outside.md")
		if err := os.WriteFile(outside, []byte(body2), 0600); err != nil {
			t.Fatal(err)
		}
		linked := filepath.Join(p.Root, file2)
		if err := os.Remove(linked); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, linked); err != nil {
			t.Skipf("symlink unavailable: %v", err)
		}
		if docs, err := ReadTaskDocuments(p); err == nil || len(docs) != 0 {
			t.Fatalf("accepted linked task input: %+v %v", docs, err)
		}
	})
}
