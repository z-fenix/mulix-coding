package scaffold

import (
	"io/fs"
	"path"
	"regexp"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/assets"
)

// The build skill keeps only its main path; edge paths load on demand from
// references that exist.
func TestBuildSkillKeepsMainPathShort(t *testing.T) {
	body, err := fs.ReadFile(assets.Skills, "skills/mulix-build/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	if lines := strings.Count(string(body), "\n"); lines > 80 {
		t.Errorf("mulix-build SKILL.md has %d lines, want at most 80", lines)
	}
	for _, want := range []string{"`tdd`", "mulix handoff", "The delivery confirmation covers this change's commits and worktrees", "references/promotion.md", "references/parallel.md"} {
		if !strings.Contains(string(body), want) {
			t.Errorf("mulix-build SKILL.md should mention %s", want)
		}
	}
	for _, m := range regexp.MustCompile(`\]\((references/[^)#]+)`).FindAllStringSubmatch(string(body), -1) {
		if _, err := fs.Stat(assets.Skills, path.Join("skills/mulix-build", m[1])); err != nil {
			t.Errorf("linked reference %s is missing: %v", m[1], err)
		}
	}
	if strings.Contains(string(body), "references/v1.md") || strings.Contains(string(body), "workflow: v1") {
		t.Error("the build skill no longer routes to the retired v1 flow")
	}
}

// A behavior's documents change with it, before the change leaves build (ADR
// 0017): the review no longer sends every outdated one back.
func TestBuildSkillUpdatesDocumentsBeforeItAdvances(t *testing.T) {
	const rel = "skills/mulix-build/SKILL.md"
	body := mulixSkillTexts(t)[rel]
	requireSkillText(t, rel, body, "every command, field, default and term this change altered", "Fix each document it made wrong or incomplete", "with none to fix, say why in your report")
	if docs, leave := strings.Index(body, "**Update the documents.**"), strings.Index(body, "`mulix state transition build-complete`"); docs < 0 || leave < docs {
		t.Errorf("%s should update the documents before build-complete", rel)
	}
}

// The verify skill keeps only its main path and records both axes.
func TestVerifySkillKeepsMainPathShort(t *testing.T) {
	body, err := fs.ReadFile(assets.Skills, "skills/mulix-verify/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	if lines := strings.Count(string(body), "\n"); lines > 80 {
		t.Errorf("mulix-verify SKILL.md has %d lines, want at most 80", lines)
	}
	for _, want := range []string{"`two-axis-review`", "standards: approved", "spec: approved", "uncommitted and untracked"} {
		if !strings.Contains(string(body), want) {
			t.Errorf("mulix-verify SKILL.md should mention %s", want)
		}
	}
	// two-axis-review reviews uncommitted and untracked changes itself (#62),
	// so v2 needs neither a worktree package nor a commit-only range.
	if strings.Contains(string(body), "review-package") || strings.Contains(string(body), "...HEAD") {
		t.Error("v2 verify should hand the whole candidate to two-axis-review")
	}
	for _, m := range regexp.MustCompile(`\]\((references/[^)#]+)`).FindAllStringSubmatch(string(body), -1) {
		if _, err := fs.Stat(assets.Skills, path.Join("skills/mulix-verify", m[1])); err != nil {
			t.Errorf("linked reference %s is missing: %v", m[1], err)
		}
	}
}
