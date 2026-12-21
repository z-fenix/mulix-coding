package quality

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// SpecTemplateProblems lists what keeps a spec template from the shape the
// native spec parser reads: its H1, its sections and their order, and the
// form of its story and acceptance lines, with no mulix-* fence or template
// comment. Bracketed placeholders count as content, so the shipped skeleton
// passes. It returns nil for a template a spec can be written from.
func SpecTemplateProblems(data []byte) []string { return specTemplateProblems(data, false) }

// LightSpecTemplateProblems is SpecTemplateProblems for a light change's spec
// (ADR 0016): four sections, and criteria without user stories.
func LightSpecTemplateProblems(data []byte) []string { return specTemplateProblems(data, true) }

func specTemplateProblems(data []byte, light bool) []string {
	var p problems
	title, _, body, ok := SplitTitle(string(data))
	if !ok {
		body = string(data)
		p.add("the template must open with its H1 title, `# Spec: <outcome>`")
	} else if outcome, found := strings.CutPrefix(title, "Spec: "); !found || strings.TrimSpace(outcome) == "" {
		p.add(fmt.Sprintf("the H1 must read `Spec: <outcome>`, not %q", title))
	}
	stories := map[int]bool{}
	var storyOrder []int
	covered := map[int]bool{}
	criteria := 0
	sections := scanTemplate(body, "spec", &p, func(section, line string) {
		switch section {
		case "User Stories":
			if m := storyLine.FindStringSubmatch(line); m != nil {
				n, _ := strconv.Atoi(m[1])
				if !stories[n] {
					storyOrder = append(storyOrder, n)
				}
				stories[n] = true
			}
		case "Acceptance criteria":
			if !strings.HasPrefix(line, "- ") {
				return
			}
			m := criterionLine.FindStringSubmatch(line)
			if light {
				if m != nil || lightCriterion.FindStringSubmatch(line) == nil {
					p.add(fmt.Sprintf("a light change's acceptance criteria must read `- **AC-NNN** <observable result>`, without a user story: %q", strings.TrimSpace(line)))
					return
				}
				criteria++
				return
			}
			if m == nil {
				p.add(fmt.Sprintf("acceptance criteria must read `- **AC-NNN** (US n) <observable result>`: %q", strings.TrimSpace(line)))
				return
			}
			criteria++
			for _, ref := range storyReference.FindAllStringSubmatch(m[2], -1) {
				n, _ := strconv.Atoi(ref[1])
				covered[n] = true
			}
		}
	})
	if light {
		p.sections(sections, LightSpecSections)
		if criteria == 0 {
			p.add("Acceptance criteria needs a `- **AC-001** …` line")
		}
		return p.list
	}
	p.sections(sections, SpecSections)
	if len(storyOrder) == 0 {
		p.add("User Stories needs a numbered story line, e.g. `1. As a [actor], …`")
	}
	if criteria == 0 {
		p.add("Acceptance criteria needs a `- **AC-001** (US 1) …` line")
	}
	for _, n := range storyOrder {
		if !covered[n] {
			p.add(fmt.Sprintf("user story US %d has no acceptance criterion", n))
		}
	}
	for _, n := range slices.Sorted(maps.Keys(covered)) {
		if !stories[n] {
			p.add(fmt.Sprintf("acceptance criteria reference US %d, which is not a user story", n))
		}
	}
	return p.list
}

// TaskTemplateProblems lists what keeps a task template from the shape the
// task card parser reads: an `<area>: <behavior>` H1 without a task number,
// What to build, Acceptance criteria and Blocked by in order, `- [ ] AC-NNN`
// lines, and a Blocked by of `- <title>` lines or the no-blockers line, with
// no mulix-* fence or template comment. Bracketed placeholders count as
// content; an acceptance line need not quote a real spec.
func TaskTemplateProblems(data []byte) []string {
	var p problems
	title, _, body, ok := SplitTitle(string(data))
	if !ok {
		body = string(data)
		p.add("the template must open with its H1 title, `# <area>: <behavior>`")
	} else if m := taskTitle.FindStringSubmatch(title); m == nil || m[1] == "Spec" || taskNumbering.MatchString(title) {
		p.add(fmt.Sprintf("the H1 must read `<area>: <behavior>`, without a task number, not %q", title))
	}
	built, criteria, blockers, none := false, 0, 0, false
	sections := scanTemplate(body, "task", &p, func(section, line string) {
		t := strings.TrimSpace(line)
		switch section {
		case "What to build":
			built = true
		case "Acceptance criteria":
			if taskCriterionLine.MatchString(line) {
				criteria++
			} else {
				p.add(fmt.Sprintf("acceptance criteria must read `- [ ] AC-NNN <the spec's text>`: %q", t))
			}
		case "Blocked by":
			switch {
			case t == NoBlockers:
				none = true
			case strings.HasPrefix(line, "- ") && strings.TrimSpace(line[2:]) != "":
				blockers++
			default:
				p.add(fmt.Sprintf("Blocked by lists `- <blocking task title>` lines, or only %q: %q", NoBlockers, t))
			}
		}
	})
	p.sections(sections, TaskSections)
	if !built {
		p.add("What to build needs the behavior the task delivers")
	}
	if criteria == 0 {
		p.add("Acceptance criteria needs a `- [ ] AC-001 …` line")
	}
	if !none && blockers == 0 {
		p.add(fmt.Sprintf("Blocked by needs `- <blocking task title>` lines or %q", NoBlockers))
	}
	if none && blockers > 0 {
		p.add(fmt.Sprintf("Blocked by lists blockers together with %q", NoBlockers))
	}
	return p.list
}

// scanTemplate walks a template body outside fences, reporting the
// constructs neither parser accepts, and hands each other nonblank line to
// line with its current section. It returns the level-two headings in order.
func scanTemplate(body, kind string, p *problems, line func(section, line string)) []string {
	var sections []string
	fence := ""
	for raw := range strings.SplitSeq(body, "\n") {
		raw = strings.TrimSuffix(raw, "\r")
		t := strings.TrimSpace(raw)
		if fence != "" {
			if fenceEnd(raw, fence) {
				fence = ""
			}
			continue
		}
		section := ""
		if len(sections) > 0 {
			section = sections[len(sections)-1]
		}
		switch {
		case t == "":
		case fenceStart(t) != "":
			fence = fenceStart(t)
			if info := strings.TrimSpace(t[len(fence):]); strings.HasPrefix(info, "mulix-") {
				p.add(fmt.Sprintf("a retired `%s` fence; the %s is written in its sections", strings.Fields(info)[0], kind))
			} else if kind == "task" && section != "What to build" {
				p.add("only What to build may hold a fenced block")
			}
		case strings.Contains(raw, "<!--"):
			p.add(fmt.Sprintf("template comments (`<!-- … -->`); the %s parser refuses them", kind))
		case strings.HasPrefix(raw, "# "):
			p.add(fmt.Sprintf("a second H1 %q; the title is the only H1", t))
		case strings.HasPrefix(raw, "## "):
			heading := strings.TrimSpace(raw[3:])
			if taskNumbering.MatchString(heading) {
				p.add(fmt.Sprintf("a retired `## %s` heading; the filename carries the task number", heading))
			}
			sections = append(sections, heading)
		default:
			line(section, raw)
		}
	}
	return sections
}

type problems struct{ list []string }

func (p *problems) add(problem string) {
	if !slices.Contains(p.list, problem) {
		p.list = append(p.list, problem)
	}
}

func (p *problems) sections(found, want []string) {
	if !slices.Equal(found, want) {
		p.add(fmt.Sprintf("sections must be, in order: %s; found: %s", strings.Join(want, ", "), strings.Join(found, ", ")))
	}
}
