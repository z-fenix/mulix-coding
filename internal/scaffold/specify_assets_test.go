package scaffold

import (
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/assets"
	"github.com/z-fenix/mulix-coding/internal/quality"
)

// The spec template is the spec Issue in Matt Pocock's to-spec sections, with
// acceptance criteria as a list on the user stories (ADR 0009).
func TestSpecTemplateUsesMattSpecSections(t *testing.T) {
	raw, err := fs.ReadFile(assets.Templates, "templates/spec-template.md")
	if err != nil {
		t.Fatal(err)
	}
	// Templates follow the checkout's line endings (CRLF on Windows).
	v2 := strings.ReplaceAll(string(raw), "\r\n", "\n")
	if !strings.HasPrefix(v2, "# Spec: ") {
		t.Error("the spec template should open with its `# Spec: ` Issue title")
	}
	var headings []string
	for line := range strings.SplitSeq(v2, "\n") {
		if h, ok := strings.CutPrefix(line, "## "); ok {
			headings = append(headings, h)
		}
	}
	if !slices.Equal(headings, quality.SpecSections) {
		t.Errorf("spec template sections = %q, want %q", headings, quality.SpecSections)
	}
	if !regexp.MustCompile(`(?m)^- \*\*AC-001\*\* \(US 1\) `).MatchString(v2) {
		t.Error("the spec template should show an acceptance criterion hung on a user story")
	}
	for _, stale := range []string{"mulix-acceptance", "<!--", "FR-001", "Clarifications"} {
		if strings.Contains(v2, stale) {
			t.Errorf("the spec template should not carry %q", stale)
		}
	}
	if _, notes, _ := strings.Cut(v2, "\n## Further Notes\n"); !strings.Contains(notes, "### Assumptions") || !strings.Contains(notes, "**Classification**") {
		t.Error("the spec template records the classification under Further Notes' Assumptions")
	}
	if _, err := fs.Stat(assets.Templates, "templates/v1"); err == nil {
		t.Error("the retired workflow v1 templates should no longer ship (ADR 0007)")
	}
}

func TestSpecifySkillKeepsV2MainPathShort(t *testing.T) {
	body, err := fs.ReadFile(assets.Skills, "skills/mulix-specify/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	// Skills follow the checkout's line endings (CRLF on Windows).
	body = []byte(strings.ReplaceAll(string(body), "\r\n", "\n"))
	if lines := strings.Count(string(body), "\n"); lines > 80 {
		t.Errorf("mulix-specify SKILL.md has %d lines, want at most 80", lines)
	}
	// Questions are for product decisions; Mulix's bookkeeping is decided and
	// listed under Assumptions for the one spec confirmation (#57).
	for _, want := range []string{"`grilling`", "`domain-modeling`", "spec_approved", "design-skipped", "Testing Decisions", "references/remote.md", "only about the\n  product", "never ask it as a question", "under Assumptions", "Reproduce a reported defect", "`diagnosing-bugs`"} {
		if !strings.Contains(string(body), want) {
			t.Errorf("mulix-specify SKILL.md should mention %s", want)
		}
	}
	for _, m := range regexp.MustCompile(`\]\((references/[^)#]+)`).FindAllStringSubmatch(string(body), -1) {
		if _, err := fs.Stat(assets.Skills, path.Join("skills/mulix-specify", m[1])); err != nil {
			t.Errorf("linked reference %s is missing: %v", m[1], err)
		}
	}
	if _, err := fs.Stat(assets.Skills, "skills/mulix-clarify"); err == nil {
		t.Error("the retired clarify phase skill should no longer ship (ADR 0007)")
	}
}

func TestDesignSkillKeepsV2MainPathShort(t *testing.T) {
	body, err := fs.ReadFile(assets.Skills, "skills/mulix-design/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	if lines := strings.Count(string(body), "\n"); lines > 80 {
		t.Errorf("mulix-design SKILL.md has %d lines, want at most 80", lines)
	}
	for _, want := range []string{"`grilling`", "`codebase-design`", "references/builder-check.md", "design-approved", "architectural"} {
		if !strings.Contains(string(body), want) {
			t.Errorf("mulix-design SKILL.md should mention %s", want)
		}
	}
	for _, m := range regexp.MustCompile(`\]\((references/[^)#]+)`).FindAllStringSubmatch(string(body), -1) {
		if _, err := fs.Stat(assets.Skills, path.Join("skills/mulix-design", m[1])); err != nil {
			t.Errorf("linked reference %s is missing: %v", m[1], err)
		}
	}
	amend, err := fs.ReadFile(assets.Skills, "skills/mulix-using/references/amendment.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(amend), "bounded change amended to design becomes architectural") {
		t.Error("the amendment reference should state that the track only moves up")
	}
	if strings.Contains(string(amend), "clarify") {
		t.Error("the amendment reference should not name the retired clarify phase")
	}
}

// Task cards are the task Issue: title and three sections (ADR 0009).
func TestTaskTemplateAndSkill(t *testing.T) {
	raw, err := fs.ReadFile(assets.Templates, "templates/issue-task-template.md")
	if err != nil {
		t.Fatal(err)
	}
	v2 := strings.ReplaceAll(string(raw), "\r\n", "\n")
	// The template is the task Issue's skeleton (ADR 0009): its title and
	// three sections; the writing guidance lives in mulix-tasks.
	if !strings.HasPrefix(v2, "# [area]: ") {
		t.Error("v2 task cards open with the `<area>: <behavior>` title")
	}
	var sections []string
	for line := range strings.SplitSeq(v2, "\n") {
		if heading, ok := strings.CutPrefix(line, "## "); ok {
			sections = append(sections, heading)
		}
	}
	if !slices.Equal(sections, quality.TaskSections) {
		t.Errorf("v2 task card sections = %v, want %v", sections, quality.TaskSections)
	}
	for _, unwanted := range []string{"mulix-tests", "**Blocked by:**", "## Task", "## Parent", "<!--", "--test"} {
		if strings.Contains(v2, unwanted) {
			t.Errorf("v2 task cards are a bare skeleton without %q", unwanted)
		}
	}
	if !strings.Contains(v2, "- [ ] AC-001 ") || !strings.HasSuffix(v2, "\n"+quality.NoBlockers+"\n") {
		t.Error("v2 task cards quote their criteria and default to no blockers")
	}

	body, err := fs.ReadFile(assets.Skills, "skills/mulix-tasks/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	// Skills follow the checkout's line endings (CRLF on Windows).
	body = []byte(strings.ReplaceAll(string(body), "\r\n", "\n"))
	if lines := strings.Count(string(body), "\n"); lines > 80 {
		t.Errorf("mulix-tasks SKILL.md has %d lines, want at most 80", lines)
	}
	// A bounded change one task delivers writes no card and confirms nothing:
	// the spec is Task 1 and its Issue the ticket (ADR 0010).
	for _, want := range []string{"single fresh context window", "`# <area>: <behavior>`", "`- [ ] AC-NNN <text>`", quality.NoBlockers, "`## Parent`", "mulix tracker publish tasks --dry-run", "references/remote.md", "`mulix state transition tasks-complete --single-task`, with no confirmation"} {
		if !strings.Contains(string(body), want) {
			t.Errorf("mulix-tasks SKILL.md should mention %s", want)
		}
	}
	// No template writes a legacy change's combined plan (ADR 0008).
	if !regexp.MustCompile("An empty\\s+`tasks_dir`[^.]*legacy change[^.]*setup-mulix[^.]*`mulix new`").MatchString(string(body)) {
		t.Error("mulix-tasks SKILL.md should send an unplanned legacy change to setup-mulix and mulix new")
	}
	for _, m := range regexp.MustCompile(`\]\((references/[^)#]+)`).FindAllStringSubmatch(string(body), -1) {
		if _, err := fs.Stat(assets.Skills, path.Join("skills/mulix-tasks", m[1])); err != nil {
			t.Errorf("linked reference %s is missing: %v", m[1], err)
		}
	}
}

func TestArchiveSkillKeepsV2MainPathShort(t *testing.T) {
	body, err := fs.ReadFile(assets.Skills, "skills/mulix-archive/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	if lines := strings.Count(string(body), "\n"); lines > 80 {
		t.Errorf("mulix-archive SKILL.md has %d lines, want at most 80", lines)
	}
	for _, want := range []string{"`pr`", "Summary", "Evidence", "Merge Danger", "mulix tracker close all --change", "`/retro`"} {
		if !strings.Contains(string(body), want) {
			t.Errorf("mulix-archive SKILL.md should mention %s", want)
		}
	}
	for _, m := range regexp.MustCompile(`\]\((references/[^)#]+)`).FindAllStringSubmatch(string(body), -1) {
		if _, err := fs.Stat(assets.Skills, path.Join("skills/mulix-archive", m[1])); err != nil {
			t.Errorf("linked reference %s is missing: %v", m[1], err)
		}
	}
}

// Every v2 phase skill keeps its main path short and links only references
// that ship with it.
func TestV2PhaseSkillsStayShortWithResolvableReferences(t *testing.T) {
	for _, name := range []string{"mulix-using", "mulix-specify", "mulix-design", "mulix-tasks", "mulix-build", "mulix-verify", "mulix-archive"} {
		body, err := fs.ReadFile(assets.Skills, "skills/"+name+"/SKILL.md")
		if err != nil {
			t.Fatal(err)
		}
		if lines := strings.Count(string(body), "\n"); lines > 80 {
			t.Errorf("%s SKILL.md has %d lines, want at most 80", name, lines)
		}
		for _, m := range regexp.MustCompile(`\]\(((?:\.\./)*[^)#:]+\.md)`).FindAllStringSubmatch(string(body), -1) {
			if _, err := fs.Stat(assets.Skills, path.Join("skills", name, m[1])); err != nil {
				t.Errorf("%s links %s, which does not ship: %v", name, m[1], err)
			}
		}
	}
	using, err := fs.ReadFile(assets.Skills, "skills/mulix-using/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"`prototype`", "`research`", "scratch-dir", "never a repository branch", "/clear", "mulix handoff", "design-skipped", "`two-axis-review`", "{{SKILLS_DIR}}", "references/session-context.md", "references/runtime-artifacts.md"} {
		if !strings.Contains(string(using), want) {
			t.Errorf("mulix-using should mention %s", want)
		}
	}
}

// An autonomous change (ADR 0005) needs no authorization of its own for Issue
// writes and local commits; every skill that asks for one names the exception,
// and none extends it to pushing, requests or merging.
func TestV2SkillsNameTheAutonomousException(t *testing.T) {
	for _, rel := range []string{
		"skills/mulix-archive/SKILL.md",
		"skills/mulix-build/SKILL.md",
		"skills/mulix-using/SKILL.md",
		"skills/mulix-specify/references/remote.md",
		"skills/mulix-tasks/references/remote.md",
		"skills/mulix-using/references/amendment.md",
	} {
		body, err := fs.ReadFile(assets.Skills, rel)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(body), "autonomous") {
			t.Errorf("%s should name the autonomous exception", rel)
		}
	}
	archive, err := fs.ReadFile(assets.Skills, "skills/mulix-archive/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(archive), "Each push, PR and merge needs its own authorization") {
		t.Error("autonomy must not cover pushing, requests or merging")
	}
}
