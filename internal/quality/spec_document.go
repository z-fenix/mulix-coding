package quality

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Native specs (runtime-issues-v2, ADR 0009) are the spec Issue itself: the
// H1 is its title and the rest its body, in Matt Pocock's to-spec sections.
// Acceptance criteria are a Markdown list hung on the user stories; there is
// no FR layer and no machine fence.

// SpecSections are the native spec's level-two headings, in order.
var SpecSections = []string{
	"Problem Statement", "Solution", "User Stories", "Acceptance criteria",
	"Implementation Decisions", "Testing Decisions", "Out of Scope", "Further Notes",
}

// LightSpecSections are a light change's spec sections, in order (ADR 0016).
// Its criteria hang on no user story.
var LightSpecSections = []string{"Problem Statement", "Acceptance criteria", "Testing Decisions", "Assumptions"}

// MaxLightCriteria is the most acceptance criteria a light change may have.
const MaxLightCriteria = 5

var (
	storyLine        = regexp.MustCompile(`^([0-9]+)\.[ \t]+\S`)
	criterionLine    = regexp.MustCompile(`^- \*\*(AC-[0-9]{3,})\*\* \((US [0-9]+(?:, US [0-9]+)*)\) (.+)$`)
	lightCriterion   = regexp.MustCompile(`^- \*\*(AC-[0-9]{3,})\*\* (.+)$`)
	storyReference   = regexp.MustCompile(`US ([0-9]+)`)
	bindingMarkerRow = regexp.MustCompile(`^<!-- mulix:issue:[0-9a-f]+:(spec|task-[1-9][0-9]*) -->$`)
)

// SplitTitle separates a document's leading H1 from the rest. header holds
// the exact bytes of the H1 line and the blank lines after it, so
// header+body is the document; title is the H1's trimmed text. ok is false
// when the document does not open with a nonblank H1.
func SplitTitle(md string) (title, header, body string, ok bool) {
	line, rest, more := strings.Cut(md, "\n")
	text, found := strings.CutPrefix(strings.TrimSuffix(line, "\r"), "# ")
	if !found || strings.TrimSpace(text) == "" {
		return "", "", "", false
	}
	end := len(line)
	if more {
		end++
		for rest != "" {
			next, after, nl := strings.Cut(rest, "\n")
			if strings.TrimSpace(next) != "" {
				break
			}
			end += len(next)
			if !nl {
				break
			}
			end++
			rest = after
		}
	}
	return strings.TrimSpace(text), md[:end], md[end:], true
}

func validateNativeSpec(data []byte) ([]Criterion, error) {
	return parseNativeSpec(data, false)
}

func validateLightSpec(data []byte) ([]Criterion, error) {
	criteria, err := parseNativeSpec(data, true)
	if err == nil && len(criteria) > MaxLightCriteria {
		return nil, fmt.Errorf("a light change has at most %d acceptance criteria, this spec has %d: it is bounded or architectural and needs the full spec", MaxLightCriteria, len(criteria))
	}
	return criteria, err
}

func parseNativeSpec(data []byte, light bool) ([]Criterion, error) {
	title, _, body, ok := SplitTitle(string(data))
	if !ok {
		return nil, fmt.Errorf("spec must open with its H1 title, e.g. `# Spec: <outcome>`")
	}
	if outcome, found := strings.CutPrefix(title, "Spec: "); !found || !concrete(outcome) {
		return nil, fmt.Errorf("spec title must read `Spec: <outcome>`, not %q", title)
	}
	var sections []string
	stories := map[int]bool{}
	var storyOrder []int
	var criteria []Criterion
	ids := map[string]bool{}
	covered := map[int]bool{}
	fence := ""
	for line := range strings.SplitSeq(body, "\n") {
		line = strings.TrimSuffix(line, "\r")
		if fence != "" {
			if fenceEnd(line, fence) {
				fence = ""
			}
			continue
		}
		t := strings.TrimSpace(line)
		if marker := fenceStart(t); marker != "" {
			if info := strings.TrimSpace(t[len(marker):]); strings.HasPrefix(info, "mulix-") {
				return nil, fmt.Errorf("a %s fence does not belong in a spec; write acceptance criteria as a list", info)
			}
			fence = marker
			continue
		}
		if strings.Contains(line, "<!--") {
			if bindingMarkerRow.MatchString(t) {
				continue
			}
			return nil, fmt.Errorf("template comments do not belong in a spec: %q", t)
		}
		if strings.HasPrefix(line, "# ") {
			return nil, fmt.Errorf("a spec has one H1, its title; found %q", t)
		}
		if heading, found := strings.CutPrefix(line, "## "); found {
			sections = append(sections, strings.TrimSpace(heading))
			continue
		}
		section := ""
		if len(sections) > 0 {
			section = sections[len(sections)-1]
		}
		switch section {
		case "User Stories":
			if m := storyLine.FindStringSubmatch(line); m != nil {
				n, _ := strconv.Atoi(m[1])
				if stories[n] {
					return nil, fmt.Errorf("user story %d is numbered twice", n)
				}
				stories[n] = true
				storyOrder = append(storyOrder, n)
			}
		case "Acceptance criteria":
			if !strings.HasPrefix(line, "- ") {
				continue
			}
			var id, refs, expected string
			if m := criterionLine.FindStringSubmatch(line); m != nil && !light {
				id, refs, expected = m[1], m[2], strings.TrimSpace(m[3])
			} else if !light {
				return nil, fmt.Errorf("acceptance criterion must read `- **AC-NNN** (US n) <observable result>`: %q", t)
			} else if l := lightCriterion.FindStringSubmatch(line); l != nil && m == nil {
				id, expected = l[1], strings.TrimSpace(l[2])
			} else {
				return nil, fmt.Errorf("a light change's acceptance criterion must read `- **AC-NNN** <observable result>`, without a user story: %q", t)
			}
			if ids[id] {
				return nil, fmt.Errorf("duplicate acceptance criterion %s", id)
			}
			if !concrete(expected) {
				return nil, fmt.Errorf("acceptance criterion %s needs a concrete observable result", id)
			}
			ids[id] = true
			for _, ref := range storyReference.FindAllStringSubmatch(refs, -1) {
				n, _ := strconv.Atoi(ref[1])
				covered[n] = true
			}
			criteria = append(criteria, Criterion{ID: id, Requirement: refs, Expected: expected})
		}
	}
	want, kind := SpecSections, "spec"
	if light {
		want, kind = LightSpecSections, "a light change's spec"
	}
	if !slices.Equal(sections, want) {
		return nil, fmt.Errorf("%s sections must be, in order: %s; found: %s", kind, strings.Join(want, ", "), strings.Join(sections, ", "))
	}
	if len(storyOrder) == 0 && !light {
		return nil, fmt.Errorf("spec has no user stories")
	}
	if len(criteria) == 0 {
		return nil, fmt.Errorf("spec has no acceptance criteria")
	}
	for n := range covered {
		if !stories[n] {
			return nil, fmt.Errorf("acceptance criteria reference US %d, which is not a user story", n)
		}
	}
	for _, n := range storyOrder {
		if !covered[n] {
			return nil, fmt.Errorf("user story US %d has no acceptance criterion", n)
		}
	}
	return criteria, nil
}
