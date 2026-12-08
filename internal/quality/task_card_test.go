package quality

import (
	"slices"
	"strings"
	"testing"
)

var taskCardCriteria = map[string]string{
	"AC-001": "The requested value is returned unchanged.",
	"AC-002": "Negative values are preserved too.",
}

func TestParseTaskCard_AcceptsMattShapedTask(t *testing.T) {
	md := "# value: callers get their value back\n\n" +
		"<!-- mulix:issue:0123abcd:task-1 -->\n\n" +
		"## Parent\n\nSpec: preserve the requested value #12\n\n" +
		"## What to build\n\nReturn the value through the public operation.\n\n```text\n## Not a section\n```\n\n### Seam\n\nThe value module.\n\n" +
		"## Acceptance criteria\n\n- [ ] AC-001 The requested value is returned unchanged.\n- [x] AC-002 Negative values are preserved too.\n\n" +
		"## Blocked by\n\n- value: the module exists\n- value: inputs are validated\n"
	card, err := parseTaskCard([]byte(strings.ReplaceAll(md, "\n", "\r\n")), taskCardCriteria)
	if err != nil {
		t.Fatal(err)
	}
	if card.title != "value: callers get their value back" || !slices.Equal(card.criteria, []string{"AC-001", "AC-002"}) ||
		!slices.Equal(card.blockers, []string{"value: the module exists", "value: inputs are validated"}) {
		t.Fatalf("parseTaskCard = %+v", card)
	}
	card, err = parseTaskCard([]byte(nativeTaskCard("value: callers get their value back")), taskCardCriteria)
	if err != nil || card.blockers != nil {
		t.Fatalf("a task nothing blocks: %+v, %v", card, err)
	}
}

func TestParseTaskCard_RefusesOffShapeTasks(t *testing.T) {
	good := nativeTaskCard("value: callers get their value back")
	for _, tc := range []struct{ name, old, new, want string }{
		{"legacy heading", "# value: callers get their value back", "## Task 1: Preserve value", "H1 title"},
		{"no area", "# value: callers get their value back", "# Callers get their value back", "`<area>: <behavior>`"},
		{"placeholder behavior", "# value: callers get their value back", "# value: [behavior]", "`<area>: <behavior>`"},
		{"spec title", "# value: callers get their value back", "# Spec: callers get their value back", "filename carries the task number"},
		{"task number", "# value: callers get their value back", "# value: task-3 returns the value", "filename carries the task number"},
		{"second H1", "## What to build\n\n", "## What to build\n\n# Another title\n", "one H1"},
		{"prose before sections", "## What to build", "Intro.\n\n## What to build", "starts with its sections"},
		{"template comment", "## What to build\n\n", "## What to build\n\n<!-- fill in -->\n", "template comments"},
		{"test block", "## Blocked by", "```mulix-tests\ncases: []\n```\n\n## Blocked by", "mulix-tests fence"},
		{"fence outside What to build", "## Blocked by", "```text\nx\n```\n\n## Blocked by", "only What to build"},
		{"missing section", "## What to build\n\nThe value path returns the caller's value.\n\n", "", "task sections must be"},
		{"no Blocked by section", "## Blocked by\n\n" + NoBlockers + "\n", "", "task sections must be"},
		{"empty What to build", "The value path returns the caller's value.", "", "What to build needs"},
		{"plain criterion", "- [ ] AC-001 The", "- AC-001 The", "`- [ ] AC-NNN"},
		{"unknown criterion", "- [ ] AC-001 The requested value is returned unchanged.", "- [ ] AC-003 The requested value is returned unchanged.", "AC-003 is not an acceptance criterion"},
		{"reworded criterion", "returned unchanged.", "returned as is.", "must quote the spec"},
		{"criterion twice", "- [ ] AC-001 The requested value is returned unchanged.\n", "- [ ] AC-001 The requested value is returned unchanged.\n- [ ] AC-001 The requested value is returned unchanged.\n", "listed twice"},
		{"no criteria", "- [ ] AC-001 The requested value is returned unchanged.\n", "", "at least one"},
		{"empty Blocked by", NoBlockers + "\n", "", "write \"None"},
		{"None with a blocker", NoBlockers + "\n", NoBlockers + "\n- value: the module exists\n", "or only"},
		{"blocker by number", NoBlockers + "\n", "- Task 2\n- #4\n", ""},
		{"blocker twice", NoBlockers + "\n", "- value: the module exists\n- value: the module exists\n", "twice"},
		{"bare blocker", NoBlockers + "\n", "value: the module exists\n", "or only"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			md := strings.Replace(good, tc.old, tc.new, 1)
			if md == good {
				t.Fatal("fixture edit did not change the task")
			}
			_, err := parseTaskCard([]byte(md), taskCardCriteria)
			if tc.want == "" {
				if err != nil {
					t.Fatalf("parse-level blockers are titles, resolved by linkTaskCards: %v", err)
				}
				return
			}
			requireQualityError(t, err, tc.want)
		})
	}
}

func TestLinkTaskCards(t *testing.T) {
	criteria := []Criterion{{ID: "AC-001"}, {ID: "AC-002"}}
	docs := func() []TaskDocument {
		return []TaskDocument{{Number: 1, Path: "issues/01-a.md"}, {Number: 4, Path: "issues/04-b.md"}}
	}
	got := docs()
	err := linkTaskCards(got, []taskCard{
		{title: "value: a", criteria: []string{"AC-001"}},
		{title: "value: b", criteria: []string{"AC-002"}, blockers: []string{"value: a"}},
	}, criteria)
	if err != nil || got[0].Title != "value: a" || got[0].Blockers != nil || got[1].Title != "value: b" || !slices.Equal(got[1].Blockers, []int{1}) {
		t.Fatalf("linkTaskCards = %+v, %v", got, err)
	}
	for _, tc := range []struct {
		name  string
		cards []taskCard
		want  string
	}{
		{"shared title", []taskCard{{title: "value: a", criteria: []string{"AC-001", "AC-002"}}, {title: "value: a", criteria: []string{"AC-001"}}}, "Task 1 and Task 4 share the title"},
		{"unknown blocker", []taskCard{{title: "value: a", criteria: []string{"AC-001", "AC-002"}}, {title: "value: b", criteria: []string{"AC-001"}, blockers: []string{"value: c"}}}, "\"value: c\" is not the title of an active task"},
		{"self blocker", []taskCard{{title: "value: a", criteria: []string{"AC-001", "AC-002"}, blockers: []string{"value: a"}}, {title: "value: b", criteria: []string{"AC-001"}}}, "cannot block itself"},
		{"uncovered criterion", []taskCard{{title: "value: a", criteria: []string{"AC-001"}}, {title: "value: b", criteria: []string{"AC-001"}}}, "no active task delivers: AC-002"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requireQualityError(t, linkTaskCards(docs(), tc.cards, criteria), tc.want)
		})
	}
}

func TestHasParentSection(t *testing.T) {
	if HasParentSection(nativeTaskCard("value: a")) || HasParentSection("# value: a\n\n```md\n## Parent\n```\n") {
		t.Fatal("a draft without a Parent section was flagged")
	}
	if !HasParentSection("# value: a\n\n## Parent  \r\n\n#1\n") {
		t.Fatal("a draft's Parent section was missed")
	}
}
