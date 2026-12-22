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
	text := strings.ReplaceAll(string(raw), "\r\n", "\n")
	if !strings.HasPrefix(text, "# Spec: ") {
		t.Error("the spec template should open with its `# Spec: ` Issue title")
	}
	var headings []string
	for line := range strings.SplitSeq(text, "\n") {
		if h, ok := strings.CutPrefix(line, "## "); ok {
			headings = append(headings, h)
		}
	}
	if !slices.Equal(headings, quality.SpecSections) {
		t.Errorf("spec template sections = %q, want %q", headings, quality.SpecSections)
	}
	if !regexp.MustCompile(`(?m)^- \*\*AC-001\*\* \(US 1\) `).MatchString(text) {
		t.Error("the spec template should show an acceptance criterion hung on a user story")
	}
	for _, stale := range []string{"mulix-acceptance", "<!--", "FR-001", "Clarifications"} {
		if strings.Contains(text, stale) {
			t.Errorf("the spec template should not carry %q", stale)
		}
	}
	if _, notes, _ := strings.Cut(text, "\n## Further Notes\n"); !strings.Contains(notes, "### Assumptions") || strings.Contains(text, "Classification") {
		t.Error("the spec template records rulings under Further Notes' Assumptions, and no class")
	}
	if _, err := fs.Stat(assets.Templates, "templates/light-spec-template.md"); err == nil {
		t.Error("every change writes the same spec")
	}
}

func TestSpecifySkillKeepsItsMainPathShort(t *testing.T) {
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
	for _, want := range []string{"`grilling`", "`domain-modeling`", "`codebase-design`", "spec_approved", "transition single-task", "transition spec-complete", "Testing Decisions", "references/remote.md", "only about the\n  product", "never ask it as a question", "under Assumptions", "Reproduce a reported defect", "`diagnosing-bugs`"} {
		if !strings.Contains(string(body), want) {
			t.Errorf("mulix-specify SKILL.md should mention %s", want)
		}
	}
	for _, m := range regexp.MustCompile(`\]\((references/[^)#]+)`).FindAllStringSubmatch(string(body), -1) {
		if _, err := fs.Stat(assets.Skills, path.Join("skills/mulix-specify", m[1])); err != nil {
			t.Errorf("linked reference %s is missing: %v", m[1], err)
		}
	}
	for _, retired := range []string{"skills/mulix-clarify", "skills/mulix-design", "skills/mulix-using/references/light.md"} {
		if _, err := fs.Stat(assets.Skills, retired); err == nil {
			t.Errorf("%s belongs to a flow mulix no longer has (ADR 0018)", retired)
		}
	}
}

// One flow (ADR 0018): no skill or template sorts changes into classes, names
// the design phase or picks an executor.
func TestSkillsKnowOneFlow(t *testing.T) {
	retired := regexp.MustCompile(`\blight (change|spec|track)\b|light-ready|\bbounded\b|\b[Aa]rchitectural\b|design-(skipped|approved)|\bdesign_\w+|design phase|mulix-design|execution_method`)
	for p, text := range mulixSkillTexts(t) {
		if m := retired.FindString(text); m != "" {
			t.Errorf("%s still names %q", p, m)
		}
	}
	const using = "skills/mulix-using/SKILL.md"
	requireSkillText(t, using, mulixSkillTexts(t)[using],
		"Only pure documentation, or a chore that touches no product code, may ship without a registered change",
		"all changes follow one flow", "with a single task, the spec is the task",
		"`spec-complete`, or `single-task` straight to build",
	)
}

// Task cards are the task Issue: title and three sections (ADR 0009).
func TestTaskTemplateAndSkill(t *testing.T) {
	raw, err := fs.ReadFile(assets.Templates, "templates/issue-task-template.md")
	if err != nil {
		t.Fatal(err)
	}
	text := strings.ReplaceAll(string(raw), "\r\n", "\n")
	// The template is the task Issue's skeleton (ADR 0009): its title and
	// three sections; the writing guidance lives in mulix-tasks.
	if !strings.HasPrefix(text, "# [area]: ") {
		t.Error("task cards open with the `<area>: <behavior>` title")
	}
	var sections []string
	for line := range strings.SplitSeq(text, "\n") {
		if heading, ok := strings.CutPrefix(line, "## "); ok {
			sections = append(sections, heading)
		}
	}
	if !slices.Equal(sections, quality.TaskSections) {
		t.Errorf("task card sections = %v, want %v", sections, quality.TaskSections)
	}
	for _, unwanted := range []string{"mulix-tests", "**Blocked by:**", "## Task", "## Parent", "<!--", "--test"} {
		if strings.Contains(text, unwanted) {
			t.Errorf("task cards are a bare skeleton without %q", unwanted)
		}
	}
	if !strings.Contains(text, "- [ ] AC-001 ") || !strings.HasSuffix(text, "\n"+quality.NoBlockers+"\n") {
		t.Error("task cards quote their criteria and default to no blockers")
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
	for _, want := range []string{"single fresh context window", "`# <area>: <behavior>`", "`- [ ] AC-NNN <text>`", quality.NoBlockers, "`## Parent`", "mulix tracker publish tasks --dry-run", "references/remote.md"} {
		if !strings.Contains(string(body), want) {
			t.Errorf("mulix-tasks SKILL.md should mention %s", want)
		}
	}
	// A behavior's tests belong to the task that builds it (ADR 0009); the
	// legacy layout is routed once, in mulix-using's session context.
	if text := strings.Join(strings.Fields(string(body)), " "); !strings.Contains(text, "No task only checks") || strings.Contains(text, "legacy") {
		t.Error("mulix-tasks SKILL.md should rule out check-only tasks and leave legacy routing to mulix-using")
	}
	for _, m := range regexp.MustCompile(`\]\((references/[^)#]+)`).FindAllStringSubmatch(string(body), -1) {
		if _, err := fs.Stat(assets.Skills, path.Join("skills/mulix-tasks", m[1])); err != nil {
			t.Errorf("linked reference %s is missing: %v", m[1], err)
		}
	}
}

func TestArchiveSkillKeepsItsMainPathShort(t *testing.T) {
	body, err := fs.ReadFile(assets.Skills, "skills/mulix-archive/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	if lines := strings.Count(string(body), "\n"); lines > 80 {
		t.Errorf("mulix-archive SKILL.md has %d lines, want at most 80", lines)
	}
	// Archive defaults to a PR and asks once.
	for _, want := range []string{"`pr`", "Summary", "Evidence", "Merge Danger", "mulix tracker close all --change", "`/retro`", "Ask once: push and open a PR", "mulix integration link"} {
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

// Every phase skill keeps its main path short and links only references
// that ship with it.
func TestPhaseSkillsStayShortWithResolvableReferences(t *testing.T) {
	for _, name := range []string{"mulix-using", "mulix-specify", "mulix-tasks", "mulix-build", "mulix-verify", "mulix-archive"} {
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
	for _, want := range []string{"`prototype`", "`research`", "scratch-dir", "never a repository branch", "/clear", "mulix handoff", "single-task", "`two-axis-review`", "{{SKILLS_DIR}}", "references/session-context.md", "references/shared-rules.md"} {
		if !strings.Contains(string(using), want) {
			t.Errorf("mulix-using should mention %s", want)
		}
	}
}
