package guard

import (
	"slices"
	"testing"
)

func TestHandoffDependencyHintsComeFromVisibleTaskSections(t *testing.T) {
	md := "## Task 4: Actual check\n<!--\n**Blocked by:** Task 9\n-->\n" +
		"```text\n## Task 99: an example\n**Blocked by:** Task 3\n```\n" +
		"**Blocked by:** Task 2, Task 7\n## Task 2: Duplicate\n**Blocked by:** none\n**Blocked by:** Task 1\n" +
		"## Task 5: Self reference\n**Blocked by:** Task 5\n"
	got := taskDependencies(md)
	if !got[4].known || !slices.Equal(got[4].ids, []int{2, 7}) || got[99].known {
		t.Fatalf("example or comment polluted the active task: %+v", got)
	}
	if got[2].known || got[5].known {
		t.Fatalf("ambiguous or self-referential annotations accepted: %+v", got)
	}
}
