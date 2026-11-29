package quality

import (
	"slices"
	"testing"
)

func TestTaskSetAllocatesAboveRetiredHighIDs(t *testing.T) {
	before := []TaskInput{{Number: 1, ArtifactInput: ArtifactInput{Path: "one.md"}}, {Number: 4, ArtifactInput: ArtifactInput{Path: "four.md"}}}
	prior := &TaskSet{Order: []int{1, 4}, Retired: []TaskInput{{Number: 8, ArtifactInput: ArtifactInput{Path: "retired.md"}}}}
	set, prefix, err := ProposeTaskSet(before, prior, "1,new,4")
	if err != nil || prefix != 1 || !slices.Equal(set.Order, []int{1, 9, 4}) || len(set.Retired) != 1 || set.Retired[0].Number != 8 {
		t.Fatalf("retired identity was not reserved: %+v, prefix %d, %v", set, prefix, err)
	}
	for _, input := range []string{"1,8", "1,9", "1,new,1", "1,", "1,4"} {
		if _, _, err := ProposeTaskSet(before, prior, input); err == nil {
			t.Errorf("invalid or unchanged proposal accepted: %q", input)
		}
	}
}
