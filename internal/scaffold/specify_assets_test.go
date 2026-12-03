package scaffold

import (
	"io/fs"
	"path"
	"regexp"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/assets"
	"github.com/z-fenix/mulix-coding/internal/quality"
)

// The v2 spec template merges Matt Pocock's spec sections with the native
// acceptance fence; the v1 template stays available for v1 changes.
func TestSpecTemplatesForBothWorkflows(t *testing.T) {
	raw, err := fs.ReadFile(assets.Templates, "templates/spec-template.md")
	if err != nil {
		t.Fatal(err)
	}
	// Templates follow the checkout's line endings (CRLF on Windows).
	v2 := []byte(strings.ReplaceAll(string(raw), "\r\n", "\n"))
	last := -1
	for _, heading := range []string{"## Problem Statement", "## Solution", "## User Stories", "## Requirements", "## Acceptance", "## Implementation Decisions", "## Testing Decisions", "## Out of Scope", "## Assumptions", "## Clarifications"} {
		i := strings.Index(string(v2), "\n"+heading+"\n")
		if i <= last {
			t.Errorf("v2 spec template should have %q after the previous section", heading)
		}
		last = i
	}
	var block map[string]any
	if err := quality.Block(v2, "mulix-acceptance", &block); err != nil {
		t.Errorf("v2 spec template keeps one acceptance fence: %v", err)
	}
	if _, assumptions, _ := strings.Cut(string(v2), "\n## Assumptions\n"); !strings.Contains(assumptions, "**Classification**") {
		t.Error("v2 spec template records the classification under Assumptions")
	}
	v1, err := fs.ReadFile(assets.Templates, "templates/v1/spec-template.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(v1), "## Success Criteria *(mandatory)*") || quality.Block(v1, "mulix-acceptance", &block) != nil {
		t.Error("the v1 spec template is kept unchanged for v1 changes")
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
	for _, want := range []string{"`grilling`", "`domain-modeling`", "spec_approved", "design-skipped", "Testing Decisions", "references/v1.md", "references/remote.md", "only about the\n  product", "never ask it as a question", "under Assumptions", "Reproduce a reported defect", "`diagnosing-bugs`"} {
		if !strings.Contains(string(body), want) {
			t.Errorf("mulix-specify SKILL.md should mention %s", want)
		}
	}
	for _, m := range regexp.MustCompile(`\]\((references/[^)#]+)`).FindAllStringSubmatch(string(body), -1) {
		if _, err := fs.Stat(assets.Skills, path.Join("skills/mulix-specify", m[1])); err != nil {
			t.Errorf("linked reference %s is missing: %v", m[1], err)
		}
	}
	clarify, err := fs.ReadFile(assets.Skills, "skills/mulix-clarify/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`(?m)^description: .*workflow v1`).Match(clarify) {
		t.Error("mulix-clarify should trigger only for workflow v1 changes")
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
	for _, want := range []string{"`grilling`", "`codebase-design`", "references/builder-check.md", "references/v1.md", "design-approved", "architectural"} {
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
	for _, want := range []string{"Workflow v2 has no clarify phase", "bounded change amended to design becomes architectural"} {
		if !strings.Contains(string(amend), want) {
			t.Errorf("the amendment reference should state %q", want)
		}
	}
}

// v2 task cards lead with behavior, first verification and blockers, stay at
// module level, and keep the native test mapping; v1 keeps its own card.
func TestTaskTemplatesAndSkillForBothWorkflows(t *testing.T) {
	raw, err := fs.ReadFile(assets.Templates, "templates/issue-task-template.md")
	if err != nil {
		t.Fatal(err)
	}
	v2 := strings.ReplaceAll(string(raw), "\r\n", "\n")
	last := -1
	for _, field := range []string{"**Observable behavior:**", "**First verification:**", "**Blocked by:**", "**Seam:**", "**Modules and interfaces:**"} {
		i := strings.Index(v2, field)
		if i <= last {
			t.Errorf("v2 task card should have %s after the previous field", field)
		}
		last = i
	}
	if strings.Contains(v2, "**Files and interfaces:**") || strings.Contains(v2, "exact signature") {
		t.Error("v2 task cards stay at module level")
	}
	var block map[string]any
	if err := quality.Block([]byte(v2), "mulix-tests", &block); err != nil {
		t.Errorf("v2 task card keeps one mulix-tests fence: %v", err)
	}
	v1, err := fs.ReadFile(assets.Templates, "templates/v1/issue-task-template.md")
	if err != nil || !strings.Contains(string(v1), "**Files and interfaces:**") {
		t.Errorf("the v1 task card is kept for v1 changes: %v", err)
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
	// A bounded single-task plan of an autonomous change has no granularity
	// or blockers to confirm (#59).
	for _, want := range []string{"single fresh context window", "**Blocked by:**", "mulix tracker publish tasks --dry-run", "references/v1.md", "references/remote.md", "bounded with one task and\n  `autonomous: true`"} {
		if !strings.Contains(string(body), want) {
			t.Errorf("mulix-tasks SKILL.md should mention %s", want)
		}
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
	for _, want := range []string{"`pr`", "Summary", "Evidence", "Merge Danger", "mulix tracker close all --change", "references/v1.md", "`/retro`"} {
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
