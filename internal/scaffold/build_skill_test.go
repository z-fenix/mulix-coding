package scaffold

import (
	"io/fs"
	"path"
	"regexp"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/assets"
)

// The v2 build skill keeps only its main path; v1 and edge paths load on
// demand from references that exist.
func TestBuildSkillKeepsV2MainPathShort(t *testing.T) {
	body, err := fs.ReadFile(assets.Skills, "skills/mulix-build/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	if lines := strings.Count(string(body), "\n"); lines > 80 {
		t.Errorf("mulix-build SKILL.md has %d lines, want at most 80", lines)
	}
	for _, want := range []string{"`tdd`", "mulix handoff", "commit_authorized", "references/v1.md", "references/promotion.md", "references/parallel.md"} {
		if !strings.Contains(string(body), want) {
			t.Errorf("mulix-build SKILL.md should mention %s", want)
		}
	}
	for _, m := range regexp.MustCompile(`\]\((references/[^)#]+)`).FindAllStringSubmatch(string(body), -1) {
		if _, err := fs.Stat(assets.Skills, path.Join("skills/mulix-build", m[1])); err != nil {
			t.Errorf("linked reference %s is missing: %v", m[1], err)
		}
	}
	v1, err := fs.ReadFile(assets.Skills, "skills/mulix-build/references/v1.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(v1), "test-driven-development") {
		t.Error("the v1 build path keeps test-driven-development")
	}
}

// Both executors load the TDD skill the change's workflow names.
func TestExecutorsChooseTDDSkillByWorkflow(t *testing.T) {
	for _, file := range []string{
		"superpowers/skills/executing-plans/SKILL.md",
		"superpowers/skills/subagent-driven-development/implementer-prompt.md",
	} {
		body, err := fs.ReadFile(assets.Superpowers, file)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(body), "`tdd` for a mulix workflow v2 change and `test-driven-development` for v1") {
			t.Errorf("%s should choose the TDD skill by workflow", file)
		}
	}
}

// In v2 the executors leave the whole-change review to verify.
func TestExecutorsDeferFinalReviewToVerifyInV2(t *testing.T) {
	for _, file := range []string{
		"superpowers/skills/executing-plans/SKILL.md",
		"superpowers/skills/subagent-driven-development/SKILL.md",
	} {
		body, err := fs.ReadFile(assets.Superpowers, file)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(body), "**Mulix workflow v2:** skip this final whole-change review") {
			t.Errorf("%s should defer the final review to verify for v2", file)
		}
	}
	build, err := fs.ReadFile(assets.Skills, "skills/mulix-build/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(build), "Finish the executor's review") || !strings.Contains(string(build), "one two-axis review in verify") {
		t.Error("the v2 build path leaves the whole-change review to verify")
	}
}

// The v2 verify skill keeps only its main path and records both axes.
func TestVerifySkillKeepsV2MainPathShort(t *testing.T) {
	body, err := fs.ReadFile(assets.Skills, "skills/mulix-verify/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	if lines := strings.Count(string(body), "\n"); lines > 80 {
		t.Errorf("mulix-verify SKILL.md has %d lines, want at most 80", lines)
	}
	for _, want := range []string{"`two-axis-review`", "standards: approved", "spec: approved", "uncommitted and untracked", "references/v1.md"} {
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
