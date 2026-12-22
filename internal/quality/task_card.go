package quality

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Native task documents (runtime-issues-v2, ADR 0009) are the task Issue:
// the H1 is its title, `<area>: <behavior>`, and the rest its body in Matt
// Pocock's to-tickets sections. The task identity comes from the filename
// and the binding marker, never the title. Publication generates the
// `## Parent` section; a synced local copy may carry it, and it is skipped
// like the binding marker.

// TaskSections are a native task document's level-two headings, in order,
// after the generated Parent section.
var TaskSections = []string{"What to build", "Acceptance criteria", "Blocked by"}

const (
	// ParentSection is the heading publication generates ahead of the body.
	ParentSection = "Parent"
	// NoBlockers is the whole Blocked by section of a task nothing blocks.
	NoBlockers = "None (can start immediately)"
)

var (
	taskTitle         = regexp.MustCompile(`^([^:]+): (\S.*)$`)
	taskNumbering     = regexp.MustCompile(`(?i)\btask[- ]?#?[0-9]+\b`)
	taskCriterionLine = regexp.MustCompile(`^- \[[ xX]\] (AC-[0-9]{3,}) (.+)$`)
)

// HasParentSection reports whether a task document carries a Parent
// section outside fences, which only publication may generate.
func HasParentSection(md string) bool {
	for line := range strings.SplitSeq(proseOnly(md), "\n") {
		if strings.TrimRight(strings.TrimSuffix(line, "\r"), " \t") == "## "+ParentSection {
			return true
		}
	}
	return false
}

type taskCard struct {
	title    string
	criteria []string
	blockers []string
}

// parseTaskCard reads one native task document. criteria maps each spec
// acceptance criterion to its text, which the task must quote exactly.
func parseTaskCard(md []byte, criteria map[string]string) (taskCard, error) {
	var card taskCard
	title, _, body, ok := SplitTitle(string(md))
	if !ok {
		return card, fmt.Errorf("task must open with its H1 title, `# <area>: <behavior>`")
	}
	m := taskTitle.FindStringSubmatch(title)
	if m == nil || strings.TrimSpace(m[1]) != m[1] || !concrete(m[1]) || !concrete(m[2]) {
		return card, fmt.Errorf("task title must read `<area>: <behavior>`, not %q", title)
	}
	if m[1] == "Spec" || taskNumbering.MatchString(title) {
		return card, fmt.Errorf("task title %q must name its behavior; the filename carries the task number", title)
	}
	card.title = title
	var sections []string
	built, none, fence := false, false, ""
	for line := range strings.SplitSeq(body, "\n") {
		line = strings.TrimSuffix(line, "\r")
		t := strings.TrimSpace(line)
		section := ""
		if len(sections) > 0 {
			section = sections[len(sections)-1]
		}
		if fence != "" {
			if fenceEnd(line, fence) {
				fence = ""
			}
			continue
		}
		if t == "" || section == ParentSection && !strings.HasPrefix(line, "#") {
			continue
		}
		if marker := fenceStart(t); marker != "" {
			if info := strings.TrimSpace(t[len(marker):]); strings.HasPrefix(info, "mulix-") {
				return card, fmt.Errorf("a %s fence does not belong in a task; the acceptance mapping names the tests", info)
			}
			if section != "What to build" {
				return card, fmt.Errorf("only What to build may hold a fenced block")
			}
			fence, built = marker, true
			continue
		}
		if strings.Contains(line, "<!--") {
			if bindingMarkerRow.MatchString(t) {
				continue
			}
			return card, fmt.Errorf("template comments do not belong in a task: %q", t)
		}
		if strings.HasPrefix(line, "# ") {
			return card, fmt.Errorf("a task has one H1, its title; found %q", t)
		}
		if heading, found := strings.CutPrefix(line, "## "); found {
			sections = append(sections, strings.TrimSpace(heading))
			continue
		}
		switch section {
		case "":
			return card, fmt.Errorf("task body starts with its sections; found %q", t)
		case "What to build":
			built = built || concrete(t)
		case "Acceptance criteria":
			m := taskCriterionLine.FindStringSubmatch(line)
			if m == nil {
				return card, fmt.Errorf("acceptance criterion must read `- [ ] AC-NNN <the spec's text>`: %q", t)
			}
			id, text := m[1], strings.TrimSpace(m[2])
			want, known := criteria[id]
			if !known {
				return card, fmt.Errorf("%s is not an acceptance criterion of the spec", id)
			}
			if text != want {
				return card, fmt.Errorf("%s must quote the spec: %q, not %q", id, want, text)
			}
			if slices.Contains(card.criteria, id) {
				return card, fmt.Errorf("%s is listed twice", id)
			}
			card.criteria = append(card.criteria, id)
		case "Blocked by":
			if t == NoBlockers && !none && len(card.blockers) == 0 {
				none = true
				continue
			}
			blocker, found := strings.CutPrefix(line, "- ")
			blocker = strings.TrimSpace(blocker)
			if !found || none || blocker == "" {
				return card, fmt.Errorf("Blocked by lists `- <blocking task title>` lines, or only %q", NoBlockers)
			}
			if slices.Contains(card.blockers, blocker) {
				return card, fmt.Errorf("Blocked by lists %q twice", blocker)
			}
			card.blockers = append(card.blockers, blocker)
		}
	}
	if len(sections) > 0 && sections[0] == ParentSection {
		sections = sections[1:]
	}
	if !slices.Equal(sections, TaskSections) {
		return card, fmt.Errorf("task sections must be, in order: %s; found: %s", strings.Join(TaskSections, ", "), strings.Join(sections, ", "))
	}
	switch {
	case !built:
		return card, fmt.Errorf("What to build needs the behavior this task delivers")
	case len(card.criteria) == 0:
		return card, fmt.Errorf("Acceptance criteria needs at least one `- [ ] AC-NNN` line")
	case !none && len(card.blockers) == 0:
		return card, fmt.Errorf("Blocked by is empty; write %q", NoBlockers)
	}
	return card, nil
}

// linkTaskCards checks the whole active plan: titles are unique, every
// blocker names another active task's title exactly, no tasks wait for each
// other, and every acceptance criterion is delivered by at least one task. It
// fills each document's title and blocking task IDs.
func linkTaskCards(docs []TaskDocument, cards []taskCard, criteria []Criterion) error {
	byTitle := make(map[string]int, len(cards))
	for i, card := range cards {
		if other, taken := byTitle[card.title]; taken {
			return fmt.Errorf("Task %d and Task %d share the title %q", docs[other].Number, docs[i].Number, card.title)
		}
		byTitle[card.title] = i
	}
	covered := map[string]bool{}
	for i, card := range cards {
		docs[i].Title, docs[i].Blockers = card.title, nil
		for _, title := range card.blockers {
			j, ok := byTitle[title]
			switch {
			case !ok:
				return fmt.Errorf("%s: blocker %q is not the title of an active task", docs[i].Path, title)
			case j == i:
				return fmt.Errorf("%s: a task cannot block itself", docs[i].Path)
			}
			docs[i].Blockers = append(docs[i].Blockers, docs[j].Number)
		}
		for _, id := range card.criteria {
			covered[id] = true
		}
	}
	if _, stuck := blockersFirst(docs); len(stuck) > 0 {
		var titles []string
		for _, doc := range stuck {
			titles = append(titles, fmt.Sprintf("Task %d", doc.Number))
		}
		return fmt.Errorf("no order can finish %s: their Blocked by sections wait for each other", strings.Join(titles, ", "))
	}
	var missing []string
	for _, a := range criteria {
		if !covered[a.ID] {
			missing = append(missing, a.ID)
		}
	}
	if len(missing) != 0 {
		return fmt.Errorf("acceptance criteria no active task delivers: %s", strings.Join(missing, ", "))
	}
	return nil
}

// BlockersFirst orders a checked plan so that each task follows the tasks that
// block it, and otherwise keeps its order.
func BlockersFirst(docs []TaskDocument) []TaskDocument {
	ordered, _ := blockersFirst(docs)
	return ordered
}

func blockersFirst(docs []TaskDocument) (ordered, stuck []TaskDocument) {
	placed := map[int]bool{}
	stuck = docs
	for len(stuck) > 0 {
		i := slices.IndexFunc(stuck, func(doc TaskDocument) bool {
			return !slices.ContainsFunc(doc.Blockers, func(id int) bool { return !placed[id] })
		})
		if i < 0 {
			return ordered, stuck
		}
		placed[stuck[i].Number] = true
		ordered = append(ordered, stuck[i])
		stuck = slices.Delete(slices.Clone(stuck), i, i+1)
	}
	return ordered, nil
}
