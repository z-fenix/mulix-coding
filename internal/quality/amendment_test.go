package quality

import (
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
	digest := func(rel string) string {
		t.Helper()
		data, err := ReadProjectFile(p.Root, rel)
		if err != nil {
			t.Fatal(err)
		}
		return Digest(data)
	}
	card := p.TasksDir + "/01-value.md"
	before := mustReadAmendmentInputs(t, p)
	want := AmendmentInputs{
		Spec:     ArtifactInput{Path: p.SpecPath, SHA256: digest(p.SpecPath)},
		Criteria: []Criterion{{ID: "AC-001", Requirement: "US 1", Expected: "The requested value is returned unchanged."}},
		Design:   ArtifactInput{Path: p.DesignPath, SHA256: digest(p.DesignPath)},
		PlanPath: p.TasksDir,
		Tasks:    []TaskInput{{Number: 1, ArtifactInput: ArtifactInput{Path: card, SHA256: digest(card)}}},
	}
	if !reflect.DeepEqual(before, want) {
		t.Fatalf("approved inputs = %+v, want %+v", before, want)
	}

	editQualityInput(t, p, PolicyPath, func(text string) string { return text + "# reviewed\n" })
	if after := mustReadAmendmentInputs(t, p); !reflect.DeepEqual(after, before) {
		t.Fatalf("the quality policy is no approved input: %+v", after)
	}
	editQualityInput(t, p, card, func(text string) string {
		return strings.Replace(text, "the caller's value.", "the caller's value, zero included.", 1)
	})
	after := mustReadAmendmentInputs(t, p)
	if !SameTaskSet(before, after) || slices.Equal(before.Tasks, after.Tasks) {
		t.Fatalf("plan revision must change the digest but preserve Task ID and path: %+v -> %+v", before.Tasks, after.Tasks)
	}
}

func TestAmendmentInputsAllowNotYetWrittenArtifactsButRejectBrokenInputs(t *testing.T) {
	// A change can have an approved spec before its plan exists.
	p := Project{Root: t.TempDir(), Change: "001-x", SpecPath: ".mulix/.runtime/001-x/spec.md", TasksDir: ".mulix/.runtime/001-x/issues"}
	put(t, p.Root, p.SpecPath, specFixture)
	if in := mustReadAmendmentInputs(t, p); in.PlanPath != p.TasksDir || len(in.Tasks) != 0 {
		t.Fatalf("not-yet-written artifacts were treated as approved inputs: %+v", in)
	}

	for _, tc := range []struct {
		name   string
		change func(*testing.T, *Project)
		want   string
	}{
		{"missing required spec", func(_ *testing.T, p *Project) { p.SpecPath = "unwritten-spec.md" }, "read amendment spec"},
		{"missing approved design", func(_ *testing.T, p *Project) { p.DesignPath = "unwritten-design.md" }, "read amendment design"},
		{"stray task file", func(t *testing.T, p *Project) {
			put(t, p.Root, p.TasksDir+"/notes.md", "not a task\n")
		}, "invalid task filename"},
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
